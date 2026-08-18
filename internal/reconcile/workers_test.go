package reconcile

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestWorkersRunUnrelatedEnvironmentsConcurrentlyWithinBound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan domain.ID, 3)
	release := make(chan struct{})
	var active atomic.Int32
	var maximum atomic.Int32
	workers, err := NewWorkers(ctx, 2, func(ctx context.Context, environmentID domain.ID) (bool, error) {
		current := active.Add(1)
		for current > maximum.Load() && !maximum.CompareAndSwap(maximum.Load(), current) {
		}
		started <- environmentID
		select {
		case <-ctx.Done():
		case <-release:
		}
		active.Add(-1)
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.ID{"environment-a", "environment-b", "environment-c"} {
		workers.Wake(id)
	}
	seen := map[domain.ID]bool{}
	for len(seen) < 2 {
		select {
		case id := <-started:
			seen[id] = true
		case <-time.After(time.Second):
			t.Fatal("two unrelated environments did not start concurrently")
		}
	}
	if maximum.Load() != 2 {
		t.Fatalf("maximum concurrency = %d, want 2", maximum.Load())
	}
	close(release)
	if !workers.WaitIdle(time.Second) {
		t.Fatal("workers did not become idle")
	}
}

func TestWorkersKeepSameEnvironmentInAcceptedOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var generations []int
	workers, err := NewWorkers(ctx, 4, func(context.Context, domain.ID) (bool, error) {
		mu.Lock()
		generations = append(generations, len(generations)+1)
		more := len(generations) < 3
		mu.Unlock()
		return more, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	workers.Wake("environment")
	workers.Wake("environment")
	if !workers.WaitIdle(time.Second) {
		t.Fatal("worker did not drain")
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(generations, []int{1, 2, 3}) {
		t.Fatalf("generation order = %v", generations)
	}
}

func TestResumeWakesEveryDurableEnvironment(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	processed := make(chan domain.ID, 2)
	workers, err := NewWorkers(ctx, 2, func(_ context.Context, id domain.ID) (bool, error) {
		processed <- id
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	source := recoverableSourceStub{ids: []domain.ID{"running", "queued"}}
	if err := Resume(ctx, workers, source); err != nil {
		t.Fatal(err)
	}
	if !workers.WaitIdle(time.Second) {
		t.Fatal("resumed workers did not become idle")
	}
	seen := map[domain.ID]bool{<-processed: true, <-processed: true}
	if !seen["running"] || !seen["queued"] {
		t.Fatalf("resumed environments = %v", seen)
	}
}

type recoverableSourceStub struct {
	ids []domain.ID
}

func (source recoverableSourceStub) RecoverableEnvironmentIDs(context.Context) ([]domain.ID, error) {
	return source.ids, nil
}
