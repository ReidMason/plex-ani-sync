package jellyfinservertest

import (
	"cmp"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type library struct {
	key, collectionType, name string
	hidden, failing           bool
	episodes                  []Episode
	providerIDs               map[string]map[string]string
	// contents is the library whose folder this one shares, if any.
	contents *library
}

// Episode describes one episode of a show in a library. PlayedBy and StartedBy hold when each user last played it, by username; a zero time leaves the date out.
// Without PlayCounts, either counts as one play, as Jellyfin counts from when playback starts.
type Episode struct {
	// ID defaults to one made from the library and how many episodes it has. ShowID defaults to one made from the Show.
	ID, ShowID          string
	Show                string
	Season              int
	Number              int
	NumberEnd           int
	WithoutSeason       bool
	WithoutNumber       bool
	Virtual             bool
	Title               string
	PlayedBy, StartedBy map[string]time.Time
	PlayCounts          map[string]int
	ResumePositions     map[string]time.Duration
	// ProviderIDs are by Jellyfin's provider names, such as "Tvdb".
	ProviderIDs map[string]string
	// Path defaults to one of its own, which no other server has.
	Path        string
	WithoutPath bool
	// OtherVersions has the paths of any further versions of the file.
	OtherVersions []string

	addedAt                 time.Time
	withoutAddedAt, missing bool
}

// AddLibrary adds a library of the given Jellyfin collection type, such as "tvshows" or "movies". An empty type is left out, as for mixed content.
func (s *Server) AddLibrary(key, collectionType, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libraries = append(s.libraries, &library{key: key, collectionType: collectionType, name: name, providerIDs: map[string]map[string]string{}})
}

// AddLibraryOver adds a library over the same folder as another, so that both list the same items.
func (s *Server) AddLibraryOver(key, name, otherKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libraries = append(s.libraries, &library{key: key, collectionType: "tvshows", name: name, contents: s.library(otherKey)})
}

func (s *Server) RemoveLibrary(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libraries = slices.DeleteFunc(s.libraries, func(l *library) bool { return l.key == key })
}

// HideLibrary leaves a library off the home screen, so it is only listed on request.
func (s *Server) HideLibrary(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.library(key).hidden = true
}

// FailLibrary answers 500 for one library's items while the server's other endpoints keep working.
func (s *Server) FailLibrary(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.library(key).failing = true
}

// HideVersions leaves out the versions of an item that is asked for by ID. No recording shows Jellyfin doing so.
func (s *Server) HideVersions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hidesVersions = true
}

func (s *Server) AddEpisode(libraryKey string, e Episode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.library(libraryKey)
	l.episodes = append(l.episodes, e)
}

// SetProviderIDs takes IDs by Jellyfin's provider names, such as "Tvdb".
func (s *Server) SetProviderIDs(libraryKey, show string, ids map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.library(libraryKey).providerIDs[show] = ids
}

// RevokeTokens ends every sign-in, as removing the devices in Jellyfin does, until restore is called.
func (s *Server) RevokeTokens() (restore func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	revoked := maps.Clone(s.sessions)
	clear(s.sessions)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		maps.Copy(s.sessions, revoked)
	}
}

// Garble answers every request with 200 and JSON that isn't Jellyfin's, as a proxy in front of a broken server can.
func (s *Server) Garble() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.garbled = true
}

// LoseEpisodes reports every episode in the totals but leaves the last one out.
func (s *Server) LoseEpisodes() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.losing = true
}

func (s *Server) library(key string) *library {
	for _, l := range s.libraries {
		if l.key == key {
			return l
		}
	}
	return nil
}

