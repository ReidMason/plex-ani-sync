package restore_test

import (
	"strconv"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
)

const (
	noShow     = "no show with the same TVDB ID"
	notThere   = "The server doesn't have it"
	noTVDB     = "No TVDB ID found"
	numbering  = "number this show differently"
	special    = "Specials are only matched by ID"
	disagree   = "IDs disagree"
	ambiguous  = "more than one episode"
	heldWith   = "together with other episodes"
	reusedItem = "an ID that belonged to another episode"
)

func matching(isSameServer bool, servers ...backup.MediaSource) restore.Matching {
	out := restore.Matching{IsSameServer: isSameServer, ShowIDs: restore.ShowIDs{}}
	for _, s := range servers {
		for _, library := range s.Libraries {
			for _, show := range library.Shows {
				if show.ExternalIDs == nil {
					out.ShowIDs[backup.ExternalIDs{}] = restore.ShowID{MissingReason: noTVDB}
					continue
				}
				id, _ := strconv.ParseInt(show.ExternalIDs.TVDB, 10, 64)
				out.ShowIDs[*show.ExternalIDs] = restore.ShowID{TVDB: id}
			}
		}
	}
	return out
}

type comparison struct {
	saved, now                    []string
	additions, removals, unplaced []string
}

func (c comparison) assert(t *testing.T, isSameServer bool) {
	t.Helper()
	saved, now := server(show("Frieren", "77", c.saved...)), server(show("Frieren", "77", c.now...))
	assertPlan(t, restore.CompareMediaSources(saved, now, matching(isSameServer, saved, now)), c.additions, c.removals, c.unplaced)
}

func TestEpisodesOnAnotherServerAreMatchedByMirrorsRulesAndNeverByItemID(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"by ID at another number": {
			saved: []string{"1 1x13 watched tvdb=13"}, now: []string{"a 2x1 tvdb=13"}, additions: []string{"a Frieren 2x1"},
		},
		"by number": {
			saved: []string{"1 1x1 watched", "2 1x2"}, now: []string{"a 1x1", "b 1x2 watched"}, additions: []string{"a Frieren 1x1"}, removals: []string{"b Frieren 1x2"},
		},
		"item IDs that are equal say nothing": {
			saved: []string{"1 1x1 watched tvdb=1", "2 1x2 tvdb=2"}, now: []string{"2 1x1 tvdb=1", "1 1x2 watched tvdb=2"},
			additions: []string{"2 Frieren 1x1"}, removals: []string{"1 Frieren 1x2"},
		},
		"an equal item ID for an Episode that isn't there": {
			saved: []string{"1 1x1 watched tvdb=1"}, now: []string{"1 1x2 tvdb=2"}, unplaced: []string{"Frieren 1x1|" + notThere},
		},
		"already as in the Backup": {
			saved: []string{"1 1x1 watched", "2 1x2"}, now: []string{"a 1x1 watched", "b 1x2"},
		},
		"not in the Backup": {
			saved: []string{"1 1x1"}, now: []string{"a 1x1", "b 1x2 watched"},
		},
		"servers that number the Show differently": {
			saved: []string{"1 1x13 tvdb=13", "2 1x2 watched"}, now: []string{"a 2x1 tvdb=13", "b 1x2"}, unplaced: []string{"Frieren 1x2|" + numbering},
		},
		"specials without an ID": {
			saved: []string{"1 0x1 watched"}, now: []string{"a 0x1"}, unplaced: []string{"Frieren 0x1|" + special},
		},
		"IDs that disagree": {
			saved: []string{"1 1x1 watched tvdb=1"}, now: []string{"a 1x1 tvdb=2"}, unplaced: []string{"Frieren 1x1|" + disagree},
		},
		"a doubtful one that is watched is not unwatched": {
			saved: []string{"1 1x1 tvdb=1 tmdb=1"}, now: []string{"a 1x2 watched tvdb=1 tmdb=2"}, unplaced: []string{"Frieren 1x1|" + disagree},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, false)
		})
	}
}

