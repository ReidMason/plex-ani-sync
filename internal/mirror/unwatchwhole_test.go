package mirror_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	fileF, fileG, fileH = "/tv/Frieren/Season 1/f.mkv", "/tv/Frieren/Season 1/g.mkv", "/tv/Frieren/Season 1/h.mkv"

	notAll       = "not all of them were marked unwatched"
	untold       = "could not be matched"
	copyStill    = "still watched in another copy"
	mayHoldOther = "may hold other episodes"
)

// inWholeFiles is for a server that lists a file as one item.
func inWholeFiles(s mirror.Source) mirror.Source {
	s.ListsFilesWhole = true
	return s
}

// apart has Episodes 5 and 6 as items of one file.
func apart(server string, firstPlayed, secondPlayed bool) []media.Season {
	return []media.Season{episode(server+"5", "1x5 tvdb=5", firstPlayed, fileF), episode(server+"6", "1x6 tvdb=6", secondPlayed, fileF)}
}

func TestUnwatchingAFileHoldingSeveralEpisodes(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	listings := map[string][]string{
		"only the first": {"1x5"}, "both": {"1x5 tvdb=5", "1x6"}, "both, numbered differently": {"2x1", "2x2"}, "only the first, numbered differently": {"2x1"}, "the first ID": {"2x1 tvdb=5"}, "a special": {"0x3"},
	}
	for name, abouts := range listings {
		t.Run("listed with "+name, func(t *testing.T) {
			t.Parallel()
			whole := func(item string, played bool) []media.Season { return several(item, played, fileF, abouts...) }
			for name, c := range map[string]struct {
				servers []mirror.Source
				want    wantedUnwatches
			}{
				"the one item was unwatched": {
					servers: numbered(inWholeFiles(on(items(seen, "j"), whole("j", unwatched)...)), on(nil, apart("a", watched, watched)...), on(nil, apart("b", unwatched, unwatched)...), inWholeFiles(on(nil, whole("k", watched)...))),
					want:    wantedUnwatches{unwatched: []string{"a5", "a6", "k"}, outcomes: []string{"j waiting"}},
				},
				"the one item was unwatched, and an earlier run stopped midway": {
					servers: numbered(inWholeFiles(on(items(stillWaiting(), "j"), whole("j", unwatched)...)), on(items(seenUnplayed(), "a5"), apart("a", unwatched, watched)...)),
					want:    wantedUnwatches{unwatched: []string{"a6"}, outcomes: []string{"j waiting"}},
				},
				"every episode was unwatched": {
					servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...)), on(nil, apart("b", watched, watched)...)),
					want:    wantedUnwatches{unwatched: []string{"b5", "b6", "j"}, outcomes: []string{"a5 waiting", "a6 waiting"}},
				},
				"every episode was unwatched, in two runs": {
					servers: numbered(on(map[string]mirror.Remembered{"a5": stillWaiting(), "a6": seen}, apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...))),
					want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"a5 waiting", "a6 waiting"}},
				},
				"every episode was unwatched, each on another server": {
					servers: numbered(on(items(seen, "a5"), apart("a", unwatched, watched)...), on(items(seen, "b6"), apart("b", watched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...))),
					want:    wantedUnwatches{unwatched: []string{"a6", "b5", "j"}, outcomes: []string{"a5 waiting", "b6 waiting"}},
				},
				"only the first was unwatched": {
					servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, watched)...), inWholeFiles(on(nil, whole("j", watched)...)), on(nil, apart("b", watched, watched)...)),
					want:    wantedUnwatches{unwatched: []string{"b5"}, outcomes: []string{"a5 waiting"}, skipped: []string{"2: " + place(abouts) + "|" + notAll}},
				},
				"only the second was unwatched": {
					servers: numbered(on(items(seen, "a5", "a6"), apart("a", watched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...))),
					want:    wantedUnwatches{outcomes: []string{"a6 waiting"}, skipped: []string{"2: " + place(abouts) + "|" + notAll}},
				},
				"the other episode was never seen watched": {
					servers: numbered(on(items(seen, "a5"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...))),
					want:    wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"1: 1x6|" + sharedWith, "2: " + place(abouts) + "|" + notAll}},
				},
				"the second was played since on a server with files of its own": {
					servers: numbered(
						on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...)),
						on(nil, lastPlayed(after, episode("c", "1x6 tvdb=6", watched, fileH))),
					),
					want: wantedUnwatches{played: []string{"a5", "a6"}, outcomes: []string{"a5 cancelled", "a6 cancelled"}},
				},
				"the second was played since where the item was not unwatched": {
					servers: numbered(
						inWholeFiles(on(items(seen, "j"), whole("j", unwatched)...)), on(nil, episode("a5", "1x5 tvdb=5", watched, fileF), lastPlayed(after, episode("a6", "1x6 tvdb=6", watched, fileF))),
					),
					want: wantedUnwatches{played: []string{"j"}, outcomes: []string{"j cancelled"}},
				},
			} {
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
				})
			}
		})
	}
}

