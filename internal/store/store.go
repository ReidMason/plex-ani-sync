// Package store is the persistence port: plain domain types and a Store that an adapter implements.
package store

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

type SessionUser struct {
	UserID      int64
	DisplayName string
}

type NewSession struct {
	IDHash      []byte
	UserID      int64
	DisplayName string
	ExpiresAt   time.Time
}

type AniListMedia struct {
	AniListID    int
	Episodes     *int
	TitleRomaji  string
	TitleEnglish string
	Missing      bool
	FetchedAt    time.Time
}

type AuditRecord struct {
	ID             int64
	UserID         int64
	CreatedAt      time.Time
	Trigger        string
	AniListID      int64
	BeforeStatus   *string
	BeforeProgress *int
	// AfterStatus and AfterProgress are nil when the Entry was deleted.
	AfterStatus   *string
	AfterProgress *int
	Outcome       string
	// DetailsEncrypted is what a Restore changed, sealed as it can hold private notes. It is nil for a Sync.
	DetailsEncrypted []byte
}

// AuditResult replaces what a record said before its change was attempted.
type AuditResult struct {
	AfterStatus      *string
	AfterProgress    *int
	Outcome          string
	DetailsEncrypted []byte
}

type Mapping struct {
	TVDBID            int64
	TVDBSeason        int
	FirstEpisode      int
	LastEpisode       *int
	AniListID         int64
	EntryFirstEpisode int
	EntryLastEpisode  *int
	AniDBID           int
}

type TMDBLink struct {
	TMDBID int64
	TVDBID int64
}

type MediaSource struct {
	ID              int64
	URL             string
	Kind            string
	MirrorDirection MirrorDirection
}

// MirrorDirection is which way watches go between a Media Source and the others in a Mirror.
type MirrorDirection string

const (
	MirrorOff      MirrorDirection = "off"
	MirrorBothWays MirrorDirection = "both_ways"
	MirrorCopyFrom MirrorDirection = "copy_from"
	MirrorCopyTo   MirrorDirection = "copy_to"
)

func (d MirrorDirection) IsKnown() bool { return d == MirrorOff || d.CanCopyFrom() || d.CanCopyTo() }

func (d MirrorDirection) CanCopyFrom() bool { return d == MirrorBothWays || d == MirrorCopyFrom }

func (d MirrorDirection) CanCopyTo() bool { return d == MirrorBothWays || d == MirrorCopyTo }

// With allows whatever either does.
func (d MirrorDirection) With(other MirrorDirection) MirrorDirection {
	canCopyFrom, canCopyTo := d.CanCopyFrom() || other.CanCopyFrom(), d.CanCopyTo() || other.CanCopyTo()
	switch {
	case canCopyFrom && canCopyTo:
		return MirrorBothWays
	case canCopyFrom:
		return MirrorCopyFrom
	case canCopyTo:
		return MirrorCopyTo
	}
	return MirrorOff
}

type JellyfinSignIn struct {
	TokenEncrypted []byte
	DeviceID       string
	JellyfinUserID string
	// Rejected is whether the server refused the token when it was last used.
	Rejected bool
}

// SelectedLibrary is a Library as it was when the User chose it. Title is empty for one chosen before titles were kept.
type SelectedLibrary struct {
	Key   string
	Title string
}

type AnimeLibrary struct {
	MediaSourceID int64
	URL           string
	Kind          string
	LibraryKey    string
}

type Schedule struct {
	Enabled bool
	Mode    string
}

type EnabledSchedule struct {
	UserID          int64
	Username        string
	Mode            string
	EnabledAt       *time.Time
	LastSucceededAt *time.Time
}

// ScheduledMirror is one User's setting.
type ScheduledMirror struct {
	Enabled bool
	// EnabledAt is nil while it is off.
	EnabledAt       *time.Time
	LastSucceededAt *time.Time
	// NeedsStartingPoint is true from when it is turned on until the servers were read for it.
	NeedsStartingPoint bool
}

// WebhookFailure is the last change from a webhook message that failed.
type WebhookFailure struct {
	Failure  []byte
	FailedAt time.Time
}

