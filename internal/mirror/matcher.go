package mirror

import (
	"slices"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	reasonLinkedToAnother  = "The TVDB, TMDB or IMDB IDs disagree with those on another server"
	reasonNumbering        = "No ID in common with another server, and the servers number this show differently"
	reasonSpecial          = "No ID in common with another server. Specials are only matched by ID"
	reasonAmbiguous        = "Could only be matched by number, and the servers have different episodes with this number"
	reasonSharedFile       = "It shares a file with an episode that could not be matched"
	reasonSharedFilePlayed = "It shares a file with an episode already played on this server, which marking it could play again"
)

const specialsSeason = 0

type position struct{ season, number int }

// heldEpisode is one Episode as held by one item.
type heldEpisode struct {
	source     int
	at         position
	unnumbered bool
	title      string
	ids        media.ExternalIDs
	watched    bool
	// played stays as the server reported it, while watched is also set once the Episode is proposed.
	played       bool
	lastPlayedAt *time.Time
}

type externalID struct{ provider, value string }

func (e *heldEpisode) externalIDs() []externalID {
	all := []externalID{{"tvdb", e.ids.TVDB}, {"tmdb", e.ids.TMDB}, {"imdb", e.ids.IMDB}}
	return slices.DeleteFunc(all, func(id externalID) bool { return id.value == "" })
}

func (e *heldEpisode) canMatchByNumber() bool {
	return !e.unnumbered && e.at.season != specialsSeason
}

func hasSameNumber(a, b *heldEpisode) bool {
	return a.canMatchByNumber() && b.canMatchByNumber() && a.at == b.at
}

type idComparison int

const (
	noProviderInCommon idComparison = iota
	sameIDs
	differentIDs
	conflictingIDs
)

// compareIDs ignores a differing ID when another is the same and so is the number, because a wrong ID on one server is likelier than two Episodes sharing both.
func compareIDs(a, b *heldEpisode) idComparison {
	var same, different bool
	for _, x := range a.externalIDs() {
		for _, y := range b.externalIDs() {
			if x.provider == y.provider {
				same = same || x.value == y.value
				different = different || x.value != y.value
			}
		}
	}
	switch {
	case same && different && !hasSameNumber(a, b):
		return conflictingIDs
	case same:
		return sameIDs
	case different:
		return differentIDs
	}
	return noProviderInCommon
}

func conflictReason(a, b *heldEpisode) string {
	var same, different []string
	for _, x := range a.externalIDs() {
		for _, y := range b.externalIDs() {
			switch {
			case x.provider != y.provider:
			case x.value == y.value:
				same = append(same, strings.ToUpper(x.provider))
			default:
				different = append(different, strings.ToUpper(x.provider))
			}
		}
	}
	reason := "The " + strings.Join(different, " and ") + " IDs disagree with those on another server"
	if len(same) > 0 {
		reason += ", though the " + strings.Join(same, " and ") + " IDs match"
	}
	return reason
}

func isDisagreement(c idComparison) bool { return c == differentIDs || c == conflictingIDs }

// verdict has a doubt when the Episode might be Watched, but its identity isn't certain.
type verdict struct {
	isWatched bool
	doubt     string
}

type serverPair struct{ a, b int }

func pairOf(a, b int) serverPair { return serverPair{min(a, b), max(a, b)} }

type matcher struct {
	servers             int
	byID                map[externalID][]*heldEpisode
	byPosition          map[position][]*heldEpisode
	alike               map[serverPair]bool
	numberedDifferently map[serverPair]bool
}

func newMatcher(episodes []*heldEpisode, servers int) matcher {
	m := matcher{
		servers: servers, byID: map[externalID][]*heldEpisode{}, byPosition: map[position][]*heldEpisode{},
		alike: map[serverPair]bool{}, numberedDifferently: map[serverPair]bool{},
	}
	for _, e := range episodes {
		e.played = e.watched
		for _, id := range e.externalIDs() {
			m.byID[id] = append(m.byID[id], e)
		}
		if !e.unnumbered {
			m.byPosition[e.at] = append(m.byPosition[e.at], e)
		}
	}
	for _, sharing := range m.byID {
		for i, a := range sharing {
			for _, b := range sharing[i+1:] {
				if a.unnumbered || b.unnumbered || compareIDs(a, b) != sameIDs {
					continue
				}
				if a.at == b.at {
					m.alike[pairOf(a.source, b.source)] = true
				} else {
					m.numberedDifferently[pairOf(a.source, b.source)] = true
				}
			}
		}
	}
	return m
}

func (m matcher) isNumberedAlike(a, b int) bool {
	switch pair := pairOf(a, b); {
	case m.numberedDifferently[pair]:
		return false
	case a == b || m.alike[pair]:
		return true
	}
	// Without IDs to compare, a server could be numbered like either of two others that differ.
	for other := range m.servers {
		if m.numberedDifferently[pairOf(a, other)] != m.numberedDifferently[pairOf(b, other)] {
			return false
		}
	}
	return true
}

