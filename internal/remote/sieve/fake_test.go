package sieve

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
)

// fakeServer is a small ManageSieve server for the tests: STARTTLS or
// implicit TLS (or neither), PLAIN and LOGIN, scripts in memory, and
// switches for misbehaving.
type fakeServer struct {
	cert remotetest.Cert
	port int
	mode string // remote.TLSStartTLS, remote.TLSImplicit, or "plain" (no STARTTLS)

	mu       sync.Mutex
	sasl     string // mechanisms after TLS
	sieve    string // SIEVE capability
	version  bool   // announce VERSION (CHECKSCRIPT)
	scripts  map[string]string
	active   string
	commands []string // command names in order
	// literalNames: LISTSCRIPTS sends names as literals.
	literalNames bool
	// raw, when set, answers a command name with these bytes instead.
	raw map[string]string
	// injectAfterStartTLS is sent right after the OK to STARTTLS.
	injectAfterStartTLS string
	// echoEncoded: a failed sign-in repeats what the client sent, as sent
	// (base64).
	echoEncoded bool
}

func startFake(t *testing.T, mode string) *fakeServer {
	t.Helper()
	f := &fakeServer{
		cert:    remotetest.SelfSigned(t),
		mode:    mode,
		sasl:    "PLAIN LOGIN",
		sieve:   "fileinto vacation date relational envelope",
		version: true,
		scripts: map[string]string{},
		raw:     map[string]string{},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f.port = remotetest.Port(t, ln)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

// creds signs in to f, trusting its certificate by its pin.
func (f *fakeServer) creds() remote.Creds {
	tlsMode := remote.TLSStartTLS
	if f.mode == remote.TLSImplicit {
		tlsMode = remote.TLSImplicit
	}
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: f.port, TLS: tlsMode, Username: testUser},
		Password: testPass,
		Pin:      f.cert.Fingerprint,
	}
}

func (f *fakeServer) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

type fakeConn struct {
	c      net.Conn
	r      *bufio.Reader
	tls    bool
	authed bool
}

func (fc *fakeConn) write(s string) { io.WriteString(fc.c, s) }

func (f *fakeServer) caps(fc *fakeConn) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	b.WriteString(`"IMPLEMENTATION" "Fake Sieve"` + "\r\n")
	if fc.tls {
		b.WriteString(`"SASL" "` + f.sasl + `"` + "\r\n")
	} else {
		b.WriteString(`"SASL" ""` + "\r\n")
		if f.mode == remote.TLSStartTLS {
			b.WriteString(`"STARTTLS"` + "\r\n")
		}
	}
	// The extensions as a literal, to read one in a capability.
	b.WriteString(`"SIEVE" {` + strconv.Itoa(len(f.sieve)) + "}\r\n" + f.sieve + "\r\n")
	b.WriteString(`"MAXREDIRECTS" "4"` + "\r\n")
	b.WriteString(`"NOTIFY" "mailto"` + "\r\n")
	if f.version {
		b.WriteString(`"VERSION" "1.0"` + "\r\n")
	}
	return b.String()
}

func (f *fakeServer) serve(c net.Conn) {
	defer c.Close()
	fc := &fakeConn{c: c, r: bufio.NewReader(c)}
	if f.mode == remote.TLSImplicit {
		tc := tls.Server(c, f.cert.ServerTLS())
		if tc.Handshake() != nil {
			return
		}
		fc.c, fc.r, fc.tls = tc, bufio.NewReader(tc), true
	}
	fc.write(f.caps(fc) + "OK \"Ready\"\r\n")
	for {
		name, args, err := readCommand(fc.r)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.commands = append(f.commands, name)
		raw, hasRaw := f.raw[name]
		f.mu.Unlock()
		if hasRaw {
			fc.write(raw)
			if strings.HasPrefix(raw, "BYE") {
				return
			}
			continue
		}
		if !f.dispatch(fc, name, args) {
			return
		}
	}
}

