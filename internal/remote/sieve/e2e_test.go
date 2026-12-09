//go:build e2e

// Tests against real ManageSieve servers (build tag e2e):
//
//   - OwnMail: started here from OWNMAIL_BIN (default
//     /tmp/ob-e2e-bin/ownmail when it exists) with -managesieve on a free
//     port, set up through its API with one mailbox.
//
//   - Any other server (Stalwart, Dovecot …) given by
//     E2E_SIEVE_ADDR=host:port, E2E_SIEVE_USER and E2E_SIEVE_PASSWORD
//     (STARTTLS; the self-signed certificate is pinned from the
//     connection test). For Stalwart:
//
//     mkdir -p /tmp/ob-sieve-stalwart
//     echo '{"@type":"RocksDb","path":"/var/lib/stalwart/data"}' >/tmp/ob-sieve-stalwart/config.json
//     docker run -d --name ob-sieve-stalwart -e STALWART_RECOVERY_ADMIN=admin:<password> \
//     -v /tmp/ob-sieve-stalwart/config.json:/etc/stalwart/config.json:ro \
//     -p 127.0.0.1::4190 stalwartlabs/stalwart:v1.2.4
//     E2E_SIEVE_ADDR=127.0.0.1:$(docker port ob-sieve-stalwart 4190 | cut -d: -f2) \
//     E2E_SIEVE_USER=admin E2E_SIEVE_PASSWORD=<password> go test -tags e2e ./internal/remote/sieve/
//     docker rm -f -v ob-sieve-stalwart
package sieve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

func TestE2EOwnMail(t *testing.T) {
	bin := os.Getenv("OWNMAIL_BIN")
	if bin == "" {
		if _, err := os.Stat("/tmp/ob-e2e-bin/ownmail"); err == nil {
			bin = "/tmp/ob-e2e-bin/ownmail"
		}
	}
	if bin == "" {
		t.Skip("OWNMAIL_BIN not set")
	}
	// Short: OwnMail's admin socket lives below its data directory.
	dir, err := os.MkdirTemp("/tmp", "obsv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	httpPort, sievePort := freePort(t), freePort(t)
	logPath := filepath.Join(dir, "ownmail.log")
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	cmd := exec.Command(bin, "serve", "-data", filepath.Join(dir, "om"), "-listen", "127.0.0.1:"+strconv.Itoa(httpPort),
		"-hostname", "mail.example.test", "-tls", "internal",
		"-smtp", "", "-submission", "", "-submissions", "", "-imaps", "",
		"-managesieve", "127.0.0.1:"+strconv.Itoa(sievePort),
		"-update-check=false", "-error-reports=false", "-reach-check=false")
	cmd.Stdout, cmd.Stderr = logf, logf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			b, _ := os.ReadFile(logPath)
			t.Logf("ownmail log:\n%s", lastLines(string(b), 40))
		}
	})
	code := waitLog(t, logPath, regexp.MustCompile(`setup_code=([A-Z0-9-]+)`))
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	base := "http://127.0.0.1:" + strconv.Itoa(httpPort)
	call := func(path string, body any) {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(http.MethodPost, base+path, rd)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Ownmail-Request", "1")
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("%s: %s", path, resp.Status)
		}
	}
	const pass = "ann-e2e-Pässword-1"
	call("/api/setup", map[string]string{"code": code, "email": "admin@example.org", "password": "ownmail-admin-password"})
	call("/api/mail/domains", map[string]string{"domain": "example.test"})
	call("/api/mail/domains/example.test/activate", nil)
	call("/api/mail/domains/example.test/mailboxes", map[string]string{"local_part": "ann", "password": pass})
	waitLog(t, logPath, regexp.MustCompile(`mailboxes=(1)`))
	waitListening(t, sievePort)

	exercise(t, remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: sievePort, TLS: remote.TLSStartTLS, Username: "ann@example.test"},
		Password: pass,
	}, []string{"ann@example.test"})
}

