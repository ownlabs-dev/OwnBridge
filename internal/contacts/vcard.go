package contacts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/ownlabs-dev/ownbridge/internal/calendar/davcore"
)

// Bounds of what may be written.
const (
	maxText   = 500
	maxNotes  = 100 << 10
	maxItems  = 50
	maxNumber = 64
)

const prodID = "-//OwnBridge//Contacts//EN"

// ContactInput is a new contact.
type ContactInput struct {
	Name         string
	Emails       []Email
	Phones       []Phone
	Organization string
	Title        string
	Addresses    []Address
	Birthday     string
	Notes        string
}

// ContactPatch changes the fields that are not nil.
type ContactPatch struct {
	Name         *string
	Emails       *[]Email
	Phones       *[]Phone
	Organization *string
	Title        *string
	Addresses    *[]Address
	Birthday     *string
	Notes        *string
}

// toContact reads the fields OwnBridge knows; ok is false for something
// that is no card.
func toContact(card vcard.Card) (ct Contact, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if card == nil {
		return Contact{}, false
	}
	ct.Name = strings.TrimSpace(card.PreferredValue(vcard.FieldFormattedName))
	if ct.Name == "" {
		if n := card.Get(vcard.FieldName); n != nil {
			p := splitStructured(n.Value)
			var parts []string
			for _, i := range []int{3, 1, 2, 0, 4} { // prefix given additional family suffix
				if i < len(p) && strings.TrimSpace(p[i]) != "" {
					parts = append(parts, strings.TrimSpace(p[i]))
				}
			}
			ct.Name = strings.Join(parts, " ")
		}
	}
	for _, f := range card[vcard.FieldEmail] {
		if v := strings.TrimSpace(f.Value); v != "" {
			ct.Emails = append(ct.Emails, Email{Address: strings.TrimPrefix(v, "mailto:"), Type: fieldType(f, "internet", "pref")})
		}
	}
	for _, f := range card[vcard.FieldTelephone] {
		v := strings.TrimSpace(f.Value)
		if len(v) > 4 && strings.EqualFold(v[:4], "tel:") {
			v = v[4:]
		}
		if v != "" {
			ct.Phones = append(ct.Phones, Phone{Number: v, Type: fieldType(f, "voice", "pref")})
		}
	}
	if f := card.Get(vcard.FieldOrganization); f != nil {
		var units []string
		for _, u := range splitStructured(f.Value) {
			if u = strings.TrimSpace(u); u != "" {
				units = append(units, u)
			}
		}
		ct.Organization = strings.Join(units, ", ")
	}
	ct.Title = strings.TrimSpace(card.PreferredValue(vcard.FieldTitle))
	for _, f := range card[vcard.FieldAddress] {
		p := splitStructured(f.Value)
		get := func(i int) string {
			if i < len(p) {
				return strings.TrimSpace(p[i])
			}
			return ""
		}
		street := get(2)
		if ext := get(1); ext != "" {
			street = strings.TrimSpace(street + "\n" + ext)
		}
		if po := get(0); po != "" && street == "" {
			street = po
		}
		ad := Address{Street: street, City: get(3), Region: get(4), PostalCode: get(5), Country: get(6), Type: fieldType(f, "pref")}
		if ad != (Address{Type: ad.Type}) {
			ct.Addresses = append(ct.Addresses, ad)
		}
	}
	if f := card.Get(vcard.FieldBirthday); f != nil {
		ct.Birthday = readBirthday(f)
	}
	var notes []string
	for _, f := range card[vcard.FieldNote] {
		if f.Value != "" {
			notes = append(notes, f.Value)
		}
	}
	ct.Notes = strings.Join(notes, "\n\n")
	return ct, true
}

// fieldType is the first TYPE of a field that is not in skip, lowercase.
func fieldType(f *vcard.Field, skip ...string) string {
	for _, t := range f.Params.Types() {
		for _, part := range strings.Split(t, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part == "" {
				continue
			}
			skipped := false
			for _, s := range skip {
				if part == s {
					skipped = true
				}
			}
			if !skipped {
				if part == "mobile" {
					part = "cell"
				}
				return part
			}
		}
	}
	return ""
}

// splitStructured splits a structured value at ";" that are not escaped.
func splitStructured(v string) []string {
	var parts []string
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		switch {
		case v[i] == '\\' && i+1 < len(v) && v[i+1] == ';':
			b.WriteByte(';')
			i++
		case v[i] == ';':
			parts = append(parts, b.String())
			b.Reset()
		default:
			b.WriteByte(v[i])
		}
	}
	return append(parts, b.String())
}

