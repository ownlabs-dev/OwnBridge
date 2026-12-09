// Package store keeps OwnBridge's data: users, accounts with their
// identities, spaces with the rights per account, accesses, pending sends,
// send marks, the activity log and settings. It knows nothing about
// permissions; internal/control decides who may do what.
//
// The data lives in typed ablage repositories (github.com/ownlabs-dev/ablage):
// on SQLite in ownbridge.db (Open), or in memory for tests (New with a
// memstore). There are no joins: related rows are loaded in one batch per
// relation and merged in Go. Ids are strings.
package store

// From ownmail internal/store/store.go (main), adapted: OwnBridge's tables.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/ownlabs-dev/ablage"
	"github.com/ownlabs-dev/ablage/sqlstore"

	_ "modernc.org/sqlite" // registers the "sqlite" driver (pure Go, no cgo)
)

// Store is OwnBridge's database.
type Store struct {
	// db is the SQLite database behind st; nil for a store from New.
	db *sql.DB
	st ablage.Store
	r  repos
	// Now is the clock for created_at and similar fields.
	Now func() time.Time
}

// dsn are the SQLite settings of every connection.
//
//   - foreign_keys(1): ablage relies on the database for references and
//     cascades (deleting a user takes their accounts, spaces and accesses).
//   - busy_timeout, journal_mode(WAL), synchronous(NORMAL): usual settings
//     for one writer process.
//   - _txlock=immediate: every transaction takes the write lock when it
//     begins, so a transaction that reads and then writes (count, then
//     insert) never fails upgrading its lock.
const dsn = "?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"

// Open opens (or creates) the database at file and brings its schema up to
// date.
func Open(file string) (*Store, error) {
	// Create the file ourselves so it never exists with wider permissions.
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	if err := os.Chmod(file, 0o600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", file+dsn)
	if err != nil {
		return nil, err
	}
	// One connection: every write and every transaction is serialized
	// inside the process and none of them can fail with "database is
	// locked". The rule that comes with it: inside a transaction only its
	// own repositories are used (s.tx), never the outer ones, or the call
	// waits for the one connection forever.
	db.SetMaxOpenConns(1)
	s, err := OpenSQL(db, sqlstore.SQLite)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", file, err)
	}
	return s, nil
}

// OpenSQL brings the schema in db up to date and returns the store on it.
// Everything specific to SQLite stays in Open, so another database ablage
// supports (sqlstore.Postgres) can be opened here later. Close closes db.
func OpenSQL(db *sql.DB, dialect sqlstore.Dialect) (*Store, error) {
	ss, err := sqlstore.New(db, dialect)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, st: ss, Now: time.Now}
	if s.r, err = newRepos(ss); err != nil {
		return nil, err
	}
	if err := s.st.Migrate(context.Background()); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Ping tells whether the database answers.
func (s *Store) Ping(ctx context.Context) error {
	if s.db != nil {
		if err := s.db.PingContext(ctx); err != nil {
			return err
		}
	}
	_, err := s.r.settings.Count(ctx, ablage.All)
	return err
}

// New returns a store on st, e.g. memstore.New() in tests. It declares the
// tables and migrates st.
func New(st ablage.Store) (*Store, error) {
	s := &Store{st: st, Now: time.Now}
	var err error
	if s.r, err = newRepos(st); err != nil {
		return nil, err
	}
	if err := s.st.Migrate(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// NewID returns a fresh row id, for rows whose id must be known before
// they are stored (a pending send's id is part of its sealing purpose).
func NewID() string { return ablage.NewID() }

// tx runs fn in one transaction with the repositories bound to it.
func (s *Store) tx(ctx context.Context, fn func(r repos) error) error {
	return s.st.Tx(ctx, func(tx ablage.Store) error { return fn(s.r.with(tx)) })
}

// now is the time for created_at and similar fields. They keep whole
// seconds.
func (s *Store) now() time.Time { return unix(s.Now().Unix()) }

func unix(t int64) time.Time { return time.Unix(t, 0).UTC() }

// seconds drops the fraction of a time, as the store keeps whole seconds.
func seconds(t time.Time) time.Time { return unix(t.Unix()) }

func secondsPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := seconds(*t)
	return &v
}

// dup turns ablage's ErrDuplicate into the store's own error.
func dup(err error, mine error) error {
	if errors.Is(err, ablage.ErrDuplicate) {
		return mine
	}
	return err
}

// missing turns ablage's ErrNotFound into the store's own error.
func missing(err error, mine error) error {
	if errors.Is(err, ablage.ErrNotFound) {
		return mine
	}
	return err
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// optional is nil for "", else a pointer to v.
func optional(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// unique returns the distinct non-empty values of ids.
func unique(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

var byCreation = []ablage.Order{ablage.Asc("created_at"), ablage.Asc("id")}