func TestE2EServer(t *testing.T) {
	addr := os.Getenv("E2E_SIEVE_ADDR")
	if addr == "" {
		t.Skip("E2E_SIEVE_ADDR not set")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	exercise(t, remote.Creds{
		Endpoint: remote.Endpoint{Host: host, Port: p, TLS: remote.TLSStartTLS, Username: os.Getenv("E2E_SIEVE_USER")},
		Password: os.Getenv("E2E_SIEVE_PASSWORD"),
	}, []string{"ann@example.test"})
}

// exercise runs the whole flow against a real server: the connection
// test with pinning, a refused sign-in, the script commands, and the
// out-of-office reply next to a hand-written script.
func exercise(t *testing.T, creds remote.Creds, addrs []string) {
	ctx := t.Context()
	guard := remotetest.Guard()

	// A self-signed certificate: shown, then pinned.
	r, _ := Test(ctx, guard, creds)
	if r.Code != remote.CodeCertUntrusted || r.Cert == nil {
		t.Fatalf("test without pin = %+v", r)
	}
	creds.Pin = r.Cert.Fingerprint
	r, info := Test(ctx, guard, creds)
	if !r.OK || !info.Vacation {
		t.Fatalf("test = %+v, info = %+v", r, info)
	}
	t.Logf("server %q, %d scripts, extensions %v", info.Implementation, r.Folders, info.Extensions)

	wrong := creds
	wrong.Password = "wrong-" + creds.Password
	r, _ = Test(ctx, guard, wrong)
	if r.Code != remote.CodeAuth || strings.Contains(r.Detail, wrong.Password) || strings.Contains(r.Detail, creds.Username) {
		t.Fatalf("wrong password = %+v", r)
	}
	t.Logf("wrong password: %+v", r.Detail)

	c, err := Dial(ctx, guard, creds)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	cleanup := func() {
		c.SetActive("")
		list, err := c.ListScripts()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.Name == ScriptName || strings.HasPrefix(s.Name, "e2e ") {
				if err := c.DeleteScript(s.Name); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	cleanup()
	defer cleanup()

	// Plain script commands.
	_, err = c.GetScript("e2e missing")
	if remote.Code(err) != remote.CodeNotFound {
		t.Fatalf("missing script: %v", err)
	}
	err = c.PutScript("e2e broken", "if true { nonsense_command; }\r\n")
	if remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("broken script: %v", err)
	}
	t.Logf("broken script: %v", err)
	hand := "# by hand\r\nrequire [\"vacation\", \"fileinto\"];\r\nvacation :days 2 \"Gone {fishing}\";\r\n"
	if err := c.PutScript("e2e hand", hand); err != nil {
		t.Fatal(err)
	}
	if got, err := c.GetScript("e2e hand"); err != nil || strings.ReplaceAll(got, "\r\n", "\n") != strings.ReplaceAll(hand, "\r\n", "\n") {
		t.Fatalf("GetScript = %q, %v", got, err)
	}

	// The reply: nothing yet.
	o, err := c.OutOfOffice(time.Now())
	if err != nil || o.Enabled || o.HandWritten {
		t.Fatalf("read = %+v, %v", o, err)
	}

	// A hand-written active script is never replaced.
	if err := c.SetActive("e2e hand"); err != nil {
		t.Fatal(err)
	}
	if o, err = c.OutOfOffice(time.Now()); err != nil || !o.HandWritten {
		t.Fatalf("read = %+v, %v", o, err)
	}
	if _, err := c.SetOutOfOffice(OutOfOffice{Enabled: true, Text: "x"}, addrs, time.Now()); !errors.Is(err, ErrHandWritten) {
		t.Fatalf("set over hand-written: %v", err)
	}
	if got, _ := c.GetScript("e2e hand"); strings.ReplaceAll(got, "\r\n", "\n") != strings.ReplaceAll(hand, "\r\n", "\n") {
		t.Fatal("hand-written script changed")
	}
	if err := c.SetActive(""); err != nil {
		t.Fatal(err)
	}

	// On, with everything that needs escaping.
	today := time.Now().UTC().Format("2006-01-02")
	in := OutOfOffice{Enabled: true, Subject: `Away "for now" \ back soon`,
		Text:  "Hello,\n\nI am away.\n.\n.. two dots\n\"quoted\" \\ backslash {5}\n}\n# not a comment\nGrüße",
		Start: today, End: time.Now().AddDate(0, 0, 10).UTC().Format("2006-01-02"), Zone: "+0000", Days: 3}
	set, err := c.SetOutOfOffice(in, addrs, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !set.Enabled || !set.On {
		t.Fatalf("set = %+v", set)
	}
	list, err := c.ListScripts()
	if err != nil {
		t.Fatal(err)
	}
	active := ""
	for _, s := range list {
		if s.Active {
			active = s.Name
		}
	}
	if active != ScriptName {
		t.Fatalf("active = %q (%v)", active, list)
	}

	// Read back over a new connection.
	c2, err := Dial(ctx, guard, creds)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c2.OutOfOffice(time.Now())
	c2.Logout()
	if err != nil || got != set {
		t.Fatalf("read back = %+v, %v; want %+v", got, err, set)
	}
	script, _ := c.GetScript(ScriptName)
	t.Logf("stored script:\n%s", script)

	// Off: kept, deactivated, reads as off.
	off, err := c.SetOutOfOffice(OutOfOffice{}, addrs, time.Now())
	if err != nil || off.Enabled {
		t.Fatalf("off = %+v, %v", off, err)
	}
	list, _ = c.ListScripts()
	kept := false
	for _, s := range list {
		if s.Active {
			t.Fatalf("still active: %v", list)
		}
		kept = kept || s.Name == ScriptName
	}
	if !kept {
		t.Fatal("script removed")
	}
	if o, err = c.OutOfOffice(time.Now()); err != nil || o.Enabled || o.HandWritten {
		t.Fatalf("read off = %+v, %v", o, err)
	}
	// And on again.
	if o, err = c.SetOutOfOffice(OutOfOffice{Enabled: true, Text: "Back on."}, addrs, time.Now()); err != nil || !o.On {
		t.Fatalf("on again = %+v, %v", o, err)
	}
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func waitLog(t *testing.T, path string, re *regexp.Regexp) string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(path)
		if m := re.FindStringSubmatch(string(b)); m != nil {
			return m[1]
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s in the log", re)
	return ""
}

func waitListening(t *testing.T, port int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			c.Close()
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("port %d not listening", port)
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
