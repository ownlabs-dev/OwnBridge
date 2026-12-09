package mcpdtest

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

// CalendarHome is the calendar home on a CalDAVServer; it has one
// calendar, CalendarHome+"work/".
const CalendarHome = "/cal/ann/calendars/"

// CalDAVServer is an in-memory CalDAV server over TLS on 127.0.0.1; any
// user signs in with Password.
type CalDAVServer struct {
	URL  string // the calendar home's address
	Cert remotetest.Cert

	mu   sync.Mutex
	objs map[string]calObj
	seq  int
}

type calObj struct {
	data *ical.Calendar
	etag string
}

// StartCalDAV runs the server until the test ends.
func StartCalDAV(t testing.TB) *CalDAVServer {
	t.Helper()
	s := &CalDAVServer{Cert: remotetest.SelfSigned(t), objs: map[string]calObj{}}
	h := &caldav.Handler{Backend: calBackend{s}, Prefix: "/cal"}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, p, ok := r.BasicAuth(); !ok || p != Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	srv.TLS = s.Cert.ServerTLS()
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s.URL = srv.URL + CalendarHome
	return s
}

// Objects is how many events the server holds.
func (s *CalDAVServer) Objects() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objs)
}

type calBackend struct{ s *CalDAVServer }

var calendars = []caldav.Calendar{{Path: CalendarHome + "work/", Name: "Work", SupportedComponentSet: []string{"VEVENT"}}}

func notFound() error { return webdav.NewHTTPError(http.StatusNotFound, errors.New("not found")) }

func (calBackend) CurrentUserPrincipal(context.Context) (string, error) { return "/cal/ann/", nil }
func (calBackend) CalendarHomeSetPath(context.Context) (string, error)  { return CalendarHome, nil }
func (calBackend) CreateCalendar(context.Context, *caldav.Calendar) error {
	return webdav.NewHTTPError(http.StatusForbidden, nil)
}
func (calBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) { return calendars, nil }
func (calBackend) GetCalendar(_ context.Context, path string) (*caldav.Calendar, error) {
	for _, c := range calendars {
		if c.Path == path {
			return &c, nil
		}
	}
	return nil, notFound()
}

func (b calBackend) GetCalendarObject(_ context.Context, path string, _ *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	o, ok := b.s.objs[path]
	if !ok {
		return nil, notFound()
	}
	return &caldav.CalendarObject{Path: path, ETag: o.etag, Data: o.data}, nil
}

func (b calBackend) ListCalendarObjects(_ context.Context, path string, _ *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	var out []caldav.CalendarObject
	for p, o := range b.s.objs {
		if strings.HasPrefix(p, path) {
			out = append(out, caldav.CalendarObject{Path: p, ETag: o.etag, Data: o.data})
		}
	}
	return out, nil
}

func (b calBackend) QueryCalendarObjects(ctx context.Context, path string, q *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	all, err := b.ListCalendarObjects(ctx, path, nil)
	if err != nil {
		return nil, err
	}
	var out []caldav.CalendarObject
	for _, o := range all {
		if ok, err := caldav.Match(q.CompFilter, &o); err != nil || ok {
			out = append(out, o)
		}
	}
	return out, nil
}

func (b calBackend) PutCalendarObject(_ context.Context, path string, cal *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if !strings.HasPrefix(path, calendars[0].Path) {
		return nil, notFound()
	}
	o, exists := b.s.objs[path]
	if opts.IfNoneMatch.IsWildcard() && exists {
		return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, nil)
	}
	if opts.IfMatch.IsSet() {
		if ok, err := opts.IfMatch.MatchETag(o.etag); !exists || err != nil || !ok {
			return nil, webdav.NewHTTPError(http.StatusPreconditionFailed, nil)
		}
	}
	b.s.seq++
	etag := "e" + strconv.Itoa(b.s.seq)
	b.s.objs[path] = calObj{data: cal, etag: etag}
	return &caldav.CalendarObject{Path: path, ETag: etag}, nil
}

func (b calBackend) DeleteCalendarObject(_ context.Context, path string) error {
	b.s.mu.Lock()
	defer b.s.mu.Unlock()
	if _, ok := b.s.objs[path]; !ok {
		return notFound()
	}
	delete(b.s.objs, path)
	return nil
}
