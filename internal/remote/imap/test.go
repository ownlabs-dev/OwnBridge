package imap

import (
	"context"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Test connects, signs in and counts the folders, for the connection test
// in the web interface. The certificate is reported in every case where
// the server showed one (so the person can pin a self-signed one).
func Test(ctx context.Context, d Dialer, creds remote.Creds) remote.TestResult {
	conn, err := d.Connect(ctx, creds)
	if err != nil {
		return remote.Result(err)
	}
	defer conn.Close()
	stop := conn.Watch(ctx)
	defer stop()
	conn.AllowControl()
	cmd := conn.Client().List("", "*", nil)
	n := 0
	for l := cmd.Next(); l != nil; l = cmd.Next() {
		if n >= MaxListed {
			conn.abort()
			r := remote.Result(remote.Fail(remote.CodeTooLarge, "the server lists too many folders"))
			r.Cert = conn.Cert()
			return r
		}
		n++
	}
	if err := cmd.Close(); err != nil {
		r := remote.Result(conn.Err(err))
		r.Cert = conn.Cert()
		return r
	}
	return remote.TestResult{OK: true, Code: remote.CodeOK, Cert: conn.Cert(), Folders: n}
}
