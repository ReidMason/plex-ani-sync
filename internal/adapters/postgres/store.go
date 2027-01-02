package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres/internal/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

var _ store.Store = (*Store)(nil)

func found[T any](v T, err error) (T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return v, store.ErrNotFound
	}
	return v, err
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func tsOrNull(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return ts(*t)
}

func timePtr(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	return &v.Time
}

func intPtr(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func int4(p *int) pgtype.Int4 {
	if p == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*p), Valid: true}
}

func textPtr(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func optionalText(p *string) pgtype.Text {
	if p == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *p, Valid: true}
}

func (s *Store) Ping(ctx context.Context) error {
	_, err := s.q.Ping(ctx)
	return err
}

func (s *Store) InTx(ctx context.Context, fn func(store.Store) error) error {
	if s.tx {
		return fn(s)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(&Store{pool: s.pool, q: s.q.WithTx(tx), tx: true}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) UpsertUser(ctx context.Context, issuer, subject string) (int64, error) {
	return s.q.UpsertUser(ctx, dbgen.UpsertUserParams{OidcIssuer: issuer, OidcSubject: subject})
}

func (s *Store) CreateSession(ctx context.Context, n store.NewSession) error {
	return s.q.CreateSession(ctx, dbgen.CreateSessionParams{IDHash: n.IDHash, UserID: n.UserID, DisplayName: n.DisplayName, ExpiresAt: ts(n.ExpiresAt)})
}

func (s *Store) RevokeSession(ctx context.Context, idHash []byte) error {
	return s.q.RevokeSession(ctx, idHash)
}

func (s *Store) SessionUser(ctx context.Context, idHash []byte, now time.Time) (store.SessionUser, error) {
	row, err := s.q.GetSessionUser(ctx, dbgen.GetSessionUserParams{IDHash: idHash, Now: ts(now)})
	return found(store.SessionUser{UserID: row.UserID, DisplayName: row.DisplayName}, err)
}

func (s *Store) ListAniListMedia(ctx context.Context, ids []int64) ([]store.AniListMedia, error) {
	rows, err := s.q.ListAniListMedia(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]store.AniListMedia, len(rows))
	for i, r := range rows {
		out[i] = store.AniListMedia{AniListID: int(r.AnilistID), Episodes: intPtr(r.Episodes), TitleRomaji: r.TitleRomaji, TitleEnglish: r.TitleEnglish, Missing: r.Missing, FetchedAt: r.FetchedAt.Time}
	}
	return out, nil
}

func (s *Store) UpsertAniListMedia(ctx context.Context, fetchedAt time.Time, media []store.AniListMedia) error {
	type row struct {
		AniListID    int    `json:"anilist_id"`
		Episodes     *int   `json:"episodes"`
		TitleRomaji  string `json:"title_romaji"`
		TitleEnglish string `json:"title_english"`
		Missing      bool   `json:"missing"`
	}
	rows := make([]row, len(media))
	for i, m := range media {
		rows[i] = row{AniListID: m.AniListID, Episodes: m.Episodes, TitleRomaji: m.TitleRomaji, TitleEnglish: m.TitleEnglish, Missing: m.Missing}
	}
	payload, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return s.q.UpsertAniListMedia(ctx, dbgen.UpsertAniListMediaParams{FetchedAt: ts(fetchedAt), Rows: payload})
}

func (s *Store) DeleteAniListMedia(ctx context.Context) error { return s.q.DeleteAniListMedia(ctx) }

func (s *Store) InsertAuditRecord(ctx context.Context, r store.AuditRecord) (int64, error) {
	return s.q.InsertAuditRecord(ctx, dbgen.InsertAuditRecordParams{
		UserID: r.UserID, CreatedAt: ts(r.CreatedAt), Trigger: r.Trigger, AnilistID: r.AniListID,
		BeforeStatus: optionalText(r.BeforeStatus), BeforeProgress: int4(r.BeforeProgress),
		AfterStatus: optionalText(r.AfterStatus), AfterProgress: int4(r.AfterProgress), Outcome: r.Outcome, DetailsEncrypted: r.DetailsEncrypted,
	})
}

func (s *Store) FinishAuditRecord(ctx context.Context, id int64, r store.AuditResult) error {
	return s.q.FinishAuditRecord(ctx, dbgen.FinishAuditRecordParams{
		ID: id, AfterStatus: optionalText(r.AfterStatus), AfterProgress: int4(r.AfterProgress), Outcome: r.Outcome, DetailsEncrypted: r.DetailsEncrypted,
	})
}

func (s *Store) ListAuditRecords(ctx context.Context, userID int64) ([]store.AuditRecord, error) {
	rows, err := s.q.ListAuditRecords(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.AuditRecord, len(rows))
	for i, r := range rows {
		out[i] = store.AuditRecord{
			ID: r.ID, UserID: userID, CreatedAt: r.CreatedAt.Time, Trigger: r.Trigger, AniListID: r.AnilistID,
			BeforeStatus: textPtr(r.BeforeStatus), BeforeProgress: intPtr(r.BeforeProgress),
			AfterStatus: textPtr(r.AfterStatus), AfterProgress: intPtr(r.AfterProgress), Outcome: r.Outcome, DetailsEncrypted: r.DetailsEncrypted,
		}
	}
	return out, nil
}

func (s *Store) CountMappings(ctx context.Context) (int64, error) { return s.q.CountMappings(ctx) }

func (s *Store) DeleteDatasetMappings(ctx context.Context) error {
	return s.q.DeleteDatasetMappings(ctx)
}

func (s *Store) DeleteCustomMappings(ctx context.Context) error { return s.q.DeleteCustomMappings(ctx) }

func (s *Store) InsertMappings(ctx context.Context, origin string, rows []store.Mapping) error {
	type row struct {
		TVDBID            int64 `json:"tvdb_id"`
		TVDBSeason        int   `json:"tvdb_season"`
		FirstEpisode      int   `json:"first_episode"`
		LastEpisode       *int  `json:"last_episode"`
		AniListID         int64 `json:"anilist_id"`
		EntryFirstEpisode int   `json:"entry_first_episode"`
		EntryLastEpisode  *int  `json:"entry_last_episode"`
		AniDBID           int   `json:"anidb_id"`
	}
	payload := make([]row, len(rows))
	for i, m := range rows {
		payload[i] = row(m)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.q.InsertMappings(ctx, dbgen.InsertMappingsParams{Origin: origin, Rows: raw})
}

func mapping(tvdbID int64, season, first int32, last pgtype.Int4, anilistID int64, entryFirst int32, entryLast pgtype.Int4) store.Mapping {
	return store.Mapping{
		TVDBID: tvdbID, TVDBSeason: int(season), FirstEpisode: int(first), LastEpisode: intPtr(last),
		AniListID: anilistID, EntryFirstEpisode: int(entryFirst), EntryLastEpisode: intPtr(entryLast),
	}
}

func (s *Store) ListMappingsForShows(ctx context.Context, tvdbIDs []int64) ([]store.Mapping, error) {
	rows, err := s.q.ListMappingsForShows(ctx, tvdbIDs)
	if err != nil {
		return nil, err
	}
	out := make([]store.Mapping, len(rows))
	for i, r := range rows {
		out[i] = mapping(r.TvdbID, r.TvdbSeason, r.FirstEpisode, r.LastEpisode, r.AnilistID, r.EntryFirstEpisode, r.EntryLastEpisode)
	}
	return out, nil
}

func (s *Store) ListCustomMappings(ctx context.Context) ([]store.Mapping, error) {
	rows, err := s.q.ListCustomMappings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.Mapping, len(rows))
	for i, r := range rows {
		out[i] = mapping(r.TvdbID, r.TvdbSeason, r.FirstEpisode, r.LastEpisode, r.AnilistID, r.EntryFirstEpisode, r.EntryLastEpisode)
	}
	return out, nil
}

func (s *Store) DeleteTMDBLinks(ctx context.Context) error { return s.q.DeleteTMDBLinks(ctx) }

func (s *Store) InsertTMDBLinks(ctx context.Context, links []store.TMDBLink) error {
	type row struct {
		TMDBID int64 `json:"tmdb_id"`
		TVDBID int64 `json:"tvdb_id"`
	}
	payload := make([]row, len(links))
	for i, l := range links {
		payload[i] = row(l)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.q.InsertTMDBLinks(ctx, raw)
}

func (s *Store) ListTVDBIDsForTMDB(ctx context.Context, tmdbIDs []int64) ([]store.TMDBLink, error) {
	rows, err := s.q.ListTVDBIDsForTMDB(ctx, tmdbIDs)
	if err != nil {
		return nil, err
	}
	out := make([]store.TMDBLink, len(rows))
	for i, r := range rows {
		out[i] = store.TMDBLink{TMDBID: r.TmdbID, TVDBID: r.TvdbID}
	}
	return out, nil
}

func (s *Store) InsertSettingIfMissing(ctx context.Context, key, value string) error {
	return s.q.InsertSettingIfMissing(ctx, dbgen.InsertSettingIfMissingParams{Key: key, Value: value})
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	return found(s.q.GetSetting(ctx, key))
}

func (s *Store) UpsertPlexAccount(ctx context.Context, userID int64, tokenEncrypted []byte) error {
	return s.q.UpsertPlexAccount(ctx, dbgen.UpsertPlexAccountParams{UserID: userID, TokenEncrypted: tokenEncrypted})
}

func (s *Store) PlexAccountToken(ctx context.Context, userID int64) ([]byte, error) {
	return found(s.q.GetPlexAccount(ctx, userID))
}

func mediaSourceOf(r dbgen.GetMediaSourceRow) store.MediaSource {
	return store.MediaSource{ID: r.ID, URL: r.Url, Kind: r.Kind, MirrorDirection: store.MirrorDirection(r.MirrorDirection)}
}

func (s *Store) InsertMediaSource(ctx context.Context, userID int64, url, kind string) (store.MediaSource, error) {
	r, err := s.q.InsertMediaSource(ctx, dbgen.InsertMediaSourceParams{UserID: userID, Url: url, Kind: kind})
	return found(mediaSourceOf(dbgen.GetMediaSourceRow(r)), err)
}

func (s *Store) ListMediaSources(ctx context.Context, userID int64) ([]store.MediaSource, error) {
	rows, err := s.q.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.MediaSource, len(rows))
	for i, r := range rows {
		out[i] = mediaSourceOf(dbgen.GetMediaSourceRow(r))
	}
	return out, nil
}

func (s *Store) SetMirrorDirection(ctx context.Context, id, userID int64, direction store.MirrorDirection) (bool, error) {
	n, err := s.q.SetMirrorDirection(ctx, dbgen.SetMirrorDirectionParams{ID: id, UserID: userID, MirrorDirection: string(direction)})
	return n > 0, err
}

func (s *Store) DeleteMediaSource(ctx context.Context, id, userID int64) (bool, error) {
	n, err := s.q.DeleteMediaSource(ctx, dbgen.DeleteMediaSourceParams{ID: id, UserID: userID})
	return n > 0, err
}

func (s *Store) MediaSource(ctx context.Context, id, userID int64) (store.MediaSource, error) {
	r, err := s.q.GetMediaSource(ctx, dbgen.GetMediaSourceParams{ID: id, UserID: userID})
	return found(mediaSourceOf(dbgen.GetMediaSourceRow(r)), err)
}

func (s *Store) LockMediaSource(ctx context.Context, id, userID int64) (store.MediaSource, error) {
	r, err := s.q.LockMediaSource(ctx, dbgen.LockMediaSourceParams{ID: id, UserID: userID})
	return found(mediaSourceOf(dbgen.GetMediaSourceRow(r)), err)
}

func (s *Store) SaveJellyfinSignIn(ctx context.Context, mediaSourceID int64, n store.JellyfinSignIn) error {
	return s.q.SaveJellyfinSignIn(ctx, dbgen.SaveJellyfinSignInParams{
		MediaSourceID: mediaSourceID, TokenEncrypted: n.TokenEncrypted, DeviceID: n.DeviceID, JellyfinUserID: n.JellyfinUserID,
	})
}

func (s *Store) JellyfinSignIn(ctx context.Context, mediaSourceID int64) (store.JellyfinSignIn, error) {
	r, err := s.q.GetJellyfinSignIn(ctx, mediaSourceID)
	return found(store.JellyfinSignIn{TokenEncrypted: r.TokenEncrypted, DeviceID: r.DeviceID, JellyfinUserID: r.JellyfinUserID, Rejected: r.Rejected}, err)
}

func (s *Store) SetJellyfinSignInRejected(ctx context.Context, mediaSourceID int64, deviceID string, rejected bool) error {
	return s.q.SetJellyfinSignInRejected(ctx, dbgen.SetJellyfinSignInRejectedParams{MediaSourceID: mediaSourceID, DeviceID: deviceID, Rejected: rejected})
}

type libraryRow = struct {
	LibraryKey string
	Title      string
}

func selectedLibraries[R ~libraryRow](rows []R) []store.SelectedLibrary {
	out := make([]store.SelectedLibrary, len(rows))
	for i, r := range rows {
		row := libraryRow(r)
		out[i] = store.SelectedLibrary{Key: row.LibraryKey, Title: row.Title}
	}
	return out
}

func (s *Store) ListSelectedLibraries(ctx context.Context, mediaSourceID int64) ([]store.SelectedLibrary, error) {
	rows, err := s.q.ListSelectedLibraries(ctx, mediaSourceID)
	return selectedLibraries(rows), err
}

func (s *Store) ClearAnimeLibrariesExcept(ctx context.Context, mediaSourceID int64, keys []string) error {
	return s.q.ClearAnimeLibrariesExcept(ctx, dbgen.ClearAnimeLibrariesExceptParams{MediaSourceID: mediaSourceID, LibraryKeys: notNull(keys)})
}

func (s *Store) AddAnimeLibraries(ctx context.Context, mediaSourceID int64, libraries []store.SelectedLibrary) error {
	params := dbgen.AddAnimeLibrariesParams{MediaSourceID: mediaSourceID}
	for _, l := range libraries {
		params.LibraryKeys = append(params.LibraryKeys, l.Key)
		params.Titles = append(params.Titles, l.Title)
	}
	return s.q.AddAnimeLibraries(ctx, params)
}

func (s *Store) ListAnimeLibrariesForUser(ctx context.Context, userID int64) ([]store.AnimeLibrary, error) {
	rows, err := s.q.ListAnimeLibrariesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.AnimeLibrary, len(rows))
	for i, r := range rows {
		out[i] = store.AnimeLibrary{MediaSourceID: r.MediaSourceID, URL: r.Url, Kind: r.Kind, LibraryKey: r.LibraryKey}
	}
	return out, nil
}

