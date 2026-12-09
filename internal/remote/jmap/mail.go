package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

var (
	usingMail       = []string{CapMail}
	usingSubmission = []string{CapMail, CapSubmission}
	usingVacation   = []string{CapVacationResponse}
	usingQuota      = []string{CapQuota}
)

// MaxMailboxes is the most mailboxes read; a server listing more is
// refused (as imap.MaxListed).
var MaxMailboxes = 10000

// Keywords of RFC 8621 4.1.1.
const (
	KeywordSeen      = "$seen"
	KeywordFlagged   = "$flagged"
	KeywordDraft     = "$draft"
	KeywordAnswered  = "$answered"
	KeywordForwarded = "$forwarded"
)

// ---- Mailbox ----

// Mailbox is a folder (RFC 8621 2).
type Mailbox struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	ParentID      string         `json:"parentId"`
	Role          string         `json:"role"` // "inbox", "drafts", "sent", "trash", "junk", "archive", … or ""
	SortOrder     int            `json:"sortOrder"`
	TotalEmails   int            `json:"totalEmails"`
	UnreadEmails  int            `json:"unreadEmails"`
	TotalThreads  int            `json:"totalThreads"`
	UnreadThreads int            `json:"unreadThreads"`
	MyRights      *MailboxRights `json:"myRights"`
	IsSubscribed  bool           `json:"isSubscribed"`
}

// MailboxRights are the rights of the signed-in user on a mailbox.
type MailboxRights struct {
	MayReadItems   bool `json:"mayReadItems"`
	MayAddItems    bool `json:"mayAddItems"`
	MayRemoveItems bool `json:"mayRemoveItems"`
	MaySetSeen     bool `json:"maySetSeen"`
	MaySetKeywords bool `json:"maySetKeywords"`
	MayCreateChild bool `json:"mayCreateChild"`
	MayRename      bool `json:"mayRename"`
	MayDelete      bool `json:"mayDelete"`
	MaySubmit      bool `json:"maySubmit"`
}

