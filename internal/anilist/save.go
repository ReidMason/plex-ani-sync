package anilist

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// SaveChunkSize is how many entries one write request carries.
	SaveChunkSize = 25

	// maxPacingWait is the longest gap worth sleeping through; a longer pause is throttling the caller should be told about.
	maxPacingWait = 5 * time.Second
)

// SaveEntry is the status and progress to write for one Entry on the User's list.
type SaveEntry struct {
	MediaID  int
	Status   string
	Progress int
}

// SaveOutcome is what happened to one SaveEntry.
type SaveOutcome struct {
	MediaID int
	// Err is nil when the entry was saved; ErrNotAttempted when throttling stopped it being sent.
	Err error
}

// ErrNotAttempted means the entry was never sent because AniList was throttling requests.
var ErrNotAttempted = errors.New("anilist: not attempted")

// SaveEntries writes entries with the User's token, one request per chunk, and reports each entry's own outcome.
// It returns ErrUnauthorised if AniList rejects the token, and a *ThrottledError beside the outcomes if throttling cut it short.
func (c *Client) SaveEntries(ctx context.Context, token string, entries []SaveEntry) ([]SaveOutcome, error) {
	outcomes := make([]SaveOutcome, 0, len(entries))
	for start := 0; start < len(entries); start += SaveChunkSize {
		chunk := entries[start:min(start+SaveChunkSize, len(entries))]
		chunkOutcomes, err := c.saveChunk(ctx, token, chunk)
		outcomes = append(outcomes, chunkOutcomes...)
		var throttled *ThrottledError
		switch {
		case err == nil:
		case errors.Is(err, ErrUnauthorised):
			return nil, err
		case errors.As(err, &throttled):
			for _, e := range entries[start:] {
				outcomes = append(outcomes, SaveOutcome{MediaID: e.MediaID, Err: ErrNotAttempted})
			}
			return outcomes, err
		default:
			// saveChunk folds every other error into per-entry outcomes, so there is nothing more to report.
		}
	}
	return outcomes, nil
}

func (c *Client) waitForSlot(ctx context.Context) {
	c.mu.Lock()
	wait := c.nextAllowedAt.Sub(c.now())
	c.mu.Unlock()
	if wait <= 0 || wait > maxPacingWait {
		return
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (c *Client) saveChunk(ctx context.Context, token string, chunk []SaveEntry) ([]SaveOutcome, error) {
	c.waitForSlot(ctx)
	var decl, fields []string
	vars := map[string]any{}
	for i, e := range chunk {
		decl = append(decl, fmt.Sprintf("$id%[1]d: Int, $status%[1]d: MediaListStatus, $progress%[1]d: Int", i))
		fields = append(fields, fmt.Sprintf("m%[1]d: SaveMediaListEntry(mediaId: $id%[1]d, status: $status%[1]d, progress: $progress%[1]d) { id }", i))
		vars[fmt.Sprintf("id%d", i)] = e.MediaID
		vars[fmt.Sprintf("status%d", i)] = e.Status
		vars[fmt.Sprintf("progress%d", i)] = e.Progress
	}
	q := "mutation (" + strings.Join(decl, ", ") + ") { " + strings.Join(fields, " ") + " }"
	env, err := c.sendAs(ctx, token, q, vars)
	var limited *rateLimitedError
	switch {
	case errors.As(err, &limited):
		return nil, &ThrottledError{Until: c.now().Add(limited.retryAfter)}
	case err != nil && (errors.Is(err, ErrUnauthorised) || isThrottled(err)):
		return nil, err
	case err != nil:
		return failAll(chunk, "AniList did not respond"), nil
	}
	reasons := map[string]string{}
	for _, e := range env.Errors {
		if len(e.Path) == 0 {
			return failAll(chunk, e.Message), nil
		}
		reasons[fmt.Sprint(e.Path[0])] = e.Message
	}
	out := make([]SaveOutcome, len(chunk))
	for i, e := range chunk {
		out[i] = SaveOutcome{MediaID: e.MediaID}
		if reason, failed := reasons[fmt.Sprintf("m%d", i)]; failed {
			out[i].Err = errors.New(reason)
		}
	}
	return out, nil
}

func isThrottled(err error) bool {
	var throttled *ThrottledError
	return errors.As(err, &throttled)
}

func failAll(chunk []SaveEntry, reason string) []SaveOutcome {
	out := make([]SaveOutcome, len(chunk))
	for i, e := range chunk {
		out[i] = SaveOutcome{MediaID: e.MediaID, Err: errors.New(reason)}
	}
	return out
}
