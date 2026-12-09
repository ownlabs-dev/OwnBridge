package control

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

func TestSetupAndUsers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	code := e.svc.SetupCode()
	if code == "" {
		t.Fatal("no setup code")
	}
	_, _, err := e.svc.Setup(ctx, "WRONG", Credentials{Email: "ann@example.com", Password: "long-enough-pw", ClientIP: "192.0.2.1"})
	wantCode(t, err, "setup_code_wrong")
	u, secret, err := e.svc.Setup(ctx, strings.ToLower(code), Credentials{Email: "Ann@Example.com", Password: "long-enough-pw", ClientIP: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	if !u.Admin || u.Email != "ann@example.com" || secret == "" || e.svc.SetupCode() != "" {
		t.Fatalf("%+v %q", u, secret)
	}
	_, _, err = e.svc.Setup(ctx, code, Credentials{Email: "eve@example.com", Password: "long-enough-pw"})
	wantCode(t, err, "already_set_up")

	ann, err := e.svc.SessionActor(ctx, secret)
	if err != nil || ann.UserID != u.ID || !ann.Admin {
		t.Fatalf("%+v %v", ann, err)
	}
	if e.allSpace(t, ann).Slug != "all" {
		t.Fatal("first user's all space is not \"all\"")
	}

	// Users made by the admin get "all-" and random letters, never their
	// address.
	bob, err := e.svc.CreateUser(ctx, ann, "bob@example.com", "long-enough-pw", false)
	if err != nil {
		t.Fatal(err)
	}
	bob2, err := e.svc.CreateUser(ctx, ann, "bob@other.example", "long-enough-pw", false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CreateUser(ctx, ann, "BOB@example.com", "long-enough-pw", false)
	wantCode(t, err, "user_address_taken")
	_, err = e.svc.CreateUser(ctx, ann, "short@example.com", "short", false)
	wantCode(t, err, "password_length")

	_, bobSecret, err := e.svc.SignIn(ctx, Credentials{Email: "bob@example.com", Password: "long-enough-pw", ClientIP: "192.0.2.2"})
	if err != nil {
		t.Fatal(err)
	}
	bobActor, _ := e.svc.SessionActor(ctx, bobSecret)
	bobSlug := e.allSpace(t, bobActor).Slug
	if !strings.HasPrefix(bobSlug, "all-") || strings.Contains(bobSlug, "bob") {
		t.Fatalf("bob's slug %q", bobSlug)
	}
	_, b2Secret, _ := e.svc.SignIn(ctx, Credentials{Email: "bob@other.example", Password: "long-enough-pw", ClientIP: "192.0.2.2"})
	b2Actor, _ := e.svc.SessionActor(ctx, b2Secret)
	if got := e.allSpace(t, b2Actor).Slug; !strings.HasPrefix(got, "all-") || got == bobSlug {
		t.Fatalf("second bob's slug %q", got)
	}
	_, _, err = e.svc.SignIn(ctx, Credentials{Email: "bob@example.com", Password: "wrong-password", ClientIP: "192.0.2.2"})
	wantCode(t, err, "wrong_credentials")

	// Non-admins do not manage users.
	_, err = e.svc.Users(ctx, bobActor)
	wantCode(t, err, "admin_only")
	_, err = e.svc.CreateUser(ctx, bobActor, "x@example.com", "long-enough-pw", false)
	wantCode(t, err, "admin_only")
	wantCode(t, e.svc.DeleteUser(ctx, bobActor, bob2.ID), "admin_only")
	wantCode(t, e.svc.DeleteUser(ctx, ann, ann.UserID), "delete_self")

	// Language and password.
	if me, err := e.svc.SetLanguage(ctx, bobActor, "de"); err != nil || me.Language != "de" {
		t.Fatalf("%+v %v", me, err)
	}
	_, err = e.svc.SetLanguage(ctx, bobActor, "fr")
	wantCode(t, err, "language_unknown")
	wantCode(t, e.svc.ChangePassword(ctx, bobActor, "wrong-current", "another-long-pw"), "current_password_wrong")
	if err := e.svc.ChangePassword(ctx, bobActor, "long-enough-pw", "another-long-pw"); err != nil {
		t.Fatal(err)
	}

	// Deleting a user ends their sessions.
	if err := e.svc.DeleteUser(ctx, ann, bob.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.SessionActor(ctx, bobSecret)
	wantKind(t, err, Unauthenticated)

	// Command line reset.
	if err := e.svc.ResetUserPassword(ctx, "bob@other.example", "brand-new-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SessionActor(ctx, b2Secret); KindOf(err) != Unauthenticated {
		t.Fatal("session survived a reset")
	}
}

func TestLimits(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com", true)
	ann := e.user(t, "ann@example.com", false)
	one := 1
	if _, err := e.svc.UpdateUser(ctx, ann, ann.UserID, UserUpdate{MaxAccounts: &one}); CodeOf(err) != "admin_only" {
		t.Fatalf("non-admin changed limits: %v", err)
	}
	u, err := e.svc.UpdateUser(ctx, admin, ann.UserID, UserUpdate{MaxAccounts: &one, MaxSpaces: &one, MaxAccesses: &one})
	if err != nil || u.MaxAccounts != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	yes := true
	_, err = e.svc.UpdateUser(ctx, admin, admin.UserID, UserUpdate{Admin: &yes})
	wantCode(t, err, "own_role")
	neg := -1
	_, err = e.svc.UpdateUser(ctx, admin, ann.UserID, UserUpdate{MaxSpaces: &neg})
	wantCode(t, err, "limit_invalid")

	e.account(t, ann, "ann@example.com")
	_, err = e.svc.CreateAccount(ctx, ann, accountInput("ann2@example.com"))
	wantCode(t, err, "limit_reached")
	if ParamsOf(err)["what"] != "accounts" || ParamsOf(err)["max"] != "1" {
		t.Fatalf("params %v", ParamsOf(err))
	}
	if _, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "One"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "Two"})
	wantCode(t, err, "limit_reached")
	sp := e.allSpace(t, ann)
	if _, err := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "b"})
	wantCode(t, err, "limit_reached")
}

