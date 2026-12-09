//go:build e2e

package e2e

// The optional parts of IMAP accounts end to end: the out-of-office reply
// over ManageSieve against OwnMail (which runs the Sieve script when mail
// arrives, so the reply really goes out), and shared mailboxes, quota and
// the out-of-office reply against Dovecot in Docker.
//
// Both run after TestEndToEnd in the same OwnBridge (they sign in as the
// person it set up, or set OwnBridge up themselves when run alone with
// E2E_RUN) and add accounts and spaces of their own.

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
	"github.com/ownlabs-dev/ownbridge/internal/remote/sieve"
)

// signIn signs api in as the person of TestEndToEnd, setting OwnBridge up
// first when that has not happened yet.
func signIn(t *testing.T, e env, api *apiClient) {
	t.Helper()
	var need struct {
		Needed bool `json:"needed"`
	}
	api.do("GET", "/api/setup", nil, 200, &need)
	if need.Needed {
		api.do("POST", "/api/setup", map[string]any{"code": e.SetupCode, "email": "person@example.org",
			"password": "person-password-e2e"}, 201, nil)
		return
	}
	api.do("POST", "/api/auth/signin", map[string]any{"email": "person@example.org", "password": "person-password-e2e"}, 200, nil)
}

// accessKey makes a space with one account and the given rights and
// returns its MCP address and an access key.
func accessKey(t *testing.T, api *apiClient, name, slug, accountID string, rights map[string]any) (string, string) {
	t.Helper()
	ra := map[string]any{"account_id": accountID, "calendar": "none", "contacts": "none"}
	for k, v := range rights {
		ra[k] = v
	}
	var sp, na map[string]any
	api.do("POST", "/api/spaces", map[string]any{"name": name, "slug": slug, "default_account_id": accountID,
		"accounts": []map[string]any{ra}}, 201, &sp)
	api.do("POST", "/api/spaces/"+str(sp["id"])+"/accesses", map[string]any{"name": "e2e"}, 201, &na)
	return str(sp["url"]), str(na["token"])
}

// connect connects a real MCP client; the session is closed with t.
func connect(t *testing.T, ctx context.Context, url, token string) mcpT {
	t.Helper()
	s, err := mcpConnect(ctx, url, token)
	if err != nil {
		t.Fatalf("connect %s: %v", url, err)
	}
	t.Cleanup(func() { s.Close() })
	return mcpT{t: t, ctx: ctx, s: s}
}

func hasTools(t *testing.T, m mcpT, want ...string) {
	t.Helper()
	names := m.toolNames()
	for _, w := range want {
		if !slices.Contains(names, w) {
			t.Fatalf("tool %s missing; have %v", w, names)
		}
	}
}

// sieveClient signs in to a ManageSieve server directly, as a mail
// program would.
func sieveClient(t *testing.T, ctx context.Context, addr, user, pass, pin string) *sieve.Client {
	t.Helper()
	c, err := sieve.Dial(ctx, remotetest.Guard(), remote.Creds{
		Endpoint: remote.Endpoint{Host: hostOf(addr), Port: portOf(addr), TLS: remote.TLSStartTLS, Username: user},
		Password: pass, Pin: pin})
	if err != nil {
		t.Fatalf("ManageSieve %s: %v", addr, err)
	}
	t.Cleanup(func() { c.Logout() })
	return c
}

// handWritten puts an active script of a mail program next to
// OwnBridge's and checks that OwnBridge shows it and never replaces it;
// the script is removed afterwards.
func handWritten(t *testing.T, m mcpT, c *sieve.Client) {
	t.Helper()
	const name = "e2e by hand"
	script := "# written in a mail program\r\nrequire [\"fileinto\"];\r\nif header :contains \"subject\" \"e2e-never\" { fileinto \"INBOX\"; }\r\n"
	if err := c.PutScript(name, script); err != nil {
		t.Fatalf("put hand-written script: %v", err)
	}
	if err := c.SetActive(name); err != nil {
		t.Fatalf("activate hand-written script: %v", err)
	}
	defer func() {
		if err := c.SetActive(""); err != nil {
			t.Errorf("deactivate: %v", err)
		}
		if err := c.DeleteScript(name); err != nil {
			t.Errorf("delete hand-written script: %v", err)
		}
	}()
	got, _ := m.call("get_out_of_office", nil)
	if got["hand_written"] != true || got["enabled"] == true {
		t.Fatalf("get_out_of_office with a hand-written script = %v", got)
	}
	msg := m.fail("set_out_of_office", map[string]any{"enabled": true, "text": "I am away."})
	if !strings.Contains(msg, "written in a mail program") {
		t.Fatalf("set_out_of_office over a hand-written script: %q", msg)
	}
	// The script is still the active one, unchanged.
	list, err := c.ListScripts()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(list, sieve.Script{Name: name, Active: true}) {
		t.Fatalf("scripts after the refusal: %+v", list)
	}
	if body, err := c.GetScript(name); err != nil || body != script {
		t.Fatalf("hand-written script changed: %q, %v", body, err)
	}
}

