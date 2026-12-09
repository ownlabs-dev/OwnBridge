package calendar

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
	home     = "/cal/ann/calendars/"
	work     = home + "work/"
	shared   = home + "shared/"
)

// memBackend is an in-memory CalDAV backend with etags and
// preconditions.
type memBackend struct {
	mu   sync.Mutex
	cals []caldav.Calendar
	objs map[string]*memObj
	seq  int
	// queries counts calendar-query requests.
	queries int
	// onPut runs once before the next PUT (under the lock).
	onPut func(path string)
}

type memObj struct {
	data *ical.Calendar
	etag string
}

func newBackend() *memBackend {
	return &memBackend{
		cals: []caldav.Calendar{
			{Path: work, Name: "Work", Description: "Job", Color: "#ff0000", SupportedComponentSet: []string{"VEVENT"}},
			{Path: shared, Name: "Shared", SupportedComponentSet: []string{"VEVENT", "VTODO"}, ReadOnly: true},
			{Path: home + "tasks/", Name: "Tasks", SupportedComponentSet: []string{"VTODO"}},
		},
		objs: map[string]*memObj{},
	}
}

func notFound() error { return webdav.NewHTTPError(http.StatusNotFound, errors.New("not found")) }

func (b *memBackend) CurrentUserPrincipal(context.Context) (string, error) { return "/cal/ann/", nil }
func (b *memBackend) CalendarHomeSetPath(context.Context) (string, error)  { return home, nil }
func (b *memBackend) CreateCalendar(context.Context, *caldav.Calendar) error {
	return webdav.NewHTTPError(http.StatusForbidden, nil)
}
func (b *memBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	return b.cals, nil
}
func (b *memBackend) GetCalendar(_ context.Context, path string) (*caldav.Calendar, error) {
	for _, c := range b.cals {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, notFound()
}

func (b *memBackend) calendarOf(path string) *caldav.Calendar {
	for i := range b.cals {
		if strings.HasPrefix(path, b.cals[i].Path) {
			return &b.cals[i]
		}
	}
	return nil
}

func (b *memBackend) GetCalendarObject(_ context.Context, path string, _ *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.objs[path]
	if o == nil {
		return nil, notFound()
	}
	return &caldav.CalendarObject{Path: path, ETag: o.etag, Data: o.data}, nil
}

func (b *memBackend) ListCalendarObjects(_ context.Context, path string, _ *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []caldav.CalendarObject
	for p, o := range b.objs {
		if strings.HasPrefix(p, path) {
			out = append(out, caldav.CalendarObject{Path: p, ETag: o.etag, Data: o.data})
		}
	}
	return out, nil
}

func (b *memBackend) QueryCalendarObjects(ctx context.Context, path string, q *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	b.mu.Lock()
	b.queries++
	b.mu.Unlock()
	all, err := b.ListCalendarObjects(ctx, path, nil)
	if err != nil {
		return nil, err
	}
	// The library's filter, as a simple server would; objects it cannot
	// judge are returned (the client checks again).
	var out []caldav.CalendarObject
	for _, o := range all {
		ok, err := caldav.Match(q.CompFilter, &o)
		if err != nil || ok {
			out = append(out, o)
		}
	}
	return out, nil
}

func (b *memBackend) PutCalendarObject(_ context.Context, path string, cal *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if f := b.onPut; f != nil {
		b.onPut = nil
		f(path)
	}
	c := b.calendarOf(path)
	if c == nil {
		return nil, notFound()
	}
	if c.ReadOnly {
		return nil, webdav.NewHTTPError(http.StatusForbidden, errors.New("read-only"))
	}
	o := b.objs[path]
	if opts.IfNoneMatch.IsWildcard() && o != nil {
		return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, nil)
	}
	if opts.IfMatch.IsSet() {
		if o == nil {
			return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, nil)
		}
		if ok, err := opts.IfMatch.MatchETag(o.etag); err != nil || !ok {
			return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, nil)
		}
	}
	b.seq++
	etag := "e" + strconv.Itoa(b.seq)
	b.objs[path] = &memObj{data: cal, etag: etag}
	return &caldav.CalendarObject{Path: path, ETag: etag}, nil
}

