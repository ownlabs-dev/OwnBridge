// Package autodetect suggests the server settings for an email address:
// from a built-in list of providers, from the domain's DNS (RFC 6186 and
// RFC 6764 SRV records) and from the domain's own autoconfig file. It
// never asks a third party (no Thunderbird ISPDB or similar): the address
// a person types goes only to their own domain's servers and DNS.
package autodetect

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Sources of a Result.
const (
	SourceProvider   = "provider"   // the built-in list, by address domain
	SourceDNS        = "dns"        // SRV records
	SourceAutoconfig = "autoconfig" // the domain's config-v1.1.xml
	SourceMX         = "mx"         // the built-in list, by the domain's MX hosts
)

// Timeout bounds one whole detection.
var Timeout = 20 * time.Second

// ErrNotFound: no settings were found for the address.
var ErrNotFound = errors.New("no settings were found for this address")

// ErrAddress: the address is not valid.
var ErrAddress = errors.New("the address is not valid")

// Result is a suggestion; the person checks it before saving. Endpoints
// carry the user name to sign in with (usually the address).
type Result struct {
	IMAP       remote.Endpoint
	SMTP       remote.Endpoint
	CalDAVURL  string
	CardDAVURL string
	// JMAPURL is the JMAP session address of a known provider ("" when
	// none is known; DiscoverJMAP asks the domain itself).
	JMAPURL string
	Source  string
}

// DNS looks up SRV, TXT and MX records; *net.Resolver is one.
type DNS interface {
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
}

// Detector detects settings. The zero value uses the system's DNS and
// refuses non-public addresses.
type Detector struct {
	Guard netguard.Policy // connections to autoconfig hosts
	DNS   DNS             // nil: net.DefaultResolver
}

// Detect is Detector{Guard: guard}.Detect.
func Detect(ctx context.Context, guard netguard.Policy, address string) (Result, error) {
	return Detector{Guard: guard}.Detect(ctx, address)
}

// Detect tries the built-in list, then SRV records, then autoconfig,
// then the built-in list by MX. The first source with IMAP settings
// wins; SMTP and DAV left empty by it are filled from later sources.
func (d Detector) Detect(ctx context.Context, address string) (Result, error) {
	local, domain, ok := splitAddress(address)
	if !ok {
		return Result{}, ErrAddress
	}
	address = local + "@" + domain
	if p := byDomain(domain); p != nil {
		return p.result(address, SourceProvider), nil
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	var res Result
	merge := func(r Result) {
		if res.IMAP.Host == "" && r.IMAP.Host != "" {
			res.IMAP = r.IMAP
			res.Source = r.Source
		}
		if res.SMTP.Host == "" {
			res.SMTP = r.SMTP
		}
		if res.CalDAVURL == "" {
			res.CalDAVURL = r.CalDAVURL
		}
		if res.CardDAVURL == "" {
			res.CardDAVURL = r.CardDAVURL
		}
	}
	complete := func() bool { return res.IMAP.Host != "" && res.SMTP.Host != "" }

	merge(d.srv(ctx, address, domain))
	if !complete() {
		if r, err := d.autoconfig(ctx, local, domain); err == nil {
			merge(r)
		}
	}
	if !complete() {
		if p := d.mxProvider(ctx, domain); p != nil {
			merge(p.result(address, SourceMX))
		}
	}
	if res.IMAP.Host == "" {
		return Result{}, ErrNotFound
	}
	return res, nil
}

// splitAddress returns the local part and the lower-case domain.
func splitAddress(address string) (local, domain string, ok bool) {
	address = strings.TrimSpace(address)
	i := strings.LastIndexByte(address, '@')
	if i <= 0 || i == len(address)-1 || len(address) > 320 || strings.ContainsAny(address, " \t\r\n\x00<>\"") {
		return "", "", false
	}
	local, domain = address[:i], remote.NormalizeHost(address[i+1:])
	if !remote.ValidHost(domain) || !strings.Contains(domain, ".") || net.ParseIP(domain) != nil {
		return "", "", false
	}
	return local, domain, true
}

func (d Detector) dns() DNS {
	if d.DNS != nil {
		return d.DNS
	}
	return net.DefaultResolver
}

// srv reads the RFC 6186 and RFC 6764 records. A target "." means the
// service is not offered.
func (d Detector) srv(ctx context.Context, address, domain string) Result {
	r := Result{Source: SourceDNS}
	if host, port, ok := d.lookupSRV(ctx, "imaps", domain); ok {
		r.IMAP = remote.Endpoint{Host: host, Port: port, TLS: remote.TLSImplicit, Username: address}
	}
	if host, port, ok := d.lookupSRV(ctx, "submissions", domain); ok {
		r.SMTP = remote.Endpoint{Host: host, Port: port, TLS: remote.TLSImplicit, Username: address}
	} else if host, port, ok := d.lookupSRV(ctx, "submission", domain); ok {
		r.SMTP = remote.Endpoint{Host: host, Port: port, TLS: remote.TLSStartTLS, Username: address}
	}
	r.CalDAVURL = d.davSRV(ctx, "caldavs", domain)
	r.CardDAVURL = d.davSRV(ctx, "carddavs", domain)
	return r
}

func (d Detector) lookupSRV(ctx context.Context, service, domain string) (string, int, bool) {
	_, addrs, err := d.dns().LookupSRV(ctx, service, "tcp", domain)
	if err != nil || len(addrs) == 0 {
		return "", 0, false
	}
	// Sorted by priority and weight already (net.Resolver does it; a
	// fake one in tests returns them in order).
	a := addrs[0]
	host := remote.NormalizeHost(a.Target)
	if host == "" || a.Port == 0 || !remote.ValidHost(host) {
		return "", 0, false
	}
	return host, int(a.Port), true
}

// davSRV builds the context URL of RFC 6764: the SRV target and the
// path of the TXT record (path=...), else the root, where discovery
// tries /.well-known.
func (d Detector) davSRV(ctx context.Context, service, domain string) string {
	host, port, ok := d.lookupSRV(ctx, service, domain)
	if !ok {
		return ""
	}
	path := "/"
	if txts, err := d.dns().LookupTXT(ctx, "_"+service+"._tcp."+domain); err == nil {
		for _, t := range txts {
			if p, ok := strings.CutPrefix(t, "path="); ok && strings.HasPrefix(p, "/") && len(p) < 1024 &&
				!strings.ContainsAny(p, " \t\r\n?#\\") {
				path = p
				break
			}
		}
	}
	hostport := host
	if port != 443 {
		hostport = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return "https://" + hostport + path
}

func (d Detector) mxProvider(ctx context.Context, domain string) *provider {
	mxs, err := d.dns().LookupMX(ctx, domain)
	if err != nil {
		return nil
	}
	for _, mx := range mxs {
		if p := byMX(mx.Host); p != nil {
			return p
		}
	}
	return nil
}
