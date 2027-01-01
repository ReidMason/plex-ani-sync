package httpadapter

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestWhyAServerIsUnreachableHoldsNoAddress(t *testing.T) {
	t.Parallel()
	address := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 32400}
	for want, cause := range map[string]error{
		"connection refused":                  &net.OpError{Op: "dial", Net: "tcp", Addr: address, Err: errors.New("connection refused")},
		"no such host":                        &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "plex.home", Server: "192.0.2.7:53", IsNotFound: true}},
		"could not look up the host":          &net.DNSError{Name: "plex.home", Server: "192.0.2.7:53", IsTimeout: true},
		"the certificate is for another host": fmt.Errorf("tls: %w", x509.HostnameError{Certificate: &x509.Certificate{DNSNames: []string{"other.home"}}, Host: "plex.home"}),
	} {
		if got := withoutAddress(cause); got != want || strings.Contains(got, "192.0.2.7") {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
