package syncing

import (
	"context"
	"sync"
	"time"
)

// MirrorRun is a Mirror Plan being made or applied.
type MirrorRun struct {
	Kind      MirrorRunKind `json:"kind"`
	StartedAt time.Time     `json:"startedAt"`
}

type MirrorRunKind string

const (
	MirrorRunPlan  MirrorRunKind = "plan"
	MirrorRunApply MirrorRunKind = "apply"
)

type activeRun struct {
	exclusive bool
	// mirror is nil for a sync.
	mirror *MirrorRun
	done   chan struct{}
	plan   SyncPlan
	err    error
}

type runCoordinator struct {
	mu     sync.Mutex
	active map[int64]*activeRun
}

func newRunCoordinator() *runCoordinator {
	return &runCoordinator{active: map[int64]*activeRun{}}
}

// tryCompute runs fn only when no run is active for the User; ok=false means one already is.
func (c *runCoordinator) tryCompute(userID int64, fn func() (SyncPlan, error)) (plan SyncPlan, ok bool, err error) {
	c.mu.Lock()
	if _, busy := c.active[userID]; busy {
		c.mu.Unlock()
		return SyncPlan{}, false, nil
	}
	run := &activeRun{done: make(chan struct{})}
	c.active[userID] = run
	c.mu.Unlock()
	return c.execute(userID, run, fn)
}

// compute joins a plan already being computed for the User, waiting only until ctx ends; false means an exclusive run is active.
func (c *runCoordinator) compute(ctx context.Context, userID int64, fn func() (SyncPlan, error)) (SyncPlan, bool, error) {
	c.mu.Lock()
	if run, busy := c.active[userID]; busy {
		c.mu.Unlock()
		if run.exclusive {
			return SyncPlan{}, false, nil
		}
		select {
		case <-run.done:
			return run.plan, true, run.err
		case <-ctx.Done():
			return SyncPlan{}, true, ctx.Err()
		}
	}
	run := &activeRun{done: make(chan struct{})}
	c.active[userID] = run
	c.mu.Unlock()
	return c.execute(userID, run, fn)
}

func (c *runCoordinator) execute(userID int64, run *activeRun, fn func() (SyncPlan, error)) (SyncPlan, bool, error) {
	defer func() {
		c.mu.Lock()
		delete(c.active, userID)
		c.mu.Unlock()
		close(run.done)
	}()
	run.plan, run.err = fn()
	return run.plan, true, run.err
}

// exclusive keeps every other run for the User out until release is called; ok=false means one is already active. mirror is nil for a sync.
func (c *runCoordinator) exclusive(userID int64, mirror *MirrorRun) (release func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, busy := c.active[userID]; busy {
		return nil, false
	}
	c.active[userID] = &activeRun{exclusive: true, mirror: mirror}
	return func() {
		c.mu.Lock()
		delete(c.active, userID)
		c.mu.Unlock()
	}, true
}

func (c *runCoordinator) mirrorRun(userID int64) *MirrorRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	if run, busy := c.active[userID]; busy {
		return run.mirror
	}
	return nil
}
