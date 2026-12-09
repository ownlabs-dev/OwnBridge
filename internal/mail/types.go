package mail

import (
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
)

// Folder roles (OwnMail's).
const (
	RoleInbox   = "inbox"
	RoleSent    = "sent"
	RoleDrafts  = "drafts"
	RoleTrash   = "trash"
	RoleJunk    = "junk"
	RoleArchive = "archive"
)

// Folder is one folder of an account with its counts.
type Folder struct {
	// ID is the opaque folder id (the driver's).
	ID string
	// Name is the folder's name with "/" between levels, whatever the
	// server's delimiter is.
	Name   string
	Role   string // "" or one of the Role constants
	Total  int
	Unread int
}

// Address, Attachment and AttachmentData are msgtext's.
type (
	Address        = msgtext.Address
	Attachment     = msgtext.Attachment
	AttachmentData = msgtext.AttachmentData
)

// Summary is a message as a list shows it.
type Summary struct {
	ID       string
	Mailbox  string // the account's address
	Folder   string // the folder's name with "/"
	From     []Address
	To       []Address
	Cc       []Address
	Subject  string
	Date     time.Time // the Date header, else when the message arrived
	Received time.Time // when the message arrived
	Snippet  string
	Unread   bool
	Flagged  bool
	Answered bool
	Draft    bool
	Keywords []string
	Size     int64
	// HasAttachments: the message has an attachment that is not shown
	// within it.
	HasAttachments bool
}

// Message is one message with its text.
type Message struct {
	Summary
	ReplyTo    []Address
	Bcc        []Address
	MessageID  string
	InReplyTo  []string
	References []string
	// Text is the plain text, or the HTML turned into text (FromHTML), at
	// most msgtext.MaxTextBytes (TextCut when there was more).
	Text        string
	TextCut     bool
	FromHTML    bool
	Attachments []Attachment
}

// Query is a search in one folder or all folders of an account. Empty
// fields do not restrict; text fields match without case (as the server
// matches).
type Query struct {
	Folder  string // "" for all folders
	From    string
	To      string // To or Cc
	Subject string
	Text    string // anywhere: header fields and text
	// Since and Before compare the day the message arrived: Since from that
	// day on, Before up to the day before.
	Since, Before time.Time
	Unread        bool
	Flagged       bool
	HasAttachment bool
	// Cursor continues an earlier search with the same query.
	Cursor string
	// Limit is the page size, at most PageSize (0: PageSize).
	Limit int
}

// Page is one page of a search.
type Page struct {
	Messages []Summary
	// Cursor continues the search; "" when it is complete.
	Cursor string
	// Stopped: the search ended this page early because it read as much as
	// one call may (SearchBytes, SearchTime); Cursor goes on from there.
	Stopped bool
}

// Result tells what a change did with each id.
type Result struct {
	// Done are the ids changed; for copies and moves Moved maps them to
	// their new ids (where the server tells them).
	Done     []string
	Moved    map[string]string
	NotFound []string
	// Flags are the flags afterwards (SetFlags), by id.
	Flags map[string][]string
	// Warning says what could not be done fully ("" when everything was).
	Warning string
}

// NewResult is an empty Result with non-nil lists.
func NewResult() Result { return Result{Done: []string{}, NotFound: []string{}} }

// Warn adds w to the warning, once.
func (r *Result) Warn(w string) {
	if w == "" || strings.Contains(r.Warning, w) {
		return
	}
	if r.Warning != "" {
		r.Warning += "; "
	}
	r.Warning += w
}

// FlagChange changes flags; nil leaves a flag as it is.
type FlagChange struct {
	Read           *bool
	Flagged        *bool
	Answered       *bool
	AddKeywords    []string
	RemoveKeywords []string
}

// ValidKeyword: letters, digits and $_-. only, at most 100 bytes (what
// every server takes as an atom), not a system flag.
func ValidKeyword(k string) bool {
	if k == "" || len(k) > 100 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("$_-.", c) >= 0) {
			return false
		}
	}
	return true
}

// Sent-copy modes of an account.
const (
	SentCopyAuto = "auto"
	SentCopyOn   = "on"
	SentCopyOff  = "off"
)

// SendRequest is a message to send.
type SendRequest struct {
	Draft       compose.Draft
	Attachments []compose.OutAttachment
	// From is the sender address; "" means Draft.From, and when that is
	// empty too, the account's address. It must be the account's address
	// or one of its identities.
	From string
}

// Prepared is a message built for sending: the envelope and the bytes.
// The caller checks the recipients (rights, allowlist, confirmation)
// between Prepare and Deliver.
type Prepared struct {
	From      string
	Rcpt      []string // To, Cc and Bcc, lowercased, without repeats
	Msg       []byte   // without a Bcc header
	MessageID string   // without angle brackets
}

// DeliverOpts say what Deliver does besides sending.
type DeliverOpts struct {
	// DraftID names a draft the message is sent from; it is removed once
	// the message is sent.
	DraftID string
	// Answered and Forwarded name a message that is marked answered or
	// $Forwarded once sent.
	Answered, Forwarded string
	// NoChanges: send only; leave the draft and the flags as they are (a
	// program not allowed to organise mail). The warning says so.
	NoChanges bool
}

// Sent is a message that went out.
type Sent struct {
	MessageID string
	// SentID is the id of the copy in the sent folder ("" when there is
	// none; Warning says why when one was wanted).
	SentID  string
	Warning string
}

// SendError is a refusal of the submission server or a failure to reach
// it; nothing was sent. Msg is cleaned and may be shown.
type SendError struct {
	Msg       string
	Temporary bool   // trying again later may work
	Code      int    // SMTP reply code, 0 when there was none
	Reason    string // stable remote.Code* value
	Err       error  // the driver's error (e.g. *smtp.SendError)
}

func (e *SendError) Error() string {
	if e.Err == nil {
		return e.Msg
	}
	return e.Err.Error()
}

func (e *SendError) Unwrap() error { return e.Err }

// DraftKept: SaveDraft stored the new draft (its id is returned with this
// error) but could not remove the one it replaces.
type DraftKept struct {
	Old string
	Err error
}

func (e *DraftKept) Error() string {
	return "the draft was saved, but the earlier draft could not be removed; delete it with delete_draft"
}

func (e *DraftKept) Unwrap() error { return e.Err }

// Prepare builds the message of req for sending from account a at now.
// Nothing is sent and no connection is made; drivers whose server builds
// messages the same way use it for their Prepare.
func Prepare(a *Account, req SendRequest, now time.Time) (Prepared, error) {
	from := req.From
	if from == "" {
		from = req.Draft.From
	}
	addr, name, err := a.Sender(from)
	if err != nil {
		return Prepared{}, err
	}
	d := req.Draft
	d.From = addr
	msg, rcpt, mid, err := compose.Build(d, req.Attachments, compose.Options{
		MessageIDDomain: DomainOf(addr), Date: now, FromName: name,
	})
	if err != nil {
		return Prepared{}, ComposeErr(err)
	}
	return Prepared{From: addr, Rcpt: rcpt, Msg: msg, MessageID: mid}, nil
}
