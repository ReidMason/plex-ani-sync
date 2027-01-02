package server_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const (
	plexRoot     = "/srv/secret-root/Frieren"
	jellyfinRoot = `E:\hidden-root\Sousou no Frieren`
)

func atPath(file string, edit func(*plexservertest.Episode)) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) {
		if edit != nil {
			edit(e)
		}
		e.File = file
	}
}

func plexAndJellyfinToMirror(t *testing.T, onJellyfin []jellyfinservertest.Episode, addToPlex func(*plexservertest.Server), opts ...appOption) (p *app, b *browser, plex *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin = plexAndJellyfin(t, opts...)
	addToPlex(plex)
	for _, e := range onJellyfin {
		e.Show, e.Title = "Frieren", "x"
		jellyfin.AddEpisode(jellyfinAnime, e)
	}
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	selectFrierenOn(b, plex)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	return p, b, plex, jellyfin
}

func TestEpisodesThatShareOnlyTheirFileAreProposedAndMarked(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{
		{Season: 0, Number: 4, Path: jellyfinRoot + `\Specials\OVA.mkv`},
		{Season: 2, Number: 1, Path: jellyfinRoot + `\Season 01\13.mkv`, ProviderIDs: map[string]string{"Tvdb": "99"}},
		{Season: 2, Number: 2, Path: jellyfinRoot + `\Season 01\14.mkv`, PlayedBy: playedByAlice(2)},
		{Season: 2, Number: 3, Path: jellyfinRoot + `\Season 02\13.mkv`},
	}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA.mkv", played(9)))
		addEpisodes(plex, "Frieren", 1, 13, 13, atPath(plexRoot+"/Season 01/13.mkv", playedWithGUIDs("tvdb://13")))
		addEpisodes(plex, "Frieren", 1, 14, 14, atPath(plexRoot+"/Season 01/14.mkv", nil))
	})

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, jellyfin.URL, "Frieren 0x4", "Frieren 2x1")
	plan.assertProposed(t, plex.URL, "Frieren 1x14")
	plan.assertSkipped(t)
	b.mustMirror().assertCounts(t, 3, 0, 0)
	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(9)}, jellyfinItem(1): {dateSent(1)}})
	assertPlayedOnce(t, plex, 2)
	again := b.mustMakeMirrorPlan()
	if len(again.Shows) != 0 || len(again.Skipped) != 0 {
		t.Errorf("afterwards %+v, want nothing left", again)
	}
}

func TestAServerThatGivesNoPathsIsMirroredByIDsAndNumbers(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{
		{Season: 0, Number: 1, WithoutPath: true},
		{Season: 1, Number: 1, WithoutPath: true},
		{Season: 1, Number: 2, WithoutPath: true, ProviderIDs: map[string]string{"Tvdb": "2"}},
	}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA.mkv", played(1)))
		addEpisodes(plex, "Frieren", 1, 1, 1, atPath(plexRoot+"/Season 01/01.mkv", played(1)))
		addEpisodes(plex, "Frieren", 1, 2, 2, atPath(plexRoot+"/Season 01/02.mkv", playedWithGUIDs("tvdb://2")))
	})

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1", "Frieren 1x2")
	plan.assertSkipped(t, "Frieren 0x1 on "+jellyfin.URL+": No ID in common with another server. Specials are only matched by ID")
	if len(plan.Unavailable) != 0 {
		t.Errorf("unavailable %+v", plan.Unavailable)
	}
}

func severalVersions(plex *plexservertest.Server) {
	addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA - 720p.mkv", played(1)))
}

var ovaInSeveralVersions = []jellyfinservertest.Episode{
	{Season: 0, Number: 4, Path: jellyfinRoot + `\Specials\OVA - 1080p.mkv`, OtherVersions: []string{jellyfinRoot + `\Specials\OVA - 720p.mkv`}},
}

func TestAnyVersionOfAnEpisodeOnJellyfinCanBeTheSharedFile(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexAndJellyfinToMirror(t, ovaInSeveralVersions, severalVersions)

	b.mustMakeMirrorPlan().assertProposed(t, jellyfin.URL, "Frieren 0x4")

	for _, r := range jellyfin.Requests() {
		u, err := url.Parse(r.URL)
		if err != nil {
			t.Fatal(err)
		}
		if q := u.Query(); strings.Contains(q.Get("fields"), "MediaSources") && !q.Has("ids") {
			t.Errorf("asked for the versions of a whole Library, which is slow: %s", r.URL)
		}
	}
}

