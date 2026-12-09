package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser  = "ann@example.org"
	testPass  = "s3cret-Pässword"
	testToken = "tok-0123456789abcdef"
)

// fake is a JMAP server over TLS with a self-signed certificate.
type fake struct {
	*httptest.Server
	cert remotetest.Cert

	mu       sync.Mutex
	core     map[string]any
	state    string
	session  func(base string) map[string]any // replaces the session when set
	handle   func(name string, args map[string]any) (string, any)
	posts    int           // API requests
	requests []fakeRequest // every API request
	uploads  [][]byte      // upload bodies
	blobs    map[string]string
	override http.HandlerFunc // answers every request when set
}

func (f *fake) setOverride(h http.HandlerFunc) {
	f.mu.Lock()
	f.override = h
	f.mu.Unlock()
}

type fakeRequest struct {
	Using       []string          `json:"using"`
	MethodCalls [][3]any          `json:"methodCalls"`
	CreatedIDs  map[string]string `json:"createdIds"`
}

func startFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{
		cert:  remotetest.SelfSigned(t),
		core:  map[string]any{"maxSizeUpload": 1 << 20, "maxSizeRequest": 1 << 20, "maxCallsInRequest": 16, "maxObjectsInGet": 500, "maxObjectsInSet": 500, "maxConcurrentRequests": 4, "maxConcurrentUpload": 4, "collationAlgorithms": []string{}},
		state: "s1",
		blobs: map[string]string{"B1": "raw message"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/jmap", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/jmap/session", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/jmap/session", func(w http.ResponseWriter, r *http.Request) {
		base := "https://" + r.Host
		f.mu.Lock()
		defer f.mu.Unlock()
		s := map[string]any{
			"capabilities": map[string]any{
				CapCore: f.core, CapMail: map[string]any{}, CapSubmission: map[string]any{},
				CapVacationResponse: map[string]any{}, CapQuota: map[string]any{},
			},
			"accounts": map[string]any{"A": map[string]any{"name": testUser, "isPersonal": true,
				"accountCapabilities": map[string]any{CapMail: map[string]any{}, CapSubmission: map[string]any{}, CapVacationResponse: map[string]any{}}}},
			"primaryAccounts": map[string]any{CapMail: "A", CapSubmission: "A", CapVacationResponse: "A", CapQuota: "A", "urn:other": "missing"},
			"username":        testUser,
			"apiUrl":          base + "/api/",
			"downloadUrl":     base + "/download/{accountId}/{blobId}/{name}?type={type}",
			"uploadUrl":       "/upload/{accountId}/",
			"eventSourceUrl":  "https://elsewhere.example/events",
			"state":           f.state,
		}
		if f.session != nil {
			s = f.session(base)
		}
		json.NewEncoder(w).Encode(s)
	})
	mux.HandleFunc("/api/", f.api)
	mux.HandleFunc("/upload/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.uploads = append(f.uploads, b)
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"accountId": "A", "blobId": "U1", "type": r.Header.Get("Content-Type"), "size": len(b)})
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		f.mu.Lock()
		b, ok := f.blobs[parts[3]]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, b)
	})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		o := f.override
		f.mu.Unlock()
		if o != nil {
			o(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		u, p, ok := r.BasicAuth()
		if !(ok && u == testUser && p == testPass) && auth != "Bearer "+testToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
	f.Server = httptest.NewUnstartedServer(h)
	f.TLS = f.cert.ServerTLS()
	f.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.StartTLS()
	t.Cleanup(f.Close)
	return f
}

// api answers method calls: f.handle first, then a small mail store.
func (f *fake) api(w http.ResponseWriter, r *http.Request) {
	var req fakeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]any{"type": requestErrorPrefix + "notJSON", "status": 400})
		return
	}
	f.mu.Lock()
	f.posts++
	f.requests = append(f.requests, req)
	handle, state := f.handle, f.state
	f.mu.Unlock()
	var out [][3]any
	results := map[string]any{}
	created := map[string]string{}
	for k, v := range req.CreatedIDs {
		created[k] = v
	}
	for _, call := range req.MethodCalls {
		name, _ := call[0].(string)
		args, _ := call[1].(map[string]any)
		id, _ := call[2].(string)
		// Resolve back-references of the form {"resultOf", "path": "/ids"}.
		for k, v := range args {
			if !strings.HasPrefix(k, "#") {
				continue
			}
			ref := v.(map[string]any)
			res, ok := results[ref["resultOf"].(string)].(map[string]any)
			if !ok {
				out = append(out, [3]any{"error", map[string]any{"type": "invalidResultReference"}, id})
				continue
			}
			var v any // as the JSON of a request would have it
			b, _ := json.Marshal(res[strings.TrimPrefix(ref["path"].(string), "/")])
			json.Unmarshal(b, &v)
			args[k[1:]] = v
			delete(args, k)
		}
		rname, resp := "", any(nil)
		if handle != nil {
			rname, resp = handle(name, args)
		}
		if rname == "" {
			rname, resp = name, f.builtin(name, args, created)
		}
		results[id] = resp
		out = append(out, [3]any{rname, resp, id})
	}
	json.NewEncoder(w).Encode(map[string]any{"methodResponses": out, "sessionState": state, "createdIds": created})
}

