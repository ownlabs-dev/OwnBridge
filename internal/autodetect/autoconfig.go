package autodetect

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// MaxAutoconfigBytes caps an autoconfig file (real ones are a few KB).
var MaxAutoconfigBytes int64 = 64 << 10

// maxServers bounds the server entries looked at in one file.
const maxServers = 50

// autoconfigURLs are the places a domain publishes its own file
// (Thunderbird's convention). The address is not sent along: only the
// domain is needed, and the file's placeholders are filled in here.
func autoconfigURLs(domain string) []string {
	return []string{
		"https://autoconfig." + domain + "/mail/config-v1.1.xml",
		"https://" + domain + "/.well-known/autoconfig/mail/config-v1.1.xml",
	}
}

func (d Detector) autoconfig(ctx context.Context, local, domain string) (Result, error) {
	hc := d.Guard.HTTPClient(netguard.HTTPOptions{
		MaxBodyBytes: MaxAutoconfigBytes,
		Timeout:      Timeout,
	})
	lastErr := ErrNotFound
	for _, u := range autoconfigURLs(domain) {
		data, err := fetch(ctx, hc, u)
		if err != nil {
			lastErr = err
			continue
		}
		r, err := ParseAutoconfig(data, local+"@"+domain)
		if err != nil {
			lastErr = err
			continue
		}
		return r, nil
	}
	return Result{}, lastErr
}

func fetch(ctx context.Context, hc *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("autoconfig: status " + strconv.Itoa(resp.StatusCode))
	}
	return io.ReadAll(resp.Body)
}

// The parts of config-v1.1.xml that are used.
type clientConfig struct {
	XMLName   xml.Name        `xml:"clientConfig"`
	Providers []emailProvider `xml:"emailProvider"`
}

type emailProvider struct {
	Incoming []serverEntry `xml:"incomingServer"`
	Outgoing []serverEntry `xml:"outgoingServer"`
}

type serverEntry struct {
	Type       string `xml:"type,attr"`
	Hostname   string `xml:"hostname"`
	Port       string `xml:"port"`
	SocketType string `xml:"socketType"`
	Username   string `xml:"username"`
}

// ParseAutoconfig reads an autoconfig file (strict XML, at most
// MaxAutoconfigBytes) for address. Only IMAP and SMTP servers with SSL
// (implicit TLS) or STARTTLS are taken, the first of each in the file's
// order; plain ones are skipped. Placeholders (%EMAILADDRESS%,
// %EMAILLOCALPART%, %EMAILDOMAIN%) are filled in.
func ParseAutoconfig(data []byte, address string) (Result, error) {
	if int64(len(data)) > MaxAutoconfigBytes {
		return Result{}, netguard.ErrTooMuch
	}
	local, domain, ok := splitAddress(address)
	if !ok {
		return Result{}, ErrAddress
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	// Only UTF-8 (and ASCII) documents; no charset conversions.
	dec.CharsetReader = func(label string, r io.Reader) (io.Reader, error) {
		if l := strings.ToLower(label); l == "utf-8" || l == "us-ascii" {
			return r, nil
		}
		return nil, errors.New("autoconfig: unsupported charset")
	}
	var cc clientConfig
	if err := dec.Decode(&cc); err != nil {
		return Result{}, errors.New("autoconfig: the file is not valid")
	}
	fill := strings.NewReplacer(
		"%EMAILADDRESS%", local+"@"+domain,
		"%EMAILLOCALPART%", local,
		"%EMAILDOMAIN%", domain,
	)
	r := Result{Source: SourceAutoconfig}
	seen := 0
	for _, p := range cc.Providers {
		for _, s := range p.Incoming {
			if seen++; seen > maxServers {
				break
			}
			if r.IMAP.Host == "" && strings.EqualFold(s.Type, "imap") {
				if ep, ok := s.endpoint(fill, local+"@"+domain); ok {
					r.IMAP = ep
				}
			}
		}
		for _, s := range p.Outgoing {
			if seen++; seen > maxServers {
				break
			}
			if r.SMTP.Host == "" && strings.EqualFold(s.Type, "smtp") {
				if ep, ok := s.endpoint(fill, local+"@"+domain); ok {
					r.SMTP = ep
				}
			}
		}
	}
	if r.IMAP.Host == "" && r.SMTP.Host == "" {
		return Result{}, ErrNotFound
	}
	return r, nil
}

func (s serverEntry) endpoint(fill *strings.Replacer, address string) (remote.Endpoint, bool) {
	var mode string
	switch strings.ToUpper(strings.TrimSpace(s.SocketType)) {
	case "SSL", "TLS":
		mode = remote.TLSImplicit
	case "STARTTLS":
		mode = remote.TLSStartTLS
	default:
		return remote.Endpoint{}, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(s.Port))
	if err != nil {
		return remote.Endpoint{}, false
	}
	user := strings.TrimSpace(fill.Replace(s.Username))
	if user == "" {
		user = address
	}
	ep := remote.Endpoint{
		Host:     remote.NormalizeHost(fill.Replace(s.Hostname)),
		Port:     port,
		TLS:      mode,
		Username: user,
	}
	if ep.Validate() != nil {
		return remote.Endpoint{}, false
	}
	return ep, true
}
