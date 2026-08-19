package reconcile

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestUpObservesEverySubsystemBeforeActing(t *testing.T) {
	adapter := &recordingAdapter{reachable: map[domain.ID]error{}}
	reconciler := NewUpReconciler(adapter)

	result, err := reconciler.Up(context.Background(), Request{InstallationID: "installation", EnvironmentID: "environment", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"observe-compose", "observe-docker", "observe-resolver", "observe-http", "observe-tcp", "prepare", "persist-pending", "compose-up", "observe-applied", "resolver", "http", "tcp", "reachability", "persist-final"}
	if !reflect.DeepEqual(adapter.calls, want) {
		t.Fatalf("calls = %v, want %v", adapter.calls, want)
	}
	if result.Status != domain.EnvironmentStatusReady {
		t.Fatalf("status = %s, want ready", result.Status)
	}
}

func TestUpDoesNotActWhenObservationFails(t *testing.T) {
	adapter := &recordingAdapter{observeErrorAt: "observe-http"}
	_, err := NewUpReconciler(adapter).Up(context.Background(), Request{InstallationID: "installation", EnvironmentID: "environment", Generation: 1})
	if err == nil {
		t.Fatal("observation failure was ignored")
	}
	for _, call := range adapter.calls {
		if call == "prepare" || call == "compose-up" || call == "resolver" || call == "http" || call == "tcp" {
			t.Fatalf("mutating call %q occurred after observation failure", call)
		}
	}
}

func TestUpMapsPartialReachabilityWithoutClaimingSuccess(t *testing.T) {
	adapter := &recordingAdapter{reachable: map[domain.ID]error{"endpoint-db": errors.New("refused")}}
	result, err := NewUpReconciler(adapter).Up(context.Background(), Request{InstallationID: "installation", EnvironmentID: "environment", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != domain.EnvironmentStatusDegraded {
		t.Fatalf("status = %s, want degraded", result.Status)
	}
	if result.Endpoints[0].Status != domain.EndpointStatusUnavailable || result.Endpoints[1].Status != domain.EndpointStatusAvailable {
		t.Fatalf("endpoint statuses = %s, %s", result.Endpoints[0].Status, result.Endpoints[1].Status)
	}
}

func TestUpPersistsEveryExternalPhaseCheckpoint(t *testing.T) {
	adapter := &checkpointRecordingAdapter{recordingAdapter: recordingAdapter{reachable: map[domain.ID]error{}}}
	request := Request{OperationID: "operation", InstallationID: "installation", EnvironmentID: "environment", Generation: 1}
	if _, err := NewUpReconciler(adapter).Up(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	want := []string{"pending_state", "compose_up", "docker_observation", "resolver", "http_routes", "tcp_listeners", "final_state"}
	if !reflect.DeepEqual(adapter.observedOperations, []domain.ID{"operation"}) || !reflect.DeepEqual(adapter.begun, want) || !reflect.DeepEqual(adapter.completed, want) {
		t.Fatalf("observed = %v, begun = %v, completed = %v", adapter.observedOperations, adapter.begun, adapter.completed)
	}
}

type recordingAdapter struct {
	calls          []string
	observeErrorAt string
	reachable      map[domain.ID]error
}

type checkpointRecordingAdapter struct {
	recordingAdapter
	observedOperations []domain.ID
	begun              []string
	completed          []string
}

func (adapter *checkpointRecordingAdapter) ObserveOperationCheckpoints(_ context.Context, request Request) error {
	adapter.observedOperations = append(adapter.observedOperations, request.OperationID)
	return nil
}

func (adapter *checkpointRecordingAdapter) BeginExternalPhase(_ context.Context, _ Request, phase string, _ bool) error {
	adapter.begun = append(adapter.begun, phase)
	return nil
}

func (adapter *checkpointRecordingAdapter) CompleteExternalPhase(_ context.Context, _ Request, phase string) error {
	adapter.completed = append(adapter.completed, phase)
	return nil
}

func (adapter *recordingAdapter) Observe(_ context.Context, subsystem Subsystem, _ Request) error {
	call := "observe-" + string(subsystem)
	adapter.calls = append(adapter.calls, call)
	if adapter.observeErrorAt == call {
		return errors.New("observation failed")
	}
	return nil
}

func (adapter *recordingAdapter) Prepare(context.Context, Request) (Plan, error) {
	adapter.calls = append(adapter.calls, "prepare")
	return Plan{Endpoints: []domain.Endpoint{
		{ID: "endpoint-db", Kind: domain.EndpointKindTCP, PublicIP: netip.MustParseAddr("127.80.1.2")},
		{ID: "endpoint-web", Kind: domain.EndpointKindHTTP, PublicIP: netip.MustParseAddr("127.0.0.1")},
	}}, nil
}

func (adapter *recordingAdapter) PersistPending(context.Context, Request, Plan) error {
	adapter.calls = append(adapter.calls, "persist-pending")
	return nil
}

func (adapter *recordingAdapter) ComposeUp(context.Context, Request, Plan) error {
	adapter.calls = append(adapter.calls, "compose-up")
	return nil
}

func (adapter *recordingAdapter) ObserveApplied(context.Context, Request, Plan) (Plan, error) {
	adapter.calls = append(adapter.calls, "observe-applied")
	return adapter.plan(), nil
}

func (adapter *recordingAdapter) ReconcileResolver(context.Context, Request, Plan) error {
	adapter.calls = append(adapter.calls, "resolver")
	return nil
}

func (adapter *recordingAdapter) ReconcileHTTP(context.Context, Request, Plan) error {
	adapter.calls = append(adapter.calls, "http")
	return nil
}

func (adapter *recordingAdapter) ReconcileTCP(context.Context, Request, Plan) error {
	adapter.calls = append(adapter.calls, "tcp")
	return nil
}

func (adapter *recordingAdapter) Reachability(context.Context, Request, Plan) map[domain.ID]error {
	adapter.calls = append(adapter.calls, "reachability")
	return adapter.reachable
}

func (adapter *recordingAdapter) PersistFinal(context.Context, Request, Result) error {
	adapter.calls = append(adapter.calls, "persist-final")
	return nil
}

func (adapter *recordingAdapter) plan() Plan {
	return Plan{Endpoints: []domain.Endpoint{
		{ID: "endpoint-db", Kind: domain.EndpointKindTCP, Status: domain.EndpointStatusPending, PublicIP: netip.MustParseAddr("127.80.1.2")},
		{ID: "endpoint-web", Kind: domain.EndpointKindHTTP, Status: domain.EndpointStatusPending, PublicIP: netip.MustParseAddr("127.0.0.1")},
	}}
}
