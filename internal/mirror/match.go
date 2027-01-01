package mirror

import (
	"maps"
	"slices"
	"strings"
)

const reasonSeveralMatches = "It matches more than one episode, so it isn't certain which is the same"

// Held is one of the Episodes an item holds, counted from 0.
type Held struct {
	ItemID string
	Index  int
}

// EpisodeMatch says where else an Episode of one server is held.
type EpisodeMatch struct {
	EpisodeRef
	// Same are on the other server.
	Same []Held
	// IsWhole means Same are in one file that the servers list differently, so they only count when all agree.
	IsWhole bool
	// SharesSeveral means both servers have its file, with several Episodes in it.
	SharesSeveral bool
	// Copies are in other items on its own server.
	Copies []Held
	// Doubt says why Same can't be trusted, or why it is empty when that is known.
	Doubt string
	// Evidence is empty when Same is.
	Evidence
	// FileNote is why its file doesn't say which Episode it is on the other server.
	FileNote string
}

// ServerMatches has every Episode of each item, by item ID.
type ServerMatches map[string][]EpisodeMatch

// Match finds the Episodes two servers both hold by the same rules as a Mirror, whether or not they are Watched. Shows without a TVDB ID are left out.
// The numberings are of each Show on both servers.
func Match(a, b []Show) (ofA, ofB ServerMatches, numberings []Numbering) {
	ofA, numberings = matchOnto(b, a)
	ofB, _ = matchOnto(a, b)
	return ofA, ofB, numberings
}

const (
	otherServer = iota
	ownServer
	matchedServers
)

func matchOnto(others, own []Show) (out ServerMatches, numberings []Numbering) {
	pooled := map[int64]*pooledShow{}
	for source, shows := range [matchedServers][]Show{otherServer: others, ownServer: own} {
		for _, s := range shows {
			if s.TVDBID <= 0 {
				continue
			}
			if pooled[s.TVDBID] == nil {
				pooled[s.TVDBID] = newPooledShow(s.TVDBID)
			}
			pooled[s.TVDBID].add(source, s)
		}
	}
	out = ServerMatches{}
	for _, tvdbID := range slices.Sorted(maps.Keys(pooled)) {
		p := pooled[tvdbID]
		p.matchOwn(out)
		if p.isHeldOn(otherServer) && p.isHeldOn(ownServer) {
			numberings = append(numberings, p.numberingOf(otherServer, ownServer, [2]int64{}))
		}
	}
	return out, numberings
}

// matchOwn judges as if everything on the other server was Watched and nothing on its own, so that a Mirror would propose whatever matches.
func (p *pooledShow) matchOwn(out ServerMatches) {
	held := map[*heldEpisode]Held{}
	for _, i := range p.items {
		for n, e := range i.holds {
			held[e] = Held{ItemID: i.id, Index: n}
			e.watched = i.source == otherServer
		}
	}
	p.matcher = newMatcher(p.episodes(), matchedServers)
	namesOf := func(episodes []*heldEpisode) []Held {
		var names []Held
		for _, e := range episodes {
			names = append(names, held[e])
		}
		return names
	}
	for _, i := range p.items {
		if i.source != ownServer {
			continue
		}
		for _, e := range i.holds {
			same := p.matcher.matchesOn(otherServer, e)
			whole := p.matcher.heldInWhole(e)
			for _, h := range whole {
				if !slices.Contains(same, h) {
					same = append(same, h)
				}
			}
			match := EpisodeMatch{
				EpisodeRef: refOf(e), Evidence: p.matcher.evidence(e), FileNote: p.matcher.noteOn(otherServer, e), IsWhole: len(whole) > 0, SharesSeveral: p.matcher.sharesSeveral(e),
				Same: namesOf(same), Copies: namesOf(p.matcher.matchesOn(ownServer, e)), Doubt: p.matcher.judge(e).doubt,
			}
			if match.Doubt == "" && !match.IsWhole && p.matcher.isAmbiguous(e) {
				match.Doubt = reasonSeveralMatches
			}
			out[i.id] = append(out[i.id], match)
		}
	}
}

func (m matcher) matchesOn(server int, e *heldEpisode) []*heldEpisode {
	return slices.DeleteFunc(m.candidates(e), func(c *heldEpisode) bool { return c.source != server || !m.isMatch(e, c) })
}

func (m matcher) heldInWhole(e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	for _, l := range m.otherListings(e) {
		if m.judgeListing(e, l).isWatched {
			out = append(out, l.holders...)
		}
	}
	return out
}

func (m matcher) sharesSeveral(e *heldEpisode) bool {
	return slices.ContainsFunc(m.listings[e], func(l listing) bool { return m.holdsSeveral(l.name, e.source, l.server) })
}

// isAmbiguous finds more than one Episode on either server where a Mirror would take all as the same one.
func (m matcher) isAmbiguous(e *heldEpisode) bool {
	matches := m.matchesOn(otherServer, e)
	for _, match := range matches {
		if !areCopies(append(m.matchesOn(ownServer, match), e)) {
			return true
		}
	}
	return !areCopies(matches)
}

// areCopies is for Episodes on one server.
func areCopies(episodes []*heldEpisode) bool {
	for i, a := range episodes {
		for _, b := range episodes[i+1:] {
			if a != b && !isCopy(a, b) {
				return false
			}
		}
	}
	return true
}

func isCopy(a, b *heldEpisode) bool {
	isSamePlace := a.at == b.at && a.unnumbered == b.unnumbered
	isNamedAlike := !a.unnumbered || a.title != "" && strings.EqualFold(a.title, b.title)
	return isSamePlace && isNamedAlike && !isDisagreement(compareIDs(a, b))
}