// component makes text safe for one part of a structured value.
func component(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), ";", ","), "\\", "/")
}

// readBirthday reads BDAY as YYYY-MM-DD or --MM-DD ("" if not a date).
func readBirthday(f *vcard.Field) string {
	v := strings.TrimSpace(f.Value)
	if i := strings.IndexByte(v, 'T'); i > 0 {
		v = v[:i]
	}
	omitYear := f.Params.Get("X-APPLE-OMIT-YEAR") != ""
	var y, m, d string
	switch {
	case len(v) == 10 && v[4] == '-' && v[7] == '-':
		y, m, d = v[:4], v[5:7], v[8:]
	case len(v) == 8 && !strings.HasPrefix(v, "--"):
		y, m, d = v[:4], v[4:6], v[6:]
	case len(v) == 7 && strings.HasPrefix(v, "--") && v[4] == '-':
		m, d = v[2:4], v[5:]
	case len(v) == 6 && strings.HasPrefix(v, "--"):
		m, d = v[2:4], v[4:]
	default:
		return ""
	}
	if omitYear {
		y = ""
	}
	return normBirthday(y, m, d)
}

func normBirthday(y, m, d string) string {
	if y == "" {
		t, err := time.Parse("2006-01-02", "2000-"+m+"-"+d) // a leap year
		if err != nil {
			return ""
		}
		return "--" + t.Format("01-02")
	}
	t, err := time.Parse("2006-01-02", y+"-"+m+"-"+d)
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// checkBirthday normalises input ("" stays "").
func checkBirthday(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	var b string
	switch {
	case len(s) == 10 && s[4] == '-' && s[7] == '-':
		b = normBirthday(s[:4], s[5:7], s[8:])
	case len(s) == 7 && strings.HasPrefix(s, "--") && s[4] == '-':
		b = normBirthday("", s[2:4], s[5:])
	}
	if b == "" || b != s {
		return "", davcore.Invalid("the birthday must be YYYY-MM-DD or --MM-DD")
	}
	return b, nil
}

func checkTextField(name, v string, max int) error {
	if len(v) > max {
		return davcore.Invalid("the %s is longer than %d bytes", name, max)
	}
	if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
		return davcore.Invalid("the %s is not valid text", name)
	}
	if name != "notes" && name != "street" && hasControl(v) {
		return davcore.Invalid("the %s must be one line", name)
	}
	return nil
}

func checkType(t string) error {
	if len(t) > 20 {
		return davcore.Invalid("the type %q is not valid", t[:20])
	}
	for _, r := range t {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-') {
			return davcore.Invalid("the type %q is not valid; use words like home, work or cell", t)
		}
	}
	return nil
}

func checkEmails(es []Email) error {
	if len(es) > maxItems {
		return davcore.Invalid("at most %d email addresses", maxItems)
	}
	for _, e := range es {
		a, err := mail.ParseAddress(e.Address)
		if err != nil || a.Address != e.Address || len(e.Address) > 254 {
			return davcore.Invalid("%q is not an email address", truncate(e.Address, 100))
		}
		if err := checkType(e.Type); err != nil {
			return err
		}
	}
	return nil
}

func checkPhones(ps []Phone) error {
	if len(ps) > maxItems {
		return davcore.Invalid("at most %d phone numbers", maxItems)
	}
	for _, p := range ps {
		n := strings.TrimSpace(p.Number)
		if n == "" || len(n) > maxNumber || hasControl(n) || strings.ContainsAny(n, ";,\\") {
			return davcore.Invalid("%q is not a phone number", truncate(p.Number, 100))
		}
		if err := checkType(p.Type); err != nil {
			return err
		}
	}
	return nil
}

func checkAddresses(as []Address) error {
	if len(as) > maxItems {
		return davcore.Invalid("at most %d addresses", maxItems)
	}
	for _, a := range as {
		for name, v := range map[string]string{"street": a.Street, "city": a.City, "region": a.Region, "postal code": a.PostalCode, "country": a.Country} {
			if err := checkTextField(name, v, maxText); err != nil {
				return err
			}
		}
		if err := checkType(a.Type); err != nil {
			return err
		}
	}
	return nil
}

func typed(value, t string, v4 bool) *vcard.Field {
	f := &vcard.Field{Value: value, Params: vcard.Params{}}
	if t != "" {
		if v4 {
			f.Params.Set(vcard.ParamType, strings.ToLower(t))
		} else {
			f.Params.Set(vcard.ParamType, strings.ToUpper(t))
		}
	}
	return f
}

