package anilist_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

// The answers in this file are built from AniList's public schema and docs. None was recorded from a real account.

type sentRequest struct {
	Query     string
	Variables map[string]any
}

func answeringOnce(t *testing.T, status int, body string) (*anilist.Client, *sentRequest) {
	t.Helper()
	sent := &sentRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(sent)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return anilist.New(anilist.Options{Transport: httpadapter.NewAniList(srv.URL, nil)}), sent
}

func TestChangeEntriesSendsEveryFieldAndReturnsWhatWasSaved(t *testing.T) {
	t.Parallel()
	c, sent := answeringOnce(t, http.StatusOK, `{"data":{"change0":`+wholeEntry+`,"change1":`+strings.Replace(wholeEntry, `"id":1,"mediaId":10`, `"id":2,"mediaId":20`, 1)+`,"change2":{"deleted":true}}}`)
	full := anilist.EntrySave{
		Status: "COMPLETED", Progress: 12, Score: 85, Rewatches: 2, Priority: 3, Private: new(true), HiddenFromStatusLists: new(false), Notes: "Mine",
		CustomLists: []string{"A"}, AdvancedScores: []float64{70, 0}, StartedAt: anilist.FuzzyDate{Year: new(2024), Month: new(3)},
	}

	answers, err := c.ChangeEntries(context.Background(), "token", []anilist.EntryChange{
		{ID: 1, Save: &full}, {MediaID: 20, Save: &anilist.EntrySave{Status: "PLANNING"}}, {ID: 3},
	})

	if err != nil || len(answers) != 3 || answers[0].Saved == nil || answers[0].Saved.ID != 1 || answers[1].Saved == nil || answers[1].Saved.MediaID != 20 || !answers[2].Deleted {
		t.Fatalf("answers %+v, %v", answers, err)
	}
	got, _ := json.Marshal(sent.Variables)
	want := `{"advancedScores0":[70,0],"completedAt0":{"day":null,"month":null,"year":null},"completedAt1":{"day":null,"month":null,"year":null},` +
		`"customLists0":["A"],"customLists1":[],"hiddenFromStatusLists0":false,"id0":1,"id2":3,"mediaId1":20,"notes0":"Mine","notes1":"","priority0":3,"priority1":0,` +
		`"private0":true,"progress0":12,"progress1":0,"repeat0":2,"repeat1":0,"scoreRaw0":85,"scoreRaw1":0,` +
		`"startedAt0":{"day":null,"month":3,"year":2024},"startedAt1":{"day":null,"month":null,"year":null},"status0":"COMPLETED","status1":"PLANNING"}`
	if string(got) != want {
		t.Errorf("sent\n%s\nwant\n%s", got, want)
	}
	for _, part := range []string{"change0: SaveMediaListEntry(", "change2: DeleteMediaListEntry(id: $id2) { deleted }", "$startedAt0: FuzzyDateInput", "$advancedScores0: [Float]"} {
		if !strings.Contains(sent.Query, part) {
			t.Errorf("query %s lacks %s", sent.Query, part)
		}
	}
}

func TestChangeEntriesTellsRefusedFromUnclear(t *testing.T) {
	t.Parallel()
	const refused = `{"data":{"change0":null},"errors":[{"message":"validation","status":400,"path":["change0"],"validation":{"notes":["The notes may not be greater than 6000 characters."]}}]}`
	for name, c := range map[string]struct {
		status  int
		body    string
		refusal string
	}{
		"validation":                  {http.StatusBadRequest, refused, "notes: The notes may not be greater than 6000 characters."},
		"validation of another shape": {http.StatusBadRequest, `{"data":null,"errors":[{"message":"validation","path":["change0"],"validation":["x"]}]}`, "validation"},
		"null without an error":       {http.StatusOK, `{"data":{"change0":null}}`, ""},
		"no data":                     {http.StatusOK, `{"data":null}`, ""},
		"an error about all of it":    {http.StatusInternalServerError, `{"data":null,"errors":[{"message":"Internal Server Error"}]}`, ""},
		"part of the entry missing":   {http.StatusOK, `{"data":{"change0":{"id":1}}}`, ""},
		"server error":                {http.StatusBadGateway, `<html>`, ""},
	} {
		client, _ := answeringOnce(t, c.status, c.body)
		answers, err := client.ChangeEntries(context.Background(), "token", []anilist.EntryChange{{ID: 1, Save: &anilist.EntrySave{Status: "CURRENT"}}})
		if err != nil || len(answers) != 1 || answers[0].Saved != nil || answers[0].Refusal != c.refusal {
			t.Errorf("%s: %+v, %v, want refusal %q", name, answers, err, c.refusal)
		}
	}
}

func TestChangeEntriesFailsWhenNothingCanHaveBeenChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		body   string
		failed func(error) bool
	}{
		"limited":           {http.StatusTooManyRequests, ``, anilist.IsThrottled},
		"token refused":     {http.StatusUnauthorized, ``, func(err error) bool { return errors.Is(err, anilist.ErrUnauthorised) }},
		"token not a token": {http.StatusBadRequest, `{"data":null,"errors":[{"message":"Invalid token","status":400}]}`, func(err error) bool { return errors.Is(err, anilist.ErrUnauthorised) }},
	} {
		client, _ := answeringOnce(t, c.status, c.body)
		if answers, err := client.ChangeEntries(context.Background(), "token", []anilist.EntryChange{{ID: 1}}); !c.failed(err) || answers != nil {
			t.Errorf("%s: %+v, %v", name, answers, err)
		}
	}
}

func TestEntriesOfRefusesAnswersAboutAnythingElse(t *testing.T) {
	t.Parallel()
	page := func(viewer, entries string) string {
		return `{"data":{"Viewer":` + viewer + `,"Page":{"mediaList":` + entries + `}}}`
	}
	for name, c := range map[string]struct {
		body string
		want error
	}{
		"only what was asked for": {page(`{"id":7}`, `[`+wholeEntry+`]`), nil},
		"another anime":           {page(`{"id":7}`, `[`+strings.Replace(wholeEntry, `"mediaId":10`, `"mediaId":11`, 1)+`]`), anilist.ErrUnreadable},
		"twice the same":          {page(`{"id":7}`, `[`+wholeEntry+`,`+wholeEntry+`]`), anilist.ErrUnreadable},
		"a null entry":            {page(`{"id":7}`, `[null]`), anilist.ErrUnreadable},
		"no list":                 {page(`{"id":7}`, `null`), anilist.ErrUnreadable},
		"another account":         {page(`{"id":8}`, `[]`), anilist.ErrOtherAccount},
		"no account":              {page(`null`, `[]`), anilist.ErrUnauthorised},
	} {
		client, _ := answeringOnce(t, http.StatusOK, c.body)
		got, err := client.EntriesOf(context.Background(), "token", 7, []int{10, 12})
		if !errors.Is(err, c.want) || (c.want == nil) != (len(got) == 1 && got[10].ID == 1) {
			t.Errorf("%s: %+v, %v, want %v", name, got, err, c.want)
		}
	}
}
