//go:build e2e

package jmap

// End-to-end tests against a real JMAP server: Stalwart in Docker
// (scripts/stalwart-test.sh prints the environment) or OwnMail behind a
// TLS proxy.
//
//	eval "$(scripts/stalwart-test.sh start)"
//	go test -tags e2e -run TestE2E -v ./internal/remote/jmap/
//	scripts/stalwart-test.sh stop
//
// Environment:
//
//	JMAP_E2E_URL         what a person would enter (https URL, host or address)
//	JMAP_E2E_CONNECT     host:port every connection goes to instead (a
//	                     container's published port); optional
//	JMAP_E2E_PLAIN       http://host:port of a server without TLS (OwnMail):
//	                     the test puts a TLS proxy in front of it; optional
//	JMAP_E2E_ALICE_USER, JMAP_E2E_ALICE_PASS, JMAP_E2E_BOB_USER, JMAP_E2E_BOB_PASS
//	JMAP_E2E_ALICE_TOKEN an API token of alice for bearer sign-in; optional

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

type e2eEnv struct {
	url                   string
	guard                 netguard.Policy
	alice, bob, alicePass string
	bobPass, aliceToken   string
}

// redirectDialer sends every connection to one address (the container's
// published port), whatever the URL names.
type redirectDialer struct{ to string }

func (d redirectDialer) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	var nd net.Dialer
	return nd.DialContext(ctx, network, d.to)
}

// loopback resolves every name to 127.0.0.1.
type loopback struct{}

func (loopback) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
}

func loadE2E(t *testing.T) e2eEnv {
	t.Helper()
	e := e2eEnv{
		url:        os.Getenv("JMAP_E2E_URL"),
		alice:      os.Getenv("JMAP_E2E_ALICE_USER"),
		alicePass:  os.Getenv("JMAP_E2E_ALICE_PASS"),
		bob:        os.Getenv("JMAP_E2E_BOB_USER"),
		bobPass:    os.Getenv("JMAP_E2E_BOB_PASS"),
		aliceToken: os.Getenv("JMAP_E2E_ALICE_TOKEN"),
		guard:      netguard.Policy{AllowPrivate: true},
	}
	if e.url == "" || e.alice == "" || e.alicePass == "" || e.bob == "" || e.bobPass == "" {
		t.Skip("JMAP_E2E_URL and the users are not set (see scripts/stalwart-test.sh)")
	}
	connect := os.Getenv("JMAP_E2E_CONNECT")
	if plain := os.Getenv("JMAP_E2E_PLAIN"); plain != "" {
		target, err := url.Parse(plain)
		if err != nil {
			t.Fatal(err)
		}
		rp := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
			r.Out.Header.Set("X-Forwarded-Proto", "https")
		}}
		srv := httptest.NewUnstartedServer(rp)
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		t.Cleanup(srv.Close)
		connect = strings.TrimPrefix(srv.URL, "https://")
	}
	if connect != "" {
		e.guard.Dialer = redirectDialer{to: connect}
		e.guard.Resolver = loopback{}
	}
	return e
}

func (e e2eEnv) creds(user, pass, pin string) Creds {
	return Creds{URL: e.url, Username: user, Secret: pass, Pin: pin}
}

