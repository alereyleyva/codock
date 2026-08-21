package docker

import (
	"context"
	"sort"

	dockerevents "github.com/moby/moby/api/types/events"
	dockerclient "github.com/moby/moby/client"
)

type Event struct {
	ResourceType string
	Action       string
	ResourceID   string
	Labels       map[string]string
	Time         int64
	TimeNano     int64
}

func (client *Client) Subscribe(ctx context.Context, labels map[string]string) (<-chan Event, <-chan error) {
	filter := make(dockerclient.Filters).Add(
		"type",
		string(dockerevents.ContainerEventType),
		string(dockerevents.VolumeEventType),
	)
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		filter.Add("label", key+"="+labels[key])
	}
	result := client.engine.Events(ctx, dockerclient.EventsListOptions{Filters: filter})
	return coalesceEvents(ctx, result.Messages, result.Err)
}

func coalesceEvents(ctx context.Context, messages <-chan dockerevents.Message, sourceErrors <-chan error) (<-chan Event, <-chan error) {
	events := make(chan Event, 1)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errs)
		for messages != nil || sourceErrors != nil {
			select {
			case <-ctx.Done():
				return
			case message, ok := <-messages:
				if !ok {
					messages = nil
					continue
				}
				message = latestPendingEvent(message, messages)
				event := Event{
					ResourceType: string(message.Type), Action: string(message.Action),
					ResourceID: message.Actor.ID, Labels: copyLabels(message.Actor.Attributes), Time: message.Time, TimeNano: message.TimeNano,
				}
				select {
				case events <- event:
				default:
				}
			case err, ok := <-sourceErrors:
				if !ok {
					sourceErrors = nil
					continue
				}
				if err == nil || ctx.Err() != nil {
					continue
				}
				select {
				case errs <- operationError("subscribe to Docker events", err):
				case <-ctx.Done():
				}
				return
			}
		}
	}()
	return events, errs
}

func latestPendingEvent(latest dockerevents.Message, messages <-chan dockerevents.Message) dockerevents.Message {
	for {
		select {
		case message, ok := <-messages:
			if !ok {
				return latest
			}
			latest = message
		default:
			return latest
		}
	}
}
