package mappings

import "context"

// IDLink says a TMDB show ID and a TVDB show ID identify the same Show.
type IDLink struct {
	TMDBID int
	TVDBID int
}

// Dataset is the parsed content of Fribb's list.
type Dataset struct {
	Rows  []Row
	Links []IDLink
}

// DatasetSource downloads the mapping datasets.
type DatasetSource interface {
	Fribb(ctx context.Context) (Dataset, error)
	AnimeLists(ctx context.Context) (AnimeLists, error)
}
