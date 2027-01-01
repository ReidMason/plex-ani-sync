package restore

import (
	"cmp"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	reasonNotThere  = "The server doesn't have it"
	reasonNoShow    = "The server has no show with the same TVDB ID"
	reasonHeldWith  = "The server holds it together with other episodes, which the backup doesn't have or has with another watched state"
	reasonReusedID  = "The server now has it under an ID that belonged to another episode in the backup"
	reasonUnmatched = "It no longer matches an episode in the backup"
)

// Matching is how a Backup is compared with a server.
type Matching struct {
	// IsSameServer means the Backup was made of the server, so its item IDs count.
	IsSameServer bool
	ShowIDs      ShowIDs
}

// ShowIDs has the TVDB ID of each Show in the Backup and on the server by the IDs its server gave.
type ShowIDs map[backup.ExternalIDs]ShowID

// ShowID has no TVDB ID when none could be found, and then MissingReason says why.
type ShowID struct {
	TVDB          int64
	MissingReason string
}

func (ids ShowIDs) of(show *backup.Show) ShowID { return ids[KeyOf(*show)] }

// KeyOf is what a Show is found by in ShowIDs.
func KeyOf(show backup.Show) backup.ExternalIDs {
	if show.ExternalIDs == nil {
		return backup.ExternalIDs{}
	}
	return *show.ExternalIDs
}

type outcome struct {
	isChange bool
	doubt    string
}

// IsMatched says whether any change was found by matching rather than by item ID, so that checking it again needs the Backup's contents.
func (c MediaSourceChanges) IsMatched() bool { return c.isMatched }

// Report explains what was found by matching, or couldn't be.
func (c MediaSourceChanges) Report() mirror.Report { return c.report }

// Recheck says whether the change to an item on the server is still needed, or why it must not be made, and then isNeeded is false.
func (c MediaSourceChanges) Recheck(itemID string) (isNeeded bool, doubt string) {
	found, isCompared := c.outcomes[itemID]
	if !isCompared {
		return false, reasonUnmatched
	}
	return found.isChange, found.doubt
}

// matches compares what has to be found by matching.
type matches struct {
	*comparison
	savedByID map[string]located
	ofSaved   mirror.ServerMatches
	// unfound has the items in the Backup to match.
	unfound map[string]bool
	// placed has the Episodes in the Backup that need no reason.
	placed  map[mirror.Held]bool
	blocked map[mirror.Held]string
}

func (c *comparison) compareByMatching(unfound []located) {
	m := matches{comparison: c, savedByID: map[string]located{}, unfound: map[string]bool{}, placed: map[mirror.Held]bool{}, blocked: map[mirror.Held]string{}}
	for _, item := range c.saved {
		m.savedByID[item.ItemID] = item
	}
	for _, item := range unfound {
		m.unfound[item.ItemID] = true
	}
	var ofCurrent mirror.ServerMatches
	var numberings []mirror.Numbering
	m.ofSaved, ofCurrent, numberings = mirror.Match(c.how.ShowIDs.showsOf(c.saved), c.how.ShowIDs.showsOf(c.current))
	for _, item := range c.current {
		if episodes := ofCurrent[item.ItemID]; m.isFree(item.ItemID) && m.holdUnfound(episodes) {
			m.compare(item, episodes)
		}
	}
	m.reportNumberings(numberings, unfound)
	shows := map[int64]bool{}
	for _, item := range c.current {
		shows[c.how.ShowIDs.of(item.show).TVDB] = true
	}
	for _, item := range unfound {
		m.explain(item, shows)
	}
}

func (m matches) reportNumberings(numberings []mirror.Numbering, unfound []located) {
	for _, n := range numberings {
		if slices.ContainsFunc(unfound, func(item located) bool { return m.how.ShowIDs.of(item.show).TVDB == n.TVDBID }) {
			m.report.Numberings = append(m.report.Numberings, n)
		}
	}
}

// isFree is false for an item the Backup has under the same ID on the same server, which is never written to for another Episode.
func (m matches) isFree(itemID string) bool {
	_, isInBackup := m.savedByID[itemID]
	return !m.how.IsSameServer || !isInBackup
}

func (m matches) holdUnfound(episodes []mirror.EpisodeMatch) bool {
	return slices.ContainsFunc(episodes, func(e mirror.EpisodeMatch) bool {
		return slices.ContainsFunc(e.Same, func(h mirror.Held) bool { return m.unfound[h.ItemID] })
	})
}