func (b *memBackend) DeleteCalendarObject(_ context.Context, path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.objs[path] == nil {
		return notFound()
	}
	delete(b.objs, path)
	return nil
}

// add stores an object from iCalendar text.
func (b *memBackend) add(t *testing.T, path, text string) {
	t.Helper()
	cal, err := ical.NewDecoder(strings.NewReader(strings.ReplaceAll(text, "\n", "\r\n"))).Decode()
	if err != nil {
		t.Fatalf("fixture %s: %v", path, err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	b.objs[path] = &memObj{data: cal, etag: "e" + strconv.Itoa(b.seq)}
}

func (b *memBackend) get(path string) *memObj {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.objs[path]
}

type testServer struct {
	*httptest.Server
	cert remotetest.Cert
	b    *memBackend

	mu sync.Mutex
	// hook answers a request itself when it returns true.
	hook func(w http.ResponseWriter, r *http.Request) bool
	// deletes are the DELETE requests: path and If-Match.
	deletes []string
}

func (ts *testServer) setHook(h func(w http.ResponseWriter, r *http.Request) bool) {
	ts.mu.Lock()
	ts.hook = h
	ts.mu.Unlock()
}

func (ts *testServer) deleted() []string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]string(nil), ts.deletes...)
}

// startServer runs the backend over TLS with basic auth; DELETE honours
// If-Match (the backend interface has no options for it).
func startServer(t *testing.T) *testServer {
	t.Helper()
	b := newBackend()
	h := &caldav.Handler{Backend: b, Prefix: "/cal"}
	ts := &testServer{b: b, cert: remotetest.SelfSigned(t)}
	ts.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != testUser || p != testPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ts.mu.Lock()
		hook := ts.hook
		if r.Method == http.MethodDelete {
			ts.deletes = append(ts.deletes, r.URL.Path+" "+r.Header.Get("If-Match"))
		}
		ts.mu.Unlock()
		if hook != nil && hook(w, r) {
			return
		}
		if r.Method == http.MethodDelete {
			if c := b.calendarOf(r.URL.Path); c != nil && c.ReadOnly {
				http.Error(w, "read-only", http.StatusForbidden)
				return
			}
			if im := r.Header.Get("If-Match"); im != "" {
				o := b.get(r.URL.Path)
				if o == nil {
					http.Error(w, "gone", http.StatusPreconditionFailed)
					return
				}
				if ok, err := webdav.ConditionalMatch(im).MatchETag(o.etag); err != nil || !ok {
					http.Error(w, "changed", http.StatusPreconditionFailed)
					return
				}
			}
		}
		h.ServeHTTP(w, r)
	}))
	ts.TLS = ts.cert.ServerTLS()
	ts.Config.ErrorLog = log.New(io.Discard, "", 0)
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

func (ts *testServer) account(pass string) Account {
	return Account{
		ID:      "acc1",
		Address: "Ann@Example.org",
		DAV: func(context.Context) (dav.Account, error) {
			return dav.Account{Guard: remotetest.Guard(), Username: testUser, Password: pass, Pin: ts.cert.Fingerprint}, nil
		},
		CalendarHome: ts.URL + home,
	}
}

func calID(path string) string { return davcore.FormatCollection("ann@example.org", path) }

func objID(path, name string) string {
	return davcore.ID{Account: "ann@example.org", Collection: path, Object: name}.String()
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ctx() context.Context { return context.Background() }

func fmtEvents(es []Event) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "%s %s-%s %v\n", e.Title, e.Start.UTC().Format(time.RFC3339), e.End.UTC().Format(time.RFC3339), e.AllDay)
	}
	return b.String()
}
