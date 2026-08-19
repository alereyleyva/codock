package reconcile

import "context"

type ExternalPhaseRecorder interface {
	ObserveOperationCheckpoints(context.Context, Request) error
	BeginExternalPhase(context.Context, Request, string, bool) error
	CompleteExternalPhase(context.Context, Request, string) error
}

func observeOperationCheckpoints(ctx context.Context, adapter any, request Request) error {
	recorder, ok := adapter.(ExternalPhaseRecorder)
	if !ok || request.OperationID == "" {
		return nil
	}
	return recorder.ObserveOperationCheckpoints(ctx, request)
}

func beginExternalPhase(ctx context.Context, adapter any, request Request, phase string, ownershipVerified bool) error {
	recorder, ok := adapter.(ExternalPhaseRecorder)
	if !ok || request.OperationID == "" {
		return nil
	}
	return recorder.BeginExternalPhase(ctx, request, phase, ownershipVerified)
}

func completeExternalPhase(ctx context.Context, adapter any, request Request, phase string) error {
	recorder, ok := adapter.(ExternalPhaseRecorder)
	if !ok || request.OperationID == "" {
		return nil
	}
	return recorder.CompleteExternalPhase(ctx, request, phase)
}