// WebhookMirror is one User's setting.
type WebhookMirror struct {
	Enabled bool
	// EnabledAt is nil while it is off.
	EnabledAt *time.Time
	// NeedsStartingPoint is as for a ScheduledMirror.
	NeedsStartingPoint bool
}

type SyncPlan struct {
	Plan       []byte
	ComputedAt time.Time
	Trigger    string
	Outcome    string
	Mode       string
	Written    int
	Failed     []byte
	Notice     string
}

type NewSyncPlan struct {
	UserID     int64
	Plan       []byte
	ComputedAt time.Time
	Trigger    string
	Outcome    string
	Mode       string
}

type AppliedSyncPlan struct {
	UserID  int64
	Mode    string
	Written int
	Failed  []byte
	Notice  string
	Outcome string
	Plan    []byte
}

type ManualApply struct {
	UserID  int64
	Plan    []byte
	Written int
	Failed  []byte
}

type MirrorPlan struct {
	Plan   []byte
	MadeAt time.Time
}

type MirrorRun struct {
	Run   []byte
	RanAt time.Time
}

// MirrorItemKey is an item as listed in one Library of a Media Source.
type MirrorItemKey struct {
	MediaSourceID int64
	LibraryKey    string
	ItemID        string
}

// MirrorItem is what a Mirror remembers of an item.
type MirrorItem struct {
	MediaSourceID int64
	MirrorItemOwner
	MirrorItemState
}

// MirrorItemOwner is whose watched state was read, and on which server.
type MirrorItemOwner struct {
	ServerIdentity string
	// AccountID is empty for kinds whose ServerIdentity already names the user.
	AccountID string
}

type MirrorItemState struct {
	LibraryKey string
	ItemID     string
	Watched    bool
	// CopiedFrom means its server could be copied from then, without which a later unwatch says nothing.
	CopiedFrom bool
	// AddedAt is nil when the server gave none.
	AddedAt *time.Time
	ReadAt  time.Time
	// UnwatchedSince is when it was last seen Watched, if the User has unwatched it since and that is waiting to be mirrored.
	UnwatchedSince *time.Time
	// WaitingEpisodes is JSON with the Episodes it holds, while an unwatch is waiting or outstanding.
	WaitingEpisodes []byte
	// OutstandingSince is when an Episode unwatched elsewhere was last seen Watched there, if this item still shows an earlier play of it.
	OutstandingSince *time.Time
	// ShowTVDBID is 0 when the Show had none, or the item was remembered before this was kept.
	ShowTVDBID int64
	// Episodes is JSON that says which Episodes it holds. It is nil when the item was remembered before this was kept.
	Episodes []byte
	// ShownPlayedAt is the date its server gave by its own clock, even of a FalsePlay, or nil when it isn't known.
	ShownPlayedAt *time.Time
	// PlayNoticedAt is when a run first read that play, by the app's clock. It is nil when the play was there from the start, or a Mirror made it.
	PlayNoticedAt *time.Time
}

// MirrorMark is a mark a server carried out, or may have.
type MirrorMark struct {
	MediaSourceIdentity string
	ItemID              string
	MarkedAs            MarkedAs
	AttemptedAt         time.Time
	// ShownPlayedAt and RealPlayedAt are as in a FalsePlay. A server can have been given the real one without confirming it.
	ShownPlayedAt, RealPlayedAt *time.Time
}

// RestorePlan is sealed, as it can hold private notes.
type RestorePlan struct {
	PlanEncrypted []byte
	MadeAt        time.Time
}

// MirrorWriter is what marked an item.
type MirrorWriter string

const (
	WrittenByMirror  MirrorWriter = "mirror"
	WrittenByRestore MirrorWriter = "restore"
)

// MarkedAs is what an item was marked as.
type MarkedAs string

const (
	MarkedAsWatched   MarkedAs = "watched"
	MarkedAsUnwatched MarkedAs = "unwatched"
)

// MirrorRecord is one attempt by a Mirror or a Restore to mark an item on a Media Source, which may since have been removed.
type MirrorRecord struct {
	ID        int64
	UserID    int64
	WrittenBy MirrorWriter
	// Trigger is what started it, "manual", "scheduled" or "webhook".
	Trigger         string
	MarkedAs        MarkedAs
	AttemptedAt     time.Time
	MediaSourceURL  string
	MediaSourceKind string
	// MediaSourceIdentity names the server and account, whatever the address.
	MediaSourceIdentity string
	ItemID              string
	ShowTitle           string
	Episode             MirroredEpisode
	EpisodeTitle        string
	// RealPlayedAt is when the Episode was last played, as far as was known at the time.
	RealPlayedAt *time.Time
	Result       MirrorResult
}