func (s *Store) ListMirrorLibraries(ctx context.Context, mediaSourceID int64) ([]store.SelectedLibrary, error) {
	rows, err := s.q.ListMirrorLibraries(ctx, mediaSourceID)
	return selectedLibraries(rows), err
}

func (s *Store) ClearMirrorLibrariesExcept(ctx context.Context, mediaSourceID int64, keys []string) error {
	return s.q.ClearMirrorLibrariesExcept(ctx, dbgen.ClearMirrorLibrariesExceptParams{MediaSourceID: mediaSourceID, LibraryKeys: notNull(keys)})
}

func (s *Store) AddMirrorLibraries(ctx context.Context, mediaSourceID int64, libraries []store.SelectedLibrary) error {
	params := dbgen.AddMirrorLibrariesParams{MediaSourceID: mediaSourceID}
	for _, l := range libraries {
		params.LibraryKeys = append(params.LibraryKeys, l.Key)
		params.Titles = append(params.Titles, l.Title)
	}
	return s.q.AddMirrorLibraries(ctx, params)
}

func (s *Store) MirrorLibraryKeys(ctx context.Context, userID int64) (map[int64][]string, error) {
	rows, err := s.q.ListMirrorLibraryKeysForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	keys := map[int64][]string{}
	for _, r := range rows {
		keys[r.MediaSourceID] = append(keys[r.MediaSourceID], r.LibraryKey)
	}
	return keys, nil
}

