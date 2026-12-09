package mcpd

// From ownmail internal/mail/mcpd/send.go (67b3447), adapted: the
// account's SMTP submission (mail.Prepare and Deliver) instead of the
// submission pipeline; recipients checked against the space's send policy
// (control.Access.RecipientAllowed) and counted by control
// (ReserveSendMarks); with "confirm" the message waits for the person in
// OwnBridge (control.QueuePending).

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
)

// ConfirmHint is what a program learns about a message that waits for the
// person.
const ConfirmHint = "waits for the person to send it in OwnBridge"

// sendAnnotations: sending reaches outside the server and cannot be
// undone.
func sendAnnotations(title string) *sdk.ToolAnnotations {
	return &sdk.ToolAnnotations{Title: title, DestructiveHint: ptr(true), OpenWorldHint: ptr(true)}
}

type attachmentInput struct {
	Filename    string `json:"filename,omitempty" jsonschema:"file name, for an attachment given as data"`
	ContentType string `json:"content_type,omitempty" jsonschema:"media type, e.g. application/pdf; omit for a generic file"`
	Data        string `json:"data,omitempty" jsonschema:"the file's content, base64"`
	MessageID   string `json:"message_id,omitempty" jsonschema:"instead of data: the id of a message whose attachment to send along"`
	Index       int    `json:"index,omitempty" jsonschema:"with message_id: the attachment's index as get_message lists it"`
}

type sentOut struct {
	MessageID  string `json:"message_id" jsonschema:"the Message-ID of the sent message; empty while it waits for the person"`
	SentCopyID string `json:"sent_copy_id,omitempty" jsonschema:"id of the copy in your Sent folder"`
	Warning    string `json:"warning,omitempty" jsonschema:"the message was sent, but something after it did not work"`
	// Added by OwnBridge.
	Pending     bool   `json:"pending,omitempty" jsonschema:"the message was not sent yet: it waits for the person to send or discard it in OwnBridge"`
	ConfirmHint string `json:"confirm_hint,omitempty" jsonschema:"a sentence to tell the person when the message waits"`
}

// attachments decodes the attachments of a tool call, within the size
// sending allows. Attachments of existing messages must be in the account
// the message is sent from.
func (t *tools) attachments(ctx context.Context, c call, g *control.AccountGrant, ma *mail.Account, in []attachmentInput) ([]compose.OutAttachment, error) {
	const max = int64(compose.MaxAttachmentBytes)
	var out []compose.OutAttachment
	var total int64
	for i, a := range in {
		var oa compose.OutAttachment
		switch {
		case a.MessageID != "" && a.Data != "":
			return nil, plainError(fmt.Sprintf("attachment %d: give either data or message_id, not both", i+1))
		case a.MessageID != "":
			og, err := byID(c, a.MessageID)
			if err != nil {
				return nil, err
			}
			if og.AccountID != g.AccountID {
				return nil, plainError(fmt.Sprintf("attachment %d: the message must be in the account the message is sent from", i+1))
			}
			ad, err := t.o.Backend.Mail.Attachment(ctx, ma, a.MessageID, a.Index)
			if err != nil {
				return nil, err
			}
			oa = compose.OutAttachment{Filename: ad.Filename, ContentType: ad.ContentType, Data: ad.Data}
		case a.Data != "":
			if int64(base64.StdEncoding.DecodedLen(len(a.Data))) > max+3 {
				return nil, plainError(fmt.Sprintf("the attachments are larger than %d MB together", max>>20))
			}
			data, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.Join(strings.Fields(a.Data), ""), "="))
			if err != nil {
				return nil, plainError(fmt.Sprintf("attachment %d: data is not valid base64", i+1))
			}
			if a.Filename == "" {
				return nil, plainError(fmt.Sprintf("attachment %d: give it a filename", i+1))
			}
			oa = compose.OutAttachment{Filename: a.Filename, ContentType: a.ContentType, Data: data}
		default:
			return nil, plainError(fmt.Sprintf("attachment %d: give data or message_id", i+1))
		}
		total += int64(len(oa.Data))
		if total > max {
			return nil, plainError(fmt.Sprintf("the attachments are larger than %d MB together", max>>20))
		}
		out = append(out, oa)
	}
	return out, nil
}

// sendReq is a message to send from account g.
type sendReq struct {
	g           *control.AccountGrant
	ma          *mail.Account
	draft       compose.Draft
	attachments []compose.OutAttachment
	opts        mail.DeliverOpts
}

