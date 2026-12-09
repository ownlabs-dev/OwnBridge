package control

import (
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/text/unicode/norm"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// MaxSlugLen is the longest slug of a space.
const MaxSlugLen = store.MaxSlugLen

// slugRe is the alphabet of slugs: they end up in MCP addresses
// (/mcp/{slug}), so it is narrow on purpose.
var slugRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// reservedSlugs would clash with paths below /mcp or with OwnBridge's own
// paths: /mcp/a/{slug} is an account space's address, and the others are
// kept free so an address never looks like an API or OAuth path.
var reservedSlugs = map[string]bool{"a": true, "api": true, "oauth": true, "well-known": true}

// ValidateSlug checks a slug a person chose.
func ValidateSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return coded(Invalid, "slug_invalid", `"{slug}" cannot be used in an address: use 1 to 40 lowercase letters, digits and hyphens`, "slug", slug)
	}
	if reservedSlugs[slug] {
		return coded(Invalid, "slug_reserved", `"{slug}" is reserved; choose another address name`, "slug", slug)
	}
	return nil
}

// slugify makes a slug from a name: letters with accents lose them,
// everything that is not a letter or digit becomes a hyphen, at most n
// characters. It may return "" (a name of only symbols).
func slugify(name string, n int) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFKD.String(strings.ToLower(name)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			// A combining accent left by the decomposition: dropped.
			continue
		case r == 'ß':
			b.WriteString("ss")
			dash = false
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > n {
		s = strings.TrimRight(s[:n], "-")
	}
	return s
}

// slugFromName is the slug derived from a space's name; it is never
// reserved and never empty.
func slugFromName(name string) string {
	s := slugify(name, MaxSlugLen-4)
	if s == "" || reservedSlugs[s] {
		s = "space"
	}
	return s
}

// shortText checks a name people type: trimmed, 1 to max characters, no
// control characters. what names the field in the error.
//
// what (and the field of the other checks here) is the input's JSON name
// ("name", "display_name", "imap", "calendar_url", …), a stable value the
// web words in the person's language (the error's "field" param).
func shortText(v, what string, maxLen int, optional bool) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		if optional {
			return "", nil
		}
		return "", coded(Invalid, "field_required", "{field} is required", "field", what)
	}
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > maxLen || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return "", coded(Invalid, "field_invalid", "{field} must be at most {max} characters without line breaks", "field", what, "max", strconv.Itoa(maxLen))
	}
	return v, nil
}

// validMailbox checks an e-mail address of an account or identity and
// returns it lowercased.
func validMailbox(v string) (string, error) {
	e := store.NormalizeEmail(v)
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || a.Name != "" || len(e) > 254 || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return "", coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(v))
	}
	return e, nil
}

var labelRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// validHost checks a server's host name or IP address and returns it
// lowercased (an internationalized name as its A-label). Which addresses
// OwnBridge may actually connect to is decided when connecting
// (internal/netguard), not here.
func validHost(v, what string) (string, error) {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
	bad := coded(Invalid, "host_invalid", `{field}: "{host}" is not a server name`, "field", what, "host", strings.TrimSpace(v))
	if h == "" {
		return "", coded(Invalid, "field_required", "{field} is required", "field", what)
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return ip.String(), nil
	}
	if strings.IndexFunc(h, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
		a, err := idna.Lookup.ToASCII(h)
		if err != nil {
			return "", bad
		}
		h = a
	}
	if len(h) > 253 {
		return "", bad
	}
	for _, l := range strings.Split(h, ".") {
		if !labelRe.MatchString(l) {
			return "", bad
		}
	}
	return h, nil
}

func validPort(p int, what string) error {
	if p < 1 || p > 65535 {
		return coded(Invalid, "port_invalid", "{field}: the port must be between 1 and 65535", "field", what)
	}
	return nil
}

// TLS modes of a mail server connection. There is no plaintext mode.
const (
	TLSImplicit = "tls"
	TLSStartTLS = "starttls"
)

func validTLS(v, what string) (string, error) {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case TLSImplicit, TLSStartTLS:
		return v, nil
	}
	return "", coded(Invalid, "tls_invalid", `{field}: the encryption must be "tls" or "starttls"`, "field", what)
}

var pinRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// validPin checks a pinned certificate fingerprint: "" or the SHA-256 of
// the certificate in hex (colons and case are ignored).
func validPin(v, what string) (string, error) {
	p := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), ":", ""))
	if p == "" || pinRe.MatchString(p) {
		return p, nil
	}
	return "", coded(Invalid, "pin_invalid", "{field}: the certificate fingerprint must be 64 hexadecimal characters", "field", what)
}

// validDAVURL checks a calendar or contacts address: "" or an https URL.
// TLS is required for every connection, so http is refused.
func validDAVURL(v, what string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(v) > 2000 {
		return "", coded(Invalid, "dav_url_invalid", "{field} must be an https address", "field", what)
	}
	if _, err := validHost(u.Hostname(), what); err != nil {
		return "", err
	}
	return u.String(), nil
}

// MaxAllowedRecipients is the most patterns one account's allowlist in a
// space may have.
const MaxAllowedRecipients = 500

// NormalizePattern checks an allowlist pattern, "ann@x.de" or "@x.de", and
// returns it lowercased.
func NormalizePattern(v string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(v))
	bad := coded(Invalid, "recipient_pattern_invalid", `"{pattern}" is neither an e-mail address nor "@" and a domain`, "pattern", strings.TrimSpace(v))
	if strings.HasPrefix(p, "@") {
		d := p[1:]
		if _, err := validHost(d, "domain"); err != nil || !strings.Contains(d, ".") || net.ParseIP(d) != nil {
			return "", bad
		}
		return p, nil
	}
	if _, err := validMailbox(p); err != nil {
		return "", bad
	}
	return p, nil
}

// normalizePatterns checks, lowercases and deduplicates a list of
// patterns, keeping their order.
func normalizePatterns(list []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range list {
		if strings.TrimSpace(v) == "" {
			continue
		}
		p, err := NormalizePattern(v)
		if err != nil {
			return nil, err
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) > MaxAllowedRecipients {
		return nil, coded(TooLarge, "too_many_recipients", "an allowlist can have at most {max} entries", "max", strconv.Itoa(MaxAllowedRecipients))
	}
	return out, nil
}

// matchPattern tells whether email is allowed by one of the patterns: an
// exact address, or "@domain" for every address at exactly that domain
// (not its subdomains).
func matchPattern(patterns []string, email string) bool {
	e := store.NormalizeEmail(email)
	at := strings.LastIndex(e, "@")
	if at <= 0 || at == len(e)-1 {
		return false
	}
	domain := e[at:]
	for _, p := range patterns {
		if p == e || p == domain {
			return true
		}
	}
	return false
}
