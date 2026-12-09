package mail

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
)

// Protocols of an account: which driver works on it.
const (
	ProtocolIMAP = "imap"
	ProtocolJMAP = "jmap"
)

// Backend is one mail account behind its driver: every operation of the
// mail tools. bridge makes one per call for the account a control.Access
// allowed (Driver.Backend); it checks no rights.
//
// Message ids are the driver's ("<account address>/…"); a Backend answers
// ErrNotFound for an id of another account or one it cannot read, and
// mailid.ErrInvalidID or an *InvalidError for one that is malformed.
//
// The optional parts (OutOfOffice, SetOutOfOffice, Quota, Mailboxes)
// answer ErrNotSupported when Capabilities says the account does not
// have them.
type Backend interface {
	// Capabilities are what this account offers through this driver: at
	// most what the last connection test found (Account.Caps).
	Capabilities() Capabilities

	// Reading.
	Folders(ctx context.Context) ([]Folder, error)
	Search(ctx context.Context, q Query) (Page, error)
	Message(ctx context.Context, id string, markRead bool) (Message, error)
	Attachment(ctx context.Context, id string, index int) (AttachmentData, error)
	// Thread lists the conversation of id, oldest first, at most
	// MaxThread; stopped is true when not every message could be looked
	// at.
	Thread(ctx context.Context, id string) (list []Summary, stopped bool, err error)

	// Organising.
	SetFlags(ctx context.Context, ids []string, fc FlagChange) (Result, error)
	Move(ctx context.Context, ids []string, folder string) (Result, error)
	Copy(ctx context.Context, ids []string, folder string) (Result, error)
	// Delete moves to the trash, or removes for good with permanent (and
	// messages already in the trash).
	Delete(ctx context.Context, ids []string, permanent bool) (Result, error)
	CreateFolder(ctx context.Context, name string) error
	RenameFolder(ctx context.Context, from, to string) error
	DeleteFolder(ctx context.Context, name string) error

	// Drafts. SaveDraft returns the new draft's id; with replaceID the
	// earlier draft is removed afterwards (a *DraftKept error with the new
	// id when only that failed).
	SaveDraft(ctx context.Context, d compose.Draft, replaceID string) (string, error)
	DeleteDraft(ctx context.Context, id string) error
	// DraftContent reads a draft back for sending it.
	DraftContent(ctx context.Context, id string) (compose.Draft, []compose.OutAttachment, error)
	// Reply and Forward are drafts answering or forwarding message id
	// (compose.Reply, compose.Forward).
	Reply(ctx context.Context, id string, replyAll bool) (compose.Draft, error)
	Forward(ctx context.Context, id string) (compose.Draft, compose.OutAttachment, error)

	// Sending. Prepare builds the message (no connection); the caller
	// checks the recipients; Deliver sends it, keeps the sent copy and
	// tidies up (opts). Once the message went out, Deliver reports
	// failures as Sent.Warning, never as an error.
	Prepare(ctx context.Context, req SendRequest) (Prepared, error)
	Deliver(ctx context.Context, p Prepared, opts DeliverOpts) (Sent, error)

	// Optional: Capabilities.OutOfOffice.
	OutOfOffice(ctx context.Context) (OutOfOffice, error)
	// SetOutOfOffice sets the reply (CheckOutOfOffice first) or turns it
	// off (Enabled false) and returns it as it is afterwards. A reply in
	// filters written by hand is never replaced (ErrHandWritten).
	SetOutOfOffice(ctx context.Context, o OutOfOffice) (OutOfOffice, error)
	// Optional: Capabilities.Quota.
	Quota(ctx context.Context) (Quota, error)
	// Optional: Capabilities.Shared. Mailboxes lists the shared and other
	// people's mailboxes the account may use (not the account itself).
	Mailboxes(ctx context.Context) ([]Mailbox, error)
}

// Driver makes the Backend of an account. bridge.Accounts keeps one
// driver per protocol (ProtocolIMAP, ProtocolJMAP) and asks the one of the
// account's Protocol.
type Driver interface {
	Backend(a *Account) Backend
}

