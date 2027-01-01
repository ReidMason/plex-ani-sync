// Package restore works out what would bring a Media Source back to a Backup.
package restore

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	reasonGone           = "The server no longer has it"
	reasonAnotherEpisode = "Its ID on the server now belongs to a different episode"
	reasonRegrouped      = "Its file now holds a different number of episodes"
	reasonUnsure         = "It could not be confirmed as still the same episode, as no ID in common shows that it is"
)

const specialsSeason = 0

// MediaSourceChanges has what adds history back apart from what removes it.
type MediaSourceChanges struct {
	Additions []ShowChanges `json:"additions"`
	Removals  []ShowChanges `json:"removals"`
	Skipped   []Skipped     `json:"skipped"`
}

// ShowChanges has a Show as it is on the server now.
type ShowChanges struct {
	Title       string              `json:"title"`
	Library     string              `json:"library"`
	ExternalIDs *backup.ExternalIDs `json:"externalIds,omitempty"`
	Episodes    []EpisodeChange     `json:"episodes"`
}

// EpisodeChange is one item to mark as played or unplayed, and the only change to it in a plan.
type EpisodeChange struct {
	mirror.EpisodeRef
	ItemID string `json:"itemId"`
	// ExternalIDs are those of the first Episode it holds.
	ExternalIDs *backup.ExternalIDs `json:"externalIds,omitempty"`
	// LastPlayedAt is from the Backup for an addition and from the server for a removal, or nil when it isn't known.
	LastPlayedAt *time.Time `json:"lastPlayedAt,omitempty"`
}

// Skipped has items of one Show as they are in the Backup.
type Skipped struct {
	Title    string           `json:"title"`
	Library  string           `json:"library"`
	Reason   string           `json:"reason"`
	Episodes []SkippedEpisode `json:"episodes"`
}

type SkippedEpisode struct {
	mirror.EpisodeRef
	Watched bool `json:"watched"`
}

// located is an item with where its server has it.
type located struct {
	backup.Item
	show    *backup.Show
	library string
}

func (l located) ref() mirror.EpisodeRef {
	return mirror.EpisodeRef{Season: l.Season, Number: l.Number, LastNumber: l.LastNumber, Title: l.Title}
}

// CompareMediaSources finds items by the server's own IDs, so both must be of the same server. Items that aren't in the Backup are left out.
func CompareMediaSources(saved, current backup.MediaSource) MediaSourceChanges {
	now := map[string]located{}
	for _, item := range locate(current) {
		now[item.ItemID] = item
	}
	additions, removals := newGroups[ShowChanges](), newGroups[ShowChanges]()
	skipped := newGroups[Skipped]()
	for _, before := range locate(saved) {
		after, found := now[before.ItemID]
		reason := reasonGone
		if found {
			reason = doubtAbout(before, after)
		}
		switch {
		case reason != "":
			group := skipped.of(groupKey{before.show, reason}, Skipped{Title: before.show.Title, Library: before.library, Reason: reason})
			group.Episodes = append(group.Episodes, SkippedEpisode{EpisodeRef: before.ref(), Watched: before.Watched})
		case before.Watched && !after.Watched:
			addChange(additions, after, before.LastPlayedAt)
		case !before.Watched && after.Watched:
			addChange(removals, after, after.LastPlayedAt)
		}
	}
	return MediaSourceChanges{Additions: sortedChanges(additions), Removals: sortedChanges(removals), Skipped: sortedSkipped(skipped)}
}

func addChange(to *groups[ShowChanges], item located, lastPlayedAt *time.Time) {
	group := to.of(groupKey{show: item.show}, ShowChanges{Title: item.show.Title, Library: item.library, ExternalIDs: item.show.ExternalIDs})
	group.Episodes = append(group.Episodes, EpisodeChange{EpisodeRef: item.ref(), ItemID: item.ItemID, ExternalIDs: item.ExternalIDs, LastPlayedAt: lastPlayedAt})
}

