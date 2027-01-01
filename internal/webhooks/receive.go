package webhooks

import (
	"cmp"
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/ids"
	"github.com/ReidMason/plex-ani-sync/internal/logging"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	messageIDLength = 12
	// A Show marked as played can send over a thousand at once.
	maxWaiting = 5000

	serverIDReusedFor = time.Hour
	// A server can be replaced by another at the same address.
	serverIDRecheckedAfter = time.Minute
)

const (
	ignoredMalformed       = "malformed"
	ignoredWrongServer     = "wrong server"
	ignoredServerUnknown   = "server could not be checked"
	ignoredEvent           = "kind of event not needed"
	ignoredAnotherPerson   = "another person"
	ignoredPersonUnclear   = "person not clear"
	ignoredAddressReplaced = "address replaced or removed"
	ignoredTooMany         = "too many waiting"
	ignoredInternal        = "internal error"
)

// Source is the Media Source an address belongs to.
type Source struct {
	src         store.OwnedMediaSource
	addressHash []byte
}

// Find returns store.ErrNotFound for an address that isn't in use.
func (s *Service) Find(ctx context.Context, secret string) (Source, error) {
	hash := ids.Hash(secret)
	src, err := s.Store.MediaSourceByWebhookAddress(ctx, hash)
	return Source{src: src, addressHash: hash}, err
}

// Receive handles a message in the background. A nil body is one that couldn't be read.
func (s *Service) Receive(source Source, body []byte) {
	logger := s.Logger.With("message_id", ids.Random()[:messageIDLength], "media_source_id", source.src.ID, "kind", source.src.Kind)
	arrivedAt := s.Now()
	report, err := s.read(source, body)
	if err != nil {
		report.Problem = err.Error()
		logOutcome(logger, report, ignoredMalformed)
		return
	}
	queued := s.queue(source.src.ID, func(ctx context.Context) {
		ctx = logging.With(ctx, logger)
		defer func() {
			if recover() != nil {
				// The value could quote the message.
				logger.Error("webhook message failed", "stack", string(debug.Stack()))
			}
		}()
		logOutcome(logger, report, s.handle(ctx, source, report, arrivedAt))
	})
	if !queued {
		logOutcome(logger, report, ignoredTooMany)
	}
}

func (s *Service) read(source Source, body []byte) (Report, error) {
	read, ok := s.Readers[mediasource.Kind(source.src.Kind)]
	if !ok {
		return Report{}, mediasource.UnknownKindError{Kind: mediasource.Kind(source.src.Kind)}
	}
	return read(body)
}

func (s *Service) queue(sourceID int64, handle func(context.Context)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	waiting, running := s.waiting[sourceID]
	if s.closed || len(waiting) >= maxWaiting {
		return false
	}
	s.waiting[sourceID] = append(waiting, handle)
	if !running {
		s.done.Go(func() { s.handleWaiting(sourceID) })
	}
	return true
}

func (s *Service) handleWaiting(sourceID int64) {
	for {
		s.mu.Lock()
		waiting := s.waiting[sourceID]
		if len(waiting) == 0 || s.closed {
			delete(s.waiting, sourceID)
			s.mu.Unlock()
			return
		}
		s.waiting[sourceID] = waiting[1:]
		s.mu.Unlock()
		waiting[0](s.ctx)
	}
}

// handle returns why the message was ignored, or nothing if it was passed on.
func (s *Service) handle(ctx context.Context, source Source, report Report, arrivedAt time.Time) (ignored string) {
	if ignored := s.checkServer(ctx, source, report); ignored != "" {
		return ignored
	}
	recorded, err := s.Store.RecordWebhookMessage(ctx, source.addressHash, arrivedAt)
	switch {
	case err != nil:
		logging.From(ctx, s.Logger).Error("webhook message time not saved", "error", err)
		return ignoredInternal
	case !recorded:
		return ignoredAddressReplaced
	case report.Problem != "":
		return ignoredMalformed
	case report.Event == "":
		return ignoredEvent
	}
	if ignored := s.checkPerson(ctx, source, report); ignored != "" {
		return ignored
	}
	for _, pass := range s.subscribers {
		pass(ctx, Message{
			UserID: source.src.UserID, MediaSourceID: source.src.ID, Event: report.Event,
			ItemID: report.ItemID, ShowID: report.ShowID, SaysPlayed: report.SaysPlayed, ArrivedAt: arrivedAt,
		})
	}
	return ""
}

func (s *Service) checkServer(ctx context.Context, source Source, report Report) (ignored string) {
	for _, maxAge := range []time.Duration{serverIDReusedFor, serverIDRecheckedAfter} {
		id, err := s.MediaSources.ServerID(ctx, source.src.MediaSource, maxAge)
		if err != nil {
			return ignoredServerUnknown
		}
		if strings.EqualFold(id, report.ServerID) {
			return ""
		}
	}
	return ignoredWrongServer
}

func (s *Service) checkPerson(ctx context.Context, source Source, report Report) (ignored string) {
	isViewer := false
	switch {
	case report.Person.IsServerOwner:
		owns, err := s.MediaSources.OwnsServer(ctx, source.src.UserID, source.src.MediaSource, report.ServerID)
		if err != nil {
			return ignoredPersonUnclear
		}
		isViewer = owns
	case report.Person.ID == "":
		return ignoredPersonUnclear
	default:
		id, err := s.MediaSources.ViewerID(ctx, source.src.UserID, source.src.MediaSource)
		if err != nil || id == "" {
			return ignoredPersonUnclear
		}
		isViewer = strings.EqualFold(id, report.Person.ID)
	}
	if !isViewer {
		return ignoredAnotherPerson
	}
	return ""
}

func logOutcome(logger *slog.Logger, report Report, ignored string) {
	attrs := []any{"event", cmp.Or(report.EventName, "unknown"), "passed_on", ignored == ""}
	if ignored != "" {
		attrs = append(attrs, "reason", ignored)
	}
	if report.Problem != "" {
		attrs = append(attrs, "problem", report.Problem)
	}
	logger.Info("webhook message", attrs...)
	logger.Debug("webhook message fields", "fields", report.Fields, "server_field", report.ServerField, "person_field", report.PersonField)
}
