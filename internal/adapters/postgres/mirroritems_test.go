package postgres_test

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// mirroredLibraries has a Media Source in Mirror with these Libraries.
func mirroredLibraries(t *testing.T, s store.Store, uid int64, url string, keys ...string) int64 {
	t.Helper()
	ctx := context.Background()
	src, err := s.InsertMediaSource(ctx, uid, url, "plex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetMirrorDirection(ctx, src.ID, uid, store.MirrorBothWays); err != nil {
		t.Fatal(err)
	}
	var libraries []store.SelectedLibrary
	for _, key := range keys {
		libraries = append(libraries, store.SelectedLibrary{Key: key, Title: key})
	}
	if err := s.AddMirrorLibraries(ctx, src.ID, libraries); err != nil {
		t.Fatal(err)
	}
	return src.ID
}

func saveItems(t *testing.T, s store.Store, sourceIDs []int64, items ...store.MirrorItemState) {
	t.Helper()
	err := s.InTx(context.Background(), func(tx store.Store) error {
		return tx.SaveMirrorItems(context.Background(), store.MirrorItemOwner{ServerIdentity: "plex:1", AccountID: "5001"}, sourceIDs, items)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func itemIDs(t *testing.T, s store.Store, uid int64) map[string]bool {
	t.Helper()
	items, err := s.ListMirrorItems(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, i := range items {
		out[strconv.FormatInt(i.MediaSourceID, 10)+"/"+i.LibraryKey+"/"+i.ItemID] = i.Watched
	}
	return out
}

func assertItems(t *testing.T, s store.Store, uid int64, want map[string]bool) {
	t.Helper()
	if got := itemIDs(t, s, uid); !reflect.DeepEqual(got, want) {
		t.Errorf("items %v, want %v", got, want)
	}
}

func TestMirrorItemsRoundTripAndAreReplacedOnlyWhenSavedAgain(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	id := mirroredLibraries(t, s, uid, "http://plex", "1")
	at := time.Now().UTC().Truncate(time.Microsecond)
	full := store.MirrorItemState{LibraryKey: "1", ItemID: "a", AddedAt: &at, ReadAt: at, UnwatchedSince: &at, WaitingEpisodes: []byte(`[{"season": 1}]`), Episodes: []byte(`[{"number": 2}]`), ShownPlayedAt: ptr(at.Add(time.Second)), PlayNoticedAt: ptr(at.Add(time.Minute))}
	saveItems(t, s, []int64{id}, full, store.MirrorItemState{LibraryKey: "1", ItemID: "b", ReadAt: at})

	saveItems(t, s, []int64{id}, store.MirrorItemState{LibraryKey: "1", ItemID: "b", Watched: true, CopiedFrom: true, ReadAt: at})

	items, err := s.ListMirrorItems(ctx, uid)
	if err != nil || len(items) != 2 {
		t.Fatalf("items %+v, %v", items, err)
	}
	for _, i := range items {
		switch i.ItemID {
		case "a":
			if i.ServerIdentity != "plex:1" || i.AccountID != "5001" || i.Watched || i.CopiedFrom || !i.AddedAt.Equal(at) || !i.ReadAt.Equal(at) || !i.UnwatchedSince.Equal(at) || string(i.WaitingEpisodes) != `[{"season": 1}]` || string(i.Episodes) != `[{"number": 2}]` || !i.ShownPlayedAt.Equal(at.Add(time.Second)) || !i.PlayNoticedAt.Equal(at.Add(time.Minute)) {
				t.Errorf("a is %+v", i)
			}
		case "b":
			if !i.Watched || !i.CopiedFrom || i.AddedAt != nil || i.UnwatchedSince != nil || i.WaitingEpisodes != nil || i.Episodes != nil || i.ShownPlayedAt != nil || i.PlayNoticedAt != nil {
				t.Errorf("b is %+v", i)
			}
		}
	}
	if err := s.ForgetMirrorItems(ctx, []store.MirrorItemKey{{MediaSourceID: id, LibraryKey: "1", ItemID: "a"}}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, s, uid, map[string]bool{strconv.FormatInt(id, 10) + "/1/b": true})
}

func TestMirrorItemsAreKeptOnlyForWhatTakesPartInMirror(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	first, second := mirroredLibraries(t, s, uid, "http://a", "1", "2"), mirroredLibraries(t, s, uid, "http://b", "2")
	key := func(id int64, rest string) string { return strconv.FormatInt(id, 10) + rest }
	save := func() {
		t.Helper()
		saveItems(t, s, []int64{first, second},
			store.MirrorItemState{LibraryKey: "1", ItemID: "x", ReadAt: time.Now()}, store.MirrorItemState{LibraryKey: "2", ItemID: "y", ReadAt: time.Now()})
	}
	save()
	assertItems(t, s, uid, map[string]bool{key(first, "/1/x"): false, key(first, "/2/y"): false, key(second, "/2/y"): false})

	if err := s.ClearMirrorLibrariesExcept(ctx, first, []string{"2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMirrorLibraries(ctx, first, []store.SelectedLibrary{{Key: "2", Title: "renamed"}}); err != nil {
		t.Fatal(err)
	}
	save()
	assertItems(t, s, uid, map[string]bool{key(first, "/2/y"): false, key(second, "/2/y"): false})

	if _, err := s.SetMirrorDirection(ctx, first, uid, store.MirrorOff); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetMirrorItemsOf(ctx, first); err != nil {
		t.Fatal(err)
	}
	save()
	assertItems(t, s, uid, map[string]bool{key(second, "/2/y"): false})

	if _, err := s.DeleteMediaSource(ctx, second, uid); err != nil {
		t.Fatal(err)
	}
	assertItems(t, s, uid, map[string]bool{})
}

func TestAddingMirrorItemsKeepsTheMirrorChoicesAndRecords(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	id := mirroredLibraries(t, s, uid, "http://plex", "1", "2")
	record := store.MirrorRecord{
		UserID: uid, Trigger: "manual", WrittenBy: store.WrittenByMirror, MarkedAs: store.MarkedAsWatched, AttemptedAt: time.Now(), Result: store.MirrorResult{Outcome: store.MirrorSucceeded},
		MediaSourceURL: "http://plex", MediaSourceKind: "plex", MediaSourceIdentity: "plex:1", ItemID: "7", ShowTitle: "Frieren", Episode: store.MirroredEpisode{Season: 1},
	}
	if _, err := s.InsertMirrorRecord(ctx, record); err != nil {
		t.Fatal(err)
	}
	migrations, _ := migrationsOf(t)

	if _, err := migrations.DownTo(ctx, 41); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}

	if src, err := s.MediaSource(ctx, id, uid); err != nil || src.MirrorDirection != store.MirrorBothWays {
		t.Errorf("media source %+v, %v", src, err)
	}
	if keys, err := s.MirrorLibraryKeys(ctx, uid); err != nil || len(keys[id]) != 2 {
		t.Errorf("libraries %v, %v", keys, err)
	}
	if records, err := s.ListMirrorRecords(ctx, uid); err != nil || len(records) != 1 {
		t.Errorf("records %+v, %v", records, err)
	}
	assertItems(t, s, uid, map[string]bool{})
}

func TestManyMirrorItemsAreSavedAtOnce(t *testing.T) {
	s := newStore(t)
	uid := newUser(t, s)
	id := mirroredLibraries(t, s, uid, "http://plex", "1")
	const count = 50_000
	items := make([]store.MirrorItemState, count)
	for i := range items {
		items[i] = store.MirrorItemState{LibraryKey: "1", ItemID: strconv.Itoa(i), Watched: i%2 == 0, AddedAt: ptr(time.Now()), ReadAt: time.Now()}
	}

	for range 2 {
		started := time.Now()
		saveItems(t, s, []int64{id}, items...)
		t.Logf("saved %d items in %s", count, time.Since(started))
	}

	started := time.Now()
	if got := len(itemIDs(t, s, uid)); got != count {
		t.Errorf("%d items, want %d", got, count)
	}
	t.Logf("listed them in %s", time.Since(started))
}

func TestAMediaSourceNoLongerCopiedFromKeepsOnlyTheUnwatchesMadeElsewhere(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	id := mirroredLibraries(t, s, uid, "http://plex", "1")
	at := time.Now().UTC().Truncate(time.Microsecond)
	episodes := []byte(`[{"season": 1}]`)
	saved := []store.MirrorItemState{
		{LibraryKey: "1", ItemID: "outstanding", Watched: true, CopiedFrom: true, ReadAt: at, OutstandingSince: &at, WaitingEpisodes: episodes},
		{LibraryKey: "1", ItemID: "waiting", CopiedFrom: true, ReadAt: at, UnwatchedSince: &at, WaitingEpisodes: episodes},
	}
	assertKept := func(wantCopiedFrom bool) {
		t.Helper()
		items, err := s.ListMirrorItems(ctx, uid)
		if err != nil || len(items) != 2 {
			t.Fatalf("items %+v, %v", items, err)
		}
		for _, i := range items {
			isOutstanding := i.ItemID == "outstanding"
			if i.CopiedFrom != wantCopiedFrom || isOutstanding != (i.OutstandingSince != nil && i.OutstandingSince.Equal(at)) || (isOutstanding || wantCopiedFrom) != (i.WaitingEpisodes != nil) || (i.UnwatchedSince != nil) != (!isOutstanding && wantCopiedFrom) {
				t.Errorf("item %+v", i)
			}
		}
	}
	saveItems(t, s, []int64{id}, saved...)
	assertKept(true)

	if err := s.StopCopyingFrom(ctx, id); err != nil {
		t.Fatal(err)
	}
	assertKept(false)

	if _, err := s.SetMirrorDirection(ctx, id, uid, store.MirrorCopyTo); err != nil {
		t.Fatal(err)
	}
	saveItems(t, s, []int64{id}, saved...)
	assertKept(false)
}
