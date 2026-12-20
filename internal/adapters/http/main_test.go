package httpadapter_test

import (
	"os"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/loopbacktest"
)

func TestMain(m *testing.M) { os.Exit(loopbacktest.Run(m)) }
