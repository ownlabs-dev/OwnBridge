package remote

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// ErrPinMismatch: the server's certificate is not the pinned one.
var ErrPinMismatch = errors.New("the server's certificate is not the confirmed one")

// CertInfo describes the certificate a server showed, for the connection
// test: the person sees the fingerprint of a self-signed certificate and
// confirms it, which pins it.
type CertInfo struct {
	// Fingerprint is the SHA-256 of the leaf certificate's DER, lower-case
	// hex: the value stored as the pin.
	Fingerprint string `json:"fingerprint"`
	// Trusted tells whether the chain is valid for the host name with the
	// trusted authorities (normal verification would accept it).
	Trusted  bool      `json:"trusted"`
	Subject  string    `json:"subject"`
	NotAfter time.Time `json:"not_after"`
}

// Fingerprint is the pin value of a certificate.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NormalizePin accepts a fingerprint in hex with optional colons or
// spaces in any case and returns it as 64 lower-case hex digits, or ""
// when it is not one.
func NormalizePin(s string) string {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(s)))
	if len(s) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

// Handshake records the certificate a server showed during one TLS
// handshake made with the configuration from NewTLS.
type Handshake struct {
	mu   sync.Mutex
	info *CertInfo
}

// Cert returns what the last handshake showed (nil before one, or when
// it ended before the certificate was looked at).
func (h *Handshake) Cert() *CertInfo {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.info == nil {
		return nil
	}
	c := *h.info
	return &c
}

func (h *Handshake) set(c *CertInfo) {
	h.mu.Lock()
	h.info = c
	h.mu.Unlock()
}

// TLSConfig is NewTLS with the system's trusted authorities, without
// recording the handshake.
func TLSConfig(host, pin string) *tls.Config {
	c, _ := NewTLS(host, pin, nil)
	return c
}

// NewTLS returns the TLS configuration for a connection to host (TLS 1.2
// or newer) and a Handshake that records the server's certificate.
//
//   - pin "": normal verification against roots (nil = the system's) and
//     host. A certificate that fails it ends the handshake with a
//     *tls.CertificateVerificationError (CertFromError describes it).
//   - pin set: the handshake succeeds if and only if the SHA-256 of the
//     leaf certificate equals the pin; the chain is then not required to
//     be valid (that is what pinning a self-signed certificate means).
//     This is the only case in which the library's own verification is
//     off, and the check below replaces it.
func NewTLS(host, pin string, roots *x509.CertPool) (*tls.Config, *Handshake) {
	hs := &Handshake{}
	conf := &tls.Config{
		ServerName: host,
		RootCAs:    roots,
		MinVersion: tls.VersionTLS12,
	}
	if pin == "" {
		// Runs only after normal verification succeeded.
		conf.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				hs.set(certInfo(cs.PeerCertificates[0], true))
			}
			return nil
		}
		return conf, hs
	}
	want := NormalizePin(pin)
	conf.InsecureSkipVerify = true // replaced by the pin check below
	conf.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return ErrPinMismatch
		}
		leaf := cs.PeerCertificates[0]
		hs.set(certInfo(leaf, chainValid(cs.PeerCertificates, host, roots)))
		if want == "" || Fingerprint(leaf.Raw) != want {
			return ErrPinMismatch
		}
		return nil
	}
	return conf, hs
}

// chainValid tells whether normal verification would accept certs for
// host (only to report it; the pin decides).
func chainValid(certs []*x509.Certificate, host string, roots *x509.CertPool) bool {
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: inter})
	return err == nil
}

func certInfo(c *x509.Certificate, trusted bool) *CertInfo {
	return &CertInfo{
		Fingerprint: Fingerprint(c.Raw),
		Trusted:     trusted,
		Subject:     Clean(c.Subject.String()),
		NotAfter:    c.NotAfter.UTC(),
	}
}

// CertFromError describes the certificate of a failed normal
// verification (nil when err is not one).
func CertFromError(err error) *CertInfo {
	var ce *tls.CertificateVerificationError
	if errors.As(err, &ce) && len(ce.UnverifiedCertificates) > 0 {
		return certInfo(ce.UnverifiedCertificates[0], false)
	}
	return nil
}
