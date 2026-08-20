package reconcile

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestSetupReconcilerPreviewsBeforeApplyingInMaintenanceOrder(t *testing.T) {
	var calls []string
	reconciler, err := NewSetupReconciler(SetupOptions{
		Capabilities: setupCapabilitiesStub{calls: &calls},
		Paths:        &setupStepStub{name: "private_paths", calls: &calls},
		Helper:       &setupStepStub{name: "host_helper", calls: &calls, privileged: true},
		Service:      &setupStepStub{name: "user_service", calls: &calls},
		Shared:       &setupStepStub{name: "shared_resources", calls: &calls},
	})
	if err != nil {
		t.Fatal(err)
	}

	preview, err := reconciler.Preview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantPreviewCalls := []string{"verify", "preview:private_paths", "preview:host_helper", "preview:user_service", "preview:shared_resources"}
	if !reflect.DeepEqual(calls, wantPreviewCalls) {
		t.Fatalf("preview calls = %v, want %v", calls, wantPreviewCalls)
	}
	if len(preview.Changes) != 4 || !preview.Changes[1].Privileged || preview.Status != SetupStatusPreview {
		t.Fatalf("preview = %#v", preview)
	}

	calls = nil
	result, err := reconciler.Setup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantSetupCalls := []string{
		"verify", "preview:private_paths", "preview:host_helper", "preview:user_service", "preview:shared_resources",
		"apply:private_paths", "apply:host_helper", "apply:user_service", "apply:shared_resources",
	}
	if !reflect.DeepEqual(calls, wantSetupCalls) {
		t.Fatalf("setup calls = %v, want %v", calls, wantSetupCalls)
	}
	if result.Status != SetupStatusReady || len(result.Checks) != 1 || len(result.Changes) != 4 {
		t.Fatalf("result = %#v", result)
	}
}

func TestSetupReconcilerStopsBeforeMutationWhenCapabilityFails(t *testing.T) {
	var calls []string
	reconciler, err := NewSetupReconciler(SetupOptions{
		Capabilities: setupCapabilitiesStub{calls: &calls, failed: true},
		Paths:        &setupStepStub{name: "private_paths", calls: &calls},
		Helper:       &setupStepStub{name: "host_helper", calls: &calls},
		Service:      &setupStepStub{name: "user_service", calls: &calls},
		Shared:       &setupStepStub{name: "shared_resources", calls: &calls},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := reconciler.Setup(context.Background())
	if !errors.Is(err, ErrSetupCapabilityUnavailable) {
		t.Fatalf("setup error = %v", err)
	}
	if result.Status != SetupStatusFailed {
		t.Fatalf("result = %#v", result)
	}
	for _, call := range calls {
		if len(call) >= 6 && call[:6] == "apply:" {
			t.Fatalf("mutation occurred after failed check: %v", calls)
		}
	}
}

func TestSetupReconcilerRepeatsWithoutDuplicateChanges(t *testing.T) {
	steps := []*setupStepStub{{name: "private_paths"}, {name: "host_helper"}, {name: "user_service"}, {name: "shared_resources"}}
	reconciler, err := NewSetupReconciler(SetupOptions{
		Capabilities: setupCapabilitiesStub{}, Paths: steps[0], Helper: steps[1], Service: steps[2], Shared: steps[3],
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := reconciler.Setup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := reconciler.Setup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for index := range first.Changes {
		if first.Changes[index].Status != SetupChangeApplied || second.Changes[index].Status != SetupChangeUnchanged {
			t.Fatalf("change %d: first=%#v second=%#v", index, first.Changes[index], second.Changes[index])
		}
	}
}

type setupCapabilitiesStub struct {
	calls  *[]string
	failed bool
}

func (stub setupCapabilitiesStub) Verify(context.Context) ([]SetupCheck, error) {
	if stub.calls != nil {
		*stub.calls = append(*stub.calls, "verify")
	}
	status := SetupCheckOK
	if stub.failed {
		status = SetupCheckFailed
	}
	return []SetupCheck{{Name: "docker_engine", Status: status, Message: "Docker is available"}}, nil
}

type setupStepStub struct {
	name       string
	privileged bool
	calls      *[]string
	applied    bool
}

func (stub *setupStepStub) Preview(context.Context) ([]SetupChange, error) {
	if stub.calls != nil {
		*stub.calls = append(*stub.calls, "preview:"+stub.name)
	}
	status := SetupChangePending
	if stub.applied {
		status = SetupChangeUnchanged
	}
	return []SetupChange{{Name: stub.name, Description: "Configure " + stub.name, Privileged: stub.privileged, Status: status}}, nil
}

func (stub *setupStepStub) Apply(context.Context) ([]SetupChange, error) {
	if stub.calls != nil {
		*stub.calls = append(*stub.calls, "apply:"+stub.name)
	}
	status := SetupChangeApplied
	if stub.applied {
		status = SetupChangeUnchanged
	}
	stub.applied = true
	return []SetupChange{{Name: stub.name, Description: "Configure " + stub.name, Privileged: stub.privileged, Status: status}}, nil
}
