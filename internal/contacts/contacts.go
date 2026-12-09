// Package contacts has the contact operations of OwnBridge over CardDAV:
// listing address books, searching, reading, creating, changing and
// deleting contacts. It checks no rights: the caller (internal/control)
// decides what an actor may do.
//
// Everything from the server is untrusted: cards larger than
// MaxObjectBytes are skipped and at most MaxObjects cards of one answer
// are looked at. Malformed data never panics.
package contacts

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
)

// Account is the account the operations work on.
type Account = davcore.Account

// InvalidError is input that cannot be used.
type InvalidError = davcore.InvalidError

// UnavailableError is a failed connection or unexpected answer; it is
// ErrUnavailable and keeps the remote error code.
type UnavailableError = davcore.UnavailableError

// Errors.
var (
	ErrNotFound    = davcore.ErrNotFound
	ErrConflict    = davcore.ErrConflict // 412 or etag mismatch: read it again
	ErrReadOnly    = davcore.ErrReadOnly
	ErrUnavailable = davcore.ErrUnavailable
)

// Limits.
const (
	MaxObjectBytes = 1 << 20
	MaxObjects     = 5000
	DefaultLimit   = 50
	MaxLimit       = 200
)

// AddressBook is one address book of an account.
type AddressBook struct {
	ID          string
	Name        string
	Description string
	ReadOnly    bool
}

// Email is an address with its type ("home", "work", … or "").
type Email struct {
	Address string
	Type    string
}

// Phone is a number with its type ("cell", "home", "work", … or "").
type Phone struct {
	Number string
	Type   string
}

// Address is a postal address.
type Address struct {
	Street, City, Region, PostalCode, Country string
	Type                                      string
}

// Contact is one card.
type Contact struct {
	ID            string
	AddressBookID string
	Name          string
	Emails        []Email
	Phones        []Phone
	Organization  string
	Title         string
	Addresses     []Address
	Birthday      string // YYYY-MM-DD, or --MM-DD without a year
	Notes         string
	ETag          string
}

// Query is a search. Text is looked for in names, email addresses,
// phone numbers and organisations, case-insensitively; "" lists all.
type Query struct {
	AddressBookID string // "" for all address books of the account
	Text          string
	Limit         int // ≤ MaxLimit; 0 means DefaultLimit
}

func open(ctx context.Context, a Account) (*davcore.Session, *carddav.Client, error) {
	s, err := davcore.Open(ctx, a, davcore.Contacts)
	if err != nil {
		return nil, nil, err
	}
	c, err := s.DAV.CardDAV(s.Endpoint())
	if err != nil {
		return nil, nil, s.Classify(err, false)
	}
	return s, c, nil
}

// findBooks lists the address books in the home. They are remembered as
// the collections ids may name.
func findBooks(ctx context.Context, s *davcore.Session, c *carddav.Client) ([]carddav.AddressBook, error) {
	books, err := c.FindAddressBooks(ctx, s.HomePath)
	if err != nil && books == nil {
		return nil, s.Classify(err, false)
	}
	out := []carddav.AddressBook{}
	paths := []string{}
	for _, b := range books {
		if davcore.ValidCollection(b.Path) && s.Owns(b.Path) {
			out = append(out, b)
			paths = append(paths, b.Path)
		}
	}
	s.Remember(paths)
	return out, nil
}

// isBook tells whether path is an address book of the session's account,
// as the server lists it. A home may be "/" or a base shared with
// calendars: an id naming a calendar, the home or any other collection
// is refused.
func isBook(ctx context.Context, s *davcore.Session, c *carddav.Client, path string) error {
	ok, err := s.Listed(ctx, path, func(ctx context.Context) ([]string, error) {
		books, err := findBooks(ctx, s, c)
		paths := make([]string, 0, len(books))
		for _, b := range books {
			paths = append(paths, b.Path)
		}
		return paths, err
	})
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// AddressBooks lists the account's address books.
func AddressBooks(ctx context.Context, a Account) ([]AddressBook, error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return nil, err
	}
	books, err := findBooks(ctx, s, c)
	if err != nil {
		return nil, err
	}
	out := []AddressBook{}
	for _, b := range books {
		out = append(out, AddressBook{
			ID:          davcore.FormatCollection(a.Address, b.Path),
			Name:        b.Name,
			Description: b.Description,
			ReadOnly:    b.ReadOnly,
		})
	}
	return out, nil
}

