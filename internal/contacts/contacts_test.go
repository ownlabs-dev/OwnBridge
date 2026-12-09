package contacts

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

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
	home     = "/card/ann/books/"
	mine     = home + "contacts/"
	shared   = home + "shared/"
)

type memBackend struct {
	mu    sync.Mutex
	books []carddav.AddressBook
	objs  map[string]*memObj
	seq   int
	// rejectFilters answers queries with filters 501, as some servers do.
	rejectFilters bool
	filtered      int
	onPut         func(path string)
}

type memObj struct {
	card vcard.Card
	etag string
}

func newBackend() *memBackend {
	return &memBackend{
		books: []carddav.AddressBook{
			{Path: mine, Name: "Contacts", Description: "Mine"},
			{Path: shared, Name: "Company", ReadOnly: true},
		},
		objs: map[string]*memObj{},
	}
}

func notFound() error { return webdav.NewHTTPError(http.StatusNotFound, errors.New("not found")) }

func (b *memBackend) CurrentUserPrincipal(context.Context) (string, error)   { return "/card/ann/", nil }
func (b *memBackend) AddressBookHomeSetPath(context.Context) (string, error) { return home, nil }
func (b *memBackend) ListAddressBooks(context.Context) ([]carddav.AddressBook, error) {
	return b.books, nil
}
func (b *memBackend) GetAddressBook(_ context.Context, path string) (*carddav.AddressBook, error) {
	for _, ab := range b.books {
		if ab.Path == path {
			return &ab, nil
		}
	}
	return nil, notFound()
}
func (b *memBackend) CreateAddressBook(context.Context, *carddav.AddressBook) error {
	return webdav.NewHTTPError(http.StatusForbidden, nil)
}
func (b *memBackend) DeleteAddressBook(context.Context, string) error {
	return webdav.NewHTTPError(http.StatusForbidden, nil)
}

func (b *memBackend) bookOf(path string) *carddav.AddressBook {
	for i := range b.books {
		if strings.HasPrefix(path, b.books[i].Path) {
			return &b.books[i]
		}
	}
	return nil
}

func (b *memBackend) GetAddressObject(_ context.Context, path string, _ *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o := b.objs[path]
	if o == nil {
		return nil, notFound()
	}
	return &carddav.AddressObject{Path: path, ETag: o.etag, Card: o.card}, nil
}

func (b *memBackend) ListAddressObjects(_ context.Context, path string, _ *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []carddav.AddressObject
	for p, o := range b.objs {
		if strings.HasPrefix(p, path) {
			out = append(out, carddav.AddressObject{Path: p, ETag: o.etag, Card: o.card})
		}
	}
	return out, nil
}

func (b *memBackend) QueryAddressObjects(ctx context.Context, path string, q *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	if len(q.PropFilters) > 0 {
		b.mu.Lock()
		b.filtered++
		reject := b.rejectFilters
		b.mu.Unlock()
		if reject {
			return nil, webdav.NewHTTPError(http.StatusNotImplemented, errors.New("no filters here"))
		}
	}
	all, err := b.ListAddressObjects(ctx, path, nil)
	if err != nil {
		return nil, err
	}
	if len(q.PropFilters) == 0 {
		return carddav.Filter(q, all)
	}
	// "contains" with the default collation i;unicode-casemap (RFC 6352):
	// case-insensitive, on every value of the property (go-webdav's
	// Filter compares case-sensitively and only the first value).
	var out []carddav.AddressObject
	for _, o := range all {
		hit := false
		for _, pf := range q.PropFilters {
			for _, f := range o.Card[pf.Name] {
				for _, tm := range pf.TextMatches {
					if strings.Contains(strings.ToLower(f.Value), strings.ToLower(tm.Text)) {
						hit = true
					}
				}
			}
		}
		if hit {
			out = append(out, o)
		}
	}
	return out, nil
}

