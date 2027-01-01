package httpadapter

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

var (
	errRefused       = errors.New("request refused")
	errStillUnplayed = errors.New("accepted, but still unplayed")
	errStillPlayed   = errors.New("accepted, but still played")
)

// A server that answers with an error of its own, or a proxy that gave up waiting for it, can still carry the request out.
func isRefusal(status int) bool {
	return status >= http.StatusBadRequest && status < http.StatusInternalServerError && status != http.StatusRequestTimeout
}

// whyUnplayed explains an item that wasn't seen played after a mark. readErr is from reading it back.
func whyUnplayed(markErr, readErr error) error {
	return whyUnchanged(markErr, readErr, errStillUnplayed)
}

func whyUnchanged(markErr, readErr, unchanged error) error {
	if errors.Is(markErr, errRefused) {
		if errors.Is(readErr, media.ErrItemGone) {
			return readErr
		}
		if readErr == nil {
			return markErr
		}
	}
	if markErr == nil {
		markErr = unchanged
	}
	return fmt.Errorf("%w: %w", media.ErrUnconfirmed, errors.Join(markErr, readErr))
}

// unreachable keeps the reason for the log, without the address, whose query can hold secrets.
func unreachable(req *http.Request, cause error) error {
	var withURL *url.Error
	if errors.As(cause, &withURL) {
		cause = withURL.Err
	}
	return fmt.Errorf("%w: %s %s: %s", media.ErrUnreachable, req.Method, req.URL.Path, withoutAddress(cause))
}

func withoutAddress(cause error) string {
	var lookup *net.DNSError
	var certificate x509.HostnameError
	var connection *net.OpError
	switch {
	case errors.As(cause, &lookup) && lookup.IsNotFound:
		return "no such host"
	case errors.As(cause, &lookup):
		return "could not look up the host"
	case errors.As(cause, &certificate):
		return "the certificate is for another host"
	case errors.As(cause, &connection):
		return connection.Err.Error()
	}
	return cause.Error()
}

const (
	mediaServerTimeout = 5 * time.Second
	// A server can take far longer over a page of a big Library than over anything else.
	libraryReadTimeout = 30 * time.Second
)

// newLibraryClient still gives up quickly on a server that can't be connected to.
func newLibraryClient() *http.Client {
	client := newMediaServerClient()
	client.Timeout = libraryReadTimeout
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: mediaServerTimeout, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = mediaServerTimeout
	client.Transport = transport
	return client
}

// A redirect could carry credentials to another server.
func newMediaServerClient() *http.Client {
	return &http.Client{
		Timeout:       mediaServerTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
