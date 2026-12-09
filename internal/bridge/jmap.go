package bridge

import (
	"context"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/jmapdriver"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

var (
	_ JMAPTester     = TestJMAP
	_ JMAPDiscoverer = DiscoverJMAP
)

// TestJMAP is the JMAPTester of the JMAP driver: it signs in at
// sessionURL as the driver does (jmapdriver.Creds: Bearer for providers
// that take only API tokens), counts the mailboxes and reports what the
// account offers: the out-of-office reply (VacationResponse), quota,
// sender identities (submission) and one search across all folders
// (mail). Shared mailboxes (further mail accounts in the session) are not
// offered: the driver cannot reach their folders yet.
func TestJMAP(ctx context.Context, guard netguard.Policy, sessionURL string, c remote.Creds) (remote.TestResult, mail.Capabilities) {
	r, f := jmap.Check(ctx, guard, jmapdriver.Creds(sessionURL, c))
	if !r.OK {
		return r, mail.Capabilities{}
	}
	return r, mail.Capabilities{
		OutOfOffice:      f.VacationResponse,
		Quota:            f.Quota,
		SenderIdentities: f.Submission,
		CrossFolderSort:  f.Mail,
	}
}

// DiscoverJMAP is the JMAPDiscoverer: the built-in provider's session
// address, else the address's domain's /.well-known/jmap
// (autodetect.DiscoverJMAP).
func DiscoverJMAP(ctx context.Context, guard netguard.Policy, address string) (string, error) {
	return autodetect.DiscoverJMAP(ctx, guard, address)
}