// Capabilities are the optional parts an account offers. The connection
// test finds them (per server) and they are stored with the account; a
// Backend reports what it offers of them.
type Capabilities struct {
	// OutOfOffice: an out-of-office reply can be read and set (ManageSieve
	// with the vacation extension, or JMAP VacationResponse).
	OutOfOffice bool
	// Quota: the storage used and allowed can be read (IMAP QUOTA, JMAP
	// Quota).
	Quota bool
	// Shared: shared and other people's mailboxes can be listed (IMAP ACL
	// and NAMESPACE, JMAP shared accounts).
	Shared bool
	// SenderIdentities: the server says which sender addresses it allows
	// (JMAP Identity).
	SenderIdentities bool
	// CrossFolderSort: one search can sort across all folders (JMAP).
	CrossFolderSort bool
}

// And is what both c and d offer.
func (c Capabilities) And(d Capabilities) Capabilities {
	return Capabilities{OutOfOffice: c.OutOfOffice && d.OutOfOffice, Quota: c.Quota && d.Quota, Shared: c.Shared && d.Shared,
		SenderIdentities: c.SenderIdentities && d.SenderIdentities, CrossFolderSort: c.CrossFolderSort && d.CrossFolderSort}
}

// Vacation is an out-of-office reply kept apart from the mail protocol,
// e.g. a Sieve script over ManageSieve (internal/remote/sieve). Its
// methods behave as Backend's of the same names.
type Vacation interface {
	OutOfOffice(ctx context.Context) (OutOfOffice, error)
	SetOutOfOffice(ctx context.Context, o OutOfOffice) (OutOfOffice, error)
}

// OutOfOffice is an account's out-of-office reply (OwnMail's shape).
type OutOfOffice struct {
	Enabled bool
	Subject string
	Text    string
	// Start and End are dates (YYYY-MM-DD), "" for open.
	Start string
	End   string
	// Zone is the offset the dates are in ("+0100"), "" for the server's.
	Zone string
	// Days between two replies to the same sender.
	Days int
	// On: enabled and within its dates now (read only; OutOfOfficeOn).
	On bool
	// HandWritten: the filters were written in a mail program; the reply
	// cannot be changed here (read only).
	HandWritten bool
}

// Limits of an out-of-office reply (OwnMail's).
const (
	MaxOutOfOfficeSubject  = 200     // characters
	MaxOutOfOfficeText     = 8 << 10 // bytes
	MinOutOfOfficeDays     = 1
	MaxOutOfOfficeDays     = 90
	DefaultOutOfOfficeDays = 7
)

// CheckOutOfOffice validates and normalizes o before it is set; the
// error is an *InvalidError for people. A reply turned off is valid
// whatever else it holds.
//
// From ownmail internal/mail/config/rules.go CheckOutOfOffice (67b3447),
// adapted: an *InvalidError; nothing checked when it is turned off.
func CheckOutOfOffice(o *OutOfOffice) error {
	if !o.Enabled {
		return nil
	}
	o.Subject = strings.TrimSpace(o.Subject)
	o.Text = strings.ReplaceAll(o.Text, "\r\n", "\n")
	if o.Days == 0 {
		o.Days = DefaultOutOfOfficeDays
	}
	switch {
	case !utf8.ValidString(o.Subject) || utf8.RuneCountInString(o.Subject) > MaxOutOfOfficeSubject || strings.ContainsAny(o.Subject, "\r\n"):
		return Invalid("the subject must be one line of at most 200 characters")
	case !utf8.ValidString(o.Text) || len(o.Text) > MaxOutOfOfficeText:
		return Invalid("the text must be at most 8 KB")
	case strings.TrimSpace(o.Text) == "":
		return Invalid("write the text of the reply")
	case o.Days < MinOutOfOfficeDays || o.Days > MaxOutOfOfficeDays:
		return Invalid("reply at most once every 1 to 90 days")
	case !validDate(o.Start) || !validDate(o.End):
		return Invalid("the dates must be like 2026-12-24")
	case o.Start != "" && o.End != "" && o.End < o.Start:
		return Invalid("the last day is before the first day")
	case !validZone(o.Zone):
		return Invalid("the time zone is not valid")
	}
	for _, r := range o.Text {
		if r < 0x20 && r != '\n' && r != '\t' {
			return Invalid("the text contains control characters")
		}
	}
	return nil
}

// OutOfOfficeOn tells whether o is enabled and within its dates at now.
//
// From ownmail internal/mail/rules/rules.go Settings.OutOfOfficeOn
// (67b3447).
func OutOfOfficeOn(o OutOfOffice, now time.Time) bool {
	if !o.Enabled {
		return false
	}
	loc := time.UTC
	if o.Zone != "" {
		if t, err := time.Parse("-0700", o.Zone); err == nil {
			loc = t.Location()
		}
	}
	today := now.In(loc).Format("2006-01-02")
	return (o.Start == "" || today >= o.Start) && (o.End == "" || today <= o.End)
}