func TestAnItemHoldingSeveralEpisodesElsewhereNeedsThemAllTheSameInTheBackup(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"all watched":   {saved: []string{"1 1x5 watched", "2 1x6 watched"}, now: []string{"a 1x5-6"}, additions: []string{"a Frieren 1x5-6"}},
		"none watched":  {saved: []string{"1 1x5", "2 1x6"}, now: []string{"a 1x5-6 watched"}, removals: []string{"a Frieren 1x5-6"}},
		"one watched":   {saved: []string{"1 1x5 watched", "2 1x6"}, now: []string{"a 1x5-6"}, unplaced: []string{"Frieren 1x5|" + heldWith}},
		"one unwatched": {saved: []string{"1 1x5 watched", "2 1x6"}, now: []string{"a 1x5-6 watched"}, unplaced: []string{"Frieren 1x6|" + heldWith}},
		"one missing":   {saved: []string{"1 1x5 watched"}, now: []string{"a 1x5-6"}, unplaced: []string{"Frieren 1x5|" + heldWith}},
		"one missing, which must not be unwatched": {saved: []string{"1 1x5"}, now: []string{"a 1x5-6 watched"}, unplaced: []string{"Frieren 1x5|" + heldWith}},
		"apart there": {saved: []string{"1 1x5-6 watched"}, now: []string{"a 1x5", "b 1x6"}, additions: []string{"a Frieren 1x5", "b Frieren 1x6"}},
		"apart there, with one missing": {
			saved: []string{"1 1x5-6 watched"}, now: []string{"a 1x5"}, additions: []string{"a Frieren 1x5"}, unplaced: []string{"Frieren 1x6|" + notThere},
		},
		"also there on its own": {saved: []string{"1 1x5 watched", "2 1x6"}, now: []string{"a 1x5-6", "b 1x5"}, additions: []string{"b Frieren 1x5"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, false)
		})
	}
}

func TestSeveralMatchesOnlyCountWhenTheyAreCopiesOfOneEpisode(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"copies in the Backup, one watched":    {saved: []string{"1 1x1 watched", "2 1x1"}, now: []string{"a 1x1"}, additions: []string{"a Frieren 1x1"}},
		"copies in the Backup keep it watched": {saved: []string{"1 1x1 watched", "2 1x1"}, now: []string{"a 1x1 watched"}},
		"copies there":                         {saved: []string{"1 1x1 watched"}, now: []string{"a 1x1", "b 1x1"}, additions: []string{"a Frieren 1x1", "b Frieren 1x1"}},
		"a copy there is watched already":      {saved: []string{"1 1x1 watched"}, now: []string{"a 1x1", "b 1x1 watched"}},
		"two Episodes in the Backup for one there": {
			saved: []string{"1 1x1 watched tvdb=1", "2 1x2 tvdb=1"}, now: []string{"a 1x1 tvdb=1"},
			unplaced: []string{"Frieren 1x1|" + ambiguous, "Frieren 1x2|" + ambiguous},
		},
		"two Episodes in the Backup for a watched one there": {
			saved: []string{"1 1x1 tvdb=1", "2 1x2 tvdb=1"}, now: []string{"a 1x1 watched tvdb=1"},
			unplaced: []string{"Frieren 1x1|" + ambiguous, "Frieren 1x2|" + ambiguous},
		},
		"one Episode in the Backup for two there": {
			saved: []string{"1 1x1 watched tvdb=1"}, now: []string{"a 1x1 tvdb=1", "b 1x2 tvdb=1"}, unplaced: []string{"Frieren 1x1|" + ambiguous},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, false)
		})
	}
}

func TestEpisodesOnAnotherServerAreMatchedByTheirFile(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"numbered differently without an ID": {
			saved: []string{"1 1x13 watched file=/tv/S2/f.mkv", "2 1x14 file=/tv/S2/g.mkv"}, now: []string{"a 2x1 file=/data/S2/f.mkv", "b 2x2 watched file=/data/S2/g.mkv"},
			additions: []string{"a Frieren 2x1"}, removals: []string{"b Frieren 2x2"},
		},
		"specials without an ID": {
			saved: []string{"1 0x1 watched file=/tv/S0/f.mkv"}, now: []string{"a 0x3 file=/tv/S0/f.mkv"}, additions: []string{"a Frieren 0x3"},
		},
		"IDs that disagree": {
			saved: []string{"1 1x1 watched tvdb=1 file=/tv/S1/f.mkv"}, now: []string{"a 1x1 tvdb=2 file=/tv/S1/f.mkv"}, additions: []string{"a Frieren 1x1"},
		},
		"an ID of an Episode in another file": {
			saved:     []string{"1 1x1 watched tvdb=2 file=/tv/S1/f.mkv", "2 1x2 file=/tv/S1/g.mkv"},
			now:       []string{"a 1x1 tvdb=1 file=/tv/S1/f.mkv", "b 1x2 watched tvdb=2 file=/tv/S1/g.mkv"},
			additions: []string{"a Frieren 1x1"}, removals: []string{"b Frieren 1x2"},
		},
		"a Backup without paths": {
			saved: []string{"1 1x1 watched", "2 0x1 watched"}, now: []string{"a 1x1 file=/tv/S1/f.mkv", "b 0x1 file=/tv/S0/f.mkv"},
			additions: []string{"a Frieren 1x1"}, unplaced: []string{"Frieren 0x1|" + special},
		},
		"a name that fits two files": {
			saved: []string{"1 0x1 watched file=/tv/S0/f.mkv"}, now: []string{"a 0x1 file=/tv/S0/f.mkv", "b 0x2 file=/4k/S0/f.mkv"}, unplaced: []string{"Frieren 0x1|" + special},
		},
		"versions that are different Episodes there": {
			saved: []string{"1 0x1 watched file=/tv/S0/f.mkv file=/tv/S0/g.mkv"}, now: []string{"a 0x1 file=/tv/S0/f.mkv", "b 0x2 file=/tv/S0/g.mkv"},
			unplaced: []string{"Frieren 0x1|" + special},
		},
		"an Episode is not unwatched when a copy of it in the Backup was watched": {
			saved: []string{"1 1x13 watched file=/tv/S2/f.mkv", "2 1x13 file=/tv/S2/g.mkv"}, now: []string{"a 2x1 watched file=/tv/S2/f.mkv", "b 2x1 watched file=/tv/S2/g.mkv"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, false)
		})
	}
}

