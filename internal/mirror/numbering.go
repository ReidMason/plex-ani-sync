package mirror

import "slices"

// EvidenceCount is how many files and IDs showed how two servers number a Show.
type EvidenceCount struct{ Files, IDs int }

// Numbering is how two servers number a Show. MediaSourceIDs are 0 in a Restore, which only has the Backup and its target. IsAlike is also true when nothing shows that they differ.
type Numbering struct {
	ShowTitle        string
	TVDBID           int64
	MediaSourceIDs   [2]int64
	IsAlike          bool
	Alike, Different EvidenceCount
}

type serverPair struct{ a, b int }

func pairOf(a, b int) serverPair { return serverPair{min(a, b), max(a, b)} }

type numberings struct{ alike, different map[serverPair]EvidenceCount }

func findNumberings(episodes []*heldEpisode, f files, byID map[externalID][]*heldEpisode) numberings {
	out := numberings{alike: map[serverPair]EvidenceCount{}, different: map[serverPair]EvidenceCount{}}
	for between, isAlike := range f.numberedAlike(episodes) {
		out.add(between.servers, isAlike, EvidenceCount{Files: 1})
	}
	for id, sharing := range byID {
		for i, a := range sharing {
			for _, b := range sharing[i+1:] {
				if a.unnumbered || b.unnumbered || firstSharedID(a, b) != id || compareIDs(a, b) != sameEpisode || f.compareFiles(a, b) == anotherEpisode {
					continue
				}
				out.add(pairOf(a.source, b.source), a.at == b.at, EvidenceCount{IDs: 1})
			}
		}
	}
	return out
}

func (n numberings) add(pair serverPair, isAlike bool, count EvidenceCount) {
	to := n.different
	if isAlike {
		to = n.alike
	}
	to[pair] = EvidenceCount{Files: to[pair].Files + count.Files, IDs: to[pair].IDs + count.IDs}
}

// firstSharedID makes two Episodes with several IDs in common count once.
func firstSharedID(a, b *heldEpisode) externalID {
	ofB := b.externalIDs()
	for _, id := range a.externalIDs() {
		if slices.Contains(ofB, id) {
			return id
		}
	}
	return externalID{}
}

// numberedAlike leaves out files that say nothing. One with several Episodes is different when any of them is.
func (f files) numberedAlike(episodes []*heldEpisode) map[fileBetween]bool {
	out := map[fileBetween]bool{}
	for _, a := range episodes {
		for _, b := range f.sharing[a] {
			// Servers often agree on the first special while they number the seasons differently.
			isSameSpecial := a.at == b.at && a.at.season == specialsSeason
			if b.source <= a.source || a.unnumbered || b.unnumbered || isSameSpecial {
				continue
			}
			for _, held := range a.files {
				if !f.showsNumbering(held.name, a, b) {
					continue
				}
				between := fileBetween{pairOf(a.source, b.source), held.name}
				wasAlike, isKnown := out[between]
				out[between] = a.at == b.at && (wasAlike || !isKnown)
			}
		}
	}
	return out
}

func (f files) showsNumbering(name string, a, b *heldEpisode) bool {
	isInB := slices.ContainsFunc(b.files, func(held file) bool { return held.name == name })
	return isInB && f.isUsable(name, a.source, b.source) && !f.unlike[fileBetween{pairOf(a.source, b.source), name}] &&
		f.isComplete(name, a.source) && f.isComplete(name, b.source)
}

func (n numberings) differ(a, b int) bool { return n.different[pairOf(a, b)] != EvidenceCount{} }

func (m matcher) isNumberedAlike(a, b int) bool {
	switch {
	case m.differ(a, b):
		return false
	case a == b || m.alike[pairOf(a, b)] != EvidenceCount{}:
		return true
	}
	// Without evidence, a server could be numbered like either of two others that differ.
	for other := range m.servers {
		if m.differ(a, other) != m.differ(b, other) {
			return false
		}
	}
	return true
}

func (p *pooledShow) numberingOf(a, b int, mediaSourceIDs [2]int64) Numbering {
	pair := pairOf(a, b)
	return Numbering{
		ShowTitle: p.title, TVDBID: p.tvdbID, MediaSourceIDs: mediaSourceIDs, IsAlike: p.matcher.isNumberedAlike(a, b), Alike: p.matcher.alike[pair], Different: p.matcher.different[pair],
	}
}

func (p *pooledShow) isHeldOn(server int) bool {
	return slices.ContainsFunc(p.items, func(i *item) bool { return i.source == server })
}

func (p *pooledShow) reportNumbering(pool []Source) {
	for a := range pool {
		for b := a + 1; b < len(pool); b++ {
			if p.isHeldOn(a) && p.isHeldOn(b) {
				p.report.Numberings = append(p.report.Numberings, p.numberingOf(a, b, [2]int64{pool[a].MediaSource.ID, pool[b].MediaSource.ID}))
			}
		}
	}
}