func (s *Server) asUser(next func(w http.ResponseWriter, r *http.Request, username string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		session, ok := s.sessions[authorizationOf(r)["Token"]]
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("userId") != session.UserID {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		for name, u := range s.users {
			if u.id == session.UserID {
				next(w, r, name)
				return
			}
		}
	}
}

func writeItems(w http.ResponseWriter, items []map[string]any, total, start int) {
	writeJSON(w, map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": start})
}

func (s *Server) userViews(w http.ResponseWriter, r *http.Request, _ string) {
	items := []map[string]any{}
	for _, l := range s.libraries {
		if l.hidden && r.URL.Query().Get("includeHidden") != "true" {
			continue
		}
		item := map[string]any{"Id": l.key, "Name": l.name, "Type": "CollectionFolder", "IsFolder": true, "LocationType": "FileSystem"}
		if l.collectionType != "" {
			item["CollectionType"] = l.collectionType
		}
		items = append(items, item)
	}
	writeItems(w, items, len(items), 0)
}

func (s *Server) items(w http.ResponseWriter, r *http.Request, username string) {
	q := r.URL.Query()
	if q.Has("ids") {
		s.itemsByID(w, strings.Split(q.Get("ids"), ","), fieldsOf(q), username)
		return
	}
	l, show := s.library(q.Get("parentId")), ""
	if l == nil {
		l, show = s.holderOf(q.Get("parentId"))
	}
	switch {
	case l == nil:
		http.Error(w, "Error processing request.", http.StatusBadRequest)
		return
	case l.failing:
		http.Error(w, "Error processing request.", http.StatusInternalServerError)
		return
	}
	if l.contents != nil {
		l = l.contents
	}
	var items []map[string]any
	switch q.Get("includeItemTypes") {
	case "Series":
		items = l.seriesItems()
	case "Episode":
		items = slices.DeleteFunc(s.episodeItems(l, username, q.Get("isMissing") == "false"), func(item map[string]any) bool { return show != "" && item["SeriesName"] != show })
		keepRequested(items, fieldsOf(q))
	}
	start, _ := strconv.Atoi(q.Get("startIndex"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil {
		limit = len(items)
	}
	total := len(items)
	if s.losing && total > 0 {
		items = items[:total-1]
	}
	start = min(start, len(items))
	writeItems(w, append([]map[string]any{}, items[start:min(start+limit, len(items))]...), total, start)
}

// holderOf finds the library that holds a Show by the ID of any of its copies. Jellyfin gives the episodes of all of them for one.
func (s *Server) holderOf(showID string) (l *library, show string) {
	for _, l := range s.libraries {
		for _, e := range l.episodes {
			if e.showID() == showID {
				return l, e.Show
			}
		}
	}
	return nil, ""
}

func fieldsOf(q url.Values) []string { return strings.Split(q.Get("fields"), ",") }

// Jellyfin only returns these when fields has them.
func keepRequested(items []map[string]any, fields []string) {
	for _, item := range items {
		for _, name := range []string{"Path", "DateCreated", "MediaSources", "MediaSourceCount"} {
			if !slices.Contains(fields, name) {
				delete(item, name)
			}
		}
	}
}

func (s *Server) itemsByID(w http.ResponseWriter, ids, fields []string, username string) {
	found := []map[string]any{}
	for _, l := range s.libraries {
		for _, item := range s.episodeItems(l, username, false) {
			if slices.Contains(ids, item["Id"].(string)) {
				found = append(found, item)
			}
		}
	}
	if l, show := s.holderOf(ids[0]); l != nil {
		found = append(found, map[string]any{"Id": ids[0], "Name": show, "Type": "Series", "ProviderIds": maps.Clone(l.providerIDs[show]), "LocationType": "FileSystem"})
	}
	if s.hidesVersions {
		fields = slices.DeleteFunc(fields, func(name string) bool { return name == "MediaSources" })
	}
	keepRequested(found, fields)
	writeItems(w, found, len(found), 0)
}

// DefaultPath is the path of an episode added without one, by its item ID.
func (s *Server) DefaultPath(itemID string) string { return "/media/" + s.id + "/" + itemID + ".mkv" }

func (l *library) itemID(index int) string {
	return cmp.Or(l.episodes[index].ID, l.key+"-episode-"+strconv.Itoa(index))
}

func (e *Episode) showID() string { return cmp.Or(e.ShowID, "series-"+e.Show) }

func (e *Episode) userData(username string) map[string]any {
	playedAt, played := e.PlayedBy[username]
	data := map[string]any{"Played": played, "PlayCount": e.playCount(username), "PlaybackPositionTicks": e.ResumePositions[username].Nanoseconds() / 100}
	if at := cmp.Or(playedAt, e.StartedBy[username]); !at.IsZero() {
		data["LastPlayedDate"] = at.UTC().Format("2006-01-02T15:04:05.0000000Z")
	}
	return data
}

func (l *library) seriesItems() []map[string]any {
	var items []map[string]any
	seen := map[string]bool{}
	for _, e := range l.episodes {
		if seen[e.Show] || e.missing {
			continue
		}
		seen[e.Show] = true
		ids := map[string]string{}
		for name, id := range l.providerIDs[e.Show] {
			ids[name] = id
		}
		items = append(items, map[string]any{"Id": e.showID(), "Name": e.Show, "Type": "Series", "ProviderIds": ids, "LocationType": "FileSystem"})
	}
	return items
}

func (s *Server) episodeItems(l *library, username string, withoutVirtual bool) []map[string]any {
	var items []map[string]any
	for i, e := range l.episodes {
		if e.missing || e.Virtual && withoutVirtual {
			continue
		}
		item := map[string]any{
			"Id": l.itemID(i), "Name": e.Title, "Type": "Episode", "UserData": e.userData(username),
			"SeriesId": e.showID(), "SeriesName": e.Show, "LocationType": "FileSystem",
			"ProviderIds": maps.Clone(e.ProviderIDs),
		}
		if e.ProviderIDs == nil {
			item["ProviderIds"] = map[string]string{}
		}
		if !e.withoutAddedAt {
			item["DateCreated"] = cmp.Or(e.addedAt, defaultAddedAt).UTC().Format("2006-01-02T15:04:05.0000000Z")
		}
		if !e.WithoutPath {
			path := cmp.Or(e.Path, s.DefaultPath(l.itemID(i)))
			item["Path"] = path
			sources := []map[string]any{{"Path": path}}
			for _, other := range e.OtherVersions {
				sources = append(sources, map[string]any{"Path": other})
			}
			item["MediaSources"] = sources
			if len(sources) > 1 {
				item["MediaSourceCount"] = len(sources)
			}
		}
		if e.Virtual {
			item["LocationType"] = "Virtual"
		}
		if !e.WithoutSeason {
			item["ParentIndexNumber"] = e.Season
		}
		if !e.WithoutNumber {
			item["IndexNumber"] = e.Number
		}
		if e.NumberEnd != 0 {
			item["IndexNumberEnd"] = e.NumberEnd
		}
		items = append(items, item)
	}
	return items
}
