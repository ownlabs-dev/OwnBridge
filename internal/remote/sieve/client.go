// Package sieve is a ManageSieve client (RFC 5804) for the out-of-office
// reply of IMAP accounts whose server offers it (Dovecot, mailbox.org,
// Stalwart, OwnMail …), and the pure logic that turns out-of-office
// settings into OwnBridge's own Sieve script and back (vacation.go).
//
// Connections follow internal/remote: dialed through netguard, a byte
// budget and idle timeout under every step (netguard.LimitConn), TLS
// always (STARTTLS, refused when the server does not offer it, or
// implicit TLS when the endpoint says so) with certificate pinning from
// remote.NewTLS, and failures as *remote.Error whose text is cleaned of
// password and user name.
package sieve

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// DefaultPort is ManageSieve's port (RFC 5804 1.8), used when the
// endpoint's port is 0.
const DefaultPort = 4190

// Bounds of a ManageSieve connection (tests may shorten them).
var (
	// ControlBytes is what the server may send for one step (one command
	// and its answer): a script is at most MaxScript, a listing of names
	// far less; this stops a server that sends endlessly.
	ControlBytes int64 = 1 << 20
	// IdleTimeout ends a connection on which nothing moved for so long.
	IdleTimeout = time.Minute
	// Timeout bounds connecting, TLS and signing in.
	Timeout = 30 * time.Second
	// LogoutTimeout is how long Logout waits for the answer to LOGOUT.
	LogoutTimeout = 5 * time.Second
)

// Caps are what the server announced (RFC 5804 1.7), after signing in.
type Caps struct {
	Implementation string
	SASL           []string // mechanisms, upper-case
	// Extensions are the Sieve extensions (the SIEVE capability), lower
	// case: "fileinto", "vacation", "date", "relational", …
	Extensions   []string
	StartTLS     bool
	MaxRedirects int // 0: not announced
	Notify       []string
	Language     string
	Owner        string
	// Version is "1.0" for servers that follow RFC 5804 (CHECKSCRIPT,
	// RENAMESCRIPT, NOOP); "" for older ones.
	Version string
}

// Has tells whether the server offers the Sieve extension ext.
func (c Caps) Has(ext string) bool {
	ext = strings.ToLower(ext)
	for _, e := range c.Extensions {
		if e == ext {
			return true
		}
	}
	return false
}

// Script is a script in the server's list.
type Script struct {
	Name   string
	Active bool
}

// Client is a signed-in ManageSieve connection. It is not safe for
// concurrent use. The context given to Dial ends it at any time; end it
// with Logout (or Close for a broken one).
type Client struct {
	lc   *netguard.LimitConn
	r    *reader // reads lc, or the TLS connection over it
	w    *bufio.Writer
	caps Caps
	cert *remote.CertInfo
	// secrets are removed from every error text (password, user name).
	secrets []string
	stop    func() bool

	mu     sync.Mutex
	broken error // set once the connection cannot be used any more
}

// Caps are the capabilities after signing in.
func (c *Client) Caps() Caps { return c.caps }

// Cert is the certificate the server showed.
func (c *Client) Cert() *remote.CertInfo { return c.cert }

// Dial connects to the ManageSieve server of creds (port 0 means
// DefaultPort), switches to TLS (implicit TLS when creds.TLS says so,
// STARTTLS otherwise, refused with remote.CodeStartTLSMissing when the
// server does not offer it), verifies or pins the certificate and signs
// in with SASL PLAIN (or LOGIN when only that is offered). ctx ends the
// connection at any time, also after Dial returned.
func Dial(ctx context.Context, guard netguard.Policy, creds remote.Creds) (*Client, error) {
	c, e := dial(ctx, guard, creds)
	if e != nil {
		return nil, e
	}
	return c, nil
}

