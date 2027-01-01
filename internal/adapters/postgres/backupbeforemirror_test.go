package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestBackupsMadeBeforeAMirrorStayWhenRolledBack(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	id, err := s.InsertBackup(ctx, store.NewBackup{
		UserID: uid, MadeAt: time.Now(), Trigger: "before_mirror", Origin: store.BackupOrigin{Kind: "plex"}, Items: 1, ContentsEncrypted: []byte("sealed"),
	})
	if err != nil {
		t.Fatal(err)
	}
	migrations, _ := migrationsOf(t)

	if _, err := migrations.DownTo(ctx, 43); err != nil {
		t.Fatal(err)
	}
	left, err := s.ListBackups(ctx, uid)
	if err != nil || len(left) != 1 || left[0].ID != id || left[0].Trigger != "before_restore" {
		t.Errorf("backups %+v, %v, want it as one made before a restore", left, err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}
}