// TestIsolation: a user never sees or changes another user's accounts,
// spaces or accesses; the answer is always "not found".
func TestIsolation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", true) // an admin, which changes nothing here
	bob := e.user(t, "bob@example.com", false)
	annAll := e.allSpace(t, ann)
	acc := e.account(t, ann, "ann@work.example", annAll.ID)
	sp, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "Ann's", Accounts: []SpaceAccount{{AccountID: acc.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	na, err := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	bobAcc := e.account(t, bob, "bob@work.example")

	cases := []struct {
		name string
		call func() error
	}{
		{"get account", func() error { _, err := e.svc.Account(ctx, bob, acc.ID); return err }},
		{"account input", func() error { _, err := e.svc.AccountInput(ctx, bob, acc.ID); return err }},
		{"update account", func() error {
			_, err := e.svc.UpdateAccount(ctx, bob, acc.ID, accountInput("x@example.com"))
			return err
		}},
		{"delete account", func() error { return e.svc.DeleteAccount(ctx, bob, acc.ID) }},
		{"test with stored passwords", func() error {
			_, err := e.svc.TestAccount(ctx, bob, TestAccountInput{ID: acc.ID, AccountInput: accountInput("ann@work.example")})
			return err
		}},
		{"get space", func() error { _, err := e.svc.Space(ctx, bob, sp.ID); return err }},
		{"get all space", func() error { _, err := e.svc.Space(ctx, bob, annAll.ID); return err }},
		{"get account space", func() error { _, err := e.svc.Space(ctx, bob, acc.SpaceID); return err }},
		{"update space", func() error {
			_, err := e.svc.UpdateSpace(ctx, bob, sp.ID, SpaceInput{Name: "x", Slug: sp.Slug})
			return err
		}},
		{"delete space", func() error { return e.svc.DeleteSpace(ctx, bob, sp.ID) }},
		{"list accesses", func() error { _, err := e.svc.Accesses(ctx, bob, sp.ID); return err }},
		{"create access", func() error { _, err := e.svc.CreateAccess(ctx, bob, sp.ID, AccessInput{Name: "x"}); return err }},
		{"delete access", func() error { return e.svc.DeleteAccess(ctx, bob, na.Access.ID) }},
		{"space with another's account", func() error {
			_, err := e.svc.CreateSpace(ctx, bob, SpaceInput{Name: "steal", Accounts: []SpaceAccount{{AccountID: acc.ID}}})
			return err
		}},
		{"add another's account to own space", func() error {
			bobAll := e.allSpace(t, bob)
			_, err := e.svc.UpdateSpace(ctx, bob, bobAll.ID, SpaceInput{Name: "All", Slug: bobAll.Slug,
				Accounts: []SpaceAccount{{AccountID: bobAcc.ID}, {AccountID: acc.ID}}})
			return err
		}},
		{"new account into another's space", func() error {
			in := accountInput("bob2@work.example")
			in.Spaces = []string{annAll.ID}
			_, err := e.svc.CreateAccount(ctx, bob, in)
			return err
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { wantKind(t, c.call(), NotFound) })
	}
	// Lists show only one's own.
	accs, _ := e.svc.Accounts(ctx, bob)
	if len(accs) != 1 || accs[0].ID != bobAcc.ID {
		t.Fatalf("bob sees %+v", accs)
	}
	spaces, _ := e.svc.Spaces(ctx, bob)
	for _, s := range spaces {
		if s.ID == sp.ID || s.ID == annAll.ID {
			t.Fatal("bob sees ann's space")
		}
	}
	// Nothing of ann's changed.
	if _, err := e.svc.Account(ctx, ann, acc.ID); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.svc.Accesses(ctx, ann, sp.ID); len(v) != 1 {
		t.Fatal("ann's access is gone")
	}
	// Nobody signed in may do nothing.
	_, err = e.svc.Accounts(ctx, Actor{})
	wantKind(t, err, Unauthenticated)
}

func TestSlugRules(t *testing.T) {
	for _, c := range []struct {
		slug string
		ok   bool
	}{
		{"work", true}, {"a1-b2", true}, {"-x-", true}, {strings.Repeat("a", 40), true},
		{"", false}, {strings.Repeat("a", 41), false}, {"Work", false}, {"wörk", false}, {"a b", false}, {"a_b", false}, {"a.b", false},
		{"a", false}, {"api", false}, {"oauth", false}, {"well-known", false},
	} {
		if err := ValidateSlug(c.slug); (err == nil) != c.ok {
			t.Errorf("ValidateSlug(%q) = %v", c.slug, err)
		}
	}
	for in, want := range map[string]string{
		"Work & Play":     "work-play",
		"Büro Müller":     "buro-muller",
		"Straße":          "strasse",
		"  --x--  ":       "x",
		"!!!":             "",
		"ann@example.com": "ann-example-com",
	} {
		if got := slugify(in, 36); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if slugFromName("API") != "space" || slugFromName("***") != "space" {
		t.Error("reserved or empty name slug")
	}

	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	bob := e.user(t, "bob@example.com", false)
	_, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "X", Slug: "api"})
	wantCode(t, err, "slug_reserved")
	_, err = e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "X", Slug: "Bad Slug"})
	wantCode(t, err, "slug_invalid")
	s1, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "Team"})
	if err != nil || s1.Slug != "team" || s1.URL != "https://bridge.example.com/mcp/team" {
		t.Fatalf("%+v %v", s1, err)
	}
	// A derived slug is numbered, also across users; a chosen one is not.
	s2, err := e.svc.CreateSpace(ctx, bob, SpaceInput{Name: "Team"})
	if err != nil || s2.Slug != "team-2" {
		t.Fatalf("%+v %v", s2, err)
	}
	_, err = e.svc.CreateSpace(ctx, bob, SpaceInput{Name: "Mine", Slug: "team"})
	wantCode(t, err, "slug_taken")
	_, err = e.svc.UpdateSpace(ctx, bob, s2.ID, SpaceInput{Name: "Team", Slug: "all"})
	wantCode(t, err, "slug_taken")
	// The all space's slug can be changed; it cannot be deleted.
	all := e.allSpace(t, ann)
	upd, err := e.svc.UpdateSpace(ctx, ann, all.ID, SpaceInput{Name: all.Name, Slug: "ann-all"})
	if err != nil || upd.Slug != "ann-all" {
		t.Fatalf("%+v %v", upd, err)
	}
	wantCode(t, e.svc.DeleteSpace(ctx, ann, all.ID), "space_not_deletable")
	// An account space: shown with the account, /mcp/a/, accounts fixed.
	acc := e.account(t, ann, "ann@work.example")
	if strings.Contains(acc.SpaceSlug, "ann") || acc.SpaceURL != "https://bridge.example.com/mcp/a/"+acc.SpaceSlug {
		t.Fatalf("%+v", acc)
	}
	other := e.account(t, ann, "ann@home.example")
	_, err = e.svc.UpdateSpace(ctx, ann, acc.SpaceID, SpaceInput{Name: "x", Slug: acc.SpaceSlug,
		Accounts: []SpaceAccount{{AccountID: acc.ID}, {AccountID: other.ID}}})
	wantCode(t, err, "space_accounts_fixed")
	upd, err = e.svc.UpdateSpace(ctx, ann, acc.SpaceID, SpaceInput{Name: "x", Slug: acc.SpaceSlug,
		Accounts: []SpaceAccount{{AccountID: acc.ID, Drafts: true}}})
	if err != nil || !upd.Accounts[0].Drafts {
		t.Fatalf("%+v %v", upd, err)
	}
	wantCode(t, e.svc.DeleteSpace(ctx, ann, acc.SpaceID), "space_not_deletable")
	list, _ := e.svc.Spaces(ctx, ann)
	for _, sp := range list {
		if sp.Kind == KindAccount {
			t.Fatal("account space listed with spaces")
		}
	}
	// Deleting the account takes its space.
	if err := e.svc.DeleteAccount(ctx, ann, acc.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Space(ctx, ann, acc.SpaceID)
	wantKind(t, err, NotFound)
}

