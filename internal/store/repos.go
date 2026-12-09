package store

import (
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// The rows as stored (docs/Architecture.md, "Data model"). Times are whole
// seconds (see Store.now); a pointer time is optional. Schema changes are
// changes to these structs: ablage only adds tables, fields and indexes.
// Fields whose Go name has an acronym get an explicit column name so the
// schema does not depend on how ablage splits "IMAPTLS".

// userRow is a person who signs in. Email is unique, kept lowercased. The
// password hash, sessions and attempt counters live in sesam's auth_*
// tables in the same database; AuthUserID points at the user's sesam user.
type userRow struct {
	ID         string
	Email      string  `db:",unique"`
	AuthUserID *string `db:",ref=auth_users,unique"`
	Admin      bool
	// Language is "en" or "de"; "" before the user chose one (English).
	Language  string
	CreatedAt time.Time
	// SealedKey is the user's data key, sealed with the master key
	// (internal/secrets). It seals the user's account passwords and
	// pending sends; it goes with the row, so deleting the user makes
	// their secrets unreadable in every copy of the database.
	SealedKey string
	// MaxAccounts, MaxSpaces and MaxAccesses limit what the user may
	// create (custom spaces; accesses of both kinds), so admins of a
	// shared installation can keep one person from using it all up
	// (PATCH /api/users/{id}); 0, the default, means no limit.
	MaxAccounts int
	MaxSpaces   int
	MaxAccesses int
}

// accountRow is one connection to an existing mail account. The Secret*
// fields are sealed with the account's purpose (internal/secrets) and
// never leave internal/control; SecretSMTP and SecretDAV "" mean "the same
// password as IMAP". The *Pin fields hold the SHA-256 (hex) of a pinned
// leaf certificate; "" means normal verification.
type accountRow struct {
	ID          string
	UserID      string `db:",ref=users,cascade,index"`
	Name        string
	Address     string
	DisplayName string

	IMAPHost string `db:"imap_host"`
	IMAPPort int    `db:"imap_port"`
	IMAPTLS  string `db:"imap_tls"`
	IMAPUser string `db:"imap_user"`
	IMAPPin  string `db:"imap_pin"`

	SMTPHost string `db:"smtp_host"`
	SMTPPort int    `db:"smtp_port"`
	SMTPTLS  string `db:"smtp_tls"`
	SMTPUser string `db:"smtp_user"`
	SMTPPin  string `db:"smtp_pin"`

	DAVCalendarURL string `db:"dav_calendar_url"`
	DAVContactsURL string `db:"dav_contacts_url"`
	DAVUser        string `db:"dav_user"`
	DAVPin         string `db:"dav_pin"`

	SecretIMAP string `db:"secret_imap"`
	SecretSMTP string `db:"secret_smtp"`
	SecretDAV  string `db:"secret_dav"`

	SentCopy     string
	SentFolder   string
	DraftsFolder string
	TrashFolder  string

	CreatedAt time.Time
	CheckedAt *time.Time
	CheckCode string

	// Protocol is the mail driver: "imap" or "jmap" ("" in rows from
	// before it existed: "imap").
	Protocol string `db:"protocol"`
	// JMAPURL is the JMAP session address ("" = none); JMAP signs in with
	// IMAPUser and SecretJMAP ("" = the IMAP password).
	JMAPURL    string `db:"jmap_url"`
	JMAPPin    string `db:"jmap_pin"`
	SecretJMAP string `db:"secret_jmap"`
	// SieveHost and SievePort are the ManageSieve server for the
	// out-of-office reply ("" and 0 = the IMAP host, port 4190); it signs
	// in with IMAPUser and the IMAP password.
	SieveHost string `db:"sieve_host"`
	SievePort int    `db:"sieve_port"`
	SievePin  string `db:"sieve_pin"`
	// Capabilities are what the last connection test found, as names
	// separated by spaces ("out_of_office quota shared …"; see
	// control.Capabilities).
	Capabilities string `db:"capabilities"`
	// JMAPToken tells that the JMAP server takes only an access token
	// made at the provider (as the address lookup found), so the web
	// interface asks for that instead of a password.
	JMAPToken bool `db:"jmap_token"`
}

// identityRow is a further sender address of an account.
type identityRow struct {
	ID          string
	AccountID   string `db:",ref=accounts,cascade,index"`
	Address     string
	DisplayName string
}

// spaceRow is a set of accounts with its own MCP address. Slug is unique
// over every kind, so one name never means two spaces. AccountID is set
// only for kind "account" and takes the space with the account.
type spaceRow struct {
	ID               string
	UserID           string `db:",ref=users,cascade,index"`
	Name             string
	Slug             string `db:",unique"`
	Kind             string
	AccountID        *string `db:",ref=accounts,cascade,unique"`
	DefaultAccountID *string `db:",ref=accounts,setnull"`
	CreatedAt        time.Time
}

// spaceAccountRow is an account in a space with its rights there. Reading
// is always allowed.
type spaceAccountRow struct {
	ID         string
	SpaceID    string `db:",ref=spaces,cascade,index"`
	AccountID  string `db:",ref=accounts,cascade,index"`
	Drafts     bool
	Organise   bool
	Send       bool
	SendPolicy string
	Confirm    bool
	Calendar   string
	Contacts   string
}

// allowedRecipientRow is one pattern of a space account's allowlist:
// "ann@x.de" or "@x.de", lowercased.
type allowedRecipientRow struct {
	ID             string
	SpaceAccountID string `db:",ref=space_accounts,cascade,index"`
	Pattern        string
}

// accessRow is a key to one space: an access token (TokenHash is the hex
// SHA-256 of the token) or an OAuth connection of a program (TokenHash
// nil, the grant in OAuthGrantID). TokenHash is a pointer so OAuth rows
// (NULL) do not collide in the unique index.
type accessRow struct {
	ID            string
	UserID        string `db:",ref=users,cascade,index"`
	SpaceID       string `db:",ref=spaces,cascade,index"`
	Name          string
	Kind          string
	TokenHash     *string `db:",unique"`
	OAuthClientID string  `db:"oauth_client_id"`
	OAuthGrantID  string  `db:"oauth_grant_id,index"`
	ReadOnly      bool
	NoSend        bool
	CreatedAt     time.Time
	LastUsedAt    *time.Time
	ExpiresAt     *time.Time
}

// pendingSendRow is a message waiting for a person to send or discard it.
// Sealed (envelope and message) and Summary (what the queue shows: sender,
// recipients, subject, text, attachments) are sealed with the pending
// purpose (internal/secrets). AccessID is the access that queued it; the
// row goes when that access is deleted. Marks is how many send marks were
// counted for it at CreatedAt (recipients not on the allowlist), given
// back when it is discarded.
type pendingSendRow struct {
	ID        string
	UserID    string `db:",ref=users,cascade,index"`
	SpaceID   string `db:",ref=spaces,cascade"`
	AccountID string `db:",ref=accounts,cascade"`
	AccessID  string `db:",index"`
	CreatedAt time.Time
	ExpiresAt time.Time `db:",index"`
	Sealed    []byte
	Summary   []byte
	Marks     int
}

// sendMarkRow is one recipient not on an allowlist, counted against the
// account's cap over a rolling 24 hours.
type sendMarkRow struct {
	ID        string
	AccountID string `db:",ref=accounts,cascade,index"`
	At        time.Time
}

// activityRow: Seq numbers the entries in the order they were written.
// Never secrets, never mail content.
type activityRow struct {
	ID     string
	Seq    int64 `db:",unique"`
	At     time.Time
	UserID string `db:",index"`
	Actor  string
	Action string
	Target string
	Detail string
}

// settingRow: the id is the key.
type settingRow struct {
	ID    string
	Value string
}

type repos struct {
	users      *ablage.Repository[userRow]
	accounts   *ablage.Repository[accountRow]
	identities *ablage.Repository[identityRow]
	spaces     *ablage.Repository[spaceRow]
	spaceAccts *ablage.Repository[spaceAccountRow]
	allowed    *ablage.Repository[allowedRecipientRow]
	accesses   *ablage.Repository[accessRow]
	pending    *ablage.Repository[pendingSendRow]
	marks      *ablage.Repository[sendMarkRow]
	activity   *ablage.Repository[activityRow]
	settings   *ablage.Repository[settingRow]
}

func newRepos(st ablage.Store) (repos, error) {
	var r repos
	var errs []error
	add := func(err error) { errs = append(errs, err) }
	var err error
	// sesam's tables (auth_*) live in the same store: users reference
	// auth_users, and one Migrate covers both.
	add(declareSignIn(st))
	r.users, err = ablage.NewRepository[userRow](st, "users")
	add(err)
	r.accounts, err = ablage.NewRepository[accountRow](st, "accounts")
	add(err)
	r.identities, err = ablage.NewRepository[identityRow](st, "identities")
	add(err)
	r.spaces, err = ablage.NewRepository[spaceRow](st, "spaces")
	add(err)
	r.spaceAccts, err = ablage.NewRepository[spaceAccountRow](st, "space_accounts", ablage.WithUniqueIndex("space_id", "account_id"))
	add(err)
	r.allowed, err = ablage.NewRepository[allowedRecipientRow](st, "allowed_recipients")
	add(err)
	r.accesses, err = ablage.NewRepository[accessRow](st, "accesses")
	add(err)
	r.pending, err = ablage.NewRepository[pendingSendRow](st, "pending_sends")
	add(err)
	r.marks, err = ablage.NewRepository[sendMarkRow](st, "send_marks")
	add(err)
	r.activity, err = ablage.NewRepository[activityRow](st, "activity")
	add(err)
	r.settings, err = ablage.NewRepository[settingRow](st, "settings")
	add(err)
	return r, errors.Join(errs...)
}

// with binds every repository to the transaction tx.
func (r repos) with(tx ablage.Store) repos {
	return repos{
		users:      r.users.With(tx),
		accounts:   r.accounts.With(tx),
		identities: r.identities.With(tx),
		spaces:     r.spaces.With(tx),
		spaceAccts: r.spaceAccts.With(tx),
		allowed:    r.allowed.With(tx),
		accesses:   r.accesses.With(tx),
		pending:    r.pending.With(tx),
		marks:      r.marks.With(tx),
		activity:   r.activity.With(tx),
		settings:   r.settings.With(tx),
	}
}
