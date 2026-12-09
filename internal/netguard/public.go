package netguard

import "net/netip"

// From ownmail internal/mail/netcheck/netcheck.go (67b3447), adapted:
// takes a netip.Addr instead of a net.IP.

// Special-purpose ranges netip does not classify (RFC 6890).
var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // this network
	netip.MustParsePrefix("100.64.0.0/10"),   // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved, broadcast
	netip.MustParsePrefix("192.0.2.0/24"),    // documentation
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	// IPv6 forms that carry an IPv4 address or lead somewhere else than
	// they seem: a host or tunnel may hand them to the embedded IPv4
	// address (e.g. ::127.0.0.1), so none of them is a public server.
	netip.MustParsePrefix("::/96"),           // IPv4-compatible (deprecated), with :: and ::1
	netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated (SIIT), e.g. ::ffff:0:7f00:1
	netip.MustParsePrefix("2002::/16"),       // 6to4
	netip.MustParsePrefix("2001::/32"),       // Teredo
	netip.MustParsePrefix("100::/64"),        // discard only
	netip.MustParsePrefix("fec0::/10"),       // site-local (deprecated)
}

// Public tells whether a is a public unicast address OwnBridge may
// connect to: loopback, private (RFC 1918, ULA), link-local, unspecified,
// multicast and the special ranges above are not.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() ||
		a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() {
		return false
	}
	for _, p := range special {
		if p.Contains(a) {
			return false
		}
	}
	// NAT64: a translator connects to the IPv4 address embedded in the
	// IPv6 one, which must be public too.
	return nat64Public(a)
}

// EmbeddedIPv4 returns the IPv4 addresses an IPv6 address of a transition
// form carries (IPv4-compatible, IPv4-translated, NAT64 in its /96 forms,
// 6to4, Teredo's server and client), where something on the way may
// connect to instead. Other addresses carry none.
func EmbeddedIPv4(a netip.Addr) []netip.Addr {
	a = a.Unmap()
	if !a.Is6() {
		return nil
	}
	b := a.As16()
	v4 := func(x []byte) netip.Addr { return netip.AddrFrom4([4]byte(x)) }
	switch {
	case compatible.Contains(a), translated.Contains(a), nat64WellKnown.Contains(a):
		return []netip.Addr{v4(b[12:16])}
	case nat64Local.Contains(a):
		for _, x := range b[6:12] {
			if x != 0 {
				return nil
			}
		}
		return []netip.Addr{v4(b[12:16])}
	case sixToFour.Contains(a):
		return []netip.Addr{v4(b[2:6])}
	case teredo.Contains(a):
		var client [4]byte
		for i := range client {
			client[i] = b[12+i] ^ 0xff
		}
		return []netip.Addr{v4(b[4:8]), netip.AddrFrom4(client)}
	}
	return nil
}

var (
	compatible     = netip.MustParsePrefix("::/96")
	translated     = netip.MustParsePrefix("::ffff:0:0:0/96")
	sixToFour      = netip.MustParsePrefix("2002::/16")
	teredo         = netip.MustParsePrefix("2001::/32")
	nat64WellKnown = netip.MustParsePrefix("64:ff9b::/96")   // RFC 6052
	nat64Local     = netip.MustParsePrefix("64:ff9b:1::/48") // RFC 8215
)

// nat64Public tells whether a NAT64 address embeds a public IPv4 address
// (true for every other address). The well-known prefix is a /96. The
// local-use /48 may be used with any prefix length of RFC 6052, which
// OwnBridge cannot know; only the common /96 form (the 48 bits after the
// prefix zero) is accepted and every other one refused, rather than
// guessing where a translator would connect.
func nat64Public(a netip.Addr) bool {
	b := a.As16()
	switch {
	case nat64WellKnown.Contains(a):
	case nat64Local.Contains(a):
		for _, x := range b[6:12] {
			if x != 0 {
				return false
			}
		}
	default:
		return true
	}
	return Public(netip.AddrFrom4([4]byte(b[12:16])))
}
