package server

import (
	"context"
	"sync"
)

type activeRun struct {
	writing bool
	done    chan struct{}
	plan    syncPlanJSON
	err     error
}

// runCoordinator lets one run per User happen at a time.
type runCoordinator struct {
	mu     sync.Mutex
	active map[int64]*activeRun
}

func newRunCoordinator() *runCoordinator {
	return &runCoordinator{active: map[int64]*activeRun{}}
}

// compute runs fn unless a plan is already being computed for the User, in which case it waits for that run until ctx ends.
// It reports false when a Sync is writing instead.
func (c *runCoordinator) compute(ctx context.Context, userID int64, fn func() (syncPlanJSON, error)) (syncPlanJSON, bool, error) {
	c.mu.Lock()
	if run, busy := c.active[userID]; busy {
		c.mu.Unlock()
		if run.writing {
			return syncPlanJSON{}, false, nil
		}
		select {
		case <-run.done:
			return run.plan, true, run.err
		case <-ctx.Done():
			return syncPlanJSON{}, true, ctx.Err()
		}
	}
	run := &activeRun{done: make(chan struct{})}
	c.active[userID] = run
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.active, userID)
		c.mu.Unlock()
		close(run.done)
	}()
	run.plan, run.err = fn()
	return run.plan, true, run.err
}

// write claims the User's run slot for a Sync and reports false when any run is in progress.
func (c *runCoordinator) write(userID int64) (release func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, busy := c.active[userID]; busy {
		return nil, false
	}
	c.active[userID] = &activeRun{writing: true}
	return func() {
		c.mu.Lock()
		delete(c.active, userID)
		c.mu.Unlock()
	}, true
}