func (f *fake) builtin(name string, args map[string]any, created map[string]string) any {
	switch name {
	case "Mailbox/get":
		return map[string]any{"accountId": "A", "state": "m1", "notFound": []string{}, "list": []any{
			map[string]any{"id": "M1", "name": "Inbox", "role": "inbox", "parentId": nil},
			map[string]any{"id": "M2", "name": "Drafts", "role": "drafts"},
			map[string]any{"id": "M3", "name": "Sent", "role": "sent"},
		}}
	case "Email/query":
		return map[string]any{"accountId": "A", "queryState": "q1", "position": 0, "ids": []string{"E2", "E1"}}
	case "Email/get", "Thread/get", "Identity/get":
		var list []any
		var nf []string
		ids, _ := args["ids"].([]any)
		for _, id := range ids {
			s := id.(string)
			if strings.HasPrefix(s, "missing") {
				nf = append(nf, s)
				continue
			}
			list = append(list, map[string]any{"id": s, "subject": "Subject " + s, "receivedAt": "2026-12-01T10:00:00Z",
				"keywords": map[string]bool{"$seen": true}, "header:List-Id:asText": "list.example", "emailIds": []string{s}})
		}
		if ids == nil && name == "Identity/get" {
			list = append(list, map[string]any{"id": "I1", "email": testUser, "name": "Ann"})
		}
		return map[string]any{"accountId": "A", "state": "e1", "list": list, "notFound": nf}
	case "Email/set", "Mailbox/set", "VacationResponse/set", "EmailSubmission/set":
		res := map[string]any{"accountId": "A", "newState": "n1"}
		if c, ok := args["create"].(map[string]any); ok {
			cr := map[string]any{}
			for k := range c {
				id := "new-" + k
				created[k] = id
				cr[k] = map[string]any{"id": id}
			}
			res["created"] = cr
		}
		if u, ok := args["update"].(map[string]any); ok {
			up := map[string]any{}
			for k := range u {
				up[k] = nil
			}
			res["updated"] = up
		}
		if d, ok := args["destroy"].([]any); ok {
			res["destroyed"] = d
		}
		return res
	case "VacationResponse/get":
		return map[string]any{"accountId": "A", "state": "v1", "list": []any{map[string]any{"id": "singleton", "isEnabled": true, "subject": nil, "textBody": "away", "fromDate": "2026-12-24T00:00:00Z", "toDate": nil}}}
	case "Email/import":
		return map[string]any{"accountId": "A", "created": map[string]any{"i": map[string]any{"id": "E9", "blobId": "U1", "threadId": "T9", "size": 11}}}
	case "Quota/get":
		return map[string]any{"accountId": "A", "state": "q", "list": []any{map[string]any{"id": "Q", "resourceType": "octets", "used": 10, "hardLimit": 100, "scope": "account", "name": "ann", "types": []string{"Mail"}}}}
	}
	return map[string]any{}
}

func (f *fake) creds(pin string) Creds {
	return Creds{URL: f.URL, Username: testUser, Secret: testPass, Pin: pin}
}

