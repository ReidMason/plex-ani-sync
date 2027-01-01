package mirror

import "slices"

// Method is what showed that two Episodes are the same.
type Method string

const (
	ByFile   Method = "file"
	ByID     Method = "id"
	ByNumber Method = "number"
)

// WithoutFile is how an Episode matched by file would have done by the other rules.
type WithoutFile string

const (
	idsMatchToo      WithoutFile = "the IDs match too"
	numberMatchesToo WithoutFile = "the number matches too"
	idsMatchAnother  WithoutFile = "the IDs match an episode in another file"
	idsDisagree      WithoutFile = "the IDs disagree"
	numbersDisagree  WithoutFile = "no ID in common and the numbers disagree"
	nothingToMatchBy WithoutFile = "no ID in common and no number to match by"
	noteNoPath                   = "no path returned"
	noteNoPathThere              = "no path returned by the other server"
	noteNoFolder                 = "no folder in its path"
	noteNotThere                 = "no such file on the other server"
	noteSeveralFit               = "more than one fits"
	noteHoldsSeveral             = "the file holds several episodes"
	noteIsThere                  = "the file is on the other server"
)

// IsOnlyByFile means the Episode would have been missed or mistaken without its file.
func (w WithoutFile) IsOnlyByFile() bool {
	return w != "" && w != idsMatchToo && w != numberMatchesToo
}

// Evidence is how an Episode was matched. WithoutFile is only set for one matched by file.
type Evidence struct {
	By          Method
	WithoutFile WithoutFile
}

// Report explains how Episodes were matched or why they weren't. It is for the log, so it never has a path or a file name.
type Report struct {
	Matched      []MatchedEpisode
	Skipped      []SkippedEpisode
	SkippedShows []SkippedShow
	NewStarts    []NewStart
	WholeFiles   []WholeFile
	Numberings   []Numbering
}

// ReportedEpisode is on the Media Source it would be marked on, which a Restore leaves out.
type ReportedEpisode struct {
	ShowTitle     string
	TVDBID        int64
	MediaSourceID int64
	EpisodeRef
}

type MatchedEpisode struct {
	ReportedEpisode
	Evidence
}

type SkippedEpisode struct {
	ReportedEpisode
	Reason string
	Files  []FileNote
}

// FileNote is why the file of an Episode didn't match it with one on another Media Source, which is 0 for the Backup of a Restore.
type FileNote struct {
	MediaSourceID int64
	Note          string
}

// WholeFile is an item that was compared as a whole, as its file holds several Episodes.
type WholeFile struct {
	ReportedEpisode
	// StoppedBy has the Episodes in the file that kept the item from being changed, if any did.
	StoppedBy []EpisodesOn
}

// EpisodesOn are as their Media Source lists them, which is 0 for the Backup of a Restore.
type EpisodesOn struct {
	MediaSourceID int64
	Episodes      []EpisodeRef
}

type SkippedShow struct {
	Title         string
	MediaSourceID int64
	Reason        string
}

func (r *Report) add(other Report) {
	r.Matched = append(r.Matched, other.Matched...)
	r.Skipped = append(r.Skipped, other.Skipped...)
	r.NewStarts = append(r.NewStarts, other.NewStarts...)
	r.WholeFiles = append(r.WholeFiles, other.WholeFiles...)
	r.Numberings = append(r.Numberings, other.Numberings...)
}

// reportWholeFile leaves out a file of which nothing is Watched.
func (p *pooledShow) reportWholeFile(pool []Source, i *item) {
	out := WholeFile{ReportedEpisode: p.reported(pool, i, i.ref())}
	isShared, isAnyWatched := false, p.proposed[i]
	for server := range pool {
		stopping := EpisodesOn{MediaSourceID: pool[server].MediaSource.ID}
		for _, l := range p.matcher.listings[i.holds[0]] {
			if l.server != server || !p.matcher.holdsSeveral(l.name, i.source, server) {
				continue
			}
			isShared = true
			for _, h := range l.holders {
				isAnyWatched = isAnyWatched || h.watched
				if !p.matcher.judgeAlone(h).isWatched {
					stopping.Episodes = append(stopping.Episodes, refOf(h))
				}
			}
		}
		for _, other := range p.sharingFile[i] {
			if other.source == server && other != i && p.isUpToDate(other) && !other.mirrored {
				stopping.Episodes = append(stopping.Episodes, other.ref())
			}
		}
		if len(stopping.Episodes) > 0 && !p.proposed[i] {
			out.StoppedBy = append(out.StoppedBy, stopping)
		}
	}
	if isShared && isAnyWatched {
		p.report.WholeFiles = append(p.report.WholeFiles, out)
	}
}