func (m matcher) candidates(e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	add := func(found []*heldEpisode) {
		for _, c := range found {
			if c != e && !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	for _, id := range e.externalIDs() {
		add(m.byID[id])
	}
	if !e.unnumbered {
		add(m.byPosition[e.at])
	}
	return out
}

func (m matcher) fitsByNumber(a, b *heldEpisode) bool {
	return hasSameNumber(a, b) &&
		compareIDs(a, b) == noProviderInCommon && m.isNumberedAlike(a.source, b.source)
}

// hasRival finds an Episode that fits a as well, but can't be the same as b.
func (m matcher) hasRival(a, b *heldEpisode) bool {
	return slices.ContainsFunc(m.candidates(a), func(c *heldEpisode) bool {
		return isDisagreement(compareIDs(c, b)) && (compareIDs(a, c) == sameIDs || m.fitsByNumber(a, c))
	})
}

func (m matcher) isMatch(a, b *heldEpisode) bool {
	return compareIDs(a, b) == sameIDs || m.fitsByNumber(a, b) && !m.hasRival(a, b) && !m.hasRival(b, a)
}

func (m matcher) isPlayedOnItsServer(e *heldEpisode) bool {
	return e.played || slices.ContainsFunc(m.candidates(e), func(c *heldEpisode) bool {
		return c.played && c.source == e.source && m.isMatch(e, c)
	})
}

func (m matcher) lastPlayedAt(e *heldEpisode) *time.Time {
	latest := e.lastPlayedAt
	for _, c := range m.candidates(e) {
		if c.watched && m.isMatch(e, c) {
			latest = media.Later(latest, c.lastPlayedAt)
		}
	}
	return latest
}

// hasOtherNumberOn means e was found by ID on the server, at another position.
func (m matcher) hasOtherNumberOn(server int, e *heldEpisode) bool {
	return slices.ContainsFunc(m.candidates(e), func(c *heldEpisode) bool {
		return c.source == server && (c.unnumbered || c.at != e.at) && compareIDs(e, c) == sameIDs
	})
}

// isPlacedDespite means e was found by ID and number on the server of the conflicting Episode, or on any other when that is its own server.
func (m matcher) isPlacedDespite(conflicting, e *heldEpisode) bool {
	return slices.ContainsFunc(m.candidates(e), func(c *heldEpisode) bool {
		isRelevant := c.source == conflicting.source || conflicting.source == e.source
		return c.source != e.source && isRelevant && hasSameNumber(e, c) && compareIDs(e, c) == sameIDs
	})
}

func (m matcher) judge(e *heldEpisode) verdict {
	if e.watched {
		return verdict{isWatched: true}
	}
	var out verdict
	for _, c := range m.candidates(e) {
		if !c.watched {
			continue
		}
		if compareIDs(e, c) == conflictingIDs {
			// A wrong ID can be the one of a neighbouring Episode.
			if m.isPlacedDespite(c, e) {
				continue
			}
			return verdict{doubt: conflictReason(e, c)}
		}
		if m.isMatch(e, c) {
			// One that is only proposed was itself found through others, which can be another Episode than e.
			if !c.played && m.isLinkedToAnother(e, c) {
				out.doubt = reasonLinkedToAnother
				continue
			}
			out.isWatched = true
			continue
		}
		if c.source != e.source && !m.hasOtherNumberOn(c.source, e) {
			if doubt := m.doubtAtSamePosition(e, c); doubt != "" {
				out.doubt = doubt
			}
		}
	}
	if out.isWatched {
		return verdict{isWatched: true}
	}
	return out
}

func (m matcher) isLinkedToAnother(e, c *heldEpisode) bool {
	linked := []*heldEpisode{c}
	for next := 0; next < len(linked); next++ {
		for _, other := range m.candidates(linked[next]) {
			if other == e || !other.watched || slices.Contains(linked, other) || !m.isMatch(linked[next], other) {
				continue
			}
			if isDisagreement(compareIDs(e, other)) {
				return true
			}
			linked = append(linked, other)
		}
	}
	return false
}

func (m matcher) doubtAtSamePosition(e, c *heldEpisode) string {
	hasDifferentIDs := compareIDs(e, c) == differentIDs
	switch {
	case e.at.season == specialsSeason:
		if hasDifferentIDs {
			return ""
		}
		return reasonSpecial
	case hasDifferentIDs:
		if m.isNumberedAlike(e.source, c.source) {
			return conflictReason(e, c)
		}
		return ""
	case !m.isNumberedAlike(e.source, c.source):
		return reasonNumbering
	}
	return reasonAmbiguous
}