func dial(ctx context.Context, guard netguard.Policy, creds remote.Creds) (*Client, *remote.Error) {
	creds.Host = remote.NormalizeHost(creds.Host)
	if creds.Port == 0 {
		creds.Port = DefaultPort
	}
	if err := creds.Validate(); err != nil {
		return nil, remote.Fail(remote.CodeProtocol, err.Error())
	}
	secrets := signInSecrets(creds)
	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	raw, err := guard.Dial(cctx, "tcp", creds.Addr())
	if err != nil {
		return nil, remote.Classify(err, nil, remote.CodeConnect, secrets...)
	}
	lc := netguard.NewLimitConn(raw, ControlBytes, IdleTimeout)
	c := &Client{lc: lc, secrets: secrets}
	c.setConn(lc)
	stopSetup := context.AfterFunc(cctx, func() { lc.Close() })
	conf, hs := remote.NewTLS(creds.Host, creds.Pin, guard.RootCAs)
	fail := func(e *remote.Error) (*Client, *remote.Error) {
		stopSetup()
		lc.Close()
		if cctx.Err() != nil && e.Code != remote.CodeCertPinMismatch && e.Code != remote.CodeCertUntrusted {
			return nil, remote.Classify(cctx.Err(), nil, remote.CodeTimeout)
		}
		return nil, e
	}
	handshake := func() *remote.Error {
		tc := tls.Client(lc, conf)
		if err := tc.HandshakeContext(cctx); err != nil {
			return remote.Classify(err, hs, remote.CodeTLS, secrets...)
		}
		c.setConn(tc)
		return nil
	}

	if creds.TLS == remote.TLSImplicit {
		if e := handshake(); e != nil {
			return fail(e)
		}
	}
	// The greeting is the capabilities and OK.
	caps, e := c.readCaps()
	if e != nil {
		return fail(withCert(e, hs))
	}
	if creds.TLS != remote.TLSImplicit {
		if !caps.StartTLS {
			return fail(remote.Fail(remote.CodeStartTLSMissing, "the server does not offer encryption (STARTTLS)"))
		}
		if _, e := c.simple("STARTTLS"); e != nil {
			return fail(e)
		}
		// Bytes after the OK would be read as if they came over TLS.
		if c.r.r.Buffered() > 0 {
			return fail(remote.Fail(remote.CodeProtocol, "the server sent data before encryption started"))
		}
		if e := handshake(); e != nil {
			return fail(e)
		}
		// After TLS the server announces its capabilities again (RFC
		// 5804 2.2); the ones from before TLS are not trusted.
		if caps, e = c.readCaps(); e != nil {
			return fail(withCert(e, hs))
		}
	}
	if e := c.authenticate(caps, creds); e != nil {
		return fail(withCert(e, hs))
	}
	// Some servers tell more after signing in (or other extensions).
	c.lc.Allow(ControlBytes)
	if err := c.send("CAPABILITY"); err != nil {
		return fail(c.ioErr(err))
	}
	if caps, e = c.readCaps(); e != nil {
		return fail(withCert(e, hs))
	}
	c.caps = caps
	c.cert = hs.Cert()
	stopSetup()
	// From now on the caller's ctx ends the connection.
	c.stop = context.AfterFunc(ctx, func() { lc.Close() })
	return c, nil
}

// withCert adds the certificate to a failure after the handshake, so the
// connection test can show it.
func withCert(e *remote.Error, hs *remote.Handshake) *remote.Error {
	if e.Cert == nil {
		e.Cert = hs.Cert()
	}
	return e
}

func (c *Client) setConn(conn io.ReadWriter) {
	c.r = newReader(conn)
	c.w = bufio.NewWriterSize(conn, 4096)
}

// signInSecrets are what is removed from every error text: the password
// and user name, and how they are sent when signing in (base64: the PLAIN
// response, the LOGIN user name and password), in case a server repeats
// them.
func signInSecrets(creds remote.Creds) []string {
	b64 := base64.StdEncoding.EncodeToString
	out := []string{creds.Password, creds.Username, b64([]byte(plainResponse(creds)))}
	for _, s := range []string{creds.Username, creds.Password} {
		if s != "" {
			out = append(out, b64([]byte(s)))
		}
	}
	return out
}

// plainResponse is the SASL PLAIN response (RFC 4616) for creds.
func plainResponse(creds remote.Creds) string {
	return "\x00" + creds.Username + "\x00" + creds.Password
}