func (m matches) compare(after located, episodes []mirror.EpisodeMatch) {
	var doubt string
	var lastPlayedAt *time.Time
	watched, played, missing, mixed := 0, 0, 0, 0
	for _, e := range episodes {
		doubt = cmp.Or(doubt, e.Doubt)
		if len(e.Same) == 0 {
			missing++
		}
		switch wasWatched := m.wasWatched(e); {
		case wasWatched:
			watched++
		case e.IsWhole && m.wasPartlyWatched(e):
			mixed++
		}
		if m.isPlayed(after, e) {
			played++
		}
		for _, h := range e.Same {
			if before := m.savedByID[h.ItemID]; before.Watched {
				lastPlayedAt = media.Later(lastPlayedAt, before.LastPlayedAt)
			}
		}
	}
	isMixed := missing > 0 || mixed > 0 || watched > 0 && watched < len(episodes)
	if doubt != "" || isMixed {
		m.reportWholeFile(after, episodes, isMixed)
		m.block(after, episodes, doubt)
		return
	}
	for _, e := range episodes {
		for _, h := range e.Same {
			m.placed[h] = true
		}
	}
	switch wasWatched := watched > 0; {
	case wasWatched && !after.Watched && played < len(episodes):
		m.add(after, lastPlayedAt)
		m.reportMatched(after, episodes)
	case !wasWatched && after.Watched && !slices.ContainsFunc(episodes, m.hadWatchedCopy):
		m.remove(after)
		m.reportMatched(after, episodes)
	default:
		m.outcomes[after.ItemID] = outcome{}
	}
}

// block keeps why an item isn't changed for the Episodes in the Backup that are in doubt or differ.
func (m matches) block(after located, episodes []mirror.EpisodeMatch, doubt string) {
	reason := cmp.Or(doubt, reasonHeldWith)
	m.outcomes[after.ItemID] = outcome{doubt: reason}
	for _, e := range episodes {
		for _, h := range e.Same {
			if doubt != "" || m.wasHeldWatched(e, h) != m.isPlayed(after, e) {
				m.blocked[h] = reason
			} else {
				m.placed[h] = true
			}
		}
	}
}

// wasWatched needs every Episode of a file that is compared as a whole, and otherwise any copy.
func (m matches) wasWatched(e mirror.EpisodeMatch) bool {
	if e.IsWhole {
		return !slices.ContainsFunc(e.Same, func(h mirror.Held) bool { return !m.savedByID[h.ItemID].Watched })
	}
	return m.wasPartlyWatched(e)
}

func (m matches) wasHeldWatched(e mirror.EpisodeMatch, h mirror.Held) bool {
	if e.IsWhole {
		return m.savedByID[h.ItemID].Watched
	}
	return m.wasWatched(e)
}

func (m matches) wasPartlyWatched(e mirror.EpisodeMatch) bool {
	return slices.ContainsFunc(e.Same, func(h mirror.Held) bool { return m.savedByID[h.ItemID].Watched })
}

// hadWatchedCopy is for copies in the Backup that were matched with another item, or with none.
func (m matches) hadWatchedCopy(e mirror.EpisodeMatch) bool {
	return slices.ContainsFunc(e.Same, func(h mirror.Held) bool {
		return slices.ContainsFunc(m.ofSaved[h.ItemID][h.Index].Copies, func(c mirror.Held) bool { return m.savedByID[c.ItemID].Watched })
	})
}

func (m matches) reportMatched(item located, episodes []mirror.EpisodeMatch) {
	m.isMatched = true
	m.reportWholeFile(item, episodes, false)
	for _, e := range episodes {
		m.report.Matched = append(m.report.Matched, mirror.MatchedEpisode{ReportedEpisode: m.reported(item, e.EpisodeRef), Evidence: e.Evidence})
	}
}

func (m matches) reportWholeFile(item located, episodes []mirror.EpisodeMatch, isMixed bool) {
	if !slices.ContainsFunc(episodes, func(e mirror.EpisodeMatch) bool { return e.SharesSeveral && (e.IsWhole || len(episodes) > 1) }) {
		return
	}
	out := mirror.WholeFile{ReportedEpisode: m.reported(item, item.ref())}
	var stopping mirror.EpisodesOn
	for _, e := range episodes {
		for _, h := range e.Same {
			ref := m.ofSaved[h.ItemID][h.Index].EpisodeRef
			isListed := slices.ContainsFunc(stopping.Episodes, func(r mirror.EpisodeRef) bool { return r.Compare(ref) == 0 })
			if isMixed && !isListed && !m.savedByID[h.ItemID].Watched {
				stopping.Episodes = append(stopping.Episodes, ref)
			}
		}
	}
	if len(stopping.Episodes) > 0 {
		out.StoppedBy = []mirror.EpisodesOn{stopping}
	}
	m.report.WholeFiles = append(m.report.WholeFiles, out)
}

