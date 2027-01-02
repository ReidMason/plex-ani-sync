package mirror_test

import (
	"cmp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const firstEpisode = "1x1 tvdb=1"

func outstandingIDs(p mirror.Plan) []string {
	var out []string
	for _, o := range p.Outstanding {
		out = append(out, o.ItemID)
	}
	return out
}

func assertOutstanding(t *testing.T, p mirror.Plan, want ...string) {
	t.Helper()
	if got := outstandingIDs(p); !slices.Equal(got, want) {
		t.Errorf("outstanding on %q, want %q", got, want)
	}
}

// outstandingOn is what is remembered of an item still showing the Episode once its unwatch is done elsewhere.
func outstandingOn(t *testing.T, item, about string) map[string]mirror.Remembered {
	t.Helper()
	plan := mirror.NewPlan(numbered(
		on(items(seenWatched(), "a"), episode("a", about, unwatched)),
		copyFrom.remembering(on(items(seenWatched(), item), episode(item, about, watched))),
	))
	if len(plan.Outstanding) != 1 {
		t.Fatalf("plan %+v, want one outstanding", plan)
	}
	r := seenWatched()
	r.Outstanding = &plan.Outstanding[0].Outstanding
	return items(r, item)
}

func TestAnUnwatchFinishesWithoutServersThatCannotBeCopiedTo(t *testing.T) {
	t.Parallel()
	unwatchedOnA := func() mirror.Source { return on(items(seenWatched(), "a"), episode("a", firstEpisode, unwatched)) }
	for name, c := range map[string]struct {
		servers     []mirror.Source
		want        wantedUnwatches
		outstanding []string
	}{
		"each of them keeps it outstanding": {
			servers: numbered(
				unwatchedOnA(),
				copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched))),
				copyFrom.remembering(on(items(seenWatched(), "c"), episode("c", "1x1", watched))),
				on(nil, episode("d", firstEpisode, unwatched)),
			),
			want:        wantedUnwatches{outcomes: []string{"a finished"}},
			outstanding: []string{"b", "c"},
		},
		"but not while another has yet to be changed": {
			servers: numbered(
				unwatchedOnA(), copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched))), copyTo.remembering(on(nil, episode("c", firstEpisode, watched))),
			),
			want: wantedUnwatches{unwatched: []string{"c"}, outcomes: []string{"a waiting"}},
		},
		"but not when it isn't known whose play it is": {
			servers: numbered(unwatchedOnA(), copyFrom.remembering(on(nil, episode("b", firstEpisode, watched)))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when the item can't be told from one added later": {
			servers: numbered(unwatchedOnA(), func() mirror.Source {
				s := copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched)))
				s.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt = nil
				return s
			}()),
			want: wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when the play is of several episodes": {
			servers: numbered(unwatchedOnA(), copyFrom.remembering(on(items(seenWatched(), "file"), inOneItem("file", watched, 1, 2)))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when one may be another episode": {
			servers: numbered(
				on(items(seenWatched(), "a"), episode("a", "0x1 tvdb=1", unwatched)),
				copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", "0x2 tvdb=1 tmdb=2", watched))),
				copyFrom.remembering(on(items(seenWatched(), "c"), episode("c", "0x3 tmdb=2 imdb=tt3", watched))),
				copyFrom.remembering(on(items(seenWatched(), "d"), episode("d", "0x4 tvdb=9 imdb=tt3", watched))),
			),
			want: wantedUnwatches{outcomes: []string{"a waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(c.servers)

			assertUnwatches(t, plan, c.want)
			assertOutstanding(t, plan, c.outstanding...)
		})
	}
}

