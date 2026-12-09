package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ownlabs-dev/ablage/memstore"
)

// stores runs fn on SQLite (the real schema, foreign keys and cascades)
// and on the memory store tests elsewhere use.
func stores(t *testing.T, fn func(t *testing.T, s *Store)) {
	t.Run("sqlite", func(t *testing.T) {
		s, err := Open(filepath.Join(t.TempDir(), "ownbridge.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		fn(t, s)
	})
	t.Run("memory", func(t *testing.T) {
		s, err := New(memstore.New())
		if err != nil {
			t.Fatal(err)
		}
		fn(t, s)
	})
}

func TestStore(t *testing.T) {
	stores(t, func(t *testing.T, s *Store) {
		ctx := context.Background()
		if err := s.Ping(ctx); err != nil {
			t.Fatal(err)
		}
		u, all, err := s.CreateUser(ctx, NewUser{ID: NewID(), SealedKey: "k", Email: "Ann@Example.com", Admin: true, FirstOnly: true, AllName: "All", AllSlug: "all"})
		if err != nil {
			t.Fatal(err)
		}
		if u.Email != "ann@example.com" || all.Slug != "all" || all.Kind != KindAll || u.SealedKey != "k" {
			t.Fatalf("%+v %+v", u, all)
		}
		if _, _, err := s.CreateUser(ctx, NewUser{Email: "x@example.com", FirstOnly: true, AllSlug: "all-x"}); !errors.Is(err, ErrConflict) {
			t.Fatalf("second first user: %v", err)
		}
		bob, bobAll, err := s.CreateUser(ctx, NewUser{Email: "bob@example.com", AllSlug: "all"})
		if err != nil || bobAll.Slug != "all-2" {
			t.Fatalf("%+v %v", bobAll, err)
		}
		acc, accSpace, err := s.CreateAccount(ctx, NewAccount{
			Account:   Account{ID: NewID(), UserID: u.ID, Name: "Work", Address: "ann@work.example", SecretIMAP: "sealed", Identities: []Identity{{Address: "s@work.example"}}},
			SpaceName: "Work", SpaceSlug: "all", SpaceRights: SpaceAccount{SendPolicy: "allowlist", Allowed: []string{"@x.de"}},
			AddTo: []string{all.ID}, AddRights: SpaceAccount{SendPolicy: "allowlist"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if accSpace.Slug != "all-3" || accSpace.AccountID != acc.ID || len(acc.Identities) != 1 {
			t.Fatalf("%+v %+v", accSpace, acc)
		}
		// Bob's space is not Ann's to add to.
		if _, _, err := s.CreateAccount(ctx, NewAccount{Account: Account{ID: NewID(), UserID: u.ID, Address: "a@b.example"},
			SpaceSlug: "x", AddTo: []string{bobAll.ID}}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("added to another's space: %v", err)
		}
		if got, _ := s.Space(ctx, all.ID); got.DefaultAccountID != acc.ID {
			t.Fatal("default account not set")
		}
		m, err := s.SpaceAccounts(ctx, all.ID, accSpace.ID)
		if err != nil || len(m[all.ID]) != 1 || len(m[accSpace.ID]) != 1 || m[accSpace.ID][0].Allowed[0] != "@x.de" {
			t.Fatalf("%+v %v", m, err)
		}
		// Two OAuth accesses (no token hash) do not collide; token hashes are unique.
		for _, g := range []string{"g1", "g2"} {
			if _, err := s.CreateAccess(ctx, Access{UserID: u.ID, SpaceID: all.ID, Name: g, Kind: AccessOAuth, OAuthGrantID: g}); err != nil {
				t.Fatal(err)
			}
		}
		exp := time.Now().Add(time.Hour)
		tok, err := s.CreateAccess(ctx, Access{UserID: u.ID, SpaceID: all.ID, Name: "t", Kind: AccessToken, TokenHash: "h1", ExpiresAt: &exp})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateAccess(ctx, Access{UserID: u.ID, SpaceID: all.ID, Name: "t2", Kind: AccessToken, TokenHash: "h1"}); !errors.Is(err, ErrConflict) {
			t.Fatalf("duplicate hash: %v", err)
		}
		if _, err := s.CreateAccess(ctx, Access{UserID: bob.ID, SpaceID: all.ID, Name: "x", Kind: AccessToken, TokenHash: "h2"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("access to another's space: %v", err)
		}
		if got, err := s.AccessByTokenHash(ctx, "h1"); err != nil || got.ID != tok.ID {
			t.Fatalf("%+v %v", got, err)
		}
		if _, err := s.DeleteAccess(ctx, bob.ID, tok.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("bob deleted ann's access")
		}
		// Slugs are unique over every kind.
		if _, err := s.UpdateSpace(ctx, u.ID, Space{ID: all.ID, Name: "All", Slug: "all-2"}, nil); !errors.Is(err, ErrSlugTaken) {
			t.Fatalf("slug of another space: %v", err)
		}
		// Pending sends and marks.
		now := time.Unix(1_800_000_000, 0)
		s.Now = func() time.Time { return now }
		p, err := s.CreatePending(ctx, PendingSend{ID: NewID(), UserID: u.ID, SpaceID: all.ID, AccountID: acc.ID, ExpiresAt: now.Add(time.Hour), Sealed: []byte{1}, Summary: []byte{2}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.TakePending(ctx, bob.ID, p.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("bob took ann's message")
		}
		if l, _ := s.PendingOfUser(ctx, u.ID, now); len(l) != 1 {
			t.Fatal("pending not listed")
		}
		ok, err := s.ReserveMarks(ctx, acc.ID, 3, 3, now.Add(-time.Hour), now)
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		if ok, _ := s.ReserveMarks(ctx, acc.ID, 1, 3, now.Add(-time.Hour), now); ok {
			t.Fatal("over the limit")
		}
		if err := s.ReleaseMarks(ctx, acc.ID, 1, now); err != nil {
			t.Fatal(err)
		}
		if ok, _ := s.ReserveMarks(ctx, acc.ID, 1, 3, now.Add(-time.Hour), now); !ok {
			t.Fatal("released mark not given back")
		}
		if err := s.AddActivity(ctx, Activity{UserID: u.ID, Actor: "ann", Action: "x"}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddActivity(ctx, Activity{UserID: u.ID, Actor: "ann", Action: "y"}); err != nil {
			t.Fatal(err)
		}
		if l, _ := s.Activities(ctx, u.ID, 10); len(l) != 2 || l[0].Action != "y" {
			t.Fatalf("%+v", l)
		}
		// Limits.
		two := 2
		if v, err := s.UpdateUser(ctx, u.ID, UserUpdate{MaxSpaces: &two}); err != nil || v.MaxSpaces != 2 {
			t.Fatalf("%+v %v", v, err)
		}
		na, ns, nx, err := s.CountUserRows(ctx, u.ID)
		if err != nil || na != 1 || ns != 0 || nx != 3 {
			t.Fatal(na, ns, nx, err)
		}
		// Deleting the user takes everything of theirs.
		if err := s.DeleteUser(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Account(ctx, acc.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("account survived")
		}
		if _, err := s.Space(ctx, accSpace.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("account space survived")
		}
		if _, err := s.AccessByGrant(ctx, "g1"); !errors.Is(err, ErrNotFound) {
			t.Fatal("access survived")
		}
		if l, _ := s.PendingOfUser(ctx, u.ID, now); len(l) != 0 {
			t.Fatal("pending survived")
		}
		if _, err := s.User(ctx, u.ID); !errors.Is(err, ErrNotFound) {
			t.Fatal("user (and their key) survived")
		}
		if _, err := s.Space(ctx, bobAll.ID); err != nil {
			t.Fatal("bob's space went too")
		}
	})
}
