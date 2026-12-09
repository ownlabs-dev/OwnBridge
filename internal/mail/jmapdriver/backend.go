package jmapdriver

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/msgtext"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

// Backend is account a through this driver (mail.Driver): the Service's
// methods bound to a, plus the optional parts, all from the JMAP server
// (VacationResponse, Quota, the session's other accounts).
func (s *Service) Backend(a *mail.Account) mail.Backend { return &backend{s: s, a: a} }

type backend struct {
	s *Service
	a *mail.Account
}

// Capabilities are what the last connection test found (Account.Caps):
// the driver offers every optional part when the server does.
func (b *backend) Capabilities() mail.Capabilities { return b.a.Caps }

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

// OutOfOffice reads the VacationResponse (vacationFrom).
func (b *backend) OutOfOffice(ctx context.Context) (mail.OutOfOffice, error) {
	if !b.a.Caps.OutOfOffice {
		return mail.OutOfOffice{}, mail.ErrNotSupported
	}
	var out mail.OutOfOffice
	err := b.s.with(ctx, b.a, func(x *session) error {
		v, err := x.c.Vacation(ctx, x.acct)
		if err != nil {
			return mapErr(err)
		}
		out = vacationFrom(*v, b.s.now())
		return nil
	})
	return out, err
}

// SetOutOfOffice writes the VacationResponse (vacationOf) and returns it
// as the server has it afterwards. JMAP has no interval between replies
// to the same sender: Days other than the default are refused.
func (b *backend) SetOutOfOffice(ctx context.Context, o mail.OutOfOffice) (mail.OutOfOffice, error) {
	if !b.a.Caps.OutOfOffice {
		return mail.OutOfOffice{}, mail.ErrNotSupported
	}
	if err := mail.CheckOutOfOffice(&o); err != nil {
		return mail.OutOfOffice{}, err
	}
	v, err := vacationOf(o)
	if err != nil {
		return mail.OutOfOffice{}, err
	}
	var out mail.OutOfOffice
	err = b.s.with(ctx, b.a, func(x *session) error {
		if err := x.c.SetVacation(ctx, x.acct, v); err != nil {
			return mapErr(err)
		}
		got, err := x.c.Vacation(ctx, x.acct)
		if err != nil {
			return mapErr(err)
		}
		out = vacationFrom(*got, b.s.now())
		return nil
	})
	return out, err
}

// errDays: the reply interval cannot be chosen over JMAP.
var errDays = invalid("this mail server chooses itself how often the reply goes to the same sender; leave out days")

// vacationOf is the VacationResponse of o (checked): from the start of the
// first day up to the end of the last day, in whole UTC days. JMAP keeps
// the dates as UTC times and some servers (OwnMail) only whole UTC days,
// so o's Zone is not kept: the reply comes back without one (the
// server's days).
func vacationOf(o mail.OutOfOffice) (jmap.VacationResponse, error) {
	if !o.Enabled {
		return jmap.VacationResponse{}, nil
	}
	if o.Days != 0 && o.Days != mail.DefaultOutOfOfficeDays {
		return jmap.VacationResponse{}, errDays
	}
	loc := time.UTC
	v := jmap.VacationResponse{IsEnabled: true, Subject: o.Subject, TextBody: o.Text}
	if o.Start != "" {
		t, _ := time.ParseInLocation("2006-01-02", o.Start, loc)
		d := jmap.UTCDate(t.UTC())
		v.FromDate = &d
	}
	if o.End != "" {
		t, _ := time.ParseInLocation("2006-01-02", o.End, loc)
		d := jmap.UTCDate(t.AddDate(0, 0, 1).UTC())
		v.ToDate = &d
	}
	return v, nil
}

// vacationFrom is the out-of-office reply of a VacationResponse. The days
// are read in the zone in which the first (else the last) date is at
// midnight (a reply another program wrote in its zone); vacationOf's are
// UTC. Days is 0 (the server decides).
func vacationFrom(v jmap.VacationResponse, now time.Time) mail.OutOfOffice {
	o := mail.OutOfOffice{Enabled: v.IsEnabled, Subject: oneLine(v.Subject), Text: strings.ReplaceAll(v.TextBody, "\r\n", "\n")}
	if o.Text == "" && v.HTMLBody != "" {
		o.Text = msgtext.HTMLText(v.HTMLBody)
	}
	var ref *jmap.UTCDate
	switch {
	case v.FromDate != nil:
		ref = v.FromDate
	case v.ToDate != nil:
		ref = v.ToDate
	}
	loc := time.UTC
	if ref != nil {
		if z := zoneOf(ref.Time()); z != "" {
			o.Zone = z
			t, _ := time.Parse("-0700", z)
			loc = t.Location()
		}
	}
	if v.FromDate != nil {
		o.Start = v.FromDate.Time().In(loc).Format("2006-01-02")
	}
	if v.ToDate != nil {
		// The end is exclusive: the last day is the one before.
		o.End = v.ToDate.Time().In(loc).Add(-time.Second).Format("2006-01-02")
	}
	if o.Start != "" && o.End != "" && o.End < o.Start {
		o.End = o.Start
	}
	o.On = mail.OutOfOfficeOn(o, now)
	return o
}

