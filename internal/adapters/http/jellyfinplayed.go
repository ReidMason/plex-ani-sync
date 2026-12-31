package httpadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// Jellyfin takes a date without a zone as its own local time.
const jellyfinDate = "2006-01-02T15:04:05.0000000Z"

func (c *JellyfinServer) MarkPlayed(ctx context.Context, serverURL string, s jellyfin.SignIn, itemID string, playedAt *time.Time) (*time.Time, error) {
	state, err := c.sendPlayed(ctx, serverURL, s, itemID, playedAt)
	if err == nil || errors.Is(err, media.ErrNoAccess) {
		return state.playedAt(), err
	}
	readBack, readErr := c.userData(ctx, serverURL, s, itemID)
	switch {
	case errors.Is(readErr, media.ErrItemGone):
		return nil, readErr
	case readBack.isPlayed():
		return readBack.playedAt(), nil
	case readErr != nil, errors.Is(err, media.ErrUnreachable):
		return nil, fmt.Errorf("%w: %w", media.ErrUnconfirmed, err)
	}
	return nil, err
}

func (c *JellyfinServer) PlayState(ctx context.Context, serverURL string, s jellyfin.SignIn, itemID string) (media.PlayState, error) {
	state, err := c.userData(ctx, serverURL, s, itemID)
	return media.PlayState{Played: state.isPlayed(), LastPlayedAt: state.playedAt()}, err
}

func (c *JellyfinServer) sendPlayed(ctx context.Context, serverURL string, s jellyfin.SignIn, itemID string, playedAt *time.Time) (*jellyfinUserData, error) {
	query := url.Values{"userId": {s.UserID}}
	if playedAt != nil {
		query.Set("datePlayed", playedAt.UTC().Format(jellyfinDate))
	}
	resp, err := c.send(ctx, http.MethodPost, serverURL, "/UserPlayedItems/"+url.PathEscape(itemID)+"?"+query.Encode(), c.authorization(s.DeviceID, s.Token), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, jellyfin.ErrSignInRejected
	case http.StatusForbidden:
		return nil, media.ErrNoAccess
	}
	var state jellyfinUserData
	if err := decodeJellyfin(resp, &state); err != nil {
		return nil, err
	}
	if !state.isPlayed() {
		return nil, fmt.Errorf("%w: the item is not played after marking it", jellyfin.ErrNotJellyfin)
	}
	return &state, nil
}

func (c *JellyfinServer) userData(ctx context.Context, serverURL string, s jellyfin.SignIn, itemID string) (*jellyfinUserData, error) {
	found, err := c.items(ctx, serverURL, s, "/Items", url.Values{"ids": {itemID}, "enableUserData": {"true"}})
	if err != nil {
		return nil, err
	}
	if len(found.Items) == 0 {
		return nil, media.ErrItemGone
	}
	if len(found.Items) > 1 || found.Items[0].ID != itemID || found.Items[0].UserData == nil {
		return nil, fmt.Errorf("%w: the item has no watched state", jellyfin.ErrNotJellyfin)
	}
	return found.Items[0].UserData, nil
}
