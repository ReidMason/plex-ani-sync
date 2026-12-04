package anilist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	MaxBatch = 50

	defaultRetryAfter = time.Minute
	initialBackoff    = 30 * time.Second
	maxBackoff        = 15 * time.Minute
	userListQuery     = `query ($name: String) { MediaListCollection(userName: $name, type: ANIME) { lists { entries { status progress media { id episodes } } } } }`
	query             = `query ($ids: [Int], $perPage: Int) { Page(perPage: $perPage) { media(id_in: $ids, type: ANIME) { id episodes title { romaji english } } } }`
)

type Media struct {
	ID int
	// Episodes is nil while AniList doesn't know the total.
	Episodes     *int
	TitleRomaji  string
	TitleEnglish string
}

var (
	ErrUserNotFound = errors.New("anilist: user not found")
	ErrPrivateList  = errors.New("anilist: list is private")
	ErrUnavailable  = errors.New("anilist: unavailable")
)

// ListEntry is one item on a User's AniList list.
type ListEntry struct {
	MediaID  int
	Status   string
	Progress int
	// Episodes is nil while AniList doesn't know the total.
	Episodes *int
}

// ThrottledError means no request was sent because AniList must not be called before Until.
type ThrottledError struct{ Until time.Time }

func (e *ThrottledError) Error() string {
	return "anilist: requests paused until " + e.Until.Format(time.RFC3339)
}

type Options struct {
	URL  string
	HTTP *http.Client
	// Now defaults to time.Now.
	Now  func() time.Time
	Wait func(ctx context.Context, d time.Duration) error
	// RequestsPerMinute spaces requests evenly; zero means no spacing.
	RequestsPerMinute int
	// Logger defaults to discarding logs.
	Logger *slog.Logger
}

// Client shares one dispatcher across every request, so a 429 holds back all callers.
type Client struct {
	url     string
	http    *http.Client
	now     func() time.Time
	wait    func(ctx context.Context, d time.Duration) error
	spacing time.Duration
	logger  *slog.Logger

	mu          sync.Mutex
	nextSlot    time.Time
	queue       []*waiter
	pausedUntil time.Time
	failures    int
}

func New(o Options) *Client {
	c := &Client{url: o.URL, http: o.HTTP, now: o.Now, wait: o.Wait, logger: o.Logger}
	if c.logger == nil {
		c.logger = slog.New(slog.DiscardHandler)
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.wait == nil {
		c.wait = Sleep
	}
	if o.RequestsPerMinute > 0 {
		c.spacing = time.Minute / time.Duration(o.RequestsPerMinute)
	}
	return c
}

func (c *Client) pauseFor(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until := c.now().Add(d); until.After(c.pausedUntil) {
		c.pausedUntil = until
	}
}

func (c *Client) recordFailure() {
	c.mu.Lock()
	backoff := min(initialBackoff<<min(c.failures, 10), maxBackoff)
	c.failures++
	c.mu.Unlock()
	c.pauseFor(backoff)
}

func (c *Client) recordSuccess() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = 0
}

func parseRetryAfter(h string, now time.Time) time.Duration {
	if secs, err := strconv.Atoi(h); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(h); err == nil {
		return max(at.Sub(now), 0)
	}
	return defaultRetryAfter
}

// Fetch looks up Entries by AniList ID; IDs AniList doesn't know are absent from the result.
func (c *Client) Fetch(ctx context.Context, ids []int) ([]Media, error) {
	return c.fetch(ctx, background, ids)
}

// FetchInteractive is Fetch for a request a person is waiting on; it queues for a slot instead of failing when none is free.
func (c *Client) FetchInteractive(ctx context.Context, ids []int) ([]Media, error) {
	return c.fetch(ctx, interactive, ids)
}

func (c *Client) fetch(ctx context.Context, l lane, ids []int) ([]Media, error) {
	if len(ids) > MaxBatch {
		return nil, fmt.Errorf("anilist: %d ids exceeds batch size %d", len(ids), MaxBatch)
	}
	env, err := c.send(ctx, l, "", query, map[string]any{"ids": ids, "perPage": MaxBatch})
	if err != nil {
		return nil, err
	}
	if len(env.Errors) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, env.Errors[0].Message)
	}
	var data struct {
		Page struct {
			Media []struct {
				ID       int  `json:"id"`
				Episodes *int `json:"episodes"`
				Title    struct {
					Romaji  string `json:"romaji"`
					English string `json:"english"`
				} `json:"title"`
			} `json:"media"`
		} `json:"Page"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("anilist: %w", err)
	}
	out := make([]Media, 0, len(data.Page.Media))
	for _, m := range data.Page.Media {
		out = append(out, Media{ID: m.ID, Episodes: m.Episodes, TitleRomaji: m.Title.Romaji, TitleEnglish: m.Title.English})
	}
	return out, nil
}

// UserList reads a public user's anime list; it returns ErrUserNotFound or ErrPrivateList when it can't.
func (c *Client) UserList(ctx context.Context, username string) ([]ListEntry, error) {
	env, err := c.send(ctx, interactive, "", userListQuery, map[string]any{"name": username})
	if err != nil {
		return nil, err
	}
	for _, e := range env.Errors {
		switch e.Status {
		case http.StatusNotFound:
			return nil, ErrUserNotFound
		case http.StatusForbidden:
			return nil, ErrPrivateList
		}
	}
	if len(env.Errors) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, env.Errors[0].Message)
	}
	var data struct {
		Collection struct {
			Lists []struct {
				Entries []struct {
					Status   string `json:"status"`
					Progress int    `json:"progress"`
					Media    struct {
						ID       int  `json:"id"`
						Episodes *int `json:"episodes"`
					} `json:"media"`
				} `json:"entries"`
			} `json:"lists"`
		} `json:"MediaListCollection"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("anilist: %w", err)
	}
	out := []ListEntry{}
	for _, l := range data.Collection.Lists {
		for _, e := range l.Entries {
			out = append(out, ListEntry{MediaID: e.Media.ID, Status: e.Status, Progress: e.Progress, Episodes: e.Media.Episodes})
		}
	}
	return out, nil
}

type rateLimitedError struct{ retryAfter time.Duration }

func (e *rateLimitedError) Error() string { return "anilist: unexpected status 429" }

type envelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
		Status  int    `json:"status"`
		Path    []any  `json:"path"`
	} `json:"errors"`
}

// GraphQL errors come back in the envelope, not as an error.
func (c *Client) send(ctx context.Context, l lane, token, q string, vars map[string]any) (*envelope, error) {
	if err := c.acquire(ctx, l); err != nil {
		return nil, err
	}
	env, err := c.post(ctx, token, q, vars)
	var limited *rateLimitedError
	switch {
	case err == nil, errors.Is(err, ErrUnauthorised): // a rejected token means AniList answered, so it is not an outage
		c.recordSuccess()
	case errors.As(err, &limited):
		c.pauseFor(limited.retryAfter)
		err = fmt.Errorf("%w: %w", ErrUnavailable, err)
	case ctx.Err() == nil:
		c.recordFailure()
		err = fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return env, err
}

func (c *Client) post(ctx context.Context, token, q string, vars map[string]any) (*envelope, error) {
	payload, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &rateLimitedError{retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), c.now())}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrUnauthorised
	}
	var env envelope
	decodeErr := json.NewDecoder(resp.Body).Decode(&env)
	if resp.StatusCode != http.StatusOK && (decodeErr != nil || len(env.Errors) == 0) {
		return nil, fmt.Errorf("anilist: unexpected status %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("anilist: %w", decodeErr)
	}
	return &env, nil
}