func collection(ctx context.Context, s *davcore.Session, c *carddav.Client, id string) (string, error) {
	acct, path, err := davcore.ParseCollection(id)
	if err != nil {
		return "", err
	}
	if !davcore.SameAccount(acct, s.Account.Address) {
		return "", ErrNotFound
	}
	if err := isBook(ctx, s, c, path); err != nil {
		return "", err
	}
	return path, nil
}

// object reads a contact id of the session's account. The name is one
// path segment (Parse checks it) in an address book of the account.
func object(ctx context.Context, s *davcore.Session, c *carddav.Client, id string) (davcore.ID, error) {
	oid, err := davcore.Parse(id, false)
	if err != nil {
		return davcore.ID{}, err
	}
	if !davcore.SameAccount(oid.Account, s.Account.Address) {
		return davcore.ID{}, ErrNotFound
	}
	if err := isBook(ctx, s, c, oid.Collection); err != nil {
		return davcore.ID{}, err
	}
	return oid, nil
}

// Search finds contacts, sorted by name. stopped tells that a limit cut
// the result.
func Search(ctx context.Context, a Account, q Query) (contacts []Contact, stopped bool, err error) {
	if q.Limit < 0 || q.Limit > MaxLimit {
		return nil, false, davcore.Invalid("limit must be between 1 and %d", MaxLimit)
	}
	if len(q.Text) > 200 {
		return nil, false, davcore.Invalid("the search text is too long")
	}
	limit := q.Limit
	if limit == 0 {
		limit = DefaultLimit
	}
	s, c, err := open(ctx, a)
	if err != nil {
		return nil, false, err
	}
	var paths []string
	if q.AddressBookID != "" {
		p, err := collection(ctx, s, c, q.AddressBookID)
		if err != nil {
			return nil, false, err
		}
		paths = []string{p}
	} else {
		books, err := findBooks(ctx, s, c)
		if err != nil {
			return nil, false, err
		}
		for _, b := range books {
			paths = append(paths, b.Path)
		}
	}
	text := strings.TrimSpace(q.Text)
	contacts = []Contact{}
	for _, path := range paths {
		objs, err := query(ctx, c, path, text)
		if err != nil {
			return nil, false, s.Classify(err, false)
		}
		if len(objs) >= MaxObjects {
			objs, stopped = objs[:MaxObjects], true
		}
		for _, o := range objs {
			if o.Card == nil || o.ContentLength > MaxObjectBytes || cardSize(o.Card) > MaxObjectBytes {
				continue
			}
			_, name, ok := davcore.SplitPath(o.Path)
			if !ok {
				continue
			}
			ct, ok := toContact(o.Card)
			if !ok || (text != "" && !matches(o.Card, ct, text)) {
				continue
			}
			oid := davcore.ID{Account: a.Address, Collection: path, Object: name}
			ct.ID, ct.AddressBookID, ct.ETag = oid.String(), oid.CollectionID(), o.ETag
			contacts = append(contacts, ct)
		}
	}
	sort.SliceStable(contacts, func(i, j int) bool {
		return strings.ToLower(contacts[i].Name) < strings.ToLower(contacts[j].Name)
	})
	if len(contacts) > limit {
		contacts, stopped = contacts[:limit], true
	}
	return contacts, stopped, nil
}

// query asks the server for the cards matching text (all for ""). When
// the server refuses the filter, all cards are fetched (the caller
// filters them).
func query(ctx context.Context, c *carddav.Client, path, text string) ([]carddav.AddressObject, error) {
	all := &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
		FilterTest:  carddav.FilterAllOf, // no filters: every card
		Limit:       MaxObjects,
	}
	// Numbers are written in many ways ("0171 123", "+49 171-123"): the
	// server cannot match them, so they are compared locally.
	if text == "" || phoneLike(text) {
		return queryList(ctx, c, path, all)
	}
	q := &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
		FilterTest:  carddav.FilterAnyOf,
		Limit:       MaxObjects,
	}
	for _, name := range []string{vcard.FieldFormattedName, vcard.FieldEmail, vcard.FieldTelephone, vcard.FieldOrganization} {
		q.PropFilters = append(q.PropFilters, carddav.PropFilter{
			Name:        name,
			TextMatches: []carddav.TextMatch{{Text: text, MatchType: carddav.MatchContains}},
		})
	}
	objs, err := queryList(ctx, c, path, q)
	if err == nil {
		return objs, nil
	}
	switch st := dav.HTTPStatus(err); st {
	case 0, 401, 404:
		return nil, err
	}
	return queryList(ctx, c, path, all)
}