// setName sets FN and an N derived from it: the last word is the
// family name.
func setName(card vcard.Card, name string) {
	name = strings.TrimSpace(name)
	card.SetValue(vcard.FieldFormattedName, name)
	words := strings.Fields(name)
	n := &vcard.Name{}
	switch len(words) {
	case 0:
	case 1:
		n.GivenName = component(words[0])
	default:
		n.FamilyName = component(words[len(words)-1])
		n.GivenName = component(strings.Join(words[:len(words)-1], " "))
	}
	card.SetName(n)
}

func setEmails(card vcard.Card, es []Email, v4 bool) {
	delete(card, vcard.FieldEmail)
	for _, e := range es {
		f := typed(e.Address, e.Type, v4)
		if !v4 {
			f.Params.Add(vcard.ParamType, "INTERNET")
		}
		card.Add(vcard.FieldEmail, f)
	}
}

func setPhones(card vcard.Card, ps []Phone, v4 bool) {
	delete(card, vcard.FieldTelephone)
	for _, p := range ps {
		card.Add(vcard.FieldTelephone, typed(strings.TrimSpace(p.Number), p.Type, v4))
	}
}

func setAddresses(card vcard.Card, as []Address, v4 bool) {
	delete(card, vcard.FieldAddress)
	for _, a := range as {
		street := strings.Join(strings.Fields(strings.ReplaceAll(a.Street, "\n", ", ")), " ")
		v := strings.Join([]string{"", "", component(street), component(a.City), component(a.Region), component(a.PostalCode), component(a.Country)}, ";")
		card.Add(vcard.FieldAddress, typed(v, a.Type, v4))
	}
}

func setOrDel(card vcard.Card, key, v string) {
	if strings.TrimSpace(v) == "" {
		delete(card, key)
		return
	}
	card.SetValue(key, v)
}

func setBirthday(card vcard.Card, b string, v4 bool) {
	delete(card, vcard.FieldBirthday)
	if b == "" {
		return
	}
	val := b
	if v4 {
		if strings.HasPrefix(b, "--") {
			val = "--" + strings.ReplaceAll(b[2:], "-", "")
		} else {
			val = strings.ReplaceAll(b, "-", "")
		}
	}
	card.SetValue(vcard.FieldBirthday, val)
}

func isV4(card vcard.Card) bool {
	return strings.HasPrefix(strings.TrimSpace(card.Value(vcard.FieldVersion)), "4")
}

func touch(card vcard.Card) {
	card.SetValue(vcard.FieldRevision, time.Now().UTC().Format("20060102T150405Z"))
}

// apply sets the patched fields of card after checking them.
func apply(card vcard.Card, p ContactPatch) error {
	v4 := isV4(card)
	if p.Name != nil {
		if strings.TrimSpace(*p.Name) == "" {
			return davcore.Invalid("the name must not be empty")
		}
		if err := checkTextField("name", *p.Name, maxText); err != nil {
			return err
		}
	}
	for name, v := range map[string]*string{"organization": p.Organization, "title": p.Title} {
		if v != nil {
			if err := checkTextField(name, *v, maxText); err != nil {
				return err
			}
		}
	}
	if p.Notes != nil {
		if err := checkTextField("notes", *p.Notes, maxNotes); err != nil {
			return err
		}
	}
	if p.Emails != nil {
		if err := checkEmails(*p.Emails); err != nil {
			return err
		}
	}
	if p.Phones != nil {
		if err := checkPhones(*p.Phones); err != nil {
			return err
		}
	}
	if p.Addresses != nil {
		if err := checkAddresses(*p.Addresses); err != nil {
			return err
		}
	}
	var bday string
	if p.Birthday != nil {
		b, err := checkBirthday(*p.Birthday)
		if err != nil {
			return err
		}
		bday = b
	}
	if p.Name != nil {
		setName(card, *p.Name)
	}
	if p.Emails != nil {
		setEmails(card, *p.Emails, v4)
	}
	if p.Phones != nil {
		setPhones(card, *p.Phones, v4)
	}
	if p.Organization != nil {
		setOrDel(card, vcard.FieldOrganization, component(*p.Organization))
	}
	if p.Title != nil {
		setOrDel(card, vcard.FieldTitle, strings.TrimSpace(*p.Title))
	}
	if p.Addresses != nil {
		setAddresses(card, *p.Addresses, v4)
	}
	if p.Birthday != nil {
		setBirthday(card, bday, v4)
	}
	if p.Notes != nil {
		setOrDel(card, vcard.FieldNote, *p.Notes)
	}
	touch(card)
	return nil
}

