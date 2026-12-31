package syncing

import (
	"context"
	"errors"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
)

// heldBackStatuses may be wrong while a Media Source is Unavailable, as the User may have been watching there.
var heldBackStatuses = map[string]string{listStatusPaused: "paused", listStatusDropped: "dropped"}

type unavailableSource struct {
	source      mediaSource
	cause       error
	needsSignIn bool
}

func (p SyncPlan) holdsBack(status string) bool {
	_, mayBeWrong := heldBackStatuses[status]
	return mayBeWrong && len(p.Unavailable) > 0
}

type unavailableJSON struct {
	mediaSourceJSON
	NeedsSignIn bool `json:"needsSignIn"`
}

func toUnavailableJSON(sources []unavailableSource) []unavailableJSON {
	out := make([]unavailableJSON, len(sources))
	for i, s := range sources {
		out[i] = unavailableJSON{mediaSourceJSON: s.source.toJSON(), NeedsSignIn: s.needsSignIn}
	}
	return out
}

// findExpiredSignIns asks plex.tv because a server rejects an expired sign-in and one it isn't shared with alike.
func (sy *syncer) findExpiredSignIns(ctx context.Context, userID int64, unavailable []unavailableSource) error {
	rejected := func(s unavailableSource) bool { return errors.Is(s.cause, media.ErrNoAccess) }
	var expired bool
	if slices.ContainsFunc(unavailable, rejected) {
		var err error
		if expired, err = sy.plex.RecheckSignIn(ctx, userID); err != nil {
			return err
		}
	}
	for i, s := range unavailable {
		unavailable[i].needsSignIn = lacksUsableSignIn(s.cause) || (rejected(s) && expired)
	}
	return nil
}

func lacksUsableSignIn(err error) bool {
	return errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn)
}
