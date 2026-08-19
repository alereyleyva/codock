package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
)

const (
	dockerEventQuietPeriod   = 500 * time.Millisecond
	dockerRemovalGracePeriod = 12 * time.Second
)

type DockerEventSource interface {
	Subscribe(context.Context, map[string]string) (<-chan docker.Event, <-chan error)
}

func ObserveDockerEvents(ctx context.Context, source DockerEventSource, installationID domain.ID, reconnectDelay time.Duration, wake func(domain.ID)) error {
	if ctx == nil || source == nil || installationID == "" || wake == nil {
		return errors.New("Docker event context, source, installation, and wake function are required")
	}
	if reconnectDelay <= 0 {
		reconnectDelay = time.Second
	}
	for ctx.Err() == nil {
		events, eventErrors := source.Subscribe(ctx, map[string]string{
			docker.LabelManaged: "true", docker.LabelInstallation: string(installationID),
		})
		pending := make(map[domain.ID]time.Time)
		flush := time.NewTimer(dockerEventQuietPeriod)
		if !flush.Stop() {
			<-flush.C
		}
		var flushChannel <-chan time.Time
		for events != nil || eventErrors != nil {
			select {
			case <-ctx.Done():
				flush.Stop()
				return ctx.Err()
			case event, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				environmentID := domain.ID(event.Labels[docker.LabelEnvironment])
				if environmentID == "" {
					continue
				}
				quietPeriod, relevant := dockerEventDelay(event)
				if !relevant {
					continue
				}
				pending[environmentID] = time.Now().Add(quietPeriod)
				flushChannel = resetDockerEventTimer(flush, pending)
			case <-flushChannel:
				flushDueWakeups(pending, wake, time.Now())
				flushChannel = resetDockerEventTimer(flush, pending)
			case _, ok := <-eventErrors:
				if !ok {
					eventErrors = nil
				}
			}
		}
		flush.Stop()
		flushWakeups(pending, wake)
		timer := time.NewTimer(reconnectDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return ctx.Err()
}

func dockerEventDelay(event docker.Event) (time.Duration, bool) {
	if event.ResourceType == "volume" {
		return dockerEventQuietPeriod, true
	}
	switch event.Action {
	case "snapshot", "start", "restart", "unpause", "health_status: healthy":
		return dockerEventQuietPeriod, true
	case "die", "stop", "destroy", "kill", "oom":
		return dockerRemovalGracePeriod, true
	default:
		return 0, false
	}
}

func flushWakeups(pending map[domain.ID]time.Time, wake func(domain.ID)) {
	for environmentID := range pending {
		wake(environmentID)
		delete(pending, environmentID)
	}
}

func flushDueWakeups(pending map[domain.ID]time.Time, wake func(domain.ID), now time.Time) {
	for environmentID, deadline := range pending {
		if deadline.After(now) {
			continue
		}
		wake(environmentID)
		delete(pending, environmentID)
	}
}

func resetDockerEventTimer(timer *time.Timer, pending map[domain.ID]time.Time) <-chan time.Time {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	var next time.Time
	for _, deadline := range pending {
		if next.IsZero() || deadline.Before(next) {
			next = deadline
		}
	}
	if next.IsZero() {
		return nil
	}
	delay := time.Until(next)
	if delay < 0 {
		delay = 0
	}
	timer.Reset(delay)
	return timer.C
}