// authenticate signs in with PLAIN, or LOGIN when only that is offered.
// The connection is TLS here, always.
func (c *Client) authenticate(caps Caps, creds remote.Creds) *remote.Error {
	has := func(m string) bool {
		for _, s := range caps.SASL {
			if s == m {
				return true
			}
		}
		return false
	}
	c.lc.Allow(ControlBytes)
	switch {
	case has("PLAIN"):
		resp := base64.StdEncoding.EncodeToString([]byte(plainResponse(creds)))
		if err := c.send(`AUTHENTICATE "PLAIN" ` + quote(resp)); err != nil {
			return c.ioErr(err)
		}
		return c.authResult(nil)
	case has("LOGIN"):
		if err := c.send(`AUTHENTICATE "LOGIN"`); err != nil {
			return c.ioErr(err)
		}
		return c.authResult([]string{creds.Username, creds.Password})
	}
	return remote.Fail(remote.CodeAuth, "the server offers no supported way to sign in")
}

// authResult reads the answer to AUTHENTICATE, answering challenges with
// the next of answers (LOGIN: user name, then password); a challenge
// beyond them is cancelled.
func (c *Client) authResult(answers []string) *remote.Error {
	for range 4 {
		toks, err := c.r.readTokens()
		if err != nil {
			return c.ioErr(err)
		}
		r, ok, err := parseResponse(toks)
		if err != nil {
			return c.ioErr(err)
		}
		if ok {
			switch r.kind {
			case "OK":
				return nil
			case "NO":
				return remote.Fail(remote.CodeAuth, nonEmpty(r.text, "signing in failed"), c.secrets...)
			}
			c.markBroken(io.ErrUnexpectedEOF)
			return remote.Fail(remote.CodeAuth, nonEmpty(r.text, "the server ended the connection"), c.secrets...)
		}
		if len(toks) != 1 || toks[0].kind != tString {
			return c.ioErr(bad("invalid sign-in challenge"))
		}
		answer := "*" // cancel
		if len(answers) > 0 {
			answer = quote(base64.StdEncoding.EncodeToString([]byte(answers[0])))
			answers = answers[1:]
		}
		if err := c.send(answer); err != nil {
			return c.ioErr(err)
		}
	}
	return c.ioErr(bad("too many sign-in challenges"))
}

func nonEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// readCaps reads capability lines up to OK.
func (c *Client) readCaps() (Caps, *remote.Error) {
	data, r, e := c.readAnswer()
	if e != nil {
		return Caps{}, e
	}
	if r.kind != "OK" {
		return Caps{}, c.respErr(r)
	}
	var caps Caps
	for _, toks := range data {
		if len(toks) > 2 || toks[0].kind != tString || (len(toks) == 2 && toks[1].kind != tString) {
			return Caps{}, c.ioErr(bad("invalid capability"))
		}
		val := ""
		if len(toks) == 2 {
			val = toks[1].s
		}
		switch strings.ToUpper(toks[0].s) {
		case "IMPLEMENTATION":
			caps.Implementation = remote.Clean(val)
		case "SASL":
			caps.SASL = strings.Fields(strings.ToUpper(val))
		case "SIEVE":
			caps.Extensions = strings.Fields(strings.ToLower(val))
		case "STARTTLS":
			caps.StartTLS = true
		case "MAXREDIRECTS":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 {
				caps.MaxRedirects = n
			}
		case "NOTIFY":
			caps.Notify = strings.Fields(strings.ToLower(val))
		case "LANGUAGE":
			caps.Language = remote.Clean(val)
		case "OWNER":
			caps.Owner = remote.Clean(val, c.secrets...)
		case "VERSION":
			caps.Version = remote.Clean(val)
		}
	}
	return caps, nil
}

// readAnswer reads data lines up to OK, NO or BYE. A BYE breaks the
// connection.
func (c *Client) readAnswer() ([][]token, response, *remote.Error) {
	var data [][]token
	for {
		toks, err := c.r.readTokens()
		if err != nil {
			return nil, response{}, c.ioErr(err)
		}
		r, ok, err := parseResponse(toks)
		if err != nil {
			return nil, response{}, c.ioErr(err)
		}
		if ok {
			if r.kind == "BYE" {
				c.markBroken(io.ErrUnexpectedEOF)
			}
			return data, r, nil
		}
		if len(data) == maxDataLines {
			return nil, response{}, c.ioErr(bad("too many lines"))
		}
		data = append(data, toks)
	}
}