func (s *Store) Schedule(ctx context.Context, userID int64) (store.Schedule, error) {
	r, err := s.q.GetScheduledSync(ctx, userID)
	return found(store.Schedule{Enabled: r.Enabled, Mode: r.Mode}, err)
}

func (s *Store) UpsertSchedule(ctx context.Context, userID int64, enabled bool, mode string, now time.Time) error {
	return s.q.UpsertScheduledSync(ctx, dbgen.UpsertScheduledSyncParams{UserID: userID, Enabled: enabled, Mode: mode, Now: ts(now)})
}

func (s *Store) ScheduledMirror(ctx context.Context, userID int64) (store.ScheduledMirror, error) {
	r, err := s.q.GetScheduledMirror(ctx, userID)
	return found(store.ScheduledMirror{Enabled: r.Enabled, EnabledAt: timePtr(r.EnabledAt), LastSucceededAt: timePtr(r.LastSucceededAt), NeedsStartingPoint: r.NeedsStartingPoint}, err)
}

func (s *Store) SetScheduledMirror(ctx context.Context, userID int64, enabled bool, now time.Time) (bool, error) {
	return s.q.UpsertScheduledMirror(ctx, dbgen.UpsertScheduledMirrorParams{UserID: userID, Enabled: enabled, Now: ts(now)})
}