func (b *memBackend) PutAddressObject(_ context.Context, path string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if f := b.onPut; f != nil {
		b.onPut = nil
		f(path)
	}
	ab := b.bookOf(path)
	if ab == nil {
		return nil, notFound()
	}
	if ab.ReadOnly {
		return nil, webdav.NewHTTPError(http.StatusForbidden, nil)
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
	etag := "c" + strconv.Itoa(b.seq)
	b.objs[path] = &memObj{card: card, etag: etag}
	return &carddav.AddressObject{Path: path, ETag: etag}, nil
}

func (b *memBackend) DeleteAddressObject(_ context.Context, path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.objs[path] == nil {
		return notFound()
	}
	delete(b.objs, path)
	return nil
}

func (b *memBackend) add(t *testing.T, path, text string) {
	t.Helper()
	card, err := vcard.NewDecoder(strings.NewReader(strings.ReplaceAll(text, "\n", "\r\n"))).Decode()
	if err != nil {
		t.Fatalf("fixture %s: %v", path, err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	b.objs[path] = &memObj{card: card, etag: "c" + strconv.Itoa(b.seq)}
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

func startServer(t *testing.T) *testServer {
	t.Helper()
	b := newBackend()
	h := &carddav.Handler{Backend: b, Prefix: "/card"}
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
			if ab := b.bookOf(r.URL.Path); ab != nil && ab.ReadOnly {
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
		Address: "ann@example.org",
		DAV: func(context.Context) (dav.Account, error) {
			return dav.Account{Guard: remotetest.Guard(), Username: testUser, Password: pass, Pin: ts.cert.Fingerprint}, nil
		},
		ContactsHome: ts.URL + home,
	}
}

func bookID(path string) string { return davcore.FormatCollection("ann@example.org", path) }

func objID(path, name string) string {
	return davcore.ID{Account: "ann@example.org", Collection: path, Object: name}.String()
}

func ctx() context.Context { return context.Background() }

// vCard 3.0 as Apple writes it, with grouped labels and an unknown field.
const bob30 = `BEGIN:VCARD
VERSION:3.0
PRODID:-//Apple Inc.//iOS 17//EN
N:Builder;Bob;;Dr.;
FN:Bob Builder
ORG:Builder & Co;Construction
TITLE:Boss
item1.EMAIL;type=INTERNET;type=WORK;type=pref:bob@builder.example
item1.X-ABLabel:_$!<Work>!$_
EMAIL;type=INTERNET;type=HOME:bob@home.example
TEL;type=CELL;type=VOICE;type=pref:+49 171 1234567
TEL;type=WORK:030 555
ADR;type=HOME:;;Hauptstr. 1;Berlin;BE;10115;Germany
BDAY;X-APPLE-OMIT-YEAR=1604:1604-05-17
NOTE:Likes cranes\, and diggers.\nSecond line
X-SOCIALPROFILE;type=twitter:https://example.org/bob
PHOTO;ENCODING=b;TYPE=JPEG:AAAA
UID:bob-1
END:VCARD
`

// vCard 4.0.
const carla40 = `BEGIN:VCARD
VERSION:4.0
FN:Carla Cruz
N:Cruz;Carla;;;
EMAIL;TYPE=home:carla@example.net
TEL;VALUE=uri;TYPE="cell,voice":tel:+1-555-0100
BDAY:19850230
ADR;TYPE=work:;Suite 5;1 Main St\;Rear;Springfield;IL;62701;USA
X-CUSTOM:keep
UID:urn:uuid:carla
END:VCARD
`

const dora = `BEGIN:VCARD
VERSION:3.0
FN:Dora Diaz
BDAY:1990-01-15
UID:dora
END:VCARD
`

func seed(t *testing.T, ts *testServer) {
	ts.b.add(t, mine+"bob.vcf", bob30)
	ts.b.add(t, mine+"carla.vcf", carla40)
	ts.b.add(t, shared+"dora.vcf", dora)
}

func TestAddressBooks(t *testing.T) {
	ts := startServer(t)
	books, err := AddressBooks(ctx(), ts.account(testPass))
	if err != nil || len(books) != 2 {
		t.Fatal(books, err)
	}
	m, s := books[0], books[1]
	if m.Name != "Contacts" {
		m, s = s, m
	}
	if m.ID != bookID(mine) || m.Description != "Mine" || m.ReadOnly || s.ID != bookID(shared) || !s.ReadOnly {
		t.Fatalf("books %+v", books)
	}
}

func TestParseVersions(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	bob, err := Get(ctx(), a, objID(mine, "bob.vcf"))
	if err != nil {
		t.Fatal(err)
	}
	if bob.Name != "Bob Builder" || bob.Organization != "Builder & Co, Construction" || bob.Title != "Boss" ||
		len(bob.Emails) != 2 || bob.Emails[0] != (Email{"bob@builder.example", "work"}) || bob.Emails[1].Type != "home" ||
		len(bob.Phones) != 2 || bob.Phones[0] != (Phone{"+49 171 1234567", "cell"}) || bob.Phones[1].Type != "work" ||
		len(bob.Addresses) != 1 || bob.Addresses[0] != (Address{Street: "Hauptstr. 1", City: "Berlin", Region: "BE", PostalCode: "10115", Country: "Germany", Type: "home"}) ||
		bob.Birthday != "--05-17" || bob.Notes != "Likes cranes, and diggers.\nSecond line" || bob.ETag == "" || bob.AddressBookID != bookID(mine) {
		t.Fatalf("bob %+v", bob)
	}
	carla, err := Get(ctx(), a, objID(mine, "carla.vcf"))
	if err != nil {
		t.Fatal(err)
	}
	// 30 February is no date: no birthday.
	if carla.Name != "Carla Cruz" || len(carla.Phones) != 1 || carla.Phones[0] != (Phone{"+1-555-0100", "cell"}) ||
		carla.Birthday != "" || len(carla.Addresses) != 1 || carla.Addresses[0].Street != "1 Main St;Rear\nSuite 5" {
		t.Fatalf("carla %+v", carla)
	}
	dora, err := Get(ctx(), a, objID(shared, "dora.vcf"))
	if err != nil || dora.Birthday != "1990-01-15" {
		t.Fatalf("dora %+v %v", dora, err)
	}
	if _, err := Get(ctx(), a, objID(mine, "nobody.vcf")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	var ie *InvalidError
	if _, err := Get(ctx(), a, objID(mine, "bob.vcf")+"#2026-01-01T00:00:00Z"); !errors.As(err, &ie) {
		t.Fatalf("recurrence id = %v", err)
	}
	if _, err := Get(ctx(), a, davcore.ID{Account: "eve@example.org", Collection: mine, Object: "bob.vcf"}.String()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other account = %v", err)
	}
}

func TestSearch(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	for _, reject := range []bool{false, true} {
		ts.b.mu.Lock()
		ts.b.rejectFilters = reject
		ts.b.mu.Unlock()
		for text, want := range map[string]string{
			"":              "Bob Builder,Carla Cruz,Dora Diaz",
			"Bob":           "Bob Builder",
			"bob":           "Bob Builder", // case-insensitive (locally when the server is not)
			"example.net":   "Carla Cruz",
			"0171 1234":     "Bob Builder", // digits of a number
			"construction":  "Bob Builder",
			"nobody at all": "",
		} {
			got, stopped, err := Search(ctx(), a, Query{Text: text})
			if err != nil || stopped {
				t.Fatalf("%q: %v", text, err)
			}
			var names []string
			for _, c := range got {
				names = append(names, c.Name)
			}
			if strings.Join(names, ",") != want {
				t.Fatalf("reject=%v %q: %v", reject, text, names)
			}
		}
	}
	got, stopped, err := Search(ctx(), a, Query{AddressBookID: bookID(mine), Limit: 1})
	if err != nil || !stopped || len(got) != 1 || got[0].Name != "Bob Builder" {
		t.Fatalf("limit %+v %v %v", got, stopped, err)
	}
	if _, _, err := Search(ctx(), a, Query{Limit: 201}); err == nil {
		t.Fatal("limit 201 accepted")
	}
	if ts.b.filtered == 0 {
		t.Fatal("the server filter was never used")
	}
}

func TestCreateUpdateDelete(t *testing.T) {
	ts := startServer(t)
	seed(t, ts)
	a := ts.account(testPass)
	id, etag, err := Create(ctx(), a, bookID(mine), ContactInput{
		Name:         "Eva Maria Example",
		Emails:       []Email{{Address: "eva@example.org", Type: "work"}},
		Phones:       []Phone{{Number: "+49 30 1234", Type: "cell"}},
		Organization: "Example; Ltd",
		Title:        "CTO",
		Addresses:    []Address{{Street: "Weg 2", City: "Köln", PostalCode: "50667", Country: "DE", Type: "work"}},
		Birthday:     "--12-24",
		Notes:        "Met at a conference,\nsecond line",
	})
	if err != nil {
		t.Fatal(err)
	}
	stored := ts.b.get(mine + objName(t, id))
	if stored == nil || stored.card.Value(vcard.FieldVersion) != "3.0" || stored.card.Value(vcard.FieldName) != "Example;Eva Maria;;;" ||
		stored.card.Value(vcard.FieldBirthday) != "--12-24" || stored.card.Value(vcard.FieldUID) == "" {
		t.Fatalf("stored %+v", stored)
	}
	c, err := Get(ctx(), a, id)
	if err != nil || c.ETag != etag || c.Name != "Eva Maria Example" || c.Organization != "Example, Ltd" || c.Emails[0] != (Email{"eva@example.org", "work"}) ||
		c.Phones[0] != (Phone{"+49 30 1234", "cell"}) || c.Addresses[0].City != "Köln" || c.Birthday != "--12-24" || c.Notes != "Met at a conference,\nsecond line" {
		t.Fatalf("created %+v %v", c, err)
	}
	for _, in := range []ContactInput{
		{},
		{Name: "x", Emails: []Email{{Address: "nope"}}},
		{Name: "x", Phones: []Phone{{Number: "1;2"}}},
		{Name: "x", Birthday: "1990-02-30"},
		{Name: "x", Birthday: "15.01.1990"},
		{Name: "x\ny"},
		{Name: "x", Emails: []Email{{Address: "a@b.org", Type: "wo rk"}}},
	} {
		var ie *InvalidError
		if _, _, err := Create(ctx(), a, bookID(mine), in); !errors.As(err, &ie) {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	if _, _, err := Create(ctx(), a, bookID(shared), ContactInput{Name: "x"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only = %v", err)
	}

	// Update a 3.0 card from another program: what OwnBridge does not
	// know stays.
	bid := objID(mine, "bob.vcf")
	bob, _ := Get(ctx(), a, bid)
	title, phones := "Chief", []Phone{{Number: "+49 171 7654321", Type: "cell"}}
	etag2, err := Update(ctx(), a, bid, bob.ETag, ContactPatch{Title: &title, Phones: &phones})
	if err != nil {
		t.Fatal(err)
	}
	card := ts.b.get(mine + "bob.vcf").card
	if card.Value("X-SOCIALPROFILE") != "https://example.org/bob" || card.Value(vcard.FieldPhoto) != "AAAA" || card.Value("X-ABLABEL") == "" ||
		card.Value(vcard.FieldName) != "Builder;Bob;;Dr.;" || card.Value(vcard.FieldVersion) != "3.0" || card.Value(vcard.FieldTitle) != "Chief" ||
		card.Get(vcard.FieldBirthday).Params.Get("X-APPLE-OMIT-YEAR") != "1604" {
		t.Fatalf("card after update %v", card)
	}
	if _, err := Update(ctx(), a, bid, bob.ETag, ContactPatch{Title: &title}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale etag = %v", err)
	}
	ts.b.mu.Lock()
	ts.b.onPut = func(path string) { ts.b.objs[path].etag = "elsewhere" }
	ts.b.mu.Unlock()
	if _, err := Update(ctx(), a, bid, etag2, ContactPatch{Title: &title}); !errors.Is(err, ErrConflict) {
		t.Fatalf("server conflict = %v", err)
	}

	// A 4.0 card stays 4.0.
	cid := objID(mine, "carla.vcf")
	carla, _ := Get(ctx(), a, cid)
	bday, name := "1985-03-01", "Carla C. Cruz"
	if _, err := Update(ctx(), a, cid, carla.ETag, ContactPatch{Birthday: &bday, Name: &name}); err != nil {
		t.Fatal(err)
	}
	card = ts.b.get(mine + "carla.vcf").card
	if card.Value(vcard.FieldVersion) != "4.0" || card.Value(vcard.FieldBirthday) != "19850301" || card.Value("X-CUSTOM") != "keep" ||
		card.Value(vcard.FieldFormattedName) != name || card.Value(vcard.FieldName) != "Cruz;Carla C.;;;" {
		t.Fatalf("4.0 card %v", card)
	}
	carla, _ = Get(ctx(), a, cid)
	if carla.Birthday != bday {
		t.Fatalf("birthday %q", carla.Birthday)
	}

	// Delete.
	if err := Delete(ctx(), a, id, "wrong"); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete conflict = %v", err)
	}
	if err := Delete(ctx(), a, id, etag); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ctx(), a, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted = %v", err)
	}
	if err := Delete(ctx(), a, objID(shared, "dora.vcf"), ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete read-only = %v", err)
	}
}

func objName(t *testing.T, id string) string {
	t.Helper()
	oid, err := davcore.Parse(id, false)
	if err != nil {
		t.Fatal(err)
	}
	return oid.Object
}

func TestCardVersion(t *testing.T) {
	v4 := carddav.AddressBook{SupportedAddressData: []carddav.AddressDataType{{ContentType: "text/vcard", Version: "4.0"}}}
	both := carddav.AddressBook{SupportedAddressData: []carddav.AddressDataType{{ContentType: "text/vcard", Version: "3.0"}, {ContentType: "text/vcard", Version: "4.0"}}}
	if cardVersion(&v4) != "4.0" || cardVersion(&both) != "3.0" || cardVersion(&carddav.AddressBook{}) != "3.0" {
		t.Fatal("versions")
	}
}

func TestErrorsHideSecrets(t *testing.T) {
	ts := startServer(t)
	_, err := AddressBooks(ctx(), ts.account("bad-"+testPass))
	if !errors.Is(err, ErrUnavailable) || remote.Code(err) != remote.CodeAuth || strings.Contains(err.Error(), testPass) {
		t.Fatalf("err = %v", err)
	}
	_, _, err = Search(ctx(), ts.account("bad-"+testPass), Query{Text: "x"})
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), testPass) {
		t.Fatalf("search err = %v", err)
	}
}

// FuzzVCard feeds malformed cards through reading and changing: no panics.
func FuzzVCard(f *testing.F) {
	for _, s := range []string{bob30, carla40, dora} {
		f.Add(strings.ReplaceAll(s, "\n", "\r\n"))
	}
	f.Add("BEGIN:VCARD\r\nN:;;;;;;;;\r\nADR:\\;\\;\\\r\nBDAY:--\r\nTEL;VALUE=uri:tel:\r\nEND:VCARD\r\n")
	f.Fuzz(func(t *testing.T, s string) {
		card, err := vcard.NewDecoder(strings.NewReader(s)).Decode()
		if err != nil || card == nil {
			return
		}
		ct, _ := toContact(card)
		_ = matches(card, ct, "a")
		_ = cardSize(card)
		name := "New Name"
		_ = apply(card, ContactPatch{Name: &name, Emails: &[]Email{{Address: "x@example.org"}}})
		_, _ = toContact(card)
	})
}