func TestAPlayWithAnOutstandingUnwatch(t *testing.T) {
	t.Parallel()
	restored := mirror.RestoredPlay{TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: ptr(1)}, At: after}
	otherDate := added.Add(time.Hour)
	unplayed := func() mirror.Source { return on(items(seenUnplayed(), "a"), episode("a", firstEpisode, unwatched)) }
	for name, c := range map[string]struct {
		about       string
		others      []mirror.Source
		leader      mirror.Source
		restored    []mirror.RestoredPlay
		want        wantedUnwatches
		outstanding []string
	}{
		"doesn't count": {
			others: []mirror.Source{unplayed()}, leader: copyFrom.server(episode("b", firstEpisode, watched)), outstanding: []string{"b"},
		},
		"is unwatched once that is possible": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(lastPlayed(before, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{unwatched: []string{"b"}}, outstanding: []string{"b"},
		},
		"is unwatched even if played later where plays don't count": {
			others: []mirror.Source{unplayed()}, leader: copyTo.server(lastPlayed(after, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{unwatched: []string{"b"}}, outstanding: []string{"b"},
		},
		"counts once played later": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(lastPlayed(after, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once watched elsewhere, even long ago": {
			others: []mirror.Source{unplayed(), on(nil, lastPlayed(before, episode("c", firstEpisode, watched)))}, leader: bothWays.server(episode("b", firstEpisode, watched)),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once restored anywhere": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(episode("b", firstEpisode, watched)), restored: []mirror.RestoredPlay{restored},
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once its item was added again": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(addedAt(&otherDate, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once its item holds several episodes": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(inOneItem("b", watched, 1, 2)),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"is left alone where the episode may be watched elsewhere": {
			about:  "0x1 tvdb=1",
			others: []mirror.Source{on(nil, episode("c", "0x1", watched))}, leader: bothWays.server(episode("b", "0x1 tvdb=1", watched)),
			want: wantedUnwatches{skipped: []string{"2: 0x1|" + special}}, outstanding: []string{"b"},
		},
		"is no unwatch of its own once it is unplayed": {
			others: []mirror.Source{on(nil, lastPlayed(before, episode("c", firstEpisode, watched)))}, leader: bothWays.server(episode("b", firstEpisode, unwatched)),
			want: wantedUnwatches{played: []string{"b"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			leader := c.leader
			known := leader.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt
			leader = direction{leader.CanCopyFrom, leader.CanCopyTo}.remembering(on(outstandingOn(t, "b", cmp.Or(c.about, firstEpisode)), leader.Shows[0].Seasons...))
			if known != nil {
				leader.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt = known
			}

			plan := mirror.NewPlan(numbered(append(c.others, leader)...), c.restored...)

			assertUnwatches(t, plan, c.want)
			assertOutstanding(t, plan, c.outstanding...)
		})
	}
}

func TestAnOutstandingUnwatchIsKeptWhileItsShowHasNoTVDBID(t *testing.T) {
	t.Parallel()
	leader := bothWays.remembering(on(outstandingOn(t, "b", firstEpisode), episode("b", firstEpisode, watched)))
	leader.Shows[0].TVDBID, leader.Shows[0].NoTVDBIDReason = 0, "No TVDB ID found"

	plan := mirror.NewPlan(numbered(on(nil, episode("a", firstEpisode, unwatched)), leader))

	assertUnwatches(t, plan, wantedUnwatches{})
	assertOutstanding(t, plan, "b")
}

// afterwards is what the run that made the plan remembers of these items, which still show their plays.
func afterwards(p mirror.Plan, ids ...string) map[string]mirror.Remembered {
	out := items(seenWatched(), ids...)
	for _, o := range p.Outstanding {
		r := seenWatched()
		r.Outstanding = &o.Outstanding
		out[o.ItemID] = r
	}
	return out
}

func TestAnUnwatchOfAFileHoldingSeveralEpisodesFollowsTheDirections(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	for listed, abouts := range map[string][]string{"only the first": {"1x5"}, "both": {"1x5 tvdb=5", "1x6"}, "numbered differently": {"2x1"}} {
		whole := func(item string, played bool) []media.Season { return several(item, played, fileF, abouts...) }
		unwatchedApart := func(sixthPlayed bool) mirror.Source {
			return on(items(seen, "a5", "a6"), apart("a", unwatched, sixthPlayed)...)
		}
		for name, c := range map[string]struct {
			servers               []mirror.Source
			unwatched, unfinished []string
			outstanding           []string
		}{
			"a play of the other episode where it is only copied to doesn't cancel it": {
				servers: numbered(
					inWholeFiles(on(items(seen, "j"), whole("j", unwatched)...)),
					copyTo.remembering(on(items(seen, "b5", "b6"), episode("b5", "1x5 tvdb=5", watched, fileF), lastPlayed(after, episode("b6", "1x6 tvdb=6", watched, fileF)))),
				),
				unwatched: []string{"b5", "b6"}, unfinished: []string{"j"},
			},
			"a play where it is only copied to doesn't keep the whole file": {
				servers:   numbered(unwatchedApart(unwatched), copyTo.remembering(inWholeFiles(on(items(seen, "j"), lastPlayed(after, whole("j", watched)[0]))))),
				unwatched: []string{"j"}, unfinished: []string{"a5", "a6"},
			},
			"an episode still watched only where it is copied from keeps the whole file": {
				servers: numbered(
					on(items(seen, "a5"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...)), copyFrom.remembering(on(items(seen, "b5", "b6"), apart("b", watched, watched)...)),
				),
				unfinished: []string{"a5"},
			},
			"an episode still watched only where it is copied to keeps the whole file": {
				servers:    numbered(on(items(seen, "a5"), apart("a", unwatched, unwatched)...), inWholeFiles(on(nil, whole("j", watched)...)), copyTo.remembering(on(nil, apart("b", unwatched, watched)...))),
				unfinished: []string{"a5"},
			},
			"all of it is unwatched whatever a server it is only copied from shows": {
				servers:    numbered(unwatchedApart(unwatched), inWholeFiles(on(nil, whole("j", watched)...)), copyFrom.remembering(on(items(seen, "b5", "b6"), apart("b", watched, watched)...))),
				unwatched:  []string{"j"},
				unfinished: []string{"a5", "a6"},
			},
			"it finishes while only an item that can't be changed holds all of it": {
				servers:     numbered(unwatchedApart(unwatched), copyFrom.remembering(inWholeFiles(on(items(seen, "j"), whole("j", watched)...)))),
				outstanding: []string{"j"},
			},
			"it finishes from the whole item while the episodes are shown apart": {
				servers:     numbered(inWholeFiles(on(items(seen, "j"), whole("j", unwatched)...)), copyFrom.remembering(on(items(seen, "b5", "b6"), apart("b", watched, watched)...))),
				outstanding: []string{"b5", "b6"},
			},
			"half of it waits while such an item holds all of it": {
				servers:    numbered(unwatchedApart(watched), copyFrom.remembering(inWholeFiles(on(items(seen, "j"), whole("j", watched)...)))),
				unfinished: []string{"a5"},
			},
			"half of it finishes where the other is apart": {
				servers:     numbered(unwatchedApart(watched), copyFrom.remembering(on(items(seen, "b5", "b6"), apart("b", watched, watched)...))),
				outstanding: []string{"b5"},
			},
			"both wait while one can still be changed": {
				servers: numbered(
					unwatchedApart(unwatched), copyFrom.remembering(inWholeFiles(on(items(seen, "j"), whole("j", watched)...))), on(nil, apart("b", unwatched, watched)...),
				),
				unwatched: []string{"b6"}, unfinished: []string{"a5", "a6"},
			},
		} {
			t.Run(listed+"/"+name, func(t *testing.T) {
				t.Parallel()
				plan := mirror.NewPlan(c.servers)

				if got := markedAs(plan, mirror.MarkAsUnwatched); !slices.Equal(got, c.unwatched) {
					t.Errorf("to unwatch %q, want %q", got, c.unwatched)
				}
				if got := markedAs(plan, mirror.MarkAsWatched); len(got) > 0 {
					t.Errorf("to mark as played %q, want none", got)
				}
				var unfinished []string
				for _, u := range plan.Unwatches {
					if u.Outcome != mirror.UnwatchFinished {
						unfinished = append(unfinished, u.ItemID)
					}
				}
				if !slices.Equal(unfinished, c.unfinished) {
					t.Errorf("unfinished %q, want %q", unfinished, c.unfinished)
				}
				assertOutstanding(t, plan, c.outstanding...)
			})
		}
	}
}

func TestAnOutstandingUnwatchOfAFileHoldingSeveralEpisodes(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	for listed, abouts := range map[string][]string{"only the first": {"1x5"}, "both": {"1x5 tvdb=5", "1x6"}, "numbered differently": {"2x1"}} {
		whole := func(played bool) []media.Season { return several("j", played, fileF, abouts...) }
		done := mirror.NewPlan(numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, unwatched)...), copyFrom.remembering(inWholeFiles(on(items(seen, "j"), whole(watched)...)))))
		leader := func(d direction) mirror.Source {
			return d.remembering(inWholeFiles(on(afterwards(done, "j"), whole(watched)...)))
		}
		unplayed := func() mirror.Source {
			return on(items(seenUnplayed(), "a5", "a6"), apart("a", unwatched, unwatched)...)
		}
		for name, c := range map[string]struct {
			servers     []mirror.Source
			unwatched   []string
			skipped     string
			outstanding []string
		}{
			"doesn't count": {servers: numbered(unplayed(), leader(copyFrom)), outstanding: []string{"j"}},
			"is carried out once that is possible": {
				servers: numbered(unplayed(), leader(copyTo)), unwatched: []string{"j"}, outstanding: []string{"j"},
			},
			"ends once any of it was played later": {
				servers: numbered(on(items(seenUnplayed(), "a5", "a6"), episode("a5", "1x5 tvdb=5", unwatched, fileF), lastPlayed(after, episode("a6", "1x6 tvdb=6", watched, fileF))), leader(bothWays)),
				skipped: "already played on this server",
			},
			"isn't carried out once the file holds another": {
				servers: numbered(
					on(nil, append(apart("a", unwatched, unwatched), episode("a7", "1x7 tvdb=7", unwatched, fileF))...), leader(bothWays),
				),
				skipped: notAll, outstanding: []string{"j"},
			},
		} {
			t.Run(listed+"/"+name, func(t *testing.T) {
				t.Parallel()
				plan := mirror.NewPlan(c.servers)

				if got := skippedEpisodes(plan); (len(got) > 0) != (c.skipped != "") || len(got) > 0 && !strings.Contains(got[0], c.skipped) {
					t.Errorf("skipped %q, want %q", got, c.skipped)
				}
				plan.Skipped = nil
				assertUnwatches(t, plan, wantedUnwatches{unwatched: c.unwatched})
				assertOutstanding(t, plan, c.outstanding...)
			})
		}
	}
}

func TestAnOutstandingUnwatchLeavesTheOtherEpisodeOfItsFileAlone(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	stillWatched := func(server string) mirror.Source {
		return on(items(seen, server+"6"), apart(server, unwatched, watched)...)
	}
	done := mirror.NewPlan(numbered(on(items(seen, "a5", "a6"), apart("a", unwatched, watched)...), copyFrom.remembering(on(items(seen, "b5", "b6"), apart("b", watched, watched)...))))
	leader := func(d direction) mirror.Source {
		return d.remembering(on(afterwards(done, "b5", "b6"), apart("b", watched, watched)...))
	}

	following := mirror.NewPlan(numbered(stillWatched("a"), leader(copyFrom), inWholeFiles(on(nil, several("j", unwatched, fileF, "1x5")...))))
	changeable := mirror.NewPlan(numbered(stillWatched("a"), leader(bothWays)))

	if got := markedAs(following, mirror.MarkAsWatched); len(got) > 0 {
		t.Errorf("to mark as played %q, want none as the whole file isn't watched", got)
	}
	assertOutstanding(t, following, "b5")
	assertUnwatches(t, changeable, wantedUnwatches{unwatched: []string{"b5"}})
}

func TestAnOutstandingUnwatchEndsOnceAnotherEpisodeOfItsFileIsPlayed(t *testing.T) {
	t.Parallel()
	seen := seenWatched()
	done := mirror.NewPlan(numbered(on(items(seen, "a5"), apart("a", unwatched, unwatched)...), copyFrom.remembering(on(items(seen, "b5"), apart("b", watched, unwatched)...))))
	assertOutstanding(t, done, "b5")
	for name, sixth := range map[string]media.Season{
		"later":          lastPlayed(after, episode("a6", "1x6 tvdb=6", watched, fileF)),
		"without a date": episode("a6", "1x6 tvdb=6", watched, fileF),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(numbered(
				on(items(seenUnplayed(), "a5", "a6"), episode("a5", "1x5 tvdb=5", unwatched, fileF), sixth), bothWays.remembering(on(afterwards(done, "b5"), apart("b", watched, unwatched)...)),
			))

			if got := markedAs(plan, mirror.MarkAsUnwatched); len(got) > 0 {
				t.Errorf("to unwatch %q, want none", got)
			}
			assertOutstanding(t, plan)
		})
	}
}

