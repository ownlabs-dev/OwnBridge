package control

// From ownmail internal/control/auth.go and signin.go (main), adapted:
// users instead of admins, no two-factor sign-in, no move from an earlier
// sign-in, every user gets an "all" space.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/password"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Users sign in with their e-mail address and password and get a session
// cookie. Users, password hashes (argon2id), sessions and attempt counters
// are sesam's, in ownbridge.db next to OwnBridge's own tables; a user row
// points at its sesam user with auth_user_id. OwnBridge calls sesam's Go
// API from its own handlers and keeps its own cookie, request header and
// same-origin check (internal/api): sesam's HTTP handler is not mounted.
//
// The very first user is created in the first-run setup, which needs the
// one-time setup code printed to the log at start, so an exposed fresh
// instance cannot be taken over by whoever finds it first.

// A session ends after SessionIdleTimeout without use, and in any case
// SessionLifetime after it started.
const (
	SessionIdleTimeout = 3 * 24 * time.Hour
	SessionLifetime    = 30 * 24 * time.Hour
)

// Password length of users, in characters.
const (
	minPasswordLen = 10
	maxPasswordLen = 200
)

// Sign-in throttling, counted in failed attempts within loginWindow:
//
//   - per address and client (loginMaxPerName): the client that guesses a
//     user's password is stopped, also for the right password, without
//     locking that user out everywhere else;
//   - per address over all clients (loginMaxPerAddress): bounds guessing
//     spread over many clients. Once exceeded, a wrong password is answered
//     "too many attempts", and a correct one still signs in, but only from
//     a network (IPv4 /24, IPv6 /64) that has not failed for the address
//     within loginWindow and a client that is not over loginMaxPerClient:
//     a few clients guessing must not lock the person (or the last admin)
//     out, while those clients themselves stay stopped;
//   - per client over all addresses (loginMaxPerClient): once exceeded,
//     every wrong attempt from the client is answered "too many attempts",
//     but a correct password still signs in. Many people may share one
//     client address (an office, a proxy), so this limit alone must never
//     shut out someone who knows their password.
//
// Only failures count: a correct password takes its attempt back. The
// counters are sesam's (auth_rate_limits), so they survive a restart; sesam's
// own limits are put out of reach (noClientLimit), since they are checked
// before the password and would refuse the right one too. The setup code
// counts per client, ChangePassword per user.
const (
	loginWindow        = 15 * time.Minute
	loginMaxPerName    = 5
	loginMaxPerAddress = 50
	loginMaxPerClient  = 20
	// maxPasswordChecks bounds the sign-ins and password changes in flight;
	// beyond it requests are turned away instead of queueing for the
	// memory-hungry password hashing.
	maxPasswordChecks = 8
	// noClientLimit puts sesam's own per-client and per-name limits out of
	// reach: they would refuse a correct password too; OwnBridge counts
	// itself (signIn).
	noClientLimit = 1 << 30
)

// AllSpaceName is the name of every user's "all" space.
const AllSpaceName = "All accounts"

// signin is the state of signing in that lives in memory only.
type signin struct {
	mu sync.Mutex
	// setupCode is the one-time code of the first-run setup; "" once a
	// user exists.
	setupCode string
	checks    chan struct{}
	// roles serialises changing and removing users, so two admins
	// demoting or removing each other at the same moment cannot leave no
	// admin: each change checks, under it, that the acting admin still is
	// one (OwnBridge is a single process on one database).
	roles sync.Mutex
}

// Credentials are a sign-in attempt. ClientIP keys the attempt limits;
// UserAgent is kept with the session.
type Credentials struct {
	Email     string
	Password  string
	ClientIP  string
	UserAgent string
}

func (c Credentials) meta() sesam.SessionMeta {
	return sesam.SessionMeta{IP: c.ClientIP, UserAgent: c.UserAgent}
}

