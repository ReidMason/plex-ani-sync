package syncing

import (
	"context"
	"errors"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// heldBackStatuses may be wrong while a Media Source is Unavailable, as the User may have been watching there.
var heldBackStatuses = map[string]string{listStatusPaused: "paused", listStatusDropped: "dropped"}

type unavailableSource struct {
	source      store.MediaSource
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
		out[i] = unavailableJSON{mediaSourceJSON: toMediaSourceJSON(s.source), NeedsSignIn: s.needsSignIn}
	}
	return out
}

// findExpiredSignIns rechecks sign-ins because a server rejects an expired one and one it isn't shared with alike.
func (sy *syncer) findExpiredSignIns(ctx context.Context, userID int64, unavailable []unavailableSource) error {
	var rejected []store.MediaSource
	for _, s := range unavailable {
		if errors.Is(s.cause, media.ErrNoAccess) {
			rejected = append(rejected, s.source)
		}
	}
	expired, err := sy.mediaSources.RecheckSignIns(ctx, userID, rejected)
	if err != nil {
		return err
	}
	for i, s := range unavailable {
		unavailable[i].needsSignIn = lacksUsableSignIn(s.cause) || expired[s.source.ID]
	}
	return nil
}

func lacksUsableSignIn(err error) bool {
	var signIn mediasource.SignInError
	return errors.As(err, &signIn)
}

func isUnknownKind(err error) bool {
	var unknown mediasource.UnknownKindError
	return errors.As(err, &unknown)
}