func place(abouts []string) string { return abouts[0][:3] }

func TestAnItemIsOnlyUnwatchedWhenEveryEpisodeItMayHoldIs(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	const five, six = "1x5 tvdb=5", "1x6 tvdb=6"
	plexDown := func(r mirror.Remembered) mirror.Source { return mirror.WaitingOn(mirror.MediaSource{}, items(r, "x")) }
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"a third server says what else is in its file": {
			servers: numbered(on(items(seen, "c"), episode("c", five, unwatched, fileH)), inWholeFiles(on(nil, episode("j", five, watched, fileF))), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"a5"}, outcomes: []string{"c waiting"}, skipped: []string{"2: 1x5|" + notAll}},
		},
		"it gives no file, and the unwatched episode shares one": {
			servers: numbered(on(items(seen, "a5"), apart("a", unwatched, watched)...), inWholeFiles(on(nil, episode("j", five, watched)))),
			want:    wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"2: 1x5|" + notAll}},
		},
		"its file has another name, and the unwatched episode shares one": {
			servers: numbered(on(items(seen, "a5"), apart("a", unwatched, watched)...), inWholeFiles(on(nil, episode("j", five, watched, fileG)))),
			want:    wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"2: 1x5|" + notAll}},
		},
		"it has the other episode in another item": {
			servers: numbered(on(items(seen, "a5"), apart("a", unwatched, watched)...), inWholeFiles(on(nil, episode("j5", five, watched, fileG), episode("j6", six, watched, fileH)))),
			want:    wantedUnwatches{unwatched: []string{"j5"}, outcomes: []string{"a5 waiting"}},
		},
		"the other episode is missing where it was unwatched": {
			servers: numbered(on(items(seen, "a5"), episode("a5", five, unwatched, fileF)), inWholeFiles(on(nil, several("j", watched, fileF, five, "1x6")...))),
			want:    wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"2: 1x5|" + untold}},
		},
		"the name of its file fits another one too": {
			servers: numbered(
				on(items(seen, "a5"), append(apart("a", unwatched, watched), episode("a9", "1x9 tvdb=9", watched, "/other/Frieren/Season 1/f.mkv"))...), inWholeFiles(on(nil, episode("j", five, watched, fileF))),
			),
			want: wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"2: 1x5|" + notAll}},
		},
		"another version of it holds more": {
			servers: numbered(
				on(items(seen, "a5"), episode("a5", five, unwatched, fileG), episode("a7", five, unwatched, fileF), episode("a6", six, watched, fileF)), inWholeFiles(on(nil, episode("j", five, watched, fileG, fileF))),
			),
			want: wantedUnwatches{outcomes: []string{"a5 waiting"}, skipped: []string{"2: 1x5|" + notAll}},
		},
		"it holds them without a file": {
			servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, inOneItem("j", watched, 5, 6)))),
			want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"a5 waiting", "a6 waiting"}},
		},
		"it was unwatched and gives no file": {
			servers: numbered(inWholeFiles(on(items(seen, "j"), inOneItem("j", unwatched, 5, 6))), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"a5", "a6"}, outcomes: []string{"j waiting"}},
		},
		"it was unwatched, and only its first episode is known as it gives no file": {
			servers: numbered(inWholeFiles(on(items(seen, "j"), episode("j", five, unwatched))), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"a5"}, outcomes: []string{"j waiting"}},
		},
		"it was unwatched, and has a version that may have been the one played": {
			servers: numbered(inWholeFiles(on(items(seen, "j"), episode("j", "2x1", unwatched, fileF, fileG))), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{outcomes: []string{"j waiting"}, skipped: []string{"2: 1x5|" + untold, "2: 1x6|" + untold}},
		},
		"it was unwatched, and its server lists less than is in the file without having it whole": {
			servers: numbered(on(items(seen, "b"), episode("b", "2x1", unwatched, fileF)), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{outcomes: []string{"b waiting"}, skipped: []string{"2: 1x5|" + untold, "2: 1x6|" + untold}},
		},
		"it was unwatched, and one of its episodes is still watched in another copy there": {
			servers: numbered(inWholeFiles(on(items(seen, "j"), append(several("j", unwatched, fileF, five, six), episode("k", six, watched, fileG))...)), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"a5"}, outcomes: []string{"j waiting"}, skipped: []string{"1: 1x5|" + copyStill, "2: 1x6|" + copyStill}},
		},
		"it was unwatched, and an episode it isn't listed with is still watched in another copy there": {
			servers: numbered(inWholeFiles(on(items(seen, "j"), episode("j", "2x1", unwatched, fileF), episode("k", six, watched, fileG))), on(nil, apart("a", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"a5"}, outcomes: []string{"j waiting"}, skipped: []string{"2: 1x6|" + copyStill}},
		},
		"each episode is in a file of its own on another server": {
			servers: numbered(
				inWholeFiles(on(items(seen, "j"), episode("j", "2x1", unwatched, fileF))), on(nil, apart("a", watched, watched)...), on(nil, episode("c5", five, watched, fileG), episode("c6", six, watched, fileH)),
			),
			want: wantedUnwatches{unwatched: []string{"a5", "a6", "c5", "c6"}, outcomes: []string{"j waiting"}},
		},
		"it is also matched by number with an item in another file": {
			servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, episode("j", "2x1", watched, fileF))), on(nil, episode("c", "2x1", watched, fileH))),
			want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"a5 waiting", "a6 waiting"}, skipped: []string{"3: 2x1|" + untold}},
		},
		"a server that lists files per episode can't be read": {
			servers: numbered(on(items(seen, "c"), episode("c", five, unwatched, fileH)), inWholeFiles(on(nil, episode("j", five, watched, fileF))), plexDown(seenUnplayed())),
			want:    wantedUnwatches{outcomes: []string{"c waiting"}, skipped: []string{"2: 1x5|" + mayHoldOther}},
		},
		"a server that can't be read would tell no more than one that can": {
			servers: numbered(on(items(seen, "c"), episode("c", five, unwatched, fileF)), inWholeFiles(on(nil, episode("j", five, watched, fileF))), plexDown(seenUnplayed())),
			want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"c waiting"}},
		},
		"a server that can't be read would tell no more than the one it was unwatched on, which has the same file whole": {
			servers: numbered(inWholeFiles(on(items(seen, "c"), episode("c", five, unwatched, fileF))), inWholeFiles(on(nil, episode("j", five, watched, fileF))), plexDown(seenUnplayed())),
			want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"c waiting"}},
		},
		"a server that can't be read could tell about another version": {
			servers: numbered(on(items(seen, "c"), episode("c", five, unwatched, fileF)), inWholeFiles(on(nil, episode("j", five, watched, fileF, fileG))), plexDown(seenUnplayed())),
			want:    wantedUnwatches{outcomes: []string{"c waiting"}, skipped: []string{"2: 1x5|" + mayHoldOther}},
		},
		"only a server that lists files whole can't be read": {
			servers: numbered(on(items(seen, "c"), episode("c", five, unwatched, fileH)), inWholeFiles(on(nil, episode("j", five, watched, fileF))), inWholeFiles(plexDown(seenUnplayed()))),
			want:    wantedUnwatches{unwatched: []string{"j"}, outcomes: []string{"c waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestEpisodesOfAFileListedApartEverywhereAreUnwatchedOnTheirOwn(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"one of them": {
			servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, watched)...), on(nil, apart("b", watched, watched)...)),
			want:    wantedUnwatches{unwatched: []string{"b5"}, outcomes: []string{"a5 waiting"}},
		},
		"one of them, where the other is still watched, is finished once it is unplayed elsewhere": {
			servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, watched)...), on(nil, apart("b", unwatched, watched)...)),
			want:    wantedUnwatches{outcomes: []string{"a5 finished"}},
		},
		"one of them, and the other was played since": {
			servers: numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), on(nil, episode("b5", "1x5 tvdb=5", watched, fileF), lastPlayed(after, episode("b6", "1x6 tvdb=6", watched, fileF)))),
			want:    wantedUnwatches{played: []string{"a5", "a6"}, outcomes: []string{"a5 cancelled", "a6 cancelled"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestRestoringAnyEpisodeOfAFileCancelsTheUnwatchOfAllOfIt(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	six := 6
	restored := func(at time.Time) mirror.RestoredPlay {
		return mirror.RestoredPlay{TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: &six}, ExternalIDs: media.ExternalIDs{TVDB: "6"}, ServerIdentity: "elsewhere", ItemID: "x", At: at}
	}
	whole := func(played bool) mirror.Source {
		return inWholeFiles(on(items(seen, "j"), episode("j", "2x1", played, fileF)))
	}
	for name, c := range map[string]struct {
		servers                   []mirror.Source
		played, unwatched, waited []string
	}{
		"the one item":      {numbered(whole(unwatched), on(nil, apart("a", watched, watched)...)), []string{"j"}, []string{"a5", "a6"}, []string{"j"}},
		"the separate ones": {numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), whole(watched)), []string{"a5", "a6"}, []string{"j"}, []string{"a5", "a6"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			outcomes := func(outcome string) []string {
				var out []string
				for _, id := range c.waited {
					out = append(out, id+" "+outcome)
				}
				return out
			}
			assertUnwatches(t, mirror.NewPlan(c.servers, restored(after)), wantedUnwatches{played: c.played, outcomes: outcomes("cancelled")})
			assertUnwatches(t, mirror.NewPlan(c.servers, restored(before)), wantedUnwatches{unwatched: c.unwatched, outcomes: outcomes("waiting")})
		})
	}
}

