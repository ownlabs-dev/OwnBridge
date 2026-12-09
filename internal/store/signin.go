package store

import (
	"github.com/ownlabs-dev/ablage"
	"github.com/ownlabs-dev/sesam/v2"
)

// From ownmail internal/store/signin.go (main), adapted: only the
// declaration, OwnBridge has no sign-in from before sesam to move.

// declareSignIn declares sesam's tables (auth_users, auth_sessions, …) on
// st, so they are created and migrated with OwnBridge's own and users can
// reference auth_users. internal/control sets up sesam with its full
// configuration (plugins) on the same store; declaring the same tables
// again there changes nothing. sesam.New does not touch the database.
func declareSignIn(st ablage.Store) error {
	_, err := sesam.New(sesam.Config{Store: st, BaseURL: "http://localhost"})
	return err
}

// Ablage is the store OwnBridge's data lives in, for sesam
// (internal/control), which keeps its tables next to OwnBridge's.
func (s *Store) Ablage() ablage.Store { return s.st }
