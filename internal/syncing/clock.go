package syncing

import (
	"context"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

// Clock is the app's source of time: the current instant and periodic ticks.
type Clock interface {
	Now() time.Time
	// Every calls fn each period d, never overlapping, until the returned stop func is called; stop waits for a running call.
	Every(d time.Duration, fn func()) (stop func())
	// Wait blocks for d, or returns ctx's error if it ends first.
	Wait(ctx context.Context, d time.Duration) error
}

// RealClock is the system clock.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) Wait(ctx context.Context, d time.Duration) error { return anilist.Sleep(ctx, d) }

func (RealClock) Every(d time.Duration, fn func()) func() {
	ticker := time.NewTicker(d)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				fn()
			}
		}
	})
	return func() {
		ticker.Stop()
		close(done)
		wg.Wait()
	}
}