func connect(t *testing.T, f *fake) *Client {
	t.Helper()
	c, err := Connect(context.Background(), remotetest.Guard(), f.creds(f.cert.Fingerprint))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSessionDiscovery(t *testing.T) {
	f := startFake(t)
	c := connect(t, f)
	s := c.Session()
	if s.URL() != f.URL+"/jmap/session" || s.APIURL != f.URL+"/api/" || s.UploadURL != f.URL+"/upload/{accountId}/" {
		t.Fatalf("session = %+v", s)
	}
	if s.EventSourceURL != "" {
		t.Fatalf("event source elsewhere kept: %q", s.EventSourceURL)
	}
	if s.MailAccount() != "A" || s.PrimaryAccount("urn:other") != "" || s.Core.MaxCallsInRequest != 16 {
		t.Fatalf("session = %+v", s)
	}
	// The session URL itself works too, and so does a host name.
	if _, err := Connect(context.Background(), remotetest.Guard(), Creds{URL: s.URL(), Username: testUser, Secret: testPass, Pin: f.cert.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	u, err := startURL("ann@Example.ORG.")
	if err != nil || u.String() != "https://example.org/.well-known/jmap" {
		t.Fatalf("startURL = %v, %v", u, err)
	}
	for _, bad := range []string{"http://example.org/", "https://user:pw@example.org/", "not a host", "ftp://x"} {
		if _, err := startURL(bad); err == nil {
			t.Errorf("startURL(%q) accepted", bad)
		}
	}
}

func TestTest(t *testing.T) {
	f := startFake(t)
	g := remotetest.Guard()
	r, feat := Check(context.Background(), g, f.creds(f.cert.Fingerprint))
	if !r.OK || r.Folders != 3 || r.Cert == nil || r.Cert.Fingerprint != f.cert.Fingerprint {
		t.Fatalf("test = %+v", r)
	}
	if !feat.Mail || !feat.Submission || !feat.VacationResponse || !feat.Quota || feat.Sieve {
		t.Fatalf("features = %+v", feat)
	}
	r = Test(context.Background(), g, f.creds(""))
	if r.Code != remote.CodeCertUntrusted || r.Cert == nil || r.Cert.Fingerprint != f.cert.Fingerprint {
		t.Fatalf("untrusted = %+v", r)
	}
	r = Test(context.Background(), g, f.creds(strings.Repeat("1", 64)))
	if r.Code != remote.CodeCertPinMismatch || r.Cert == nil {
		t.Fatalf("mismatch = %+v", r)
	}
	bad := f.creds(f.cert.Fingerprint)
	bad.Secret = "wrong-" + testPass
	r = Test(context.Background(), g, bad)
	if r.Code != remote.CodeAuth || strings.Contains(r.Detail, testPass) || strings.Contains(r.Detail, testUser) {
		t.Fatalf("auth = %+v", r)
	}
	bearer := Creds{URL: f.URL, Auth: AuthBearer, Secret: testToken, Pin: f.cert.Fingerprint}
	if r = Test(context.Background(), g, bearer); !r.OK {
		t.Fatalf("bearer = %+v", r)
	}
	g.RootCAs = f.cert.Pool
	if r = Test(context.Background(), g, f.creds("")); !r.OK || !r.Cert.Trusted {
		t.Fatalf("trusted = %+v", r)
	}
	if r = Test(context.Background(), netguard.Policy{}, f.creds("")); r.Code != remote.CodeBlockedAddress {
		t.Fatalf("blocked = %+v", r)
	}
	if r = Test(context.Background(), g, Creds{URL: strings.Replace(f.URL, "https", "http", 1), Username: testUser, Secret: testPass}); r.OK {
		t.Fatalf("http = %+v", r)
	}
	// No mail for the account.
	f.mu.Lock()
	f.session = func(base string) map[string]any {
		return map[string]any{"capabilities": map[string]any{CapCore: f.core}, "accounts": map[string]any{}, "primaryAccounts": map[string]any{}, "apiUrl": base + "/api/", "state": "x"}
	}
	f.mu.Unlock()
	if r = Test(context.Background(), remotetest.Guard(), f.creds(f.cert.Fingerprint)); r.Code != remote.CodeNotFound {
		t.Fatalf("no mail = %+v", r)
	}
}

func TestCredsValidate(t *testing.T) {
	ok := Creds{URL: "example.org", Username: "u", Secret: "p"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Creds{
		{URL: "example.org", Secret: "p"},
		{URL: "example.org", Username: "u:x", Secret: "p"},
		{URL: "example.org", Username: "u", Secret: "p\r\nX: y"},
		{URL: "example.org", Username: "u", Secret: ""},
		{URL: "example.org", Auth: AuthBearer, Secret: "a b"},
		{URL: "example.org", Auth: "digest", Username: "u", Secret: "p"},
		{URL: "example.org", Username: "u", Secret: "p", Pin: "xyz"},
		{URL: "http://example.org", Username: "u", Secret: "p"},
	} {
		if c.Validate() == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if err := (Creds{URL: "example.org", Auth: AuthBearer, Secret: "t"}).Validate(); err != nil {
		t.Fatal(err)
	}
}

// credentialSink is a second server with the same certificate that
// counts every request carrying credentials.
func credentialSink(t *testing.T, cert remotetest.Cert) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var got atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			got.Add(1)
		}
		json.NewEncoder(w).Encode(map[string]any{"methodResponses": []any{}})
	}))
	s.TLS = cert.ServerTLS()
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s, &got
}

