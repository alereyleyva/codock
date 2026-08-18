package docker

import (
	"context"
	"errors"
	"testing"
	"time"

	dockerevents "github.com/docker/docker/api/types/events"
)

func TestCoalesceEventsKeepsOnePendingReconcileWakeup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	messages := make(chan dockerevents.Message, 3)
	sourceErrors := make(chan error)
	messages <- dockerEvent("container-1", dockerevents.ContainerEventType, dockerevents.ActionStart)
	messages <- dockerEvent("container-1", dockerevents.ContainerEventType, dockerevents.ActionDie)
	messages <- dockerEvent("volume-1", dockerevents.VolumeEventType, dockerevents.ActionDestroy)
	close(messages)
	close(sourceErrors)

	events, errs := coalesceEvents(ctx, messages, sourceErrors)
	first, ok := <-events
	if !ok {
		t.Fatal("coalesceEvents() emitted no wakeup")
	}
	if first.ResourceID == "" {
		t.Fatalf("coalesceEvents() event = %+v", first)
	}
	if _, ok := <-events; ok {
		t.Fatal("coalesceEvents() did not coalesce a burst at the pending-wakeup boundary")
	}
	if err, ok := <-errs; ok {
		t.Fatalf("coalesceEvents() unexpected error = %v", err)
	}
}

func TestCoalesceEventsForwardsCredentialSafeSourceError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	messages := make(chan dockerevents.Message)
	sourceErrors := make(chan error, 1)
	cause := errors.New("token=event-canary")
	sourceErrors <- cause
	close(messages)
	close(sourceErrors)

	_, errs := coalesceEvents(ctx, messages, sourceErrors)
	err := <-errs
	if !errors.Is(err, cause) {
		t.Fatalf("coalesceEvents() error = %v, want preserved cause", err)
	}
	if err.Error() != "subscribe to Docker events failed" {
		t.Fatalf("coalesceEvents() error = %q", err)
	}
}

func TestCoalesceEventsStopsCleanlyOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	messages := make(chan dockerevents.Message)
	sourceErrors := make(chan error)
	events, errs := coalesceEvents(ctx, messages, sourceErrors)
	cancel()

	select {
	case _, ok := <-events:
		if ok {
			t.Fatal("coalesceEvents() emitted an event after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("coalesceEvents() did not close events after cancellation")
	}
	if _, ok := <-errs; ok {
		t.Fatal("coalesceEvents() reported cancellation as a subscription failure")
	}
}

func dockerEvent(id string, resourceType dockerevents.Type, action dockerevents.Action) dockerevents.Message {
	return dockerevents.Message{
		Type:     resourceType,
		Action:   action,
		Actor:    dockerevents.Actor{ID: id},
		Time:     10,
		TimeNano: 11,
	}
}
