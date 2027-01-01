package mirror

import "slices"

// fileOn is a file's path or name on one server.
type fileOn struct {
	server int
	file   string
}

type fileBetween struct {
	servers serverPair
	name    string
}

// files says which Episodes are held by the same file of a Show.
type files struct {
	// sharing has the other Episodes that a file of each shows to be the same one.
	sharing map[*heldEpisode][]*heldEpisode
	// listings has what the other servers list for the files of each.
	listings map[*heldEpisode][]listing
	// holders has the Episodes each server lists a name for, and holds how many different ones those are.
	holders map[fileOn][]*heldEpisode
	holds   map[fileOn]int
	// most is the most Episodes any server lists for a name.
	most     map[string]int
	pathOf   map[fileOn]string
	hasPaths map[int]bool
	// ambiguous has names that fit different files on that server.
	ambiguous map[fileOn]bool
	// split has files of one item that another server has as different Episodes.
	split map[fileBetween]bool
	// unlike has files with several Episodes that two servers list differently, so they are only compared as a whole.
	unlike map[fileBetween]bool
}

func findFiles(episodes []*heldEpisode, servers int) files {
	f := files{
		sharing: map[*heldEpisode][]*heldEpisode{}, listings: map[*heldEpisode][]listing{}, holders: map[fileOn][]*heldEpisode{}, holds: map[fileOn]int{}, most: map[string]int{}, pathOf: map[fileOn]string{},
		hasPaths: map[int]bool{}, ambiguous: map[fileOn]bool{}, split: map[fileBetween]bool{}, unlike: map[fileBetween]bool{},
	}
	for _, e := range episodes {
		for _, held := range e.files {
			f.hasPaths[e.source] = true
			if held.name != "" {
				f.addHolder(e, held)
			}
		}
	}
	for named, holds := range f.holds {
		if !f.ambiguous[named] {
			f.most[named.file] = max(f.most[named.file], holds)
		}
		for other := range servers {
			if other != named.server && f.isUnlike(named.file, named.server, other) {
				f.unlike[fileBetween{pairOf(named.server, other), named.file}] = true
			}
		}
	}
	split := map[fileBetween]bool{}
	for _, e := range episodes {
		for server := range servers {
			if f.isSplitOn(server, e) {
				for _, held := range e.files {
					split[fileBetween{pairOf(e.source, server), held.name}] = true
				}
			}
		}
	}
	f.split = split
	for _, e := range episodes {
		for server := range servers {
			f.sharing[e] = append(f.sharing[e], f.sameOn(server, e)...)
			f.listings[e] = append(f.listings[e], f.listingsOn(server, e)...)
		}
	}
	return f
}

func (f files) addHolder(e *heldEpisode, held file) {
	named := fileOn{e.source, held.name}
	if known, seen := f.pathOf[named]; seen && known != held.path {
		f.ambiguous[named] = true
	}
	f.pathOf[named] = held.path
	if slices.Contains(f.holders[named], e) {
		return
	}
	if !slices.ContainsFunc(f.holders[named], func(other *heldEpisode) bool { return isListedAgain(e, other) }) {
		f.holds[named]++
	}
	f.holders[named] = append(f.holders[named], e)
}

func (f files) isUsable(name string, a, b int) bool {
	return name != "" && !f.ambiguous[fileOn{a, name}] && !f.ambiguous[fileOn{b, name}] && !f.split[fileBetween{pairOf(a, b), name}]
}

func (f files) holdsSeveral(name string, a, b int) bool {
	return f.holds[fileOn{a, name}] > 1 || f.holds[fileOn{b, name}] > 1
}

// isUnlike is false when each Episode of the file fits exactly one on the other server.
func (f files) isUnlike(name string, a, b int) bool {
	onA, onB := f.holders[fileOn{a, name}], f.holders[fileOn{b, name}]
	if len(onA) == 0 || len(onB) == 0 || !f.holdsSeveral(name, a, b) {
		return false
	}
	return f.holds[fileOn{a, name}] != f.holds[fileOn{b, name}] || !fitOneEach(onA, onB) || !fitOneEach(onB, onA)
}

func fitOneEach(episodes, others []*heldEpisode) bool {
	return !slices.ContainsFunc(episodes, func(e *heldEpisode) bool {
		fitting := fittingInFile(e, others)
		return len(fitting) == 0 || slices.ContainsFunc(fitting, func(other *heldEpisode) bool { return other != fitting[0] && !isListedAgain(other, fitting[0]) })
	})
}