// MirroredEpisode has a LastNumber only when the item holds several Episodes, and then the IDs are those of the first.
type MirroredEpisode struct {
	ShowTVDBID int64
	Season     int
	Number     *int
	LastNumber *int
	TVDBID     string
	TMDBID     string
	IMDBID     string
}

type MirrorOutcome string

const (
	MirrorSucceeded MirrorOutcome = "succeeded"
	MirrorFailed    MirrorOutcome = "failed"
	// MirrorUnconfirmed means the item may or may not have been marked.
	MirrorUnconfirmed MirrorOutcome = "unconfirmed"
)

type MirrorResult struct {
	Outcome MirrorOutcome
	// Failure is empty when the item was marked.
	Failure string
	// ShownPlayedAt is the play date the server gave afterwards.
	ShownPlayedAt *time.Time
}

// FalsePlay is a play by a Mirror or a Restore whose date on the server isn't the real one. ShownPlayedAt is nil when the date couldn't be read back, and RealPlayedAt when it wasn't known.
type FalsePlay struct {
	MediaSourceIdentity string
	ItemID              string
	Episode             MirroredEpisode
	EpisodeTitle        string
	AttemptedAt         time.Time
	ShownPlayedAt       *time.Time
	RealPlayedAt        *time.Time
	// UnwatchedAt is when a Mirror or a Restore next marked the item as unwatched, or nil when none has.
	UnwatchedAt *time.Time
}

// RestoredPlay is a play a Restore put on a server, or may have. Nothing recorded has marked the item as unwatched since.
type RestoredPlay struct {
	MediaSourceIdentity string
	ItemID              string
	Episode             MirroredEpisode
	AttemptedAt         time.Time
}

// BackupOrigin identifies what a Backup was made of by details that outlive the Media Source or Tracker.
type BackupOrigin struct {
	Kind    string
	Address string
	// Identity is the server's own ID, whatever its address. On Jellyfin it has the user's ID too, and for a Tracker it is the account's ID.
	Identity string
	// AccountID is the Plex Account's own ID, which Identity lacks. It is empty for other kinds and when it wasn't known.
	AccountID string
}

type NewBackup struct {
	UserID  int64
	MadeAt  time.Time
	Trigger string
	Origin  BackupOrigin
	Items   int
	// Incomplete says why the Backup lacks some of what its origin holds; it is empty for a whole one.
	Incomplete string
	// ContentsEncrypted is the sealed document.
	ContentsEncrypted []byte
}

// Backup is a saved one without its contents.
type Backup struct {
	ID      int64
	MadeAt  time.Time
	Trigger string
	Origin  BackupOrigin
	Items   int
	// Incomplete is as in NewBackup.
	Incomplete string
}

type DeletedBackup struct{ ID, UserID int64 }

// BackupContents is the document of a saved Backup, and what its file is named after.
type BackupContents struct {
	MadeAt     time.Time
	OriginKind string
	Encrypted  []byte
}

// BackupAttempts says how backing up one Media Source or Tracker went.
type BackupAttempts struct {
	// LastMadeAt is nil when none was made.
	LastMadeAt *time.Time
	// Failure is a code for why the last attempt failed, or empty when it didn't.
	Failure  string
	FailedAt *time.Time
}

type TrackerStatus struct {
	Username   string
	Authorised bool
}

// WebhookAddress is the secret part of one, sealed.
type WebhookAddress struct {
	Encrypted []byte
	// LastMessageAt is nil until a message from the right server arrives.
	LastMessageAt *time.Time
}

type OwnedMediaSource struct {
	MediaSource
	UserID int64
}