// A session whose API, download or upload URL is on another origin is
// refused: the credentials never go there.
func TestSameOrigin(t *testing.T) {
	for _, field := range []string{"apiUrl", "downloadUrl", "uploadUrl"} {
		t.Run(field, func(t *testing.T) {
			f := startFake(t)
			sink, got := credentialSink(t, f.cert)
			f.mu.Lock()
			f.session = func(base string) map[string]any {
				s := map[string]any{
					"capabilities":    map[string]any{CapCore: f.core, CapMail: map[string]any{}},
					"accounts":        map[string]any{"A": map[string]any{"name": "a"}},
					"primaryAccounts": map[string]any{CapMail: "A"},
					"apiUrl":          base + "/api/",
					"downloadUrl":     base + "/d/{accountId}/{blobId}/{name}?t={type}",
					"uploadUrl":       base + "/u/{accountId}/",
					"state":           "x",
				}
				s[field] = sink.URL + "/x/{accountId}/{blobId}"
				return s
			}
			f.mu.Unlock()
			r := Test(context.Background(), remotetest.Guard(), f.creds(f.cert.Fingerprint))
			if r.OK || r.Code != remote.CodeProtocol || !strings.Contains(r.Detail, "another host") {
				t.Fatalf("test = %+v", r)
			}
			if n := got.Load(); n != 0 {
				t.Fatalf("%d requests with credentials went to the other host", n)
			}
		})
	}
	// Other forms that leave the origin.
	f := startFake(t)
	base, _ := startURL(f.URL + "/jmap/session")
	for _, s := range []string{"http://" + base.Host + "/api/", "//other.example/api/", "https://" + base.Hostname() + ":1/api/", "https://x@" + base.Host + "/"} {
		if _, err := checkSessionURL(base, s, false); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	if u, err := checkSessionURL(base, "/api/", false); err != nil || u != "https://"+base.Host+"/api/" {
		t.Errorf("relative = %q, %v", u, err)
	}
	if _, err := checkSessionURL(base, "https://{host}/x", true); err == nil {
		t.Error("a template naming the host was accepted")
	}
}

// A /.well-known/jmap redirect to another host is not followed.
func TestWellKnownRedirectToOtherHost(t *testing.T) {
	cert := remotetest.SelfSigned(t)
	sink, got := credentialSink(t, cert)
	main := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL+"/jmap/session", http.StatusTemporaryRedirect)
	}))
	main.TLS = cert.ServerTLS()
	main.Config.ErrorLog = log.New(io.Discard, "", 0)
	main.StartTLS()
	t.Cleanup(main.Close)
	r := Test(context.Background(), remotetest.Guard(), Creds{URL: main.URL, Username: testUser, Secret: testPass, Pin: cert.Fingerprint})
	if r.OK {
		t.Fatalf("test = %+v", r)
	}
	if n := got.Load(); n != 0 {
		t.Fatalf("%d requests with credentials went to the other host", n)
	}
}

