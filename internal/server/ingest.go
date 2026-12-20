package server

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mappings"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	originCustom       = "custom"
	originDataset      = "dataset"
	datasetFetchWindow = 2 * time.Minute

	defaultDatasetRefreshInterval = 24 * time.Hour
)

type datasetSync struct {
	db            store.Store
	fribbURL      string
	animeListsURL string
	custom        []mappings.Mapping
	logger        *slog.Logger
}

func (d datasetSync) loadAtStartup(ctx context.Context) error {
	changed, err := d.customChanged(ctx)
	if err != nil {
		return err
	}
	if err := d.replaceCustom(ctx); err != nil {
		return err
	}
	n, err := d.db.CountMappings(ctx)
	if err != nil || (!changed && n > int64(len(d.custom))) {
		return err
	}
	if err := d.refresh(ctx); err != nil {
		d.logger.Warn("could not load mapping dataset", "error", err)
	}
	return nil
}

func (d datasetSync) refreshOnTick(ctx context.Context) {
	if err := d.refresh(ctx); err != nil && ctx.Err() == nil {
		d.logger.Warn("could not refresh mapping dataset", "error", err)
	}
}

func (d datasetSync) customChanged(ctx context.Context) (bool, error) {
	stored, err := d.db.ListCustomMappings(ctx)
	if err != nil {
		return false, err
	}
	return !reflect.DeepEqual(stored, toMappingRows(d.custom)), nil
}

func (d datasetSync) refresh(ctx context.Context) error {
	fetchCtx, cancel := context.WithTimeout(ctx, datasetFetchWindow)
	defer cancel()
	data, err := mappings.FetchFribb(fetchCtx, http.DefaultClient, d.fribbURL)
	if err != nil {
		return err
	}
	lists, err := mappings.FetchAnimeLists(fetchCtx, http.DefaultClient, d.animeListsURL)
	if err != nil {
		return err
	}
	resolved := mappings.Resolve(data.Rows, lists, d.custom)
	if err := d.replaceDataset(ctx, resolved, data.Links); err != nil {
		return err
	}
	d.logger.Info("mapping dataset refreshed", "mappings", len(resolved), "links", len(data.Links))
	return nil
}

func (d datasetSync) replaceCustom(ctx context.Context) error {
	return d.db.InTx(ctx, func(tx store.Store) error {
		if err := tx.DeleteCustomMappings(ctx); err != nil {
			return err
		}
		return tx.InsertMappings(ctx, originCustom, toMappingRows(d.custom))
	})
}

func (d datasetSync) replaceDataset(ctx context.Context, resolved []mappings.Mapping, idLinks []mappings.IDLink) error {
	links := make([]store.TMDBLink, 0, len(idLinks))
	for _, l := range idLinks {
		links = append(links, store.TMDBLink{TMDBID: int64(l.TMDBID), TVDBID: int64(l.TVDBID)})
	}
	return d.db.InTx(ctx, func(tx store.Store) error {
		if err := tx.DeleteDatasetMappings(ctx); err != nil {
			return err
		}
		if err := tx.InsertMappings(ctx, originDataset, toMappingRows(resolved)); err != nil {
			return err
		}
		if err := tx.DeleteTMDBLinks(ctx); err != nil {
			return err
		}
		return tx.InsertTMDBLinks(ctx, links)
	})
}

func toMappingRows(resolved []mappings.Mapping) []store.Mapping {
	rows := make([]store.Mapping, 0, len(resolved))
	for _, m := range resolved {
		rows = append(rows, store.Mapping{
			TVDBID: int64(m.TVDBID), TVDBSeason: m.Season, FirstEpisode: m.Episodes.First, LastEpisode: m.Episodes.Last,
			AniListID: int64(m.AniListID), EntryFirstEpisode: m.Entry.First, EntryLastEpisode: m.Entry.Last, AniDBID: m.AniDBID,
		})
	}
	return rows
}
