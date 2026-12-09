package control

import (
	"context"
	"time"
)

// Creds are what it takes to sign in to an account's IMAP, SMTP,
// ManageSieve or JMAP server (JMAP: URL is the session address; Host, Port
// and TLS are empty).
// They hold a password in the clear: only pass them to the code that
// connects, never log, store or return them.
type Creds struct {
	Host string
	Port int
	// TLS is TLSImplicit ("tls") or TLSStartTLS ("starttls").
	TLS      string
	Username string
	Password string
	// Pin is the SHA-256 (hex) of the server's leaf certificate when the
	// person pinned it; "" means normal verification.
	Pin string
	// URL is the JMAP session address (only for JMAP).
	URL string
}

// DAVCreds are what it takes to reach an account's calendars and
// contacts; an empty URL means the account has none of that kind. Like
// Creds, never log, store or return them.
type DAVCreds struct {
	CalendarURL string
	ContactsURL string
	Username    string
	Password    string
	Pin         string
}

// AccountTest is what a connection test checks. DAV nil (or both URLs
// empty) skips calendars and contacts; JMAP nil skips JMAP. Sieve is the
// out-of-office server, tried every time: it is optional, so its failure
// only means the account has no out-of-office reply.
type AccountTest struct {
	Address string
	// Protocol is ProtocolIMAP or ProtocolJMAP: which servers the mail
	// tools use, so which failures count and where capabilities come from.
	Protocol string
	IMAP     Creds
	SMTP     Creds
	DAV      *DAVCreds
	JMAP     *Creds
	Sieve    Creds
}

// CertInfo describes the certificate a server showed. Trusted is false
// for one that normal verification refuses (self-signed, another name);
// the person may pin it by its Fingerprint.
type CertInfo struct {
	Fingerprint string    `json:"fingerprint"`
	Trusted     bool      `json:"trusted"`
	Subject     string    `json:"subject"`
	NotAfter    time.Time `json:"not_after"`
}

// TestResult is the outcome of testing one server. Code is a stable code
// ("" when OK); Detail the server's cleaned answer (remote.Clean: no
// password, no user name, at most 300 printable bytes).
type TestResult struct {
	OK      bool      `json:"ok"`
	Code    string    `json:"code"`
	Detail  string    `json:"detail"`
	Cert    *CertInfo `json:"cert,omitempty"`
	Folders *int      `json:"folders,omitempty"`
}

// TestReport is the outcome of a connection test. JMAP is there when the
// account has a JMAP server, Sieve when the out-of-office server was
// tried; Capabilities are what the servers offer that OwnBridge can use.
type TestReport struct {
	IMAP         TestResult   `json:"imap"`
	SMTP         TestResult   `json:"smtp"`
	CalDAV       *TestResult  `json:"caldav,omitempty"`
	CardDAV      *TestResult  `json:"carddav,omitempty"`
	JMAP         *TestResult  `json:"jmap,omitempty"`
	Sieve        *TestResult  `json:"sieve,omitempty"`
	Capabilities Capabilities `json:"capabilities"`
}

// firstFailure is the code of the first server that failed, "" when all
// are fine. The out-of-office server is optional and does not count; JMAP
// counts when the account's mail goes through it.
func (r TestReport) firstFailure(protocol string) string {
	list := []*TestResult{&r.IMAP, &r.SMTP, r.CalDAV, r.CardDAV}
	if protocol == ProtocolJMAP {
		list = append([]*TestResult{r.JMAP}, list...)
	}
	for _, t := range list {
		if t != nil && !t.OK {
			if t.Code == "" {
				// internal/remote's code for an answer it did not expect.
				return "protocol"
			}
			return t.Code
		}
	}
	return ""
}

// ServerSettings are a detected server.
type ServerSettings struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	TLS  string `json:"tls"`
}

// Detected are the settings found for an address. Source tells where
// they came from (e.g. "builtin", "srv", "autoconfig"). JMAPURL is the
// JMAP session address when the domain announces one (/.well-known/jmap),
// "" otherwise. JMAPToken tells that this JMAP server takes only an API
// token made at the provider (not the password of the other servers);
// JMAPTokenURL is the provider's page where it is made, "" when not
// known.
type Detected struct {
	IMAP         ServerSettings `json:"imap"`
	SMTP         ServerSettings `json:"smtp"`
	CalDAVURL    string         `json:"caldav_url"`
	CardDAVURL   string         `json:"carddav_url"`
	JMAPURL      string         `json:"jmap_url"`
	JMAPToken    bool           `json:"jmap_token"`
	JMAPTokenURL string         `json:"jmap_token_url"`
	Source       string         `json:"source"`
}

// Remote talks to mail servers on behalf of the web interface: the
// connection test and looking up an address's settings. The real one is
// internal/remote's; tests use a fake. Errors it returns are shown to
// nobody but logged; what people see is in TestReport.
type Remote interface {
	TestAccount(ctx context.Context, t AccountTest) (TestReport, error)
	Autodetect(ctx context.Context, address string) (Detected, error)
}

// Sender sends a message a person approved in the queue, through the
// account's mail driver (internal/mail: SMTP submission, or JMAP). from is the envelope sender, rcpt
// the envelope recipients, msg the complete message.
type Sender interface {
	SendPending(ctx context.Context, accountID string, from string, rcpt []string, msg []byte) error
}

var errNoRemote = coded(Unavailable, "remote_unavailable", "connecting to mail servers is not available on this server")