// User is what callers see of a user; never the password hash.
type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Admin     bool      `json:"admin"`
	Language  string    `json:"language"`
	CreatedAt time.Time `json:"created_at"`
	// MaxAccounts, MaxSpaces and MaxAccesses limit what the user may
	// create; 0 means no limit.
	MaxAccounts int `json:"max_accounts"`
	MaxSpaces   int `json:"max_spaces"`
	MaxAccesses int `json:"max_accesses"`
}

func userView(u store.User) User {
	return User{ID: u.ID, Email: u.Email, Admin: u.Admin, Language: u.Language, CreatedAt: u.CreatedAt,
		MaxAccounts: u.MaxAccounts, MaxSpaces: u.MaxSpaces, MaxAccesses: u.MaxAccesses}
}

var (
	errWrongCredentials = coded(Unauthenticated, "wrong_credentials", "the e-mail address or the password is wrong")
	errThrottled        = coded(Throttled, "too_many_attempts", "too many failed attempts; wait a few minutes and try again")
	errSessionEnded     = coded(Unauthenticated, "session_ended", "your session has ended; please sign in again")
	errAlreadySetUp     = coded(Conflict, "already_set_up", "the server is set up already; sign in instead")
)

func randomBytes(n int) []byte {
	b := make([]byte, n)
	// crypto/rand.Read never fails on supported platforms.
	rand.Read(b)
	return b
}

func randomString(n int) string { return base64.RawURLEncoding.EncodeToString(randomBytes(n)) }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// setupAlphabet leaves out letters and digits that are easily confused.
const setupAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newSetupCode() string {
	var b strings.Builder
	// 32 symbols: each random byte maps without bias via its low 5 bits.
	for i, r := range randomBytes(24) {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(setupAlphabet[r&31])
	}
	return b.String()
}

// clientKey is the unit attempts are counted in per client: the address
// for IPv4, the /48 for IPv6 (one customer often gets a whole /48).
func clientKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if !a.Is6() {
		return a.String()
	}
	p, err := a.WithZone("").Prefix(48)
	if err != nil {
		return ip
	}
	return p.String()
}

// networkKey is the unit a correct password past the per-address limit is
// judged by (see signIn): the /24 for IPv4, the /64 for IPv6.
func networkKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	bits := 64
	if a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ip
	}
	return p.String()
}

// initSignIn sets up sesam on the store, removes sesam users no user
// points at (left by a failed create or delete) and makes the setup code
// while there is no user.
func (s *Service) initSignIn(ctx context.Context, plugins []sesam.Plugin) error {
	s.signin.checks = make(chan struct{}, maxPasswordChecks)
	s.pw = password.New(password.Options{
		Identifier:           password.Email,
		DisableSignUp:        true,
		MinLength:            minPasswordLen,
		MaxLength:            maxPasswordLen,
		MaxAttemptsPerName:   noClientLimit,
		MaxAttemptsPerClient: noClientLimit,
		AttemptWindow:        loginWindow,
	})
	var err error
	s.auth, err = sesam.New(sesam.Config{
		Store: s.store.Ablage(),
		// BaseURL, the cookie and the request header only matter for
		// sesam's own HTTP handler, which OwnBridge does not use: cookies
		// and request checks are internal/api's.
		BaseURL: "http://localhost",
		Session: sesam.SessionConfig{IdleTimeout: SessionIdleTimeout, MaxLifetime: SessionLifetime},
		Now:     func() time.Time { return s.now() },
		Plugins: append([]sesam.Plugin{s.pw}, plugins...),
	})
	if err != nil {
		return err
	}
	// The store migrated sesam's tables with its own already; this adds
	// what the plugins declared, if anything.
	if err := s.auth.Migrate(ctx); err != nil {
		return fmt.Errorf("sign-in tables: %w", err)
	}
	if err := s.dropUnlinkedAuthUsers(ctx); err != nil {
		return err
	}
	n, err := s.store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		s.signin.setupCode = newSetupCode()
	}
	return nil
}

