package reconcile

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

type EnvironmentProcessor func(context.Context, domain.ID) (bool, error)

type Workers struct {
	ctx       context.Context
	limit     chan struct{}
	process   EnvironmentProcessor
	mu        sync.Mutex
	active    map[domain.ID]*workerState
	waitGroup sync.WaitGroup
}

type workerState struct {
	wake bool
}

func NewWorkers(ctx context.Context, maximum int, process EnvironmentProcessor) (*Workers, error) {
	if ctx == nil || maximum <= 0 || process == nil {
		return nil, errors.New("worker context, positive concurrency, and processor are required")
	}
	return &Workers{ctx: ctx, limit: make(chan struct{}, maximum), process: process, active: make(map[domain.ID]*workerState)}, nil
}

func (workers *Workers) Wake(environmentID domain.ID) {
	if workers == nil || environmentID == "" || workers.ctx.Err() != nil {
		return
	}
	workers.mu.Lock()
	if current := workers.active[environmentID]; current != nil {
		current.wake = true
		workers.mu.Unlock()
		return
	}
	state := new(workerState)
	workers.active[environmentID] = state
	workers.waitGroup.Add(1)
	workers.mu.Unlock()
	go workers.run(environmentID, state)
}

func (workers *Workers) run(environmentID domain.ID, state *workerState) {
	defer workers.waitGroup.Done()
	select {
	case workers.limit <- struct{}{}:
		defer func() { <-workers.limit }()
	case <-workers.ctx.Done():
		workers.remove(environmentID, state)
		return
	}
	for workers.ctx.Err() == nil {
		more, _ := workers.process(workers.ctx, environmentID)
		workers.mu.Lock()
		if more {
			state.wake = false
			workers.mu.Unlock()
			continue
		}
		if state.wake {
			state.wake = false
			workers.mu.Unlock()
			continue
		}
		delete(workers.active, environmentID)
		workers.mu.Unlock()
		return
	}
	workers.remove(environmentID, state)
}

func (workers *Workers) remove(environmentID domain.ID, state *workerState) {
	workers.mu.Lock()
	if workers.active[environmentID] == state {
		delete(workers.active, environmentID)
	}
	workers.mu.Unlock()
}

func (workers *Workers) WaitIdle(timeout time.Duration) bool {
	if workers == nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		workers.mu.Lock()
		idle := len(workers.active) == 0
		workers.mu.Unlock()
		if idle {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
}