// fittingInFile has those with an ID or the number of e. Specials count too, as the file is known to be the same.
func fittingInFile(e *heldEpisode, others []*heldEpisode) []*heldEpisode {
	return slices.DeleteFunc(slices.Clone(others), func(other *heldEpisode) bool {
		isNumberedAlike := !e.unnumbered && !other.unnumbered && e.at == other.at
		return !isNumberedAlike && compareIDs(e, other) != sameEpisode
	})
}

func (f files) sameOn(server int, e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	for _, held := range e.files {
		if !f.isUsable(held.name, e.source, server) || f.unlike[fileBetween{pairOf(e.source, server), held.name}] {
			continue
		}
		holders := f.holders[fileOn{server, held.name}]
		switch {
		case server == e.source:
			holders = slices.DeleteFunc(slices.Clone(holders), func(other *heldEpisode) bool { return !isListedAgain(e, other) })
		case f.holdsSeveral(held.name, e.source, server):
			holders = fittingInFile(e, holders)
		}
		for _, other := range holders {
			if other != e && !slices.Contains(out, other) {
				out = append(out, other)
			}
		}
	}
	return out
}

// isSplitOn compares what the files of e hold on the server.
func (f files) isSplitOn(server int, e *heldEpisode) bool {
	same := f.sameOn(server, e)
	if !areOneEpisode(same) {
		return true
	}
	groups := [][]*heldEpisode{same}
	for _, l := range f.listingsOn(server, e) {
		if l.isUnlike {
			groups = append(groups, l.holders)
		}
	}
	for i, a := range groups {
		for _, b := range groups[i+1:] {
			if len(a) > 0 && len(b) > 0 && !haveOneInCommon(a, b) {
				return true
			}
		}
	}
	return false
}

func haveOneInCommon(a, b []*heldEpisode) bool {
	return slices.ContainsFunc(a, func(x *heldEpisode) bool {
		return slices.ContainsFunc(b, func(y *heldEpisode) bool { return !areDifferentOnServer(x, y) })
	})
}

// listing is what another server lists for a file of an Episode.
type listing struct {
	name     string
	server   int
	holders  []*heldEpisode
	isUnlike bool
}

func (f files) listingsOn(server int, e *heldEpisode) []listing {
	var out []listing
	if server == e.source {
		return nil
	}
	for _, held := range e.files {
		holders := f.holders[fileOn{server, held.name}]
		if len(holders) > 0 && f.isUsable(held.name, e.source, server) {
			out = append(out, listing{held.name, server, holders, f.unlike[fileBetween{pairOf(e.source, server), held.name}]})
		}
	}
	return out
}

// isComplete means no server lists more Episodes for the file.
func (f files) isComplete(name string, server int) bool {
	return f.holds[fileOn{server, name}] == f.most[name]
}

// showsWhole is false when a play on the listing's server can have been of another version, and it doesn't list every Episode of this one.
func (f files) showsWhole(l listing, to int) bool {
	if f.isComplete(l.name, l.server) {
		return true
	}
	return !slices.ContainsFunc(l.holders, func(h *heldEpisode) bool {
		return slices.ContainsFunc(h.files, func(version file) bool {
			return version.name != l.name && (!f.isUsable(version.name, l.server, to) || !haveSame(f.holders[fileOn{to, version.name}], f.holders[fileOn{to, l.name}]))
		})
	})
}

func haveSame(a, b []*heldEpisode) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(e *heldEpisode) bool { return !slices.Contains(b, e) })
}

func (f files) areInUnlikeFile(a, b *heldEpisode) bool {
	return slices.ContainsFunc(f.listings[a], func(l listing) bool {
		return l.isUnlike && l.server == b.source && slices.Contains(l.holders, b) && f.showsWhole(l, a.source) &&
			f.showsWhole(listing{name: l.name, server: a.source, holders: f.holders[fileOn{a.source, l.name}]}, b.source)
	})
}

// compareFiles has nothing in common when neither server has the other's file.
func (f files) compareFiles(a, b *heldEpisode) comparison {
	if slices.Contains(f.sharing[a], b) {
		return sameEpisode
	}
	if a.source == b.source {
		return f.compareFilesOnServer(a, b)
	}
	if f.areInUnlikeFile(a, b) {
		return sameFile
	}
	ofA, hasA := f.compareWithHolders(a, b)
	ofB, hasB := f.compareWithHolders(b, a)
	switch {
	case hasA && ofA == anotherEpisode, hasB && ofB == anotherEpisode:
		return anotherEpisode
	case !hasA && !hasB, hasA && ofA != sameEpisode, hasB && ofB != sameEpisode:
		return nothingInCommon
	}
	return sameEpisode
}

