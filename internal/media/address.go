package media

import (
	"errors"
	"net/url"
	"strings"
)

var ErrInvalidURL = errors.New("invalid media server url")

// ServerURLCandidates returns the normalised addresses to try in order: https then http when raw has no scheme, otherwise only the one given.
func ServerURLCandidates(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "://") {
		serverURL, err := NormalizeServerURL(raw)
		return []string{serverURL}, err
	}
	secure, err := NormalizeServerURL("https://" + raw)
	if err != nil {
		return nil, err
	}
	plain, err := NormalizeServerURL("http://" + raw)
	return []string{secure, plain}, err
}

// NormalizeServerURL accepts a bare host or an http/https URL and returns it without a trailing slash.
func NormalizeServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ErrInvalidURL
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", ErrInvalidURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", ErrInvalidURL
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}