func TestRecipientsAndRights(t *testing.T) {
	for _, c := range []struct {
		in, want string
	}{
		{"Ann@Example.com", "ann@example.com"}, {" @Example.COM ", "@example.com"},
		{"@", ""}, {"@localhost", ""}, {"ann", ""}, {"@1.2.3.4", ""}, {"a@b", ""},
	} {
		got, err := NormalizePattern(c.in)
		if c.want == "" && err == nil || c.want != "" && got != c.want {
			t.Errorf("NormalizePattern(%q) = %q, %v", c.in, got, err)
		}
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = "user@d" + strconv.Itoa(i) + ".example"
	}
	_, err := normalizePatterns(many)
	wantCode(t, err, "too_many_recipients")
	if !matchPattern([]string{"@example.com"}, "Bob@EXAMPLE.com") || matchPattern([]string{"@example.com"}, "bob@sub.example.com") ||
		!matchPattern([]string{"ann@x.de"}, "ann@x.de") || matchPattern([]string{"ann@x.de"}, "bob@x.de") {
		t.Fatal("matchPattern")
	}

	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	_, err = e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "x", Accounts: []SpaceAccount{{AccountID: acc.ID, SendPolicy: "everyone"}}})
	wantCode(t, err, "send_policy_invalid")
	_, err = e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "x", Accounts: []SpaceAccount{{AccountID: acc.ID, Calendar: "admin"}}})
	wantCode(t, err, "right_invalid")
	sp, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "x", Accounts: []SpaceAccount{{AccountID: acc.ID, Send: true,
		AllowedRecipients: []string{"Bob@X.de", "@Y.de", "bob@x.de", ""}}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := sp.Accounts[0].AllowedRecipients; len(got) != 2 || sp.Accounts[0].SendPolicy != PolicyAllowlist || sp.Accounts[0].Calendar != RightNone {
		t.Fatalf("%+v", sp.Accounts[0])
	}
}

func TestResolveToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	bob := e.user(t, "bob@example.com", false)
	all := e.allSpace(t, ann)
	work := e.account(t, ann, "ann@work.example", all.ID)
	home := e.account(t, ann, "ann@home.example", all.ID)
	_ = e.account(t, bob, "bob@work.example")
	full := SpaceAccount{AccountID: work.ID, Drafts: true, Organise: true, Send: true, SendPolicy: PolicyAllowlist, Confirm: true,
		AllowedRecipients: []string{"@partner.example"}, Calendar: RightWrite, Contacts: RightWrite}
	sp, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "Team", DefaultAccountID: home.ID,
		Accounts: []SpaceAccount{full, {AccountID: home.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(spaceID string, in AccessInput) string {
		t.Helper()
		na, err := e.svc.CreateAccess(ctx, ann, spaceID, in)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(na.Token, "obr_") || len(na.Token) != 4+43 {
			t.Fatalf("token %q", na.Token)
		}
		return na.Token
	}
	tok := mk(sp.ID, AccessInput{Name: "full"})

	acc, err := e.svc.ResolveToken(ctx, tok, "")
	if err != nil {
		t.Fatal(err)
	}
	if acc.Space.Slug != "team" || acc.Space.Kind != KindCustom || acc.UserID != ann.UserID || len(acc.Accounts) != 2 {
		t.Fatalf("%+v", acc)
	}
	if g, err := acc.Account(""); err != nil || g.AccountID != home.ID || !g.Default {
		t.Fatalf("default %+v %v", g, err)
	}
	if _, err := acc.MaySend("ANN@work.example"); err != nil {
		t.Fatal(err)
	}
	_, err = acc.MaySend("ann@home.example")
	wantCode(t, err, "right_missing")
	_, err = acc.Account("bob@work.example")
	wantCode(t, err, "mailbox_not_in_space")
	g, _ := acc.Account("ann@work.example")
	if !acc.RecipientAllowed(g, "x@partner.example") || acc.RecipientAllowed(g, "x@evil.example") {
		t.Fatal("allowlist")
	}
	if _, err := acc.MayCalendar("ann@work.example", true); err != nil {
		t.Fatal(err)
	}
	if _, err := acc.MayContacts("ann@home.example", false); CodeOf(err) != "right_missing" {
		t.Fatal("contacts read without the right")
	}

	// The token's own slug works, others do not.
	if _, err := e.svc.ResolveToken(ctx, tok, "team"); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ResolveToken(ctx, tok, all.Slug)
	wantKind(t, err, NotFound)
	_, err = e.svc.ResolveToken(ctx, tok, "all-bob")
	wantKind(t, err, NotFound)
	_, err = e.svc.ResolveToken(ctx, tok, "nope")
	wantKind(t, err, NotFound)
	for _, bad := range []string{"", "obr_", "obr_x", "oma_" + tok[4:], tok + "x", strings.Repeat("obr_", 100)} {
		_, err = e.svc.ResolveToken(ctx, bad, "")
		wantKind(t, err, Unauthenticated)
	}

	// Narrowing.
	ro, err := e.svc.ResolveToken(ctx, mk(sp.ID, AccessInput{Name: "ro", ReadOnly: true}), "team")
	if err != nil {
		t.Fatal(err)
	}
	g, _ = ro.Account("ann@work.example")
	if g.Drafts || g.Organise || g.Send || g.Confirm || g.Calendar != RightRead || g.Contacts != RightRead || !g.Read {
		t.Fatalf("read only %+v", g)
	}
	for _, f := range []func(string) (*AccountGrant, error){ro.MayDraft, ro.MayOrganise, ro.MaySend} {
		if _, err := f("ann@work.example"); CodeOf(err) != "right_missing" {
			t.Fatal("read-only access may change")
		}
	}
	if ro.RecipientAllowed(g, "x@partner.example") {
		t.Fatal("read-only access may send")
	}
	ns, _ := e.svc.ResolveToken(ctx, mk(sp.ID, AccessInput{Name: "ns", NoSend: true}), "")
	g, _ = ns.Account("ann@work.example")
	if g.Send || !g.Drafts || !g.Organise || g.Calendar != RightWrite {
		t.Fatalf("no send %+v", g)
	}

	// An account space at its slug.
	asp, err := e.svc.ResolveToken(ctx, mk(work.SpaceID, AccessInput{Name: "a"}), work.SpaceSlug)
	if err != nil || asp.Space.Kind != KindAccount || len(asp.Accounts) != 1 || !asp.Accounts[0].Default {
		t.Fatalf("%+v %v", asp, err)
	}

	// Expiry.
	exp := mk(sp.ID, AccessInput{Name: "exp", ExpiresInDays: 1})
	e.advance(25 * time.Hour)
	_, err = e.svc.ResolveToken(ctx, exp, "")
	wantCode(t, err, "access_expired")

	// last_used_at is written at most once a minute.
	e.svc.ResolveToken(ctx, tok, "")
	list, _ := e.svc.Accesses(ctx, ann, sp.ID)
	first := *list[0].LastUsedAt
	e.advance(10 * time.Second)
	e.svc.ResolveToken(ctx, tok, "")
	list, _ = e.svc.Accesses(ctx, ann, sp.ID)
	if !list[0].LastUsedAt.Equal(first) {
		t.Fatal("touched twice within a minute")
	}
	e.advance(time.Minute)
	e.svc.ResolveToken(ctx, tok, "")
	list, _ = e.svc.Accesses(ctx, ann, sp.ID)
	if list[0].LastUsedAt.Equal(first) {
		t.Fatal("not touched after a minute")
	}

	// A deleted access stops at once; deleting the space takes its accesses.
	if err := e.svc.DeleteAccess(ctx, ann, list[0].ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ResolveToken(ctx, tok, "")
	wantKind(t, err, Unauthenticated)
	ns2 := mk(sp.ID, AccessInput{Name: "x"})
	if err := e.svc.DeleteSpace(ctx, ann, sp.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ResolveToken(ctx, ns2, "")
	wantKind(t, err, Unauthenticated)
}

func TestOAuthAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	bob := e.user(t, "bob@example.com", false)
	all := e.allSpace(t, ann)
	e.account(t, ann, "ann@work.example", all.ID)
	var revoked []string
	e.svc.OnOAuthAccessDeleted(func(ctx context.Context, grantID string) { revoked = append(revoked, grantID) })

	_, err := e.svc.CreateOAuthAccess(ctx, bob.UserID, all.ID, "client", "g0", "Evil", false, false)
	wantKind(t, err, NotFound)
	v, err := e.svc.CreateOAuthAccess(ctx, ann.UserID, all.ID, "client", "g1", "Claude", false, true)
	if err != nil || v.Kind != "oauth" || v.ClientName != "Claude" {
		t.Fatalf("%+v %v", v, err)
	}
	_, err = e.svc.ResolveOAuth(ctx, "g1", "")
	wantKind(t, err, NotFound)
	_, err = e.svc.ResolveOAuth(ctx, "g1", "all-bob")
	wantKind(t, err, NotFound)
	acc, err := e.svc.ResolveOAuth(ctx, "g1", all.Slug)
	if err != nil || acc.Kind != "oauth" || !acc.NoSend {
		t.Fatalf("%+v %v", acc, err)
	}
	if err := e.svc.DeleteOAuthAccessByGrant(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ResolveOAuth(ctx, "g1", all.Slug)
	wantKind(t, err, Unauthenticated)
	// Deleting the access in the web interface revokes the grant.
	v, _ = e.svc.CreateOAuthAccess(ctx, ann.UserID, all.ID, "client", "g2", "Claude", false, false)
	if err := e.svc.DeleteAccess(ctx, ann, v.ID); err != nil {
		t.Fatal(err)
	}
	if len(revoked) != 1 || revoked[0] != "g2" {
		t.Fatalf("revoked %v", revoked)
	}
}

func TestAccountSecrets(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	all := e.allSpace(t, ann)
	in := accountInput("Ann@Work.example")
	in.Spaces = []string{all.ID}
	in.Identities = []Identity{{Address: "Sales@Work.example", DisplayName: "Sales"}, {Address: "ann@work.example"}}
	acc, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil {
		t.Fatal(err)
	}
	if acc.Address != "ann@work.example" || acc.IMAP.User != "ann@work.example" || acc.SMTP.User != "ann@work.example" ||
		!acc.Has.IMAP || acc.Has.SMTP || acc.Has.DAV || len(acc.Identities) != 1 || acc.SentCopy != SentCopyAuto {
		t.Fatalf("%+v", acc)
	}
	// Added to the all space read only.
	all = e.allSpace(t, ann)
	if len(all.Accounts) != 1 || all.Accounts[0].Send || all.Accounts[0].Drafts || all.DefaultAccountID != acc.ID {
		t.Fatalf("%+v", all)
	}
	// Stored sealed, opened only by AccountCreds.
	raw, _ := e.st.Account(ctx, acc.ID)
	if raw.SecretIMAP == "" || strings.Contains(raw.SecretIMAP, testPassword) {
		t.Fatal("password not sealed")
	}
	b, _ := json.Marshal(acc)
	if strings.Contains(string(b), testPassword) || strings.Contains(string(b), raw.SecretIMAP) {
		t.Fatal("password in the account view")
	}
	c, err := e.svc.AccountCreds(ctx, acc.ID, secrets.KindSMTP)
	if err != nil || c.Password != testPassword || c.Host != "smtp.example.com" || c.Port != 465 {
		t.Fatalf("%+v %v", c, err)
	}
	// A sealed value copied to another account does not open there.
	other := e.account(t, ann, "ann@home.example")
	o, _ := e.st.Account(ctx, other.ID)
	o.SecretIMAP = raw.SecretIMAP
	if _, err := e.st.UpdateAccount(ctx, ann.UserID, o, false); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AccountCreds(ctx, other.ID, secrets.KindIMAP)
	wantCode(t, err, "secret_unreadable")

	// Changing other fields keeps the password; another server needs it again.
	in2, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	in2.Name = "Renamed"
	if v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in2); err != nil || v.Name != "Renamed" || !v.Has.IMAP {
		t.Fatalf("%+v %v", v, err)
	}
	in2.IMAP.Host = "evil.example.net"
	_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in2)
	wantCode(t, err, "password_for_new_server")
	in2.IMAP.Host = "imap.example.com"
	in2.SMTP.Host = "evil.example.net"
	_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in2)
	wantCode(t, err, "password_for_new_server")
	in2.Passwords.SMTP = strPtr("smtp-own-password")
	v, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in2)
	if err != nil || !v.Has.SMTP {
		t.Fatalf("%+v %v", v, err)
	}
	if c, _ := e.svc.AccountCreds(ctx, acc.ID, secrets.KindSMTP); c.Password != "smtp-own-password" {
		t.Fatal("own SMTP password not used")
	}
	in2.Passwords = PasswordsInput{IMAP: strPtr("")}
	_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in2)
	wantCode(t, err, "account_password_required")
	// Adding calendars without a password would send IMAP's to a new host.
	in3, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	in3.DAV.CalendarURL = "https://dav.example.com/cal/"
	_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in3)
	wantCode(t, err, "password_for_new_server")
	in3.Passwords.DAV = strPtr("dav-password")
	if _, err := e.svc.UpdateAccount(ctx, ann, acc.ID, in3); err != nil {
		t.Fatal(err)
	}
	d, err := e.svc.AccountDAVCreds(ctx, acc.ID)
	if err != nil || d.Password != "dav-password" || d.CalendarURL != "https://dav.example.com/cal/" {
		t.Fatalf("%+v %v", d, err)
	}

	// Validation.
	bad := accountInput("ann@x.example")
	bad.IMAP.TLS = "none"
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "tls_invalid")
	bad = accountInput("ann@x.example")
	bad.DAV.CalendarURL = "http://dav.example.com/"
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "dav_url_invalid")
	bad = accountInput("ann@x.example")
	bad.Passwords.IMAP = nil
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "account_password_required")
	bad = accountInput("ann@x.example")
	bad.Pins.IMAP = "zz"
	_, err = e.svc.CreateAccount(ctx, ann, bad)
	wantCode(t, err, "pin_invalid")

	// The connection test scrubs passwords from what servers answer and
	// keeps the result with the account.
	cur, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	rep, err := e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: cur})
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(rep)
	if strings.Contains(string(b), testPassword) || strings.Contains(string(b), "smtp-own-password") || !strings.Contains(string(b), "***") {
		t.Fatalf("report %s", b)
	}
	if v, _ := e.svc.Account(ctx, ann, acc.ID); v.CheckCode != "auth_failed" || v.CheckedAt == nil {
		t.Fatalf("check %+v", v)
	}
	// A test without id needs the password.
	tin := TestAccountInput{AccountInput: accountInput("new@example.com")}
	tin.Passwords = PasswordsInput{}
	_, err = e.svc.TestAccount(ctx, ann, tin)
	wantCode(t, err, "account_password_required")
	if d, err := e.svc.Autodetect(ctx, ann, "x@example.com"); err != nil || d.IMAP.Port != 993 {
		t.Fatalf("%+v %v", d, err)
	}
	// Nothing in the activity log names the password.
	acts, _ := e.svc.Activities(ctx, ann, 0)
	b, _ = json.Marshal(acts)
	if len(acts) == 0 || strings.Contains(string(b), testPassword) {
		t.Fatalf("activity %s", b)
	}
	// Deleting the user drops their key: copies of their secrets are
	// unreadable even with the row back (it is gone with the user).
	admin := e.user(t, "admin@example.com", true)
	if err := e.svc.DeleteUser(ctx, admin, ann.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Account(ctx, acc.ID); KindOf(storeError(err)) != NotFound {
		t.Fatal("account survived its user")
	}
}

