// Package netguard decides which addresses OwnBridge may connect to on
// behalf of the people using it, and dials them. Every host name of a
// remote mail, calendar or contacts server comes from a person (or from
// DNS and autoconfig answers of a domain they typed), so without these
// checks anyone with an account could make OwnBridge reach loopback,
// private networks or cloud metadata services around the server it runs
// on.
package netguard

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Bounds of resolving and dialing (tests may shorten them).
var (
	LookupTimeout = 30 * time.Second
	DialTimeout   = 30 * time.Second
)

// maxAddrs is how many addresses of one name are tried.
const maxAddrs = 5

// Resolver looks up the addresses of a host name; *net.Resolver is one.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// ContextDialer dials an address that has already been checked;
// *net.Dialer is one. Tests use their own to reach servers on other ports.
type ContextDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Policy is how OwnBridge reaches remote servers: which addresses are
// allowed, how names are resolved and connections made, and which
// certificate authorities are trusted. The zero value refuses every
// non-public address and uses the system resolver and trust store.
type Policy struct {
	// AllowPrivate allows loopback, private and link-local addresses
	// (flag -allow-private-hosts, for servers in the same network and for
	// tests). Unspecified, multicast and broadcast addresses stay refused,
	// and so do IPv6 forms that carry a loopback or unspecified IPv4
	// address (::127.0.0.1, 64:ff9b::7f00:1, 2002:7f00:1::1 …).
	AllowPrivate bool
	// Resolver resolves host names; nil means net.DefaultResolver.
	Resolver Resolver
	// Dialer connects to checked addresses; nil means a net.Dialer.
	Dialer ContextDialer
	// RootCAs are the trusted certificate authorities; nil means the
	// system's. Only tests and private setups set it.
	RootCAs *x509.CertPool
}

// BlockedError: the host is or resolves to an address the policy
// refuses.
type BlockedError struct {
	Host string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("%s points to a private or local address; only servers on the internet are allowed", e.Host)
}

// LookupError: the address of the host could not be found.
type LookupError struct {
	Host string
	Err  error
}

func (e *LookupError) Error() string { return "the address of " + e.Host + " could not be found" }
func (e *LookupError) Unwrap() error { return e.Err }

// Allowed tells whether the policy lets OwnBridge connect to a.
func (p Policy) Allowed(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsUnspecified() || a.IsMulticast() || a == broadcast {
		return false
	}
	if p.AllowPrivate {
		for _, v4 := range EmbeddedIPv4(a) {
			if v4.IsLoopback() || v4.IsUnspecified() {
				return false
			}
		}
		return true
	}
	return Public(a)
}

var broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})

// Resolve looks the host up once and returns its addresses (at most 5).
// Every address must be allowed: a name with one private address among
// public ones is refused as a whole, so an answer that mixes them cannot
// be used to reach the private one.
func (p Policy) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(strings.TrimSpace(host), ".")
	if host == "" {
		return nil, &LookupError{Host: host, Err: errors.New("empty host name")}
	}
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if a.Zone() != "" || !p.Allowed(a) {
			return nil, &BlockedError{Host: host}
		}
		return []netip.Addr{a.Unmap()}, nil
	}
	r := p.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	lctx, cancel := context.WithTimeout(ctx, LookupTimeout)
	defer cancel()
	ipas, err := r.LookupIPAddr(lctx, host)
	if err != nil || len(ipas) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			err = errors.New("no addresses")
		}
		return nil, &LookupError{Host: host, Err: err}
	}
	out := make([]netip.Addr, 0, len(ipas))
	for _, ipa := range ipas {
		a, ok := netip.AddrFromSlice(ipa.IP)
		if !ok || !p.Allowed(a) {
			return nil, &BlockedError{Host: host}
		}
		out = append(out, a.Unmap())
	}
	if len(out) > maxAddrs {
		out = out[:maxAddrs]
	}
	return out, nil
}

// Dial resolves the host of hostport once, checks every address and
// connects to exactly a checked address (never by name again, so a second
// DNS answer cannot point somewhere else: no DNS rebinding). Only TCP is
// supported.
func (p Policy) Dial(ctx context.Context, network, hostport string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, fmt.Errorf("netguard: network %q is not supported", network)
	}
	host, portStr, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, fmt.Errorf("netguard: %w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("netguard: port %q is not valid", portStr)
	}
	addrs, err := p.Resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	d := p.Dialer
	if d == nil {
		d = &net.Dialer{}
	}
	var lastErr error
	for _, a := range addrs {
		if network == "tcp4" && !a.Is4() || network == "tcp6" && !a.Is6() {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, DialTimeout)
		conn, err := d.DialContext(dctx, network, netip.AddrPortFrom(a, uint16(port)).String())
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastErr == nil {
		lastErr = &LookupError{Host: host, Err: errors.New("no address of the requested family")}
	}
	return nil, lastErr
}