// compareWithHolders compares c with the items that have a file of e on c's server, as c can be a copy of one in another file.
func (f files) compareWithHolders(e, c *heldEpisode) (compared comparison, isHeld bool) {
	compared = anotherEpisode
	for _, holder := range f.sharing[e] {
		if holder.source != c.source {
			continue
		}
		isHeld = true
		switch compareOnServer(holder, c) {
		case sameEpisode:
			return sameEpisode, true
		case nothingInCommon:
			compared = nothingInCommon
		}
	}
	if isHeld {
		return compared, true
	}
	return anotherEpisode, slices.ContainsFunc(f.listings[e], func(l listing) bool { return l.server == c.source && l.isUnlike && f.rulesOut(l, e, c) })
}

// rulesOut is for an item that isn't in the file. It can still be an Episode of it that the server doesn't list there.
func (f files) rulesOut(l listing, e, c *heldEpisode) bool {
	if slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return compareOnServer(h, c) != anotherEpisode }) {
		return false
	}
	return f.isComplete(l.name, l.server) || slices.ContainsFunc(l.holders, func(h *heldEpisode) bool {
		compared := compareIDs(h, e)
		return compared == sameEpisode || compared == nothingInCommon && hasSameNumber(h, e)
	})
}

// compareFilesOnServer finds two items with the same ID that another server has as different Episodes.
func (f files) compareFilesOnServer(a, b *heldEpisode) comparison {
	if compareOnServer(a, b) != anotherEpisode {
		return nothingInCommon
	}
	for _, x := range f.sharing[a] {
		for _, y := range f.sharing[b] {
			if x.source == y.source && x.source != a.source && areDifferentOnServer(x, y) {
				return anotherEpisode
			}
		}
	}
	for _, ofA := range f.listings[a] {
		for _, ofB := range f.listings[b] {
			if ofA.server == ofB.server && !haveOneInCommon(ofA.holders, ofB.holders) {
				return anotherEpisode
			}
		}
	}
	return nothingInCommon
}

// judge also goes by the whole file. An item that is known to hold fewer Episodes than its file waits for the others too.
func (m matcher) judge(e *heldEpisode) verdict {
	if e.watched {
		return verdict{isWatched: true}
	}
	out := m.judgeAlone(e)
	for _, held := range e.files {
		whole, mustBeWhole := m.judgeFile(e, held.name)
		switch {
		case whole.isWatched:
			out = whole
		case mustBeWhole:
			return whole
		case !out.isWatched && out.doubt == "":
			out = whole
		}
	}
	return out
}

func (m matcher) judgeFile(e *heldEpisode, name string) (out verdict, mustBeWhole bool) {
	for _, l := range m.otherListings(e) {
		if l.name != name {
			continue
		}
		mustBeWhole = mustBeWhole || m.holds[fileOn{l.server, name}] > m.holds[fileOn{e.source, name}]
		if v := m.judgeListing(e, l); !out.isWatched && v != (verdict{}) {
			out = v
		}
	}
	return out, mustBeWhole
}

// otherListings leaves out those that show which Episode is which, unless another server lists more.
func (m matcher) otherListings(e *heldEpisode) []listing {
	var out []listing
	for _, l := range m.listings[e] {
		if l.isUnlike || !m.isComplete(l.name, e.source) {
			out = append(out, l)
		}
	}
	return out
}

func (m matcher) judgeListing(e *heldEpisode, l listing) verdict {
	isMarked := !slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return !h.watched })
	if !isMarked && !m.isComplete(l.name, l.server) || isMarked && !m.showsWhole(l, e.source) {
		return verdict{}
	}
	var out verdict
	for _, h := range l.holders {
		switch v := m.judgeAlone(h); {
		case v == verdict{}:
			return verdict{}
		case v.doubt != "":
			out.doubt = reasonSharedFile
		}
	}
	// Each Episode only has to agree with one of those in the file.
	isLinked := func(h *heldEpisode) bool { return h.counts || !m.isLinkedToAnother(e, h) }
	if out.doubt == "" && !slices.ContainsFunc(l.holders, isLinked) {
		out.doubt = reasonLinkedToAnother
	}
	out.isWatched = out.doubt == ""
	return out
}
