package autodetect

import (
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// provider is a built-in entry: the settings of a mail provider many
// people use, so they need not look them up.
type provider struct {
	name    string
	domains []string // address domains of the provider itself
	// mx are suffixes of MX host names: custom domains whose mail the
	// provider receives (IONOS and Strato host mostly such domains).
	mx         []string
	imap, smtp remote.Endpoint // Username is filled in per address
	caldav     string
	carddav    string
	// jmap is the JMAP session address ("" when the provider offers none
	// or it is not known).
	jmap string
}

func tlsEP(host string, port int) remote.Endpoint {
	return remote.Endpoint{Host: host, Port: port, TLS: remote.TLSImplicit}
}

// providers is the built-in list. Every entry uses implicit TLS on 993
// and 465. Notes on how sure the settings are:
//
//   - IONOS, mailbox.org, Fastmail, Posteo, GMX (gmx.net), WEB.DE and
//     Strato: host names and ports as the providers document them for
//     mail programs, from knowledge of their help pages; not checked
//     against the live servers when this list was written.
//   - The MX suffixes (for custom domains) are from common MX names of
//     these providers and less sure than the host names.
//   - IONOS: accounts sold in the USA (ionos.com) are documented with
//     imap.ionos.com / smtp.ionos.com; the German hosts are used for all
//     domains here as requested, which may need correcting by the person.
//   - GMX international (gmx.com): imap.gmx.com / mail.gmx.com, less sure.
//   - mailbox.org DAV: one host for both, the paths are found by
//     discovery (dav.Discover).
//   - Posteo DAV: https://posteo.de:8443 for both, paths by discovery.
//   - WEB.DE documents 587 with STARTTLS first; 465 with TLS also works
//     (less sure).
var providers = []provider{
	{
		name:    "IONOS",
		domains: []string{"ionos.de", "ionos.com", "1und1.de", "online.de"},
		mx:      []string{".ionos.de", ".ionos.com", ".1and1.com", ".kundenserver.de"},
		imap:    tlsEP("imap.ionos.de", 993),
		smtp:    tlsEP("smtp.ionos.de", 465),
	},
	{
		name:    "mailbox.org",
		domains: []string{"mailbox.org"},
		mx:      []string{".mailbox.org"},
		imap:    tlsEP("imap.mailbox.org", 993),
		smtp:    tlsEP("smtp.mailbox.org", 465),
		caldav:  "https://dav.mailbox.org/",
		carddav: "https://dav.mailbox.org/",
	},
	{
		name:    "Fastmail",
		domains: []string{"fastmail.com", "fastmail.fm", "fastmail.net", "fastmail.org", "fastmail.to", "fastmail.de", "messagingengine.com"},
		mx:      []string{".messagingengine.com"},
		imap:    tlsEP("imap.fastmail.com", 993),
		smtp:    tlsEP("smtp.fastmail.com", 465),
		caldav:  "https://caldav.fastmail.com/",
		carddav: "https://carddav.fastmail.com/",
		// Fastmail signs in to JMAP only with an API token (Bearer), see
		// jmapTokenHosts.
		jmap: "https://api.fastmail.com/jmap/session",
	},
	{
		name:    "Posteo",
		domains: []string{"posteo.de", "posteo.net", "posteo.org", "posteo.eu", "posteo.at", "posteo.ch", "posteo.me", "posteo.be", "posteo.dk", "posteo.es", "posteo.nl", "posteo.uk", "posteo.us", "posteo.com"},
		mx:      []string{".posteo.de"},
		imap:    tlsEP("posteo.de", 993),
		smtp:    tlsEP("posteo.de", 465),
		caldav:  "https://posteo.de:8443/",
		carddav: "https://posteo.de:8443/",
	},
	{
		name:    "GMX",
		domains: []string{"gmx.de", "gmx.net", "gmx.at", "gmx.ch", "gmx.li"},
		imap:    tlsEP("imap.gmx.net", 993),
		smtp:    tlsEP("mail.gmx.net", 465),
	},
	{
		name:    "GMX international",
		domains: []string{"gmx.com", "gmx.us", "gmx.co.uk", "gmx.fr", "gmx.es"},
		imap:    tlsEP("imap.gmx.com", 993),
		smtp:    tlsEP("mail.gmx.com", 465),
	},
	{
		name:    "WEB.DE",
		domains: []string{"web.de"},
		imap:    tlsEP("imap.web.de", 993),
		smtp:    tlsEP("smtp.web.de", 465),
	},
	{
		name:    "Strato",
		domains: []string{"strato.de"},
		mx:      []string{".rzone.de"},
		imap:    tlsEP("imap.strato.de", 993),
		smtp:    tlsEP("smtp.strato.de", 465),
	},
}

func byDomain(domain string) *provider {
	for i := range providers {
		for _, d := range providers[i].domains {
			if d == domain {
				return &providers[i]
			}
		}
	}
	return nil
}

func byMX(host string) *provider {
	host = "." + remote.NormalizeHost(host)
	for i := range providers {
		for _, s := range providers[i].mx {
			if strings.HasSuffix(host, s) {
				return &providers[i]
			}
		}
	}
	return nil
}

func (p *provider) result(address, source string) Result {
	r := Result{IMAP: p.imap, SMTP: p.smtp, CalDAVURL: p.caldav, CardDAVURL: p.carddav, JMAPURL: p.jmap, Source: source}
	r.IMAP.Username = address
	r.SMTP.Username = address
	return r
}