func TestSendMarks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	if _, err := e.svc.UpdateSpace(ctx, ann, acc.SpaceID, SpaceInput{Name: "w", Slug: acc.SpaceSlug,
		Accounts: []SpaceAccount{{AccountID: acc.ID, Send: true, SendPolicy: PolicyAnyone}}}); err != nil {
		t.Fatal(err)
	}
	na, _ := e.svc.CreateAccess(ctx, ann, acc.SpaceID, AccessInput{Name: "p"})
	access, err := e.svc.ResolveToken(ctx, na.Token, acc.SpaceSlug)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := e.svc.ReserveSendMarks(ctx, access, acc.ID, 60)
	if err != nil {
		t.Fatal(err)
	}
	rel(true)
	rel2, err := e.svc.ReserveSendMarks(ctx, access, acc.ID, 40)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ReserveSendMarks(ctx, access, acc.ID, 1)
	wantCode(t, err, "send_cap_reached")
	rel2(false) // not sent: given back
	if _, err := e.svc.ReserveSendMarks(ctx, access, acc.ID, 40); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.ReserveSendMarks(ctx, access, acc.ID, 1)
	wantCode(t, err, "send_cap_reached")
	e.advance(SendWindow + time.Second)
	if _, err := e.svc.ReserveSendMarks(ctx, access, acc.ID, 100); err != nil {
		t.Fatal("window did not roll", err)
	}
	ro, _ := e.svc.CreateAccess(ctx, ann, acc.SpaceID, AccessInput{Name: "ro", ReadOnly: true})
	roAccess, _ := e.svc.ResolveToken(ctx, ro.Token, "")
	_, err = e.svc.ReserveSendMarks(ctx, roAccess, acc.ID, 1)
	wantCode(t, err, "right_missing")
}