// dropUnlinkedAuthUsers removes sesam users that no user points at.
func (s *Service) dropUnlinkedAuthUsers(ctx context.Context) error {
	linked, err := s.store.AuthUserIDs(ctx)
	if err != nil {
		return err
	}
	for offset := 0; ; {
		list, err := s.auth.Users(ctx, sesam.ListOptions{Limit: 100, Offset: offset})
		if err != nil {
			return err
		}
		for _, au := range list {
			if linked[au.ID] {
				offset++
				continue
			}
			if err := s.auth.DeleteUser(ctx, au.ID); err != nil {
				return err
			}
		}
		if len(list) < 100 {
			return nil
		}
	}
}

// dropAuthUser removes a sesam user whose user could not be created or was
// removed. If that fails too, the next start removes it.
func (s *Service) dropAuthUser(ctx context.Context, id string) {
	if err := s.auth.DeleteUser(ctx, id); err != nil && !errors.Is(err, sesam.ErrNotFound) {
		slog.Warn("could not remove an unused sign-in user", "err", err)
	}
}

// authError turns an error of sesam into one of OwnBridge, with
// OwnBridge's wording.
func authError(err error) error {
	var rl *sesam.RateLimitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &rl), errors.Is(err, sesam.ErrRateLimited):
		return errThrottled
	case errors.Is(err, sesam.ErrEmailTaken):
		return coded(Conflict, "user_exists", "there is a user with this address already")
	case errors.Is(err, sesam.ErrWrongPassword):
		return coded(Invalid, "current_password_wrong", "the current password is wrong")
	case errors.Is(err, sesam.ErrInvalidCredentials):
		return errWrongCredentials
	case errors.Is(err, sesam.ErrInvalidInput):
		return errorf(Invalid, "%s", lowerFirst(strings.TrimSuffix(err.Error(), ".")))
	}
	return newError(Internal, err)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// passwordCheck takes a slot for hashing; false means too many are running.
func (s *Service) passwordCheck() (release func(), ok bool) {
	select {
	case s.signin.checks <- struct{}{}:
		return func() { <-s.signin.checks }, true
	default:
		return nil, false
	}
}

func validatePassword(pw string) error {
	if n := len([]rune(pw)); n < minPasswordLen || n > maxPasswordLen {
		return coded(Invalid, "password_length", "the password must be between {min} and {max} characters long",
			"min", strconv.Itoa(minPasswordLen), "max", strconv.Itoa(maxPasswordLen))
	}
	return nil
}

func validUserEmail(v string) (string, error) {
	e := store.NormalizeEmail(v)
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || a.Name != "" || len(e) > 254 || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return "", coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(v))
	}
	return e, nil
}

// SetupCode returns the one-time code of the first-run setup, "" when the
// server is set up. cmd/ownbridge prints it to the log at start.
func (s *Service) SetupCode() string {
	s.signin.mu.Lock()
	defer s.signin.mu.Unlock()
	return s.signin.setupCode
}

// SetupRequired reports whether there is no user yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	n, err := s.store.CountUsers(ctx)
	if err != nil {
		return false, storeError(err)
	}
	return n == 0, nil
}

