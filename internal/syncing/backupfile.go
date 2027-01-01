package syncing

import (
	"context"
	"fmt"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const backupUploaded backupTrigger = "uploaded"

// BackupFile returns what a saved Backup was made of and its file, or store.ErrNotFound when it is not the user's.
func (sy *syncer) BackupFile(ctx context.Context, userID, id int64) (store.BackupContents, []byte, error) {
	saved, err := sy.db.BackupContents(ctx, id, userID)
	if err != nil {
		return store.BackupContents{}, nil, err
	}
	file, err := sy.box.Open(saved.Encrypted)
	if err != nil {
		return store.BackupContents{}, nil, fmt.Errorf("decrypting backup %d: %w", id, err)
	}
	return saved, file, nil
}

// UploadBackup saves a downloaded Backup as it is. A file that can't be trusted gives one of the errors of backup.Decode.
func (sy *syncer) UploadBackup(ctx context.Context, userID int64, file []byte) (Backup, error) {
	document, err := sy.decodeUpload(file)
	if err != nil {
		sy.logger.Warn("uploaded backup refused", "user_id", userID, "error", err)
		return Backup{}, err
	}
	saved, err := sy.storeBackup(ctx, userID, document, file, backupUploaded)
	if err == nil {
		sy.logger.Info("backup uploaded", "user_id", userID, "backup_id", saved.ID, "items", saved.Items)
	}
	return saved, err
}

// decodeUpload reads one file at a time, as each can take a few hundred megabytes of memory.
func (sy *syncer) decodeUpload(file []byte) (backup.Document, error) {
	sy.decodingUpload.Lock()
	defer sy.decodingUpload.Unlock()
	document, err := backup.Decode(file)
	if err == nil && document.MadeAt.After(sy.now().Add(backup.ClockTolerance)) {
		err = fmt.Errorf("%w: made in the future", backup.ErrInvalid)
	}
	return document, err
}
