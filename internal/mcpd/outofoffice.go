package mcpd

// From ownmail internal/mail/mcpd/tools.go (67b3447), the out-of-office
// tools, adapted: the reply of an account of the space, through its mail
// driver (ManageSieve or JMAP); offered only when an account's server has
// one; turning it on needs sending to anyone in that account, turning it
// off organising (control.Access.MayOutOfOffice).

import (
	"context"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
)

type oooOut struct {
	Enabled     bool   `json:"enabled"`
	On          bool   `json:"on" jsonschema:"enabled and within its dates today"`
	Subject     string `json:"subject,omitempty"`
	Text        string `json:"text,omitempty"`
	Start       string `json:"start,omitempty" jsonschema:"first day, YYYY-MM-DD"`
	End         string `json:"end,omitempty" jsonschema:"last day, YYYY-MM-DD"`
	Zone        string `json:"zone,omitempty" jsonschema:"offset the days are in, e.g. +0100"`
	Days        int    `json:"days,omitempty" jsonschema:"days between two replies to the same sender"`
	HandWritten bool   `json:"hand_written,omitempty" jsonschema:"the filters were written in a mail program; the reply cannot be changed here"`
}

func oooView(o mail.OutOfOffice) oooOut {
	return oooOut{Enabled: o.Enabled, On: o.On, Subject: o.Subject, Text: o.Text, Start: o.Start, End: o.End, Zone: o.Zone,
		Days: o.Days, HandWritten: o.HandWritten}
}

// oooBackend is the mail driver of g if its server has an out-of-office
// reply OwnBridge can reach.
func (t *tools) oooBackend(ctx context.Context, g *control.AccountGrant) (mail.Backend, error) {
	mb, err := t.mailBackend(ctx, g)
	if err != nil {
		return nil, err
	}
	if !mb.Capabilities().OutOfOffice {
		return nil, plainError(fmt.Sprintf("the mail server of %s offers no out-of-office reply that OwnBridge can reach "+
			"(the connection test in OwnBridge shows which accounts have one)", g.Address))
	}
	return mb, nil
}

func (t *tools) registerOutOfOffice(s *sdk.Server) {
	addData(t, s, &sdk.Tool{
		Name:        "get_out_of_office",
		Description: "Show the out-of-office reply of your mailbox, or of one you manage.",
		Annotations: annotations("Show out-of-office reply", true, false, true),
	}, func(ctx context.Context, c call, in mailboxInput) (oooOut, error) {
		g, err := c.acc.Account(in.Mailbox)
		if err != nil {
			return oooOut{}, err
		}
		mb, err := t.oooBackend(ctx, g)
		if err != nil {
			return oooOut{}, err
		}
		o, err := mb.OutOfOffice(ctx)
		return oooView(o), err
	})
	type setOOOInput struct {
		Mailbox string `json:"mailbox,omitempty" jsonschema:"address of a mailbox you manage; omit for your own"`
		Enabled bool   `json:"enabled" jsonschema:"true to turn the reply on, false to turn it off"`
		Subject string `json:"subject,omitempty"`
		Text    string `json:"text,omitempty" jsonschema:"the reply's text (needed when enabled)"`
		Start   string `json:"start,omitempty" jsonschema:"first day, YYYY-MM-DD; omit to start now"`
		End     string `json:"end,omitempty" jsonschema:"last day, YYYY-MM-DD; omit for no end"`
		Zone    string `json:"zone,omitempty" jsonschema:"offset the days are in, e.g. +0100; omit for the server's"`
		Days    int    `json:"days,omitempty" jsonschema:"days between two replies to the same sender (default 7)"`
	}
	addData(t, s, &sdk.Tool{
		Name:        "set_out_of_office",
		Description: "Turn the out-of-office reply of your mailbox, or of one you manage, on (with text and optional days) or off. Turning it on needs the right to send mail to anyone, since it answers every sender.",
		Annotations: annotations("Set out-of-office reply", false, false, true),
	}, func(ctx context.Context, c call, in setOOOInput) (oooOut, error) {
		// The reply goes to every sender: with the text chosen here, that
		// is sending to anyone. Turning it off sends nothing and stays
		// with organise. control decides.
		g, err := c.acc.MayOutOfOffice(in.Mailbox, in.Enabled)
		if err != nil {
			return oooOut{}, err
		}
		mb, err := t.oooBackend(ctx, g)
		if err != nil {
			return oooOut{}, err
		}
		o, err := mb.SetOutOfOffice(ctx, mail.OutOfOffice{Enabled: in.Enabled, Subject: in.Subject, Text: in.Text,
			Start: in.Start, End: in.End, Zone: in.Zone, Days: in.Days})
		return oooView(o), err
	})
}