// Store reads and writes everything the app persists. Lookups of a single row return ErrNotFound when it is absent.
type Store interface {
	Ping(ctx context.Context) error
	// InTx runs fn against a Store bound to one transaction, committing when fn returns nil and rolling back otherwise.
	InTx(ctx context.Context, fn func(Store) error) error

	UpsertUser(ctx context.Context, issuer, subject string) (int64, error)
	CreateSession(ctx context.Context, s NewSession) error
	RevokeSession(ctx context.Context, idHash []byte) error
	SessionUser(ctx context.Context, idHash []byte, now time.Time) (SessionUser, error)

	ListAniListMedia(ctx context.Context, ids []int64) ([]AniListMedia, error)
	UpsertAniListMedia(ctx context.Context, fetchedAt time.Time, media []AniListMedia) error
	DeleteAniListMedia(ctx context.Context) error

	InsertAuditRecord(ctx context.Context, r AuditRecord) (id int64, err error)
	FinishAuditRecord(ctx context.Context, id int64, result AuditResult) error
	ListAuditRecords(ctx context.Context, userID int64) ([]AuditRecord, error)

	CountMappings(ctx context.Context) (int64, error)
	DeleteDatasetMappings(ctx context.Context) error
	DeleteCustomMappings(ctx context.Context) error
	InsertMappings(ctx context.Context, origin string, rows []Mapping) error
	ListMappingsForShows(ctx context.Context, tvdbIDs []int64) ([]Mapping, error)
	ListCustomMappings(ctx context.Context) ([]Mapping, error)
	DeleteTMDBLinks(ctx context.Context) error
	InsertTMDBLinks(ctx context.Context, links []TMDBLink) error
	ListTVDBIDsForTMDB(ctx context.Context, tmdbIDs []int64) ([]TMDBLink, error)

	InsertSettingIfMissing(ctx context.Context, key, value string) error
	Setting(ctx context.Context, key string) (string, error)
	UpsertPlexAccount(ctx context.Context, userID int64, tokenEncrypted []byte) error
	PlexAccountToken(ctx context.Context, userID int64) ([]byte, error)
	// InsertMediaSource returns ErrNotFound when the user already has a source with that URL.
	InsertMediaSource(ctx context.Context, userID int64, url, kind string) (MediaSource, error)
	ListMediaSources(ctx context.Context, userID int64) ([]MediaSource, error)
	SetMirrorDirection(ctx context.Context, id, userID int64, direction MirrorDirection) (updated bool, err error)
	DeleteMediaSource(ctx context.Context, id, userID int64) (deleted bool, err error)
	MediaSource(ctx context.Context, id, userID int64) (MediaSource, error)
	// LockMediaSource is MediaSource that also makes other callers of it wait until the transaction ends.
	LockMediaSource(ctx context.Context, id, userID int64) (MediaSource, error)
	// SaveJellyfinSignIn replaces the Media Source's earlier sign-in, and always saves it as not rejected.
	SaveJellyfinSignIn(ctx context.Context, mediaSourceID int64, s JellyfinSignIn) error
	JellyfinSignIn(ctx context.Context, mediaSourceID int64) (JellyfinSignIn, error)
	// SetJellyfinSignInRejected changes nothing once the Media Source has a sign-in with another device ID.
	SetJellyfinSignInRejected(ctx context.Context, mediaSourceID int64, deviceID string, rejected bool) error
	ListSelectedLibraries(ctx context.Context, mediaSourceID int64) ([]SelectedLibrary, error)
	ClearAnimeLibrariesExcept(ctx context.Context, mediaSourceID int64, keys []string) error
	// AddAnimeLibraries updates the title of one that is already there, and so does AddMirrorLibraries.
	AddAnimeLibraries(ctx context.Context, mediaSourceID int64, libraries []SelectedLibrary) error
	ListMirrorLibraries(ctx context.Context, mediaSourceID int64) ([]SelectedLibrary, error)
	// ClearMirrorLibrariesExcept also forgets the Mirror items of those it removes.
	ClearMirrorLibrariesExcept(ctx context.Context, mediaSourceID int64, keys []string) error
	AddMirrorLibraries(ctx context.Context, mediaSourceID int64, libraries []SelectedLibrary) error
	// MirrorLibraryKeys is keyed by Media Source ID.
	MirrorLibraryKeys(ctx context.Context, userID int64) (map[int64][]string, error)
	ListAnimeLibrariesForUser(ctx context.Context, userID int64) ([]AnimeLibrary, error)

	// InsertWebhookAddressIfMissing and ReplaceWebhookAddress do nothing when the Media Source is not the user's.
	InsertWebhookAddressIfMissing(ctx context.Context, mediaSourceID, userID int64, hash, encrypted []byte) error
	// ReplaceWebhookAddress also forgets when the last message arrived.
	ReplaceWebhookAddress(ctx context.Context, mediaSourceID, userID int64, hash, encrypted []byte) (replaced bool, err error)
	WebhookAddress(ctx context.Context, mediaSourceID, userID int64) (WebhookAddress, error)
	MediaSourceByWebhookAddress(ctx context.Context, hash []byte) (OwnedMediaSource, error)
	// RecordWebhookMessage reports false once the address has been replaced or removed.
	RecordWebhookMessage(ctx context.Context, hash []byte, arrivedAt time.Time) (recorded bool, err error)

	Schedule(ctx context.Context, userID int64) (Schedule, error)
	UpsertSchedule(ctx context.Context, userID int64, enabled bool, mode string, now time.Time) error
	// ScheduledMirror returns ErrNotFound when the User has never turned it on or off.
	ScheduledMirror(ctx context.Context, userID int64) (ScheduledMirror, error)
	// SetScheduledMirror says whether a starting point is needed, which turning on one that is already on doesn't change.
	SetScheduledMirror(ctx context.Context, userID int64, enabled bool, now time.Time) (needsStartingPoint bool, err error)
	// FinishStartingPoint does nothing when the setting was turned on again since enabledAt.
	FinishStartingPoint(ctx context.Context, userID int64, enabledAt time.Time) error
	MarkScheduledMirrorSucceeded(ctx context.Context, userID int64, at time.Time) error
	// WebhookMirror returns ErrNotFound when the User has never turned it on or off.
	WebhookMirror(ctx context.Context, userID int64) (WebhookMirror, error)
	// SetWebhookMirror says the same as SetScheduledMirror.
	SetWebhookMirror(ctx context.Context, userID int64, enabled bool, now time.Time) (needsStartingPoint bool, err error)
	// FinishWebhookStartingPoint does for the Webhook Mirror what FinishStartingPoint does for the Scheduled Mirror.
	FinishWebhookStartingPoint(ctx context.Context, userID int64, enabledAt time.Time) error
	// SaveWebhookFailure replaces the user's earlier one.
	SaveWebhookFailure(ctx context.Context, userID int64, f WebhookFailure) error
	// WebhookFailure returns ErrNotFound when there is none.
	WebhookFailure(ctx context.Context, userID int64) (WebhookFailure, error)
	DeleteWebhookFailure(ctx context.Context, userID int64) error
	// ListUsersWithDailyWork returns the IDs of Users with daily Backups, the Scheduled Mirror or the Scheduled Sync switched on, or a Webhook Mirror still without its starting point.
	ListUsersWithDailyWork(ctx context.Context) ([]int64, error)
	// EnabledSchedule returns ErrNotFound when the User's schedule is off or they have no Tracker.
	EnabledSchedule(ctx context.Context, userID int64) (EnabledSchedule, error)
	MarkScheduleSucceeded(ctx context.Context, userID int64, at time.Time) error

	UpsertSyncPlan(ctx context.Context, p NewSyncPlan) error
	SyncPlan(ctx context.Context, userID int64) (SyncPlan, error)
	RecordFailedSyncPlan(ctx context.Context, userID int64, computedAt time.Time, trigger string) error
	RecordSyncPlanApplied(ctx context.Context, p AppliedSyncPlan) error
	RecordManualApply(ctx context.Context, a ManualApply) error
	DeleteSyncPlan(ctx context.Context, userID int64) error

	// SaveMirrorPlan replaces the user's earlier plan.
	SaveMirrorPlan(ctx context.Context, userID int64, p MirrorPlan) error
	DeleteMirrorPlan(ctx context.Context, userID int64) error
	MirrorPlan(ctx context.Context, userID int64) (MirrorPlan, error)
	// SaveMirrorRun replaces the user's earlier run.
	SaveMirrorRun(ctx context.Context, userID int64, r MirrorRun) error
	LastMirrorRun(ctx context.Context, userID int64) (MirrorRun, error)
	ListMirrorItems(ctx context.Context, userID int64) ([]MirrorItem, error)
	// ListMirrorMarksSinceRead has what was marked after the item was last remembered, oldest first, apart from what a Restore marked as unwatched.
	ListMirrorMarksSinceRead(ctx context.Context, userID int64) ([]MirrorMark, error)
	// SaveMirrorItems keeps what was read from one server through any of these Media Sources, for each that still mirrors the item's Library. One that can't be copied
	// from now keeps no unwatches, whatever it allowed when it was read.
	SaveMirrorItems(ctx context.Context, owner MirrorItemOwner, mediaSourceIDs []int64, items []MirrorItemState) error
	ForgetMirrorItems(ctx context.Context, items []MirrorItemKey) error
	// StopCopyingFrom gives its items a new starting point for unwatches there, and keeps those made elsewhere that are outstanding on them.
	StopCopyingFrom(ctx context.Context, mediaSourceID int64) error
	ForgetMirrorItemsOf(ctx context.Context, mediaSourceID int64) error
	InsertMirrorRecord(ctx context.Context, r MirrorRecord) (id int64, err error)
	FinishMirrorRecord(ctx context.Context, id int64, result MirrorResult) error
	// ListMirrorRecords returns the newest first, with only what is needed to show them.
	ListMirrorRecords(ctx context.Context, userID int64) ([]MirrorRecord, error)
	// ListFalsePlays returns the oldest first.
	ListFalsePlays(ctx context.Context, userID int64) ([]FalsePlay, error)
	// ListRestoredPlays returns them oldest first.
	ListRestoredPlays(ctx context.Context, userID int64) ([]RestoredPlay, error)

	InsertBackup(ctx context.Context, b NewBackup) (id int64, err error)
	// ListBackups returns the newest first.
	ListBackups(ctx context.Context, userID int64) ([]Backup, error)
	BackupContents(ctx context.Context, id, userID int64) (BackupContents, error)
	DeleteBackup(ctx context.Context, id, userID int64) (deleted bool, err error)

	// DeleteExpiredBackups deletes daily Backups and those made before a Restore or a Mirror, of any User, that are older than madeBefore.
	// It keeps the newest and the newest whole one of each origin.
	DeleteExpiredBackups(ctx context.Context, madeBefore, now time.Time) ([]DeletedBackup, error)

	DailyBackups(ctx context.Context, userID int64) (enabled bool, err error)
	SetDailyBackups(ctx context.Context, userID int64, enabled bool) error
	// MediaSourceBackupAttempts is keyed by Media Source ID.
	MediaSourceBackupAttempts(ctx context.Context, userID int64) (map[int64]BackupAttempts, error)
	RecordMediaSourceBackedUp(ctx context.Context, mediaSourceID int64, at time.Time) error
	RecordMediaSourceBackupFailed(ctx context.Context, mediaSourceID int64, failure string, at time.Time) error
	// TrackerBackupAttempts are forgotten once the Tracker is linked to another username.
	TrackerBackupAttempts(ctx context.Context, userID int64, kind string) (BackupAttempts, error)
	// RecordTrackerBackedUp changes nothing once the Tracker has another username, and nor does RecordTrackerBackupFailed.
	RecordTrackerBackedUp(ctx context.Context, userID int64, kind, username string, at time.Time) error
	RecordTrackerBackupFailed(ctx context.Context, userID int64, kind, username, failure string, at time.Time) error

	// SaveRestorePlan replaces the user's earlier plan.
	SaveRestorePlan(ctx context.Context, userID int64, p RestorePlan) error
	RestorePlan(ctx context.Context, userID int64) (RestorePlan, error)

	UpsertTracker(ctx context.Context, userID int64, kind, username string) error
	UpsertAuthorisedTracker(ctx context.Context, userID int64, kind, username string, tokenEncrypted []byte) error
	TrackerUsername(ctx context.Context, userID int64, kind string) (string, error)
	TrackerStatus(ctx context.Context, userID int64, kind string) (TrackerStatus, error)
	TrackerToken(ctx context.Context, userID int64, kind string) ([]byte, error)
	DeleteTracker(ctx context.Context, userID int64, kind string) error
}
