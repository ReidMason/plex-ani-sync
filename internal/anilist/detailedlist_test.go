package anilist_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

// The answers in this file are built from AniList's public schema and docs. None was recorded from a real account.

const (
	wholeEntry = `{"id":1,"mediaId":10,"status":"CURRENT","score":72,"progress":3,"repeat":null,"priority":null,"private":false,"hiddenFromStatusLists":false,
		"notes":null,"customLists":{"A":true,"B":false},"advancedScores":{"Story":0},"startedAt":{"year":null,"month":null,"day":null},"completedAt":null,"createdAt":0,"updatedAt":5,"media":null}`
	oneList = `{"data":{"Viewer":{"id":7},"MediaListCollection":{"hasNextChunk":false,"user":{"id":7,"name":"demo","mediaListOptions":null},"lists":[{"name":"Watching","isCustomList":false,"entries":[` + wholeEntry + `]}]}}}`
	noMore  = `{"data":{"Page":{"mediaList":[]}}}`
)

// answering gives the first answer to reads of the list's groups and the second to reads of what they left out.
func answering(t *testing.T, status int, groups, unread string) *anilist.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Query string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		answer := groups
		if strings.Contains(body.Query, "mediaId_not_in") {
			answer = unread
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return anilist.New(anilist.Options{Transport: httpadapter.NewAniList(srv.URL, nil)})
}

func TestDetailedListAcceptsEveryWayToSayNothing(t *testing.T) {
	t.Parallel()
	for name, groups := range map[string]string{
		"maps and nulls": oneList,
		"empty arrays":   strings.NewReplacer(`{"A":true,"B":false}`, `[]`, `{"Story":0}`, `[]`).Replace(oneList),
		"all null":       strings.NewReplacer(`{"A":true,"B":false}`, `null`, `{"Story":0}`, `null`).Replace(oneList),
	} {
		got, err := answering(t, http.StatusOK, groups, noMore).DetailedList(context.Background(), "token", "demo")
		if err != nil || len(got.Entries) != 1 {
			t.Fatalf("%s: %+v, %v", name, got, err)
		}
		e := got.Entries[0]
		if got.UserID != 7 || e.Score != 72 || e.Rewatches != 0 || e.Notes != "" || e.StartedAt != (anilist.FuzzyDate{}) || e.CompletedAt != (anilist.FuzzyDate{}) || len(e.CustomLists) > 1 {
			t.Errorf("%s: read %+v", name, got)
		}
	}
}

func TestDetailedListCountsACustomListsGroupAsBeingOnIt(t *testing.T) {
	t.Parallel()
	groups := strings.NewReplacer(`{"A":true,"B":false}`, `null`, `"Watching","isCustomList":false`, `"Favourites","isCustomList":true`).Replace(oneList)

	got, err := answering(t, http.StatusOK, groups, noMore).DetailedList(context.Background(), "token", "demo")

	if err != nil || len(got.Entries) != 1 || !slices.Equal(got.Entries[0].CustomLists, []string{"Favourites"}) {
		t.Errorf("read %+v, %v", got, err)
	}
}

