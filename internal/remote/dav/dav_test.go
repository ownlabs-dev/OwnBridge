package dav

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
)

var errNo = errors.New("not supported in the test")

type calBackend struct{}

func (calBackend) CurrentUserPrincipal(context.Context) (string, error) { return "/cal/ann/", nil }
func (calBackend) CalendarHomeSetPath(context.Context) (string, error) {
	return "/cal/ann/calendars/", nil
}
func (calBackend) CreateCalendar(context.Context, *caldav.Calendar) error {
	return errNo
}
func (calBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	return []caldav.Calendar{
		{Path: "/cal/ann/calendars/work/", Name: "Work", SupportedComponentSet: []string{"VEVENT"}},
		{Path: "/cal/ann/calendars/private/", Name: "Private", SupportedComponentSet: []string{"VEVENT"}},
	}, nil
}
func (b calBackend) GetCalendar(ctx context.Context, path string) (*caldav.Calendar, error) {
	cals, _ := b.ListCalendars(ctx)
	for _, c := range cals {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, errNo
}
func (calBackend) GetCalendarObject(context.Context, string, *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	return nil, errNo
}
func (calBackend) ListCalendarObjects(context.Context, string, *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	return nil, nil
}
func (calBackend) QueryCalendarObjects(context.Context, string, *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	return nil, nil
}
func (calBackend) PutCalendarObject(context.Context, string, *ical.Calendar, *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	return nil, errNo
}
func (calBackend) DeleteCalendarObject(context.Context, string) error { return errNo }

type cardBackend struct{}

func (cardBackend) CurrentUserPrincipal(context.Context) (string, error) { return "/card/ann/", nil }
func (cardBackend) AddressBookHomeSetPath(context.Context) (string, error) {
	return "/card/ann/books/", nil
}
func (cardBackend) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	return []carddav.AddressBook{{Path: "/card/ann/books/contacts/", Name: "Contacts"}}, nil
}
func (b cardBackend) GetAddressBook(ctx context.Context, path string) (*carddav.AddressBook, error) {
	books, _ := b.ListAddressBooks(ctx)
	for _, c := range books {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, errNo
}
func (cardBackend) CreateAddressBook(context.Context, *carddav.AddressBook) error { return errNo }
func (cardBackend) DeleteAddressBook(context.Context, string) error               { return errNo }
func (cardBackend) GetAddressObject(context.Context, string, *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	return nil, errNo
}
func (cardBackend) ListAddressObjects(context.Context, string, *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	return nil, nil
}
func (cardBackend) QueryAddressObjects(context.Context, string, *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	return nil, nil
}
func (cardBackend) PutAddressObject(context.Context, string, vcard.Card, *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	return nil, errNo
}
func (cardBackend) DeleteAddressObject(context.Context, string) error { return errNo }

type testServer struct {
	*httptest.Server
	cert remotetest.Cert
}

// startServer runs CalDAV below /cal/ and CardDAV below /card/ with
// basic auth, over TLS with a self-signed certificate. extra handles
// further paths.
func startServer(t *testing.T, extra map[string]http.HandlerFunc) *testServer {
	t.Helper()
	cal := &caldav.Handler{Backend: calBackend{}, Prefix: "/cal"}
	card := &carddav.Handler{Backend: cardBackend{}, Prefix: "/card"}
	mux := http.NewServeMux()
	mux.Handle("/cal/", cal)
	mux.Handle("/.well-known/caldav", cal)
	mux.Handle("/card/", card)
	mux.Handle("/.well-known/carddav", card)
	for p, h := range extra {
		mux.HandleFunc(p, h)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/.well-known/") && !strings.HasPrefix(r.URL.Path, "/big") {
			u, p, ok := r.BasicAuth()
			if !ok || u != testUser || p != testPass {
				w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
	ts := &testServer{Server: httptest.NewUnstartedServer(h), cert: remotetest.SelfSigned(t)}
	ts.TLS = ts.cert.ServerTLS()
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

func TestDiscover(t *testing.T) {
	ts := startServer(t, nil)
	cal, card, err := Discover(context.Background(), remotetest.Guard(), ts.URL, testUser, testPass, ts.cert.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if cal != ts.URL+"/cal/ann/calendars/" || card != ts.URL+"/card/ann/books/" {
		t.Fatalf("cal %q card %q", cal, card)
	}
}

func TestDiscoverAuth(t *testing.T) {
	ts := startServer(t, nil)
	_, _, err := Discover(context.Background(), remotetest.Guard(), ts.URL, testUser, "wrong"+testPass, ts.cert.Fingerprint)
	if remote.Code(err) != remote.CodeAuth {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testPass) || strings.Contains(err.Error(), testUser) {
		t.Fatalf("secret in %q", err)
	}
}

func TestTest(t *testing.T) {
	ts := startServer(t, nil)
	g := remotetest.Guard()
	r := TestCalDAV(context.Background(), g, ts.URL+"/cal/ann/calendars/", testUser, testPass, ts.cert.Fingerprint)
	if !r.OK || r.Folders != 2 || r.Cert == nil || r.Cert.Fingerprint != ts.cert.Fingerprint {
		t.Fatalf("caldav = %+v", r)
	}
	r = TestCardDAV(context.Background(), g, ts.URL+"/card/ann/books/", testUser, testPass, ts.cert.Fingerprint)
	if !r.OK || r.Folders != 1 {
		t.Fatalf("carddav = %+v", r)
	}
	// The server address instead of the home: found through the principal.
	r = TestCalDAV(context.Background(), g, ts.URL+"/cal/ann/", testUser, testPass, ts.cert.Fingerprint)
	if !r.OK || r.Folders != 2 {
		t.Fatalf("caldav principal = %+v", r)
	}
	r = TestCardDAV(context.Background(), g, ts.URL+"/card/ann/books/", testUser, "nope", ts.cert.Fingerprint)
	if r.Code != remote.CodeAuth {
		t.Fatalf("auth = %+v", r)
	}
	r = TestCalDAV(context.Background(), g, ts.URL+"/cal/ann/calendars/", testUser, testPass, "")
	if r.Code != remote.CodeCertUntrusted || r.Cert == nil || r.Cert.Fingerprint != ts.cert.Fingerprint {
		t.Fatalf("untrusted = %+v", r)
	}
	r = TestCalDAV(context.Background(), g, ts.URL+"/cal/ann/calendars/", testUser, testPass, strings.Repeat("1", 64))
	if r.Code != remote.CodeCertPinMismatch || r.Cert == nil {
		t.Fatalf("mismatch = %+v", r)
	}
	g.RootCAs = ts.cert.Pool
	r = TestCalDAV(context.Background(), g, ts.URL+"/cal/ann/calendars/", testUser, testPass, "")
	if !r.OK || !r.Cert.Trusted {
		t.Fatalf("trusted = %+v", r)
	}
	r = TestCalDAV(context.Background(), netguard.Policy{}, ts.URL+"/cal/ann/calendars/", testUser, testPass, "")
	if r.Code != remote.CodeBlockedAddress {
		t.Fatalf("blocked = %+v", r)
	}
	r = TestCalDAV(context.Background(), g, strings.Replace(ts.URL, "https", "http", 1)+"/cal/ann/calendars/", testUser, testPass, "")
	if r.OK {
		t.Fatalf("http = %+v", r)
	}
}

func TestBodyCap(t *testing.T) {
	ts := startServer(t, map[string]http.HandlerFunc{
		"/big": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(207)
			w.Write([]byte(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`))
			chunk := []byte(strings.Repeat("<d:response><d:href>/x</d:href></d:response>", 100))
			for range 100 {
				w.Write(chunk)
			}
		},
	})
	old := MaxResponseBytes
	MaxResponseBytes = 64 << 10
	t.Cleanup(func() { MaxResponseBytes = old })
	r := TestCalDAV(context.Background(), remotetest.Guard(), ts.URL+"/big", testUser, testPass, ts.cert.Fingerprint)
	if r.Code != remote.CodeTooLarge {
		t.Fatalf("test = %+v", r)
	}
}

func TestHTTPStatus(t *testing.T) {
	ts := startServer(t, nil)
	c, err := Account{Guard: remotetest.Guard(), Username: testUser, Password: testPass, Pin: ts.cert.Fingerprint}.CalDAV(ts.URL + "/cal/")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.GetCalendarObject(context.Background(), "/cal/ann/calendars/work/missing.ics")
	if err == nil || HTTPStatus(err) == 0 {
		t.Fatalf("err = %v, status %d", err, HTTPStatus(err))
	}
	if HTTPStatus(errors.New("x")) != 0 {
		t.Fatal("status of a plain error")
	}
}

// credentialSink is a second server with the same certificate (so the
// pin matches) that records every request carrying credentials.
func credentialSink(t *testing.T, cert remotetest.Cert) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var got atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			got.Add(1)
		}
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	s.TLS = cert.ServerTLS()
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	return s, &got
}

func multistatus(href, prop string) string {
	return `<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="urn:ietf:params:xml:ns:carddav">` +
		`<d:response><d:href>` + href + `</d:href><d:propstat><d:prop>` + prop + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`
}

// A home set naming another host (an href whose path starts with "//")
// must not get the credentials: the test and Home refuse it.
func TestHomeSetOnOtherHostGetsNoCredentials(t *testing.T) {
	cert := remotetest.SelfSigned(t)
	sink, got := credentialSink(t, cert)
	other := strings.TrimPrefix(sink.URL, "https://")
	main := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != testUser || p != testPass {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		switch b := string(body); {
		case strings.Contains(b, "current-user-principal"):
			io.WriteString(w, multistatus(r.URL.Path, `<d:current-user-principal><d:href>/p/</d:href></d:current-user-principal>`))
		case strings.Contains(b, "calendar-home-set"):
			io.WriteString(w, multistatus(r.URL.Path, `<c:calendar-home-set><d:href>/%2F`+other+`/cal/</d:href></c:calendar-home-set>`))
		case strings.Contains(b, "addressbook-home-set"):
			io.WriteString(w, multistatus(r.URL.Path, `<a:addressbook-home-set><d:href>/%2F`+other+`/card/</d:href></a:addressbook-home-set>`))
		default: // a listing without calendars or address books
			io.WriteString(w, multistatus(r.URL.Path, `<d:resourcetype><d:collection/></d:resourcetype>`))
		}
	}))
	main.TLS = cert.ServerTLS()
	main.Config.ErrorLog = log.New(io.Discard, "", 0)
	main.StartTLS()
	t.Cleanup(main.Close)

	g := remotetest.Guard()
	r := TestCalDAV(context.Background(), g, main.URL+"/dav/", testUser, testPass, cert.Fingerprint)
	if r.OK || r.Code != remote.CodeProtocol || !strings.Contains(r.Detail, "calendar server points to another host") {
		t.Fatalf("caldav = %+v", r)
	}
	r = TestCardDAV(context.Background(), g, main.URL+"/dav/", testUser, testPass, cert.Fingerprint)
	if r.OK || r.Code != remote.CodeProtocol || !strings.Contains(r.Detail, "points to another host") {
		t.Fatalf("carddav = %+v", r)
	}
	a := Account{Guard: g, Username: testUser, Password: testPass, Pin: cert.Fingerprint}
	if h, err := Home(context.Background(), a, main.URL+"/dav/", "caldav"); err == nil || remote.Code(err) != remote.CodeProtocol {
		t.Fatalf("home = %q, %v", h, err)
	}
	if _, _, err := Discover(context.Background(), g, main.URL+"/dav/", testUser, testPass, cert.Fingerprint); err == nil {
		t.Fatal("discover found a home on another host")
	}
	if n := got.Load(); n != 0 {
		t.Fatalf("%d requests with credentials went to the other host", n)
	}
}

// A /.well-known redirect to another host ends discovery with a clear
// refusal; the credentials never go there.
func TestDiscoverRedirectToOtherHost(t *testing.T) {
	cert := remotetest.SelfSigned(t)
	sink, got := credentialSink(t, cert)
	main := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/") {
			http.Redirect(w, r, sink.URL+"/dav/", http.StatusMovedPermanently)
			return
		}
		http.NotFound(w, r)
	}))
	main.TLS = cert.ServerTLS()
	main.Config.ErrorLog = log.New(io.Discard, "", 0)
	main.StartTLS()
	t.Cleanup(main.Close)

	_, _, err := Discover(context.Background(), remotetest.Guard(), main.URL, testUser, testPass, cert.Fingerprint)
	if remote.Code(err) != remote.CodeProtocol || !strings.Contains(err.Error(), "points to another host") {
		t.Fatalf("err = %v", err)
	}
	if n := got.Load(); n != 0 {
		t.Fatalf("%d requests with credentials went to the other host", n)
	}
}