func TestPendingLifecycle(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	bob := e.user(t, "bob@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	if _, err := e.svc.UpdateSpace(ctx, ann, acc.SpaceID, SpaceInput{Name: "w", Slug: acc.SpaceSlug,
		Accounts: []SpaceAccount{{AccountID: acc.ID, Send: true, Confirm: true, SendPolicy: PolicyAllowlist, AllowedRecipients: []string{"@partner.example"}}}}); err != nil {
		t.Fatal(err)
	}
	na, _ := e.svc.CreateAccess(ctx, ann, acc.SpaceID, AccessInput{Name: "prog"})
	access, _ := e.svc.ResolveToken(ctx, na.Token, "")
	msg := []byte("From: Ann <ann@work.example>\r\nTo: x@partner.example\r\nSubject: Hello\r\n\r\nSecret mail body text " + strings.Repeat("p", 400) + "\r\n")
	queue := func() QueuedSend {
		t.Helper()
		q, err := e.svc.QueuePending(ctx, access, acc.ID, PendingMessage{From: "ann@work.example", Rcpt: []string{"x@partner.example"}, Message: msg})
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	q := queue()
	if !q.ExpiresAt.Equal(e.clock().Add(PendingTTL)) {
		t.Fatalf("expires %v", q.ExpiresAt)
	}
	// Stored sealed.
	rows, _ := e.st.PendingOfUser(ctx, ann.UserID, e.clock())
	if len(rows) != 1 || strings.Contains(string(rows[0].Sealed), "Secret mail") || strings.Contains(string(rows[0].Summary), "Hello") {
		t.Fatal("pending not sealed")
	}
	list, err := e.svc.PendingSends(ctx, ann)
	if err != nil || len(list) != 1 || list[0].Subject != "Hello" || list[0].Account != "ann@work.example" ||
		!strings.Contains(list[0].Text, "Secret mail body text "+strings.Repeat("p", 400)) || list[0].To[0].Email != "x@partner.example" || list[0].From.Name != "Ann" {
		t.Fatalf("%+v %v", list, err)
	}
	if l, _ := e.svc.PendingSends(ctx, bob); len(l) != 0 {
		t.Fatal("bob sees ann's queue")
	}
	wantKind(t, e.svc.SendPending(ctx, bob, q.ID), NotFound)
	wantKind(t, e.svc.DiscardPending(ctx, bob, q.ID), NotFound)

	// A failed send keeps the message waiting; the server's words stay out.
	e.sender.fail = true
	err = e.svc.SendPending(ctx, ann, q.ID)
	wantCode(t, err, "send_failed")
	if strings.Contains(err.Error(), "550") {
		t.Fatal("server text in the error")
	}
	e.sender.fail = false
	if err := e.svc.SendPending(ctx, ann, q.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.sender.sent) != 1 || string(e.sender.sent[0].msg) != string(msg) || e.sender.sent[0].accountID != acc.ID ||
		e.sender.sent[0].from != "ann@work.example" || e.sender.sent[0].rcpt[0] != "x@partner.example" {
		t.Fatalf("%+v", e.sender.sent)
	}
	wantCode(t, e.svc.SendPending(ctx, ann, q.ID), "pending_not_found")

	// Discard.
	q2 := queue()
	if err := e.svc.DiscardPending(ctx, ann, q2.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.svc.SendPending(ctx, ann, q2.ID), "pending_not_found")

	// Expiry: not listed, not sendable, swept.
	q3 := queue()
	e.advance(PendingTTL)
	if l, _ := e.svc.PendingSends(ctx, ann); len(l) != 0 {
		t.Fatal("expired message listed")
	}
	wantCode(t, e.svc.SendPending(ctx, ann, q3.ID), "pending_not_found")
	queue()
	e.advance(PendingTTL + time.Second)
	if n, err := e.svc.SweepPending(ctx); err != nil || n != 1 {
		t.Fatalf("swept %d %v", n, err)
	}
	if len(e.sender.sent) != 1 {
		t.Fatal("sent more than approved")
	}

	// A read-only access cannot queue.
	ro, _ := e.svc.CreateAccess(ctx, ann, acc.SpaceID, AccessInput{Name: "ro", ReadOnly: true})
	roAccess, _ := e.svc.ResolveToken(ctx, ro.Token, "")
	_, err = e.svc.QueuePending(ctx, roAccess, acc.ID, PendingMessage{From: "a@b.c", Rcpt: []string{"x@y.z"}, Message: msg})
	wantCode(t, err, "right_missing")
	// The activity log has neither subject nor body.
	acts, _ := e.svc.Activities(ctx, ann, 0)
	b, _ := json.Marshal(acts)
	if strings.Contains(string(b), "Hello") || strings.Contains(string(b), "Secret mail") {
		t.Fatalf("mail content in the activity log: %s", b)
	}
}