func (p *pooledShow) reportMatched(pool []Source, i *item) {
	for _, e := range i.holds {
		p.report.Matched = append(p.report.Matched, MatchedEpisode{ReportedEpisode: p.reported(pool, i, refOf(e)), Evidence: p.matcher.evidence(e)})
	}
}

func (p *pooledShow) reportSkipped(pool []Source, i *item, reason string) {
	skipped := SkippedEpisode{ReportedEpisode: p.reported(pool, i, i.ref()), Reason: reason}
	for other := range pool {
		if other != i.source && p.isHeldOn(other) {
			skipped.Files = append(skipped.Files, FileNote{MediaSourceID: pool[other].MediaSource.ID, Note: p.matcher.noteOn(other, i.holds[0])})
		}
	}
	p.report.Skipped = append(p.report.Skipped, skipped)
}

func (p *pooledShow) reported(pool []Source, i *item, ref EpisodeRef) ReportedEpisode {
	return ReportedEpisode{ShowTitle: p.title, TVDBID: p.tvdbID, MediaSourceID: pool[i.source].MediaSource.ID, EpisodeRef: ref}
}

func refOf(e *heldEpisode) EpisodeRef { return (&item{holds: []*heldEpisode{e}}).ref() }

// evidence prefers the surest of the Watched Episodes that e matches.
func (m matcher) evidence(e *heldEpisode) Evidence {
	var out Evidence
	for _, c := range m.candidates(e) {
		if !c.watched || !m.isMatch(e, c) {
			continue
		}
		switch {
		case m.compareFiles(e, c) == sameEpisode:
			if without := m.withoutFile(e, c); out.By != ByFile || out.WithoutFile.IsOnlyByFile() {
				out = Evidence{By: ByFile, WithoutFile: without}
			}
		case out.By == ByFile:
		case compareIDs(e, c) == sameEpisode:
			out.By = ByID
		case out.By == "":
			out.By = ByNumber
		}
	}
	for _, l := range m.otherListings(e) {
		if !l.isUnlike || !m.judgeListing(e, l).isWatched {
			continue
		}
		for _, h := range l.holders {
			if out.By != ByFile || out.WithoutFile.IsOnlyByFile() {
				out = Evidence{By: ByFile, WithoutFile: m.withoutFile(e, h)}
			}
		}
	}
	return out
}

func (m matcher) withoutFile(e, c *heldEpisode) WithoutFile {
	compared := compareIDs(e, c)
	switch {
	case compared == sameEpisode:
		return idsMatchToo
	case m.hasIDInAnotherFile(e, c.source), m.hasIDInAnotherFile(c, e.source):
		return idsMatchAnother
	case compared != nothingInCommon:
		return idsDisagree
	case !e.canMatchByNumber() || !c.canMatchByNumber():
		return nothingToMatchBy
	case e.at == c.at && m.isNumberedAlike(e.source, c.source):
		return numberMatchesToo
	}
	return numbersDisagree
}

func (m matcher) hasIDInAnotherFile(e *heldEpisode, server int) bool {
	return slices.ContainsFunc(e.externalIDs(), func(id externalID) bool {
		return slices.ContainsFunc(m.byID[id], func(c *heldEpisode) bool { return c.source == server && m.compareFiles(e, c) == anotherEpisode })
	})
}

// noteOn is why e's file doesn't say which Episode it is on the server.
func (m matcher) noteOn(server int, e *heldEpisode) string {
	isOn := func(holder *heldEpisode) bool { return holder.source == server }
	switch {
	case len(e.files) == 0:
		return noteNoPath
	case !slices.ContainsFunc(e.files, func(f file) bool { return f.name != "" }):
		return noteNoFolder
	case slices.ContainsFunc(m.sharing[e], isOn):
		return noteIsThere
	case slices.ContainsFunc(m.listings[e], func(l listing) bool { return l.server == server }):
		return noteHoldsSeveral
	case !m.hasPaths[server]:
		return noteNoPathThere
	}
	out := noteNotThere
	for _, f := range e.files {
		if _, isThere := m.pathOf[fileOn{server, f.name}]; !isThere {
			continue
		}
		if !m.ambiguous[fileOn{e.source, f.name}] && !m.ambiguous[fileOn{server, f.name}] && m.holdsSeveral(f.name, e.source, server) {
			return noteHoldsSeveral
		}
		out = noteSeveralFit
	}
	return out
}
