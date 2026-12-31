package httpadapter

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

var (
	errRefused       = errors.New("request refused")
	errStillUnplayed = errors.New("accepted, but still unplayed")
)

// A server that answers with an error of its own, or a proxy that gave up waiting for it, can still carry the request out.
func isRefusal(status int) bool {
	return status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusRequestTimeout
}

// whyUnplayed explains an item that wasn't seen played after a mark. readErr is from reading it back.
func whyUnplayed(markErr, readErr error) error {
	if errors.Is(markErr, errRefused) {
		if errors.Is(readErr, media.ErrItemGone) {
			return readErr
		}
		if readErr == nil {
			return markErr
		}
	}
	if markErr == nil {
		markErr = errStillUnplayed
	}
	return fmt.Errorf("%w: %w", media.ErrUnconfirmed, errors.Join(markErr, readErr))
}

// A redirect could carry credentials to another server.
func newMediaServerClient() *http.Client {
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
