package compose

import (
	netmail "net/mail"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-message/mail"
	"golang.org/x/net/idna"
)

// Address limits (RFC 5321).
const (
	maxAddressLen = 254
	maxLocalLen   = 64
)

// ParseAddress reads one address, "ann@example.com" or
// "Ann <ann@example.com>" (the name may be RFC 2047 encoded). The domain
// comes back lowercase and in ASCII (an international domain as punycode);
// the part before the @ must be plain ASCII (a dot-atom), as most servers
// cannot deliver anything else.
func ParseAddress(s string) (*mail.Address, error) {
	bad := invalid("%q is not a valid address", cut(s, 100))
	if strings.ContainsAny(s, "\r\n\x00") {
		return nil, invalid("an address must be on one line")
	}
	a, err := netmail.ParseAddress(strings.TrimSpace(s))
	if err != nil {
		return nil, bad
	}
	local, domain, ok := strings.Cut(a.Address, "@")
	if !ok || strings.Contains(domain, "@") || !dotAtom(local) || len(local) > maxLocalLen {
		return nil, bad
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil || ascii == "" || !strings.Contains(ascii, ".") && ascii != "localhost" {
		return nil, bad
	}
	addr := local + "@" + strings.ToLower(ascii)
	if len(addr) > maxAddressLen {
		return nil, bad
	}
	name := strings.TrimSpace(a.Name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxNameRunes || strings.ContainsFunc(name, isControl) {
		return nil, bad
	}
	return &mail.Address{Name: name, Address: addr}, nil
}

// ParseAddresses reads a list of addresses, at most max (0: no limit).
func ParseAddresses(list []string, max int) ([]*mail.Address, error) {
	if max > 0 && len(list) > max {
		return nil, invalid("at most %d recipients", max)
	}
	out := make([]*mail.Address, 0, len(list))
	for _, s := range list {
		a, err := ParseAddress(s)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// NormalizeAddress is the address in s as Build sends it to (lowercase,
// ASCII domain), for comparing; "" when s is not a valid address.
func NormalizeAddress(s string) string {
	a, err := ParseAddress(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(a.Address)
}

// dotAtom: RFC 5322 atext characters with single dots between them.
func dotAtom(s string) bool {
	if s == "" || s[0] == '.' || s[len(s)-1] == '.' || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-/=?^_`{|}~.", c) >= 0:
		default:
			return false
		}
	}
	return true
}