// signIn checks the credentials with sesam's password plugin, within
// OwnBridge's attempt limits (see loginMaxPerName), and starts a session.
func (s *Service) signIn(ctx context.Context, c Credentials) (sesam.User, string, error) {
	email := store.NormalizeEmail(c.Email)
	client := clientKey(c.ClientIP)
	pairKey, clientLimitKey := "ownbridge:sign-in:pair:"+email+"|"+client, "ownbridge:sign-in:client:"+client
	addressKey := "ownbridge:sign-in:address:" + email
	networkFailKey := "ownbridge:sign-in:network:" + email + "|" + networkKey(c.ClientIP)
	if err := s.auth.Limit(ctx, pairKey, loginMaxPerName, loginWindow); err != nil {
		return sesam.User{}, "", authError(err)
	}
	limited := func(key string, max int) (bool, error) {
		err := s.auth.Limit(ctx, key, max, loginWindow)
		var rl *sesam.RateLimitError
		if errors.Is(err, sesam.ErrRateLimited) || errors.As(err, &rl) {
			return true, nil
		}
		return false, err
	}
	clientLimited, err := limited(clientLimitKey, loginMaxPerClient)
	if err != nil {
		return sesam.User{}, "", newError(Internal, err)
	}
	addressLimited, err := limited(addressKey, loginMaxPerAddress)
	if err != nil {
		return sesam.User{}, "", newError(Internal, err)
	}
	// Counts this network's failures for the address; past 1, it failed
	// within the window.
	networkFailed, err := limited(networkFailKey, 1)
	if err != nil {
		return sesam.User{}, "", newError(Internal, err)
	}
	wrong := func() error {
		if clientLimited || addressLimited {
			return errThrottled
		}
		return errWrongCredentials
	}
	if addressLimited && (networkFailed || clientLimited) {
		// Guessing goes on from here: no password is checked.
		return sesam.User{}, "", errThrottled
	}
	if c.Password == "" {
		// Counted like a wrong password, without hashing anything.
		return sesam.User{}, "", wrong()
	}
	au, secret, _, err := s.pw.SignIn(ctx, password.Credentials{Identifier: email, Password: c.Password}, c.meta())
	if errors.Is(err, sesam.ErrInvalidCredentials) {
		return sesam.User{}, "", wrong()
	}
	if err != nil {
		return sesam.User{}, "", authError(err)
	}
	// A correct password is no failure: this client's and this network's
	// counts for the address start over, and the attempt is taken back
	// from the others (not reset: someone signing in must not give those
	// guessing a fresh allowance).
	for _, key := range []string{pairKey, networkFailKey} {
		if err := s.auth.ResetLimit(ctx, key); err != nil {
			slog.Warn("could not reset sign-in attempts", "err", err)
		}
	}
	for _, key := range []string{clientLimitKey, addressKey} {
		if err := s.auth.UndoLimit(ctx, key); err != nil {
			slog.Warn("could not reset sign-in attempts", "err", err)
		}
	}
	return au, secret, nil
}

// Setup creates the first user (an admin) with the one-time setup code and
// signs them in. Once a user exists it always answers Conflict.
func (s *Service) Setup(ctx context.Context, code string, c Credentials) (User, string, error) {
	if needed, err := s.SetupRequired(ctx); err != nil {
		return User{}, "", err
	} else if !needed {
		return User{}, "", errAlreadySetUp
	}
	key := "ownbridge:setup:" + clientKey(c.ClientIP)
	if err := s.auth.Limit(ctx, key, loginMaxPerName, loginWindow); err != nil {
		return User{}, "", authError(err)
	}
	want := s.SetupCode()
	got := strings.ToUpper(strings.TrimSpace(code))
	if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return User{}, "", coded(Invalid, "setup_code_wrong", "the setup code is wrong; it is in the server's log")
	}
	email, err := validUserEmail(c.Email)
	if err != nil {
		return User{}, "", err
	}
	if err := validatePassword(c.Password); err != nil {
		return User{}, "", err
	}
	release, ok := s.passwordCheck()
	if !ok {
		return User{}, "", errThrottled
	}
	au, err := s.pw.CreateUser(ctx, sesam.NewUser{Email: email}, c.Password)
	release()
	if errors.Is(err, sesam.ErrEmailTaken) {
		return User{}, "", errAlreadySetUp
	}
	if err != nil {
		return User{}, "", authError(err)
	}
	id, sealedKey, err := s.newUserKey()
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		return User{}, "", err
	}
	u, _, err := s.store.CreateUser(ctx, store.NewUser{ID: id, SealedKey: sealedKey, Email: email, AuthUserID: au.ID, Admin: true, FirstOnly: true,
		AllName: AllSpaceName, AllSlug: "all"})
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		if errors.Is(err, store.ErrConflict) {
			return User{}, "", errAlreadySetUp
		}
		return User{}, "", storeError(err)
	}
	if err := s.auth.ResetLimit(ctx, key); err != nil {
		slog.Warn("could not reset the attempts of the setup code", "err", err)
	}
	s.signin.mu.Lock()
	s.signin.setupCode = ""
	s.signin.mu.Unlock()
	secret, _, err := s.auth.SignIn(ctx, au, c.meta())
	if err != nil {
		return User{}, "", authError(err)
	}
	s.recordFor(ctx, u.ID, u.Email, "setup", u.Email, "first user created")
	return userView(u), secret, nil
}