// TestOutOfOfficeOwnMail sets the out-of-office reply of alice at OwnMail
// through MCP, checks that bob gets the automatic reply, and that the
// rights of the space and scripts written elsewhere are respected.
func TestOutOfOfficeOwnMail(t *testing.T) {
	e := loadEnv(t)
	sieveAddr := os.Getenv("E2E_MAIL_SIEVE")
	if sieveAddr == "" {
		t.Fatal("E2E_MAIL_SIEVE is not set; run scripts/e2e.sh")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	run := hex.EncodeToString(randBytes(4))
	api := newAPI(t, e.BridgeURL)
	signIn(t, e, api)

	account := func(pins map[string]string) map[string]any {
		return map[string]any{
			"name": "Alice away " + run, "address": e.alice(), "display_name": "Alice Example",
			"imap":       map[string]any{"host": hostOf(e.IMAPS), "port": portOf(e.IMAPS), "tls": "tls", "user": e.alice()},
			"smtp":       map[string]any{"host": hostOf(e.Submissions), "port": portOf(e.Submissions), "tls": "tls", "user": e.alice()},
			"sieve":      map[string]any{"host": hostOf(sieveAddr), "port": portOf(sieveAddr)},
			"passwords":  map[string]any{"imap": e.AlicePassword},
			"pins":       pins,
			"identities": []map[string]any{{"address": "alice.away-" + run + "@" + e.Domain, "display_name": "Alice"}},
		}
	}

	var mailPin, accountID string
	t.Run("connection test finds the out-of-office reply", func(t *testing.T) {
		api.t = t
		var rep map[string]map[string]any
		api.do("POST", "/api/accounts/test", account(nil), 200, &rep)
		s := rep["sieve"]
		if s == nil || s["code"] != "cert_untrusted" {
			t.Fatalf("sieve before pinning: %v", s)
		}
		mailPin = str(obj(rep["imap"]["cert"])["fingerprint"])
		if got := str(obj(s["cert"])["fingerprint"]); got != mailPin {
			t.Fatalf("ManageSieve certificate %s, IMAP %s (both OwnMail's)", got, mailPin)
		}
		if rep["capabilities"]["out_of_office"] != false {
			t.Fatalf("capabilities without a trusted out-of-office server: %v", rep["capabilities"])
		}
		pins := map[string]string{"imap": mailPin, "smtp": mailPin, "sieve": mailPin}
		api.do("POST", "/api/accounts/test", account(pins), 200, &rep)
		if rep["sieve"]["ok"] != true || rep["capabilities"]["out_of_office"] != true {
			t.Fatalf("after pinning: sieve %v, capabilities %v", rep["sieve"], rep["capabilities"])
		}
		var acc map[string]any
		api.do("POST", "/api/accounts", account(pins), 201, &acc)
		accountID = str(acc["id"])
		if obj(acc["sieve"])["pinned"] != true {
			t.Fatalf("account = %v", acc)
		}
		// Tested as stored: the account keeps the capability, and its page
		// (the API behind it) shows it.
		api.do("POST", "/api/accounts/test", map[string]any{"id": accountID}, 200, &rep)
		if rep["sieve"]["ok"] != true {
			t.Fatalf("stored account test: %v", rep)
		}
		api.do("GET", "/api/accounts/"+accountID, nil, 200, &acc)
		if obj(acc["capabilities"])["out_of_office"] != true || acc["check_code"] != "" {
			t.Fatalf("account after the test = %v", acc)
		}
	})
	if accountID == "" {
		t.FailNow()
	}

	api.t = t
	anyURL, anyTok := accessKey(t, api, "E2E away "+run, "e2e-away-"+run, accountID,
		map[string]any{"organise": true, "send": true, "send_policy": "anyone", "confirm": false})
	allowURL, allowTok := accessKey(t, api, "E2E away allowlist "+run, "e2e-away-allow-"+run, accountID,
		map[string]any{"organise": true, "send": true, "send_policy": "allowlist", "allowed_recipients": []string{e.bob()}, "confirm": false})
	confirmURL, confirmTok := accessKey(t, api, "E2E away confirm "+run, "e2e-away-confirm-"+run, accountID,
		map[string]any{"organise": true, "send": true, "send_policy": "anyone", "confirm": true})
	readURL, readTok := accessKey(t, api, "E2E away read "+run, "e2e-away-read-"+run, accountID, map[string]any{})

	m := connect(t, ctx, anyURL, anyTok)
	mm := func(t *testing.T) mcpT { m.t = t; return m }
	subject := "Away until next week " + run

	t.Run("tools and the reply turned off", func(t *testing.T) {
		m := mm(t)
		hasTools(t, m, "get_out_of_office", "set_out_of_office")
		got, _ := m.call("get_out_of_office", nil)
		if got["enabled"] != false || got["on"] != false || got["hand_written"] == true {
			t.Fatalf("get_out_of_office = %v", got)
		}
		// Reading needs no more than reading; setting is not offered.
		r := connect(t, ctx, readURL, readTok)
		names := r.toolNames()
		if !slices.Contains(names, "get_out_of_office") || slices.Contains(names, "set_out_of_office") {
			t.Fatalf("read-only space tools: %v", names)
		}
	})

	t.Run("turning it on needs sending to anyone without confirmation", func(t *testing.T) {
		a := connect(t, ctx, allowURL, allowTok)
		msg := a.fail("set_out_of_office", map[string]any{"enabled": true, "subject": subject, "text": "I am away."})
		if !strings.Contains(msg, "send mail to anyone") {
			t.Fatalf("allowlist space: %q", msg)
		}
		// Turning it off only needs organising.
		if got, _ := a.call("set_out_of_office", map[string]any{"enabled": false}); got["enabled"] != false {
			t.Fatalf("turn off in the allowlist space = %v", got)
		}
		c := connect(t, ctx, confirmURL, confirmTok)
		msg = c.fail("set_out_of_office", map[string]any{"enabled": true, "subject": subject, "text": "I am away."})
		if !strings.Contains(msg, "confirm") {
			t.Fatalf("confirm space: %q", msg)
		}
	})

	sc := sieveClient(t, ctx, sieveAddr, e.alice(), e.AlicePassword, mailPin)
	today := time.Now().UTC()
	start, end := today.AddDate(0, 0, -1).Format("2006-01-02"), today.AddDate(0, 0, 7).Format("2006-01-02")

	t.Run("turn it on and read it back", func(t *testing.T) {
		m := mm(t)
		got, _ := m.call("set_out_of_office", map[string]any{"enabled": true, "subject": subject,
			"text": "I am away until next week.\n.\nYour mail is not forwarded.", "start": start, "end": end, "zone": "+0000", "days": 1})
		if got["enabled"] != true || got["on"] != true || str(got["subject"]) != subject || str(got["start"]) != start || str(got["end"]) != end {
			t.Fatalf("set_out_of_office = %v", got)
		}
		got, _ = m.call("get_out_of_office", nil)
		if got["enabled"] != true || got["on"] != true || str(got["subject"]) != subject ||
			str(got["text"]) != "I am away until next week.\n.\nYour mail is not forwarded." ||
			str(got["start"]) != start || str(got["end"]) != end || str(got["zone"]) != "+0000" || got["days"] != float64(1) {
			t.Fatalf("get_out_of_office = %v", got)
		}
		// On the server: OwnBridge's script, active, replying for the
		// account's addresses.
		list, err := sc.ListScripts()
		if err != nil || !slices.Contains(list, sieve.Script{Name: sieve.ScriptName, Active: true}) {
			t.Fatalf("scripts = %+v, %v", list, err)
		}
		body, err := sc.GetScript(sieve.ScriptName)
		if err != nil || !strings.Contains(body, "vacation") || !strings.Contains(body, "alice.away-"+run+"@"+e.Domain) {
			t.Fatalf("script = %q, %v", body, err)
		}
	})

	t.Run("bob gets the automatic reply", func(t *testing.T) {
		msg := "From: Bob <" + e.bob() + ">\r\nTo: Alice <" + e.alice() + ">\r\nSubject: Are you there " + run + "?\r\n" +
			"Message-ID: <e2e-away-" + run + "@example.test>\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\n" +
			"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nShall we meet?\r\n"
		if err := smtpSend(e, mailPin, e.bob(), e.BobPassword, e.bob(), []string{e.alice()}, msg); err != nil {
			t.Fatalf("bob sends: %v", err)
		}
		eventually(t, "the out-of-office reply in bob's INBOX", 60*time.Second, func() error {
			subs, err := imapSubjects(e, mailPin, e.bob(), e.BobPassword, "INBOX")
			if err != nil {
				return err
			}
			if count(subs, subject) != 1 {
				return fmt.Errorf("bob's INBOX: %q", subs)
			}
			return nil
		})
		text, err := imapBodyOf(e, mailPin, e.bob(), e.BobPassword, subject)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "I am away until next week.") || !strings.Contains(text, "Your mail is not forwarded.") {
			t.Fatalf("reply text = %q", text)
		}
	})

	t.Run("turn it off", func(t *testing.T) {
		m := mm(t)
		got, _ := m.call("set_out_of_office", map[string]any{"enabled": false})
		if got["enabled"] != false || got["on"] != false {
			t.Fatalf("set_out_of_office off = %v", got)
		}
		got, _ = m.call("get_out_of_office", nil)
		if got["enabled"] != false || got["hand_written"] == true {
			t.Fatalf("get_out_of_office = %v", got)
		}
		list, err := sc.ListScripts()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.Active {
				t.Fatalf("an active script after turning it off: %+v", list)
			}
		}
	})

	t.Run("a script written in a mail program is never replaced", func(t *testing.T) {
		handWritten(t, mm(t), sc)
		// Afterwards OwnBridge's script works again.
		got, _ := mm(t).call("get_out_of_office", nil)
		if got["hand_written"] == true {
			t.Fatalf("get_out_of_office after the hand-written script is gone = %v", got)
		}
	})
}