// Create stores a new contact and returns its id and etag. The card is
// vCard 3.0 unless the address book only takes 4.0.
func Create(ctx context.Context, a Account, bookID string, in ContactInput) (id, etag string, err error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return "", "", err
	}
	path, err := collection(ctx, s, c, bookID)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(in.Name) == "" {
		return "", "", davcore.Invalid("the name is missing")
	}
	books, err := findBooks(ctx, s, c)
	if err != nil {
		return "", "", err
	}
	var book *carddav.AddressBook
	for i := range books {
		if books[i].Path == path {
			book = &books[i]
		}
	}
	if book == nil {
		return "", "", ErrNotFound
	}
	if book.ReadOnly {
		return "", "", ErrReadOnly
	}
	version := cardVersion(book)
	uid := newUID()
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, version)
	card.SetValue(vcard.FieldProductID, prodID)
	card.SetValue(vcard.FieldUID, uid)
	p := ContactPatch{Name: &in.Name, Emails: &in.Emails, Phones: &in.Phones, Organization: &in.Organization,
		Title: &in.Title, Addresses: &in.Addresses, Birthday: &in.Birthday, Notes: &in.Notes}
	if err := apply(card, p); err != nil {
		return "", "", err
	}
	oid := davcore.ID{Account: a.Address, Collection: path, Object: uid + ".vcf"}
	etag, err = put(ctx, s, c, oid, card, webdav.ConditionalMatch("*"), "")
	if err != nil {
		return "", "", err
	}
	return oid.String(), etag, nil
}

// Update changes a contact when its etag is still etag. Properties
// OwnBridge does not know stay as they are.
func Update(ctx context.Context, a Account, id, etag string, p ContactPatch) (newEtag string, err error) {
	s, c, err := open(ctx, a)
	if err != nil {
		return "", err
	}
	oid, err := object(ctx, s, c, id)
	if err != nil {
		return "", err
	}
	if err := checkEtag(etag); err != nil {
		return "", err
	}
	card, current, err := fetch(ctx, s, c, oid)
	if err != nil {
		return "", err
	}
	if current != "" && current != etag {
		return "", ErrConflict
	}
	if card.Get(vcard.FieldVersion) == nil {
		card.SetValue(vcard.FieldVersion, "3.0")
	}
	if err := apply(card, p); err != nil {
		return "", err
	}
	return put(ctx, s, c, oid, card, "", etag)
}

// cardVersion is the vCard version to write: 3.0 (understood by every
// server) unless the address book takes only 4.0.
func cardVersion(book *carddav.AddressBook) string {
	if !book.SupportsAddressData(vcard.MIMEType, "3.0") && book.SupportsAddressData(vcard.MIMEType, "4.0") {
		return "4.0"
	}
	return "3.0"
}

func put(ctx context.Context, s *davcore.Session, c *carddav.Client, oid davcore.ID, card vcard.Card, noneMatch webdav.ConditionalMatch, etag string) (string, error) {
	if cardSize(card) > MaxObjectBytes {
		return "", davcore.Invalid("the contact would be larger than %d bytes", MaxObjectBytes)
	}
	opts := &carddav.PutAddressObjectOptions{IfNoneMatch: noneMatch}
	if etag != "" {
		opts.IfMatch = webdav.ConditionalMatch(strconv.Quote(etag))
	}
	ao, err := c.PutAddressObject(ctx, oid.Path(), card, opts)
	if err != nil {
		return "", s.Classify(err, true)
	}
	if ao.ETag != "" {
		return ao.ETag, nil
	}
	got, err := c.GetAddressObject(ctx, oid.Path())
	if err != nil {
		return "", s.Classify(err, false)
	}
	return got.ETag, nil
}

func newUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

type countWriter struct{ n, limit int }

var errTooLarge = errors.New("too large")

func (w *countWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	if w.n > w.limit {
		return 0, errTooLarge
	}
	return len(p), nil
}

// cardSize is the encoded size of card (more than MaxObjectBytes when
// larger).
func cardSize(card vcard.Card) (n int) {
	defer func() {
		if recover() != nil {
			n = MaxObjectBytes + 1
		}
	}()
	w := &countWriter{limit: MaxObjectBytes}
	if err := vcard.NewEncoder(w).Encode(card); errors.Is(err, errTooLarge) {
		return MaxObjectBytes + 1
	}
	return w.n
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
