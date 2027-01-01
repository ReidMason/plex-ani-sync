package syncing

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type backupTrigger string

const (
	backupManual        backupTrigger = "manual"
	backupDaily         backupTrigger = "daily"
	backupBeforeRestore backupTrigger = "before_restore"
)

// ErrNothingToBackUp means the User has no Media Source or Tracker that can be backed up.
var ErrNothingToBackUp = errors.New("no media source or tracker to back up")

var errNoEpisodes = errors.New("media source has no episodes")

type backupOriginJSON struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
}

// Backup describes a saved Backup. Items counts Episodes, or a Tracker's Entries.
type Backup struct {
	ID      int64            `json:"id"`
	MadeAt  time.Time        `json:"madeAt"`
	Trigger string           `json:"trigger"`
	Origin  backupOriginJSON `json:"origin"`
	Items   int              `json:"items"`
	// IncompleteReason is empty for a whole Backup.
	IncompleteReason string `json:"incompleteReason,omitempty"`
}

func backupOf(b store.Backup) Backup {
	return Backup{ID: b.ID, MadeAt: b.MadeAt.UTC(), Trigger: b.Trigger, Origin: backupOriginJSON{Kind: b.Origin.Kind, Address: b.Origin.Address}, Items: b.Items, IncompleteReason: whyIncomplete(backup.Incompleteness(b.Incomplete))}
}

type failedBackupJSON struct {
	unavailableJSON
	Reason   string    `json:"reason"`
	FailedAt time.Time `json:"failedAt,omitzero"`
	failure  backupFailure
}

// BackupTarget is the one Media Source or Tracker, named by its kind, to back up; without either it is all of them.
type BackupTarget struct {
	MediaSourceID *int64  `json:"mediaSourceId,omitempty"`
	Tracker       *string `json:"tracker,omitempty"`
}

// BackupsMade has the Media Sources and Trackers that could not be backed up, and why.
type BackupsMade struct {
	Backups        []Backup            `json:"backups"`
	Unavailable    []failedBackupJSON  `json:"unavailableMediaSources"`
	FailedTrackers []failedTrackerJSON `json:"failedTrackers"`
}

// BackupStatus has no Run when none are being made. Unavailable and FailedTrackers have each one whose last attempt failed.
type BackupStatus struct {
	Run            *BackupRun          `json:"run"`
	Unavailable    []failedBackupJSON  `json:"unavailableMediaSources"`
	FailedTrackers []failedTrackerJSON `json:"failedTrackers"`
}

// Backups returns the newest first.
func (sy *syncer) Backups(ctx context.Context, userID int64) ([]Backup, error) {
	rows, err := sy.db.ListBackups(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Backup, len(rows))
	for i, row := range rows {
		out[i] = backupOf(row)
	}
	return out, nil
}

// DeleteBackup reports false when the Backup is not the user's.
func (sy *syncer) DeleteBackup(ctx context.Context, userID, id int64) (deleted bool, err error) {
	deleted, err = sy.db.DeleteBackup(ctx, id, userID)
	if deleted {
		sy.logger.Info("backup deleted", "user_id", userID, "backup_id", id)
	}
	return deleted, err
}

func (sy *syncer) BackupStatus(ctx context.Context, userID int64) (BackupStatus, error) {
	sources, trackers, err := sy.lastFailures(ctx, userID)
	return BackupStatus{Run: sy.coordinator.reported(userID).backup, Unavailable: sources, FailedTrackers: trackers}, err
}