func validDate(d string) bool {
	if d == "" {
		return true
	}
	_, err := time.Parse("2006-01-02", d)
	return err == nil
}

func validZone(z string) bool {
	if z == "" {
		return true
	}
	if len(z) != 5 || (z[0] != '+' && z[0] != '-') {
		return false
	}
	for _, c := range z[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return z[1:3] <= "23" && z[3:5] <= "59"
}

// Quota is the storage an account uses and may use. A limit of 0 means
// the server names none of that kind.
type Quota struct {
	UsedBytes     int64
	LimitBytes    int64
	UsedMessages  int64
	LimitMessages int64
}

// Mailbox is a shared or other person's mailbox an account may use, as
// OwnMail's list_mailboxes shows it.
type Mailbox struct {
	// Address is the mailbox's address, or the server's name for it when
	// it has none.
	Address     string
	DisplayName string
	// Shared: a mailbox several people use; otherwise one person's
	// mailbox shared with this account.
	Shared bool
	// Rights are "read" and "write" (OwnMail's names), as the server
	// grants them to the account.
	Rights []string
}

// Unsupported is a Backend that offers nothing: every method answers
// ErrNotSupported. A driver embeds it for the optional parts it lacks;
// bridge uses it for an account whose protocol has no driver yet.
type Unsupported struct{}

var _ Backend = Unsupported{}

func (Unsupported) Capabilities() Capabilities                  { return Capabilities{} }
func (Unsupported) Folders(context.Context) ([]Folder, error)   { return nil, ErrNotSupported }
func (Unsupported) Search(context.Context, Query) (Page, error) { return Page{}, ErrNotSupported }
func (Unsupported) Message(context.Context, string, bool) (Message, error) {
	return Message{}, ErrNotSupported
}
func (Unsupported) Attachment(context.Context, string, int) (AttachmentData, error) {
	return AttachmentData{}, ErrNotSupported
}
func (Unsupported) Thread(context.Context, string) ([]Summary, bool, error) {
	return nil, false, ErrNotSupported
}
func (Unsupported) SetFlags(context.Context, []string, FlagChange) (Result, error) {
	return Result{}, ErrNotSupported
}
func (Unsupported) Move(context.Context, []string, string) (Result, error) {
	return Result{}, ErrNotSupported
}
func (Unsupported) Copy(context.Context, []string, string) (Result, error) {
	return Result{}, ErrNotSupported
}
func (Unsupported) Delete(context.Context, []string, bool) (Result, error) {
	return Result{}, ErrNotSupported
}
func (Unsupported) CreateFolder(context.Context, string) error         { return ErrNotSupported }
func (Unsupported) RenameFolder(context.Context, string, string) error { return ErrNotSupported }
func (Unsupported) DeleteFolder(context.Context, string) error         { return ErrNotSupported }
func (Unsupported) SaveDraft(context.Context, compose.Draft, string) (string, error) {
	return "", ErrNotSupported
}
func (Unsupported) DeleteDraft(context.Context, string) error { return ErrNotSupported }
func (Unsupported) DraftContent(context.Context, string) (compose.Draft, []compose.OutAttachment, error) {
	return compose.Draft{}, nil, ErrNotSupported
}
func (Unsupported) Reply(context.Context, string, bool) (compose.Draft, error) {
	return compose.Draft{}, ErrNotSupported
}
func (Unsupported) Forward(context.Context, string) (compose.Draft, compose.OutAttachment, error) {
	return compose.Draft{}, compose.OutAttachment{}, ErrNotSupported
}
func (Unsupported) Prepare(context.Context, SendRequest) (Prepared, error) {
	return Prepared{}, ErrNotSupported
}
func (Unsupported) Deliver(context.Context, Prepared, DeliverOpts) (Sent, error) {
	return Sent{}, ErrNotSupported
}
func (Unsupported) OutOfOffice(context.Context) (OutOfOffice, error) {
	return OutOfOffice{}, ErrNotSupported
}
func (Unsupported) SetOutOfOffice(context.Context, OutOfOffice) (OutOfOffice, error) {
	return OutOfOffice{}, ErrNotSupported
}
func (Unsupported) Quota(context.Context) (Quota, error)         { return Quota{}, ErrNotSupported }
func (Unsupported) Mailboxes(context.Context) ([]Mailbox, error) { return nil, ErrNotSupported }