func sortedChanges(shows *groups[ShowChanges]) []ShowChanges {
	out := shows.sorted(func(s *ShowChanges) string { return s.Title })
	for _, s := range out {
		slices.SortStableFunc(s.Episodes, func(a, b EpisodeChange) int { return a.Compare(b.EpisodeRef) })
	}
	return out
}

func sortedSkipped(shows *groups[Skipped]) []Skipped {
	out := shows.sorted(func(s *Skipped) string { return s.Title })
	for _, s := range out {
		slices.SortStableFunc(s.Episodes, func(a, b SkippedEpisode) int { return a.Compare(b.EpisodeRef) })
	}
	return out
}

func locate(server backup.MediaSource) []located {
	var out []located
	for _, library := range server.Libraries {
		for i := range library.Shows {
			show := &library.Shows[i]
			for _, item := range show.Items {
				out = append(out, located{Item: item, show: show, library: library.Title})
			}
		}
	}
	return out
}

// doubtAbout says why an item may not hold what it did. It is empty when it does. An item ID alone proves nothing, as servers can reuse one and an
// uploaded Backup can claim to be of any server.
func doubtAbout(before, after located) string {
	isSame, isKnown := mirror.CompareIDs(before.ref(), after.ref(), idsOf(before.ExternalIDs), idsOf(after.ExternalIDs))
	shows := compareShows(*before.show, *after.show)
	switch {
	case isKnown && !isSame, !isKnown && shows == differentShows:
		return reasonAnotherEpisode
	case before.ref().Count() != after.ref().Count():
		return reasonRegrouped
	case isSame, shows == sameShowByID && isSamePlace(before, after), shows == sameShowByTitle && isSamePlace(before, after) && hasSameTitle(before, after):
		return ""
	}
	return reasonUnsure
}

type showComparison int

const (
	unknownShows showComparison = iota
	differentShows
	sameShowByTitle
	sameShowByID
)

func compareShows(a, b backup.Show) showComparison {
	isSame, isKnown := mirror.CompareIDs(mirror.EpisodeRef{}, mirror.EpisodeRef{}, idsOf(a.ExternalIDs), idsOf(b.ExternalIDs))
	switch {
	case isSame:
		return sameShowByID
	case isKnown:
		return differentShows
	case a.Title == "" || b.Title == "":
		return unknownShows
	case strings.EqualFold(a.Title, b.Title):
		return sameShowByTitle
	}
	return differentShows
}

// isSamePlace also needs the same title where a number doesn't say which Episode it is.
func isSamePlace(before, after located) bool {
	isPlacedByNumber := before.Number != nil && before.Season != specialsSeason
	return before.Season == after.Season && isSameNumber(before.Number, after.Number) && (isPlacedByNumber || hasSameTitle(before, after))
}

func hasSameTitle(before, after located) bool {
	return before.Title != "" && before.Title == after.Title
}

func isSameNumber(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func idsOf(ids *backup.ExternalIDs) media.ExternalIDs {
	if ids == nil {
		return media.ExternalIDs{}
	}
	return media.ExternalIDs(*ids)
}

type groupKey struct {
	show   *backup.Show
	reason string
}

type groups[T any] struct {
	byKey map[groupKey]*T
	all   []*T
}

func newGroups[T any]() *groups[T] { return &groups[T]{byKey: map[groupKey]*T{}} }

func (g *groups[T]) of(key groupKey, empty T) *T {
	if g.byKey[key] == nil {
		g.byKey[key] = &empty
		g.all = append(g.all, &empty)
	}
	return g.byKey[key]
}

func (g *groups[T]) sorted(title func(*T) string) []T {
	out := make([]T, len(g.all))
	slices.SortStableFunc(g.all, func(a, b *T) int { return cmp.Compare(strings.ToLower(title(a)), strings.ToLower(title(b))) })
	for i, group := range g.all {
		out[i] = *group
	}
	return out
}
