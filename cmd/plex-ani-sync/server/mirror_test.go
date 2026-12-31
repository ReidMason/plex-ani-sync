package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func (b *browser) setIncludedInMirror(id int64, included bool) int {
	b.t.Helper()
	payload, _ := json.Marshal(map[string]bool{"included": included})
	req, _ := http.NewRequest(http.MethodPut, b.app.URL+"/api/media-sources/"+strconv.FormatInt(id, 10)+"/mirror", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func (b *browser) includedInMirror() map[int64]bool {
	b.t.Helper()
	included := map[int64]bool{}
	for _, src := range b.mediaSources() {
		included[src.ID] = src.IncludedInMirror
	}
	return included
}

func TestEachMediaSourceIsLeftOutOfMirrorUntilTheUserIncludesIt(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plexServer := animeSetup(t, p)
	plex := b.mustAdd(plexServer.URL)
	jellyfin := b.mustAddJellyfin(newJellyfin(t))
	assertIncluded := func(when string, wantPlex, wantJellyfin bool) {
		t.Helper()
		if got := b.includedInMirror(); len(got) != 2 || got[plex.ID] != wantPlex || got[jellyfin.ID] != wantJellyfin {
			t.Errorf("%s: included %v, want plex %v and jellyfin %v", when, got, wantPlex, wantJellyfin)
		}
	}
	assertIncluded("once added", false, false)

	for _, step := range []struct {
		when                   string
		id                     int64
		included               bool
		wantPlex, wantJellyfin bool
	}{
		{"with jellyfin included", jellyfin.ID, true, false, true},
		{"with both included", plex.ID, true, true, true},
		{"with jellyfin left out again", jellyfin.ID, false, true, false},
	} {
		if status := b.setIncludedInMirror(step.id, step.included); status != http.StatusNoContent {
			t.Errorf("%s: status %d, want 204", step.when, status)
		}
		assertIncluded(step.when, step.wantPlex, step.wantJellyfin)
	}

	added := plexservertest.New(t)
	added.Allow("tok-a")
	if src := b.mustAdd(added.URL); src.IncludedInMirror || b.includedInMirror()[src.ID] {
		t.Error("a newly added Media Source is included")
	}
}

func TestSigningInToPlexAgainKeepsWhichMediaSourcesAreInMirror(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t)
	included, leftOut := b.mustAdd(first.URL), b.mustAdd(second.URL)
	b.setIncludedInMirror(included.ID, true)

	b.link(p, "tok-new", "alice_plex")

	if got := b.includedInMirror(); !got[included.ID] || got[leftOut.ID] {
		t.Errorf("included %v, want only %d", got, included.ID)
	}
}

func TestAnotherUserCanNeitherSeeNorChangeWhichMediaSourcesAreInMirror(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice, srv := animeSetup(t, p)
	src := alice.mustAdd(srv.URL)
	bob := p.signedIn("sub-bob", "Bob")

	if status := bob.setIncludedInMirror(src.ID, true); status != http.StatusNotFound || alice.includedInMirror()[src.ID] {
		t.Errorf("including: status %d, included %v, want 404 and no change", status, alice.includedInMirror())
	}
	alice.setIncludedInMirror(src.ID, true)
	if status := bob.setIncludedInMirror(src.ID, false); status != http.StatusNotFound || !alice.includedInMirror()[src.ID] {
		t.Errorf("leaving out: status %d, included %v, want 404 and no change", status, alice.includedInMirror())
	}
	if got := bob.mediaSources(); len(got) != 0 {
		t.Errorf("bob sees %+v", got)
	}
}

func TestAMirrorChoiceThatDoesNotSayWhetherToIncludeIsRejected(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	src := b.mustAdd(srv.URL)
	b.setIncludedInMirror(src.ID, true)
	req, _ := http.NewRequest(http.MethodPut, p.URL+"/api/media-sources/"+strconv.FormatInt(src.ID, 10)+"/mirror", strings.NewReader(`{}`))
	for _, c := range b.cookies {
		req.AddCookie(c)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest || !b.includedInMirror()[src.ID] {
		t.Errorf("status %d, included %v, want 400 and no change", resp.StatusCode, b.includedInMirror())
	}
}

func TestSyncsReadEveryMediaSourceWhicheverAreInMirror(t *testing.T) {
	t.Parallel()
	for name, inMirror := range map[string][2]bool{
		"none":        {false, false},
		"only first":  {true, false},
		"only second": {false, true},
		"both":        {true, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
			addEpisodes(first, "Frieren", 1, 1, 6, played(0))
			addEpisodes(second, "Frieren", 1, 7, 12, played(0))
			selectFrierenOn(b, first, second)
			linkedToList(p, b)
			for i, src := range b.mediaSources() {
				b.setIncludedInMirror(src.ID, inMirror[i])
			}

			_, plan := b.syncNow()

			if change := plan.change(10); change == nil || change.Proposed.Progress != 12 {
				t.Errorf("plan %+v, want all 12 Episodes counted", plan)
			}
		})
	}
}
