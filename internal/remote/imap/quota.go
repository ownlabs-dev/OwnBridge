package imap

import (
	"context"
	"math"

	goimap "github.com/emersion/go-imap/v2"
)

// QuotaUsage is the storage and message limit of the user's INBOX quota root
// (RFC 9208, RFC 2087). A limit of 0 with Known set means the server
// reported none for that resource.
type QuotaUsage struct {
	UsedBytes     int64
	LimitBytes    int64
	UsedMessages  int64
	LimitMessages int64
	// Known tells whether the server reported a STORAGE or MESSAGE
	// quota; when false every number is 0.
	Known bool
}

// Quota asks GETQUOTAROOT INBOX when the server announces QUOTA.
// STORAGE is reported in units of 1024 bytes and converted to bytes.
// When several quota roots apply, each resource is taken from the root
// with the smallest limit (the one that runs out first). A server
// without QUOTA, a NO or BAD answer, or an answer without STORAGE and
// MESSAGE give a QuotaUsage with Known false and no error; errors (a broken
// connection, an answer over the byte budget) are *remote.Error.
func Quota(ctx context.Context, conn *Conn) (QuotaUsage, error) {
	if !conn.Caps().Has(goimap.CapQuota) {
		return QuotaUsage{}, nil
	}
	stop := conn.Watch(ctx)
	defer stop()
	conn.AllowControl()
	data, err := conn.Client().GetQuotaRoot("INBOX").Wait()
	if err != nil {
		if lost(err) {
			return QuotaUsage{}, conn.Err(err)
		}
		return QuotaUsage{}, nil
	}
	var q QuotaUsage
	var haveBytes, haveMsgs bool
	var limitKiB int64
	for _, root := range data {
		if r, ok := root.Resources[goimap.QuotaResourceStorage]; ok && r.Limit >= 0 && r.Usage >= 0 {
			if !haveBytes || r.Limit < limitKiB {
				q.UsedBytes, q.LimitBytes, limitKiB = kib(r.Usage), kib(r.Limit), r.Limit
				haveBytes = true
			}
		}
		if r, ok := root.Resources[goimap.QuotaResourceMessage]; ok && r.Limit >= 0 && r.Usage >= 0 {
			if !haveMsgs || r.Limit < q.LimitMessages {
				q.UsedMessages, q.LimitMessages = r.Usage, r.Limit
				haveMsgs = true
			}
		}
	}
	q.Known = haveBytes || haveMsgs
	return q, nil
}

// kib converts units of 1024 bytes to bytes, saturating.
func kib(n int64) int64 {
	if n > math.MaxInt64/1024 {
		return math.MaxInt64
	}
	return n * 1024
}