func TestJellyfinIsUnavailableWhenTheVersionsOfAnEpisodeCannotBeRead(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexAndJellyfinToMirror(t, ovaInSeveralVersions, severalVersions)
	jellyfin.HideVersions()

	status, plan := b.makeMirrorPlan()

	if status != http.StatusBadGateway || plan.Error != "too_few_reachable" {
		t.Errorf("status %d %+v", status, plan)
	}
	if got := plan.Unavailable; len(got) != 1 || got[0].URL != jellyfin.URL || got[0].NeedsSignIn {
		t.Errorf("unavailable %+v, want only jellyfin", got)
	}
}

func TestReadingForAniListDoesNotAskJellyfinForPaths(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexAndJellyfinToMirror(t, ovaInSeveralVersions, severalVersions)

	if status, _ := b.anime(); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}

	for _, r := range jellyfin.Requests() {
		if strings.Contains(r.URL, "Path") || strings.Contains(r.URL, "MediaSource") {
			t.Errorf("asked for paths: %s", r.URL)
		}
	}
}

func TestJellyfinItemsWithOneFileAreNotTiedTogether(t *testing.T) {
	t.Parallel()
	shared := jellyfinRoot + `\Season 01\01-02.mkv`
	_, b, _, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{{Season: 1, Number: 1, Path: shared}, {Season: 1, Number: 2, Path: shared}},
		func(plex *plexservertest.Server) {
			addEpisodes(plex, "Frieren", 1, 1, 1, played(1))
			addEpisodes(plex, "Frieren", 1, 2, 2, nil)
		})

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1")
	if got := plan.Shows[0].MediaSources[0].Episodes[0].SharedFile; got != 0 {
		t.Errorf("shared file %d, want none", got)
	}
}

func (b *browser) rawMirrorPlans() string {
	b.t.Helper()
	var out strings.Builder
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		resp := b.do(method, b.app.URL+"/api/mirror/plan")
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || !json.Valid(raw) {
			b.t.Fatalf("%s: status %d %v", method, resp.StatusCode, err)
		}
		out.Write(raw)
	}
	return out.String()
}

func TestTheLogOnlyNamesEpisodesThatNeededTheirFile(t *testing.T) {
	t.Parallel()
	opt, logs := withLogsAt(slog.LevelDebug)
	_, b, _, _ := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{
		{Season: 1, Number: 1, Path: jellyfinRoot + `\Season 01\01.mkv`, ProviderIDs: map[string]string{"Tvdb": "1"}},
		{Season: 0, Number: 4, Path: jellyfinRoot + `\Specials\OVA.mkv`},
	}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 1, 1, 1, atPath(plexRoot+"/Season 01/01.mkv", playedWithGUIDs("tvdb://1")))
		addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA.mkv", played(1)))
	}, opt)

	b.rawMirrorPlans()

	out := logs.String()
	if !strings.Contains(out, " by_file=2 by_id=0 by_number=0 only_by_file=1 ") {
		t.Errorf("log doesn't count both matches:\n%s", out)
	}
	if got := strings.Count(out, "episode matched only by file"); got != 1 {
		t.Errorf("%d episodes named, want only the one that needed its file:\n%s", got, out)
	}
}