func TestAWaitingUnwatchOfAWholeFileIsKeptWhileItsServerIsUnavailable(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	whole := inWholeFiles(on(items(seen, "j"), several("j", unwatched, fileF, "2x1")...))
	first := mirror.NewPlan(numbered(whole, on(nil, apart("a", watched, watched)...)))
	remembered := stillWaiting()
	remembered.Waiting = first.Unwatches[0].Episodes
	down := func() mirror.Source {
		return inWholeFiles(mirror.WaitingOn(mirror.MediaSource{}, map[string]mirror.Remembered{"j": remembered}))
	}

	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"nothing in it is played or unwatched": {
			servers: numbered(on(nil, apart("a", watched, watched)...), on(nil, apart("b", unwatched, unwatched)...), down()),
			want:    wantedUnwatches{outcomes: []string{"j waiting"}, skipped: []string{"2: 1x5|" + unreadable, "2: 1x6|" + unreadable}},
		},
		"a play of any episode in it cancels it": {
			servers: numbered(on(nil, episode("a5", "1x5 tvdb=5", watched, fileF), lastPlayed(after, episode("a6", "1x6 tvdb=6", watched, fileF))), on(nil, apart("b", unwatched, unwatched)...), down()),
			want:    wantedUnwatches{played: []string{"b5", "b6"}, outcomes: []string{"j cancelled"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestEpisodesOfAPlexFileToUnwatchNameEachOther(t *testing.T) {
	t.Parallel()
	plan := mirror.NewPlan(numbered(inWholeFiles(on(items(seenWatched(), "j"), episode("j", "2x1", unwatched, fileF))), on(nil, apart("a", watched, watched)...)))

	var shared []string
	for _, e := range plan.Shows[0].MediaSources[0].Episodes {
		shared = append(shared, e.Details[e.ItemIDs[0]].SharesFileWith...)
	}
	if !slices.Equal(shared, []string{"a6", "a5"}) {
		t.Errorf("share a file with %q", shared)
	}
}
