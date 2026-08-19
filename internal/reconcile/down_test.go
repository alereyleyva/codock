package reconcile

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestDownVerifiesOwnershipBeforeWithdrawalAndPreservesIdentity(t *testing.T) {
	adapter := &downAdapterStub{}
	reconciler := NewDownReconciler(adapter)
	request := Request{InstallationID: "installation", EnvironmentID: "environment", ComposeProjectName: "project", Generation: 2}

	result, err := reconciler.Down(context.Background(), request, DownOptions{SourceAvailable: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"verify", "prepare", "withdraw", "verify", "compose", "persist"}; !reflect.DeepEqual(adapter.calls, want) {
		t.Fatalf("calls = %v, want %v", adapter.calls, want)
	}
	if result.Status != domain.EnvironmentStatusStopped || !result.AllocationsRetained || !reflect.DeepEqual(result.PreservedVolumes, []string{"project_data"}) {
		t.Fatalf("result = %#v", result)
	}
}

func TestDownRefusesAmbiguousOwnershipBeforeMutation(t *testing.T) {
	adapter := &downAdapterStub{verifyErr: errors.New("ambiguous ownership")}
	_, err := NewDownReconciler(adapter).Down(context.Background(), Request{InstallationID: "installation", EnvironmentID: "environment", ComposeProjectName: "project", Generation: 2}, DownOptions{SourceAvailable: true})
	if err == nil {
		t.Fatal("Down() error = nil")
	}
	if want := []string{"verify"}; !reflect.DeepEqual(adapter.calls, want) {
		t.Fatalf("calls = %v, want %v", adapter.calls, want)
	}
}

func TestDownUsesSourceLessCleanupWithoutDeletingVolumes(t *testing.T) {
	adapter := &downAdapterStub{}
	result, err := NewDownReconciler(adapter).Down(context.Background(), Request{InstallationID: "installation", EnvironmentID: "environment", ComposeProjectName: "project", Generation: 2}, DownOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"verify", "prepare", "withdraw", "verify", "source-less", "persist"}; !reflect.DeepEqual(adapter.calls, want) {
		t.Fatalf("calls = %v, want %v", adapter.calls, want)
	}
	if !reflect.DeepEqual(result.PreservedVolumes, []string{"project_data"}) {
		t.Fatalf("preserved volumes = %v", result.PreservedVolumes)
	}
}

type downAdapterStub struct {
	calls     []string
	verifyErr error
}

func (adapter *downAdapterStub) VerifyDownOwnership(context.Context, Request) error {
	adapter.calls = append(adapter.calls, "verify")
	return adapter.verifyErr
}

func (adapter *downAdapterStub) PrepareDown(context.Context, Request) (DownPlan, error) {
	adapter.calls = append(adapter.calls, "prepare")
	return DownPlan{PreservedVolumes: []string{"project_data"}}, nil
}

func (adapter *downAdapterStub) WithdrawEndpoints(context.Context, Request, DownPlan) error {
	adapter.calls = append(adapter.calls, "withdraw")
	return nil
}

func (adapter *downAdapterStub) ComposeDown(context.Context, Request, DownPlan) ([]string, error) {
	adapter.calls = append(adapter.calls, "compose")
	return []string{"container", "network"}, nil
}

func (adapter *downAdapterStub) SourceLessDown(context.Context, Request, DownPlan) ([]string, error) {
	adapter.calls = append(adapter.calls, "source-less")
	return []string{"container", "network"}, nil
}

func (adapter *downAdapterStub) PersistDown(context.Context, Request, DownResult) error {
	adapter.calls = append(adapter.calls, "persist")
	return nil
}
