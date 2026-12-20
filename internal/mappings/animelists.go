package mappings

import ()

// SeasonSpan is one Anime-Lists `mapping`: Entry episodes First..Last are TVDB Season episodes shifted by Offset.
type SeasonSpan struct {
	Season int
	First  int
	Last   int
	Offset int
}

// AnimeLists holds the usable episode-level mappings from Anime-Lists, keyed by AniDB ID.
type AnimeLists map[int][]SeasonSpan