func TestBackReferencesAndSplitting(t *testing.T) {
	f := startFake(t)
	f.core["maxCallsInRequest"] = 2
	f.core["maxObjectsInGet"] = 3
	c := connect(t, f)
	ctx := context.Background()

	// Query and get in one request, in the query's order.
	qr, list, err := c.QueryAndGetEmails(ctx, "A", EmailQuery{Filter: EmailFilter{InMailbox: "M1", HasKeyword: KeywordSeen}}, nil)
	if err != nil || len(qr.IDs) != 2 || len(list) != 2 || list[0].ID != "E2" || list[1].ID != "E1" {
		t.Fatalf("query+get = %+v %+v %v", qr, list, err)
	}
	if list[0].Header["header:List-Id:asText"] == nil || !list[0].Keywords[KeywordSeen] || list[0].ReceivedAt.IsZero() {
		t.Fatalf("email = %+v", list[0])
	}
	f.mu.Lock()
	last := f.requests[len(f.requests)-1]
	f.mu.Unlock()
	if len(last.MethodCalls) != 2 {
		t.Fatalf("query and get went in %d calls", len(last.MethodCalls))
	}
	q := last.MethodCalls[0][1].(map[string]any)
	if q["collapseThreads"] != false || q["sort"] == nil {
		t.Fatalf("query args = %v", q)
	}

	// 7 ids, at most 3 per get, at most 2 calls per request: 3 calls in
	// 2 requests.
	f.mu.Lock()
	before := f.posts
	f.mu.Unlock()
	ids := []string{"E1", "E2", "E3", "E4", "E5", "E6", "missing7"}
	got, nf, err := c.GetEmails(ctx, "A", EmailGet{IDs: ids})
	if err != nil || len(got) != 6 || !slices.Equal(nf, []string{"missing7"}) {
		t.Fatalf("get = %d, %v, %v", len(got), nf, err)
	}
	f.mu.Lock()
	posts, reqs := f.posts-before, f.requests[before:]
	f.mu.Unlock()
	if posts != 2 {
		t.Fatalf("%d requests", posts)
	}
	for _, r := range reqs {
		for _, call := range r.MethodCalls {
			if n := len(call[1].(map[string]any)["ids"].([]any)); n > 3 {
				t.Fatalf("a get with %d ids", n)
			}
		}
	}

	// A chain of three calls referring to each other does not fit two
	// per request.
	chain := []Invocation{
		{Name: "Email/query", Args: map[string]any{"accountId": "A"}, ID: "a"},
		{Name: "Email/get", Args: map[string]any{"accountId": "A", "#ids": Ref("a", "Email/query", "/ids")}, ID: "b"},
		{Name: "Thread/get", Args: map[string]any{"accountId": "A", "#ids": Ref("b", "Email/get", "/list/*/threadId")}, ID: "c"},
	}
	if _, err := c.Do(ctx, usingMail, chain...); !IsType(err, ErrLimit) || remote.Code(err) != remote.CodeTooLarge {
		t.Fatalf("chain = %v", err)
	}
	// A reference to an unknown call is refused before sending.
	if _, err := c.Do(ctx, usingMail, Invocation{Name: "Email/get", Args: map[string]any{"#ids": Ref("zz", "Email/query", "/ids")}, ID: "x"}); err == nil {
		t.Fatal("unknown reference accepted")
	}
	// Created ids are passed on to the next request.
	_, err = c.Do(ctx, usingMail,
		Invocation{Name: "Mailbox/set", Args: map[string]any{"accountId": "A", "create": map[string]any{"box": map[string]any{"name": "x"}}}, ID: "1"},
		Invocation{Name: "Mailbox/get", Args: map[string]any{"accountId": "A"}, ID: "2"},
		Invocation{Name: "Email/set", Args: map[string]any{"accountId": "A", "update": map[string]any{"E1": map[string]any{"mailboxIds/#box": true}}}, ID: "3"},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	last = f.requests[len(f.requests)-1]
	f.mu.Unlock()
	if last.CreatedIDs["box"] != "new-box" {
		t.Fatalf("createdIds = %v", last.CreatedIDs)
	}
	// Unknown capabilities are refused before sending.
	if _, err := c.Do(ctx, []string{"urn:x"}, Invocation{Name: "X/get", Args: map[string]any{}, ID: "1"}); !IsType(err, ErrUnknownCapability) {
		t.Fatalf("capability = %v", err)
	}
}

func TestChunkCalls(t *testing.T) {
	for _, tc := range []struct {
		minRef []int
		limit  int
		want   string
	}{
		{[]int{0, 1, 2, 3, 4}, 2, "[[0 2] [2 4] [4 5]]"},
		{[]int{0, 0, 2, 2, 4}, 2, "[[0 2] [2 4] [4 5]]"},
		{[]int{0, 1, 1, 3}, 2, "[[0 1] [1 3] [3 4]]"},
		{[]int{0, 0, 0}, 3, "[[0 3]]"},
	} {
		got, err := chunkCalls(tc.minRef, tc.limit)
		if err != nil || fmt.Sprint(got) != tc.want {
			t.Errorf("chunkCalls(%v, %d) = %v, %v; want %s", tc.minRef, tc.limit, got, err, tc.want)
		}
	}
	if _, err := chunkCalls([]int{0, 0, 0}, 2); err == nil {
		t.Error("a chain longer than the limit was split")
	}
}

func TestErrors(t *testing.T) {
	f := startFake(t)
	c := connect(t, f)
	ctx := context.Background()

	f.mu.Lock()
	f.handle = func(name string, args map[string]any) (string, any) {
		switch name {
		case "Email/query":
			return "error", map[string]any{"type": "invalidArguments", "description": "bad filter for " + testUser + " with " + testPass}
		case "Mailbox/set":
			return name, map[string]any{"notDestroyed": map[string]any{"M9": map[string]any{"type": "mailboxHasEmail", "description": "has mail\x00 of " + testPass}}}
		case "Email/set":
			return name, map[string]any{"updated": map[string]any{"E1": nil}, "notUpdated": map[string]any{"E2": map[string]any{"type": "overQuota"}}}
		case "Thread/get":
			return "error", map[string]any{"type": "stateMismatch"}
		}
		return "", nil
	}
	f.mu.Unlock()

	_, err := c.QueryEmails(ctx, "A", EmailQuery{})
	var me *MethodError
	if !errors.As(err, &me) || me.Type != ErrInvalidArguments || me.Method != "Email/query" {
		t.Fatalf("method error = %v", err)
	}
	if strings.Contains(err.Error(), testPass) || strings.Contains(err.Error(), testUser) {
		t.Fatalf("secret in %q", err)
	}
	err = c.DestroyMailbox(ctx, "A", "M9", false)
	if !IsType(err, SetMailboxHasEmail) || strings.Contains(err.Error(), testPass) || strings.ContainsRune(err.Error(), 0) {
		t.Fatalf("set error = %v", err)
	}
	r, err := c.SetKeyword(ctx, "A", []string{"E1", "E2"}, "$Flagged", true)
	if err != nil || !slices.Equal(r.Updated, []string{"E1"}) || !IsType(r.Err(), SetOverQuota) {
		t.Fatalf("partial = %+v, %v", r, err)
	}
	if _, err := c.GetThreads(ctx, "A", []string{"T1"}); !IsType(err, ErrStateMismatch) {
		t.Fatalf("state mismatch = %v", err)
	}
	if _, err := c.SetKeyword(ctx, "A", []string{"E1"}, "bad keyword", true); err == nil {
		t.Fatal("bad keyword accepted")
	}

	// Request-level problems.
	f.mu.Lock()
	f.handle = func(name string, args map[string]any) (string, any) {
		panic("not reached")
	}
	f.mu.Unlock()
	limitSrv := func(status int, body string) {
		f.setOverride(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			io.WriteString(w, body)
		})
	}
	limitSrv(400, `{"type":"urn:ietf:params:jmap:error:limit","limit":"maxCallsInRequest","status":400,"detail":"too many calls by `+testUser+`"}`)
	_, err = c.Mailboxes(ctx, "A")
	var re *RequestError
	if !errors.As(err, &re) || re.Type != ErrLimit || re.Limit != "maxCallsInRequest" || remote.Code(err) != remote.CodeTooLarge || strings.Contains(err.Error(), testUser) {
		t.Fatalf("limit = %v", err)
	}
	limitSrv(400, `{"type":"urn:ietf:params:jmap:error:unknownCapability","status":400}`)
	if _, err = c.Mailboxes(ctx, "A"); !IsType(err, ErrUnknownCapability) || remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("unknownCapability = %v", err)
	}
	limitSrv(401, `no`)
	if _, err = c.Mailboxes(ctx, "A"); remote.Code(err) != remote.CodeAuth {
		t.Fatalf("401 = %v", err)
	}
	limitSrv(500, `{"type":"x"}`)
	if _, err = c.Mailboxes(ctx, "A"); remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("500 = %v", err)
	}
	f.setOverride(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"methodResponses":[["Mailbox/get",{"list":[]},"other"]],"sessionState":"s1"}`)
	})
	if _, err = c.Mailboxes(ctx, "A"); remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("answer to an unknown call = %v", err)
	}
	f.setOverride(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"methodResponses":[]} trailing`)
	})
	if _, err = c.Mailboxes(ctx, "A"); remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("trailing data = %v", err)
	}
	f.setOverride(nil)
}