// send writes one command line (literals included) and flushes it.
func (c *Client) send(line string) error {
	if err := c.err(); err != nil {
		return err
	}
	if _, err := c.w.WriteString(line + "\r\n"); err != nil {
		return err
	}
	return c.w.Flush()
}

// cmd sends a command and reads its answer (budget ControlBytes).
func (c *Client) cmd(line string) ([][]token, response, *remote.Error) {
	if err := c.err(); err != nil {
		return nil, response{}, c.ioErr(err)
	}
	c.lc.Allow(ControlBytes)
	if err := c.send(line); err != nil {
		return nil, response{}, c.ioErr(err)
	}
	return c.readAnswer()
}

// simple runs a command that answers no data; NO and BYE are errors.
func (c *Client) simple(line string) (response, *remote.Error) {
	data, r, e := c.cmd(line)
	if e != nil {
		return r, e
	}
	if r.kind != "OK" {
		return r, c.respErr(r)
	}
	if len(data) != 0 {
		return r, c.ioErr(bad("unexpected data"))
	}
	return r, nil
}

// respErr turns NO or BYE into an error: not_found for a script that
// does not exist, too_large for a quota, protocol otherwise, with the
// server's text cleaned.
func (c *Client) respErr(r response) *remote.Error {
	code := remote.CodeProtocol
	switch {
	case r.kind == "BYE":
		code = remote.CodeConnect
	case r.code == "NONEXISTENT":
		code = remote.CodeNotFound
	case strings.HasPrefix(r.code, "QUOTA"):
		code = remote.CodeTooLarge
	}
	text := r.text
	if text == "" {
		text = "the server refused: " + strings.ToLower(nonEmpty(r.code, r.kind))
	}
	return remote.Fail(code, text, c.secrets...)
}

// ioErr turns a failed read or write into an *remote.Error and breaks
// the connection (its state is unknown after it).
func (c *Client) ioErr(err error) *remote.Error {
	var e *remote.Error
	if errors.As(err, &e) {
		return e
	}
	c.markBroken(err)
	var pe *protoError
	switch {
	case c.lc.TooMuch(), errors.Is(err, errLineTooLong), errors.Is(err, errLiteralTooLong):
		msg := netguard.ErrTooMuch.Error()
		if !c.lc.TooMuch() {
			msg = err.Error()
		}
		return &remote.Error{Code: remote.CodeTooLarge, Detail: msg}
	case errors.As(err, &pe):
		return remote.Fail(remote.CodeProtocol, pe.Error(), c.secrets...)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return remote.Fail(remote.CodeConnect, "the server ended the connection")
	}
	return remote.Classify(err, nil, remote.CodeConnect, c.secrets...)
}

func (c *Client) markBroken(err error) {
	c.mu.Lock()
	if c.broken == nil {
		c.broken = err
	}
	c.mu.Unlock()
	c.lc.Close()
}

func (c *Client) err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return remote.Fail(remote.CodeConnect, "the connection to the server was lost")
	}
	return nil
}

// ListScripts lists the scripts (at most 1024) and which one is active.
func (c *Client) ListScripts() ([]Script, error) {
	data, r, e := c.cmd("LISTSCRIPTS")
	if e != nil {
		return nil, e
	}
	if r.kind != "OK" {
		return nil, c.respErr(r)
	}
	list := make([]Script, 0, len(data))
	for _, toks := range data {
		if len(toks) > 2 || toks[0].kind != tString || !validName(toks[0].s) {
			return nil, c.ioErr(bad("invalid script name"))
		}
		s := Script{Name: toks[0].s}
		if len(toks) == 2 {
			if toks[1].kind != tAtom || !strings.EqualFold(toks[1].s, "ACTIVE") {
				return nil, c.ioErr(bad("invalid script list"))
			}
			s.Active = true
		}
		list = append(list, s)
	}
	return list, nil
}

// GetScript returns a script's content (at most MaxScript bytes). A
// script that does not exist is remote.CodeNotFound.
func (c *Client) GetScript(name string) (string, error) {
	if !validName(name) {
		return "", remote.Fail(remote.CodeProtocol, "the script name is not valid")
	}
	data, r, e := c.cmd("GETSCRIPT " + quote(name))
	if e != nil {
		return "", e
	}
	if r.kind != "OK" {
		return "", c.respErr(r)
	}
	if len(data) != 1 || len(data[0]) != 1 || data[0][0].kind != tString {
		return "", c.ioErr(bad("invalid script"))
	}
	s := data[0][0].s
	if !utf8.ValidString(s) {
		return "", c.ioErr(bad("the script is not valid UTF-8"))
	}
	return s, nil
}

