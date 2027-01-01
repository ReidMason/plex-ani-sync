package backup

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
)

var (
	// ErrUnrecognised means it isn't a Backup.
	ErrUnrecognised = errors.New("not a backup")
	// ErrDamaged means it was cut short or altered since it was compressed.
	ErrDamaged = errors.New("damaged backup")
	// ErrNewerVersion means only a later version of this project can read it.
	ErrNewerVersion = errors.New("backup made by a newer version")
	// ErrUnknownKind means it is of something this version can't back up.
	ErrUnknownKind = errors.New("backup of an unknown kind")
	// ErrTooLarge means reading it would take too much memory.
	ErrTooLarge = errors.New("backup too large")
	// ErrInvalid means its contents can't be true of any server or list.
	ErrInvalid = errors.New("invalid backup contents")
)

// 25,000 Episodes with long file paths take 1.9 MB compressed, 12.2 MB decompressed and 51,000 list elements.
const (
	// MaxEncodedBytes bounds a Backup's file.
	MaxEncodedBytes = 16 << 20
	maxDecodedBytes = 64 << 20
	// A list element can take far more memory than its JSON.
	maxListElements = 300_000
)

const (
	// ClockTolerance is how far ahead a server's or another install's clock may be.
	ClockTolerance = 48 * time.Hour

	maxEpisodesPerItem = 1000
	maxResumeMs        = int64(30 * 24 * time.Hour / time.Millisecond)
	maxOriginLength    = 2048
)

var (
	earliestPlay   = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	earliestBackup = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	// A Restore puts item IDs into requests to a server.
	serverID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	// A later version may have reasons of its own.
	incompleteness = regexp.MustCompile(`^[a-z_]{0,64}$`)
)

// payload is the contents of one kind of origin.
type payload interface {
	validate(origin Origin, madeAt time.Time) error
}

// payload returns the contents that the kind of the origin calls for.
func (d Document) payload() (payload, error) {
	if d.MediaSource != nil && d.Tracker != nil {
		return nil, invalid("both a media source and a tracker")
	}
	switch mediasource.Kind(d.Origin.Kind) {
	case mediasource.KindPlex, mediasource.KindJellyfin:
		if d.MediaSource == nil {
			return nil, invalid("no media source")
		}
		return d.MediaSource, nil
	case KindAniList:
		if d.Tracker == nil {
			return nil, invalid("no tracker")
		}
		return d.Tracker, nil
	default:
		return nil, fmt.Errorf("%w: %.50q", ErrUnknownKind, d.Origin.Kind)
	}
}

// Decode reads what Encode made. It trusts none of it, as it can come from an uploaded file, and returns one of this package's errors.
func Decode(encoded []byte) (Document, error) {
	raw, err := decompress(encoded)
	if err != nil {
		return Document{}, err
	}
	var header struct {
		Format  string
		Version int
	}
	if err := json.Unmarshal(raw, &header); err != nil || header.Format != format || header.Version < 1 {
		return Document{}, ErrUnrecognised
	}
	if header.Version > version {
		return Document{}, fmt.Errorf("%w: %d", ErrNewerVersion, header.Version)
	}
	if err := checkJSON(raw); err != nil {
		return Document{}, err
	}
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err := d.validate(); err != nil {
		return Document{}, err
	}
	return d, nil
}

func decompress(encoded []byte) ([]byte, error) {
	if len(encoded) > MaxEncodedBytes {
		return nil, ErrTooLarge
	}
	packed, err := gzip.NewReader(bytes.NewReader(encoded))
	if err != nil {
		return nil, ErrUnrecognised
	}
	raw, err := io.ReadAll(io.LimitReader(packed, maxDecodedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDamaged, err)
	}
	if len(raw) > maxDecodedBytes {
		return nil, ErrTooLarge
	}
	return raw, nil
}

// checkJSON finds what must be refused before valid JSON is decoded: too many list elements, and NUL characters, which Postgres can't store.
func checkJSON(raw []byte) error {
	elements := 0
	var inList []bool
	inString := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inString {
			switch c {
			case '"':
				inString = false
			case '\\':
				if bytes.HasPrefix(raw[i:], []byte(`\u0000`)) {
					return invalid("a NUL character")
				}
				i++
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			inList = append(inList, false)
		case '[':
			inList = append(inList, true)
			elements++
		case ']', '}':
			inList = inList[:len(inList)-1]
		case ',':
			if inList[len(inList)-1] {
				elements++
			}
		}
		if elements > maxListElements {
			return ErrTooLarge
		}
	}
	return nil
}

func (d Document) validate() error {
	if d.MadeAt.Before(earliestBackup) {
		return invalid("made at %s", d.MadeAt)
	}
	contents, err := d.payload()
	if err != nil {
		return err
	}
	for _, s := range []string{d.Origin.Address, d.Origin.Identity} {
		if s == "" || len(s) > maxOriginLength || strings.ContainsFunc(s, unicode.IsControl) {
			return invalid("origin")
		}
	}
	if !incompleteness.MatchString(string(d.Incomplete)) {
		return invalid("incompleteness")
	}
	if len(d.Origin.AccountID) > maxOriginLength || strings.ContainsFunc(d.Origin.AccountID, unicode.IsControl) {
		return invalid("origin")
	}
	return contents.validate(d.Origin, d.MadeAt)
}

func (m *MediaSource) validate(origin Origin, madeAt time.Time) error {
	if address, err := media.NormalizeServerURL(origin.Address); err != nil || address != origin.Address {
		return invalid("server address")
	}
	if id, ok := strings.CutPrefix(origin.Identity, origin.Kind+":"); !ok || id == "" {
		return invalid("server identity")
	}
	seen := map[string]bool{}
	for l, library := range m.Libraries {
		if !serverID.MatchString(library.Key) {
			return invalid("library %d: key", l)
		}
		for s, show := range library.Shows {
			for i, item := range show.Items {
				if seen[item.ItemID] {
					return invalid("library %d, show %d, item %d: repeated item ID", l, s, i)
				}
				seen[item.ItemID] = true
				if problem := item.problem(madeAt); problem != "" {
					return invalid("library %d, show %d, item %d: %s", l, s, i, problem)
				}
			}
		}
	}
	if len(seen) == 0 {
		return invalid("no episodes")
	}
	return nil
}

func (i Item) problem(madeAt time.Time) string {
	switch {
	case !serverID.MatchString(i.ItemID):
		return "item ID"
	case !isCount(i.Season):
		return "season"
	case i.Number != nil && !isCount(*i.Number):
		return "number"
	case i.LastNumber != nil && (i.Number == nil || !isCount(*i.LastNumber) || *i.LastNumber <= *i.Number || *i.LastNumber-*i.Number >= maxEpisodesPerItem):
		return "last number"
	case i.LastPlayedAt != nil && !canBePlayDate(*i.LastPlayedAt, madeAt):
		return "last played date"
	case !isCount(i.PlayCount):
		return "play count"
	case i.ResumePositionMs < 0 || i.ResumePositionMs > maxResumeMs:
		return "resume position"
	}
	return ""
}

func isCount(n int) bool { return n >= 0 && n <= math.MaxInt32 }

func canBePlayDate(t, madeAt time.Time) bool {
	return !t.Before(earliestPlay) && !t.After(madeAt.Add(ClockTolerance))
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}