func (s *Store) FinishStartingPoint(ctx context.Context, userID int64, enabledAt time.Time) error {
	return s.q.FinishStartingPoint(ctx, dbgen.FinishStartingPointParams{UserID: userID, EnabledAt: ts(enabledAt)})
}

func (s *Store) MarkScheduledMirrorSucceeded(ctx context.Context, userID int64, at time.Time) error {
	return s.q.MarkScheduledMirrorSucceeded(ctx, dbgen.MarkScheduledMirrorSucceededParams{UserID: userID, LastSucceededAt: ts(at)})
}

func (s *Store) WebhookMirror(ctx context.Context, userID int64) (store.WebhookMirror, error) {
	r, err := s.q.GetWebhookMirror(ctx, userID)
	return found(store.WebhookMirror{Enabled: r.Enabled, EnabledAt: timePtr(r.EnabledAt), NeedsStartingPoint: r.NeedsStartingPoint}, err)
}

func (s *Store) SetWebhookMirror(ctx context.Context, userID int64, enabled bool, now time.Time) (bool, error) {
	return s.q.UpsertWebhookMirror(ctx, dbgen.UpsertWebhookMirrorParams{UserID: userID, Enabled: enabled, Now: ts(now)})
}

func (s *Store) FinishWebhookStartingPoint(ctx context.Context, userID int64, enabledAt time.Time) error {
	return s.q.FinishWebhookStartingPoint(ctx, dbgen.FinishWebhookStartingPointParams{UserID: userID, EnabledAt: ts(enabledAt)})
}

