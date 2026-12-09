//go:build e2e

package imap

// Shared mailboxes, ACL and quota against a real Dovecot in Docker
// (dovecot/dovecot:2.4.5 with testdata/dovecot/dovecot.conf). Run with
//
//	go test -tags e2e -run Dovecot ./internal/remote/imap/
//
// The test starts its own container (ownbridge-imap-shared-e2e-<pid>) and
// removes it with its anonymous volume afterwards; it is skipped when
// Docker is not available.

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const dovecotImage = "dovecot/dovecot:2.4.5"

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// startDovecot runs the container and returns its IMAPS port on
// 127.0.0.1 and the certificate it uses.
func startDovecot(t *testing.T) (int, remotetest.Cert) {
	t.Helper()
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
		"users":   []byte("alice@example.test:{PLAIN}alice-pw::::::\nbob@example.test:{PLAIN}bob-pw::::::\n"),
	}
	for name, data := range files {
		// Readable by the container's vmail user (test-only key).
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	name := fmt.Sprintf("ownbridge-imap-shared-e2e-%d", os.Getpid())
	exec.Command("docker", "rm", "-f", "-v", name).Run()
	docker(t, "create", "--name", name, "-p", "127.0.0.1::31993", dovecotImage)
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "-v", name).Run() })
	docker(t, "cp", "testdata/dovecot/dovecot.conf", name+":/etc/dovecot/dovecot.conf")
	docker(t, "cp", filepath.Join(dir, "users"), name+":/etc/dovecot/users")
	docker(t, "cp", filepath.Join(dir, "tls.crt"), name+":/etc/dovecot/ssl/tls.crt")
	docker(t, "cp", filepath.Join(dir, "tls.key"), name+":/etc/dovecot/ssl/tls.key")
	docker(t, "start", name)
	hostPort := docker(t, "port", name, "31993/tcp")
	_, p, _ := strings.Cut(strings.Split(hostPort, "\n")[0], "127.0.0.1:")
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatalf("port %q", hostPort)
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", name).CombinedOutput()
			t.Logf("dovecot log:\n%s", out)
		}
	})
	return port, cert
}

func dovecotConnect(t *testing.T, port int, cert remotetest.Cert, user, pass string) *Conn {
	t.Helper()
	creds := remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: port, TLS: remote.TLSImplicit, Username: user},
		Password: pass,
		Pin:      cert.Fingerprint,
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := dialer().Connect(context.Background(), creds)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatalf("connect %s: %v", user, err)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func TestDovecotSharedAndQuota(t *testing.T) {
	port, cert := startDovecot(t)
	ctx := context.Background()

	// bob shares folders with alice.
	bob := dovecotConnect(t, port, cert, "bob@example.test", "bob-pw")
	bc := bob.Client()
	for _, f := range []string{"Projects", "Projects/2024"} {
		bob.AllowControl()
		if err := bc.Create(f, nil).Wait(); err != nil {
			t.Fatalf("create %s: %v", f, err)
		}
	}
	for f, rights := range map[string]string{"INBOX": "lrswite", "Sent": "lr", "Projects/2024": "lrs"} {
		bob.AllowControl()
		if err := bc.SetACL(f, "alice@example.test", goimap.RightModificationReplace, goimap.RightSet(rights)).Wait(); err != nil {
			t.Fatalf("setacl %s: %v", f, err)
		}
	}

	alice := dovecotConnect(t, port, cert, "alice@example.test", "alice-pw")
	ac := alice.Client()
	feat := Caps(alice)
	if !feat.ACL || !feat.Namespace || !feat.Quota || !feat.Move || !feat.UIDPlus || !feat.SpecialUse {
		t.Fatalf("features = %+v (caps %v)", feat, alice.Caps())
	}
	t.Logf("features = %+v", feat)

	// A public folder, and a message for the quota.
	alice.AllowControl()
	if err := ac.Create("Public/team", nil).Wait(); err != nil {
		t.Fatalf("create Public/team: %v", err)
	}
	msg := "From: alice@example.test\r\nTo: alice@example.test\r\nSubject: quota\r\n\r\n" + strings.Repeat("x", 4000) + "\r\n"
	alice.AllowControl()
	app := ac.Append("INBOX", int64(len(msg)), nil)
	app.Write([]byte(msg))
	app.Close()
	if _, err := app.Wait(); err != nil {
		t.Fatalf("append: %v", err)
	}

	ns, err := Namespaces(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("namespaces = %+v", ns)
	if !ns.FromServer || len(ns.Personal) != 1 || ns.Personal[0] != (NamespaceDescriptor{"", '/'}) ||
		len(ns.Other) != 1 || ns.Other[0].Prefix != "shared/" || len(ns.Shared) != 1 || ns.Shared[0].Prefix != "Public/" {
		t.Fatalf("namespaces = %+v", ns)
	}

	got, err := SharedMailboxes(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	for _, mb := range got.Mailboxes {
		t.Logf("mailbox %s (%s, %s) rights %q", mb.Key, mb.Kind, mb.Owner, mb.Rights.Letters)
		for _, f := range mb.Folders {
			t.Logf("  %s = %s rights %q access %v", f.Name, f.Server, f.Rights.Letters, f.Rights.Access())
		}
	}
	if !got.OK || !got.ACL || got.Truncated || len(got.Mailboxes) != 2 {
		t.Fatalf("shared = %+v", got)
	}
	b, team := got.Mailboxes[0], got.Mailboxes[1]
	if b.Key != "bob@example.test" || b.Kind != SharedKindUser || !slices.Equal(folderNames(b), []string{"INBOX", "Projects/2024", "Sent"}) {
		t.Fatalf("bob = %+v", b)
	}
	byName := map[string]SharedFolder{}
	for _, f := range b.Folders {
		byName[f.Name] = f
	}
	// Dovecot 2.4 lists bob's INBOX as the user's root folder.
	if f := byName["INBOX"]; f.Server != "shared/bob@example.test" || !f.Rights.CanWrite() || f.Rights.Letters != "lrswite" {
		t.Fatalf("bob INBOX = %+v", f)
	}
	if f := byName["Sent"]; !slices.Equal(f.Rights.Access(), []string{"read"}) || f.Rights.Seen {
		t.Fatalf("bob Sent = %+v", f)
	}
	if f := byName["Projects/2024"]; f.Rights.Letters != "lrs" {
		t.Fatalf("bob Projects/2024 = %+v", f)
	}
	if team.Key != "shared/team" || team.Kind != SharedKindPublic || len(team.Folders) != 1 ||
		team.Folders[0].Name != "INBOX" || team.Folders[0].Server != "Public/team" || !team.Folders[0].Rights.CanWrite() {
		t.Fatalf("team = %+v", team)
	}

	// bob sees nothing shared with him (alice shared nothing; Public has
	// no rights for him).
	bobShared, err := SharedMailboxes(ctx, bob)
	if err != nil || !bobShared.OK || len(bobShared.Mailboxes) != 0 {
		t.Fatalf("bob's shared = %+v, %v", bobShared, err)
	}

	q, err := Quota(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("quota = %+v", q)
	if !q.Known || q.LimitBytes != 10<<20 || q.LimitMessages != 100 || q.UsedMessages != 1 || q.UsedBytes < 4000 {
		t.Fatalf("quota = %+v", q)
	}

	// The connection still works for the folder list.
	if _, _, err := Roles(ctx, alice); err != nil {
		t.Fatal(err)
	}
}
