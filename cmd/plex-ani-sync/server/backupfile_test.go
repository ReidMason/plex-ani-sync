package server_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func (b *browser) downloadBackup(id int64) (*http.Response, []byte) {
	b.t.Helper()
	resp := b.do(http.MethodGet, fmt.Sprintf("%s/api/backups/%d/file", b.app.URL, id))
	defer resp.Body.Close()
	file, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return resp, file
}

func (b *browser) mustDownloadBackup(id int64) []byte {
	b.t.Helper()
	resp, file := b.downloadBackup(id)
	if resp.StatusCode != http.StatusOK {
		b.t.Fatalf("downloading: status %d %s", resp.StatusCode, file)
	}
	return file
}

func (b *browser) uploadBackup(file []byte) (status int, uploaded backup, errorCode string) {
	b.t.Helper()
	resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/backups/file", file))
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		backup
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		b.t.Fatal(err)
	}
	return resp.StatusCode, body.backup, body.Error
}

func unpacked(t *testing.T, file []byte) string {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func packed(t *testing.T, contents string) []byte {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := io.WriteString(w, contents); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestADownloadedBackupUploadedToAFreshInstallIsTheSameBackup(t *testing.T) {
	t.Parallel()
	for name, setUp := range map[string]func(*testing.T) (*app, *browser){
		"plex": func(t *testing.T) (*app, *browser) {
			p := startApp(t)
			b, srv := animeSetup(t, p)
			srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "The Journey's End", ViewCount: 2, LastViewedAt: 1767323051, ViewOffset: 300000, GUIDs: []string{"tvdb://1"}})
			srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, WithoutNumber: true, Title: "Recap", WithoutFile: true})
			b.mustAdd(srv.URL)
			return p, b
		},
		"jellyfin": func(t *testing.T) (*app, *browser) {
			p, b, srv := jellyfinOnly(t)
			srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 5, NumberEnd: 6, Title: "Phantoms / Hero", PlayedBy: playedByAlice(3)})
			b.mustAddJellyfin(srv)
			return p, b
		},
		"anilist": func(t *testing.T) (*app, *browser) {
			p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "COMPLETED", Progress: 28, Details: &anilisttest.EntryDetails{
				Score: 85, Private: true, Notes: "Cried at the end", CustomLists: []string{"Favourites"}, AdvancedScores: map[string]float64{"Story": 92.5}, StartedAt: anilisttest.FuzzyDate{Year: new(2024)},
			}})
			p.anilist.SetCustomLists("alice_anime", "Favourites")
			return p, b
		},
		"anilist, incomplete": func(t *testing.T) (*app, *browser) {
			p := startApp(t)
			b := p.signedIn("sub-alice", "Alice")
			linkedToList(p, b, privateAndPublic()...)
			return p, b
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			old, alice := setUp(t)
			old.clock.Advance(90 * time.Minute)
			made := alice.mustBackUpAll().Backups[0]

			resp, file := alice.downloadBackup(made.ID)

			if got, want := resp.Header.Get("Content-Disposition"), fmt.Sprintf(`attachment; filename="plex-ani-sync-backup-%d-%s-2026-01-01.json.gz"`, made.ID, made.Origin.Kind); got != want {
				t.Errorf("content disposition %q, want %q", got, want)
			}
			if got := resp.Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("cache control %q", got)
			}
			fresh := startApp(t, withEncryptionKey(bytes.Repeat([]byte{7}, 32)))
			fresh.clock.Advance(24 * time.Hour)
			bob := fresh.signedIn("sub-bob", "Bob")

			status, uploaded, _ := bob.uploadBackup(file)

			want := made
			want.ID, want.Trigger = uploaded.ID, "uploaded"
			if status != http.StatusOK || !reflect.DeepEqual(uploaded, want) {
				t.Errorf("uploading: status %d %+v, want %+v", status, uploaded, want)
			}
			if listed := bob.backups(); !reflect.DeepEqual(listed, []backup{want}) {
				t.Errorf("listed %+v, want %+v", listed, want)
			}
			if again := bob.mustDownloadBackup(uploaded.ID); !bytes.Equal(again, file) {
				t.Error("downloading the uploaded Backup gives another file")
			}
			assertDocument(t, unpacked(t, file), old.onlyBackupContents(t))
			assertNotStored(t, fresh.dbURL, file)
		})
	}
}

func aBackupFile(t *testing.T) (p *app, b *browser, file []byte) {
	t.Helper()
	p = startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetMachineIdentifier(func(string) string { return "machine-1" })
	addEpisodes(srv, "Frieren", 1, 1, 2, played(1))
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	file = b.mustDownloadBackup(made.ID)
	b.deleteBackup(made.ID)
	return p, b, file
}