// zoneOf is the offset ("+0100") at which t is midnight, when that is a
// real one (-12:00 to +14:00, in quarter hours); "" otherwise.
func zoneOf(t time.Time) string {
	t = t.UTC()
	secs := t.Hour()*3600 + t.Minute()*60 + t.Second()
	if t.Nanosecond() != 0 || secs%900 != 0 {
		return ""
	}
	// Midnight at offset off: t + off is 00:00, so off = 24h - secs (or 0).
	off := (24*3600 - secs) % (24 * 3600)
	if off > 14*3600 {
		off -= 24 * 3600
	}
	if off == 0 || off < -12*3600 {
		return ""
	}
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.FixedZone("", off)).Format("-0700")
}

// Quota is the account's mail storage (Quota/get, RFC 9425): the octets
// and count limits of the account's scope (else the widest one);
// ErrNotSupported when the server names none.
func (b *backend) Quota(ctx context.Context) (mail.Quota, error) {
	if !b.a.Caps.Quota {
		return mail.Quota{}, mail.ErrNotSupported
	}
	var out mail.Quota
	found := false
	err := b.s.with(ctx, b.a, func(x *session) error {
		qs, err := x.c.Quotas(ctx, x.acct)
		if err != nil {
			return mapErr(err)
		}
		out, found = quotaOf(qs)
		return nil
	})
	if err != nil {
		return mail.Quota{}, err
	}
	if !found {
		return mail.Quota{}, mail.ErrNotSupported
	}
	return out, nil
}

// quotaOf picks the quotas that bound the account's mail.
func quotaOf(qs []jmap.Quota) (mail.Quota, bool) {
	rank := func(q jmap.Quota) int {
		if len(q.Types) > 0 && !slices.ContainsFunc(q.Types, func(t string) bool { return strings.EqualFold(t, "Mail") || strings.EqualFold(t, "Email") }) {
			return -1
		}
		switch q.Scope {
		case "account":
			return 3
		case "domain":
			return 2
		case "global":
			return 1
		}
		return 0
	}
	var out mail.Quota
	best := map[string]int{"octets": -1, "count": -1}
	found := false
	for _, q := range qs {
		r := rank(q)
		cur, ok := best[q.ResourceType]
		if !ok || r < 0 || r <= cur {
			continue
		}
		best[q.ResourceType] = r
		found = true
		used, limit := max(q.Used, 0), max(q.HardLimit, 0)
		if q.ResourceType == "octets" {
			out.UsedBytes, out.LimitBytes = used, limit
		} else {
			out.UsedMessages, out.LimitMessages = used, limit
		}
	}
	return out, found
}

// Mailboxes are the session's other accounts with mail (shared or other
// people's mailboxes the user may reach), with OwnMail's rights.
func (b *backend) Mailboxes(ctx context.Context) ([]mail.Mailbox, error) {
	if !b.a.Caps.Shared {
		return nil, mail.ErrNotSupported
	}
	var out []mail.Mailbox
	err := b.s.with(ctx, b.a, func(x *session) error {
		out = sharedOf(x.c.Session(), x.acct)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// sharedOf lists the accounts of a session with mail besides primary.
func sharedOf(s *jmap.Session, primary string) []mail.Mailbox {
	out := []mail.Mailbox{}
	for _, id := range slices.Sorted(maps.Keys(s.Accounts)) {
		acc := s.Accounts[id]
		if id == primary {
			continue
		}
		if _, ok := acc.AccountCapabilities[jmap.CapMail]; !ok {
			continue
		}
		name := oneLine(acc.Name)
		if name == "" || len(name) > 320 {
			continue
		}
		rights := []string{"read"}
		if !acc.IsReadOnly {
			rights = append(rights, "write")
		}
		out = append(out, mail.Mailbox{Address: strings.ToLower(name), DisplayName: name, Shared: !acc.IsPersonal, Rights: rights})
	}
	return out
}
