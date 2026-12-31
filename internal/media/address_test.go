package media_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

func TestServerURLCandidatesPreferHTTPSUnlessASchemeIsGiven(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][]string{
		" plex.example.com/ ":     {"https://plex.example.com", "http://plex.example.com"},
		"10.0.0.2:8096/jellyfin":  {"https://10.0.0.2:8096/jellyfin", "http://10.0.0.2:8096/jellyfin"},
		"http://plex.example.com": {"http://plex.example.com"},
	} {
		if got, err := media.ServerURLCandidates(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := media.ServerURLCandidates(" "); !errors.Is(err, media.ErrInvalidURL) {
		t.Errorf("blank err = %v, want ErrInvalidURL", err)
	}
}

func TestNormalizeServerURL(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"192.168.1.5:32400":          "http://192.168.1.5:32400",
		"plex.example.com":           "http://plex.example.com",
		" https://plex.example.com/": "https://plex.example.com",
		"HTTP://10.0.0.2:32400":      "http://10.0.0.2:32400",
	}
	for in, want := range cases {
		got, err := media.NormalizeServerURL(in)
		if err != nil || got != want {
			t.Errorf("%q -> %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://x.com", "file:///etc/passwd", "http://", "javascript:alert(1)", "http://a b"} {
		if _, err := media.NormalizeServerURL(in); !errors.Is(err, media.ErrInvalidURL) {
			t.Errorf("%q err = %v, want ErrInvalidURL", in, err)
		}
	}
}
