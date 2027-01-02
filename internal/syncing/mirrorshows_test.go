package syncing

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestOnlyWhatIsRememberedOfTheSameAccountMakesAMessageKnown(t *testing.T) {
	t.Parallel()
	alice := store.MirrorItemOwner{ServerIdentity: "server", AccountID: "alice"}
	outstandingSince := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		change func(*store.MirrorItem)
		want   bool
	}{
		"the same":                           {func(*store.MirrorItem) {}, true},
		"another played state":               {func(i *store.MirrorItem) { i.Watched = false }, false},
		"another account":                    {func(i *store.MirrorItem) { i.AccountID = "bea" }, false},
		"an unknown account":                 {func(i *store.MirrorItem) { i.AccountID = "" }, false},
		"another server":                     {func(i *store.MirrorItem) { i.ServerIdentity = "other" }, false},
		"another media source":               {func(i *store.MirrorItem) { i.MediaSourceID = 2 }, false},
		"another item":                       {func(i *store.MirrorItem) { i.ItemID = "other" }, false},
		"not copied from before":             {func(i *store.MirrorItem) { i.CopiedFrom = false }, false},
		"a play left from before an unwatch": {func(i *store.MirrorItem) { i.OutstandingSince = &outstandingSince }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			item := store.MirrorItem{MirrorItemOwner: alice}
			item.MediaSourceID, item.ItemID, item.Watched, item.CopiedFrom = 1, "item", true, true
			c.change(&item)
			s := &waitingShow{mediaSourceID: 1, showID: "show", claims: map[string]bool{"item": true}}

			if got := areAllKnown(s, alice, []store.MirrorItem{item}); got != c.want {
				t.Errorf("known: %t, want %t", got, c.want)
			}
		})
	}
}