// SignIn checks a user's address and password and starts a session; the
// session's secret goes into the cookie.
func (s *Service) SignIn(ctx context.Context, c Credentials) (User, string, error) {
	release, ok := s.passwordCheck()
	if !ok {
		return User{}, "", errThrottled
	}
	defer release()
	au, secret, err := s.signIn(ctx, c)
	if err != nil {
		return User{}, "", err
	}
	u, err := s.store.UserByAuthUserID(ctx, au.ID)
	if err != nil {
		// A sign-in user without a user (left over by a failed delete):
		// it signs in nowhere.
		s.endSession(ctx, secret)
		if errors.Is(err, store.ErrNotFound) {
			return User{}, "", errWrongCredentials
		}
		return User{}, "", storeError(err)
	}
	s.recordFor(ctx, u.ID, u.Email, "session.create", u.Email, "")
	return userView(u), secret, nil
}

// endSession ends a session that was started but must not be used.
func (s *Service) endSession(ctx context.Context, secret string) {
	if err := s.auth.SignOut(ctx, secret); err != nil {
		slog.Warn("could not end a session", "err", err)
	}
}

// SessionActor returns the actor of a session cookie value. Using a session
// keeps it alive, up to its full lifetime.
func (s *Service) SessionActor(ctx context.Context, secret string) (Actor, error) {
	if secret == "" {
		return Actor{}, errSessionEnded
	}
	sess, au, err := s.auth.Session(ctx, secret)
	if errors.Is(err, sesam.ErrUnauthenticated) {
		return Actor{}, errSessionEnded
	}
	if err != nil {
		return Actor{}, newError(Internal, err)
	}
	u, err := s.store.UserByAuthUserID(ctx, au.ID)
	if errors.Is(err, store.ErrNotFound) {
		return Actor{}, errSessionEnded
	}
	if err != nil {
		return Actor{}, storeError(err)
	}
	return Actor{UserID: u.ID, Email: u.Email, Admin: u.Admin, Via: ViaSession, sessionID: sess.ID}, nil
}

// SignOut ends the session with the cookie value secret.
func (s *Service) SignOut(ctx context.Context, secret string) error {
	if secret == "" {
		return nil
	}
	if err := s.auth.SignOut(ctx, secret); err != nil {
		return newError(Internal, err)
	}
	return nil
}

// Me returns the signed-in user.
func (s *Service) Me(ctx context.Context, a Actor) (User, error) {
	if err := needUser(a); err != nil {
		return User{}, err
	}
	u, err := s.store.User(ctx, a.UserID)
	if err != nil {
		return User{}, storeError(err)
	}
	return userView(u), nil
}

// Languages OwnBridge speaks in the web interface.
var languages = []string{"en", "de"}

// SetLanguage stores the signed-in user's language and returns them.
func (s *Service) SetLanguage(ctx context.Context, a Actor, language string) (User, error) {
	if err := needUser(a); err != nil {
		return User{}, err
	}
	ok := false
	for _, l := range languages {
		ok = ok || l == language
	}
	if !ok {
		return User{}, coded(Invalid, "language_unknown", `"{language}" is not a language OwnBridge speaks; choose en or de`, "language", language)
	}
	if err := s.store.SetUserLanguage(ctx, a.UserID, language); err != nil {
		return User{}, storeError(err)
	}
	return s.Me(ctx, a)
}