func TestAFileHoldingSeveralEpisodesIsRestoredAsAWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"to one item that only knows the first": {
			saved: []string{"1 1x5 watched tvdb=5 file=/tv/S1/f.mkv", "2 1x6 watched tvdb=6 file=/tv/S1/f.mkv"}, now: []string{"a 2x1 tvdb=5 file=/data/S1/f.mkv"},
			additions: []string{"a Frieren 2x1"},
		},
		"to one item, with only one watched": {
			saved: []string{"1 1x5 watched tvdb=5 file=/tv/S1/f.mkv", "2 1x6 tvdb=6 file=/tv/S1/f.mkv"}, now: []string{"a 1x5 tvdb=5 file=/tv/S1/f.mkv"},
			unplaced: []string{"Frieren 1x5|" + heldWith},
		},
		"to one watched item, with only one watched": {
			saved: []string{"1 1x5 watched tvdb=5 file=/tv/S1/f.mkv", "2 1x6 tvdb=6 file=/tv/S1/f.mkv"}, now: []string{"a 1x5 watched tvdb=5 file=/tv/S1/f.mkv"},
			unplaced: []string{"Frieren 1x6|" + heldWith},
		},
		"to one watched item, with neither watched": {
			saved: []string{"1 1x5 file=/tv/S1/f.mkv", "2 1x6 file=/tv/S1/f.mkv"}, now: []string{"a 2x1-2 watched file=/tv/S1/f.mkv"}, removals: []string{"a Frieren 2x1-2"},
		},
		"to each episode": {
			saved: []string{"1 2x1 watched file=/tv/S1/f.mkv"}, now: []string{"a 1x5 tvdb=5 file=/tv/S1/f.mkv", "b 1x6 tvdb=6 file=/tv/S1/f.mkv"},
			additions: []string{"a Frieren 1x5", "b Frieren 1x6"},
		},
		"to each episode, with one watched since": {
			saved: []string{"1 1x5 file=/tv/S1/f.mkv"}, now: []string{"a 1x5 file=/tv/S1/f.mkv", "b 1x6 watched file=/tv/S1/f.mkv"}, removals: []string{"b Frieren 1x6"},
		},
		"to each episode, numbered so that only one looks the same": {
			saved: []string{"1 1x6 file=/tv/S1/f.mkv"}, now: []string{"a 1x5 file=/tv/S1/f.mkv", "b 1x6 file=/tv/S1/f.mkv", "c 1x7 watched file=/tv/S1/g.mkv"},
		},
		"each on its own where both servers list them alike": {
			saved: []string{"1 1x5 watched file=/tv/S1/f.mkv", "2 1x6 file=/tv/S1/f.mkv"}, now: []string{"a 1x5 file=/tv/S1/f.mkv", "b 1x6 watched file=/tv/S1/f.mkv"},
			additions: []string{"a Frieren 1x5"}, removals: []string{"b Frieren 1x6"},
		},
		"with one of several watched where they are numbered differently": {
			saved: []string{"1 1x5 watched file=/tv/S1/f.mkv", "2 1x6 file=/tv/S1/f.mkv"}, now: []string{"a 2x1 file=/tv/S1/f.mkv", "b 2x2 file=/tv/S1/f.mkv"},
			unplaced: []string{"Frieren 1x5|" + heldWith},
		},
		"an item that can have been played in a version of its own only says what its ID does": {
			saved: []string{"1 1x5 watched tvdb=5 file=/tv/S1/f.mkv file=/tv/S1/g.mkv"}, now: []string{"a 1x5 tvdb=5 file=/tv/S1/f.mkv", "b 1x6 tvdb=6 file=/tv/S1/f.mkv"},
			additions: []string{"a Frieren 1x5"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, false)
		})
	}
}