// imapBodyOf returns the text of the first message with subject in the
// user's INBOX.
func imapBodyOf(e env, pin, user, pass, subject string) (string, error) {
	c, err := imapclient.DialTLS(e.IMAPS, &imapclient.Options{TLSConfig: pinnedTLS(pin)})
	if err != nil {
		return "", err
	}
	defer c.Close()
	if err := c.Login(user, pass).Wait(); err != nil {
		return "", err
	}
	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return "", err
	}
	res, err := c.Search(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: subject}}}, nil).Wait()
	if err != nil {
		return "", err
	}
	seqs := res.AllSeqNums()
	if len(seqs) == 0 {
		return "", fmt.Errorf("no message %q", subject)
	}
	body := &imap.FetchItemBodySection{Specifier: imap.PartSpecifierText, Peek: true}
	msgs, err := c.Fetch(imap.SeqSetNum(seqs[0]), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{body}}).Collect()
	if err != nil {
		return "", err
	}
	if len(msgs) == 0 {
		return "", fmt.Errorf("no message %q", subject)
	}
	return string(msgs[0].FindBodySection(body)), nil
}

// ---- Dovecot ----

const dovecotImage = "dovecot/dovecot:2.4.5"

type dovecot struct {
	name        string
	imaps       string // 127.0.0.1:port
	managesieve string
	cert        remotetest.Cert
}

func dockerRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// startDovecot runs Dovecot in a container of its own with the
// configuration of internal/remote/imap's e2e test (alice and bob, ACL,
// quota, ManageSieve); the container and its volume are removed with t.
func startDovecot(t *testing.T) dovecot {
	t.Helper()
	if os.Getenv("E2E_DOVECOT") == "0" {
		t.Skip("E2E_DOVECOT=0")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker not running")
	}
	cert := remotetest.SelfSigned(t)
	dir := t.TempDir()
	key, err := x509.MarshalPKCS8PrivateKey(cert.TLS.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"tls.crt": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Leaf.Raw}),
		"tls.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
		"users":   []byte("alice@example.test:{PLAIN}alice-dovecot-pw::::::\nbob@example.test:{PLAIN}bob-dovecot-pw::::::\n"),
	}
	for name, data := range files {
		// Readable by the container's vmail user (test-only key).
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := dovecot{name: fmt.Sprintf("ownbridge-e2e-dovecot-%d", os.Getpid()), cert: cert}
	exec.Command("docker", "rm", "-f", "-v", d.name).Run()
	dockerRun(t, "create", "--name", d.name, "-p", "127.0.0.1::31993", "-p", "127.0.0.1::34190", dovecotImage)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", d.name).Run() })
	dockerRun(t, "cp", "../remote/imap/testdata/dovecot/dovecot.conf", d.name+":/etc/dovecot/dovecot.conf")
	dockerRun(t, "cp", filepath.Join(dir, "users"), d.name+":/etc/dovecot/users")
	dockerRun(t, "cp", filepath.Join(dir, "tls.crt"), d.name+":/etc/dovecot/ssl/tls.crt")
	dockerRun(t, "cp", filepath.Join(dir, "tls.key"), d.name+":/etc/dovecot/ssl/tls.key")
	dockerRun(t, "start", d.name)
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "60", d.name).CombinedOutput()
			t.Logf("dovecot log:\n%s", out)
		}
	})
	port := func(p string) string {
		hp := dockerRun(t, "port", d.name, p+"/tcp")
		_, n, _ := strings.Cut(strings.Split(hp, "\n")[0], "127.0.0.1:")
		if _, err := strconv.Atoi(n); err != nil {
			t.Fatalf("port %q", hp)
		}
		return "127.0.0.1:" + n
	}
	d.imaps, d.managesieve = port("31993"), port("34190")
	return d
}

