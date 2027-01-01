// Package backup defines the document a Backup's contents are kept in, in the database and as a file.
package backup

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	format = "plex-ani-sync-backup"
	// Version must go up when a reader of an earlier version would misread the document. An added optional field doesn't need it.
	version = 1
)

// Document is a whole Backup. It holds the contents of one origin, whose kind says which field they are in.
type Document struct {
	Format      string         `json:"format"`
	Version     int            `json:"version"`
	MadeAt      time.Time      `json:"madeAt"`
	Origin      Origin         `json:"origin"`
	Incomplete  Incompleteness `json:"incomplete,omitempty"`
	MediaSource *MediaSource   `json:"mediaSource,omitempty"`
	Tracker     *Tracker       `json:"tracker,omitempty"`
}

// Origin identifies what was backed up by details that outlive it.
type Origin struct {
	Kind    string `json:"kind"`
	Address string `json:"address"`
	// Identity is the server's own ID, whatever its address. On Jellyfin it has the user's ID too, and for a Tracker it is the account's ID.
	Identity string `json:"identity"`
	// AccountID is the Plex Account's own ID, which Identity lacks. It is empty when plex.tv couldn't give it.
	AccountID string `json:"accountId,omitempty"`
}

type MediaSource struct {
	Libraries []Library `json:"libraries"`
}

type Library struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Shows []Show `json:"shows"`
}

// Show has no Title when the server couldn't name it.
type Show struct {
	Title       string       `json:"title"`
	ExternalIDs *ExternalIDs `json:"externalIds,omitempty"`
	Items       []Item       `json:"items"`
}

type ExternalIDs struct {
	TVDB string `json:"tvdb,omitempty"`
	TMDB string `json:"tmdb,omitempty"`
	IMDB string `json:"imdb,omitempty"`
}

// Item is what a server keeps one watched state for. It holds one Episode, or several when it has a LastNumber.
type Item struct {
	ItemID string `json:"itemId"`
	Season int    `json:"season"`
	// Number is nil when the server gave none.
	Number     *int   `json:"number,omitempty"`
	LastNumber *int   `json:"lastNumber,omitempty"`
	Title      string `json:"title"`
	// ExternalIDs are those of the first Episode it holds.
	ExternalIDs *ExternalIDs `json:"externalIds,omitempty"`
	Files       []string     `json:"files,omitempty"`
	Watched     bool         `json:"watched"`
	// LastPlayedAt is never the date of a False Play. An item that was started but isn't Watched can have one.
	LastPlayedAt *time.Time `json:"lastPlayedAt,omitempty"`
	// PlayCount is as the server gave it. Jellyfin counts from when playback starts and Plex from when it ends.
	PlayCount        int   `json:"playCount"`
	ResumePositionMs int64 `json:"resumePositionMs"`
	// ShownPlayedAt is the date as the server gave it, even of a False Play. It isn't kept in the Backup.
	ShownPlayedAt *time.Time `json:"-"`
}

// LibraryRead is a Library with every Copy's Details, and False Plays corrected.
type LibraryRead struct {
	media.Library
	Shows []media.Show
}

// OfMediaSource makes the document of a whole server. An item in several Libraries is kept in the first.
func OfMediaSource(madeAt time.Time, origin Origin, libraries []LibraryRead) Document {
	contents := &MediaSource{Libraries: make([]Library, len(libraries))}
	seen := map[string]bool{}
	for i, read := range libraries {
		library := Library{Key: read.Key, Title: read.Title, Shows: []Show{}}
		for _, show := range read.Shows {
			if items := itemsOf(show, seen, madeAt); len(items) > 0 {
				library.Shows = append(library.Shows, Show{Title: show.Title, ExternalIDs: externalIDsOf(show.ExternalIDs), Items: items})
			}
		}
		contents.Libraries[i] = library
	}
	return Document{Format: format, Version: version, MadeAt: madeAt.UTC(), Origin: origin, MediaSource: contents}
}

func itemsOf(show media.Show, seen map[string]bool, madeAt time.Time) []Item {
	var items []Item
	at := map[string]int{}
	for _, season := range show.Seasons {
		for _, e := range season.Episodes {
			for _, c := range e.Copies {
				if i, holdsSeveral := at[c.ItemID]; holdsSeveral {
					items[i].LastNumber = &e.Number
					continue
				}
				if seen[c.ItemID] {
					continue
				}
				seen[c.ItemID] = true
				at[c.ItemID] = len(items)
				items = append(items, itemOf(season.Number, e, c, madeAt))
			}
		}
	}
	return items
}

// itemOf leaves out values that can't be true, so that one bad item doesn't make the whole Backup unreadable.
func itemOf(season int, e media.Episode, c media.Copy, madeAt time.Time) Item {
	out := Item{
		ItemID: c.ItemID, Season: max(season, 0), Title: e.Title, ExternalIDs: externalIDsOf(c.ExternalIDs), Files: c.Details.Files, Watched: c.Watched,
		LastPlayedAt: c.Details.LastPlayedAt, ShownPlayedAt: c.Details.LastPlayedAt, PlayCount: max(c.Details.PlayCount, 0), ResumePositionMs: max(c.Details.ResumePosition.Milliseconds(), 0),
	}
	if c.Mirrored {
		out.LastPlayedAt = c.LastWatchedAt
	}
	switch at := out.LastPlayedAt; {
	case at == nil:
	case !canBePlayDate(*at, madeAt):
		out.LastPlayedAt = nil
	default:
		utc := at.UTC()
		out.LastPlayedAt = &utc
	}
	if !e.Unnumbered && season >= 0 && e.Number >= 0 {
		out.Number = &e.Number
	}
	return out
}

func externalIDsOf(ids media.ExternalIDs) *ExternalIDs {
	if ids == (media.ExternalIDs{}) {
		return nil
	}
	out := ExternalIDs(ids)
	return &out
}

// Items counts a Tracker's Entries, or a Media Source's Episodes, including each one in an item that holds several.
func (d Document) Items() int {
	if d.Tracker != nil {
		return len(d.Tracker.Entries)
	}
	total := 0
	for _, library := range d.MediaSource.Libraries {
		for _, show := range library.Shows {
			for _, item := range show.Items {
				total++
				if item.Number != nil && item.LastNumber != nil {
					total += *item.LastNumber - *item.Number
				}
			}
		}
	}
	return total
}

// Encode compresses the document. The result is also the contents of a Backup's file.
func (d Document) Encode() ([]byte, error) {
	var out bytes.Buffer
	packed := gzip.NewWriter(&out)
	if err := json.NewEncoder(packed).Encode(d); err != nil {
		return nil, err
	}
	err := packed.Close()
	return out.Bytes(), err
}