func (s *Store) SaveWebhookFailure(ctx context.Context, userID int64, f store.WebhookFailure) error {
	return s.q.UpsertWebhookFailure(ctx, dbgen.UpsertWebhookFailureParams{UserID: userID, Failure: f.Failure, FailedAt: ts(f.FailedAt)})
}

func (s *Store) WebhookFailure(ctx context.Context, userID int64) (store.WebhookFailure, error) {
	r, err := s.q.GetWebhookFailure(ctx, userID)
	return found(store.WebhookFailure{Failure: r.Failure, FailedAt: r.FailedAt.Time}, err)
}

func (s *Store) DeleteWebhookFailure(ctx context.Context, userID int64) error {
	return s.q.DeleteWebhookFailure(ctx, userID)
}

func (s *Store) ListUsersWithDailyWork(ctx context.Context) ([]int64, error) {
	return s.q.ListUsersWithDailyWork(ctx)
}

func (s *Store) EnabledSchedule(ctx context.Context, userID int64) (store.EnabledSchedule, error) {
	r, err := s.q.GetEnabledScheduledSync(ctx, userID)
	return found(enabledSchedule(r), err)
}

func enabledSchedule(r dbgen.GetEnabledScheduledSyncRow) store.EnabledSchedule {
	return store.EnabledSchedule{UserID: r.UserID, Username: r.Username, Mode: r.Mode, EnabledAt: timePtr(r.EnabledAt), LastSucceededAt: timePtr(r.LastSucceededAt)}
}

func (s *Store) MarkScheduleSucceeded(ctx context.Context, userID int64, at time.Time) error {
	return s.q.MarkScheduledSyncSucceeded(ctx, dbgen.MarkScheduledSyncSucceededParams{UserID: userID, LastSucceededAt: ts(at)})
}

func (s *Store) UpsertSyncPlan(ctx context.Context, p store.NewSyncPlan) error {
	return s.q.UpsertSyncPlan(ctx, dbgen.UpsertSyncPlanParams{UserID: p.UserID, Plan: p.Plan, ComputedAt: ts(p.ComputedAt), Trigger: p.Trigger, Outcome: p.Outcome, Mode: p.Mode})
}

func (s *Store) SyncPlan(ctx context.Context, userID int64) (store.SyncPlan, error) {
	r, err := s.q.GetSyncPlan(ctx, userID)
	return found(store.SyncPlan{
		Plan: r.Plan, ComputedAt: r.ComputedAt.Time, Trigger: r.Trigger, Outcome: r.Outcome, Mode: r.Mode,
		Written: int(r.Written), Failed: r.Failed, Notice: r.Notice.String,
	}, err)
}

func (s *Store) RecordFailedSyncPlan(ctx context.Context, userID int64, computedAt time.Time, trigger string) error {
	return s.q.RecordFailedSyncPlan(ctx, dbgen.RecordFailedSyncPlanParams{UserID: userID, ComputedAt: ts(computedAt), Trigger: trigger})
}

func (s *Store) RecordSyncPlanApplied(ctx context.Context, p store.AppliedSyncPlan) error {
	return s.q.RecordSyncPlanApplied(ctx, dbgen.RecordSyncPlanAppliedParams{
		UserID: p.UserID, Mode: p.Mode, Written: int32(p.Written), Failed: p.Failed,
		Notice: pgtype.Text{String: p.Notice, Valid: p.Notice != ""}, Outcome: p.Outcome, Plan: p.Plan,
	})
}

func (s *Store) RecordManualApply(ctx context.Context, a store.ManualApply) error {
	return s.q.RecordManualApply(ctx, dbgen.RecordManualApplyParams{UserID: a.UserID, Plan: a.Plan, Written: int32(a.Written), Failed: a.Failed})
}

func (s *Store) DeleteSyncPlan(ctx context.Context, userID int64) error {
	return s.q.DeleteSyncPlan(ctx, userID)
}

func (s *Store) SaveMirrorPlan(ctx context.Context, userID int64, p store.MirrorPlan) error {
	return s.q.UpsertMirrorPlan(ctx, dbgen.UpsertMirrorPlanParams{UserID: userID, Plan: p.Plan, MadeAt: ts(p.MadeAt)})
}

func (s *Store) DeleteMirrorPlan(ctx context.Context, userID int64) error {
	return s.q.DeleteMirrorPlan(ctx, userID)
}

func (s *Store) MirrorPlan(ctx context.Context, userID int64) (store.MirrorPlan, error) {
	r, err := s.q.GetMirrorPlan(ctx, userID)
	return found(store.MirrorPlan{Plan: r.Plan, MadeAt: r.MadeAt.Time}, err)
}

