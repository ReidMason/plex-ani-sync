// Package webhooks receives the messages media servers send when something happens, and passes on those about a User's own watching.
package webhooks

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/ids"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type Event string

const (
	// FinishedPlay can also be a rewatch that was stopped partway.
	FinishedPlay       Event = "finished_play"
	PlayedStateChanged Event = "played_state_changed"
)

// Message is a hint that an Episode's watched state may have changed. Anyone with the address can send one, so read the server to learn what is true.
type Message struct {
	UserID        int64
	MediaSourceID int64
	Event         Event
	ItemID        string
	// ShowID is empty when the server didn't name one.
	ShowID string
	// SaysPlayed is only what the message claims.
	SaysPlayed bool
	ArrivedAt  time.Time
}

// Report is what a message says, in no particular server's format.
type Report struct {
	ServerID string
	// EventName is what the server calls it, for the log.
	EventName string
	// Event is empty for a kind that isn't needed.
	Event  Event
	Person Person
	ItemID string
	ShowID string
	// SaysPlayed is only set with an Event.
	SaysPlayed bool
	// Problem says what is wrong with a message that could be read, without quoting it.
	Problem string
	// Fields has the names of what was received. ServerField and PersonField are those the server and person were read from.
	Fields                   []string
	ServerField, PersonField string
}

// Person is who a message is about: the owner of the server, or somebody by ID. Both are empty when it doesn't say.
type Person struct {
	ID            string
	IsServerOwner bool
}

// Reader reads one kind of server's messages. Its errors must not quote the message.
type Reader func(body []byte) (Report, error)

type Options struct {
	Store        store.Store
	Box          *secretbox.Box
	MediaSources *mediasource.Service
	Readers      map[mediasource.Kind]Reader
	// BaseURL is what each Media Source's secret is added to.
	BaseURL string
	Now     func() time.Time
	Logger  *slog.Logger
}

type Service struct {
	Options
	subscribers []func(context.Context, Message)

	ctx    context.Context
	cancel context.CancelFunc
	done   sync.WaitGroup
	mu     sync.Mutex
	closed bool
	// waiting has an entry for each Media Source whose messages are being handled.
	waiting map[int64][]func(context.Context)
}

func New(o Options) *Service {
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{Options: o, ctx: ctx, cancel: cancel, waiting: map[int64][]func(context.Context){}}
}

// Subscribe adds a function that gets each Message that is passed on, in the order they arrived from each Media Source.
// Call it before any message can arrive. The function must return quickly, as the Media Source's next message waits for it. Its context ends when the app stops, and carries a logger with the message's ID.
func (s *Service) Subscribe(fn func(context.Context, Message)) {
	s.subscribers = append(s.subscribers, fn)
}

// Close drops the messages that are still waiting.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.done.Wait()
}

// Address is where a server sends its messages, as shown to its User.
type Address struct {
	// URL is nil when the stored one can't be decrypted, and then only replacing it helps.
	URL           *string    `json:"url"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
}

// Address makes one if the Media Source has none yet. It returns store.ErrNotFound when the Media Source is not the user's.
func (s *Service) Address(ctx context.Context, userID, sourceID int64) (Address, error) {
	saved, err := s.Store.WebhookAddress(ctx, sourceID, userID)
	if errors.Is(err, store.ErrNotFound) {
		if saved, err = s.addMissing(ctx, userID, sourceID); err != nil {
			return Address{}, err
		}
	}
	if err != nil {
		return Address{}, err
	}
	out := Address{LastMessageAt: saved.LastMessageAt}
	secret, err := s.Box.Open(saved.Encrypted)
	if err != nil {
		s.Logger.Warn("webhook address can't be decrypted", "media_source_id", sourceID)
		return out, nil
	}
	url := s.BaseURL + string(secret)
	out.URL = &url
	return out, nil
}

func (s *Service) addMissing(ctx context.Context, userID, sourceID int64) (store.WebhookAddress, error) {
	_, hash, sealed, err := s.newSecret()
	if err != nil {
		return store.WebhookAddress{}, err
	}
	if err := s.Store.InsertWebhookAddressIfMissing(ctx, sourceID, userID, hash, sealed); err != nil {
		return store.WebhookAddress{}, err
	}
	return s.Store.WebhookAddress(ctx, sourceID, userID)
}

// ReplaceAddress makes the old one unknown at once. It fails like Address.
func (s *Service) ReplaceAddress(ctx context.Context, userID, sourceID int64) (Address, error) {
	secret, hash, sealed, err := s.newSecret()
	if err != nil {
		return Address{}, err
	}
	replaced, err := s.Store.ReplaceWebhookAddress(ctx, sourceID, userID, hash, sealed)
	if err != nil {
		return Address{}, err
	}
	if !replaced {
		return Address{}, store.ErrNotFound
	}
	s.Logger.Info("webhook address replaced", "user_id", userID, "media_source_id", sourceID)
	url := s.BaseURL + secret
	return Address{URL: &url}, nil
}

func (s *Service) newSecret() (secret string, hash, sealed []byte, err error) {
	secret = ids.Random()
	sealed, err = s.Box.Seal([]byte(secret))
	return secret, ids.Hash(secret), sealed, err
}