// ChangePassword replaces the signed-in user's password; their other
// sessions end.
func (s *Service) ChangePassword(ctx context.Context, a Actor, current, next string) error {
	if err := needUser(a); err != nil {
		return err
	}
	u, err := s.store.User(ctx, a.UserID)
	if err != nil {
		return storeError(err)
	}
	if u.AuthUserID == "" {
		return errorf(Internal, "the sign-in of %s is missing", u.Email)
	}
	key := "ownbridge:change:" + u.ID
	if err := s.auth.Limit(ctx, key, loginMaxPerName, loginWindow); err != nil {
		return authError(err)
	}
	if err := validatePassword(next); err != nil {
		return err
	}
	release, ok := s.passwordCheck()
	if !ok {
		return errThrottled
	}
	err = s.pw.ChangePassword(ctx, u.AuthUserID, current, next, a.sessionID)
	release()
	if err != nil {
		return authError(err)
	}
	if err := s.auth.ResetLimit(ctx, key); err != nil {
		slog.Warn("could not reset the attempts of a password change", "err", err)
	}
	s.record(ctx, a, "user.password", u.Email, "")
	return nil
}

// Users lists every user (admins only).
func (s *Service) Users(ctx context.Context, a Actor) ([]User, error) {
	if err := needAdmin(a); err != nil {
		return nil, err
	}
	list, err := s.store.Users(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	out := make([]User, len(list))
	for i, u := range list {
		out[i] = userView(u)
	}
	return out, nil
}

// CreateUser adds a user with a password the admin passes on; they get
// their own "all" space.
func (s *Service) CreateUser(ctx context.Context, a Actor, email, pw string, admin bool) (User, error) {
	if err := needAdmin(a); err != nil {
		return User{}, err
	}
	e, err := validUserEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := validatePassword(pw); err != nil {
		return User{}, err
	}
	taken := coded(Conflict, "user_address_taken", "there is a user with the address {address} already", "address", e)
	if _, err := s.store.UserByEmail(ctx, e); err == nil {
		return User{}, taken
	}
	release, ok := s.passwordCheck()
	if !ok {
		return User{}, errThrottled
	}
	au, err := s.pw.CreateUser(ctx, sesam.NewUser{Email: e}, pw)
	release()
	if errors.Is(err, sesam.ErrEmailTaken) {
		return User{}, taken
	}
	if err != nil {
		return User{}, authError(err)
	}
	id, sealedKey, err := s.newUserKey()
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		return User{}, err
	}
	u, _, err := s.store.CreateUser(ctx, store.NewUser{ID: id, SealedKey: sealedKey, Email: e, AuthUserID: au.ID, Admin: admin,
		AllName: AllSpaceName, AllSlug: allSlug()})
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		if errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrSlugTaken) {
			return User{}, taken
		}
		return User{}, storeError(err)
	}
	detail := "user"
	if admin {
		detail = "administrator"
	}
	s.record(ctx, a, "user.create", u.Email, detail)
	return userView(u), nil
}

// allSlug is the slug of a later user's "all" space (the first user's is
// "all"): "all-" and random letters. It is not taken from the person's
// address, because the metadata of every MCP address can be asked for
// without signing in, which would tell anyone who has an account here.
func allSlug() string { return "all-" + randomSlugPart(10) }

// randomSlugPart is n random characters that are valid in a slug and easy
// to read (no 0/o or 1/l).
func randomSlugPart(n int) string {
	const letters = "abcdefghijkmnpqrstuvwxyz23456789"
	b := randomBytes(n)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}

// DeleteUser removes another user with everything they have. Admins
// cannot remove themselves, so there is always one left.
func (s *Service) DeleteUser(ctx context.Context, a Actor, id string) error {
	if err := needAdmin(a); err != nil {
		return err
	}
	if id == a.UserID {
		return coded(Conflict, "delete_self", "you cannot remove yourself; ask another administrator")
	}
	s.signin.roles.Lock()
	defer s.signin.roles.Unlock()
	if err := s.stillAdmin(ctx, a); err != nil {
		return err
	}
	u, err := s.store.User(ctx, id)
	if err != nil {
		return storeError(err)
	}
	accesses, err := s.store.AccessesOfUser(ctx, u.ID)
	if err != nil {
		return storeError(err)
	}
	accounts, err := s.store.AccountsOfUser(ctx, u.ID)
	if err != nil {
		return storeError(err)
	}
	if err := s.store.DeleteUser(ctx, u.ID); err != nil {
		return storeError(err)
	}
	for _, acc := range accounts {
		s.accountChanged(acc.ID)
	}
	for _, ac := range accesses {
		s.revokeGrant(ctx, ac)
	}
	// Their data key went with the row; drop the opened copy too.
	s.secrets.Forget(u.ID)
	// The user is gone, so their sessions sign in nowhere any more; the
	// sign-in user goes with them.
	if u.AuthUserID != "" {
		s.dropAuthUser(ctx, u.AuthUserID)
	}
	s.record(ctx, a, "user.delete", u.Email, "")
	return nil
}