func (s *Store) SaveMirrorRun(ctx context.Context, userID int64, r store.MirrorRun) error {
	return s.q.UpsertMirrorRun(ctx, dbgen.UpsertMirrorRunParams{UserID: userID, Run: r.Run, RanAt: ts(r.RanAt)})
}

func (s *Store) LastMirrorRun(ctx context.Context, userID int64) (store.MirrorRun, error) {
	r, err := s.q.GetMirrorRun(ctx, userID)
	return found(store.MirrorRun{Run: r.Run, RanAt: r.RanAt.Time}, err)
}

func (s *Store) InsertMirrorRecord(ctx context.Context, r store.MirrorRecord) (int64, error) {
	e := r.Episode
	return s.q.InsertMirrorRecord(ctx, dbgen.InsertMirrorRecordParams{
		UserID: r.UserID, WrittenBy: string(r.WrittenBy), Trigger: r.Trigger, MarkedAs: string(r.MarkedAs), AttemptedAt: ts(r.AttemptedAt), MediaSourceUrl: r.MediaSourceURL, MediaSourceKind: r.MediaSourceKind, ItemID: r.ItemID,
		ShowTvdbID: e.ShowTVDBID, ShowTitle: r.ShowTitle, Season: int32(e.Season), EpisodeNumber: int4(e.Number), LastEpisodeNumber: int4(e.LastNumber),
		EpisodeTitle: r.EpisodeTitle, EpisodeTvdbID: e.TVDBID, EpisodeTmdbID: e.TMDBID, EpisodeImdbID: e.IMDBID,
		RealPlayedAt: tsOrNull(r.RealPlayedAt), Outcome: string(r.Result.Outcome), Failure: r.Result.Failure, MediaSourceIdentity: r.MediaSourceIdentity,
	})
}

func (s *Store) FinishMirrorRecord(ctx context.Context, id int64, result store.MirrorResult) error {
	return s.q.FinishMirrorRecord(ctx, dbgen.FinishMirrorRecordParams{
		ID: id, Outcome: string(result.Outcome), Failure: result.Failure, ShownPlayedAt: tsOrNull(result.ShownPlayedAt),
	})
}

func (s *Store) ListMirrorRecords(ctx context.Context, userID int64) ([]store.MirrorRecord, error) {
	rows, err := s.q.ListMirrorRecords(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.MirrorRecord, len(rows))
	for i, r := range rows {
		out[i] = store.MirrorRecord{
			ID: r.ID, UserID: userID, WrittenBy: store.MirrorWriter(r.WrittenBy), Trigger: r.Trigger, MarkedAs: store.MarkedAs(r.MarkedAs), AttemptedAt: r.AttemptedAt.Time, MediaSourceURL: r.MediaSourceUrl, MediaSourceKind: r.MediaSourceKind,
			ShowTitle: r.ShowTitle, EpisodeTitle: r.EpisodeTitle,
			Episode: store.MirroredEpisode{Season: int(r.Season), Number: intPtr(r.EpisodeNumber), LastNumber: intPtr(r.LastEpisodeNumber)},
			Result:  store.MirrorResult{Outcome: store.MirrorOutcome(r.Outcome), Failure: r.Failure},
		}
	}
	return out, nil
}

func (s *Store) ListFalsePlays(ctx context.Context, userID int64) ([]store.FalsePlay, error) {
	rows, err := s.q.ListFalsePlays(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.FalsePlay, len(rows))
	for i, r := range rows {
		out[i] = store.FalsePlay{
			MediaSourceIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, AttemptedAt: r.AttemptedAt.Time,
			Episode: store.MirroredEpisode{
				ShowTVDBID: r.ShowTvdbID, Season: int(r.Season), Number: intPtr(r.EpisodeNumber), LastNumber: intPtr(r.LastEpisodeNumber),
				TVDBID: r.EpisodeTvdbID, TMDBID: r.EpisodeTmdbID, IMDBID: r.EpisodeImdbID,
			},
			EpisodeTitle: r.EpisodeTitle, ShownPlayedAt: timePtr(r.ShownPlayedAt), RealPlayedAt: timePtr(r.RealPlayedAt), UnwatchedAt: timePtr(r.UnwatchedAt),
		}
	}
	return out, nil
}

func (s *Store) ListRestoredPlays(ctx context.Context, userID int64) ([]store.RestoredPlay, error) {
	rows, err := s.q.ListRestoredPlays(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.RestoredPlay, len(rows))
	for i, r := range rows {
		out[i] = store.RestoredPlay{
			MediaSourceIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, AttemptedAt: r.AttemptedAt.Time,
			Episode: store.MirroredEpisode{
				ShowTVDBID: r.ShowTvdbID, Season: int(r.Season), Number: intPtr(r.EpisodeNumber), LastNumber: intPtr(r.LastEpisodeNumber),
				TVDBID: r.EpisodeTvdbID, TMDBID: r.EpisodeTmdbID, IMDBID: r.EpisodeImdbID,
			},
		}
	}
	return out, nil
}