func TestAFileThatIsNotAnIntactBackupIsRefusedWithAReasonAndSavesNothing(t *testing.T) {
	t.Parallel()
	p, b, file := aBackupFile(t)
	document := unpacked(t, file)
	flipped := bytes.Clone(file)
	flipped[len(flipped)/2] ^= 0xff
	wrongChecksum := bytes.Clone(file)
	wrongChecksum[len(wrongChecksum)-8] ^= 0xff
	edited := func(old, replacement string) []byte {
		if !strings.Contains(document, old) {
			t.Fatalf("%s isn't in %s", old, document)
		}
		return packed(t, strings.Replace(document, old, replacement, 1))
	}
	item := func(field string) []byte { return edited(`"season":1`, field) }

	for name, c := range map[string]struct {
		file []byte
		want string
	}{
		"empty":                    {nil, "backup_unrecognised"},
		"a picture":                {[]byte("\x89PNG\r\n\x1a\n"), "backup_unrecognised"},
		"other gzip":               {packed(t, "hello"), "backup_unrecognised"},
		"other JSON":               {packed(t, `{"format":"something-else","version":1}`), "backup_unrecognised"},
		"a JSON list":              {packed(t, `[]`), "backup_unrecognised"},
		"version 0":                {edited(`"version":1`, `"version":0`), "backup_unrecognised"},
		"cut short":                {file[:len(file)-20], "backup_damaged"},
		"altered":                  {flipped, "backup_damaged"},
		"wrong checksum":           {wrongChecksum, "backup_damaged"},
		"extra data":               {append(bytes.Clone(file), "more"...), "backup_damaged"},
		"newer version":            {edited(`"version":1`, `"version":2`), "backup_newer_version"},
		"newer, unreadable fields": {packed(t, `{"format":"plex-ani-sync-backup","version":2,"origin":"plex"}`), "backup_newer_version"},
		"unknown kind":             {edited(`"kind":"plex"`, `"kind":"emby"`), "backup_unknown_kind"},
		"no kind":                  {edited(`"kind":"plex",`, ``), "backup_unknown_kind"},
		"another kind's identity":  {edited(`"kind":"plex"`, `"kind":"jellyfin"`), "backup_invalid"},
		"no identity":              {edited(`"identity":"plex:machine-1"`, `"identity":"plex:"`), "backup_invalid"},
		"script as address":        {edited(`"address":"http`, `"address":"javascript`), "backup_invalid"},
		"credentials in address":   {edited(`"address":"http://`, `"address":"http://me:secret@`), "backup_invalid"},
		"no contents":              {edited(`"mediaSource"`, `"other"`), "backup_invalid"},
		"no episodes":              {edited(`"libraries"`, `"other"`), "backup_invalid"},
		"no date":                  {edited(`"madeAt"`, `"other"`), "backup_invalid"},
		"made in the future":       {edited(`"madeAt":"2026-01-01`, `"madeAt":"2026-01-04`), "backup_invalid"},
		"made before this project": {edited(`"madeAt":"2026`, `"madeAt":"2006`), "backup_invalid"},
		"unreadable date":          {edited(`"madeAt":"2026-01-01`, `"madeAt":"2026-02-31`), "backup_invalid"},
		"no item ID":               {edited(`"itemId"`, `"other"`), "backup_invalid"},
		"a path as item ID":        {edited(plexItem(0), `../../identity`), "backup_invalid"},
		"repeated item ID":         {edited(plexItem(1), plexItem(0)), "backup_invalid"},
		"no library key":           {edited(`"key"`, `"other"`), "backup_invalid"},
		"NUL in a title":           {edited(`"title":"Frieren"`, `"title":"Fri\u0000eren"`), "backup_invalid"},
		"negative season":          {item(`"season":-1`), "backup_invalid"},
		"fractional season":        {item(`"season":1.5`), "backup_invalid"},
		"huge season":              {item(`"season":2147483648`), "backup_invalid"},
		"negative number":          {edited(`"number":1`, `"number":-1`), "backup_invalid"},
		"last number before first": {item(`"season":1,"lastNumber":0`), "backup_invalid"},
		"countless episodes":       {item(`"season":1,"lastNumber":2000000000`), "backup_invalid"},
		"last number alone":        {edited(`"number":1`, `"lastNumber":2`), "backup_invalid"},
		"negative play count":      {edited(`"playCount":`, `"playCount":-`), "backup_invalid"},
		"negative resume position": {edited(`"resumePositionMs":0`, `"resumePositionMs":-1`), "backup_invalid"},
		"endless resume position":  {edited(`"resumePositionMs":0`, `"resumePositionMs":9000000000000000000`), "backup_invalid"},
		"played in year 1":         {edited(`"lastPlayedAt":"20`, `"lastPlayedAt":"00`), "backup_invalid"},
		"played after the backup":  {edited(`"lastPlayedAt":"20`, `"lastPlayedAt":"21`), "backup_invalid"},
		"watched isn't a boolean":  {edited(`"watched":true`, `"watched":"yes"`), "backup_invalid"},
	} {
		status, _, code := b.uploadBackup(c.file)
		if status != http.StatusBadRequest || code != c.want {
			t.Errorf("%s: status %d %q, want 400 %q", name, status, code, c.want)
		}
	}
	if listed := b.backups(); len(listed) != 0 || len(p.backupContents(t)) != 0 {
		t.Errorf("listed %+v, want nothing saved", listed)
	}
	if status, _, code := b.uploadBackup(file); status != http.StatusOK {
		t.Errorf("the unaltered file: status %d %q", status, code)
	}
}

