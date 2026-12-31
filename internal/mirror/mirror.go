// Package mirror works out which Episodes to mark as played so that every Media Source in a pool agrees on what is Watched.
package mirror

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

type MediaSource struct {
	ID   int64  `json:"id"`
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

// Source is a Media Source in the pool with the Shows read from its Anime Libraries.
type Source struct {
	MediaSource MediaSource
	Shows       []Show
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

// EpisodeChange is one or more copies to mark as played. No item is in two changes.
type EpisodeChange struct {
	EpisodeRef
	// ItemIDs are the server's own IDs.
	ItemIDs []string `json:"itemIds"`
}

// Skipped has no Episodes when the whole Show was skipped.
type Skipped struct {
	Title       string       `json:"title"`
	MediaSource MediaSource  `json:"mediaSource"`
	Reason      string       `json:"reason"`
	Episodes    []EpisodeRef `json:"episodes"`
}

// NewPlan proposes each Episode Watched on any Source for the others that have it unplayed.
func NewPlan(pool []Source) Plan {
	plan := Plan{Shows: []ShowChanges{}, Skipped: []Skipped{}}
	shows := map[int64]*pooledShow{}
	var inOrder []*pooledShow
	for i, source := range pool {
		for _, s := range source.Shows {
			if s.TVDBID <= 0 {
				if s.hasWatched() {
					plan.Skipped = append(plan.Skipped, Skipped{Title: s.Title, MediaSource: source.MediaSource, Reason: s.NoTVDBIDReason, Episodes: []EpisodeRef{}})
				}
				continue
			}
			if shows[s.TVDBID] == nil {
				shows[s.TVDBID] = newPooledShow(s.TVDBID)
				inOrder = append(inOrder, shows[s.TVDBID])
			}
			shows[s.TVDBID].add(i, s)
		}
	}
	for _, s := range inOrder {
		changes, skipped := s.compare(pool)
		if len(changes) > 0 {
			plan.Shows = append(plan.Shows, ShowChanges{TVDBID: s.tvdbID, Title: s.title, MediaSources: changes})
		}
		plan.Skipped = append(plan.Skipped, skipped...)
	}
	slices.SortFunc(plan.Shows, func(a, b ShowChanges) int {
		return cmp.Or(compareTitles(a.Title, b.Title), cmp.Compare(a.TVDBID, b.TVDBID))
	})
	slices.SortStableFunc(plan.Skipped, func(a, b Skipped) int { return compareTitles(a.Title, b.Title) })
	return plan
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
	played bool
	holds  []*heldEpisode
}

func (i *item) sharesFileWith(other *item) bool {
	return slices.ContainsFunc(i.files, func(file string) bool { return slices.Contains(other.files, file) })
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

func (r EpisodeRef) compare(other EpisodeRef) int {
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
	tvdbID  int64
	title   string
	items   []*item
	byKey   map[itemKey]*item
	matcher matcher
}

func newPooledShow(tvdbID int64) *pooledShow {
	return &pooledShow{tvdbID: tvdbID, byKey: map[itemKey]*item{}}
}

func (p *pooledShow) add(source int, s Show) {
	p.title = cmp.Or(p.title, s.Title)
	for _, season := range s.Seasons {
		for _, e := range season.Episodes {
			for _, held := range e.Copies {
				p.itemOf(source, held).hold(heldEpisode{
					source: source, at: position{season.Number, e.Number}, unnumbered: e.Unnumbered, title: e.Title, ids: held.ExternalIDs, watched: held.Watched,
				})
			}
		}
	}
}

func (p *pooledShow) itemOf(source int, held media.Copy) *item {
	key := itemKey{source, held.ItemID}
	if p.byKey[key] == nil {
		p.byKey[key] = &item{source: source, id: held.ItemID, files: held.Files, played: held.Watched}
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

func (p *pooledShow) compare(pool []Source) ([]SourceChanges, []Skipped) {
	var episodes []*heldEpisode
	for _, i := range p.items {
		episodes = append(episodes, i.holds...)
	}
	p.matcher = newMatcher(episodes, len(pool))
	outdated := slices.DeleteFunc(slices.Clone(p.items), p.isUpToDate)
	proposed := map[*item]bool{}
	// An Episode about to be marked can link servers that share no provider with each other.
	for {
		var found []*item
		for _, i := range outdated {
			if !proposed[i] && p.judge(i) == (verdict{isWatched: true}) {
				found = append(found, i)
			}
		}
		if len(found) == 0 {
			break
		}
		for _, i := range found {
			proposed[i] = true
			for _, e := range i.holds {
				e.watched = true
			}
		}
	}
	var changes []SourceChanges
	var skipped []Skipped
	for source := range pool {
		var here []EpisodeChange
		var skippedHere []Skipped
		for _, i := range outdated {
			switch {
			case i.source != source:
			case proposed[i]:
				here = p.withChange(here, i)
			default:
				if reason := p.judge(i).doubt; reason != "" {
					skippedHere = withSkipped(skippedHere, i.ref(), reason)
				}
			}
		}
		if len(here) > 0 {
			slices.SortStableFunc(here, func(a, b EpisodeChange) int { return a.compare(b.EpisodeRef) })
			changes = append(changes, SourceChanges{MediaSource: pool[source].MediaSource, Episodes: here})
		}
		for _, s := range skippedHere {
			slices.SortStableFunc(s.Episodes, EpisodeRef.compare)
			s.Title, s.MediaSource = p.title, pool[source].MediaSource
			skipped = append(skipped, s)
		}
	}
	return changes, skipped
}

func (p *pooledShow) isUpToDate(i *item) bool {
	return i.played || !slices.ContainsFunc(i.holds, func(e *heldEpisode) bool { return !p.matcher.isPlayedOnItsServer(e) })
}

// judge says whether every Episode in the item, or in a file it shares with other items, is Watched in the pool.
func (p *pooledShow) judge(i *item) verdict {
	out := verdict{isWatched: true}
	for _, other := range p.items {
		isShared := other != i && other.source == i.source && other.sharesFileWith(i)
		if other != i && !isShared {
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

func (p *pooledShow) withChange(changes []EpisodeChange, i *item) []EpisodeChange {
	ref := i.ref()
	for n := range changes {
		first := p.byKey[itemKey{i.source, changes[n].ItemIDs[0]}]
		if changes[n].compare(ref) == 0 && p.matcher.isMatch(first.holds[0], i.holds[0]) {
			changes[n].ItemIDs = append(changes[n].ItemIDs, i.id)
			return changes
		}
	}
	return append(changes, EpisodeChange{EpisodeRef: ref, ItemIDs: []string{i.id}})
}

func withSkipped(skipped []Skipped, ref EpisodeRef, reason string) []Skipped {
	at := slices.IndexFunc(skipped, func(s Skipped) bool { return s.Reason == reason })
	if at < 0 {
		return append(skipped, Skipped{Reason: reason, Episodes: []EpisodeRef{ref}})
	}
	if !slices.ContainsFunc(skipped[at].Episodes, func(e EpisodeRef) bool { return e.compare(ref) == 0 && e.Title == ref.Title }) {
		skipped[at].Episodes = append(skipped[at].Episodes, ref)
	}
	return skipped
}
