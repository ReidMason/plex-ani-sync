package httpadapter

import (
	"context"
	"sync"
)

// readTurns lets one whole Library at a time be read from each server, as reads that compete can each take too long to be answered.
type readTurns struct {
	mu      sync.Mutex
	servers map[string]chan struct{}
}

// take waits for the server's turn. The caller must call done when it has finished reading.
func (r *readTurns) take(ctx context.Context, serverURL string) (done func(), err error) {
	r.mu.Lock()
	if r.servers == nil {
		r.servers = map[string]chan struct{}{}
	}
	turn, ok := r.servers[serverURL]
	if !ok {
		turn = make(chan struct{}, 1)
		r.servers[serverURL] = turn
	}
	r.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
