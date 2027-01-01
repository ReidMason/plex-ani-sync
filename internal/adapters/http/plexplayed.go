package httpadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

// A GET that gets no answer on a reused connection is sent again by net/http, which would play the episode twice.
func newSendOnceClient() *http.Client {
	client := newMediaServerClient()
	if transport, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = transport.Clone()
		transport.DisableKeepAlives = true
		client.Transport = transport
	}
	return client
}

func (s *Source) PlayState(ctx context.Context, conn media.Connection, itemID string) (media.PlayState, error) {
	path := "/library/metadata/" + url.PathEscape(itemID)
	found, err := getContainer[itemsPage[leaf]](ctx, s, conn, path+"?includeGuids=1", nil)
	if err != nil {
		return media.PlayState{}, err
	}
	if len(found.Metadata) != 1 || found.Metadata[0].RatingKey != itemID {
		return media.PlayState{}, fmt.Errorf("%w: GET %s returned another item", plex.ErrNotPlexServer, path)
	}
	held := found.Metadata[0].episode().Copies[0]
	return media.PlayState{Played: held.Watched, LastPlayedAt: held.LastWatchedAt}, nil
}

func (s *Source) MarkPlayed(ctx context.Context, conn media.Connection, itemID string) (*time.Time, error) {
	err := s.sendMark(ctx, conn, "/:/scrobble", itemID)
	if errors.Is(err, media.ErrNoAccess) {
		return nil, err
	}
	state, readErr := s.PlayState(ctx, conn, itemID)
	if state.Played {
		return state.LastPlayedAt, nil
	}
	return nil, whyUnplayed(err, readErr)
}

func (s *Source) MarkUnplayed(ctx context.Context, conn media.Connection, itemID string) error {
	err := s.sendMark(ctx, conn, "/:/unscrobble", itemID)
	if errors.Is(err, media.ErrNoAccess) {
		return err
	}
	state, readErr := s.PlayState(ctx, conn, itemID)
	if readErr == nil && !state.Played {
		return nil
	}
	return whyUnchanged(err, readErr, errStillPlayed)
}

func (s *Source) sendMark(ctx context.Context, conn media.Connection, path, itemID string) error {
	query := url.Values{"key": {itemID}, "identifier": {"com.plexapp.plugins.library"}}
	resp, err := s.get(ctx, s.client.sendOnce, conn, path+"?"+query.Encode(), nil)
	if err == nil {
		resp.Body.Close()
	}
	return err
}
