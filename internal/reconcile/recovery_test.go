package reconcile

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestRestoreAtStartupQueuesAndWakesEveryRetainedDesiredUpEnvironment(t *testing.T) {
	source := restorableSourceStub{ids: []domain.ID{"environment-a", "environment-b"}}
	var queued []domain.ID
	var woken []domain.ID
	err := RestoreAtStartup(context.Background(), source, func(_ context.Context, id domain.ID) (bool, error) {
		queued = append(queued, id)
		return id == "environment-a", nil
	}, func(id domain.ID) { woken = append(woken, id) })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(queued, source.ids) || !reflect.DeepEqual(woken, []domain.ID{"environment-a"}) {
		t.Fatalf("queued = %v, woken = %v", queued, woken)
	}
}

func TestRestoreAtStartupStopsBeforeWakeOnObservationFailure(t *testing.T) {
	want := errors.New("read retained state")
	err := RestoreAtStartup(context.Background(), restorableSourceStub{err: want}, func(context.Context, domain.ID) (bool, error) {
		return true, nil
	}, func(domain.ID) { t.Fatal("woke an unobserved environment") })
	if !errors.Is(err, want) {
		t.Fatalf("RestoreAtStartup() error = %v", err)
	}
}

type restorableSourceStub struct {
	ids []domain.ID
	err error
}

func (source restorableSourceStub) RestorableEnvironmentIDs(context.Context) ([]domain.ID, error) {
	return source.ids, source.err
}
