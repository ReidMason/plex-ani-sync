package postgres

import (
	"context"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres/internal/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// notNull is for a comparison with every key, which is never true against NULL.
func notNull(keys []string) []string {
	if keys == nil {
		return []string{}
	}
	return keys
}

func (s *Store) ListMirrorItems(ctx context.Context, userID int64) ([]store.MirrorItem, error) {
	rows, err := s.q.ListMirrorItems(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.MirrorItem, len(rows))
	for i, r := range rows {
		out[i] = store.MirrorItem{MediaSourceID: r.MediaSourceID, MirrorItemOwner: store.MirrorItemOwner{ServerIdentity: r.ServerIdentity, AccountID: r.AccountID}, MirrorItemState: store.MirrorItemState{
			LibraryKey: r.LibraryKey, ItemID: r.ItemID, Watched: r.Watched, CopiedFrom: r.CopiedFrom, AddedAt: timePtr(r.AddedAt), ReadAt: r.ReadAt.Time,
			UnwatchedSince: timePtr(r.UnwatchedSince), WaitingEpisodes: r.WaitingEpisodes, OutstandingSince: timePtr(r.OutstandingSince), ShowTVDBID: r.ShowTvdbID.Int64, Episodes: r.Episodes,
			ShownPlayedAt: timePtr(r.ShownPlayedAt), PlayNoticedAt: timePtr(r.PlayNoticedAt),
		}}
	}
	return out, nil
}

func (s *Store) ListMirrorMarksSinceRead(ctx context.Context, userID int64) ([]store.MirrorMark, error) {
	rows, err := s.q.ListMirrorMarksSinceRead(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]store.MirrorMark, len(rows))
	for i, r := range rows {
		out[i] = store.MirrorMark{MediaSourceIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, MarkedAs: store.MarkedAs(r.MarkedAs), AttemptedAt: r.AttemptedAt.Time, ShownPlayedAt: timePtr(r.ShownPlayedAt), RealPlayedAt: timePtr(r.RealPlayedAt)}
	}
	return out, nil
}

// SaveMirrorItems locks the choices first, so that one made meanwhile still forgets the items.
func (s *Store) SaveMirrorItems(ctx context.Context, owner store.MirrorItemOwner, mediaSourceIDs []int64, items []store.MirrorItemState) error {
	included, err := s.q.LockSourcesInMirror(ctx, mediaSourceIDs)
	if err != nil || len(included) == 0 || len(items) == 0 {
		return err
	}
	if err := s.q.LockMirrorLibraries(ctx, included); err != nil {
		return err
	}
	params := dbgen.UpsertMirrorItemsParams{ServerIdentity: owner.ServerIdentity, AccountID: owner.AccountID, MediaSourceIds: included}
	for _, i := range items {
		params.LibraryKeys = append(params.LibraryKeys, i.LibraryKey)
		params.ItemIds = append(params.ItemIds, i.ItemID)
		params.Watched = append(params.Watched, i.Watched)
		params.CopiedFrom = append(params.CopiedFrom, i.CopiedFrom)
		params.AddedAt = append(params.AddedAt, tsOrNull(i.AddedAt))
		params.ReadAt = append(params.ReadAt, ts(i.ReadAt))
		params.UnwatchedSince = append(params.UnwatchedSince, tsOrNull(i.UnwatchedSince))
		params.WaitingEpisodes = append(params.WaitingEpisodes, i.WaitingEpisodes)
		params.OutstandingSince = append(params.OutstandingSince, tsOrNull(i.OutstandingSince))
		params.ShowTvdbIds = append(params.ShowTvdbIds, i.ShowTVDBID)
		params.Episodes = append(params.Episodes, i.Episodes)
		params.ShownPlayedAt = append(params.ShownPlayedAt, tsOrNull(i.ShownPlayedAt))
		params.PlayNoticedAt = append(params.PlayNoticedAt, tsOrNull(i.PlayNoticedAt))
	}
	return s.q.UpsertMirrorItems(ctx, params)
}

func (s *Store) ForgetMirrorItems(ctx context.Context, items []store.MirrorItemKey) error {
	if len(items) == 0 {
		return nil
	}
	var params dbgen.DeleteMirrorItemsParams
	for _, i := range items {
		params.MediaSourceIds = append(params.MediaSourceIds, i.MediaSourceID)
		params.LibraryKeys = append(params.LibraryKeys, i.LibraryKey)
		params.ItemIds = append(params.ItemIds, i.ItemID)
	}
	return s.q.DeleteMirrorItems(ctx, params)
}

func (s *Store) StopCopyingFrom(ctx context.Context, mediaSourceID int64) error {
	return s.q.StopCopyingFromMediaSource(ctx, mediaSourceID)
}

func (s *Store) ForgetMirrorItemsOf(ctx context.Context, mediaSourceID int64) error {
	return s.q.DeleteMirrorItemsOfMediaSource(ctx, mediaSourceID)
}
