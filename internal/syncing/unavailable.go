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

type outage struct {
	source      mediaSource
	err         error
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

func toUnavailableJSON(outages []outage) []unavailableJSON {
	out := make([]unavailableJSON, len(outages))
	for i, o := range outages {
		out[i] = unavailableJSON{mediaSourceJSON: o.source.toJSON(), NeedsSignIn: o.needsSignIn}
	}
	return out
}

// findExpiredSignIns asks plex.tv because a server rejects an expired sign-in and one it isn't shared with alike.
func (sy *syncer) findExpiredSignIns(ctx context.Context, userID int64, outages []outage) error {
	rejected := func(o outage) bool { return errors.Is(o.err, media.ErrNoAccess) }
	var expired bool
	if slices.ContainsFunc(outages, rejected) {
		var err error
		if expired, err = sy.plex.RecheckSignIn(ctx, userID); err != nil {
			return err
		}
	}
	for i, o := range outages {
		outages[i].needsSignIn = lacksUsableSignIn(o.err) || (rejected(o) && expired)
	}
	return nil
}

func lacksUsableSignIn(err error) bool {
	return errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn)
}
