package syncing

import (
	"context"
	"sync"
	"time"
)

// ActiveMirror is a Mirror Plan being made, a Mirror running, or the servers being read for the starting point of one.
type ActiveMirror struct {
	Kind      ActiveMirrorKind `json:"kind"`
	StartedAt time.Time        `json:"startedAt"`
}

type ActiveMirrorKind string

const (
	ActiveMirrorPlan ActiveMirrorKind = "plan"
	ActiveMirrorRun  ActiveMirrorKind = "mirror"
	// ActiveMirrorStartingPoint only reads the servers.
	ActiveMirrorStartingPoint ActiveMirrorKind = "starting_point"
)

// BackupRun is Backups being made, of every Media Source and Tracker unless it names one.
type BackupRun struct {
	StartedAt time.Time `json:"startedAt"`
	BackupTarget
}

// RestoreRun is a Restore Plan being made or applied.
type RestoreRun struct {
	Kind      RestoreRunKind `json:"kind"`
	StartedAt time.Time      `json:"startedAt"`
}

type RestoreRunKind string

const (
	RestoreRunPlan  RestoreRunKind = "plan"
	RestoreRunApply RestoreRunKind = "apply"
)

// reportedRun is what a page shows of an exclusive run. It is empty for a sync.
type reportedRun struct {
	mirror  *ActiveMirror
	backup  *BackupRun
	restore *RestoreRun
}

type activeRun struct {
	exclusive bool
	reported  reportedRun
	done      chan struct{}
	plan      SyncPlan
	err       error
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
	defer c.end(userID, run)
	run.plan, run.err = fn()
	return run.plan, true, run.err
}

// exclusive keeps every other run for the User out until release is called; ok=false means one is already active.
func (c *runCoordinator) exclusive(userID int64, reported reportedRun) (release func(), ok bool) {
	t, ok := c.takeTurn(userID, reported)
	return t.end, ok
}

// turn is an exclusive run made up of several parts.
type turn struct {
	coordinator *runCoordinator
	userID      int64
	run         *activeRun
}

func (c *runCoordinator) takeTurn(userID int64, reported reportedRun) (t turn, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, busy := c.active[userID]; busy {
		return turn{}, false
	}
	t = turn{coordinator: c, userID: userID, run: &activeRun{exclusive: true, reported: reported, done: make(chan struct{})}}
	c.active[userID] = t.run
	return t, true
}

func (t turn) report(reported reportedRun) {
	t.coordinator.mu.Lock()
	defer t.coordinator.mu.Unlock()
	t.run.reported = reported
}

// end does nothing once compute has ended it.
func (t turn) end() { t.coordinator.end(t.userID, t.run) }

// compute is the last part of a turn. Other callers can join it, like any sync.
func (t turn) compute(fn func() (SyncPlan, error)) (SyncPlan, bool, error) {
	c, last := t.coordinator, &activeRun{done: make(chan struct{})}
	c.mu.Lock()
	c.active[t.userID] = last
	c.mu.Unlock()
	close(t.run.done)
	return c.execute(t.userID, last, fn)
}

func (c *runCoordinator) end(userID int64, run *activeRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[userID] == run {
		delete(c.active, userID)
		close(run.done)
	}
}

// awaitIdle waits until the User has no active run, or returns ctx's error.
func (c *runCoordinator) awaitIdle(ctx context.Context, userID int64) error {
	for {
		c.mu.Lock()
		run, busy := c.active[userID]
		c.mu.Unlock()
		if !busy {
			return ctx.Err()
		}
		select {
		case <-run.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// awaitAll waits until nobody has an active run. It is for stopping, once no more can start.
func (c *runCoordinator) awaitAll() {
	for run := c.any(); run != nil; run = c.any() {
		<-run.done
	}
}

func (c *runCoordinator) any() *activeRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, run := range c.active {
		return run
	}
	return nil
}

func (c *runCoordinator) reported(userID int64) reportedRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	if run, busy := c.active[userID]; busy {
		return run.reported
	}
	return reportedRun{}
}