func TestPathsStayOutOfMirrorPlansRecordsAndLogsWhichSayHowEpisodesWereMatched(t *testing.T) {
	t.Parallel()
	opt, logs := withLogsAt(slog.LevelDebug)
	p, b, plex, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{
		{Season: 0, Number: 4, Path: jellyfinRoot + `\Specials\OVA.mkv`},
		{Season: 2, Number: 1, Path: jellyfinRoot + `\Season 01\13.mkv`, ProviderIDs: map[string]string{"Tvdb": "99"}},
		{Season: 1, Number: 2, Path: jellyfinRoot + `\Season 01\two.mkv`, ProviderIDs: map[string]string{"Tvdb": "2"}},
		{Season: 1, Number: 3, Path: jellyfinRoot + `\Season 01\three.mkv`},
		{Season: 0, Number: 7, Path: jellyfinRoot + `\Specials\renamed.mkv`},
		{Season: 0, Number: 8, WithoutPath: true},
		{Season: 0, Number: 9, Path: `E:\loose.mkv`},
		{Season: 0, Number: 10, Path: jellyfinRoot + `\Specials\twice.mkv`},
	}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA.mkv", played(1)))
		addEpisodes(plex, "Frieren", 1, 13, 13, atPath(plexRoot+"/Season 01/13.mkv", playedWithGUIDs("tvdb://13")))
		addEpisodes(plex, "Frieren", 1, 2, 2, atPath(plexRoot+"/Season 01/other.mkv", playedWithGUIDs("tvdb://2")))
		addEpisodes(plex, "Frieren", 1, 3, 3, atPath(plexRoot+"/Season 01/another.mkv", played(1)))
		addEpisodes(plex, "Frieren", 0, 7, 9, played(1))
		addEpisodes(plex, "Frieren", 0, 10, 10, atPath(plexRoot+"/Specials/twice.mkv", played(1)))
		addEpisodes(plex, "Frieren", 0, 11, 11, atPath("/srv/elsewhere/Specials/twice.mkv", nil))
	}, opt)

	answers := b.rawMirrorPlans()
	b.mustMirror().assertCounts(t, 3, 0, 0)

	out := logs.String()
	special := `reason="No ID in common with another server. Specials are only matched by ID"`
	for _, want := range []string{
		` mirror_kind=mirror by_file=2 by_id=1 by_number=0 only_by_file=2 skipped=5 shows_without_tvdb_id=0`,
		` mirror_kind=mirror ` + special + ` episodes=4`,
		`season=1 number=3 media_source_id=2 reason="No ID in common with another server, and the servers number this show differently" file.media_source_1="no such file on the other server"`,
		`show=Frieren tvdb_id=77 season=0 number=4 media_source_id=2 without_file="no ID in common and no number to match by"`,
		`show=Frieren tvdb_id=77 season=2 number=1 media_source_id=2 without_file="the IDs disagree"`,
		`season=0 number=7 media_source_id=2 ` + special + ` file.media_source_1="no such file on the other server"`,
		`season=0 number=8 media_source_id=2 ` + special + ` file.media_source_1="no path returned"`,
		`season=0 number=9 media_source_id=2 ` + special + ` file.media_source_1="no folder in its path"`,
		`season=0 number=10 media_source_id=2 ` + special + ` file.media_source_1="more than one fits"`,
		` mirror_kind=mirror show=Frieren tvdb_id=77 between=1,2 alike=false files_alike=0 ids_alike=1 files_different=2 ids_different=0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
	paths := []string{"secret-root", "hidden-root", "elsewhere", "Season 01", "Specials/", `Specials\`, ".mkv", "OVA", "renamed", "loose", "twice"}
	for _, secret := range append(paths, jellyfin.IssuedTokens()[0], "tok-a", strings.TrimPrefix(plex.URL, "http://"), strings.TrimPrefix(jellyfin.URL, "http://")) {
		if strings.Contains(out, secret) {
			t.Errorf("log has %q:\n%s", secret, out)
		}
	}
	for _, secret := range paths {
		if strings.Contains(answers, secret) {
			t.Errorf("plan has %q: %s", secret, answers)
		}
		if secret != "Specials/" {
			assertNotStored(t, p.dbURL, []byte(secret))
		}
	}
}

func TestABackupIsRestoredByFileToAServerThatNumbersTheShowDifferently(t *testing.T) {
	t.Parallel()
	opt, logs := withLogsAt(slog.LevelDebug)
	_, b, plex, jellyfin := plexAndJellyfin(t, opt)
	addEpisodes(plex, "Frieren", 0, 1, 1, atPath(plexRoot+"/Specials/OVA.mkv", played(5)))
	addEpisodes(plex, "Frieren", 1, 13, 13, atPath(plexRoot+"/Season 01/13.mkv", played(3)))
	addEpisodes(plex, "Frieren", 0, 2, 2, atPath(plexRoot+"/Specials/gone.mkv", played(3)))
	for _, e := range []jellyfinservertest.Episode{
		{Season: 0, Number: 4, Path: jellyfinRoot + `\Specials\OVA.mkv`},
		{Season: 2, Number: 1, Path: jellyfinRoot + `\Season 01\13.mkv`},
		{Season: 0, Number: 2, Path: jellyfinRoot + `\Specials\another.mkv`},
	} {
		e.Show, e.Title = "Frieren", "x"
		jellyfin.AddEpisode(jellyfinAnime, e)
	}
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	made := b.mustBackUp(b.mustAdd(plex.URL))

	plan := b.mustMakeRestorePlanTo(made, b.mustAddJellyfin(jellyfin))

	plan.assert(t, []string{"Frieren 0x4", "Frieren 2x1"}, nil, []string{"Frieren 0x2: No ID in common with another server. Specials are only matched by ID"})
	b.mustRestore(plan).assertCounts(t, 2, 0, 0)
	for item, daysAgo := range map[int]int{0: 5, 1: 3} {
		if got := jellyfin.PlaysOf(jellyfinItem(item), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(daysAgo)) {
			t.Errorf("item %d has %+v, want one play %d days ago", item, got, daysAgo)
		}
	}
	out := logs.String()
	for _, want := range []string{"plan=restore media_source_id=2 by_file=2 by_id=0 by_number=0 only_by_file=2 skipped=1", "tvdb_id=77 alike=false files_alike=0 ids_alike=0 files_different=2 ids_different=0", `file.other="no such file on the other server"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, ".mkv") || strings.Contains(out, "-root") {
		t.Errorf("log has a path:\n%s", out)
	}
}