func TestDetailedListRefusesAnswersThatMayNotHoldEverything(t *testing.T) {
	t.Parallel()
	with := func(old, changed string) string {
		if !strings.Contains(oneList, old) {
			t.Fatalf("%q is not in the answer", old)
		}
		return strings.Replace(oneList, old, changed, 1)
	}
	for name, c := range map[string]struct {
		groups, unread string
		want           error
	}{
		"no more-chunks flag":        {with(`"hasNextChunk":false`, `"hasNextChunk":null`), noMore, anilist.ErrUnreadable},
		"no groups":                  {with(`"lists":[`, `"lists":null,"x":[`), noMore, anilist.ErrUnreadable},
		"a group without entries":    {with(`"entries":[`, `"entries":null,"x":[`), noMore, anilist.ErrUnreadable},
		"a null entry":               {with(wholeEntry, `null`), noMore, anilist.ErrUnreadable},
		"unknown privacy":            {with(`"private":false`, `"private":null`), noMore, anilist.ErrUnreadable},
		"custom lists of a new kind": {with(`{"A":true,"B":false}`, `["A"]`), noMore, anilist.ErrUnreadable},
		"a score of a new kind":      {with(`"score":72`, `"score":"72"`), noMore, anilist.ErrUnreadable},
		"part failed":                {with(`{"data"`, `{"errors":[{"message":"Internal","status":500}],"data"`), noMore, anilist.ErrUnavailable},
		"rest missing":               {oneList, `{"data":{"Page":null}}`, anilist.ErrUnreadable},
		"rest repeats what was read": {oneList, `{"data":{"Page":{"mediaList":[` + wholeEntry + `]}}}`, anilist.ErrUnreadable},
		"never ends":                 {with(`"hasNextChunk":false`, `"hasNextChunk":true`), noMore, anilist.ErrListTooLong},
		"no viewer":                  {with(`{"id":7},"Media`, `null,"Media`), noMore, anilist.ErrUnauthorised},
		"another viewer":             {with(`{"id":7},"Media`, `{"id":8},"Media`), noMore, anilist.ErrOtherAccount},
	} {
		got, err := answering(t, http.StatusOK, c.groups, c.unread).DetailedList(context.Background(), "token", "demo")
		if !errors.Is(err, c.want) || got.Entries != nil {
			t.Errorf("%s: read %+v, %v, want %v", name, got, err, c.want)
		}
	}
}

func TestDetailedListWithoutATokenSkipsEntriesAniListBlanks(t *testing.T) {
	t.Parallel()
	groups := strings.NewReplacer(`"entries":[`, `"entries":[null,`, `"private":false`, `"private":null`).Replace(oneList)

	got, err := answering(t, http.StatusOK, groups, `{"data":{"Page":{"mediaList":[null]}}}`).DetailedList(context.Background(), "", "demo")

	if err != nil || len(got.Entries) != 1 || got.Entries[0].Private != nil {
		t.Errorf("read %+v, %v", got, err)
	}
}

func TestDetailedListTellsFailuresApart(t *testing.T) {
	t.Parallel()
	failure := func(message string) string { return `{"errors":[{"message":"` + message + `"}],"data":null}` }
	withStatus := func(message, status string) string {
		return `{"errors":[{"message":"` + message + `","status":` + status + `}],"data":null}`
	}
	for name, c := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"missing user":      {http.StatusNotFound, withStatus("User not found", "404"), anilist.ErrUserNotFound},
		"private list":      {http.StatusForbidden, withStatus("Private User", "403"), anilist.ErrPrivateList},
		"api suspended":     {http.StatusForbidden, withStatus("The API has been temporarily disabled", "403"), anilist.ErrUnavailable},
		"token refused":     {http.StatusUnauthorized, ``, anilist.ErrUnauthorised},
		"token not a token": {http.StatusBadRequest, failure("Invalid token"), anilist.ErrUnauthorised},
	} {
		if _, err := answering(t, c.status, c.body, c.body).DetailedList(context.Background(), "token", "demo"); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestDetailedListReadsEveryChunk(t *testing.T) {
	t.Parallel()
	host := anilisttest.New(t)
	var list []anilisttest.ListEntry
	for id := 1; id <= 1001; id++ {
		list = append(list, anilisttest.ListEntry{MediaID: id, Status: "PLANNING"})
	}
	host.SetUserList("demo", list...)

	got, err := anilist.New(anilist.Options{Transport: httpadapter.NewAniList(host.URL, nil)}).DetailedList(context.Background(), "", "demo")

	if err != nil || len(got.Entries) != 1001 || host.Requests() != 4 {
		t.Errorf("read %d entries in %d requests, %v; want 1001 in 3 chunks and a check for more", len(got.Entries), host.Requests(), err)
	}
}