func TestAnOutstandingUnwatchIsNotCarriedOutWhileItsItemMayBeOfOtherEpisodes(t *testing.T) {
	t.Parallel()
	const linked = "0x2 tvdb=1 tmdb=2"
	down := mirror.WaitingOn(mirror.MediaSource{}, items(seenUnplayed(), "x"))
	for name, c := range map[string]struct {
		servers []mirror.Source
		skipped string
	}{
		"as it is matched with another one": {
			servers: numbered(
				bothWays.remembering(on(outstandingOn(t, "b", linked), episode("b", linked, watched))),
				on(nil, episode("c", "0x3 tmdb=2 imdb=tt3", unwatched)), on(nil, episode("d", "0x4 tvdb=9 imdb=tt3", unwatched)),
			),
			skipped: "1: 0x2|" + disagreeing,
		},
		"as the only server that could tell is down": {
			servers: numbered(bothWays.remembering(inWholeFiles(on(outstandingOn(t, "b", firstEpisode), episode("b", firstEpisode, watched, fileF)))), on(nil, episode("c", firstEpisode, unwatched)), down),
			skipped: "1: 1x1|" + mayHoldOther,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(c.servers)

			assertUnwatches(t, plan, wantedUnwatches{skipped: []string{c.skipped}})
			assertOutstanding(t, plan, "b")
		})
	}
}