// MakeBackups backs up what target says. Each Backup succeeds or fails on its own. It returns store.ErrNotFound when target is not the user's, ErrNothingToBackUp, or ErrSyncInProgress while another run is active.
func (sy *syncer) MakeBackups(userID int64, target BackupTarget) (BackupsMade, error) {
	startedAt := sy.now()
	release, ok := sy.coordinator.exclusive(userID, reportedRun{backup: &BackupRun{StartedAt: startedAt, BackupTarget: target}})
	if !ok {
		return BackupsMade{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets the Backups.
	ctx := sy.runCtx
	origins, err := sy.originsToBackUp(ctx, userID, target)
	if err != nil {
		return BackupsMade{}, err
	}
	return sy.backUp(ctx, userID, origins, backupManual, startedAt)
}

// backupOrigins has no aniListUsername when AniList isn't to be backed up.
type backupOrigins struct {
	sources         []store.MediaSource
	aniListUsername *string
}

func (sy *syncer) originsToBackUp(ctx context.Context, userID int64, target BackupTarget) (backupOrigins, error) {
	if target.MediaSourceID != nil {
		source, err := sy.db.MediaSource(ctx, *target.MediaSourceID, userID)
		return backupOrigins{sources: []store.MediaSource{source}}, err
	}
	username, err := sy.trackers.Username(ctx, userID)
	if err != nil {
		return backupOrigins{}, err
	}
	if target.Tracker != nil {
		if *target.Tracker != backup.KindAniList || username == nil {
			return backupOrigins{}, store.ErrNotFound
		}
		return backupOrigins{aniListUsername: username}, nil
	}
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err == nil && len(sources) == 0 && username == nil {
		err = ErrNothingToBackUp
	}
	return backupOrigins{sources: sources, aniListUsername: username}, err
}

// backUp needs the caller to hold the User's run.
func (sy *syncer) backUp(ctx context.Context, userID int64, origins backupOrigins, trigger backupTrigger, madeAt time.Time) (BackupsMade, error) {
	var ofAniList *Backup
	var aniListFailed *failedTrackerJSON
	var aniListErr error
	var aniListDone sync.WaitGroup
	if origins.aniListUsername != nil {
		aniListDone.Go(func() {
			ofAniList, aniListFailed, aniListErr = sy.backUpAniList(ctx, userID, *origins.aniListUsername, trigger, madeAt)
		})
	}
	made, err := sy.backUpSources(ctx, userID, origins.sources, trigger, madeAt)
	aniListDone.Wait()
	if ofAniList != nil {
		made.Backups = append(made.Backups, *ofAniList)
	}
	made.FailedTrackers = []failedTrackerJSON{}
	if aniListFailed != nil {
		made.FailedTrackers = append(made.FailedTrackers, *aniListFailed)
	}
	return made, errors.Join(err, aniListErr)
}

func (sy *syncer) backUpSources(ctx context.Context, userID int64, sources []store.MediaSource, trigger backupTrigger, madeAt time.Time) (BackupsMade, error) {
	before, err := sy.db.MediaSourceBackupAttempts(ctx, userID)
	if err != nil {
		return BackupsMade{}, err
	}
	saved := make([]*Backup, len(sources))
	causes, errs := make([]error, len(sources)), make([]error, len(sources))
	var all sync.WaitGroup
	for i, source := range sources {
		all.Go(func() {
			saved[i], causes[i], errs[i] = sy.backUpSource(ctx, userID, source, trigger, madeAt)
			causes[i], errs[i] = asTooSlow(causes[i], errs[i])
		})
	}
	all.Wait()

	out := BackupsMade{Backups: []Backup{}, Unavailable: []failedBackupJSON{}}
	// How it went is kept even when time ran out.
	recordCtx := context.WithoutCancel(ctx)
	var unavailable []unavailableSource
	for i, source := range sources {
		switch {
		case saved[i] != nil:
			out.Backups = append(out.Backups, *saved[i])
			errs = append(errs, sy.db.RecordMediaSourceBackedUp(recordCtx, source.ID, madeAt))
		case causes[i] != nil:
			unavailable = append(unavailable, unavailableSource{source: source, cause: causes[i]})
		}
	}
	errs = append(errs, sy.findExpiredSignIns(ctx, userID, unavailable))
	for _, u := range unavailable {
		failed, err := sy.recordSourceFailure(recordCtx, userID, u, trigger, before[u.source.ID])
		out.Unavailable, errs = append(out.Unavailable, failed), append(errs, err)
	}
	return out, errors.Join(errs...)
}

// backUpSource saves nothing unless everything was read.
func (sy *syncer) backUpSource(ctx context.Context, userID int64, source store.MediaSource, trigger backupTrigger, madeAt time.Time) (saved *Backup, unavailableCause, err error) {
	opened, unavailableCause, err := sy.openSource(ctx, userID, source)
	if err != nil || unavailableCause != nil {
		return nil, unavailableCause, err
	}
	document, unavailableCause, err := sy.readDocument(ctx, userID, source, opened, madeAt)
	if err != nil || unavailableCause != nil {
		return nil, unavailableCause, err
	}
	return sy.saveSourceBackup(ctx, userID, source, document, trigger)
}

func (sy *syncer) saveSourceBackup(ctx context.Context, userID int64, source store.MediaSource, document backup.Document, trigger backupTrigger) (saved *Backup, unavailableCause, err error) {
	row, err := sy.saveBackup(ctx, userID, document, trigger)
	if errors.Is(err, backup.ErrInvalid) || errors.Is(err, backup.ErrTooLarge) {
		return nil, err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sy.logger.Info("backup made", "user_id", userID, "backup_id", row.ID, "media_source_id", source.ID, "trigger", trigger, "items", row.Items)
	return &row, nil, nil
}

// readDocument gives a Media Source as it is now, in the form of a Backup. It is unavailable unless everything was read.
func (sy *syncer) readDocument(ctx context.Context, userID int64, source store.MediaSource, opened mediasource.OpenSource, at time.Time) (document backup.Document, unavailableCause, err error) {
	identity, libraries, unavailableCause := readEverything(ctx, opened)
	// Adapters report a cancelled request as unreachable.
	if ctx.Err() != nil {
		return document, nil, ctx.Err()
	}
	if unavailableCause != nil {
		return document, unavailableCause, nil
	}
	if err := sy.correctFalsePlays(ctx, userID, source, identity, libraries); err != nil {
		return document, nil, err
	}
	origin := backup.Origin{Kind: source.Kind, Address: source.URL, Identity: identity, AccountID: sy.accountIDIfKnown(ctx, userID, source.ID, opened)}
	document = backup.OfMediaSource(at, origin, libraries)
	// A server whose Libraries have gone missing looks the same as an empty one.
	if document.Items() == 0 {
		return document, errNoEpisodes, nil
	}
	return document, nil, nil
}

func (sy *syncer) accountIDIfKnown(ctx context.Context, userID, sourceID int64, opened mediasource.OpenSource) string {
	id, err := opened.AccountID(ctx)
	if err != nil {
		sy.logger.Warn("account of media source could not be identified", "user_id", userID, "media_source_id", sourceID, "error", err)
	}
	return id
}

func readEverything(ctx context.Context, opened mediasource.OpenSource) (identity string, libraries []backup.LibraryRead, err error) {
	if identity, err = opened.Identity(ctx); err != nil {
		return "", nil, err
	}
	existing, err := opened.Libraries(ctx)
	if err != nil {
		return "", nil, err
	}
	libraries = make([]backup.LibraryRead, len(existing))
	g, gctx := errgroup.WithContext(ctx)
	for i, library := range existing {
		g.Go(func() error {
			shows, err := opened.DetailedShows(gctx, library.Key)
			libraries[i] = backup.LibraryRead{Library: library, Shows: shows}
			return err
		})
	}
	return identity, libraries, g.Wait()
}

func (sy *syncer) correctFalsePlays(ctx context.Context, userID int64, source store.MediaSource, identity string, libraries []backup.LibraryRead) error {
	var all []media.Show
	var identified []show
	for _, library := range libraries {
		for _, s := range library.Shows {
			all, identified = append(all, s), append(identified, newShow(source, s))
		}
	}
	if err := sy.resolveTVDBIDs(ctx, identified); err != nil {
		return err
	}
	falsePlays, err := sy.falsePlays(ctx, userID)
	if err != nil {
		return err
	}
	for i, s := range all {
		falsePlays.Correct(identity, identified[i].tvdbID, s.Seasons)
	}
	return nil
}

func (sy *syncer) saveBackup(ctx context.Context, userID int64, document backup.Document, trigger backupTrigger) (Backup, error) {
	contents, err := document.Encode()
	if err != nil {
		return Backup{}, err
	}
	if _, err := backup.Decode(contents); err != nil {
		return Backup{}, fmt.Errorf("reading the backup back: %w", err)
	}
	return sy.storeBackup(ctx, userID, document, contents, trigger)
}

func (sy *syncer) storeBackup(ctx context.Context, userID int64, document backup.Document, contents []byte, trigger backupTrigger) (Backup, error) {
	sealed, err := sy.box.Seal(contents)
	if err != nil {
		return Backup{}, err
	}
	origin := store.BackupOrigin{Kind: document.Origin.Kind, Address: document.Origin.Address, Identity: document.Origin.Identity, AccountID: document.Origin.AccountID}
	row := store.Backup{MadeAt: document.MadeAt, Trigger: string(trigger), Origin: origin, Items: document.Items(), Incomplete: string(document.Incomplete)}
	row.ID, err = sy.db.InsertBackup(ctx, store.NewBackup{
		UserID: userID, MadeAt: row.MadeAt, Trigger: row.Trigger, Origin: row.Origin, Items: row.Items, Incomplete: row.Incomplete, ContentsEncrypted: sealed,
	})
	return backupOf(row), err
}
