package imapdriver

import (
	"context"
	"errors"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

var _ mail.Driver = (*Service)(nil)

// Backend is account a through this driver (mail.Driver): the Service's
// methods bound to a, plus the optional parts. The out-of-office reply is
// a.Vacation's (ManageSieve), quota and shared mailboxes come from the
// IMAP server (QUOTA; NAMESPACE and ACL).
func (s *Service) Backend(a *mail.Account) mail.Backend { return &backend{s: s, a: a} }

type backend struct {
	s *Service
	a *mail.Account
}

func (b *backend) Capabilities() mail.Capabilities {
	return mail.Capabilities{
		OutOfOffice: b.a.Caps.OutOfOffice && b.a.Vacation != nil,
		Quota:       b.a.Caps.Quota,
		Shared:      b.a.Caps.Shared,
	}
}

func (b *backend) Folders(ctx context.Context) ([]mail.Folder, error) { return b.s.Folders(ctx, b.a) }
func (b *backend) Search(ctx context.Context, q mail.Query) (mail.Page, error) {
	return b.s.Search(ctx, b.a, q)
}
func (b *backend) Message(ctx context.Context, id string, markRead bool) (mail.Message, error) {
	return b.s.Message(ctx, b.a, id, markRead)
}
func (b *backend) Attachment(ctx context.Context, id string, index int) (mail.AttachmentData, error) {
	return b.s.Attachment(ctx, b.a, id, index)
}
func (b *backend) Thread(ctx context.Context, id string) ([]mail.Summary, bool, error) {
	return b.s.Thread(ctx, b.a, id)
}
func (b *backend) SetFlags(ctx context.Context, ids []string, fc mail.FlagChange) (mail.Result, error) {
	return b.s.SetFlags(ctx, b.a, ids, fc)
}
func (b *backend) Move(ctx context.Context, ids []string, folder string) (mail.Result, error) {
	return b.s.Move(ctx, b.a, ids, folder)
}
func (b *backend) Copy(ctx context.Context, ids []string, folder string) (mail.Result, error) {
	return b.s.Copy(ctx, b.a, ids, folder)
}
func (b *backend) Delete(ctx context.Context, ids []string, permanent bool) (mail.Result, error) {
	return b.s.Delete(ctx, b.a, ids, permanent)
}
func (b *backend) CreateFolder(ctx context.Context, name string) error {
	return b.s.CreateFolder(ctx, b.a, name)
}
func (b *backend) RenameFolder(ctx context.Context, from, to string) error {
	return b.s.RenameFolder(ctx, b.a, from, to)
}
func (b *backend) DeleteFolder(ctx context.Context, name string) error {
	return b.s.DeleteFolder(ctx, b.a, name)
}
func (b *backend) SaveDraft(ctx context.Context, d compose.Draft, replaceID string) (string, error) {
	return b.s.SaveDraft(ctx, b.a, d, replaceID)
}
func (b *backend) DeleteDraft(ctx context.Context, id string) error {
	return b.s.DeleteDraft(ctx, b.a, id)
}
func (b *backend) DraftContent(ctx context.Context, id string) (compose.Draft, []compose.OutAttachment, error) {
	return b.s.DraftContent(ctx, b.a, id)
}
func (b *backend) Reply(ctx context.Context, id string, replyAll bool) (compose.Draft, error) {
	return b.s.Reply(ctx, b.a, id, replyAll)
}
func (b *backend) Forward(ctx context.Context, id string) (compose.Draft, compose.OutAttachment, error) {
	return b.s.Forward(ctx, b.a, id)
}
func (b *backend) Prepare(ctx context.Context, req mail.SendRequest) (mail.Prepared, error) {
	return b.s.Prepare(ctx, b.a, req)
}
func (b *backend) Deliver(ctx context.Context, p mail.Prepared, opts mail.DeliverOpts) (mail.Sent, error) {
	return b.s.Deliver(ctx, b.a, p, opts)
}

func (b *backend) OutOfOffice(ctx context.Context) (mail.OutOfOffice, error) {
	if !b.Capabilities().OutOfOffice {
		return mail.OutOfOffice{}, mail.ErrNotSupported
	}
	return b.a.Vacation.OutOfOffice(ctx)
}

func (b *backend) SetOutOfOffice(ctx context.Context, o mail.OutOfOffice) (mail.OutOfOffice, error) {
	if !b.Capabilities().OutOfOffice {
		return mail.OutOfOffice{}, mail.ErrNotSupported
	}
	if err := mail.CheckOutOfOffice(&o); err != nil {
		return mail.OutOfOffice{}, err
	}
	return b.a.Vacation.SetOutOfOffice(ctx, o)
}

// Quota is the INBOX quota root's (imap.Quota): ErrNotSupported when the
// server names no storage or message limit.
func (b *backend) Quota(ctx context.Context) (mail.Quota, error) {
	if !b.a.Caps.Quota {
		return mail.Quota{}, mail.ErrNotSupported
	}
	var q imap.QuotaUsage
	err := b.s.with(ctx, b.a, func(x *session) error {
		var err error
		q, err = imap.Quota(ctx, x.conn)
		return x.remoteFail(err)
	})
	if err != nil {
		return mail.Quota{}, err
	}
	if !q.Known {
		return mail.Quota{}, mail.ErrNotSupported
	}
	return mail.Quota{UsedBytes: q.UsedBytes, LimitBytes: q.LimitBytes, UsedMessages: q.UsedMessages, LimitMessages: q.LimitMessages}, nil
}

// Mailboxes are the other users' and public mailboxes the account may
// read (imap.SharedMailboxes, reused for SharedTTL), with OwnMail's
// rights: "write" only where one of a mailbox's folders allows it.
func (b *backend) Mailboxes(ctx context.Context) ([]mail.Mailbox, error) {
	if !b.a.Caps.Shared {
		return nil, mail.ErrNotSupported
	}
	var list imap.SharedList
	err := b.s.with(ctx, b.a, func(x *session) error {
		var err error
		list, err = x.sharedList(ctx)
		return mapScanErr(ctx, err)
	})
	if err != nil {
		return nil, err
	}
	out := []mail.Mailbox{}
	for _, m := range list.Mailboxes {
		rights := m.Access()
		if len(rights) == 0 {
			continue
		}
		out = append(out, mail.Mailbox{Address: m.Key, DisplayName: m.Owner, Shared: m.Kind == imap.SharedKindPublic, Rights: rights})
	}
	return out, nil
}

// remoteFail maps an error of internal/remote/imap's helpers: a
// *remote.Error breaks the connection and is ErrUnavailable.
func (x *session) remoteFail(err error) error {
	if err == nil {
		return nil
	}
	x.broken = true
	var re *remote.Error
	if errors.As(err, &re) {
		return mail.Unavailable(re)
	}
	return err
}