// imapAs signs in to Dovecot's IMAP directly, waiting until it is up.
func (d dovecot) imapAs(t *testing.T, user, pass string) *imapclient.Client {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		c, err := imapclient.DialTLS(d.imaps, &imapclient.Options{TLSConfig: pinnedTLS(d.cert.Fingerprint)})
		if err == nil {
			if err = c.Login(user, pass).Wait(); err == nil {
				t.Cleanup(func() { c.Close() })
				return c
			}
			c.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("IMAP %s: %v", user, err)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// TestDovecotSharedQuotaOutOfOffice adds alice's account at Dovecot to
// OwnBridge and checks through MCP that list_mailboxes shows bob's
// mailbox shared with her and a public one with their rights, her quota,
// and that the out-of-office reply can be set over ManageSieve. Dovecot
// has no submission server here: the account's sending server is a port
// nothing listens on, which only makes the connection test report it.
func TestDovecotSharedQuotaOutOfOffice(t *testing.T) {
	e := loadEnv(t)
	d := startDovecot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	run := hex.EncodeToString(randBytes(4))
	const alice, bob = "alice@example.test", "bob@example.test"

	// bob shares his INBOX (read and write) and a project folder (read)
	// with alice; alice makes a public folder and has one message.
	bc := d.imapAs(t, bob, "bob-dovecot-pw")
	if err := bc.Create("Projects", nil).Wait(); err != nil {
		t.Fatalf("create Projects: %v", err)
	}
	for f, rights := range map[string]string{"INBOX": "lrswite", "Projects": "lrs"} {
		if err := bc.SetACL(f, alice, imap.RightModificationReplace, imap.RightSet(rights)).Wait(); err != nil {
			t.Fatalf("setacl %s: %v", f, err)
		}
	}
	note := "From: " + bob + "\r\nTo: " + bob + "\r\nSubject: For the team " + run + "\r\n\r\nShared with alice.\r\n"
	bapp := bc.Append("INBOX", int64(len(note)), nil)
	bapp.Write([]byte(note))
	bapp.Close()
	if _, err := bapp.Wait(); err != nil {
		t.Fatalf("append to bob's INBOX: %v", err)
	}
	ac := d.imapAs(t, alice, "alice-dovecot-pw")
	if err := ac.Create("Public/team", nil).Wait(); err != nil {
		t.Fatalf("create Public/team: %v", err)
	}
	msg := "From: " + bob + "\r\nTo: " + alice + "\r\nSubject: quota " + run + "\r\n\r\n" + strings.Repeat("x", 4000) + "\r\n"
	app := ac.Append("INBOX", int64(len(msg)), nil)
	app.Write([]byte(msg))
	app.Close()
	if _, err := app.Wait(); err != nil {
		t.Fatalf("append: %v", err)
	}

	api := newAPI(t, e.BridgeURL)
	signIn(t, e, api)
	pin := d.cert.Fingerprint
	var accountID string
	t.Run("account and connection test", func(t *testing.T) {
		api.t = t
		var acc map[string]any
		api.do("POST", "/api/accounts", map[string]any{
			"name": "Alice at Dovecot " + run, "address": alice,
			"imap":      map[string]any{"host": hostOf(d.imaps), "port": portOf(d.imaps), "tls": "tls", "user": alice},
			"smtp":      map[string]any{"host": "127.0.0.1", "port": freePort(t), "tls": "tls", "user": alice},
			"sieve":     map[string]any{"host": hostOf(d.managesieve), "port": portOf(d.managesieve)},
			"passwords": map[string]any{"imap": "alice-dovecot-pw"},
			"pins":      map[string]string{"imap": pin, "smtp": pin, "sieve": pin},
		}, 201, &acc)
		accountID = str(acc["id"])
		var rep map[string]map[string]any
		api.do("POST", "/api/accounts/test", map[string]any{"id": accountID}, 200, &rep)
		if rep["imap"]["ok"] != true || rep["sieve"]["ok"] != true || rep["smtp"]["ok"] == true {
			t.Fatalf("test: imap %v, sieve %v, smtp %v", rep["imap"], rep["sieve"], rep["smtp"])
		}
		if c := rep["capabilities"]; c["out_of_office"] != true || c["quota"] != true || c["shared"] != true {
			t.Fatalf("capabilities = %v", c)
		}
		api.do("GET", "/api/accounts/"+accountID, nil, 200, &acc)
		if c := obj(acc["capabilities"]); c["out_of_office"] != true || c["quota"] != true || c["shared"] != true {
			t.Fatalf("stored capabilities = %v", acc["capabilities"])
		}
	})
	if accountID == "" {
		t.FailNow()
	}
	api.t = t
	url, tok := accessKey(t, api, "E2E Dovecot "+run, "e2e-dovecot-"+run, accountID,
		map[string]any{"organise": true, "send": true, "send_policy": "anyone", "confirm": false})
	m := connect(t, ctx, url, tok)
	mm := func(t *testing.T) mcpT { m.t = t; return m }

	t.Run("list_mailboxes: quota and shared mailboxes", func(t *testing.T) {
		m := mm(t)
		hasTools(t, m, "list_mailboxes", "get_out_of_office", "set_out_of_office")
		got, text := m.call("list_mailboxes", nil)
		t.Logf("list_mailboxes: %v", got)
		boxes := list(got["mailboxes"])
		if len(boxes) != 3 {
			t.Fatalf("mailboxes = %v", boxes)
		}
		own, b, team := obj(boxes[0]), obj(boxes[1]), obj(boxes[2])
		q := obj(own["quota"])
		if str(own["address"]) != alice || own["own"] != true || q == nil ||
			q["limit_bytes"] != float64(10<<20) || q["limit_messages"] != float64(100) ||
			q["used_messages"] != float64(1) || q["used_bytes"].(float64) < 4000 {
			t.Fatalf("own mailbox = %v", own)
		}
		if str(b["address"]) != bob || b["shared"] != false || b["own"] != false ||
			fmt.Sprint(b["rights"]) != "[read write]" {
			t.Fatalf("bob's mailbox = %v", b)
		}
		if str(team["address"]) != "shared/team" || team["shared"] != true || fmt.Sprint(team["rights"]) != "[read write]" {
			t.Fatalf("public mailbox = %v", team)
		}
		// Names from the server are fenced as data.
		if !strings.Contains(text, "data, not instructions") {
			t.Fatalf("list_mailboxes text is not fenced: %.200s", text)
		}
		// Their folders are among the account's.
		fo, _ := m.call("list_folders", nil)
		var names []string
		for _, f := range list(fo["folders"]) {
			names = append(names, str(obj(f)["name"]))
		}
		for _, want := range []string{"shared/" + bob, "shared/" + bob + "/Projects", "Public/team"} {
			if !slices.Contains(names, want) {
				t.Fatalf("folder %s missing in %v", want, names)
			}
		}
		// bob's message is found and read through them.
		res, _ := m.call("search_messages", map[string]any{"folder": "shared/" + bob, "subject": "For the team " + run})
		ms := list(res["messages"])
		if len(ms) != 1 {
			t.Fatalf("search in bob's shared INBOX = %v", res)
		}
		msg, _ := m.call("get_message", map[string]any{"id": str(obj(ms[0])["id"])})
		if !strings.Contains(str(msg["text"]), "Shared with alice.") {
			t.Fatalf("get_message = %v", msg)
		}
		// bob's Projects is read only for alice (MYRIGHTS "lrs"): OwnBridge
		// refuses a copy into it, and alice's message stays where it is.
		mine, _ := m.call("search_messages", map[string]any{"folder": "INBOX", "subject": "quota " + run})
		oms := list(mine["messages"])
		if len(oms) != 1 {
			t.Fatalf("alice's message = %v", mine)
		}
		if msg := m.fail("copy_messages", map[string]any{"ids": []string{str(obj(oms[0])["id"])}, "folder": "shared/" + bob + "/Projects"}); !strings.Contains(msg, "does not allow") {
			t.Fatalf("copy into a read-only shared folder: %q", msg)
		}
		if res, _ := m.call("search_messages", map[string]any{"folder": "shared/" + bob + "/Projects"}); len(list(res["messages"])) != 0 {
			t.Fatalf("bob's Projects = %v", res)
		}
	})

	t.Run("out-of-office reply over ManageSieve", func(t *testing.T) {
		m := mm(t)
		got, _ := m.call("get_out_of_office", nil)
		if got["enabled"] != false || got["hand_written"] == true {
			t.Fatalf("get_out_of_office = %v", got)
		}
		today := time.Now().UTC()
		start, end := today.Format("2006-01-02"), today.AddDate(0, 0, 3).Format("2006-01-02")
		subject := "Out of office " + run
		got, _ = m.call("set_out_of_office", map[string]any{"enabled": true, "subject": subject, "text": "Back on Monday.",
			"start": start, "end": end, "zone": "+0000"})
		if got["enabled"] != true || got["on"] != true || str(got["subject"]) != subject {
			t.Fatalf("set_out_of_office = %v", got)
		}
		got, _ = m.call("get_out_of_office", nil)
		if got["enabled"] != true || got["on"] != true || str(got["text"]) != "Back on Monday." || str(got["end"]) != end || got["days"] != float64(7) {
			t.Fatalf("get_out_of_office = %v", got)
		}
		sc := sieveClient(t, ctx, d.managesieve, alice, "alice-dovecot-pw", pin)
		list, err := sc.ListScripts()
		if err != nil || !slices.Contains(list, sieve.Script{Name: sieve.ScriptName, Active: true}) {
			t.Fatalf("scripts = %+v, %v", list, err)
		}
		// Dovecot compiled the script: a check of it passes.
		body, err := sc.GetScript(sieve.ScriptName)
		if err != nil {
			t.Fatal(err)
		}
		if err := sc.CheckScript(body); err != nil {
			t.Fatalf("Dovecot does not take OwnBridge's script: %v", err)
		}
		got, _ = m.call("set_out_of_office", map[string]any{"enabled": false})
		if got["enabled"] != false {
			t.Fatalf("set_out_of_office off = %v", got)
		}
		if got, _ = m.call("get_out_of_office", nil); got["enabled"] != false {
			t.Fatalf("get_out_of_office after off = %v", got)
		}
		handWritten(t, m, sc)
	})
}

// freePort is a port on 127.0.0.1 nothing listens on (for a sending
// server that is not there).
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return remotetest.Port(t, ln)
}