func TestAFileOfAnAniListThatCannotBeTrueIsRefused(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t,
		anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 3, Episodes: new(12), Details: &anilisttest.EntryDetails{
			ID: 77, Score: 85, Rewatches: 2, Priority: 4, AdvancedScores: map[string]float64{"Story": 92}, StartedAt: anilisttest.FuzzyDate{Year: new(2024), Month: new(3), Day: new(5)}, UpdatedAt: 1767323047,
		}},
		anilisttest.ListEntry{MediaID: 20, Status: "PLANNING", Details: &anilisttest.EntryDetails{ID: 78}},
	)
	made := b.mustBackUpAll().Backups[0]
	document := unpacked(t, b.mustDownloadBackup(made.ID))
	b.deleteBackup(made.ID)
	identity := fmt.Sprintf(`"anilist:%d"`, p.anilist.UserID("alice_anime"))

	for name, edit := range map[string][2]string{
		"a server's contents too": {`"tracker":`, `"mediaSource":{"libraries":[]},"tracker":`},
		"a server's kind":         {`"kind":"anilist"`, `"kind":"plex"`},
		"no list":                 {`"tracker":`, `"other":`},
		"no entries":              {`"entries":`, `"other":`},
		"a server's identity":     {identity, `"plex:machine-1"`},
		"no account ID":           {identity, `"anilist:"`},
		"a name as account ID":    {identity, `"anilist:alice"`},
		"no account name":         {`"address":"alice_anime"`, `"address":""`},
		"no entry ID":             {`"entryId":77`, `"other":77`},
		"repeated entry ID":       {`"entryId":78`, `"entryId":77`},
		"no media ID":             {`"mediaId":10`, `"mediaId":0`},
		"repeated media ID":       {`"mediaId":20`, `"mediaId":10`},
		"huge media ID":           {`"mediaId":10`, `"mediaId":2147483648`},
		"unknown status":          {`"status":"CURRENT"`, `"status":"WATCHED"`},
		"no status":               {`"status":"CURRENT"`, `"other":""`},
		"negative progress":       {`"progress":3`, `"progress":-3`},
		"negative rewatches":      {`"rewatches":2`, `"rewatches":-2`},
		"negative priority":       {`"priority":4`, `"priority":-4`},
		"negative total":          {`"episodes":12`, `"episodes":-12`},
		"score over 100":          {`"score":85`, `"score":100.5`},
		"negative score":          {`"score":85`, `"score":-1`},
		"advanced score over 100": {`"Story":92`, `"Story":920`},
		"month 13":                {`"month":3`, `"month":13`},
		"day 32":                  {`"day":5`, `"day":32`},
		"year 0":                  {`"year":2024`, `"year":0`},
		"updated after the file":  {`"updatedAt":"2026`, `"updatedAt":"2126`},
		"privacy isn't a boolean": {`"private":false`, `"private":"no"`},
		"script as incomplete":    {`"tracker":`, `"incomplete":"<script>","tracker":`},
	} {
		if !strings.Contains(document, edit[0]) {
			t.Fatalf("%s isn't in %s", edit[0], document)
		}
		status, _, code := b.uploadBackup(packed(t, strings.Replace(document, edit[0], edit[1], 1)))
		if status != http.StatusBadRequest || code != "backup_invalid" {
			t.Errorf("%s: status %d %q, want 400 backup_invalid", name, status, code)
		}
	}
	if listed := b.backups(); len(listed) != 0 {
		t.Errorf("listed %+v, want nothing saved", listed)
	}
	if status, _, code := b.uploadBackup(packed(t, document)); status != http.StatusOK {
		t.Errorf("the unaltered file: status %d %q", status, code)
	}
}

