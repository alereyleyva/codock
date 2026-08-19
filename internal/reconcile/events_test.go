package reconcile

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/docker"
	"github.com/alereyleyva/codock/internal/domain"
)

func TestDockerEventsCoalesceByEnvironmentAndReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source := &eventSourceStub{subscriptions: []eventSubscription{
		{events: []docker.Event{
			{ResourceID: "old", Action: "start", Labels: map[string]string{docker.LabelEnvironment: "environment-a"}},
			{ResourceID: "new", Action: "start", Labels: map[string]string{docker.LabelEnvironment: "environment-a"}},
			{ResourceID: "other", Action: "start", Labels: map[string]string{docker.LabelEnvironment: "environment-b"}},
		}, err: errors.New("Docker restarted")},
		{events: []docker.Event{{ResourceID: "reconnected", Action: "start", Labels: map[string]string{docker.LabelEnvironment: "environment-a"}}}},
	}}
	var mu sync.Mutex
	woken := map[domain.ID]int{}
	err := ObserveDockerEvents(ctx, source, "installation", 5*time.Millisecond, func(id domain.ID) {
		mu.Lock()
		woken[id]++
		count := woken["environment-a"]
		mu.Unlock()
		if id == "environment-a" && count == 2 {
			cancel()
		}
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if woken["environment-a"] != 2 || woken["environment-b"] != 1 || source.calls != 2 {
		t.Fatalf("wakeups = %v, subscriptions = %d", woken, source.calls)
	}
}

type eventSubscription struct {
	events []docker.Event
	err    error
}

type eventSourceStub struct {
	mu            sync.Mutex
	subscriptions []eventSubscription
	calls         int
}

func (source *eventSourceStub) Subscribe(context.Context, map[string]string) (<-chan docker.Event, <-chan error) {
	source.mu.Lock()
	index := source.calls
	source.calls++
	source.mu.Unlock()
	events := make(chan docker.Event, len(source.subscriptions[index].events))
	errs := make(chan error, 1)
	for _, event := range source.subscriptions[index].events {
		events <- event
	}
	close(events)
	if source.subscriptions[index].err != nil {
		errs <- source.subscriptions[index].err
	}
	close(errs)
	return events, errs
}