// UserUpdate changes a user (admins only); nil fields stay as they are.
// With the limits, admins of a shared installation keep one person from
// using it all up; 0 means no limit.
type UserUpdate struct {
	Admin       *bool `json:"admin"`
	MaxAccounts *int  `json:"max_accounts"`
	MaxSpaces   *int  `json:"max_spaces"`
	MaxAccesses *int  `json:"max_accesses"`
}

// maxLimit bounds the limits, so a typo cannot overflow anything.
const maxLimit = 1_000_000

// UpdateUser changes another user's role or limits. Admins cannot change
// their own role, so there is always one admin left.
func (s *Service) UpdateUser(ctx context.Context, a Actor, id string, up UserUpdate) (User, error) {
	if err := needAdmin(a); err != nil {
		return User{}, err
	}
	if up.Admin != nil && id == a.UserID {
		return User{}, coded(Conflict, "own_role", "you cannot change your own role; ask another administrator")
	}
	for _, v := range []*int{up.MaxAccounts, up.MaxSpaces, up.MaxAccesses} {
		if v != nil && (*v < 0 || *v > maxLimit) {
			return User{}, coded(Invalid, "limit_invalid", "a limit must be between 0 (no limit) and {max}", "max", strconv.Itoa(maxLimit))
		}
	}
	s.signin.roles.Lock()
	defer s.signin.roles.Unlock()
	if err := s.stillAdmin(ctx, a); err != nil {
		return User{}, err
	}
	u, err := s.store.UpdateUser(ctx, id, store.UserUpdate{Admin: up.Admin, MaxAccounts: up.MaxAccounts, MaxSpaces: up.MaxSpaces, MaxAccesses: up.MaxAccesses})
	if err != nil {
		return User{}, storeError(err)
	}
	s.record(ctx, a, "user.update", u.Email, fmt.Sprintf("administrator %t, at most %d accounts, %d spaces, %d accesses (0: no limit)",
		u.Admin, u.MaxAccounts, u.MaxSpaces, u.MaxAccesses))
	return userView(u), nil
}

// stillAdmin checks, with signin.roles held, that the acting admin is
// still one: the actor was read from the session before another admin may
// have demoted or removed them. Since admins never change or remove
// themselves, an admin acting under the lock always leaves one admin.
func (s *Service) stillAdmin(ctx context.Context, a Actor) error {
	u, err := s.store.User(ctx, a.UserID)
	if errors.Is(err, store.ErrNotFound) {
		return errAdminOnly
	}
	if err != nil {
		return storeError(err)
	}
	if !u.Admin {
		return errAdminOnly
	}
	return nil
}

// ResetUserPassword sets a new password for the user with the address and
// ends all their sessions: local recovery on the server's command line
// (ownbridge admin reset-password), never reachable over the network.
func (s *Service) ResetUserPassword(ctx context.Context, email, pw string) error {
	u, err := s.store.UserByEmail(ctx, email)
	if err != nil {
		return storeError(err)
	}
	if err := validatePassword(pw); err != nil {
		return err
	}
	if u.AuthUserID == "" {
		return errorf(Internal, "the sign-in of %s is missing", u.Email)
	}
	if err := s.pw.SetPassword(ctx, u.AuthUserID, pw); err != nil {
		return authError(err)
	}
	s.recordFor(ctx, u.ID, System.label(), "user.password-reset", u.Email, "on the command line")
	return nil
}

// NewPassword makes a random password that meets the rules, for the
// command line reset.
func NewPassword() string { return randomString(18) }
