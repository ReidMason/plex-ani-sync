package anilist

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// SaveChunkSize is how many entries one write request carries.
const SaveChunkSize = 25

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
		log := c.logger.With("chunk", start/SaveChunkSize+1, "chunks", (len(entries)+SaveChunkSize-1)/SaveChunkSize, "size", len(chunk))
		chunkOutcomes, err := c.saveChunk(ctx, token, chunk)
		outcomes = append(outcomes, chunkOutcomes...)
		switch {
		case err == nil:
			log.Info("anilist save chunk done", "failed", countFailed(chunkOutcomes))
		case errors.Is(err, ErrUnauthorised):
			log.Warn("anilist save chunk rejected token")
			return nil, err
		case IsThrottled(err):
			log.Warn("anilist save throttled", "not_attempted", len(entries)-start, "error", err)
			return append(outcomes, notAttempted(entries[start:])...), err
		case errors.Is(err, errNotSent) && ctx.Err() != nil:
			log.Warn("anilist save stopped by cancelled context", "not_attempted", len(entries)-start, "error", ctx.Err())
			return append(outcomes, notAttempted(entries[start:])...), ctx.Err()
		default:
			log.Error("anilist save chunk returned no outcomes", "error", err)
		}
	}
	return outcomes, nil
}

func (c *Client) saveChunk(ctx context.Context, token string, chunk []SaveEntry) ([]SaveOutcome, error) {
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
	env, err := c.send(ctx, interactive, token, q, vars)
	var limited *rateLimitedError
	switch {
	case err == nil:
	case errors.As(err, &limited):
		return nil, &ThrottledError{Until: c.now().Add(limited.retryAfter)}
	case errors.Is(err, ErrUnauthorised), errors.Is(err, errNotSent), IsThrottled(err):
		return nil, err
	default:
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

// IsThrottled reports whether err is or wraps a ThrottledError.
func IsThrottled(err error) bool {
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

func notAttempted(entries []SaveEntry) []SaveOutcome {
	out := make([]SaveOutcome, len(entries))
	for i, e := range entries {
		out[i] = SaveOutcome{MediaID: e.MediaID, Err: ErrNotAttempted}
	}
	return out
}

func countFailed(outcomes []SaveOutcome) int {
	n := 0
	for _, o := range outcomes {
		if o.Err != nil {
			n++
		}
	}
	return n
}
