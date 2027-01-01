package server_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strconv"
	"testing"
)

const (
	mirrorOff = "off"
	bothWays  = "both_ways"
	copyFrom  = "copy_from"
	copyTo    = "copy_to"
)

func (b *browser) setMirrorDirection(id int64, direction string) int {
	b.t.Helper()
	return b.putMirrorChoice(id, map[string]any{"direction": direction})
}

func (b *browser) putMirrorChoice(id int64, body any) int {
	b.t.Helper()
	payload, _ := json.Marshal(body)
	resp, err := http.DefaultClient.Do(b.request(http.MethodPut, "/api/media-sources/"+strconv.FormatInt(id, 10)+"/mirror", payload))
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func (b *browser) mirrorDirections() map[int64]string {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/media-sources")
	defer resp.Body.Close()
	var sources []struct {
		ID              int64  `json:"id"`
		MirrorDirection string `json:"mirrorDirection"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sources); err != nil {
		b.t.Fatal(err)
	}
	directions := map[int64]string{}
	for _, src := range sources {
		directions[src.ID] = src.MirrorDirection
	}
	return directions
}

func TestEachMediaSourceIsOffUntilTheUserChoosesAndAnyCombinationCanBeSaved(t *testing.T) {
	t.Parallel()
	b, plexServer := animeSetup(t, startApp(t))
	plex := b.mustAdd(plexServer.URL)
	jellyfin := b.mustAddJellyfin(newJellyfin(t))
	assertDirections := func(wantPlex, wantJellyfin string) {
		t.Helper()
		if got, want := b.mirrorDirections(), map[int64]string{plex.ID: wantPlex, jellyfin.ID: wantJellyfin}; !maps.Equal(got, want) {
			t.Errorf("directions %v, want %v", got, want)
		}
	}
	assertDirections(mirrorOff, mirrorOff)

	all := []string{copyTo, copyFrom, bothWays, mirrorOff}
	for _, first := range all {
		for _, second := range all {
			for id, direction := range map[int64]string{plex.ID: first, jellyfin.ID: second} {
				if status := b.setMirrorDirection(id, direction); status != http.StatusNoContent {
					t.Errorf("saving %s: status %d, want 204", direction, status)
				}
			}
			assertDirections(first, second)
		}
	}
}

func TestChangingTheMirrorDirectionKeepsTheMirroredLibraries(t *testing.T) {
	t.Parallel()
	b, srv := animeSetup(t, startApp(t))
	src := b.mustAdd(srv.URL)
	b.includeInMirror(src, "2")

	for _, direction := range []string{copyFrom, mirrorOff, copyTo, bothWays} {
		b.setMirrorDirection(src.ID, direction)

		if _, libraries := b.libraries(src.ID); len(libraries) != 1 || !libraries[0].Mirrored {
			t.Errorf("with %s: libraries %+v, want the one picked", direction, libraries)
		}
	}
}

func TestSigningInToPlexAgainKeepsTheMirrorDirections(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t)
	leading, off := b.mustAdd(first.URL), b.mustAdd(second.URL)
	b.setMirrorDirection(leading.ID, copyFrom)

	b.link(p, "tok-new", "alice_plex")

	if got := b.mirrorDirections(); got[leading.ID] != copyFrom || got[off.ID] != mirrorOff {
		t.Errorf("directions %v, want only %d copied from", got, leading.ID)
	}
}

func TestAnotherUserCanNeitherSeeNorChangeTheMirrorDirection(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice, srv := animeSetup(t, p)
	src := alice.mustAdd(srv.URL)
	alice.setMirrorDirection(src.ID, copyFrom)
	bob := p.signedIn("sub-bob", "Bob")

	for _, direction := range []string{bothWays, mirrorOff} {
		if status := bob.setMirrorDirection(src.ID, direction); status != http.StatusNotFound || alice.mirrorDirections()[src.ID] != copyFrom {
			t.Errorf("saving %s: status %d, directions %v, want 404 and no change", direction, status, alice.mirrorDirections())
		}
	}
	if got := bob.mediaSources(); len(got) != 0 {
		t.Errorf("bob sees %+v", got)
	}
}

func TestAnUnknownMirrorDirectionIsRejected(t *testing.T) {
	t.Parallel()
	b, srv := animeSetup(t, startApp(t))
	src := b.mustAdd(srv.URL)
	b.setMirrorDirection(src.ID, copyFrom)

	for name, body := range map[string]any{
		"missing": map[string]any{}, "empty": map[string]any{"direction": ""}, "unknown": map[string]any{"direction": "sideways"},
		"another case": map[string]any{"direction": "Copy_To"}, "not text": map[string]any{"direction": true}, "the old switch": map[string]any{"included": true},
	} {
		if status := b.putMirrorChoice(src.ID, body); status != http.StatusBadRequest || b.mirrorDirections()[src.ID] != copyFrom {
			t.Errorf("%s: status %d, directions %v, want 400 and no change", name, status, b.mirrorDirections())
		}
	}
}

func TestSyncsReadEveryMediaSourceWhateverItsMirrorDirection(t *testing.T) {
	t.Parallel()
	for name, directions := range map[string][2]string{
		"both off":        {mirrorOff, mirrorOff},
		"one copied from": {copyFrom, mirrorOff},
		"one copied to":   {mirrorOff, copyTo},
		"copied between":  {copyTo, copyFrom},
		"both ways":       {bothWays, bothWays},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
			addEpisodes(first, "Frieren", 1, 1, 6, played(0))
			addEpisodes(second, "Frieren", 1, 7, 12, played(0))
			selectFrierenOn(b, first, second)
			linkedToList(p, b)
			for i, src := range b.mediaSources() {
				b.setMirrorDirection(src.ID, directions[i])
			}

			_, plan := b.syncNow()

			if change := plan.change(10); change == nil || change.Proposed.Progress != 12 {
				t.Errorf("plan %+v, want all 12 Episodes counted", plan)
			}
		})
	}
}