func TestE2E(t *testing.T) {
	e := loadE2E(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rb := make([]byte, 4)
	rand.Read(rb)
	run := hex.EncodeToString(rb)

	var pin string
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	step("test and pin", func(t *testing.T) {
		r, _ := Check(ctx, e.guard, e.creds(e.alice, e.alicePass, ""))
		if r.OK {
			t.Log("the certificate is trusted; no pin needed")
			return
		}
		if r.Code != remote.CodeCertUntrusted || r.Cert == nil {
			t.Fatalf("first test = %+v", r)
		}
		pin = r.Cert.Fingerprint
		r, f := Check(ctx, e.guard, e.creds(e.alice, e.alicePass, pin))
		if !r.OK || r.Folders == 0 || !f.Mail {
			t.Fatalf("pinned test = %+v %+v", r, f)
		}
		t.Logf("test: %d mailboxes, features %+v", r.Folders, f)
		r = Test(ctx, e.guard, e.creds(e.alice, "wrong-"+e.alicePass, pin))
		if r.Code != remote.CodeAuth || strings.Contains(r.Detail, e.alicePass) {
			t.Fatalf("wrong password = %+v", r)
		}
		r = Test(ctx, e.guard, e.creds(e.alice, e.alicePass, strings.Repeat("ab", 32)))
		if r.Code != remote.CodeCertPinMismatch {
			t.Fatalf("other pin = %+v", r)
		}
		if e.aliceToken != "" {
			c := Creds{URL: e.url, Auth: AuthBearer, Secret: e.aliceToken, Pin: pin}
			if r := Test(ctx, e.guard, c); !r.OK {
				t.Fatalf("bearer = %+v", r)
			}
			c.Secret = e.aliceToken + "x"
			if r := Test(ctx, e.guard, c); r.Code != remote.CodeAuth {
				t.Fatalf("wrong bearer = %+v", r)
			}
		}
	})

	alice, err := Connect(ctx, e.guard, e.creds(e.alice, e.alicePass, pin))
	if err != nil {
		t.Fatal(err)
	}
	bob, err := Connect(ctx, e.guard, e.creds(e.bob, e.bobPass, pin))
	if err != nil {
		t.Fatal(err)
	}
	aAcct, bAcct := alice.Session().MailAccount(), bob.Session().MailAccount()
	t.Logf("session %s, core %+v", alice.Session().URL(), alice.Session().Core)

	var aBoxes []Mailbox
	var aInbox string
	step("mailboxes", func(t *testing.T) {
		aBoxes, err = alice.Mailboxes(ctx, aAcct)
		if err != nil {
			t.Fatal(err)
		}
		for _, role := range []string{"inbox", "drafts", "sent", "trash"} {
			if MailboxByRole(aBoxes, role) == "" {
				t.Errorf("no %s mailbox in %+v", role, aBoxes)
			}
		}
		aInbox = MailboxByRole(aBoxes, "inbox")
	})

	var boxID string
	step("mailbox create rename", func(t *testing.T) {
		boxID, err = alice.CreateMailbox(ctx, aAcct, "ob-e2e-"+run, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := alice.RenameMailbox(ctx, aAcct, boxID, "ob-e2e-renamed-"+run, false, ""); err != nil {
			t.Fatal(err)
		}
		boxes, err := alice.Mailboxes(ctx, aAcct)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(boxes, func(b Mailbox) bool { return b.ID == boxID && b.Name == "ob-e2e-renamed-"+run }) {
			t.Fatalf("renamed mailbox missing in %+v", boxes)
		}
		if _, err := alice.CreateMailbox(ctx, aAcct, "ob-e2e-renamed-"+run, ""); err == nil {
			t.Log("server allowed a second mailbox with the same name")
		} else {
			t.Logf("duplicate name refused: %v", err)
		}
	})

	subject := "OwnBridge JMAP e2e " + run
	var emailID string
	step("import query get", func(t *testing.T) {
		raw := "From: Carol <carol@example.net>\r\nTo: " + e.alice + "\r\nSubject: " + subject +
			"\r\nDate: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\nMessage-ID: <" + run + "@example.net>\r\n" +
			"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello Alice, the code is " + run + ".\r\n"
		im, err := alice.ImportRawEmail(ctx, aAcct, []byte(raw), []string{aInbox}, nil)
		if err != nil {
			t.Fatal(err)
		}
		emailID = im.ID
		var qr *QueryResult
		var list []Email
		for range 20 { // the search index may lag behind
			qr, list, err = alice.QueryAndGetEmails(ctx, aAcct, EmailQuery{
				Filter: EmailFilter{InMailbox: aInbox, Subject: run}, Limit: 10, CalculateTotal: true,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(list) > 0 {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if len(list) != 1 || list[0].ID != emailID || list[0].Subject != subject {
			t.Fatalf("query = %+v %+v", qr, list)
		}
		full, notFound, err := alice.GetEmails(ctx, aAcct, EmailGet{
			IDs: []string{emailID, "nonexistent-id"}, Properties: EmailFullProperties,
			FetchTextBodyValues: true, MaxBodyValueBytes: 1000,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(full) != 1 || len(notFound) != 1 {
			t.Fatalf("get = %+v, notFound %v", full, notFound)
		}
		m := full[0]
		if len(m.TextBody) == 0 || !strings.Contains(m.BodyValues[m.TextBody[0].PartID].Value, run) ||
			!strings.Contains(m.Preview, run) || m.From[0].Email != "carol@example.net" || m.Keywords[KeywordSeen] {
			t.Fatalf("email = %+v", m)
		}
		for _, f := range []string{"text", "from", "to", "before/after"} {
			var flt EmailFilter
			switch f {
			case "text":
				flt.Text = run
			case "from":
				flt.From = "carol@example.net"
			case "to":
				flt.To = e.alice
			case "before/after":
				a, b := UTCDate(time.Now().Add(-time.Hour)), UTCDate(time.Now().Add(time.Hour))
				flt.After, flt.Before = &a, &b
			}
			flt.InMailbox = aInbox
			found := false
			for range 20 {
				qr, err := alice.QueryEmails(ctx, aAcct, EmailQuery{Filter: flt, Limit: 50})
				if err != nil {
					t.Fatalf("%s: %v", f, err)
				}
				if found = slices.Contains(qr.IDs, emailID); found {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if !found {
				t.Errorf("filter %s did not find the message", f)
			}
		}
		raw2, err := alice.Download(ctx, aAcct, m.BlobID, "message.eml", "message/rfc822", 1<<20)
		if err != nil || !strings.Contains(string(raw2), subject) {
			t.Fatalf("download = %q, %v", raw2, err)
		}
		threads, err := alice.GetThreads(ctx, aAcct, []string{m.ThreadID})
		if err != nil || len(threads) != 1 || !slices.Contains(threads[0].EmailIDs, emailID) {
			t.Fatalf("threads = %+v, %v", threads, err)
		}
	})

	step("keywords move destroy", func(t *testing.T) {
		r, err := alice.SetKeyword(ctx, aAcct, []string{emailID}, KeywordFlagged, true)
		if err != nil || r.Err() != nil {
			t.Fatalf("flag: %v %v", err, r.Err())
		}
		if r, err = alice.SetKeyword(ctx, aAcct, []string{emailID}, KeywordSeen, true); err != nil || r.Err() != nil {
			t.Fatalf("seen: %v %v", err, r.Err())
		}
		qr, err := alice.QueryEmails(ctx, aAcct, EmailQuery{Filter: EmailFilter{InMailbox: aInbox, HasKeyword: KeywordFlagged}})
		if err != nil || !slices.Contains(qr.IDs, emailID) {
			t.Fatalf("flagged query = %+v, %v", qr, err)
		}
		if r, err = alice.MoveEmails(ctx, aAcct, []string{emailID}, boxID); err != nil || r.Err() != nil {
			t.Fatalf("move: %v %v", err, r.Err())
		}
		got, _, err := alice.GetEmails(ctx, aAcct, EmailGet{IDs: []string{emailID}})
		if err != nil || len(got) != 1 || !got[0].MailboxIDs[boxID] || got[0].MailboxIDs[aInbox] ||
			!got[0].Keywords[KeywordSeen] || !got[0].Keywords[KeywordFlagged] {
			t.Fatalf("after move = %+v, %v", got, err)
		}
		// A mailbox with a message is not removed without removeEmails.
		if err := alice.DestroyMailbox(ctx, aAcct, boxID, false); !IsType(err, SetMailboxHasEmail) {
			t.Fatalf("destroy non-empty mailbox = %v", err)
		}
		if r, err = alice.DestroyEmails(ctx, aAcct, []string{emailID}); err != nil || r.Err() != nil || !slices.Contains(r.Destroyed, emailID) {
			t.Fatalf("destroy: %+v %v", r, err)
		}
		_, nf, err := alice.GetEmails(ctx, aAcct, EmailGet{IDs: []string{emailID}})
		if err != nil || len(nf) != 1 {
			t.Fatalf("after destroy notFound = %v, %v", nf, err)
		}
		if err := alice.DestroyMailbox(ctx, aAcct, boxID, true); err != nil {
			t.Fatal(err)
		}
	})

	step("split calls", func(t *testing.T) {
		n := alice.Session().Core.MaxCallsInRequest + 3
		var calls []Invocation
		for i := range n {
			calls = append(calls, Invocation{Name: "Mailbox/get", Args: map[string]any{"accountId": aAcct, "ids": nil, "properties": []string{"id"}}, ID: fmt.Sprintf("m%d", i)})
		}
		resp, err := alice.Do(ctx, []string{CapMail}, calls...)
		if err != nil || len(resp) != n {
			t.Fatalf("%d calls: %d answers, %v", n, len(resp), err)
		}
	})

	step("submission", func(t *testing.T) {
		ids, err := bob.Identities(ctx, bAcct)
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) == 0 {
			// Stalwart starts without identities; make one as a mail
			// program would.
			resp, err := bob.Do(ctx, []string{CapMail, CapSubmission}, Invocation{Name: "Identity/set", Args: map[string]any{
				"accountId": bAcct, "create": map[string]any{"i": map[string]any{"name": "Bob", "email": e.bob}},
			}, ID: "0"})
			if err != nil {
				t.Fatal(err)
			}
			m, _ := resp.Get("0", "Identity/set")
			var a setAnswer
			if err := m.Decode(&a); err != nil || len(a.NotCreated) > 0 {
				t.Fatalf("identity: %v %+v", err, a.NotCreated)
			}
			if ids, err = bob.Identities(ctx, bAcct); err != nil || len(ids) == 0 {
				t.Fatalf("identities = %+v, %v", ids, err)
			}
		}
		identity := ids[0]
		for _, id := range ids {
			if strings.EqualFold(id.Email, e.bob) {
				identity = id
			}
		}
		t.Logf("identity %+v", identity)
		boxes, err := bob.Mailboxes(ctx, bAcct)
		if err != nil {
			t.Fatal(err)
		}
		drafts, sent := MailboxByRole(boxes, "drafts"), MailboxByRole(boxes, "sent")
		subj := "Bob to Alice " + run
		raw := "From: Bob <" + identity.Email + ">\r\nTo: Alice <" + e.alice + ">\r\nSubject: " + subj +
			"\r\nDate: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\nMessage-ID: <bob-" + run + "@example.test>\r\n" +
			"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHi Alice.\r\n"
		draft, err := bob.ImportRawEmail(ctx, bAcct, []byte(raw), []string{drafts}, []string{KeywordDraft, KeywordSeen})
		if err != nil {
			t.Fatal(err)
		}
		_, err = bob.Submit(ctx, bAcct, Submission{
			IdentityID: identity.ID, EmailID: draft.ID, SentMailboxID: sent,
			Envelope: &Envelope{MailFrom: Address{Email: identity.Email}, RcptTo: []Address{{Email: e.alice}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := bob.GetEmails(ctx, bAcct, EmailGet{IDs: []string{draft.ID}})
		if err != nil || len(got) != 1 || !got[0].MailboxIDs[sent] || got[0].MailboxIDs[drafts] || got[0].Keywords[KeywordDraft] {
			t.Fatalf("sent copy = %+v, %v", got, err)
		}
		var arrived []Email
		for range 60 {
			_, arrived, err = alice.QueryAndGetEmails(ctx, aAcct, EmailQuery{Filter: EmailFilter{Subject: "Bob to Alice " + run}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(arrived) > 0 {
				break
			}
			time.Sleep(time.Second)
		}
		if len(arrived) == 0 {
			t.Fatal("the message did not arrive at alice")
		}
		t.Logf("arrived in %v", arrived[0].MailboxIDs)
		alice.DestroyEmails(ctx, aAcct, []string{arrived[0].ID})
		bob.DestroyEmails(ctx, bAcct, []string{draft.ID})
	})

	step("vacation", func(t *testing.T) {
		from := UTCDate(time.Now().Truncate(24 * time.Hour).UTC())
		to := UTCDate(time.Now().Add(72 * time.Hour).Truncate(24 * time.Hour).UTC())
		v := VacationResponse{IsEnabled: true, FromDate: &from, ToDate: &to, Subject: "Away " + run, TextBody: "Back on Monday."}
		if err := alice.SetVacation(ctx, aAcct, v); err != nil {
			t.Fatal(err)
		}
		got, err := alice.Vacation(ctx, aAcct)
		if err != nil {
			t.Fatal(err)
		}
		if !got.IsEnabled || got.Subject != v.Subject || got.TextBody != v.TextBody || got.FromDate == nil || got.ToDate == nil {
			t.Fatalf("vacation = %+v", got)
		}
		if err := alice.SetVacation(ctx, aAcct, VacationResponse{}); err != nil {
			t.Fatal(err)
		}
		if got, err = alice.Vacation(ctx, aAcct); err != nil || got.IsEnabled {
			t.Fatalf("vacation off = %+v, %v", got, err)
		}
	})

	step("quota", func(t *testing.T) {
		q, err := alice.Quotas(ctx, aAcct)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("quotas %+v (announced: %v)", q, alice.Session().Has(CapQuota))
		if os.Getenv("JMAP_E2E_EXPECT_QUOTA") == "1" &&
			!slices.ContainsFunc(q, func(q Quota) bool { return q.ResourceType == "octets" && q.HardLimit > 0 }) {
			t.Fatal("alice's disk quota is missing")
		}
	})
}
