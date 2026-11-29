package anilist

import (
	"context"
	"time"
)

// maxInteractiveWait is the longest an interactive request queues for its slot before being told to try again later.
const maxInteractiveWait = 30 * time.Second

type lane int

const (
	// background requests fail fast when no slot is free.
	background lane = iota
	// interactive requests queue for their slot, in arrival order, ahead of background ones.
	interactive
)

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// acquire returns once the caller may send a request, or with a *ThrottledError saying when AniList may be called again.
func (c *Client) acquire(ctx context.Context, l lane) error {
	if l == background {
		return c.acquireBackground()
	}
	deadline := c.now().Add(maxInteractiveWait)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		slot, prev, err := c.reserveSlot(deadline)
		if err != nil {
			return err
		}
		if wait := slot.Sub(c.now()); wait > 0 {
			if err := c.wait(ctx, wait); err != nil {
				c.release(slot, prev)
				return err
			}
		}
		if !c.paused() {
			return nil
		}
	}
}

func (c *Client) acquireBackground() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if free := c.firstFree(); free.After(now) {
		return &ThrottledError{Until: free}
	}
	c.nextSlot = now.Add(c.spacing)
	return nil
}

func (c *Client) reserveSlot(deadline time.Time) (slot, prev time.Time, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	slot = c.firstFree()
	if now := c.now(); now.After(slot) {
		slot = now
	}
	if slot.After(deadline) {
		return time.Time{}, time.Time{}, &ThrottledError{Until: slot}
	}
	prev = c.nextSlot
	c.nextSlot = slot.Add(c.spacing)
	return slot, prev, nil
}

// release gives back a slot nobody used, unless later requests have queued behind it.
func (c *Client) release(slot, prev time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nextSlot.Equal(slot.Add(c.spacing)) {
		c.nextSlot = prev
	}
}

func (c *Client) paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pausedUntil.After(c.now())
}

func (c *Client) firstFree() time.Time {
	if c.pausedUntil.After(c.nextSlot) {
		return c.pausedUntil
	}
	return c.nextSlot
}
