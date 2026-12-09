package control

// From ownmail internal/control/actor.go (main), adapted: users instead of
// admins; only sessions act through the web API (programs use accesses,
// resolve.go).

// How an actor authenticated.
const (
	ViaSession = "session"
	ViaSystem  = "system"
)

// Actor is who performs an operation. Front doors get one from
// SessionActor; the zero Actor may do nothing. Every user sees and changes
// only their own accounts, spaces and accesses; admins additionally manage
// users. Programs never act as an Actor: they reach the accounts through an
// Access (resolve.go), which carries its own rights.
type Actor struct {
	// UserID is the user's id; Email their address.
	UserID string
	Email  string
	// Admin: the user manages users.
	Admin bool
	Via   string // "session" | "system"

	// sessionID is the session's id, kept on a password change.
	sessionID string
}

// System is OwnBridge itself (the command line, background work).
var System = Actor{Email: "system", Admin: true, Via: ViaSystem}

func (a Actor) authenticated() bool {
	switch a.Via {
	case ViaSession:
		return a.UserID != ""
	case ViaSystem:
		return true
	}
	return false
}

// label names the actor in the activity log.
func (a Actor) label() string { return a.Email }

var errSignInNeeded = coded(Unauthenticated, "sign_in_needed", "please sign in")

func needAuth(a Actor) error {
	if !a.authenticated() {
		return errSignInNeeded
	}
	return nil
}

// needUser: an operation on the actor's own data, which needs a signed-in
// user (not the system, which owns nothing).
func needUser(a Actor) error {
	if a.Via != ViaSession || a.UserID == "" {
		return errSignInNeeded
	}
	return nil
}

var errAdminOnly = coded(Forbidden, "admin_only", "only administrators can do this")

func needAdmin(a Actor) error {
	if err := needAuth(a); err != nil {
		return err
	}
	if !a.Admin {
		return errAdminOnly
	}
	return nil
}
