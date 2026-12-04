package anilist

import (
	"context"
	"errors"
	"time"
)

const maxInteractiveWait = 30 * time.Second

type lane int

const (
	background lane = iota
	interactive
)

var errNotSent = errors.New("anilist: request not sent")

// Sleep blocks for d, or returns ctx's error if it ends first.
func Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waiter is an interactive request queued for a slot; wake interrupts its current wait so it can re-read its place.
type waiter struct{ wake context.CancelFunc }

// acquire returns once the caller may send a request, or with a *ThrottledError saying when AniList may be called again.
// A cancelled ctx is reported wrapping errNotSent.
func (c *Client) acquire(ctx context.Context, l lane) error {
	if l == background {
		return c.acquireBackground()
	}
	w := &waiter{}
	for {
		wait, wctx, err := c.turn(ctx, w)
		if err != nil {
			return err
		}
		if wctx == nil {
			return nil
		}
		_ = c.wait(wctx, wait)
		w.wake()
	}
}

func (c *Client) acquireBackground() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if free := c.slotAt(now, len(c.queue)); free.After(now) {
		return &ThrottledError{Until: free}
	}
	c.nextSlot = now.Add(c.spacing)
	return nil
}

// turn takes w's slot when it is due, and otherwise says how long to wait, on a context that ends early if the queue shifts.
func (c *Client) turn(ctx context.Context, w *waiter) (time.Duration, context.Context, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		c.leaveLocked(w)
		return 0, nil, errors.Join(errNotSent, err)
	}
	if !c.queued(w) {
		c.queue = append(c.queue, w)
	}
	now := c.now()
	slot := c.slotAt(now, c.position(w))
	if slot.Sub(now) > maxInteractiveWait {
		c.leaveLocked(w)
		until := slot
		if c.pausedUntil.Sub(now) > maxInteractiveWait {
			until = c.pausedUntil
		}
		c.logger.Warn("anilist request throttled", "until", until, "queued", len(c.queue), "wait", slot.Sub(now).Round(time.Second))
		return 0, nil, &ThrottledError{Until: until}
	}
	if !slot.After(now) {
		c.leaveLocked(w)
		c.nextSlot = now.Add(c.spacing)
		return 0, nil, nil
	}
	wctx, wake := context.WithCancel(ctx)
	w.wake = wake
	return slot.Sub(now), wctx, nil
}

func (c *Client) leaveLocked(w *waiter) {
	i := c.position(w)
	if i == len(c.queue) {
		return
	}
	c.queue = append(c.queue[:i], c.queue[i+1:]...)
	for _, behind := range c.queue[i:] {
		if behind.wake != nil {
			behind.wake()
		}
	}
}

func (c *Client) queued(w *waiter) bool { return c.position(w) < len(c.queue) }

func (c *Client) position(w *waiter) int {
	for i, q := range c.queue {
		if q == w {
			return i
		}
	}
	return len(c.queue)
}

// slotAt is when the request at queue position i may be sent.
func (c *Client) slotAt(now time.Time, i int) time.Time {
	base := now
	for _, t := range []time.Time{c.pausedUntil, c.nextSlot} {
		if t.After(base) {
			base = t
		}
	}
	return base.Add(time.Duration(i) * c.spacing)
}