func (s *Store) InsertBackup(ctx context.Context, b store.NewBackup) (int64, error) {
	return s.q.InsertBackup(ctx, dbgen.InsertBackupParams{
		UserID: b.UserID, MadeAt: ts(b.MadeAt), Trigger: b.Trigger, OriginKind: b.Origin.Kind, OriginAddress: b.Origin.Address, OriginIdentity: b.Origin.Identity, OriginAccountID: b.Origin.AccountID,
		Items: int32(b.Items), Incomplete: b.Incomplete, ContentsEncrypted: b.ContentsEncrypted,
	})
}

func (s *Store) ListBackups(ctx context.Context, userID int64) ([]store.Backup, error) {
	rows, err := s.q.ListBackups(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.Backup, len(rows))
	for i, r := range rows {
		out[i] = store.Backup{
			ID: r.ID, MadeAt: r.MadeAt.Time, Trigger: r.Trigger, Items: int(r.Items), Incomplete: r.Incomplete,
			Origin: store.BackupOrigin{Kind: r.OriginKind, Address: r.OriginAddress, Identity: r.OriginIdentity},
		}
	}
	return out, nil
}

func (s *Store) BackupContents(ctx context.Context, id, userID int64) (store.BackupContents, error) {
	r, err := s.q.GetBackupContents(ctx, dbgen.GetBackupContentsParams{ID: id, UserID: userID})
	return found(store.BackupContents{MadeAt: r.MadeAt.Time, OriginKind: r.OriginKind, Encrypted: r.ContentsEncrypted}, err)
}

func (s *Store) DeleteExpiredBackups(ctx context.Context, madeBefore, now time.Time) ([]store.DeletedBackup, error) {
	rows, err := s.q.DeleteExpiredBackups(ctx, dbgen.DeleteExpiredBackupsParams{MadeBefore: ts(madeBefore), Now: ts(now)})
	if err != nil {
		return nil, err
	}
	out := make([]store.DeletedBackup, len(rows))
	for i, r := range rows {
		out[i] = store.DeletedBackup(r)
	}
	return out, nil
}

func (s *Store) DailyBackups(ctx context.Context, userID int64) (bool, error) {
	return found(s.q.GetDailyBackups(ctx, userID))
}

func (s *Store) SetDailyBackups(ctx context.Context, userID int64, enabled bool) error {
	return s.q.SetDailyBackups(ctx, dbgen.SetDailyBackupsParams{ID: userID, DailyBackups: enabled})
}

func (s *Store) MediaSourceBackupAttempts(ctx context.Context, userID int64) (map[int64]store.BackupAttempts, error) {
	rows, err := s.q.ListMediaSourceBackupAttempts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]store.BackupAttempts, len(rows))
	for _, r := range rows {
		out[r.ID] = store.BackupAttempts{LastMadeAt: timePtr(r.BackedUpAt), Failure: r.BackupFailure, FailedAt: timePtr(r.BackupFailedAt)}
	}
	return out, nil
}

func (s *Store) RecordMediaSourceBackedUp(ctx context.Context, mediaSourceID int64, at time.Time) error {
	return s.q.RecordMediaSourceBackedUp(ctx, dbgen.RecordMediaSourceBackedUpParams{ID: mediaSourceID, BackedUpAt: ts(at)})
}

func (s *Store) RecordMediaSourceBackupFailed(ctx context.Context, mediaSourceID int64, failure string, at time.Time) error {
	return s.q.RecordMediaSourceBackupFailed(ctx, dbgen.RecordMediaSourceBackupFailedParams{ID: mediaSourceID, BackupFailure: failure, BackupFailedAt: ts(at)})
}

func (s *Store) TrackerBackupAttempts(ctx context.Context, userID int64, kind string) (store.BackupAttempts, error) {
	r, err := s.q.GetTrackerBackupAttempts(ctx, dbgen.GetTrackerBackupAttemptsParams{UserID: userID, Kind: kind})
	return found(store.BackupAttempts{LastMadeAt: timePtr(r.BackedUpAt), Failure: r.BackupFailure, FailedAt: timePtr(r.BackupFailedAt)}, err)
}

func (s *Store) RecordTrackerBackedUp(ctx context.Context, userID int64, kind, username string, at time.Time) error {
	return s.q.RecordTrackerBackedUp(ctx, dbgen.RecordTrackerBackedUpParams{UserID: userID, Kind: kind, Username: username, BackedUpAt: ts(at)})
}

