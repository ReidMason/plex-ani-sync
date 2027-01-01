package mirror

import "slices"

const (
	reasonNotAllUnwatched  = "Its file holds several episodes, and not all of them were marked unwatched"
	reasonUnsureOfFile     = "The unwatched one shares a file with episodes that could not be matched"
	reasonOtherCopyWatched = "It is still watched in another copy on the server where it was marked unwatched"
	reasonMayHoldOthers    = "Its file may hold other episodes, and a server that could tell can't be read now"
)

// clearing is which Episodes are certainly to be unwatched everywhere.
type clearing struct {
	*pooledShow
	pool    []Source
	waiting map[*item]bool
	cleared map[*heldEpisode]bool
	// unsure has why one that an unwatch may be about isn't cleared.
	unsure map[*heldEpisode]string
}

func (p *pooledShow) findCleared(pool []Source, waiting []unwatched) clearing {
	c := clearing{pooledShow: p, pool: pool, waiting: map[*item]bool{}, cleared: map[*heldEpisode]bool{}, unsure: map[*heldEpisode]string{}}
	var inFiles []*heldEpisode
	seen := map[*heldEpisode]bool{}
	for _, u := range waiting {
		if pool[u.source].Unavailable {
			continue
		}
		c.waiting[u.item] = true
		for _, e := range u.holds {
			c.clearWithMatches(e, u.source)
		}
		for _, e := range u.inFile {
			if !seen[e] && len(p.matcher.otherListings(e)) > 0 {
				seen[e] = true
				inFiles = append(inFiles, e)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range inFiles {
			changed = !c.cleared[e] && c.clearByListing(e) || changed
		}
	}
	return c
}

// clearWithMatches leaves the Episode alone when it is still Watched in another copy on the server it was unwatched on.
func (c clearing) clearWithMatches(e *heldEpisode, unwatchedOn int) bool {
	same := append([]*heldEpisode{e}, reachedFrom(e, c.matchesOf)...)
	reason := ""
	switch {
	case slices.ContainsFunc(same, func(s *heldEpisode) bool { return s.source == unwatchedOn && s.played && !c.cleared[s] }):
		reason = reasonOtherCopyWatched
	case !c.areAllOneEpisode(same):
		reason = reasonLinkedToAnother
	}
	for _, s := range same {
		switch {
		case reason == "":
			c.cleared[s] = true
		case s.source != unwatchedOn || c.waiting[c.holding[s]]:
			c.unsure[s] = reason
		}
	}
	return reason == ""
}

// clearByListing is for a file of which another server shows every Episode unwatched, without saying which of them is e.
func (c clearing) clearByListing(e *heldEpisode) bool {
	for _, l := range c.matcher.otherListings(e) {
		isUnwatched := !slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return !c.cleared[h] })
		isMarkedWhole := c.pool[l.server].ListsFilesWhole && !slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return !c.waiting[c.holding[h]] })
		switch {
		case !isUnwatched:
		case !c.matcher.isComplete(l.name, l.server) && !(isMarkedWhole && c.matcher.showsWhole(l, e.source)):
			if slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return c.waiting[c.holding[h]] }) {
				c.unsure[e] = reasonUnsureOfFile
			}
		case c.matcher.holds[fileOn{e.source, l.name}] > c.matcher.holds[fileOn{l.server, l.name}]:
			if c.clearWithMatches(e, l.server) {
				return true
			}
		default:
			// The servers may not count the Episodes of the file alike, so what e matches elsewhere can be one that wasn't in it.
			c.cleared[e] = true
			for _, s := range reachedFrom(e, c.matchesOf) {
				c.unsure[s] = reasonUnsureOfFile
			}
			return true
		}
	}
	return false
}

func (c clearing) unsureOfCopy(e *heldEpisode) string {
	if c.cleared[e] || c.unsure[e] != reasonOtherCopyWatched {
		return ""
	}
	return reasonOtherCopyWatched
}

// judgeUnwatch says whether marking the item can only clear Episodes that are to be unwatched. The reason is empty when no unwatch is about it.
func (c clearing) judgeUnwatch(i *item) (isCleared bool, reason string) {
	contents := c.contentsOf(i)
	isNotCleared := func(e *heldEpisode) bool { return !c.cleared[e] }
	isConcerned := slices.ContainsFunc(contents, func(e *heldEpisode) bool { return c.cleared[e] })
	for _, e := range i.holds {
		if why := c.unsure[e]; why != "" && !c.cleared[e] {
			return false, why
		}
	}
	switch {
	case !isConcerned:
		return false, ""
	case slices.ContainsFunc(contents, isNotCleared), slices.ContainsFunc(c.maybeIn(i), isNotCleared):
		return false, reasonNotAllUnwatched
	case c.mayHoldUnread(i):
		return false, reasonMayHoldOthers
	}
	return true, ""
}

