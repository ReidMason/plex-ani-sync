package server

import (
	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/backup"
)

const (
	MaxApplyBodyBytes       = httpadapter.MaxApplyBodyBytes
	MaxBackupFileBytes      = backup.MaxEncodedBytes
	MaxMirrorApplyBodyBytes = httpadapter.MaxMirrorApplyBodyBytes
)