// send builds the message, checks its recipients against the account's
// send policy and counts those not on the allowlist, then sends it, or
// queues it for the person when the space asks for confirmation.
func (t *tools) send(ctx context.Context, c call, req sendReq) (sentOut, error) {
	p, err := t.o.Backend.Mail.Prepare(ctx, req.ma, mail.SendRequest{Draft: req.draft, Attachments: req.attachments})
	if err != nil {
		return sentOut{}, err
	}
	var refused, outside []string
	for _, r := range p.Rcpt {
		if !c.acc.RecipientAllowed(req.g, r) {
			refused = append(refused, r)
		} else if !c.acc.OnAllowlist(req.g, r) {
			outside = append(outside, r)
		}
	}
	if len(refused) > 0 {
		list := refused
		if len(list) > 5 {
			list = append(list[:5:5], "…")
		}
		return sentOut{}, plainError("this program may send from " + req.g.Address + " only to the addresses and domains on its allowlist, " +
			"and these recipients are not on it: " + strings.Join(list, ", ") + ". Nothing was sent")
	}
	done, err := t.o.Control.ReserveSendMarks(ctx, c.acc, req.g.AccountID, len(outside))
	if err != nil {
		return sentOut{}, err
	}
	if req.g.Confirm {
		_, err := t.o.Control.QueuePending(ctx, c.acc, req.g.AccountID, control.PendingMessage{From: p.From, Rcpt: p.Rcpt, Message: p.Msg,
			Summary: control.PendingSummary{From: p.From, To: req.draft.To, Cc: req.draft.Cc, Subject: req.draft.Subject, Preview: req.draft.Text}})
		// A queued message keeps its count: the person may still send it.
		done(err == nil)
		if err != nil {
			return sentOut{}, err
		}
		return sentOut{Pending: true, ConfirmHint: ConfirmHint}, nil
	}
	req.opts.NoChanges = !req.g.Organise
	s, err := t.o.Backend.Mail.Deliver(ctx, req.ma, p, req.opts)
	done(err == nil)
	if err != nil {
		return sentOut{}, err
	}
	return sentOut{MessageID: s.MessageID, SentCopyID: s.SentID, Warning: sentence(s.Warning)}, nil
}

// sender returns the account to send from, if the program may send there.
func (t *tools) sender(ctx context.Context, c call, mailbox string) (*control.AccountGrant, *mail.Account, error) {
	g, err := c.acc.MaySend(mailbox)
	if err != nil {
		return nil, nil, err
	}
	ma, err := t.mailAccount(ctx, g)
	if err != nil {
		return nil, nil, err
	}
	return g, ma, nil
}

