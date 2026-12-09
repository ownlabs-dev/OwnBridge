package main

// From ownmail cmd/ownmail/datadir.go (main), adapted: no subdirectories.

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
)

// Layout of the data directory.
const (
	dbFile   = "ownbridge.db"
	lockFile = "ownbridge.lock"
)

// prepareDataDir creates the data directory (0700). It may be a volume
// someone else created (a container platform mounting it as root, with
// OwnBridge's user allowed to write): it is tightened only when
// OwnBridge's user owns it, else a warning says so.
func prepareDataDir(data string) error {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	fi, err := os.Stat(data)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Getuid() {
		if fi.Mode().Perm() != 0o700 {
			return os.Chmod(data, 0o700)
		}
		return nil
	}
	if fi.Mode().Perm()&0o077 != 0 {
		slog.Warn("the data directory belongs to another user and others may enter it; OwnBridge keeps its own files in it private, but consider making it owned by the user OwnBridge runs as with mode 0700",
			"dir", data, "mode", fs.FileMode(fi.Mode().Perm()).String())
	}
	return nil
}

// errDataDirInUse: another process holds the data directory's lock.
var errDataDirInUse = errors.New("another OwnBridge process uses this data directory")

// lockDataDir takes the lock of the data directory (flock), so two serve
// processes never share one database. The lock goes with the process: a
// crash leaves no stale lock.
func lockDataDir(data string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(data, lockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errDataDirInUse
		}
		return nil, fmt.Errorf("lock %s: %w", data, err)
	}
	return f, nil
}