func (m matches) reported(item located, ref mirror.EpisodeRef) mirror.ReportedEpisode {
	return mirror.ReportedEpisode{ShowTitle: item.show.Title, TVDBID: m.how.ShowIDs.of(item.show).TVDB, EpisodeRef: ref}
}

func (m matches) skipUnmatched(before located, ref mirror.EpisodeRef, reason, fileNote string) {
	m.skip(before, ref, reason)
	skipped := mirror.SkippedEpisode{ReportedEpisode: m.reported(before, ref), Reason: reason}
	if fileNote != "" {
		skipped.Files = []mirror.FileNote{{Note: fileNote}}
	}
	m.report.Skipped = append(m.report.Skipped, skipped)
}

func (m matches) isPlayed(item located, e mirror.EpisodeMatch) bool {
	return item.Watched || slices.ContainsFunc(e.Copies, func(h mirror.Held) bool { return m.now[h.ItemID].Watched })
}

func (m matches) explain(before located, shows map[int64]bool) {
	episodes := m.ofSaved[before.ItemID]
	if len(episodes) == 0 {
		m.skipUnmatched(before, before.ref(), m.whyShowUnmatched(before, shows), "")
		return
	}
	reasons := make([]string, len(episodes))
	for i, e := range episodes {
		if held := (mirror.Held{ItemID: before.ItemID, Index: i}); !m.placed[held] {
			reasons[i] = cmp.Or(m.blocked[held], e.Doubt, m.whyAbsent(before, e, shows))
		}
	}
	if len(slices.Compact(slices.Clone(reasons))) == 1 {
		if reasons[0] != "" {
			m.skipUnmatched(before, before.ref(), reasons[0], episodes[0].FileNote)
		}
		return
	}
	for i, e := range episodes {
		if reasons[i] != "" {
			m.skipUnmatched(before, e.EpisodeRef, reasons[i], e.FileNote)
		}
	}
}

func (m matches) whyShowUnmatched(before located, shows map[int64]bool) string {
	switch id := m.how.ShowIDs.of(before.show); {
	case m.how.IsSameServer:
		return reasonGone
	case id.TVDB <= 0:
		return cmp.Or(id.MissingReason, reasonUnsure)
	case !shows[id.TVDB]:
		return reasonNoShow
	}
	return reasonNotThere
}

func (m matches) whyAbsent(before located, e mirror.EpisodeMatch, shows map[int64]bool) string {
	isReused := func(h mirror.Held) bool {
		_, doubt := m.now.find(m.savedByID[h.ItemID])
		return doubt != ""
	}
	if slices.ContainsFunc(e.Same, isReused) {
		return reasonReusedID
	}
	return m.whyShowUnmatched(before, shows)
}

func (ids ShowIDs) showsOf(items []located) []mirror.Show {
	var out []mirror.Show
	at := map[*backup.Show]int{}
	for _, item := range items {
		if _, seen := at[item.show]; !seen {
			at[item.show] = len(out)
			id := ids.of(item.show)
			out = append(out, mirror.Show{Title: item.show.Title, TVDBID: id.TVDB, NoTVDBIDReason: id.MissingReason})
		}
		show := &out[at[item.show]]
		show.Seasons = append(show.Seasons, seasonOf(item))
	}
	return out
}

// seasonOf gives the IDs to the first Episode an item holds, as the servers do.
func seasonOf(item located) media.Season {
	out := media.Season{Number: item.Season}
	held := media.Copy{ItemID: item.ItemID, Files: item.Files, Watched: item.Watched, LastWatchedAt: item.LastPlayedAt, ExternalIDs: idsOf(item.ExternalIDs)}
	episode := media.Episode{Title: item.Title, Unnumbered: item.Number == nil}
	if item.Number != nil {
		episode.Number = *item.Number
	}
	for range item.ref().Count() {
		episode.Copies = []media.Copy{held}
		out.Episodes = append(out.Episodes, episode)
		episode.Number++
		episode.Title, held.ExternalIDs = "", media.ExternalIDs{}
	}
	return out
}
