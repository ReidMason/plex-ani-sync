package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/loopbacktest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

var (
	adminURL string
	dbSeq    atomic.Int64
	// lastStore is the database newStore made last.
	lastStore string
)

func TestMain(m *testing.M) { os.Exit(loopbacktest.Run(postgresSuite{m})) }

type postgresSuite struct{ m *testing.M }

func (s postgresSuite) Run() int {
	ctx := context.Background()
	pg, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("test"),
		tcpostgres.WithPassword("test"),
		tcpostgres.BasicWaitStrategies(),
		testcontainers.WithCmdArgs("-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"),
		testcontainers.WithTmpfs(map[string]string{"/var/lib/postgresql/data": "rw"}),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start postgres container:", err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(pg) }()
	adminURL, err = pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return s.m.Run()
}

func newStore(t *testing.T) *postgres.Store {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	name := fmt.Sprintf("store_%d", dbSeq.Add(1))
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, adminURL)
		if err != nil {
			return
		}
		defer c.Close(ctx)
		_, _ = c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
	})
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	lastStore = name
	s, err := postgres.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func ptr[T any](v T) *T { return &v }

func newUser(t *testing.T, s store.Store) int64 {
	t.Helper()
	id, err := s.UpsertUser(context.Background(), "issuer", fmt.Sprintf("subject-%d", dbSeq.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPing(t *testing.T) {
	if err := newStore(t).Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestInTxCommitsWhenFunctionSucceeds(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	err := s.InTx(ctx, func(tx store.Store) error {
		return tx.InsertSettingIfMissing(ctx, "k", "v")
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Setting(ctx, "k")
	if err != nil || got != "v" {
		t.Fatalf("Setting = %q, %v; want v", got, err)
	}
}

func TestInTxRollsBackWhenFunctionFails(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	boom := errors.New("boom")
	err := s.InTx(ctx, func(tx store.Store) error {
		if err := tx.InsertSettingIfMissing(ctx, "k", "v"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v; want boom", err)
	}
	if _, err := s.Setting(ctx, "k"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Setting after rollback err = %v; want ErrNotFound", err)
	}
}

func TestMissingRowsReportNotFound(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	checks := map[string]func() error{
		"setting":     func() error { _, err := s.Setting(ctx, "nope"); return err },
		"plex token":  func() error { _, err := s.PlexAccountToken(ctx, 1); return err },
		"schedule":    func() error { _, err := s.Schedule(ctx, 1); return err },
		"sync plan":   func() error { _, err := s.SyncPlan(ctx, 1); return err },
		"tracker":     func() error { _, err := s.TrackerStatus(ctx, 1, "anilist"); return err },
		"media":       func() error { _, err := s.MediaSource(ctx, 1, 1); return err },
		"session":     func() error { _, err := s.SessionUser(ctx, []byte("x"), time.Now()); return err },
		"tracker tok": func() error { _, err := s.TrackerToken(ctx, 1, "anilist"); return err },
	}
	for name, check := range checks {
		if err := check(); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: err = %v; want ErrNotFound", name, err)
		}
	}
}

func TestSessionsExpireAndRevoke(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	now := time.Now()
	if err := s.CreateSession(ctx, store.NewSession{IDHash: []byte("h"), UserID: uid, DisplayName: "Ann", ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionUser(ctx, []byte("h"), now)
	if err != nil || got != (store.SessionUser{UserID: uid, DisplayName: "Ann"}) {
		t.Fatalf("SessionUser = %+v, %v", got, err)
	}
	if _, err := s.SessionUser(ctx, []byte("h"), now.Add(2*time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired session err = %v; want ErrNotFound", err)
	}
	if err := s.RevokeSession(ctx, []byte("h")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, []byte("h"), now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("revoked session err = %v; want ErrNotFound", err)
	}
}

func TestAuditRecordsKeepAbsentBeforeState(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	at := time.Now().UTC().Truncate(time.Microsecond)
	for _, r := range []store.AuditRecord{
		{UserID: uid, CreatedAt: at, Trigger: "manual", AniListID: 1, AfterStatus: ptr("CURRENT"), AfterProgress: ptr(3), Outcome: "succeeded"},
		{UserID: uid, CreatedAt: at, Trigger: "manual", AniListID: 2, BeforeStatus: ptr("PLANNING"), BeforeProgress: ptr(0), AfterStatus: ptr("CURRENT"), AfterProgress: ptr(1), Outcome: "failed"},
	} {
		if _, err := s.InsertAuditRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ListAuditRecords(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].AniListID != 2 || got[1].AniListID != 1 {
		t.Fatalf("records = %+v; want newest first", got)
	}
	if got[0].BeforeStatus == nil || *got[0].BeforeStatus != "PLANNING" || got[0].BeforeProgress == nil || *got[0].BeforeProgress != 0 {
		t.Errorf("before state not kept: %+v", got[0])
	}
	if got[1].BeforeStatus != nil || got[1].BeforeProgress != nil {
		t.Errorf("absent before state became %v/%v", got[1].BeforeStatus, got[1].BeforeProgress)
	}
	if !got[0].CreatedAt.Equal(at) {
		t.Errorf("CreatedAt = %v; want %v", got[0].CreatedAt, at)
	}
}

func TestAniListMediaRoundTripsOptionalEpisodes(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	err := s.UpsertAniListMedia(ctx, at, []store.AniListMedia{
		{AniListID: 1, Episodes: ptr(12), TitleRomaji: "Romaji", TitleEnglish: "English"},
		{AniListID: 2, Missing: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ListAniListMedia(ctx, []int64{1, 2, 3})
	if err != nil || len(got) != 2 {
		t.Fatalf("ListAniListMedia = %+v, %v", got, err)
	}
	byID := map[int]store.AniListMedia{got[0].AniListID: got[0], got[1].AniListID: got[1]}
	if e := byID[1].Episodes; e == nil || *e != 12 || byID[1].TitleEnglish != "English" || !byID[1].FetchedAt.Equal(at) {
		t.Errorf("media 1 = %+v", byID[1])
	}
	if byID[2].Episodes != nil || !byID[2].Missing {
		t.Errorf("media 2 = %+v", byID[2])
	}
	if err := s.DeleteAniListMedia(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListAniListMedia(ctx, []int64{1}); len(got) != 0 {
		t.Errorf("after delete: %+v", got)
	}
}

func TestMappingsReplaceByOriginAndKeepOpenEndedRanges(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	custom := store.Mapping{TVDBID: 10, TVDBSeason: 1, FirstEpisode: 1, AniListID: 100, EntryFirstEpisode: 1}
	dataset := store.Mapping{TVDBID: 20, TVDBSeason: 2, FirstEpisode: 1, LastEpisode: ptr(12), AniListID: 200, EntryFirstEpisode: 1, EntryLastEpisode: ptr(12), AniDBID: 7}
	if err := s.InsertMappings(ctx, "custom", []store.Mapping{custom}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertMappings(ctx, "dataset", []store.Mapping{dataset}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CountMappings(ctx); err != nil || n != 2 {
		t.Fatalf("CountMappings = %d, %v", n, err)
	}
	if err := s.DeleteDatasetMappings(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListCustomMappings(ctx)
	if err != nil || len(got) != 1 || got[0] != custom {
		t.Fatalf("custom = %+v, %v; want %+v", got, err, custom)
	}
	if err := s.InsertMappings(ctx, "dataset", []store.Mapping{dataset}); err != nil {
		t.Fatal(err)
	}
	forShows, err := s.ListMappingsForShows(ctx, []int64{20})
	if err != nil || len(forShows) != 1 || forShows[0].LastEpisode == nil || *forShows[0].LastEpisode != 12 {
		t.Fatalf("ListMappingsForShows = %+v, %v", forShows, err)
	}
	if err := s.DeleteCustomMappings(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListCustomMappings(ctx); len(got) != 0 {
		t.Errorf("custom after delete: %+v", got)
	}
}

func TestTMDBLinksReplace(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if err := s.InsertTMDBLinks(ctx, []store.TMDBLink{{TMDBID: 1, TVDBID: 11}, {TMDBID: 2, TVDBID: 22}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListTVDBIDsForTMDB(ctx, []int64{2})
	if err != nil || len(got) != 1 || got[0] != (store.TMDBLink{TMDBID: 2, TVDBID: 22}) {
		t.Fatalf("links = %+v, %v", got, err)
	}
	if err := s.DeleteTMDBLinks(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListTVDBIDsForTMDB(ctx, []int64{2}); len(got) != 0 {
		t.Errorf("links after delete: %+v", got)
	}
}

func TestMediaSourcesAreUniquePerUserAndOwned(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	owner, other := newUser(t, s), newUser(t, s)
	src, err := s.InsertMediaSource(ctx, owner, "http://plex", "plex")
	if err != nil || src.URL != "http://plex" || src.Kind != "plex" {
		t.Fatalf("InsertMediaSource = %+v, %v", src, err)
	}
	if _, err := s.InsertMediaSource(ctx, owner, "http://plex", "plex"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("duplicate insert err = %v; want ErrNotFound", err)
	}
	if _, err := s.MediaSource(ctx, src.ID, other); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("other user's source err = %v; want ErrNotFound", err)
	}
	if deleted, err := s.DeleteMediaSource(ctx, src.ID, other); err != nil || deleted {
		t.Fatalf("other user delete = %v, %v", deleted, err)
	}
	if deleted, err := s.DeleteMediaSource(ctx, src.ID, owner); err != nil || !deleted {
		t.Fatalf("owner delete = %v, %v", deleted, err)
	}
}

func TestAnimeLibrariesReplaceWithinTransaction(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	src, err := s.InsertMediaSource(ctx, uid, "http://plex", "plex")
	if err != nil {
		t.Fatal(err)
	}
	replace := func(libraries ...store.SelectedLibrary) {
		t.Helper()
		err := s.InTx(ctx, func(tx store.Store) error {
			if err := tx.ClearAnimeLibrariesExcept(ctx, src.ID, nil); err != nil {
				return err
			}
			return tx.AddAnimeLibraries(ctx, src.ID, libraries)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	replace(store.SelectedLibrary{Key: "1", Title: "Anime"}, store.SelectedLibrary{Key: "2", Title: "Shows"})
	replace(store.SelectedLibrary{Key: "3", Title: "Films"})
	selected, err := s.ListSelectedLibraries(ctx, src.ID)
	if err != nil || len(selected) != 1 || selected[0] != (store.SelectedLibrary{Key: "3", Title: "Films"}) {
		t.Fatalf("selected = %v, %v", selected, err)
	}
	libs, err := s.ListAnimeLibrariesForUser(ctx, uid)
	if err != nil || len(libs) != 1 || libs[0] != (store.AnimeLibrary{MediaSourceID: src.ID, URL: "http://plex", Kind: "plex", LibraryKey: "3"}) {
		t.Fatalf("libs = %+v, %v", libs, err)
	}
}

func TestAnEnabledScheduleJoinsTheTrackerAndKeepsAbsentTimes(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := s.UpsertTracker(ctx, uid, "anilist", "ann"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertSchedule(ctx, uid, true, "apply", now); err != nil {
		t.Fatal(err)
	}
	got, err := s.EnabledSchedule(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if got.Username != "ann" || got.Mode != "apply" || got.EnabledAt == nil || !got.EnabledAt.Equal(now) || got.LastSucceededAt != nil {
		t.Errorf("schedule = %+v", got)
	}
	if err := s.MarkScheduleSucceeded(ctx, uid, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.EnabledSchedule(ctx, uid)
	if got.LastSucceededAt == nil || !got.LastSucceededAt.Equal(now.Add(time.Minute)) {
		t.Errorf("LastSucceededAt = %v", got.LastSucceededAt)
	}
	if err := s.UpsertSchedule(ctx, uid, false, "apply", now); err != nil {
		t.Fatal(err)
	}
	if got, err := s.EnabledSchedule(ctx, uid); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("disabled schedule still found: %+v, %v", got, err)
	}
	if sch, err := s.Schedule(ctx, uid); err != nil || sch != (store.Schedule{Enabled: false, Mode: "apply"}) {
		t.Errorf("Schedule = %+v, %v", sch, err)
	}
}

func TestSyncPlanLifecycle(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	at := time.Now().UTC().Truncate(time.Microsecond)
	plan := []byte(`{"changes":[],"skipped":[]}`)
	if err := s.UpsertSyncPlan(ctx, store.NewSyncPlan{UserID: uid, Plan: plan, ComputedAt: at, Trigger: "manual", Outcome: "succeeded", Mode: "dry_run"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SyncPlan(ctx, uid)
	if err != nil || got.Notice != "" || got.Written != 0 || got.Mode != "dry_run" || !got.ComputedAt.Equal(at) {
		t.Fatalf("SyncPlan = %+v, %v", got, err)
	}
	if err := s.RecordSyncPlanApplied(ctx, store.AppliedSyncPlan{UserID: uid, Mode: "apply", Written: 2, Failed: []byte("[]"), Notice: "not_authorised", Outcome: "succeeded", Plan: plan}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordManualApply(ctx, store.ManualApply{UserID: uid, Plan: plan, Written: 3, Failed: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SyncPlan(ctx, uid)
	if got.Written != 5 || got.Notice != "not_authorised" || got.Mode != "apply" {
		t.Errorf("after apply: %+v", got)
	}
	if err := s.UpsertSyncPlan(ctx, store.NewSyncPlan{UserID: uid, Plan: plan, ComputedAt: at, Trigger: "manual", Outcome: "succeeded", Mode: "dry_run"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.SyncPlan(ctx, uid); got.Written != 0 || got.Notice != "" {
		t.Errorf("recompute did not reset: %+v", got)
	}
	if err := s.DeleteSyncPlan(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SyncPlan(ctx, uid); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after delete err = %v", err)
	}
}

func TestFailedSyncPlanKeepsExistingPlan(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	at := time.Now().UTC()
	if err := s.RecordFailedSyncPlan(ctx, uid, at, "scheduled"); err != nil {
		t.Fatal(err)
	}
	got, err := s.SyncPlan(ctx, uid)
	if err != nil || got.Outcome != "failed" || got.Trigger != "scheduled" {
		t.Fatalf("SyncPlan = %+v, %v", got, err)
	}
}

func TestTrackerTokenIsInvalidatedWhenUsernameChanges(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	if err := s.UpsertAuthorisedTracker(ctx, uid, "anilist", "ann", []byte("tok")); err != nil {
		t.Fatal(err)
	}
	if st, err := s.TrackerStatus(ctx, uid, "anilist"); err != nil || st != (store.TrackerStatus{Username: "ann", Authorised: true}) {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if err := s.UpsertTracker(ctx, uid, "anilist", "ann"); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.TrackerToken(ctx, uid, "anilist"); err != nil || string(tok) != "tok" {
		t.Fatalf("same username token = %q, %v", tok, err)
	}
	if err := s.UpsertTracker(ctx, uid, "anilist", "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TrackerToken(ctx, uid, "anilist"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("token after rename err = %v; want ErrNotFound", err)
	}
	if st, _ := s.TrackerStatus(ctx, uid, "anilist"); st != (store.TrackerStatus{Username: "bob"}) {
		t.Errorf("status = %+v", st)
	}
	if err := s.DeleteTracker(ctx, uid, "anilist"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TrackerUsername(ctx, uid, "anilist"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after delete err = %v", err)
	}
}

func TestPlexAccountTokenIsReplaced(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	for _, tok := range []string{"a", "b"} {
		if err := s.UpsertPlexAccount(ctx, uid, []byte(tok)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.PlexAccountToken(ctx, uid); err != nil || string(got) != "b" {
		t.Fatalf("token = %q, %v", got, err)
	}
	if err := s.InsertSettingIfMissing(ctx, "k", "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertSettingIfMissing(ctx, "k", "second"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Setting(ctx, "k"); got != "first" {
		t.Errorf("setting = %q; want first", got)
	}
}

func TestOnlyExpiredBackupsWithNewerOnesOfTheSameOriginAreDeleted(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	plex := store.BackupOrigin{Kind: "plex", Address: "http://plex", Identity: "plex:1", AccountID: "5001"}
	moved, otherAccount, unknownAccount, otherServer := plex, plex, plex, plex
	moved.Address = "http://elsewhere"
	otherAccount.AccountID, unknownAccount.AccountID = "5002", ""
	otherServer.Identity = "plex:2"
	type row struct {
		name       string
		daysOld    float64
		trigger    string
		origin     store.BackupOrigin
		incomplete bool
		empty      bool
	}
	for name, c := range map[string]struct {
		rows    []row
		deleted []string
	}{
		"only daily ones and those made before a restore or a mirror": {
			rows: []row{
				{name: "new", trigger: "daily"},
				{name: "daily", daysOld: 31, trigger: "daily"}, {name: "restore", daysOld: 31, trigger: "before_restore"}, {name: "mirror", daysOld: 31, trigger: "before_mirror"},
				{name: "manual", daysOld: 31, trigger: "manual"}, {name: "uploaded", daysOld: 31, trigger: "uploaded"},
			},
			deleted: []string{"daily", "mirror", "restore"},
		},
		"only after 30 days": {
			rows:    []row{{name: "new", trigger: "daily"}, {name: "30 days", daysOld: 30, trigger: "daily"}, {name: "older", daysOld: 30.01, trigger: "daily"}},
			deleted: []string{"older"},
		},
		"not the newest, however old": {
			rows:    []row{{name: "newest", daysOld: 400, trigger: "daily"}, {name: "older", daysOld: 401, trigger: "daily"}},
			deleted: []string{"older"},
		},
		"not the newest when made before a restore": {
			rows:    []row{{name: "newest", daysOld: 400, trigger: "before_restore"}, {name: "older", daysOld: 401, trigger: "daily"}},
			deleted: []string{"older"},
		},
		"not the newest when made before a mirror": {
			rows:    []row{{name: "newest", daysOld: 400, trigger: "before_mirror"}, {name: "older", daysOld: 401, trigger: "before_mirror"}},
			deleted: []string{"older"},
		},
		"once a newer one was made by hand": {
			rows:    []row{{name: "manual", daysOld: 40, trigger: "manual"}, {name: "daily", daysOld: 41, trigger: "daily"}},
			deleted: []string{"daily"},
		},
		"not for a newer upload, which can be anyone's": {
			rows: []row{{name: "uploaded", trigger: "uploaded"}, {name: "daily", daysOld: 41, trigger: "daily"}},
		},
		"not for a newer one of another server or account": {
			rows: []row{
				{name: "server", trigger: "daily", origin: otherServer}, {name: "account", trigger: "daily", origin: otherAccount},
				{name: "unknown account", trigger: "daily", origin: unknownAccount}, {name: "daily", daysOld: 41, trigger: "daily"},
			},
		},
		"for a newer one of the same server at another address": {
			rows:    []row{{name: "moved", trigger: "daily", origin: moved}, {name: "daily", daysOld: 41, trigger: "daily"}},
			deleted: []string{"daily"},
		},
		"not the newest whole one": {
			rows: []row{
				{name: "incomplete", trigger: "daily", incomplete: true}, {name: "old incomplete", daysOld: 31, trigger: "daily", incomplete: true},
				{name: "whole", daysOld: 50, trigger: "daily"}, {name: "older whole", daysOld: 51, trigger: "daily"},
			},
			deleted: []string{"old incomplete", "older whole"},
		},
		"all but the newest when none is whole": {
			rows:    []row{{name: "newest", daysOld: 40, trigger: "daily", incomplete: true}, {name: "older", daysOld: 41, trigger: "daily", incomplete: true}},
			deleted: []string{"older"},
		},
		"not for one dated in the future, left by a clock that was wrong": {
			rows: []row{{name: "future", daysOld: -3000, trigger: "daily"}, {name: "daily", daysOld: 41, trigger: "daily"}},
		},
		"not for a newer empty one, made before restoring a lost list": {
			rows:    []row{{name: "empty", trigger: "before_restore", empty: true}, {name: "older empty", daysOld: 40, trigger: "before_restore", empty: true}, {name: "last with entries", daysOld: 41, trigger: "daily"}},
			deleted: []string{"older empty"},
		},
		"all but one of those made at the same moment": {
			rows:    []row{{name: "first", daysOld: 41, trigger: "daily"}, {name: "second", daysOld: 41, trigger: "daily"}},
			deleted: []string{"first"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := newStore(t)
			uid, other := newUser(t, s), newUser(t, s)
			names := map[int64]string{}
			insert := func(userID int64, r row) int64 {
				if r.origin == (store.BackupOrigin{}) {
					r.origin = plex
				}
				b := store.NewBackup{UserID: userID, MadeAt: now.Add(-time.Duration(r.daysOld * 24 * float64(time.Hour))), Trigger: r.trigger, Origin: r.origin, Items: 1, ContentsEncrypted: []byte("sealed")}
				if r.empty {
					b.Items = 0
				}
				if r.incomplete {
					b.Incomplete = "not_authorised"
				}
				id, err := s.InsertBackup(ctx, b)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			for _, r := range c.rows {
				names[insert(uid, r)] = r.name
			}
			insert(other, row{daysOld: 500, trigger: "daily"})

			deleted, err := s.DeleteExpiredBackups(ctx, now.AddDate(0, 0, -30), now)
			if err != nil {
				t.Fatal(err)
			}

			var got []string
			for _, d := range deleted {
				got = append(got, names[d.ID])
				if d.UserID != uid {
					t.Errorf("deleted %+v, want only the first user's", d)
				}
			}
			slices.Sort(got)
			left, _ := s.ListBackups(ctx, uid)
			others, _ := s.ListBackups(ctx, other)
			if !slices.Equal(got, c.deleted) || len(left) != len(c.rows)-len(c.deleted) || len(others) != 1 {
				t.Errorf("deleted %v leaving %d and %d of another user, want %v deleted", got, len(left), len(others), c.deleted)
			}
		})
	}
}