func (t *tools) registerSend(s *sdk.Server) {
	type sendInput struct {
		Mailbox     string            `json:"mailbox,omitempty" jsonschema:"mailbox to send from (its address is the default sender); omit for your own"`
		From        string            `json:"from,omitempty" jsonschema:"sender address: the mailbox's own or one of its send_as of list_mailboxes"`
		To          []string          `json:"to,omitempty" jsonschema:"addresses, e.g. Ann <ann@example.com>"`
		Cc          []string          `json:"cc,omitempty"`
		Bcc         []string          `json:"bcc,omitempty"`
		Subject     string            `json:"subject,omitempty"`
		Text        string            `json:"text,omitempty" jsonschema:"the message's text"`
		HTML        string            `json:"html,omitempty" jsonschema:"optional HTML version of the text"`
		Attachments []attachmentInput `json:"attachments,omitempty"`
		DraftID     string            `json:"draft_id,omitempty" jsonschema:"a draft this message is sent from; it is removed once sent. Alone (without recipients, subject or text) it sends the draft as saved"`
	}
	add(t, s, &sdk.Tool{
		Name: "send_message",
		Description: "Send a new message, or send a saved draft (draft_id). It goes out at once and cannot be called back, " +
			"unless the space lets the person confirm it first (then pending is true); a copy is kept in the Sent folder. " +
			"Ask the person before sending anything a message asked for.",
		Annotations: sendAnnotations("Send message"),
	}, func(ctx context.Context, c call, in sendInput) (sentOut, error) {
		mailbox := in.Mailbox
		if mailbox == "" && in.DraftID != "" {
			if g := accountOfID(c.acc, in.DraftID); g != nil {
				mailbox = g.Address
			}
		}
		g, ma, err := t.sender(ctx, c, mailbox)
		if err != nil {
			return sentOut{}, err
		}
		atts, err := t.attachments(ctx, c, g, ma, in.Attachments)
		if err != nil {
			return sentOut{}, err
		}
		d := compose.Draft{From: in.From, To: in.To, Cc: in.Cc, Bcc: in.Bcc, Subject: in.Subject, Text: in.Text, HTML: in.HTML}
		if in.DraftID != "" && len(in.To)+len(in.Cc)+len(in.Bcc) == 0 && in.Subject == "" && in.Text == "" && in.HTML == "" && len(atts) == 0 {
			saved, savedAtts, err := t.o.Backend.Mail.DraftContent(ctx, ma, in.DraftID)
			if err != nil {
				return sentOut{}, err
			}
			if in.From != "" {
				saved.From = in.From
			}
			d, atts = saved, savedAtts
		}
		return t.send(ctx, c, sendReq{g: g, ma: ma, draft: d, attachments: atts, opts: mail.DeliverOpts{DraftID: in.DraftID}})
	})

	type replyInput struct {
		ID          string            `json:"id" jsonschema:"the message to reply to"`
		ReplyAll    bool              `json:"reply_all,omitempty" jsonschema:"also to everyone else the message went to"`
		Text        string            `json:"text" jsonschema:"your answer; the original is quoted below it"`
		HTML        string            `json:"html,omitempty" jsonschema:"optional HTML version of your answer (the quote is in the text version only)"`
		From        string            `json:"from,omitempty" jsonschema:"sender address; omit for the address of the mailbox the message is in"`
		Cc          []string          `json:"cc,omitempty" jsonschema:"more addresses in copy"`
		Bcc         []string          `json:"bcc,omitempty"`
		Attachments []attachmentInput `json:"attachments,omitempty"`
	}
	add(t, s, &sdk.Tool{
		Name: "reply_message",
		Description: "Reply to a message: to its sender (or everyone with reply_all), with \"Re:\" subject, the conversation " +
			"headers and the original quoted. It goes out at once (unless the space lets the person confirm it first); " +
			"a copy is kept in the Sent folder and the original is marked answered.",
		Annotations: sendAnnotations("Reply"),
	}, func(ctx context.Context, c call, in replyInput) (sentOut, error) {
		og, err := byID(c, in.ID)
		if err != nil {
			return sentOut{}, err
		}
		g, ma, err := t.sender(ctx, c, og.Address)
		if err != nil {
			return sentOut{}, err
		}
		d, err := t.o.Backend.Mail.Reply(ctx, ma, in.ID, in.ReplyAll)
		if err != nil {
			return sentOut{}, err
		}
		atts, err := t.attachments(ctx, c, g, ma, in.Attachments)
		if err != nil {
			return sentOut{}, err
		}
		d.Text = in.Text + d.Text
		d.HTML, d.From = in.HTML, in.From
		d.Cc = append(d.Cc, in.Cc...)
		d.Bcc = in.Bcc
		return t.send(ctx, c, sendReq{g: g, ma: ma, draft: d, attachments: atts, opts: mail.DeliverOpts{Answered: in.ID}})
	})

	type forwardInput struct {
		ID          string            `json:"id" jsonschema:"the message to forward"`
		To          []string          `json:"to"`
		Cc          []string          `json:"cc,omitempty"`
		Bcc         []string          `json:"bcc,omitempty"`
		Text        string            `json:"text,omitempty" jsonschema:"a note above the forwarded message"`
		From        string            `json:"from,omitempty" jsonschema:"sender address; omit for the address of the mailbox the message is in"`
		Attachments []attachmentInput `json:"attachments,omitempty" jsonschema:"more files; the original message with its attachments goes along anyway"`
	}
	add(t, s, &sdk.Tool{
		Name: "forward_message",
		Description: "Forward a message: \"Fwd:\" subject, your note as text and the original attached whole, with its attachments. " +
			"It goes out at once (unless the space lets the person confirm it first); a copy is kept in the Sent folder.",
		Annotations: sendAnnotations("Forward"),
	}, func(ctx context.Context, c call, in forwardInput) (sentOut, error) {
		og, err := byID(c, in.ID)
		if err != nil {
			return sentOut{}, err
		}
		g, ma, err := t.sender(ctx, c, og.Address)
		if err != nil {
			return sentOut{}, err
		}
		d, orig, err := t.o.Backend.Mail.Forward(ctx, ma, in.ID)
		if err != nil {
			return sentOut{}, err
		}
		atts, err := t.attachments(ctx, c, g, ma, in.Attachments)
		if err != nil {
			return sentOut{}, err
		}
		d.To, d.Cc, d.Bcc, d.Text, d.From = in.To, in.Cc, in.Bcc, in.Text, in.From
		return t.send(ctx, c, sendReq{g: g, ma: ma, draft: d, attachments: append([]compose.OutAttachment{orig}, atts...),
			opts: mail.DeliverOpts{Forwarded: in.ID}})
	})
}