func queryList(ctx context.Context, c *carddav.Client, path string, q *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	objs, err := c.QueryAddressBook(ctx, path, q)
	// A list with an error: cards that could not be read are left out.
	if err != nil && objs == nil {
		return nil, err
	}
	return objs, nil
}

// matches looks for text in names, addresses, numbers and organisation.
func matches(card vcard.Card, ct Contact, text string) bool {
	t := strings.ToLower(text)
	fields := []string{ct.Name, ct.Organization}
	if n := card.Get(vcard.FieldName); n != nil {
		fields = append(fields, strings.Join(splitStructured(n.Value), " "))
	}
	for _, e := range ct.Emails {
		fields = append(fields, e.Address)
	}
	for _, p := range ct.Phones {
		fields = append(fields, p.Number)
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), t) {
			return true
		}
	}
	// Phone numbers by their digits ("0171 123" finds "+49 171 123…").
	if d := strings.TrimLeft(digits(text), "0"); len(d) >= 3 {
		for _, p := range ct.Phones {
			if strings.Contains(digits(p.Number), d) {
				return true
			}
		}
	}
	return false
}

// phoneLike: at least three digits and only characters of numbers.
func phoneLike(s string) bool {
	return len(digits(s)) >= 3 && strings.Trim(s, "0123456789 +-()/.") == ""
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// Get reads one contact.
func Get(ctx context.Context, a Account, id string) (Contact, error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return Contact{}, err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return Contact{}, err
	}
	card, etag, err := fetch(ctx, s, c, oid)
	if err != nil {
		return Contact{}, err
	}
	ct, ok := toContact(card)
	if !ok {
		return Contact{}, ErrNotFound
	}
	ct.ID, ct.AddressBookID, ct.ETag = oid.String(), oid.CollectionID(), etag
	return ct, nil
}

func fetch(ctx context.Context, s *davcore.Session, c *carddav.Client, oid davcore.ID) (vcard.Card, string, error) {
	ao, err := c.GetAddressObject(ctx, oid.Path())
	if err != nil {
		// Something else than a vCard (an event, a collection's page).
		if strings.HasPrefix(err.Error(), "carddav: expected Content-Type") {
			return nil, "", ErrNotFound
		}
		return nil, "", s.Classify(err, false)
	}
	// Only a vCard is a contact (the client checks the media type and
	// the BEGIN:VCARD); never an event or anything else at that address.
	if len(ao.Card) == 0 {
		return nil, "", ErrNotFound
	}
	if ao.ContentLength > MaxObjectBytes || cardSize(ao.Card) > MaxObjectBytes {
		return nil, "", davcore.Invalid("the contact is larger than %d bytes", MaxObjectBytes)
	}
	return ao.Card, ao.ETag, nil
}

// Delete removes a contact. With an etag it is removed only while it is
// unchanged. The card is read first and must be a contact; the delete is
// conditional on the etag read (never a blind delete of whatever is at
// the address).
func Delete(ctx context.Context, a Account, id, etag string) error {
	s, c, err := open(ctx, a)
	if err != nil {
		return err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return err
	}
	if etag != "" {
		if err := checkEtag(etag); err != nil {
			return err
		}
	}
	_, current, err := fetch(ctx, s, c, oid)
	if err != nil {
		return err
	}
	if etag != "" && current != "" && current != etag {
		return ErrConflict
	}
	match := etag
	if match == "" {
		match = current
	}
	if match == "" {
		return davcore.Invalid("the server names no version of this contact, so it cannot be deleted safely")
	}
	opts := &webdav.RemoveAllOptions{IfMatch: webdav.ConditionalMatch(strconv.Quote(match))}
	if err := c.RemoveAll(ctx, oid.Path(), opts); err != nil {
		return s.Classify(err, true)
	}
	return nil
}

func checkEtag(etag string) error {
	if etag == "" || len(etag) > 1024 || strings.ContainsAny(etag, "\"\r\n\x00") {
		return davcore.Invalid("the etag is missing or not valid; read the contact again")
	}
	return nil
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}