// Mailboxes returns all mailboxes of the account.
func (c *Client) Mailboxes(ctx context.Context, accountID string) ([]Mailbox, error) {
	list, _, _, err := getObjects[Mailbox](ctx, c, usingMail, "Mailbox/get", accountID, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(list) > MaxMailboxes {
		return nil, remote.Fail(remote.CodeTooLarge, "the server lists too many folders")
	}
	return list, nil
}

// MailboxByRole returns the id of the first mailbox with role ("" when
// there is none).
func MailboxByRole(boxes []Mailbox, role string) string {
	for _, b := range boxes {
		if b.Role == role {
			return b.ID
		}
	}
	return ""
}

// CreateMailbox creates a mailbox below parentID ("" = top level) and
// returns its id.
func (c *Client) CreateMailbox(ctx context.Context, accountID, name, parentID string) (string, error) {
	box := map[string]any{"name": name, "parentId": nil, "isSubscribed": true}
	if parentID != "" {
		box["parentId"] = parentID
	}
	r, err := c.setObjects(ctx, usingMail, "Mailbox/set", accountID, setArgs{Create: map[string]any{"m": box}})
	if err := one(r, err); err != nil {
		return "", err
	}
	id := r.CreatedID("m")
	if id == "" {
		return "", remote.Fail(remote.CodeProtocol, "the server did not say which folder it created")
	}
	return id, nil
}

// RenameMailbox renames a mailbox (and moves it below parentID when
// move is set; "" = top level).
func (c *Client) RenameMailbox(ctx context.Context, accountID, id, name string, move bool, parentID string) error {
	patch := map[string]any{"name": name}
	if move {
		patch["parentId"] = nil
		if parentID != "" {
			patch["parentId"] = parentID
		}
	}
	r, err := c.setObjects(ctx, usingMail, "Mailbox/set", accountID, setArgs{Update: map[string]map[string]any{id: patch}})
	return one(r, err)
}

// DestroyMailbox deletes a mailbox. With removeEmails its messages that
// are in no other mailbox are deleted too; without, a mailbox holding
// messages is refused (SetMailboxHasEmail).
func (c *Client) DestroyMailbox(ctx context.Context, accountID, id string, removeEmails bool) error {
	r, err := c.setObjects(ctx, usingMail, "Mailbox/set", accountID, setArgs{
		Destroy: []string{id},
		Extra:   map[string]any{"onDestroyRemoveEmails": removeEmails},
	})
	return one(r, err)
}

// ---- Email ----

// EmailAddress is a name and an address.
type EmailAddress struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// BodyPart is one part of a message's structure (RFC 8621 4.1.4).
type BodyPart struct {
	PartID      string     `json:"partId"`
	BlobID      string     `json:"blobId"`
	Size        int64      `json:"size"`
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Charset     string     `json:"charset"`
	Disposition string     `json:"disposition"`
	CID         string     `json:"cid"`
	Location    string     `json:"location"`
	SubParts    []BodyPart `json:"subParts"`
}

// BodyValue is the decoded text of a text part.
type BodyValue struct {
	Value             string `json:"value"`
	IsEncodingProblem bool   `json:"isEncodingProblem"`
	IsTruncated       bool   `json:"isTruncated"`
}

// EmailHeader is one raw header field.
type EmailHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Email is a message (RFC 8621 4.1). Only the properties asked for are
// filled.
type Email struct {
	ID            string               `json:"id"`
	BlobID        string               `json:"blobId"`
	ThreadID      string               `json:"threadId"`
	MailboxIDs    map[string]bool      `json:"mailboxIds"`
	Keywords      map[string]bool      `json:"keywords"`
	Size          int64                `json:"size"`
	ReceivedAt    time.Time            `json:"receivedAt"`
	MessageID     []string             `json:"messageId"`
	InReplyTo     []string             `json:"inReplyTo"`
	References    []string             `json:"references"`
	Sender        []EmailAddress       `json:"sender"`
	From          []EmailAddress       `json:"from"`
	To            []EmailAddress       `json:"to"`
	Cc            []EmailAddress       `json:"cc"`
	Bcc           []EmailAddress       `json:"bcc"`
	ReplyTo       []EmailAddress       `json:"replyTo"`
	Subject       string               `json:"subject"`
	SentAt        *time.Time           `json:"sentAt"`
	HasAttachment bool                 `json:"hasAttachment"`
	Preview       string               `json:"preview"`
	BodyStructure *BodyPart            `json:"bodyStructure"`
	BodyValues    map[string]BodyValue `json:"bodyValues"`
	TextBody      []BodyPart           `json:"textBody"`
	HTMLBody      []BodyPart           `json:"htmlBody"`
	Attachments   []BodyPart           `json:"attachments"`
	Headers       []EmailHeader        `json:"headers"`
	// Header holds the "header:…" properties asked for, by property name
	// (e.g. "header:List-Unsubscribe:asURLs"), as the server sent them.
	Header map[string]json.RawMessage `json:"-"`
}

// UnmarshalJSON reads the properties and keeps "header:…" ones apart.
func (e *Email) UnmarshalJSON(b []byte) error {
	type plain Email
	if err := json.Unmarshal(b, (*plain)(e)); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for k, v := range all {
		if strings.HasPrefix(k, "header:") {
			if e.Header == nil {
				e.Header = map[string]json.RawMessage{}
			}
			e.Header[k] = v
		}
	}
	return nil
}

// Properties for Email/get.
var (
	// EmailListProperties are what a list of messages shows.
	EmailListProperties = []string{"id", "blobId", "threadId", "mailboxIds", "keywords", "size", "receivedAt",
		"messageId", "inReplyTo", "references", "from", "to", "cc", "replyTo", "subject", "sentAt",
		"hasAttachment", "preview"}
	// EmailFullProperties add the structure, the text and the header
	// fields that reading and replying need.
	EmailFullProperties = append(append([]string{}, EmailListProperties...),
		"sender", "bcc", "bodyStructure", "bodyValues", "textBody", "htmlBody", "attachments",
		"header:List-Unsubscribe:asURLs", "header:List-Id:asText", "header:Auto-Submitted:asText")
)

// EmailGet are the arguments of GetEmails.
type EmailGet struct {
	IDs        []string
	Properties []string // nil = EmailListProperties
	// BodyProperties of the parts (nil = the server's default).
	BodyProperties      []string
	FetchTextBodyValues bool
	FetchHTMLBodyValues bool
	FetchAllBodyValues  bool
	// MaxBodyValueBytes cuts each body value (0 = no limit; the response
	// cap still applies).
	MaxBodyValueBytes int
}

// GetEmails reads messages; ids not found are returned apart.
func (c *Client) GetEmails(ctx context.Context, accountID string, g EmailGet) ([]Email, []string, error) {
	props := g.Properties
	if props == nil {
		props = EmailListProperties
	}
	extra := map[string]any{}
	if g.BodyProperties != nil {
		extra["bodyProperties"] = g.BodyProperties
	}
	if g.FetchTextBodyValues {
		extra["fetchTextBodyValues"] = true
	}
	if g.FetchHTMLBodyValues {
		extra["fetchHTMLBodyValues"] = true
	}
	if g.FetchAllBodyValues {
		extra["fetchAllBodyValues"] = true
	}
	if g.MaxBodyValueBytes > 0 {
		extra["maxBodyValueBytes"] = g.MaxBodyValueBytes
	}
	ids := g.IDs
	if ids == nil {
		ids = []string{}
	}
	list, notFound, _, err := getObjects[Email](ctx, c, usingMail, "Email/get", accountID, ids, props, extra)
	return list, notFound, err
}

// EmailFilter is a FilterCondition of Email/query (RFC 8621 4.4.1).
// Empty fields are left out.
type EmailFilter struct {
	InMailbox          string   `json:"inMailbox,omitempty"`
	InMailboxOtherThan []string `json:"inMailboxOtherThan,omitempty"`
	Before             *UTCDate `json:"before,omitempty"`
	After              *UTCDate `json:"after,omitempty"`
	MinSize            int64    `json:"minSize,omitempty"`
	MaxSize            int64    `json:"maxSize,omitempty"`
	HasKeyword         string   `json:"hasKeyword,omitempty"`
	NotKeyword         string   `json:"notKeyword,omitempty"`
	HasAttachment      *bool    `json:"hasAttachment,omitempty"`
	Text               string   `json:"text,omitempty"`
	From               string   `json:"from,omitempty"`
	To                 string   `json:"to,omitempty"`
	Cc                 string   `json:"cc,omitempty"`
	Bcc                string   `json:"bcc,omitempty"`
	Subject            string   `json:"subject,omitempty"`
	Body               string   `json:"body,omitempty"`
	Header             []string `json:"header,omitempty"`
}

// FilterOperator combines filters: Operator is "AND", "OR" or "NOT";
// Conditions are EmailFilter or FilterOperator values.
type FilterOperator struct {
	Operator   string `json:"operator"`
	Conditions []any  `json:"conditions"`
}

// Comparator is one sort criterion.
type Comparator struct {
	Property    string `json:"property"`
	IsAscending bool   `json:"isAscending"`
	Keyword     string `json:"keyword,omitempty"`
}

// EmailQuery are the arguments of QueryEmails. Threads are never
// collapsed.
type EmailQuery struct {
	Filter         any          // EmailFilter, FilterOperator or nil
	Sort           []Comparator // nil = receivedAt, newest first
	Position       int
	Anchor         string
	AnchorOffset   int
	Limit          int // 0 = the server's default
	CalculateTotal bool
}

// QueryResult is the answer of a /query.
type QueryResult struct {
	QueryState          string   `json:"queryState"`
	CanCalculateChanges bool     `json:"canCalculateChanges"`
	Position            int      `json:"position"`
	IDs                 []string `json:"ids"`
	Total               *int     `json:"total"`
	Limit               *int     `json:"limit"`
}

func (q EmailQuery) args(accountID string) map[string]any {
	sort := q.Sort
	if sort == nil {
		sort = []Comparator{{Property: "receivedAt", IsAscending: false}}
	}
	a := map[string]any{"accountId": accountID, "sort": sort, "collapseThreads": false}
	if q.Filter != nil {
		a["filter"] = q.Filter
	}
	if q.Anchor != "" {
		a["anchor"] = q.Anchor
		a["anchorOffset"] = q.AnchorOffset
	} else if q.Position != 0 {
		a["position"] = q.Position
	}
	if q.Limit > 0 {
		a["limit"] = q.Limit
	}
	if q.CalculateTotal {
		a["calculateTotal"] = true
	}
	return a
}

// QueryEmails searches messages.
func (c *Client) QueryEmails(ctx context.Context, accountID string, q EmailQuery) (*QueryResult, error) {
	var r QueryResult
	if err := c.call(ctx, usingMail, "Email/query", q.args(accountID), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// QueryAndGetEmails searches and reads the found messages in one request
// (Email/get refers to the query's ids).
func (c *Client) QueryAndGetEmails(ctx context.Context, accountID string, q EmailQuery, properties []string) (*QueryResult, []Email, error) {
	if properties == nil {
		properties = EmailListProperties
	}
	resp, err := c.Do(ctx, usingMail,
		Invocation{Name: "Email/query", Args: q.args(accountID), ID: "q"},
		Invocation{Name: "Email/get", Args: map[string]any{
			"accountId":  accountID,
			"#ids":       Ref("q", "Email/query", "/ids"),
			"properties": properties,
		}, ID: "g"},
	)
	if err != nil {
		return nil, nil, err
	}
	var qr QueryResult
	m, err := resp.Get("q", "Email/query")
	if err != nil {
		return nil, nil, err
	}
	if err := m.Decode(&qr); err != nil {
		return nil, nil, err
	}
	m, err = resp.Get("g", "Email/get")
	if err != nil {
		return nil, nil, err
	}
	var gr struct {
		List []Email `json:"list"`
	}
	if err := m.Decode(&gr); err != nil {
		return nil, nil, err
	}
	// In the order of the query.
	byID := make(map[string]Email, len(gr.List))
	for _, e := range gr.List {
		byID[e.ID] = e
	}
	out := make([]Email, 0, len(qr.IDs))
	for _, id := range qr.IDs {
		if e, ok := byID[id]; ok {
			out = append(out, e)
		}
	}
	return &qr, out, nil
}

// ValidKeyword tells whether k may be a keyword (RFC 8621 4.1.1): 1 to
// 255 printable ASCII characters without ( ) { ] % * " \ and space.
func ValidKeyword(k string) bool {
	if k == "" || len(k) > 255 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if c <= 0x20 || c >= 0x7f || strings.IndexByte(`(){]%*"\`, c) >= 0 {
			return false
		}
	}
	return true
}

// UpdateEmails applies a patch per message id (paths like
// "keywords/$seen" or "mailboxIds/<id>", values true or nil). Failures of
// single messages are in the result's NotUpdated.
func (c *Client) UpdateEmails(ctx context.Context, accountID string, patches map[string]map[string]any) (*SetResult, error) {
	return c.setObjects(ctx, usingMail, "Email/set", accountID, setArgs{Update: patches})
}

// SetKeyword sets (on) or removes a keyword on messages.
func (c *Client) SetKeyword(ctx context.Context, accountID string, ids []string, keyword string, on bool) (*SetResult, error) {
	keyword = strings.ToLower(keyword)
	if !ValidKeyword(keyword) {
		return nil, errors.New("jmap: the keyword is not valid")
	}
	var v any
	if on {
		v = true
	}
	patches := make(map[string]map[string]any, len(ids))
	for _, id := range ids {
		patches[id] = map[string]any{"keywords/" + pointer(keyword): v}
	}
	return c.UpdateEmails(ctx, accountID, patches)
}

// MoveEmails puts messages into exactly the mailbox to (out of all
// others).
func (c *Client) MoveEmails(ctx context.Context, accountID string, ids []string, to string) (*SetResult, error) {
	patches := make(map[string]map[string]any, len(ids))
	for _, id := range ids {
		patches[id] = map[string]any{"mailboxIds": map[string]bool{to: true}}
	}
	return c.UpdateEmails(ctx, accountID, patches)
}

// DestroyEmails deletes messages for good.
func (c *Client) DestroyEmails(ctx context.Context, accountID string, ids []string) (*SetResult, error) {
	return c.setObjects(ctx, usingMail, "Email/set", accountID, setArgs{Destroy: ids})
}

// Imported is a message stored by Email/import.
type Imported struct {
	ID       string `json:"id"`
	BlobID   string `json:"blobId"`
	ThreadID string `json:"threadId"`
	Size     int64  `json:"size"`
}

// ImportEmail stores an uploaded message (blobID) in mailboxes with
// keywords (e.g. KeywordDraft, KeywordSeen). receivedAt zero = now.
func (c *Client) ImportEmail(ctx context.Context, accountID, blobID string, mailboxIDs []string, keywords []string, receivedAt time.Time) (*Imported, error) {
	boxes := map[string]bool{}
	for _, id := range mailboxIDs {
		boxes[id] = true
	}
	kw := map[string]bool{}
	for _, k := range keywords {
		k = strings.ToLower(k)
		if !ValidKeyword(k) {
			return nil, errors.New("jmap: the keyword is not valid")
		}
		kw[k] = true
	}
	email := map[string]any{"blobId": blobID, "mailboxIds": boxes, "keywords": kw}
	if !receivedAt.IsZero() {
		email["receivedAt"] = UTCDate(receivedAt)
	}
	var ans struct {
		Created    map[string]Imported  `json:"created"`
		NotCreated map[string]*SetError `json:"notCreated"`
	}
	if err := c.call(ctx, usingMail, "Email/import", map[string]any{
		"accountId": accountID,
		"emails":    map[string]any{"i": email},
	}, &ans); err != nil {
		return nil, err
	}
	if e := ans.NotCreated["i"]; e != nil {
		e.clean(c.creds.secrets())
		return nil, e
	}
	im, ok := ans.Created["i"]
	if !ok || im.ID == "" {
		return nil, remote.Fail(remote.CodeProtocol, "the server did not say which message it stored")
	}
	return &im, nil
}

// ImportRawEmail uploads a whole message and stores it (e.g. a draft in
// the drafts mailbox with KeywordDraft and KeywordSeen).
func (c *Client) ImportRawEmail(ctx context.Context, accountID string, raw []byte, mailboxIDs []string, keywords []string) (*Imported, error) {
	b, err := c.Upload(ctx, accountID, "message/rfc822", raw)
	if err != nil {
		return nil, err
	}
	return c.ImportEmail(ctx, accountID, b.BlobID, mailboxIDs, keywords, time.Time{})
}

// ---- Thread ----

// Thread lists the messages of a conversation, oldest first.
type Thread struct {
	ID       string   `json:"id"`
	EmailIDs []string `json:"emailIds"`
}

// GetThreads reads threads.
func (c *Client) GetThreads(ctx context.Context, accountID string, ids []string) ([]Thread, error) {
	if ids == nil {
		ids = []string{}
	}
	list, _, _, err := getObjects[Thread](ctx, c, usingMail, "Thread/get", accountID, ids, nil, nil)
	return list, err
}

// ---- Identity and submission ----

// Identity is an address the account may send from (RFC 8621 6).
type Identity struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Email         string         `json:"email"`
	ReplyTo       []EmailAddress `json:"replyTo"`
	Bcc           []EmailAddress `json:"bcc"`
	TextSignature string         `json:"textSignature"`
	HTMLSignature string         `json:"htmlSignature"`
	MayDelete     bool           `json:"mayDelete"`
}

// Identities returns the account's identities.
func (c *Client) Identities(ctx context.Context, accountID string) ([]Identity, error) {
	list, _, _, err := getObjects[Identity](ctx, c, usingSubmission, "Identity/get", accountID, nil, nil, nil)
	return list, err
}

// Address is an SMTP address with optional parameters.
type Address struct {
	Email      string            `json:"email"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

// Envelope is the SMTP envelope of a submission.
type Envelope struct {
	MailFrom Address   `json:"mailFrom"`
	RcptTo   []Address `json:"rcptTo"`
}

// Submission is a message to send.
type Submission struct {
	IdentityID string
	EmailID    string
	// Envelope nil = the server takes it from the message's headers.
	Envelope *Envelope
	// SentMailboxID set: on success the message moves there (out of
	// every other mailbox) and loses KeywordDraft.
	SentMailboxID string
}

// Submit sends a stored message (EmailSubmission/set) and returns the
// submission's id ("" when the server keeps none).
func (c *Client) Submit(ctx context.Context, accountID string, s Submission) (string, error) {
	sub := map[string]any{"identityId": s.IdentityID, "emailId": s.EmailID}
	if s.Envelope != nil {
		sub["envelope"] = s.Envelope
	}
	args := map[string]any{
		"accountId": accountID,
		"create":    map[string]any{"sub": sub},
	}
	if s.SentMailboxID != "" {
		args["onSuccessUpdateEmail"] = map[string]any{"#sub": map[string]any{
			"mailboxIds":                        map[string]bool{s.SentMailboxID: true},
			"keywords/" + pointer(KeywordDraft): nil,
			"keywords/" + pointer(KeywordSeen):  true,
		}}
	}
	resp, err := c.Do(ctx, usingSubmission, Invocation{Name: "EmailSubmission/set", Args: args, ID: "0"})
	if err != nil {
		return "", err
	}
	m, err := resp.Get("0", "EmailSubmission/set")
	if err != nil {
		return "", err
	}
	var ans setAnswer
	if err := m.Decode(&ans); err != nil {
		return "", err
	}
	var r SetResult
	r.add(ans, c.creds.secrets())
	if err := r.Err(); err != nil {
		return "", err
	}
	if _, ok := r.Created["sub"]; !ok {
		return "", remote.Fail(remote.CodeProtocol, "the server did not confirm the sending")
	}
	// The message was sent; a failed move is reported but the sending
	// stands.
	if s.SentMailboxID != "" {
		if em, err := resp.Get("0", "Email/set"); err == nil {
			var ea setAnswer
			if err := em.Decode(&ea); err == nil {
				var er SetResult
				er.add(ea, c.creds.secrets())
				if err := er.Err(); err != nil {
					return r.CreatedID("sub"), &SentButNotMoved{Err: err}
				}
			}
		}
	}
	return r.CreatedID("sub"), nil
}

// SentButNotMoved: the message was sent, but moving it to the sent
// mailbox failed.
type SentButNotMoved struct{ Err error }

func (e *SentButNotMoved) Error() string {
	return "the message was sent, but not moved to the sent folder: " + e.Err.Error()
}

func (e *SentButNotMoved) Unwrap() error { return e.Err }

// ---- VacationResponse ----

// VacationResponse is the automatic reply (RFC 8621 8). Empty strings
// and nil dates are written as null.
type VacationResponse struct {
	IsEnabled bool     `json:"isEnabled"`
	FromDate  *UTCDate `json:"fromDate"`
	ToDate    *UTCDate `json:"toDate"`
	Subject   string   `json:"subject"`
	TextBody  string   `json:"textBody"`
	HTMLBody  string   `json:"htmlBody"`
}

func (v VacationResponse) patch() map[string]any {
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	date := func(d *UTCDate) any {
		if d == nil {
			return nil
		}
		return *d
	}
	return map[string]any{
		"isEnabled": v.IsEnabled,
		"fromDate":  date(v.FromDate),
		"toDate":    date(v.ToDate),
		"subject":   str(v.Subject),
		"textBody":  str(v.TextBody),
		"htmlBody":  str(v.HTMLBody),
	}
}

// UnmarshalJSON reads nulls as empty.
func (v *VacationResponse) UnmarshalJSON(b []byte) error {
	var raw struct {
		IsEnabled bool     `json:"isEnabled"`
		FromDate  *UTCDate `json:"fromDate"`
		ToDate    *UTCDate `json:"toDate"`
		Subject   *string  `json:"subject"`
		TextBody  *string  `json:"textBody"`
		HTMLBody  *string  `json:"htmlBody"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	*v = VacationResponse{IsEnabled: raw.IsEnabled, FromDate: raw.FromDate, ToDate: raw.ToDate,
		Subject: deref(raw.Subject), TextBody: deref(raw.TextBody), HTMLBody: deref(raw.HTMLBody)}
	return nil
}

// Vacation reads the automatic reply.
func (c *Client) Vacation(ctx context.Context, accountID string) (*VacationResponse, error) {
	list, _, _, err := getObjects[VacationResponse](ctx, c, usingVacation, "VacationResponse/get", accountID, []string{"singleton"}, nil, nil)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, remote.Fail(remote.CodeProtocol, "the server has no automatic reply for this account")
	}
	return &list[0], nil
}

// SetVacation writes the automatic reply.
func (c *Client) SetVacation(ctx context.Context, accountID string, v VacationResponse) error {
	r, err := c.setObjects(ctx, usingVacation, "VacationResponse/set", accountID, setArgs{
		Update: map[string]map[string]any{"singleton": v.patch()},
	})
	return one(r, err)
}

// ---- Quota (RFC 9425) ----

// Quota is one limit on the account's use.
type Quota struct {
	ID           string   `json:"id"`
	ResourceType string   `json:"resourceType"` // "count", "octets"
	Used         int64    `json:"used"`
	HardLimit    int64    `json:"hardLimit"`
	WarnLimit    *int64   `json:"warnLimit"`
	SoftLimit    *int64   `json:"softLimit"`
	Scope        string   `json:"scope"` // "account", "domain", "global"
	Name         string   `json:"name"`
	Types        []string `json:"types"`
	Description  string   `json:"description"`
}

// Quotas reads the account's quotas; nil when the server announces no
// quota capability.
func (c *Client) Quotas(ctx context.Context, accountID string) ([]Quota, error) {
	s, err := c.currentSession(ctx)
	if err != nil {
		return nil, err
	}
	if !s.Has(CapQuota) {
		return nil, nil
	}
	// Some servers (Stalwart) list only the quotas of the data types
	// named in using.
	using := usingQuota
	if s.Has(CapMail) {
		using = []string{CapQuota, CapMail}
	}
	list, _, _, err := getObjects[Quota](ctx, c, using, "Quota/get", accountID, nil, nil, nil)
	return list, err
}
