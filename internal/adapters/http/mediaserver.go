package httpadapter

import (
	"net/http"
	"time"
)

// newMediaServerClient doesn't follow redirects, which could carry credentials to another server.
func newMediaServerClient() *http.Client {
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