func TestResponseCap(t *testing.T) {
	f := startFake(t)
	c := connect(t, f)
	f.mu.Lock()
	f.handle = func(name string, args map[string]any) (string, any) {
		return name, map[string]any{"list": []any{map[string]any{"id": "x", "preview": strings.Repeat("a", 200<<10)}}}
	}
	f.mu.Unlock()
	old := MaxResponseBytes
	MaxResponseBytes = 64 << 10
	t.Cleanup(func() { MaxResponseBytes = old })
	// The cap is fixed when the client is made.
	c = connect(t, f)
	_, _, err := c.GetEmails(context.Background(), "A", EmailGet{IDs: []string{"x"}})
	if remote.Code(err) != remote.CodeTooLarge {
		t.Fatalf("err = %v", err)
	}
	// Downloads are capped by the caller's maximum.
	f.mu.Lock()
	f.blobs["BIG"] = strings.Repeat("b", 1000)
	f.mu.Unlock()
	if _, err := c.Download(context.Background(), "A", "BIG", "", "", 999); remote.Code(err) != remote.CodeTooLarge {
		t.Fatalf("download = %v", err)
	}
	if b, err := c.Download(context.Background(), "A", "BIG", "a b/c", "text/plain", 1000); err != nil || len(b) != 1000 {
		t.Fatalf("download = %d, %v", len(b), err)
	}
	if _, err := c.Download(context.Background(), "A", "nope", "", "", 0); remote.Code(err) != remote.CodeNotFound {
		t.Fatalf("download missing = %v", err)
	}
}