// readCommand reads a command: name and string arguments (quoted, or
// literals {n} / {n+}).
func readCommand(r *bufio.Reader) (string, []string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	sp := strings.IndexByte(line, ' ')
	if sp < 0 {
		return strings.ToUpper(line), nil, nil
	}
	name, rest := strings.ToUpper(line[:sp]), line[sp+1:]
	var args []string
	for {
		rest = strings.TrimLeft(rest, " ")
		if rest == "" {
			return name, args, nil
		}
		switch rest[0] {
		case '"':
			var b strings.Builder
			i := 1
			for ; i < len(rest) && rest[i] != '"'; i++ {
				if rest[i] == '\\' {
					i++
				}
				b.WriteByte(rest[i])
			}
			args = append(args, b.String())
			rest = rest[i+1:]
		case '{':
			end := strings.IndexByte(rest, '}')
			n, err := strconv.Atoi(strings.TrimSuffix(rest[1:end], "+"))
			if err != nil {
				return "", nil, err
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(r, buf); err != nil {
				return "", nil, err
			}
			args = append(args, string(buf))
			next, err := r.ReadString('\n')
			if err != nil {
				return "", nil, err
			}
			rest = strings.TrimRight(next, "\r\n")
		default:
			return "", nil, errors.New("bad argument")
		}
	}
}

func q(s string) string { return quote(s) }

func lit(s string) string { return "{" + strconv.Itoa(len(s)) + "}\r\n" + s }

func (f *fakeServer) dispatch(fc *fakeConn, name string, args []string) bool {
	switch name {
	case "CAPABILITY":
		fc.write(f.caps(fc) + "OK \"Done\"\r\n")
		return true
	case "LOGOUT":
		fc.write("OK \"Bye\"\r\n")
		return false
	case "STARTTLS":
		if fc.tls || f.mode != remote.TLSStartTLS {
			fc.write("NO \"No\"\r\n")
			return true
		}
		f.mu.Lock()
		inject := f.injectAfterStartTLS
		f.mu.Unlock()
		fc.write("OK \"Begin TLS\"\r\n" + inject)
		tc := tls.Server(fc.c, f.cert.ServerTLS())
		if tc.Handshake() != nil {
			return false
		}
		fc.c, fc.r, fc.tls = tc, bufio.NewReader(tc), true
		fc.write(f.caps(fc) + "OK \"TLS active\"\r\n")
		return true
	case "AUTHENTICATE":
		return f.auth(fc, args)
	}
	if !fc.authed {
		fc.write("NO \"Sign in first\"\r\n")
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case "LISTSCRIPTS":
		names := make([]string, 0, len(f.scripts))
		for n := range f.scripts {
			names = append(names, n)
		}
		sort.Strings(names)
		var b strings.Builder
		for _, n := range names {
			if f.literalNames {
				b.WriteString(lit(n))
			} else {
				b.WriteString(q(n))
			}
			if n == f.active {
				b.WriteString(" ACTIVE")
			}
			b.WriteString("\r\n")
		}
		fc.write(b.String() + "OK \"Listed\"\r\n")
	case "GETSCRIPT":
		s, ok := f.scripts[args[0]]
		if !ok {
			fc.write("NO (NONEXISTENT) \"No such script\"\r\n")
			break
		}
		fc.write(lit(s) + "\r\nOK \"Done\"\r\n")
	case "CHECKSCRIPT":
		if strings.Contains(args[0], "REJECT") {
			fc.write("NO \"line 1: syntax error near REJECT\"\r\n")
			break
		}
		fc.write("OK (WARNINGS) \"fine\"\r\n")
	case "PUTSCRIPT":
		if strings.Contains(args[1], "REJECT") {
			fc.write("NO \"line 1: syntax error near REJECT\"\r\n")
			break
		}
		f.scripts[args[0]] = args[1]
		fc.write("OK \"Stored\"\r\n")
	case "SETACTIVE":
		if _, ok := f.scripts[args[0]]; !ok && args[0] != "" {
			fc.write("NO (NONEXISTENT) \"No such script\"\r\n")
			break
		}
		f.active = args[0]
		fc.write("OK\r\n")
	case "DELETESCRIPT":
		if args[0] == f.active {
			fc.write("NO (ACTIVE) \"The active script cannot be deleted\"\r\n")
			break
		}
		if _, ok := f.scripts[args[0]]; !ok {
			fc.write("NO (NONEXISTENT) \"No such script\"\r\n")
			break
		}
		delete(f.scripts, args[0])
		fc.write("OK\r\n")
	default:
		fc.write("NO \"Unknown command\"\r\n")
	}
	return true
}

func (f *fakeServer) auth(fc *fakeConn, args []string) bool {
	if !fc.tls {
		fc.write("NO (ENCRYPT-NEEDED) \"Use STARTTLS\"\r\n")
		return true
	}
	f.mu.Lock()
	mechs := f.sasl
	f.mu.Unlock()
	mech := strings.ToUpper(args[0])
	if !strings.Contains(" "+mechs+" ", " "+mech+" ") {
		fc.write("NO \"Unsupported mechanism\"\r\n")
		return true
	}
	var user, pass string
	var sent []string // what the client sent, as sent
	switch mech {
	case "PLAIN":
		if len(args) != 2 {
			fc.write("NO \"initial response expected\"\r\n")
			return true
		}
		sent = append(sent, args[1])
		dec, _ := base64.StdEncoding.DecodeString(args[1])
		parts := strings.Split(string(dec), "\x00")
		if len(parts) != 3 {
			fc.write("NO \"bad data\"\r\n")
			return true
		}
		user, pass = parts[1], parts[2]
	case "LOGIN":
		read := func(challenge string) (string, bool) {
			fc.write(q(base64.StdEncoding.EncodeToString([]byte(challenge))) + "\r\n")
			line, err := fc.r.ReadString('\n')
			if err != nil {
				return "", false
			}
			line = strings.Trim(strings.TrimRight(line, "\r\n"), `"`)
			sent = append(sent, line)
			dec, _ := base64.StdEncoding.DecodeString(line)
			return string(dec), true
		}
		var ok bool
		if user, ok = read("Username:"); !ok {
			return false
		}
		if pass, ok = read("Password:"); !ok {
			return false
		}
	}
	f.mu.Lock()
	echo := f.echoEncoded
	f.mu.Unlock()
	if (user != testUser || pass != testPass) && echo {
		fc.write(fmt.Sprintf("NO \"Authentication failed, got %s\"\r\n", strings.Join(sent, " ")))
		return true
	}
	if user != testUser || pass != testPass {
		// A careless server that repeats what it got.
		fc.write(fmt.Sprintf("NO \"Authentication failed for %s with %s\"\r\n", user, pass))
		return true
	}
	fc.authed = true
	fc.write("OK \"Signed in\"\r\n")
	return true
}