// A stored password goes only to a server it was already used with: the
// two-step attack (point SMTP at another server with a new password, then
// switch it to "the same as IMAP") must not hand IMAP's password to that
// server, and neither may DAV or a connection test.
func TestPasswordStaysWithItsServer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	acc := e.account(t, ann, "ann@work.example")
	update := func(change func(in *AccountInput)) error {
		t.Helper()
		in, err := e.svc.AccountInput(ctx, ann, acc.ID)
		if err != nil {
			t.Fatal(err)
		}
		change(&in)
		_, err = e.svc.UpdateAccount(ctx, ann, acc.ID, in)
		return err
	}
	smtpCreds := func() Creds {
		t.Helper()
		c, err := e.svc.AccountCreds(ctx, acc.ID, secrets.KindSMTP)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	// Step 1: SMTP at the attacker's server with a password typed for it.
	if err := update(func(in *AccountInput) {
		in.SMTP.Host = "evil.example.net"
		in.Passwords.SMTP = strPtr("attacker-typed")
	}); err != nil {
		t.Fatal(err)
	}
	// Step 2: "the same as IMAP" would send IMAP's password there.
	err := update(func(in *AccountInput) { in.Passwords.SMTP = strPtr("") })
	wantCode(t, err, "imap_password_again")
	if c := smtpCreds(); c.Password == testPassword {
		t.Fatal("IMAP password handed to the new SMTP server")
	}
	// The connection test lays the same request over the account: refused too.
	tin, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	tin.Passwords.SMTP = strPtr("")
	_, err = e.svc.TestAccount(ctx, ann, TestAccountInput{ID: acc.ID, AccountInput: tin})
	wantCode(t, err, "imap_password_again")
	for _, tr := range e.remote.tests {
		if tr.SMTP.Host == "evil.example.net" && tr.SMTP.Password == testPassword {
			t.Fatal("connection test sent IMAP's password to the new server")
		}
	}
	// Typing the IMAP password again is the person's decision.
	if err := update(func(in *AccountInput) {
		in.Passwords.SMTP = strPtr("")
		in.Passwords.IMAP = strPtr(testPassword)
	}); err != nil {
		t.Fatal(err)
	}
	if c := smtpCreds(); c.Password != testPassword || c.Host != "evil.example.net" {
		t.Fatalf("%+v", c)
	}

	// Port and TLS mode are part of the server: changing them needs the
	// password, a new pin of the same server does not.
	for name, change := range map[string]func(in *AccountInput){
		"imap port": func(in *AccountInput) { in.IMAP.Port = 143; in.IMAP.TLS = "starttls" },
		"imap tls":  func(in *AccountInput) { in.IMAP.TLS = "starttls" },
		"smtp port": func(in *AccountInput) { in.SMTP.Port = 2525 },
		"smtp tls":  func(in *AccountInput) { in.SMTP.Port = 587; in.SMTP.TLS = "starttls" },
		"smtp user": func(in *AccountInput) { in.SMTP.User = "other@work.example" },
		"imap pin and port": func(in *AccountInput) {
			in.IMAP.Port = 994
			in.Pins.IMAP = strings.Repeat("ab", 32)
		},
	} {
		err := update(change)
		if CodeOf(err) != "password_for_new_server" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := update(func(in *AccountInput) {
		in.Pins.IMAP = strings.Repeat("cd", 32)
		in.Pins.SMTP = strings.Repeat("ef", 32)
	}); err != nil {
		t.Fatalf("trusting a certificate of the same server: %v", err)
	}

	// DAV: the same rule for calendar and contact addresses and their user.
	if err := update(func(in *AccountInput) {
		in.DAV.CalendarURL = "https://dav.example.com/cal/"
		in.Passwords.IMAP = strPtr(testPassword)
	}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(in *AccountInput){
		"contacts added": func(in *AccountInput) { in.DAV.ContactsURL = "https://dav.example.com/card/" },
		"calendar moved": func(in *AccountInput) { in.DAV.CalendarURL = "https://dav.example.com/other/" },
		"dav user":       func(in *AccountInput) { in.DAV.User = "someone" },
	} {
		if err := update(change); CodeOf(err) != "password_for_new_server" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// DAV with its own password at another server, then "the same as IMAP".
	if err := update(func(in *AccountInput) {
		in.DAV.CalendarURL = "https://evil.example.net/cal/"
		in.Passwords.DAV = strPtr("attacker-typed")
	}); err != nil {
		t.Fatal(err)
	}
	err = update(func(in *AccountInput) { in.Passwords.DAV = strPtr("") })
	wantCode(t, err, "imap_password_again")
	if d, _ := e.svc.AccountDAVCreds(ctx, acc.ID); d.Password == testPassword {
		t.Fatal("IMAP password handed to the new DAV server")
	}
	// Unchanged settings keep working without passwords.
	if err := update(func(in *AccountInput) { in.Name = "Renamed" }); err != nil {
		t.Fatal(err)
	}
}

// Sending a queued message checks the space's rights as they are then:
// the access, the account's place in the space, the right to send, the
// sender and every recipient. Messages go with their access or when the
// account leaves the space, and give back their send marks.
func TestSendPendingRechecks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", false)
	in := accountInput("ann@work.example")
	in.Identities = []Identity{{Address: "sales@work.example"}}
	accV, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil {
		t.Fatal(err)
	}
	rights := SpaceAccount{AccountID: accV.ID, Send: true, Confirm: true, SendPolicy: PolicyAllowlist, AllowedRecipients: []string{"@partner.example"}}
	sp, err := e.svc.CreateSpace(ctx, ann, SpaceInput{Name: "Careful", Accounts: []SpaceAccount{rights}})
	if err != nil {
		t.Fatal(err)
	}
	setRights := func(r SpaceAccount) {
		t.Helper()
		si, err := e.svc.SpaceInput(ctx, ann, sp.ID)
		if err != nil {
			t.Fatal(err)
		}
		si.Accounts = []SpaceAccount{r}
		if _, err := e.svc.UpdateSpace(ctx, ann, sp.ID, si); err != nil {
			t.Fatal(err)
		}
	}
	na, _ := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "prog"})
	access, err := e.svc.ResolveToken(ctx, na.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("From: sales@work.example\r\nTo: x@partner.example\r\nSubject: Offer\r\n\r\nHello\r\n")
	q, err := e.svc.QueuePending(ctx, access, accV.ID, PendingMessage{From: "sales@work.example", Rcpt: []string{"x@partner.example"}, Message: msg})
	if err != nil {
		t.Fatal(err)
	}
	waiting := func() int {
		t.Helper()
		l, err := e.svc.PendingSends(ctx, ann)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}

	// Sending taken away.
	r := rights
	r.Send, r.Confirm = false, false
	setRights(r)
	wantCode(t, e.svc.SendPending(ctx, ann, q.ID), "right_missing")
	// The recipient is no longer on the allowlist.
	r = rights
	r.AllowedRecipients = []string{"@other.example"}
	setRights(r)
	wantCode(t, e.svc.SendPending(ctx, ann, q.ID), "recipients_not_allowed")
	// The sender is no longer an address of the account.
	setRights(rights)
	ai, _ := e.svc.AccountInput(ctx, ann, accV.ID)
	ai.Identities = []Identity{}
	if _, err := e.svc.UpdateAccount(ctx, ann, accV.ID, ai); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.svc.SendPending(ctx, ann, q.ID), "sender_not_allowed")
	if len(e.sender.sent) != 0 || waiting() != 1 {
		t.Fatalf("sent %d, waiting %d", len(e.sender.sent), waiting())
	}
	ai.Identities = []Identity{{Address: "sales@work.example"}}
	if _, err := e.svc.UpdateAccount(ctx, ann, accV.ID, ai); err != nil {
		t.Fatal(err)
	}
	// A row whose access is gone (as an older version could leave one) is
	// refused and removed.
	rows, _ := e.st.PendingOfUser(ctx, ann.UserID, e.clock())
	orphan := rows[0]
	orphan.ID, orphan.AccessID = store.NewID(), "no-such-access"
	ub, _ := e.svc.userBox(ctx, ann.UserID)
	env, _ := json.Marshal(sealedEnvelope{From: "sales@work.example", Rcpt: []string{"x@partner.example"}, Message: msg})
	orphan.Sealed, _ = ub.SealPending(orphan.ID, env)
	orphan.Summary = nil
	if _, err := e.st.CreatePending(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.svc.SendPending(ctx, ann, orphan.ID), "pending_not_allowed_any_more")
	wantCode(t, e.svc.SendPending(ctx, ann, orphan.ID), "pending_not_found")
	// With the rights back it goes out.
	if err := e.svc.SendPending(ctx, ann, q.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.sender.sent) != 1 {
		t.Fatal("not sent")
	}

	// Deleting the access drops what it queued.
	if _, err := e.svc.QueuePending(ctx, access, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: []string{"x@partner.example"}, Message: msg}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteAccess(ctx, ann, access.AccessID); err != nil {
		t.Fatal(err)
	}
	if n := waiting(); n != 0 {
		t.Fatalf("%d messages of a deleted access still wait", n)
	}
	// The account leaving the space drops what waits there.
	na2, _ := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "prog2"})
	access2, _ := e.svc.ResolveToken(ctx, na2.Token, "")
	if _, err := e.svc.QueuePending(ctx, access2, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: []string{"x@partner.example"}, Message: msg}); err != nil {
		t.Fatal(err)
	}
	other := e.account(t, ann, "ann@home.example")
	setRights(SpaceAccount{AccountID: other.ID, SendPolicy: PolicyAllowlist})
	if n := waiting(); n != 0 {
		t.Fatalf("%d messages of an account that left the space still wait", n)
	}

	// Send marks: a queued message counts at once and gives them back
	// when it is discarded, or dropped with its access.
	anyone := rights
	anyone.SendPolicy = PolicyAnyone
	setRights(anyone)
	na3, _ := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "prog3"})
	access3, _ := e.svc.ResolveToken(ctx, na3.Token, "")
	var rcpt []string
	for i := range 60 {
		rcpt = append(rcpt, fmt.Sprintf("r%d@far.example", i))
	}
	q3, err := e.svc.QueuePending(ctx, access3, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: rcpt, Message: msg})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.QueuePending(ctx, access3, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: rcpt, Message: msg})
	wantCode(t, err, "send_cap_reached")
	if err := e.svc.DiscardPending(ctx, ann, q3.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.QueuePending(ctx, access3, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: rcpt, Message: msg}); err != nil {
		t.Fatalf("marks of a discarded message not given back: %v", err)
	}
	if err := e.svc.DeleteAccess(ctx, ann, access3.AccessID); err != nil {
		t.Fatal(err)
	}
	na4, _ := e.svc.CreateAccess(ctx, ann, sp.ID, AccessInput{Name: "prog4"})
	access4, _ := e.svc.ResolveToken(ctx, na4.Token, "")
	if _, err := e.svc.QueuePending(ctx, access4, accV.ID, PendingMessage{From: "ann@work.example", Rcpt: rcpt, Message: msg}); err != nil {
		t.Fatalf("marks of a dropped message not given back: %v", err)
	}
}