// CheckScript asks the server whether content is a valid script without
// storing it (servers with VERSION only). The server's complaint is the
// error's detail.
func (c *Client) CheckScript(content string) error {
	if e := checkContent(content); e != nil {
		return e
	}
	if _, e := c.simple("CHECKSCRIPT " + literalPlus(content)); e != nil {
		return e
	}
	return nil
}

// PutScript stores a script (replacing one of that name), after
// CHECKSCRIPT when the server has it. It does not activate it.
func (c *Client) PutScript(name, content string) error {
	if !validName(name) {
		return remote.Fail(remote.CodeProtocol, "the script name is not valid")
	}
	if e := checkContent(content); e != nil {
		return e
	}
	if c.caps.Version != "" {
		if err := c.CheckScript(content); err != nil {
			return err
		}
	}
	if _, e := c.simple("PUTSCRIPT " + quote(name) + " " + literalPlus(content)); e != nil {
		return e
	}
	return nil
}

func checkContent(content string) *remote.Error {
	if len(content) > MaxScript {
		return remote.Fail(remote.CodeTooLarge, "the script is too large")
	}
	if !utf8.ValidString(content) {
		return remote.Fail(remote.CodeProtocol, "the script is not valid UTF-8")
	}
	return nil
}

// SetActive makes name the active script; "" deactivates all.
func (c *Client) SetActive(name string) error {
	if name != "" && !validName(name) {
		return remote.Fail(remote.CodeProtocol, "the script name is not valid")
	}
	if _, e := c.simple("SETACTIVE " + quote(name)); e != nil {
		return e
	}
	return nil
}

// DeleteScript deletes a script (not the active one: servers refuse).
func (c *Client) DeleteScript(name string) error {
	if !validName(name) {
		return remote.Fail(remote.CodeProtocol, "the script name is not valid")
	}
	if _, e := c.simple("DELETESCRIPT " + quote(name)); e != nil {
		return e
	}
	return nil
}

// Logout says LOGOUT (waiting at most LogoutTimeout) and closes the
// connection.
func (c *Client) Logout() error {
	defer c.Close()
	if c.err() != nil {
		return nil
	}
	done := make(chan *remote.Error, 1)
	go func() {
		_, e := c.simple("LOGOUT")
		done <- e
	}()
	select {
	case e := <-done:
		if e != nil && e.Code != remote.CodeConnect {
			return e
		}
	case <-time.After(LogoutTimeout):
	}
	return nil
}

// Close closes the connection without LOGOUT.
func (c *Client) Close() error {
	if c.stop != nil {
		c.stop()
	}
	c.markBroken(io.ErrClosedPipe)
	return nil
}

// TestInfo is what a connection test learned besides the TestResult.
type TestInfo struct {
	// Vacation: the server offers the Sieve vacation extension, so the
	// out-of-office reply can be set.
	Vacation       bool     `json:"vacation"`
	Implementation string   `json:"implementation,omitempty"`
	Extensions     []string `json:"extensions,omitempty"`
}

// Test connects, signs in and lists the scripts, for the connection test.
// The TestResult's Folders is the number of scripts; info says whether
// the out-of-office reply can be used. The certificate is reported in
// every case where the server showed one.
func Test(ctx context.Context, guard netguard.Policy, creds remote.Creds) (remote.TestResult, TestInfo) {
	c, e := dial(ctx, guard, creds)
	if e != nil {
		return remote.Result(e), TestInfo{}
	}
	defer c.Logout()
	list, err := c.ListScripts()
	if err != nil {
		r := remote.Result(err)
		r.Cert = c.cert
		return r, TestInfo{}
	}
	info := TestInfo{Vacation: c.caps.Has("vacation"), Implementation: c.caps.Implementation, Extensions: c.caps.Extensions}
	return remote.TestResult{OK: true, Code: remote.CodeOK, Cert: c.cert, Folders: len(list)}, info
}
