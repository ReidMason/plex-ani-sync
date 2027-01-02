// Package mirror works out which Episodes to mark as played or unwatched so that every Media Source in a pool agrees on what is Watched.
package mirror

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

type MediaSource struct {
	ID   int64  `json:"id"`
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

// Source is a Media Source in the pool with the Shows read from its mirrored Libraries.
type Source struct {
	MediaSource MediaSource
	// ServerIdentity names the server and account, as in a FalsePlay.
	ServerIdentity string
	Shows          []Show
	// ListsFilesWhole means a file holding several Episodes is one item there, so marking an item never marks another with its file.
	ListsFilesWhole bool
	// ReadAt is when reading the pool began, by the app's clock.
	ReadAt time.Time
	// Remembered is what earlier runs saw on this server, by item ID. It is nil when whose watched state was read isn't known.
	Remembered map[string]Remembered
	// Unwatched has the items a Mirror marked as unwatched since they were read, by ID.
	Unwatched map[string]bool
	// Unavailable means its items couldn't be read, so Shows only has what WaitingOn gave, and nothing is proposed for it.
	Unavailable bool
	// CanCopyFrom means Episodes Watched there count, and CanCopyTo that it can be changed.
	CanCopyFrom, CanCopyTo bool
}

// Show has no TVDBID when none could be found, and then NoTVDBIDReason says why.
type Show struct {
	Title          string
	TVDBID         int64
	NoTVDBIDReason string
	Seasons        []media.Season
}

type Plan struct {
	Shows   []ShowChanges `json:"shows"`
	Skipped []Skipped     `json:"skipped"`
	// Unwatches has each item the User unwatched, where they did so.
	Unwatches []Unwatch `json:"-"`
	// Outstanding has each item that still shows a play the User unwatched elsewhere.
	Outstanding []OutstandingItem `json:"-"`
	// Report isn't kept with the Plan.
	Report Report `json:"-"`
}

type ShowChanges struct {
	TVDBID       int64           `json:"tvdbId"`
	Title        string          `json:"title"`
	MediaSources []SourceChanges `json:"mediaSources"`
}

type SourceChanges struct {
	MediaSource
	Episodes []EpisodeChange `json:"episodes"`
}

// EpisodeRef names what an item holds. Number is nil when the server gave none, and LastNumber is only set for an item holding several Episodes.
type EpisodeRef struct {
	Season     int    `json:"season"`
	Number     *int   `json:"number"`
	LastNumber *int   `json:"lastNumber"`
	Title      string `json:"title"`
}

// Count is how many Episodes the item holds.
func (r EpisodeRef) Count() int {
	if r.Number == nil || r.LastNumber == nil {
		return 1
	}
	return *r.LastNumber - *r.Number + 1
}

// MarkAs is what a change marks an Episode as. It is empty in a Plan kept from before there were unwatches, which only has plays.
type MarkAs string

const (
	MarkAsWatched   MarkAs = "watched"
	MarkAsUnwatched MarkAs = "unwatched"
)

// EpisodeChange is one or more copies to mark. No item is in two changes.
type EpisodeChange struct {
	EpisodeRef
	MarkAs MarkAs `json:"markAs"`
	// ItemIDs are the server's own IDs.
	ItemIDs []string `json:"itemIds"`
	// Details are by item ID.
	Details map[string]ItemDetails `json:"-"`
	// SharedFile is the same for changes on one server that share a file, which are marked together. It is 0 for any other.
	SharedFile int `json:"sharedFile,omitempty"`
}

// ItemDetails is what marking an item needs.
type ItemDetails struct {
	// ExternalIDs are those of the first Episode it holds.
	ExternalIDs media.ExternalIDs
	// SharesFileWith has the server's other items that marking this one might also mark.
	SharesFileWith []string
	// LastPlayedAt is when its Episodes were really last played, or nil when no server knows.
	LastPlayedAt *time.Time
	// ShownPlayedAt is the date its server gave for it, even of a False Play.
	ShownPlayedAt *time.Time
}

// Skipped has no Episodes when the whole Show was skipped.
type Skipped struct {
	Title       string       `json:"title"`
	MediaSource MediaSource  `json:"mediaSource"`
	Reason      string       `json:"reason"`
	Episodes    []EpisodeRef `json:"episodes"`
}

// NewPlan proposes each Episode Watched on any Source that can be copied from for the others that have it unplayed and can be copied to. One the User unwatched is
// proposed as unwatched instead, unless a Restore has put its play back since.
func NewPlan(pool []Source, restored ...RestoredPlay) Plan {
	plan := Plan{Shows: []ShowChanges{}, Skipped: []Skipped{}}
	shows := map[int64]*pooledShow{}
	var inOrder []*pooledShow
	for i, source := range pool {
		for _, s := range source.Shows {
			if s.TVDBID <= 0 {
				plan.Unwatches = append(plan.Unwatches, unwatchesWithoutTVDBID(pool, i, s)...)
				plan.Outstanding = append(plan.Outstanding, outstandingWithoutTVDBID(source, s.without(source.Unwatched))...)
				if hasOtherToChange(pool, i) && s.hasWatched() {
					plan.Skipped = append(plan.Skipped, Skipped{Title: s.Title, MediaSource: source.MediaSource, Reason: s.NoTVDBIDReason, Episodes: []EpisodeRef{}})
					plan.Report.SkippedShows = append(plan.Report.SkippedShows, SkippedShow{Title: s.Title, MediaSourceID: source.MediaSource.ID, Reason: s.NoTVDBIDReason})
				}
				continue
			}
			if shows[s.TVDBID] == nil {
				shows[s.TVDBID] = newPooledShow(s.TVDBID)
				inOrder = append(inOrder, shows[s.TVDBID])
			}
			shows[s.TVDBID].add(i, s.without(source.Unwatched))
		}
	}
	for _, s := range inOrder {
		s.restored = restored
		changes, skipped := s.compare(pool)
		if len(changes) > 0 {
			plan.Shows = append(plan.Shows, ShowChanges{TVDBID: s.tvdbID, Title: s.title, MediaSources: changes})
		}
		plan.Skipped = append(plan.Skipped, skipped...)
		plan.Unwatches = append(plan.Unwatches, s.unwatches...)
		plan.Outstanding = append(plan.Outstanding, s.outstandingItems(pool)...)
		plan.Report.add(s.report)
	}
	slices.SortFunc(plan.Shows, func(a, b ShowChanges) int {
		return cmp.Or(compareTitles(a.Title, b.Title), cmp.Compare(a.TVDBID, b.TVDBID))
	})
	slices.SortStableFunc(plan.Skipped, func(a, b Skipped) int { return compareTitles(a.Title, b.Title) })
	return plan
}

// hasOtherToChange says whether what is Watched on a Source could change another.
func hasOtherToChange(pool []Source, source int) bool {
	return pool[source].CanCopyFrom && (slices.ContainsFunc(pool[:source], Source.canCopyTo) || slices.ContainsFunc(pool[source+1:], Source.canCopyTo))
}

func (s Source) canCopyTo() bool { return s.CanCopyTo }

func (p *pooledShow) describe(i *item) ItemDetails {
	out := ItemDetails{ExternalIDs: i.holds[0].ids, ShownPlayedAt: i.shownPlayedAt}
	for _, other := range p.sharingFile[i] {
		if other != i {
			out.SharesFileWith = append(out.SharesFileWith, other.id)
		}
	}
	for _, e := range i.holds {
		out.LastPlayedAt = media.Later(out.LastPlayedAt, e.lastPlayedAt)
	}
	return out
}

func compareTitles(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }

func (s Show) hasWatched() bool {
	return slices.ContainsFunc(s.Seasons, func(season media.Season) bool {
		return slices.ContainsFunc(season.Episodes, func(e media.Episode) bool { return e.Watched })
	})
}

// item is what a server marks as played at once.
type item struct {
	source int
	id     string
	files  []string
	// addedAt is nil when the server gave none.
	addedAt *time.Time
	played  bool
	// shownPlayedAt is the date the server gave, even of a False Play.
	shownPlayedAt *time.Time
	// mirrored means a Mirror or a Restore played it.
	mirrored bool
	// playNoticedAt is when a run first read its play, and isPlayNew means that is this one. It is nil for a play that isn't known to have been made since.
	playNoticedAt *time.Time
	isPlayNew     bool
	holds         []*heldEpisode
}

func (i *item) ref() EpisodeRef {
	first, last := i.holds[0], i.holds[len(i.holds)-1]
	out := EpisodeRef{Season: first.at.season, Title: first.title}
	if !first.unnumbered {
		out.Number = &first.at.number
	}
	if last != first {
		out.LastNumber = &last.at.number
	}
	return out
}

// Compare orders by place in the Show, with what has no number first.
func (r EpisodeRef) Compare(other EpisodeRef) int {
	return cmp.Or(
		cmp.Compare(r.Season, other.Season),
		compareNumbers(r.Number, other.Number),
		compareNumbers(r.LastNumber, other.LastNumber),
	)
}

func compareNumbers(a, b *int) int {
	const none = -1
	valueOf := func(n *int) int {
		if n == nil {
			return none
		}
		return *n
	}
	return cmp.Compare(valueOf(a), valueOf(b))
}

type itemKey struct {
	source int
	id     string
}

type pooledShow struct {
	tvdbID   int64
	title    string
	items    []*item
	byKey    map[itemKey]*item
	matcher  matcher
	proposed map[*item]bool
	// inferred are Watched only because they are the same as others that are.
	inferred []*heldEpisode
	report   Report
	// sharingFile has the items linked by the files they are in, including the item itself.
	sharingFile map[*item][]*item
	restored    []RestoredPlay
	unwatching
}

func newPooledShow(tvdbID int64) *pooledShow {
	return &pooledShow{tvdbID: tvdbID, byKey: map[itemKey]*item{}, proposed: map[*item]bool{}}
}

func (p *pooledShow) add(source int, s Show) {
	p.title = cmp.Or(p.title, s.Title)
	for _, season := range s.Seasons {
		for _, e := range season.Episodes {
			for _, held := range e.Copies {
				p.itemOf(source, held).hold(heldEpisode{
					source: source, at: position{season.Number, e.Number}, unnumbered: e.Unnumbered, title: e.Title, ids: held.ExternalIDs, files: filesAt(held.Files), watched: held.Watched, lastPlayedAt: held.LastWatchedAt,
				})
			}
		}
	}
}

func (p *pooledShow) itemOf(source int, held media.Copy) *item {
	key := itemKey{source, held.ItemID}
	if p.byKey[key] == nil {
		p.byKey[key] = &item{source: source, id: held.ItemID, files: held.Files, addedAt: held.AddedAt, played: held.Watched, shownPlayedAt: held.ShownWatchedAt(), mirrored: held.Mirrored}
		p.items = append(p.items, p.byKey[key])
	}
	return p.byKey[key]
}

// An item in two chosen Libraries is read twice.
func (i *item) hold(e heldEpisode) {
	if !slices.ContainsFunc(i.holds, func(h *heldEpisode) bool { return h.at == e.at && h.unnumbered == e.unnumbered }) {
		i.holds = append(i.holds, &e)
	}
}

func (p *pooledShow) episodes() []*heldEpisode {
	var out []*heldEpisode
	for _, i := range p.items {
		out = append(out, i.holds...)
	}
	return out
}

func (p *pooledShow) compare(pool []Source) ([]SourceChanges, []Skipped) {
	p.matcher = newMatcher(p.episodes(), len(pool))
	p.reportNumbering(pool)
	played := p.leaveOutPlaysOn(pool)
	p.sharingFile = groupByFile(p.items, pool)
	p.startUnwatching(pool)
	p.leaveOutOutstanding(pool)
	played = append(played, p.stopCounting()...)
	p.settleUnwatches(pool)
	played = append(played, p.stopCounting()...)
	p.proposeOutstanding(pool)
	outdated := slices.DeleteFunc(slices.Clone(p.items), func(i *item) bool { return pool[i.source].Unavailable || p.held[i] || p.isUpToDate(i) })
	// An Episode about to be marked can link servers that share no provider with each other.
	for {
		var found []*item
		for _, i := range outdated {
			if !p.proposed[i] && p.judge(i) == (verdict{isWatched: true}) {
				found = append(found, i)
			}
		}
		var same []*heldEpisode
		for _, e := range played {
			if !e.watched && !p.held[p.holding[e]] && p.matcher.judge(e).isWatched {
				same = append(same, e)
			}
		}
		if len(found) == 0 && len(same) == 0 {
			break
		}
		for _, i := range found {
			p.proposed[i] = true
			same = append(same, i.holds...)
		}
		for _, e := range same {
			e.watched = true
		}
		p.inferred = append(p.inferred, same...)
	}
	p.spreadDates()
	var changes []SourceChanges
	var skipped []Skipped
	for source := range pool {
		if !pool[source].CanCopyTo {
			continue
		}
		var here []EpisodeChange
		var skippedHere []Skipped
		for _, i := range outdated {
			if i.source != source {
				continue
			}
			p.reportWholeFile(pool, i)
			switch {
			case p.proposed[i]:
				before := len(here)
				if here = p.withChange(here, i); len(here) > before {
					p.reportMatched(pool, i)
					p.reportNothingRemembered(pool, i)
				}
			default:
				if reason := p.judge(i).doubt; reason != "" {
					var isNew bool
					if skippedHere, isNew = withSkipped(skippedHere, i.ref(), reason); isNew {
						p.reportSkipped(pool, i, reason)
					}
				}
			}
		}
		skippedHere = p.withSkippedUnwatches(pool, source, skippedHere)
		p.numberSharedFiles(source, here)
		here = append(here, p.unwatchesOn(source)...)
		if len(here) > 0 {
			slices.SortStableFunc(here, func(a, b EpisodeChange) int { return a.Compare(b.EpisodeRef) })
			changes = append(changes, SourceChanges{MediaSource: pool[source].MediaSource, Episodes: here})
		}
		for _, s := range skippedHere {
			slices.SortStableFunc(s.Episodes, EpisodeRef.Compare)
			s.Title, s.MediaSource = p.title, pool[source].MediaSource
			skipped = append(skipped, s)
		}
	}
	return changes, skipped
}

// leaveOutPlaysOn returns what was played on servers that can't be copied from. It no longer counts as Watched, but can still link the others.
func (p *pooledShow) leaveOutPlaysOn(pool []Source) []*heldEpisode {
	var out []*heldEpisode
	for _, e := range p.episodes() {
		if pool[e.source].CanCopyFrom {
			continue
		}
		if e.played {
			out = append(out, e)
		}
		e.watched, e.counts, e.lastPlayedAt = false, false, nil
	}
	return out
}

// spreadDates repeats because servers can be linked only through another one that is inferred too.
func (p *pooledShow) spreadDates() {
	for changed := true; changed; {
		changed = false
		for _, e := range p.inferred {
			if latest := p.matcher.lastPlayedAt(e); latest != e.lastPlayedAt {
				e.lastPlayedAt, changed = latest, true
			}
		}
	}
}

func (p *pooledShow) isUpToDate(i *item) bool {
	return i.played || !slices.ContainsFunc(i.holds, func(e *heldEpisode) bool { return !p.matcher.isPlayedOnItsServer(e) })
}

// judge says whether every Episode in the item, or in a file it shares with other items, is Watched in the pool.
func (p *pooledShow) judge(i *item) verdict {
	out := verdict{isWatched: true}
	for _, other := range p.sharingFile[i] {
		isShared := other != i
		if isShared && p.held[other] {
			if out.isWatched {
				out = verdict{doubt: reasonSharedFileUnwatched}
			}
			continue
		}
		if isShared && p.isUpToDate(other) {
			// Marked by a Mirror while this one stayed unplayed, so the server marks them apart.
			if !other.mirrored && out.isWatched {
				out = verdict{doubt: reasonSharedFilePlayed}
			}
			continue
		}
		for _, e := range other.holds {
			v := p.matcher.judge(e)
			switch {
			case v.isWatched:
				continue
			case v.doubt == "":
				return verdict{}
			case isShared:
				v.doubt = reasonSharedFile
			}
			if out.isWatched || !isShared {
				out = v
			}
		}
	}
	return out
}

func groupByFile(items []*item, pool []Source) map[*item][]*item {
	type fileOnServer struct {
		source int
		path   string
	}
	groups := map[*item][]*item{}
	firstIn := map[fileOnServer]*item{}
	for _, i := range items {
		groups[i] = []*item{i}
		if pool[i.source].ListsFilesWhole {
			continue
		}
		for _, path := range i.files {
			file := fileOnServer{i.source, path}
			if firstIn[file] == nil {
				firstIn[file] = i
			}
			linked := groups[firstIn[file]]
			if slices.Contains(linked, i) {
				continue
			}
			merged := slices.Concat(linked, groups[i])
			for _, member := range merged {
				groups[member] = merged
			}
		}
	}
	return groups
}

func (p *pooledShow) numberSharedFiles(source int, changes []EpisodeChange) {
	changeOf := map[string]int{}
	for n, c := range changes {
		for _, id := range c.ItemIDs {
			changeOf[id] = n
		}
	}
	last := 0
	for n := range changes {
		if changes[n].SharedFile != 0 {
			continue
		}
		linked := []int{n}
		for next := 0; next < len(linked); next++ {
			for _, id := range changes[linked[next]].ItemIDs {
				for _, other := range p.sharingFile[p.byKey[itemKey{source, id}]] {
					if at, isChange := changeOf[other.id]; isChange && !slices.Contains(linked, at) {
						linked = append(linked, at)
					}
				}
			}
		}
		if len(linked) == 1 {
			continue
		}
		last++
		for _, at := range linked {
			changes[at].SharedFile = last
		}
	}
}

func (p *pooledShow) withChange(changes []EpisodeChange, i *item) []EpisodeChange {
	ref := i.ref()
	for n := range changes {
		first := p.byKey[itemKey{i.source, changes[n].ItemIDs[0]}]
		if changes[n].Compare(ref) == 0 && p.matcher.isMatch(first.holds[0], i.holds[0]) {
			changes[n].ItemIDs = append(changes[n].ItemIDs, i.id)
			changes[n].Details[i.id] = p.describe(i)
			return changes
		}
	}
	return append(changes, EpisodeChange{EpisodeRef: ref, MarkAs: MarkAsWatched, ItemIDs: []string{i.id}, Details: map[string]ItemDetails{i.id: p.describe(i)}})
}

func withSkipped(skipped []Skipped, ref EpisodeRef, reason string) (out []Skipped, isNew bool) {
	at := slices.IndexFunc(skipped, func(s Skipped) bool { return s.Reason == reason })
	if at < 0 {
		return append(skipped, Skipped{Reason: reason, Episodes: []EpisodeRef{ref}}), true
	}
	if slices.ContainsFunc(skipped[at].Episodes, func(e EpisodeRef) bool { return e.Compare(ref) == 0 && e.Title == ref.Title }) {
		return skipped, false
	}
	skipped[at].Episodes = append(skipped[at].Episodes, ref)
	return skipped, true
}
