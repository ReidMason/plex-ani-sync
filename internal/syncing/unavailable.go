package syncing

import (
	"errors"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
)

// heldBackStatuses may be wrong while a Media Source is Unavailable, as the User may have been watching there.
var heldBackStatuses = map[string]string{listStatusPaused: "paused", listStatusDropped: "dropped"}

type outage struct {
	source mediaSource
	err    error
}

type unavailableJSON struct {
	mediaSourceJSON
	NeedsSignIn bool `json:"needsSignIn"`
}

func toUnavailableJSON(outages []outage) []unavailableJSON {
	out := make([]unavailableJSON, len(outages))
	for i, o := range outages {
		out[i] = unavailableJSON{mediaSourceJSON: o.source.toJSON(), NeedsSignIn: lacksUsableSignIn(o.err) || errors.Is(o.err, media.ErrNoAccess)}
	}
	return out
}

func lacksUsableSignIn(err error) bool {
	return errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn)
}