func documentOf(episodes int) string {
	var items strings.Builder
	for i := range episodes {
		if i > 0 {
			items.WriteByte(',')
		}
		fmt.Fprintf(&items, `{"itemId":"%032x","season":1,"number":%d,"title":"The Journey's End","externalIds":{"tvdb":"%d","imdb":"tt%d"},`+
			`"files":["/data/media/anime/Frieren Beyond Journey's End (2023) {tvdb-424536}/Season 01/Frieren Beyond Journey's End (2023) - S01E%d - The Journey's End [Bluray-1080p][Opus 2.0][x265].mkv"],`+
			`"watched":true,"lastPlayedAt":"2025-06-01T12:%02d:%02d.1234567Z","playCount":1,"resumePositionMs":0}`, uint64(i)*0x9e3779b97f4a7c15, i, i, i, i, i/60%60, i%60)
	}
	return documentHolding(`{"title":"Frieren","items":[` + items.String() + `]}`)
}

func documentHolding(shows string) string {
	return `{"format":"plex-ani-sync-backup","version":1,"madeAt":"2026-01-01T00:00:00Z","origin":{"kind":"jellyfin","address":"http://jellyfin.local:8096","identity":"jellyfin:server:user"},` +
		`"mediaSource":{"libraries":[{"key":"anime","title":"Anime","shows":[` + shows + `]}]}}`
}

func TestABackupOfABigServerCanBeUploadedButOneTooLargeToReadIsRefused(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")

	if status, uploaded, code := b.uploadBackup(packed(t, documentOf(100_000))); status != http.StatusOK || uploaded.Items != 100_000 {
		t.Errorf("100,000 episodes: status %d %q %+v", status, code, uploaded)
	}
	for name, file := range map[string][]byte{
		"as sent":              make([]byte, server.MaxBackupFileBytes+1),
		"once decompressed":    packed(t, strings.Repeat(" ", 200<<20)+documentOf(1)),
		"in list elements":     packed(t, documentHolding(`{"items":[`+strings.Repeat("null,", 5_000_000)+`null]}`)),
		"in nested list items": packed(t, documentHolding(`{"items":[{"itemId":"1","files":[`+strings.Repeat(`"",`, 5_000_000)+`""]}]}`)),
	} {
		if status, _, code := b.uploadBackup(file); status != http.StatusRequestEntityTooLarge || code != "body_too_large" {
			t.Errorf("too large %s: status %d %q, want 413", name, status, code)
		}
	}
	if listed := b.backups(); len(listed) != 1 {
		t.Errorf("listed %+v, want only the one that was accepted", listed)
	}
}

func TestADownloadedBackupHoldsNoCredentials(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials())
	b, plex := animeSetup(t, p)
	authorisedOnList(p, b, privateAndPublic()...)
	addEpisodes(plex, "Frieren", 1, 1, 1, nil)
	b.mustAdd(plex.URL)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	b.mustAddJellyfin(jellyfin)
	secrets := append(jellyfin.IssuedTokens(), "tok-a", jellyfinPassword, anilisttest.ClientSecret)
	secrets = append(secrets, p.anilist.IssuedTokens()...)
	for _, s := range jellyfin.Sessions() {
		secrets = append(secrets, s.DeviceID)
	}
	for _, c := range b.cookies {
		secrets = append(secrets, c.Value)
	}

	made := b.mustBackUpAll().Backups

	if len(made) != 3 {
		t.Fatalf("made %+v, want 3", made)
	}
	for _, m := range made {
		contents := unpacked(t, b.mustDownloadBackup(m.ID))
		for _, secret := range secrets {
			if secret != "" && strings.Contains(contents, secret) {
				t.Errorf("the file of %s holds %q", m.Origin.Kind, secret)
			}
		}
	}
}

func TestBackupFilesAreOnlyForTheirSignedInUser(t *testing.T) {
	t.Parallel()
	p, alice, file := aBackupFile(t)
	_, uploaded, _ := alice.uploadBackup(file)
	bob, nobody := p.signedIn("sub-bob", "Bob"), p.browser()

	bobs, _ := bob.downloadBackup(uploaded.ID)
	unknown, _ := alice.downloadBackup(uploaded.ID + 1)
	withoutSession, _ := nobody.downloadBackup(uploaded.ID)
	uploadStatus, _, _ := nobody.uploadBackup(file)

	if bobs.StatusCode != http.StatusNotFound || unknown.StatusCode != http.StatusNotFound {
		t.Errorf("another user's: status %d, an unknown one: %d, want 404 for both", bobs.StatusCode, unknown.StatusCode)
	}
	if withoutSession.StatusCode != http.StatusUnauthorized || uploadStatus != http.StatusUnauthorized {
		t.Errorf("without a session, downloading: status %d, uploading: %d, want 401 for both", withoutSession.StatusCode, uploadStatus)
	}
	if listed := bob.backups(); len(listed) != 0 || len(alice.backups()) != 1 {
		t.Errorf("bob has %+v, want none", listed)
	}
}
