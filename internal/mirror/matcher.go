package mirror

import (
	"path"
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
	files      []file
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

type comparison int

const (
	nothingInCommon comparison = iota
	sameEpisode
	anotherEpisode
	conflictingIDs
	// sameFile is for Episodes in a file the servers list differently, which doesn't say which of them is which.
	sameFile
)

// compareIDs ignores a differing ID when another is the same and so is the number, because a wrong ID on one server is likelier than two Episodes sharing both.
func compareIDs(a, b *heldEpisode) comparison {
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
		return sameEpisode
	case different:
		return anotherEpisode
	}
	return nothingInCommon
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

func isDisagreement(c comparison) bool { return c == anotherEpisode || c == conflictingIDs }

// verdict has a doubt when the Episode might be Watched, but its identity isn't certain.
type verdict struct {
	isWatched bool
	doubt     string
}

// file is one version of an item.
type file struct {
	path string
	// name has the folder directly above, and is the same on servers that mount the files under different roots. It is empty without a folder.
	name string
}

func filesAt(paths []string) []file {
	var out []file
	for _, p := range paths {
		if p == "" {
			continue
		}
		f := file{path: path.Clean(strings.ReplaceAll(p, `\`, "/"))}
		if parts := strings.Split(f.path, "/"); len(parts) > 1 {
			if folder := parts[len(parts)-2]; folder != "" && folder != ".." && !isDrive(folder) {
				f.name = folder + "/" + parts[len(parts)-1]
			}
		}
		out = append(out, f)
	}
	return out
}

func isDrive(folder string) bool { return len(folder) == 2 && folder[1] == ':' }

// isListedAgain is for two items with one file on a server, which are otherwise different Episodes in it.
func isListedAgain(a, b *heldEpisode) bool {
	isNumberedAlike := !a.unnumbered && a.at == b.at && !b.unnumbered && compareIDs(a, b) == nothingInCommon
	return isNumberedAlike || compareOnServer(a, b) == sameEpisode
}

// compareOnServer is for two items on one server. Those with nothing in common but their number are only likely to be copies of one Episode.
func compareOnServer(a, b *heldEpisode) comparison {
	if a == b {
		return sameEpisode
	}
	if a.source != b.source || a.at != b.at || a.unnumbered != b.unnumbered {
		return anotherEpisode
	}
	compared := compareIDs(a, b)
	if compared == nothingInCommon && !a.canMatchByNumber() || compared == conflictingIDs {
		return anotherEpisode
	}
	return compared
}

func sharesPath(a, b *heldEpisode) bool {
	return slices.ContainsFunc(a.files, func(f file) bool { return slices.Contains(b.files, f) })
}

func areDifferentOnServer(a, b *heldEpisode) bool {
	return compareOnServer(a, b) == anotherEpisode && !(sharesPath(a, b) && isListedAgain(a, b))
}

func areOneEpisode(onServer []*heldEpisode) bool {
	for i, a := range onServer {
		for _, b := range onServer[i+1:] {
			if areDifferentOnServer(a, b) {
				return false
			}
		}
	}
	return true
}

type serverPair struct{ a, b int }

func pairOf(a, b int) serverPair { return serverPair{min(a, b), max(a, b)} }

type matcher struct {
	files
	servers             int
	byID                map[externalID][]*heldEpisode
	byPosition          map[position][]*heldEpisode
	alike               map[serverPair]bool
	numberedDifferently map[serverPair]bool
}

func newMatcher(episodes []*heldEpisode, servers int) matcher {
	m := matcher{
		files: findFiles(episodes, servers), servers: servers, byID: map[externalID][]*heldEpisode{}, byPosition: map[position][]*heldEpisode{},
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
				if a.unnumbered || b.unnumbered || compareIDs(a, b) != sameEpisode {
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

// candidates leaves out what the files show to be another Episode.
func (m matcher) candidates(e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	add := func(found []*heldEpisode) {
		for _, c := range found {
			if c != e && !slices.Contains(out, c) && m.compareFiles(e, c) != anotherEpisode {
				out = append(out, c)
			}
		}
	}
	for _, own := range append([]*heldEpisode{e}, m.copiesOf(e)...) {
		for _, holder := range m.sharing[own] {
			add([]*heldEpisode{holder})
			add(m.copiesOf(holder))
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

// copiesOf has the other items on its own server that certainly hold the same Episode.
func (m matcher) copiesOf(e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	for _, id := range e.externalIDs() {
		for _, c := range m.byID[id] {
			if c != e && !slices.Contains(out, c) && compareOnServer(e, c) == sameEpisode {
				out = append(out, c)
			}
		}
	}
	return out
}

// compare goes by the files, and only by the IDs when those don't tell.
func (m matcher) compare(a, b *heldEpisode) comparison {
	if byFile := m.compareFiles(a, b); byFile != nothingInCommon {
		return byFile
	}
	return compareIDs(a, b)
}

func (m matcher) fitsByNumber(a, b *heldEpisode) bool {
	return hasSameNumber(a, b) &&
		m.compare(a, b) == nothingInCommon && m.isNumberedAlike(a.source, b.source)
}

// hasRival finds an Episode that fits a as well, but can't be the same as b.
func (m matcher) hasRival(a, b *heldEpisode) bool {
	return slices.ContainsFunc(m.candidates(a), func(c *heldEpisode) bool {
		return isDisagreement(m.compare(c, b)) && (m.compare(a, c) == sameEpisode || m.fitsByNumber(a, c))
	})
}

func (m matcher) isMatch(a, b *heldEpisode) bool {
	return m.compare(a, b) == sameEpisode || m.fitsByNumber(a, b) && !m.hasRival(a, b) && !m.hasRival(b, a)
}

func (m matcher) isPlayedOnItsServer(e *heldEpisode) bool {
	return e.played || slices.ContainsFunc(m.candidates(e), func(c *heldEpisode) bool {
		return c.played && c.source == e.source && m.isMatch(e, c)
	})
}

func (m matcher) lastPlayedAt(e *heldEpisode) *time.Time {
	latest := m.lastPlayedAlone(e)
	for _, l := range m.otherListings(e) {
		if !m.judgeListing(e, l).isWatched {
			continue
		}
		for _, h := range l.holders {
			latest = media.Later(latest, m.lastPlayedAlone(h))
		}
	}
	return latest
}

func (m matcher) lastPlayedAlone(e *heldEpisode) *time.Time {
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
		return c.source == server && (c.unnumbered || c.at != e.at) && m.compare(e, c) == sameEpisode
	})
}

// isPlacedDespite means e was found by ID and number on the server of the conflicting Episode, or on any other when that is its own server.
func (m matcher) isPlacedDespite(conflicting, e *heldEpisode) bool {
	return slices.ContainsFunc(m.candidates(e), func(c *heldEpisode) bool {
		isRelevant := c.source == conflicting.source || conflicting.source == e.source
		return c.source != e.source && isRelevant && hasSameNumber(e, c) && m.compare(e, c) == sameEpisode
	})
}

// judgeAlone goes by what is known of this Episode, rather than of the whole file it is in.
func (m matcher) judgeAlone(e *heldEpisode) verdict {
	if e.watched {
		return verdict{isWatched: true}
	}
	var out verdict
	for _, c := range m.candidates(e) {
		if !c.watched {
			continue
		}
		compared := m.compare(e, c)
		if compared == sameFile {
			continue
		}
		if compared == conflictingIDs {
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
			if isDisagreement(m.compare(e, other)) {
				return true
			}
			linked = append(linked, other)
		}
	}
	return false
}

func (m matcher) doubtAtSamePosition(e, c *heldEpisode) string {
	hasDifferentIDs := m.compare(e, c) == anotherEpisode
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