func TestSessionStateRefresh(t *testing.T) {
	f := startFake(t)
	c := connect(t, f)
	f.mu.Lock()
	f.state = "s2"
	f.core["maxObjectsInGet"] = 7
	f.mu.Unlock()
	if _, err := c.Mailboxes(context.Background(), "A"); err != nil {
		t.Fatal(err)
	}
	if c.Session().Core.MaxObjectsInGet != 500 {
		t.Fatal("session read again too early")
	}
	if _, err := c.Mailboxes(context.Background(), "A"); err != nil {
		t.Fatal(err)
	}
	if s := c.Session(); s.State != "s2" || s.Core.MaxObjectsInGet != 7 {
		t.Fatalf("session not read again: %+v", s)
	}
}

func TestMailHelpers(t *testing.T) {
	f := startFake(t)
	c := connect(t, f)
	ctx := context.Background()

	boxes, err := c.Mailboxes(ctx, "A")
	if err != nil || MailboxByRole(boxes, "drafts") != "M2" || MailboxByRole(boxes, "x") != "" {
		t.Fatalf("mailboxes = %+v, %v", boxes, err)
	}
	id, err := c.CreateMailbox(ctx, "A", "Projects", "M1")
	if err != nil || id != "new-m" {
		t.Fatalf("create = %q, %v", id, err)
	}
	if err := c.RenameMailbox(ctx, "A", "M5", "New", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.DestroyMailbox(ctx, "A", "M5", true); err != nil {
		t.Fatal(err)
	}
	if r, err := c.MoveEmails(ctx, "A", []string{"E1"}, "M3"); err != nil || r.Err() != nil {
		t.Fatalf("move = %v %v", err, r.Err())
	}
	im, err := c.ImportRawEmail(ctx, "A", []byte("Subject: x\r\n\r\nhi"), []string{"M2"}, []string{KeywordDraft})
	if err != nil || im.ID != "E9" {
		t.Fatalf("import = %+v, %v", im, err)
	}
	ids, err := c.Identities(ctx, "A")
	if err != nil || len(ids) != 1 || ids[0].ID != "I1" {
		t.Fatalf("identities = %+v, %v", ids, err)
	}
	subID, err := c.Submit(ctx, "A", Submission{IdentityID: "I1", EmailID: "E9", SentMailboxID: "M3",
		Envelope: &Envelope{MailFrom: Address{Email: testUser}, RcptTo: []Address{{Email: "bob@example.org"}}}})
	if err != nil || subID != "new-sub" {
		t.Fatalf("submit = %q, %v", subID, err)
	}
	v, err := c.Vacation(ctx, "A")
	if err != nil || !v.IsEnabled || v.Subject != "" || v.TextBody != "away" || v.FromDate == nil || v.ToDate != nil {
		t.Fatalf("vacation = %+v, %v", v, err)
	}
	if err := c.SetVacation(ctx, "A", VacationResponse{}); err != nil {
		t.Fatal(err)
	}
	q, err := c.Quotas(ctx, "A")
	if err != nil || len(q) != 1 || q[0].HardLimit != 100 {
		t.Fatalf("quotas = %+v, %v", q, err)
	}
	b, err := c.Upload(ctx, "A", "bad\r\ntype", []byte("data"))
	if err != nil || b.BlobID != "U1" {
		t.Fatalf("upload = %+v, %v", b, err)
	}
	if _, err := c.Upload(ctx, "A", "text/plain", make([]byte, 2<<20)); !IsType(err, ErrLimit) {
		t.Fatalf("upload too large = %v", err)
	}

	// What went over the wire.
	f.mu.Lock()
	reqs := f.requests
	f.mu.Unlock()
	find := func(method string) map[string]any {
		for i := len(reqs) - 1; i >= 0; i-- {
			for _, call := range reqs[i].MethodCalls {
				if call[0] == method {
					return call[1].(map[string]any)
				}
			}
		}
		t.Fatalf("no %s sent", method)
		return nil
	}
	sub := find("EmailSubmission/set")
	upd := sub["onSuccessUpdateEmail"].(map[string]any)["#sub"].(map[string]any)
	if upd["keywords/$draft"] != nil || upd["keywords/$seen"] != true || upd["mailboxIds"].(map[string]any)["M3"] != true {
		t.Fatalf("onSuccessUpdateEmail = %v", upd)
	}
	if sub["create"].(map[string]any)["sub"].(map[string]any)["envelope"] == nil {
		t.Fatalf("envelope missing: %v", sub)
	}
	if find("Mailbox/set")["onDestroyRemoveEmails"] != true {
		t.Fatal("onDestroyRemoveEmails missing")
	}
	vac := find("VacationResponse/set")["update"].(map[string]any)["singleton"].(map[string]any)
	if vac["isEnabled"] != false || vac["subject"] != nil || vac["fromDate"] != nil {
		t.Fatalf("vacation patch = %v", vac)
	}
	if find("Quota/get")["ids"] != nil {
		t.Fatal("quota ids")
	}
}

func TestKeywordsAndPointers(t *testing.T) {
	for _, k := range []string{"$seen", "$Flagged", "custom-1", "a~b/c"} {
		if !ValidKeyword(k) {
			t.Errorf("%q refused", k)
		}
	}
	for _, k := range []string{"", "a b", "a(b", `a"b`, "ä", strings.Repeat("a", 256)} {
		if ValidKeyword(k) {
			t.Errorf("%q accepted", k)
		}
	}
	if pointer("a~b/c") != "a~0b~1c" {
		t.Fatal(pointer("a~b/c"))
	}
	if got := expand("/d/{accountId}/{blobId}/{name}?t={type}&x={unknown}", map[string]string{"accountId": "A", "blobId": "b/1", "name": "a b.txt", "type": "text/plain"}); got != "/d/A/b%2F1/a%20b.txt?t=text%2Fplain&x=" {
		t.Fatal(got)
	}
}
