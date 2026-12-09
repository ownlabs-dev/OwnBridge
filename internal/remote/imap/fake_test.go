package imap

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

// fakeIMAP is a scripted IMAP server over TLS for the extensions
// imapmemserver lacks (ACL, QUOTA, other users' namespaces). It answers
// only CAPABILITY, LOGIN, NAMESPACE, LIST, MYRIGHTS, GETQUOTAROOT and
// LOGOUT, from the script; everything else gets BAD.
type fakeIMAP struct {
	// caps after IMAP4rev1, e.g. "NAMESPACE ACL QUOTA".
	caps string
	// namespace is the NAMESPACE answer after "* NAMESPACE "; "" answers
	// BAD.
	namespace string
	// lists maps a LIST pattern to the untagged lines after "* LIST ";
	// a pattern not in the map gets an empty answer, "NO" as the only
	// line answers NO.
	lists map[string][]string
	// rights maps a folder to its MYRIGHTS rights; a folder not in the
	// map gets NO. answerAs, when set, names the folder in the answer.
	rights   map[string]string
	answerAs map[string]string
	// quota are the untagged lines for GETQUOTAROOT; nil answers NO.
	quota []string

	cert remotetest.Cert
	port int
	mu   sync.Mutex
	seen []string // commands received (name and arguments)
}

const (
	fakeUser = "ann@example.org"
	fakePass = "fake-password"
)

func (f *fakeIMAP) start(t *testing.T) {
	t.Helper()
	f.cert = remotetest.SelfSigned(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", f.cert.ServerTLS())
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
}

func (f *fakeIMAP) creds() remote.Creds {
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: f.port, TLS: remote.TLSImplicit, Username: fakeUser},
		Password: fakePass,
		Pin:      f.cert.Fingerprint,
	}
}

func (f *fakeIMAP) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

func (f *fakeIMAP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	caps := strings.TrimSpace("IMAP4rev1 " + f.caps)
	send := func(lines ...string) {
		for _, l := range lines {
			w.WriteString(l + "\r\n")
		}
		w.Flush()
	}
	send("* OK [CAPABILITY " + caps + "] fake ready")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		tag, cmd, args := parseCommand(strings.TrimRight(line, "\r\n"))
		f.mu.Lock()
		f.seen = append(f.seen, strings.TrimSpace(cmd+" "+strings.Join(args, " ")))
		f.mu.Unlock()
		switch cmd {
		case "CAPABILITY":
			send("* CAPABILITY "+caps, tag+" OK done")
		case "LOGIN":
			if len(args) == 2 && args[0] == fakeUser && args[1] == fakePass {
				send(tag + " OK [CAPABILITY " + caps + "] signed in")
			} else {
				send(tag + " NO [AUTHENTICATIONFAILED] wrong")
			}
		case "NAMESPACE":
			if f.namespace == "" {
				send(tag + " BAD not here")
			} else {
				send("* NAMESPACE "+f.namespace, tag+" OK done")
			}
		case "LIST":
			if len(args) < 2 {
				send(tag + " BAD args")
				continue
			}
			lines := f.lists[args[1]]
			if len(lines) == 1 && lines[0] == "NO" {
				send(tag + " NO cannot list")
				continue
			}
			for _, l := range lines {
				w.WriteString("* LIST " + l + "\r\n")
			}
			send(tag + " OK done")
		case "MYRIGHTS":
			if len(args) != 1 {
				send(tag + " BAD args")
				continue
			}
			rights, ok := f.rights[args[0]]
			if !ok {
				send(tag + " NO no rights")
				continue
			}
			name := args[0]
			if as, ok := f.answerAs[name]; ok {
				name = as
			}
			send("* MYRIGHTS "+quote(name)+" "+rights, tag+" OK done")
		case "GETQUOTAROOT":
			if f.quota == nil {
				send(tag + " NO no quota")
				continue
			}
			send(append(append([]string(nil), f.quota...), tag+" OK done")...)
		case "LOGOUT":
			send("* BYE bye", tag+" OK done")
			return
		default:
			send(tag + " BAD unknown command")
		}
	}
}

// parseCommand splits "tag CMD arg arg" with atoms and quoted strings
// (no literals: the tests use ASCII names and passwords).
func parseCommand(line string) (tag, cmd string, args []string) {
	var toks []string
	for i := 0; i < len(line); {
		switch line[i] {
		case ' ':
			i++
		case '"':
			var b strings.Builder
			i++
			for i < len(line) && line[i] != '"' {
				if line[i] == '\\' && i+1 < len(line) {
					i++
				}
				b.WriteByte(line[i])
				i++
			}
			i++
			toks = append(toks, b.String())
		default:
			j := strings.IndexByte(line[i:], ' ')
			if j < 0 {
				j = len(line) - i
			}
			toks = append(toks, line[i:i+j])
			i += j
		}
	}
	if len(toks) < 2 {
		return "*", "", nil
	}
	return toks[0], strings.ToUpper(toks[1]), toks[2:]
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// listLine is a LIST answer line (after "* LIST ").
func listLine(attrs string, delim rune, name string) string {
	d := "NIL"
	if delim != 0 {
		d = quote(string(delim))
	}
	return fmt.Sprintf("(%s) %s %s", attrs, d, quote(name))
}