func TestAFileAddedAgainToTheSameServerIsRestoredAsAWhole(t *testing.T) {
	t.Parallel()
	comparison{
		saved: []string{"1 1x5-6 watched file=/tv/S1/f.mkv", "2 1x7 file=/tv/S1/g.mkv"}, now: []string{"9 2x1 file=/tv/S1/f.mkv", "2 1x7 file=/tv/S1/g.mkv"}, additions: []string{"9 Frieren 2x1"},
	}.assert(t, true)
}

func TestAnItemAddedAgainToTheSameServerIsFoundByItsFile(t *testing.T) {
	t.Parallel()
	comparison{
		saved: []string{"1 0x1 watched file=/tv/S0/f.mkv"}, now: []string{"9 0x4 file=/tv/S0/f.mkv"}, additions: []string{"9 Frieren 0x4"},
	}.assert(t, true)
}

func TestShowsOnAnotherServerAreMatchedByTVDBIDAlone(t *testing.T) {
	t.Parallel()
	saved := server(show("Frieren", "77", "1 1x1 watched"), show("Bleach", "5", "2 1x1 watched"), show("Lost", "", "3 1x1 watched"), show("Frieren", "77", "4 2x1 watched"))
	now := server(show("Sousou no Frieren", "77", "a 1x1", "b 2x1"), show("Bleach", "6", "c 1x1"), show("Lost", "", "d 1x1"))

	plan := restore.CompareMediaSources(saved, now, matching(false, saved, now))

	assertPlan(t, plan, []string{"a Sousou no Frieren 1x1", "b Sousou no Frieren 2x1"}, nil, []string{"Bleach 1x1|" + noShow, "Lost 1x1|" + noTVDB})
}

func TestAMatchedEpisodeTakesTheLatestKnownDateInTheBackup(t *testing.T) {
	t.Parallel()
	saved := server(show("Frieren", "77", "1 1x1 watched day=3", "2 1x1 watched day=9", "3 1x1 watched", "4 1x2 watched day=20"))
	now := server(show("Frieren", "77", "a 1x1", "b 1x2"))

	plan := restore.CompareMediaSources(saved, now, matching(false, saved, now))

	assertPlan(t, plan, []string{"a Frieren 1x1", "b Frieren 1x2"}, nil, nil)
	for i, day := range []int{9, 20} {
		if got := plan.Additions[0].Episodes[i].LastPlayedAt; got == nil || !got.Equal(dayOne.AddDate(0, 0, day)) {
			t.Errorf("episode %d last played %v, want day %d", i+1, got, day)
		}
	}
}

func TestAnItemThatHasGoneFromTheSameServerIsMatchedWithOneThatWasNotInTheBackup(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]comparison{
		"added again": {
			saved: []string{"1 1x1 watched", "2 1x2 watched"}, now: []string{"2 1x2", "9 1x1"}, additions: []string{"9 Frieren 1x1", "2 Frieren 1x2"},
		},
		"watched since it was added again": {saved: []string{"1 1x1"}, now: []string{"9 1x1 watched"}, removals: []string{"9 Frieren 1x1"}},
		"a copy added since is left alone": {saved: []string{"1 1x1"}, now: []string{"1 1x1", "9 1x1 watched"}},
		"only a copy in the Backup is left": {
			saved: []string{"1 1x1 watched", "2 1x1"}, now: []string{"2 1x1"}, unplaced: []string{"Frieren 1x1|" + gone},
		},
		"now under an ID another Episode had": {
			saved: []string{"1 1x1 watched tvdb=1", "2 1x2 tvdb=2"}, now: []string{"2 1x1 tvdb=1"},
			unplaced: []string{"Frieren 1x2|" + another, "Frieren 1x1|" + reusedItem},
		},
		"in doubt": {saved: []string{"1 0x1 watched"}, now: []string{"9 0x1"}, unplaced: []string{"Frieren 0x1|" + special}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.assert(t, true)
		})
	}
}