func (s *Store) RecordTrackerBackupFailed(ctx context.Context, userID int64, kind, username, failure string, at time.Time) error {
	return s.q.RecordTrackerBackupFailed(ctx, dbgen.RecordTrackerBackupFailedParams{UserID: userID, Kind: kind, Username: username, BackupFailure: failure, BackupFailedAt: ts(at)})
}

func (s *Store) SaveRestorePlan(ctx context.Context, userID int64, p store.RestorePlan) error {
	return s.q.UpsertRestorePlan(ctx, dbgen.UpsertRestorePlanParams{UserID: userID, PlanEncrypted: p.PlanEncrypted, MadeAt: ts(p.MadeAt)})
}

func (s *Store) RestorePlan(ctx context.Context, userID int64) (store.RestorePlan, error) {
	r, err := s.q.GetRestorePlan(ctx, userID)
	return found(store.RestorePlan{PlanEncrypted: r.PlanEncrypted, MadeAt: r.MadeAt.Time}, err)
}

func (s *Store) DeleteBackup(ctx context.Context, id, userID int64) (bool, error) {
	n, err := s.q.DeleteBackup(ctx, dbgen.DeleteBackupParams{ID: id, UserID: userID})
	return n > 0, err
}

func (s *Store) UpsertTracker(ctx context.Context, userID int64, kind, username string) error {
	return s.q.UpsertTracker(ctx, dbgen.UpsertTrackerParams{UserID: userID, Kind: kind, Username: username})
}

func (s *Store) UpsertAuthorisedTracker(ctx context.Context, userID int64, kind, username string, tokenEncrypted []byte) error {
	return s.q.UpsertAuthorisedTracker(ctx, dbgen.UpsertAuthorisedTrackerParams{UserID: userID, Kind: kind, Username: username, TokenEncrypted: tokenEncrypted})
}

func (s *Store) TrackerUsername(ctx context.Context, userID int64, kind string) (string, error) {
	return found(s.q.GetTrackerUsername(ctx, dbgen.GetTrackerUsernameParams{UserID: userID, Kind: kind}))
}

func (s *Store) TrackerStatus(ctx context.Context, userID int64, kind string) (store.TrackerStatus, error) {
	r, err := s.q.GetTrackerStatus(ctx, dbgen.GetTrackerStatusParams{UserID: userID, Kind: kind})
	return found(store.TrackerStatus{Username: r.Username, Authorised: r.Authorised}, err)
}

func (s *Store) TrackerToken(ctx context.Context, userID int64, kind string) ([]byte, error) {
	return found(s.q.GetTrackerToken(ctx, dbgen.GetTrackerTokenParams{UserID: userID, Kind: kind}))
}

func (s *Store) DeleteTracker(ctx context.Context, userID int64, kind string) error {
	return s.q.DeleteTracker(ctx, dbgen.DeleteTrackerParams{UserID: userID, Kind: kind})
}

func (s *Store) InsertWebhookAddressIfMissing(ctx context.Context, mediaSourceID, userID int64, hash, encrypted []byte) error {
	return s.q.InsertWebhookAddressIfMissing(ctx, dbgen.InsertWebhookAddressIfMissingParams{MediaSourceID: mediaSourceID, UserID: userID, AddressHash: hash, AddressEncrypted: encrypted})
}

func (s *Store) ReplaceWebhookAddress(ctx context.Context, mediaSourceID, userID int64, hash, encrypted []byte) (bool, error) {
	n, err := s.q.ReplaceWebhookAddress(ctx, dbgen.ReplaceWebhookAddressParams{MediaSourceID: mediaSourceID, UserID: userID, AddressHash: hash, AddressEncrypted: encrypted})
	return n > 0, err
}

func (s *Store) WebhookAddress(ctx context.Context, mediaSourceID, userID int64) (store.WebhookAddress, error) {
	r, err := s.q.GetWebhookAddress(ctx, dbgen.GetWebhookAddressParams{MediaSourceID: mediaSourceID, UserID: userID})
	return found(store.WebhookAddress{Encrypted: r.AddressEncrypted, LastMessageAt: timePtr(r.LastMessageAt)}, err)
}

func (s *Store) MediaSourceByWebhookAddress(ctx context.Context, hash []byte) (store.OwnedMediaSource, error) {
	r, err := s.q.FindWebhookSource(ctx, hash)
	src := store.MediaSource{ID: r.ID, URL: r.Url, Kind: r.Kind, MirrorDirection: store.MirrorDirection(r.MirrorDirection)}
	return found(store.OwnedMediaSource{MediaSource: src, UserID: r.UserID}, err)
}

func (s *Store) RecordWebhookMessage(ctx context.Context, hash []byte, arrivedAt time.Time) (bool, error) {
	n, err := s.q.RecordWebhookMessage(ctx, dbgen.RecordWebhookMessageParams{AddressHash: hash, ArrivedAt: ts(arrivedAt)})
	return n > 0, err
}