// contentsOf also has what other servers show to be in the files of the item, as its own server can list just the first Episode.
func (c clearing) contentsOf(i *item) []*heldEpisode {
	out := slices.Clone(i.holds)
	isWhole := c.pool[i.source].ListsFilesWhole || len(i.holds) > 1
	for _, f := range i.holds[0].files {
		if f.name == "" {
			continue
		}
		for server := range c.pool {
			holders := c.matcher.holders[fileOn{server, f.name}]
			isLongerThere := c.matcher.holds[fileOn{server, f.name}] > c.matcher.holds[fileOn{i.source, f.name}]
			if server != i.source && (isLongerThere || isWhole && c.matcher.unlike[fileBetween{pairOf(i.source, server), f.name}]) {
				out = append(out, holders...)
			}
		}
	}
	return out
}

// maybeIn has what shares a file with the item's Episodes elsewhere, and which its own server doesn't list anywhere.
func (c clearing) maybeIn(i *item) []*heldEpisode {
	if !c.pool[i.source].ListsFilesWhole {
		return nil
	}
	var out []*heldEpisode
	for _, e := range i.holds {
		for _, same := range reachedFrom(e, c.matchesOf) {
			if same.source == i.source {
				continue
			}
			for _, other := range c.inFileWith(same) {
				if !c.isHeldOnServer(other, i.source) {
					out = append(out, other)
				}
			}
		}
	}
	return out
}

func (c clearing) isHeldOnServer(e *heldEpisode, server int) bool {
	return slices.ContainsFunc(reachedFrom(e, c.matchesOf), func(s *heldEpisode) bool { return s.source == server })
}

// mayHoldUnread is for an item listed with one Episode, when only an Unavailable server could show that its file holds more.
func (c clearing) mayHoldUnread(i *item) bool {
	if !c.pool[i.source].ListsFilesWhole || len(i.holds) > 1 {
		return false
	}
	files := i.holds[0].files
	isShown := len(files) > 0 && !slices.ContainsFunc(files, func(f file) bool { return !c.isShownByAnother(i, f) })
	return !isShown && slices.ContainsFunc(c.pool, func(s Source) bool {
		isRead := slices.ContainsFunc(c.pool, func(other Source) bool {
			return !other.Unavailable && other.ServerIdentity != "" && other.ServerIdentity == s.ServerIdentity
		})
		return s.Unavailable && !s.ListsFilesWhole && len(s.Remembered) > 0 && !isRead
	})
}

// isShownByAnother means a server that was read lists each Episode of the file, or had all of it unwatched at once.
func (c clearing) isShownByAnother(i *item, f file) bool {
	return slices.ContainsFunc(c.matcher.listings[i.holds[0]], func(l listing) bool {
		if l.name != f.name || c.pool[l.server].Unavailable {
			return false
		}
		return !c.pool[l.server].ListsFilesWhole || !slices.ContainsFunc(l.holders, func(h *heldEpisode) bool { return !c.waiting[c.holding[h]] })
	})
}

// inFileWith has the other Episodes of its item and of its files on its server.
func (p *pooledShow) inFileWith(e *heldEpisode) []*heldEpisode {
	var out []*heldEpisode
	add := func(found []*heldEpisode) {
		for _, c := range found {
			if c != e && !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	add(p.holding[e].holds)
	for _, f := range e.files {
		if f.name != "" {
			add(p.matcher.holders[fileOn{e.source, f.name}])
		}
	}
	return out
}

// withFiles adds what is in one file with any of the Episodes, and the same Episodes elsewhere.
func (p *pooledShow) withFiles(episodes []*heldEpisode) []*heldEpisode {
	seen := map[*heldEpisode]bool{}
	var out []*heldEpisode
	add := func(e *heldEpisode) bool {
		isNew := !seen[e]
		if isNew {
			seen[e] = true
			out = append(out, e)
		}
		return isNew
	}
	for _, e := range episodes {
		add(e)
	}
	for _, e := range episodes {
		for _, other := range p.inFileWith(e) {
			if add(other) {
				for _, same := range reachedFrom(other, p.matchesOf) {
					add(same)
				}
			}
		}
	}
	return out
}
