package httpadapter

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/ReidMason/plex-ani-sync/internal/mappings"
)

// Datasets downloads the Fribb and Anime-Lists mapping datasets.
type Datasets struct {
	fribbURL      string
	animeListsURL string
	http          *http.Client
}

func NewDatasets(fribbURL, animeListsURL string) *Datasets {
	return &Datasets{fribbURL: fribbURL, animeListsURL: animeListsURL, http: http.DefaultClient}
}

type fribbEntry struct {
	AniDBID   int `json:"anidb_id"`
	AniListID int `json:"anilist_id"`
	TVDBID    int `json:"tvdb_id"`
	TMDB      struct {
		TV int `json:"tv"`
	} `json:"themoviedb_id"`
	Season *struct {
		TVDB int `json:"tvdb"`
	} `json:"season"`
	EpisodeOffset *struct {
		TVDB int `json:"tvdb"`
	} `json:"episode_offset"`
}

// Fribb downloads and parses Fribb's anime-list-full.json.
func (d *Datasets) Fribb(ctx context.Context) (mappings.Dataset, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.fribbURL, nil)
	if err != nil {
		return mappings.Dataset{}, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return mappings.Dataset{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return mappings.Dataset{}, fmt.Errorf("fribb dataset: unexpected status %d", resp.StatusCode)
	}
	var entries []fribbEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return mappings.Dataset{}, fmt.Errorf("fribb dataset: %w", err)
	}
	slices.SortStableFunc(entries, func(a, b fribbEntry) int { return a.AniDBID - b.AniDBID })
	var data mappings.Dataset
	linked := map[int]bool{}
	for _, e := range entries {
		if e.TMDB.TV > 0 && e.TVDBID > 0 && !linked[e.TMDB.TV] {
			linked[e.TMDB.TV] = true
			data.Links = append(data.Links, mappings.IDLink{TMDBID: e.TMDB.TV, TVDBID: e.TVDBID})
		}
		season := 0
		if e.Season != nil {
			season = e.Season.TVDB
		}
		offset := 0
		if e.EpisodeOffset != nil {
			offset = e.EpisodeOffset.TVDB
		}
		data.Rows = append(data.Rows, mappings.Row{AniDBID: e.AniDBID, AniListID: e.AniListID, TVDBID: e.TVDBID, Season: season, EpisodeOffset: offset})
	}
	return data, nil
}

type xmlList struct {
	Anime []struct {
		AniDBID  string `xml:"anidbid,attr"`
		Mappings []struct {
			AniDBSeason string `xml:"anidbseason,attr"`
			TVDBSeason  string `xml:"tvdbseason,attr"`
			Start       string `xml:"start,attr"`
			End         string `xml:"end,attr"`
			Offset      string `xml:"offset,attr"`
		} `xml:"mapping-list>mapping"`
	} `xml:"anime"`
}

// AnimeLists downloads anime-list.xml, keeping only range mappings from AniDB season 1 into a TVDB season.
func (d *Datasets) AnimeLists(ctx context.Context) (mappings.AnimeLists, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.animeListsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anime-lists dataset: unexpected status %d", resp.StatusCode)
	}
	var doc xmlList
	if err := xml.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("anime-lists dataset: %w", err)
	}
	out := mappings.AnimeLists{}
	for _, a := range doc.Anime {
		anidb, err := strconv.Atoi(a.AniDBID)
		if err != nil {
			continue
		}
		for _, m := range a.Mappings {
			season, errS := strconv.Atoi(m.TVDBSeason)
			first, errF := strconv.Atoi(m.Start)
			last, errL := strconv.Atoi(m.End)
			if m.AniDBSeason != "1" || errS != nil || errF != nil || errL != nil || season <= 0 || first <= 0 || last < first {
				continue
			}
			offset := 0
			if m.Offset != "" {
				if offset, err = strconv.Atoi(m.Offset); err != nil {
					continue
				}
			}
			out[anidb] = append(out[anidb], mappings.SeasonSpan{Season: season, First: first, Last: last, Offset: offset})
		}
	}
	return out, nil
}
