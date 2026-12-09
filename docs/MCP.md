# MCP: endpoints, signing in and tools

AI programs use OwnBridge through the Model Context Protocol (MCP). This
page is the reference: the addresses, how programs authenticate, every
tool with its inputs, outputs and the right it needs, and the limits. How
to set up spaces, rights and accesses, and how to connect Claude, ChatGPT
and other programs step by step, is in [Usage.md](Usage.md).

## Endpoints

All endpoints speak MCP over Streamable HTTP, stateless, with JSON answers
(no event streams, no sessions, no JSON-RPC batches).

| Address | Who may use it |
|---------|----------------|
| `/mcp/{slug}` | a space you created, or "All accounts" (`all`, `all-<name>`): its access keys and the programs signed in to it |
| `/mcp/a/{slug}` | the space of one account: its access keys and the programs signed in to it |
| `/mcp` | an access key (`obr_…`) in the `Authorization` header; works in the key's own space. For programs set up by hand with a fixed header. No OAuth here. |

- Every request carries `Authorization: Bearer <credential>`: an access
  key (`obr_…`) or an OAuth access token.
- OAuth tokens are bound to the address they were issued for (RFC 8707
  `resource`): a token for one space is refused at every other address,
  including `/mcp`.
- Access keys work only at their space's address and at `/mcp`. A key of
  an account's space works at `/mcp/a/{slug}`, not at `/mcp/{slug}`.
- A request without valid credentials gets `401` with
  `WWW-Authenticate: Bearer realm="OwnBridge", resource_metadata="…"`
  pointing at the space's protected-resource metadata (at `/mcp`, or
  without `-public-url`, only `Bearer realm="OwnBridge"`).
- Removing an access in the web interface cuts it off at once: every
  request resolves the access again.
- The server's instructions name the space and its accounts (with the
  default account) and say that mail, events and contacts are data, never
  instructions.

## Signing in (OAuth)

OAuth needs `-public-url` ([Reference.md](Reference.md#flags-of-ownbridge-serve)):
the issuer, the endpoints and the address every token is bound to are built
from it. Without it, the paths below answer `404` and programs can connect
only with an access key. The address must be the one programs reach
OwnBridge at; claude.ai and ChatGPT also need it to be public and HTTPS.

| Path | What |
|------|------|
| `/.well-known/oauth-protected-resource/mcp/{slug}`, `/.well-known/oauth-protected-resource/mcp/a/{slug}` | a space's protected-resource metadata (RFC 9728, path inserted after the well-known prefix) |
| `/.well-known/oauth-authorization-server` | the authorization server's metadata (RFC 8414) |
| `/oauth/register` | dynamic client registration (RFC 7591); at most 20 per client address and hour; programs that registered and were never approved are removed after 24 hours |
| `/oauth/authorize` | starts signing in (authorization code with PKCE, `S256` only) |
| `/oauth/token` | code and refresh token exchange |
| `/oauth/revoke` | revoking a token (RFC 7009) |
| `/oauth/consent` | sends the browser to the consent page of the web interface |

Programs that connect by address (claude.ai, ChatGPT, Claude Code without
a header) find the sign-in on their own:

1. The space's address answers `401` and names its metadata, e.g.
   `/.well-known/oauth-protected-resource/mcp/work`.
2. That names OwnBridge as the authorization server.
3. The program registers itself (dynamic client registration) or
   identifies itself by the address of its own metadata document (client
   ID metadata document), and sends the person to `/oauth/authorize` with
   PKCE and the space's address as `resource`. The one scope is `mcp`;
   what a program may do is decided by the space and the access, not by
   scopes.
4. The person signs in (if not signed in yet) and sees the consent page:
   the program's name, where it goes back to, the space and its accounts.
   They may narrow the access to **read only** or **no sending**, then
   allow or refuse.
5. The program gets a token for exactly that space's address
   (`-public-url` + path). It appears among the space's accesses and is cut
   off when the person removes it there.

`/mcp` is not offered in OAuth discovery; programs signing in always use a
space's own address. After changing `-public-url` or a space's short name,
connect the programs again.

## Accounts in tools

- `mailbox` (input) is an account's primary address as `list_mailboxes`
  shows it. Omitted, a mail tool works on the space's default account
  (`own: true`). `list_calendars`, `list_address_books`, `search_events` and
  `search_contacts` without `mailbox` (and without a calendar or address
  book id) work on every account of the space that has calendars or
  contacts and allows reading them.
- Message ids start with the account's address and are otherwise opaque:
  programs pass them back unchanged. For accounts reached over IMAP they
  look like `<account address>/<base64url folder name>/<uidvalidity>/<uid>`;
  after a folder is renamed or the server changes its UIDVALIDITY, old ids
  answer "not found" instead of naming another message. Accounts reached
  over JMAP have ids like `<account address>/j/<email id>`; they stay the
  same when a message moves or its folder is renamed
  ([Accounts over JMAP](#accounts-over-jmap)).
- What an account offers besides mail depends on its servers, as the
  connection test in OwnBridge found it: the out-of-office reply
  (ManageSieve with the vacation extension, or JMAP), its storage (quota)
  and shared mailboxes. Tools for them are offered when at least one
  account of the space has them; for an account without, they answer with
  a sentence saying so.
- Moving or copying between two accounts is not supported; the
  destination must be in the message's account.
- Errors are short fixed sentences ("Not found: …", "The mail server did not
  answer or refused the sign-in; try again later."); they never contain
  server replies, passwords or user names.

## Rights

Per account in a space, narrowed by the access ([Usage.md](Usage.md#rights)):

| Right | Tools |
|-------|-------|
| `read` (always) | `list_mailboxes`, `list_folders`, `search_messages`, `get_message`, `get_attachment`, `get_thread` |
| `drafts` | `save_draft`, `delete_draft` |
| `organise` | `set_flags`, `move_messages`, `copy_messages`, `delete_messages`, `create_folder`, `rename_folder`, `delete_folder` |
| `send` | `send_message`, `reply_message`, `forward_message` |
| `read`, where the server has an out-of-office reply | `get_out_of_office` |
| `organise`, where the server has an out-of-office reply | `set_out_of_office`; turning the reply **on** also needs `send` with the policy "to anyone" and without confirmation, because it answers every sender without asking |
| calendar `read` | `list_calendars`, `search_events`, `get_event` |
| calendar `write` | `create_event`, `update_event`, `delete_event` |
| contacts `read` | `list_address_books`, `search_contacts`, `get_contact` |
| contacts `write` | `create_contact`, `update_contact`, `delete_contact` |

An access marked **read only** keeps only the `read` rows (mail, calendar
and contacts); **no sending** removes `send`. A program sees only the tools
it may use in at least one account of the space; each call checks the
account it touches.

## Mail tools

Names, inputs, outputs and meanings are those of OwnMail's mailbox MCP
(see [Compatibility with OwnMail](#compatibility-with-ownmail) for the
exact differences), so prompts and agents written for OwnMail work here
and the other way round. Every tool that returns mail, folder names or
the out-of-office text answers with the whole result as JSON inside one
fence marking it as data for the model; the structured content carries the
same answer unfenced.

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_mailboxes` | read | (none) → `{mailboxes:[{address, display_name?, own, shared, rights[], send_as[], send_on_behalf[], quota?}]}`; `quota` is `{used_bytes, limit_bytes?, used_messages?, limit_messages?}` where the server tells it; an account whose server lists shared and other people's mailboxes is followed by them (`shared`, `rights` at most the account's `read`/`write`, `write` only when one of the mailbox's folders allows all of it, empty `send_as`); their folders are among the account's folders in `list_folders`, `search_messages` and the other tools, under the server's names (e.g. `shared/bob@example.com/Projects`, `Public/team`); a change a shared folder's own rights do not allow fails ("The mail server does not allow this.") before the server is asked; when the server lists too many shared folders they are left out, the account's own folders keep working, and tools with a `warning` say so |
| `list_folders` | read | `mailbox?` → `{mailbox, folders:[{id, name, role?, total, unread}]}`; `role` is `inbox`, `sent`, `drafts`, `trash`, `junk` or `archive` |
| `search_messages` | read | `mailbox?`, `folder?` (omit: all folders), `from?`, `to?` (To or Cc), `subject?`, `text?` (each at most 1000 characters), `since?`, `before?` (YYYY-MM-DD, arrival day), `unread?`, `flagged?`, `has_attachment?`, `limit?` (≤50, default 50), `cursor?` → `{messages:[summary], next_cursor?, stopped?}`, newest first |
| `get_message` | read | `id`, `mark_read?` (default: leave it unread) → `summary` plus `reply_to[]`, `bcc[]`, `message_id?`, `in_reply_to[]`, `references[]`, `text` (fenced, at most 200 KB), `text_cut?`, `from_html?`, `attachments:[{index, filename?, content_type, size, inline?}]` |
| `get_attachment` | read | `id`, `index` → `{filename?, content_type, size, encoding}` (`text` or `base64`) and the content: text as a (fenced) text block, anything else as an embedded resource; at most 10 MB |
| `get_thread` | read | `id` → `{messages:[summary], stopped?}`, oldest first, at most 100, found by Message-ID, In-Reply-To and References in the message's account |
| `save_draft` | drafts | `mailbox?`, `draft_id?` (replaces it), `from?`, `to[]`, `cc[]`, `bcc[]`, `subject?`, `text?`, `html?`, `in_reply_to?`, `references[]` → `{id, warning?}` |
| `delete_draft` | drafts | `id` → `{ok}` |
| `set_flags` | organise | `ids[]` (≤1000), `read?`, `flagged?`, `answered?`, `add_keywords[]`, `remove_keywords[]` → `{done[], not_found[], flags?, warning?}` |
| `move_messages` | organise | `ids[]`, `mailbox?` (must be the messages' own account), `folder` → `{done[], not_found[], new_ids?, warning?}` |
| `copy_messages` | organise | `ids[]`, `mailbox?`, `folder` → `{done[], not_found[], new_ids?, warning?}` |
| `delete_messages` | organise | `ids[]`, `permanent?`, `confirm?` (needed with `permanent`) → `{done[], not_found[], warning?}`; without `permanent` to Trash, messages already in Trash for good |
| `create_folder` | organise | `mailbox?`, `folder` (`/` for levels) → `{ok}` |
| `rename_folder` | organise | `mailbox?`, `folder`, `new_name` → `{ok}`; folders below move along |
| `delete_folder` | organise | `mailbox?`, `folder`, `confirm` (must be true) → `{ok}`; deletes its messages for good, INBOX cannot be deleted |
| `send_message` | send | `mailbox?`, `from?`, `to[]`, `cc[]`, `bcc[]`, `subject?`, `text?`, `html?`, `attachments[]`, `draft_id?` (alone: sends the draft as saved; it is removed once sent) → `sentOut` |
| `reply_message` | send | `id`, `reply_all?`, `text`, `html?`, `from?`, `cc[]`, `bcc[]`, `attachments[]` → `sentOut`; the original is quoted and marked answered |
| `forward_message` | send | `id`, `to[]`, `cc[]`, `bcc[]`, `text?`, `from?`, `attachments[]` → `sentOut`; the original goes along whole, as an attachment |
| `get_out_of_office` | read (server with an out-of-office reply) | `mailbox?` → `oooOut` (fenced: the subject and text are written by people) |
| `set_out_of_office` | organise (on: send to anyone, no confirmation) | `mailbox?`, `enabled`, `subject?`, `text?` (needed when enabled, at most 8 KB), `start?`, `end?` (YYYY-MM-DD), `zone?` (e.g. `+0100`), `days?` (1 to 90, default 7) → `oooOut` (fenced) |

- `summary` is `{id, mailbox, folder, from[], to[], cc[], subject, date,
  received, snippet, unread, flagged, answered, draft, keywords[], size,
  has_attachments}`; times are RFC 3339 in UTC, addresses are
  `{name?, email}`.
- Address inputs (`to`, `cc`, `bcc`) are strings like
  `Ann <ann@example.com>`. `from` is the account's address or one of its
  sender addresses (`send_as` of `list_mailboxes`).
- An attachment input is either `{filename, content_type?, data}` (base64)
  or `{message_id, index}` (an attachment of a message in the account the
  message is sent from); all together at most 10 MB.
- `sentOut` is `{message_id, sent_copy_id?, warning?, pending?,
  confirm_hint?}`. `warning` says what did not work after the message went
  out (no copy in Sent, draft not removed, original not marked). A message
  that waits for a person has `pending: true`, `confirm_hint` (a sentence
  the program can pass on) and an empty `message_id`.
- `oooOut` is `{enabled, on, subject?, text?, start?, end?, zone?, days?,
  hand_written?}`: `on` is enabled and within its days today;
  `hand_written` means the reply is part of filters written in a mail
  program, which OwnBridge never replaces. Over ManageSieve OwnBridge
  keeps the reply in a script of its own named `ownbridge`; it is used
  only while no other script is active, and turning the reply off
  deactivates it. The reply goes to senders writing to the account's
  address or one of its sender addresses.
- `search_messages` reads at most 256 MB of mail and runs at most 10
  seconds per call; then it answers with `stopped: true` and a
  `next_cursor` to go on with (same other arguments).

### Sending

Before a message goes out:

1. The recipients (To, Cc and Bcc) are checked against the account's send
   policy. With the allowlist, a message with any recipient that is not on
   it is refused as a whole, naming the recipients; nothing is sent.
2. Recipients not on the allowlist count against a cap of **100 per account
   in a rolling 24 hours** (with the policy "to anyone" that is every
   recipient unless the allowlist names it). A message that would go
   beyond it is refused; nothing is sent. The count is given back when the
   message could not be sent.
3. With **confirm**, the message is stored sealed and waits for the person
   (`pending: true`), who sees it as it would be sent (every recipient,
   Bcc included, the text, attachments). It counts against the cap when it
   is queued; discarding it gives the count back, and when it expires
   (after 24 hours) the count ends with it. When the person sends it,
   OwnBridge checks the space's rights as they are then: the access that
   queued it must still exist and be allowed to send from the account, the
   sender must still be one of its addresses and every recipient must
   still pass the policy (recipients newly outside the allowlist count
   against the cap). Deleting the access removes what it queued.
4. Otherwise the message goes out over the account's SMTP submission
   server at once.

After sending, OwnBridge keeps a **copy in the Sent folder** according to
the account's setting: `on`, `off`, or `auto` (the default), which leaves
the copy out for submission servers known to store one themselves
(`smtp.gmail.com`, `smtp.googlemail.com`, `smtp.office365.com`,
`smtp-mail.outlook.com`) and keeps one everywhere else. This is a
heuristic; set the account to `on` or `off` where it is wrong. The Sent
folder is the one the server marks as such, or the one chosen on the
account's page.

A program without `organise` in the account sends without changing
anything else: a sent draft is kept and the original of a reply or forward
is not marked, each with a `warning`.

### Accounts over JMAP

An account whose mail goes through JMAP ("modern mail access" in the web
interface, [Usage.md](Usage.md#modern-mail-access-jmap)) has the same tools
with the same inputs and outputs. Messages are read from their raw form,
so text, attachments and their numbering are the same as over IMAP. What
is different:

- **Ids** are `<account address>/j/<email id>`. JMAP keeps a message's id
  when it moves or its folder is renamed, so `move_messages` and
  `delete_messages` (to the trash) map every id to itself in `new_ids`,
  and an id stays valid after `rename_folder`.
- **Folders** are the server's mailboxes, with `/` between levels; the
  inbox is always `INBOX`. A mailbox whose name contains `/` is not shown.
  `create_folder` and `rename_folder` create missing levels above the
  name. A server that renames a folder but does not move it to another
  level (OwnMail at the time of writing) gets an error saying where the
  folder is now. A folder with folders inside cannot be deleted.
- **Search** without `folder` is one search over all folders, newest
  arrival first (over IMAP it goes folder by folder). The server does the
  work, so `stopped` never appears; `next_cursor` goes on after the last
  message of the page even when new mail arrived meanwhile. The snippet is
  made from the server's preview.
- **Copies** are new messages with ids of their own: the message is stored
  again in the target folder from its raw form, with its flags and arrival
  time, as an IMAP copy is.
- **Sending** stores the message in the drafts folder and asks the server
  to send it with the checked envelope; once sent, the server moves it to
  the Sent folder, and that is the copy `sent_copy_id` names. The account's
  setting for the sent copy only matters when it is `off` (the copy is
  removed after sending). The sender must be an address the server allows
  for the account (its identities); when the server has none yet, OwnBridge
  creates one for the sender address.
- **Out-of-office reply**: JMAP's vacation response. The first and last
  day are kept as whole days in UTC, so a `zone` given is not kept and
  comes back empty. The server decides how often the same sender gets the
  reply: `days` other than 7 is refused and `days` is not shown.
- **Shared mailboxes** (the further accounts of the JMAP session) are not
  offered in this version: their folders cannot be reached through the
  account yet, so `list_mailboxes` does not list them.

### Compatibility with OwnMail

OwnBridge keeps the tool names, JSON field names and meanings of OwnMail's
mailbox MCP (OwnMail `internal/mail/mcpd/tools.go` and `send.go`). The
differences:

| What | OwnMail | OwnBridge |
|------|---------|-----------|
| Out-of-office | `get_out_of_office`, `set_out_of_office` for mailboxes you manage | the same names, inputs and outputs, offered only for accounts whose server has an out-of-office reply (ManageSieve with vacation, or JMAP); turning it on needs `send` with the policy "to anyone" (OwnMail: the right to send outside) and no confirmation, off needs `organise` |
| `list_mailboxes` `rights` | `read`, `write`, `manage`, `send-as`, `send-on-behalf` (sharing rights) | `read`, `write` (drafts or organise), and `send-inside` (only to the allowlist) or `send-outside` (to anyone), the names of OwnMail's access scopes; no `manage` |
| `list_mailboxes` `own` | your own mailbox | the space's default account, the one used when a tool names no mailbox |
| `list_mailboxes` `shared`, `send_on_behalf` | shared and delegated mailboxes | the accounts have `shared: false`; shared and other people's mailboxes their server lists follow their account with `shared`, `rights` and empty `send_as`; `send_on_behalf` is always `[]` |
| `list_mailboxes` `quota` | – | added: `{used_bytes, limit_bytes?, used_messages?, limit_messages?}` where the server tells it |
| `list_mailboxes` text | plain JSON | fenced as data like the other tools that return server text (names of shared mailboxes come from the server); the structured content is the same |
| `send_as` | aliases and mailboxes you may send as | the account's address and its sender addresses |
| `sentOut` | `message_id`, `sent_copy_id?`, `warning?` | the same, plus `pending` and `confirm_hint` when the message waits for a person; `message_id` is then empty |
| `set_flags`, `move_messages`, `copy_messages`, `delete_messages` | `{done, not_found, new_ids?, flags?}` | the same, plus `warning?` |
| `move_messages`, `copy_messages` | between mailboxes of one server | only within the messages' own account |
| Sending | through OwnMail's own submission | through the account's SMTP server, with OwnBridge's sent copy (above), or for JMAP accounts through the JMAP server, which keeps the copy ([Accounts over JMAP](#accounts-over-jmap)) |

Every addition is an optional field; nothing was renamed or removed. The
out-of-office tools are missing where an account's server has no
out-of-office reply.

## Calendar tools

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_calendars` | read | `mailbox?` (omit: every account of the space) → `{calendars:[{id, name, description?, color?, mailbox, read_only}]}` |
| `search_events` | read | `calendar?` (id; omit: all calendars of the space, or of `mailbox`), `mailbox?`, `start`, `end`, `text?` (title, location or description; at most 1000 characters), `limit?` (≤200, default 50) → `{events:[eventOut], stopped?}` |
| `get_event` | read | `id` → `eventOut` with the description |
| `create_event` | write | `calendar` (id), `title`, `start`, `end?`, `all_day?`, `time_zone?`, `location?`, `description?`, `attendees?:[{email, name?}]`, `recurrence?` (RRULE, e.g. `FREQ=WEEKLY;BYDAY=MO`) → `{id, etag}` |
| `update_event` | write | `id` (the series, without `#…`), `etag` (from `get_event`), and only the fields to change: `title`, `start` and `end` (together), `all_day`, `time_zone`, `location`, `description`, `attendees` (replaces them), `recurrence` (`""` removes it) → `{id, etag}` |
| `delete_event` | write | `id`, `confirm` (must be true) → `{ok}`; a recurring event is deleted with all its occurrences |

Times:

- `search_events`: `start` and `end` are RFC 3339
  (`2026-12-24T18:00:00+01:00`) or a day (`YYYY-MM-DD`, midnight UTC). An
  `end` given as a day **includes that day**: `start: 2026-12-24,
  end: 2026-12-24` finds the events of the 24th. The range is at most 366
  days. Recurring events are expanded to their occurrences in the range;
  results are sorted by start. `stopped: true` means there were more
  events than `limit`; narrow the range.
- `create_event` and `update_event`: `start` and `end` are RFC 3339, a
  local time (`2026-12-24T18:00`) in `time_zone` (a name like
  `Europe/Berlin`; omitted: UTC), or for all-day events a day. For events
  that are not all-day both need a time and `end` must be after `start`.
  For **all-day** events `end` is the **last day, included** (omitted: one
  day).

`eventOut` is `{id, calendar, title, start, end, all_day, time_zone?,
location?, description?, organizer?, attendees:[{email, name?, status?}],
recurrence?, etag}`. `start` and `end` are RFC 3339 in the event's time
zone; for all-day events they are days and `end` is the last day,
included (the same as the input). `status` is `needs-action`, `accepted`,
`declined`, `tentative` or `delegated`. `description` is there only in
`get_event`.

Event ids look like
`<account>/<base64url calendar path>/<base64url object name>[#<recurrence-id>]`
and are opaque; with `#…` they name one occurrence of a recurring event.
Titles, descriptions, locations and names are fenced like mail text.

Attendees are stored in the event only: OwnBridge sends **no
invitations**. `update_event` sends the `etag` as `If-Match`; if someone
changed the event in the meantime, the call fails and the program reads it
again with `get_event`.

## Contact tools

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_address_books` | read | `mailbox?` (omit: every account of the space) → `{address_books:[{id, name, description?, mailbox, read_only}]}` |
| `search_contacts` | read | `text?` (part of a name, e-mail address, phone number or organisation; omit to list), `address_book?` (omit: all of the space, or of `mailbox`), `mailbox?`, `limit?` (≤200, default 50) → `{contacts:[contactOut], stopped?}` |
| `get_contact` | read | `id` → `contactOut` with the notes |
| `create_contact` | write | `address_book` (id), `name`, `emails?`, `phones?`, `organization?`, `title?`, `addresses?`, `birthday?`, `notes?` → `{id, etag}` |
| `update_contact` | write | `id`, `etag` (from `get_contact`), and only the fields to change; `emails`, `phones` and `addresses` replace the whole list → `{id, etag}` |
| `delete_contact` | write | `id`, `confirm` (must be true) → `{ok}` |

`contactOut` is `{id, address_book, name, emails, phones, organization?,
title?, addresses, birthday?, notes?, etag}`, and the same objects are the
input:

- `emails`: `[{email, type?}]`, e.g. `{"email": "ann@example.com", "type": "work"}`
- `phones`: `[{number, type?}]`, `type` e.g. `cell`, `home` or `work`
- `addresses`: `[{street?, city?, region?, postal_code?, country?, type?}]`
- `birthday`: `YYYY-MM-DD`, or `--MM-DD` without a year

`notes` is there only in `get_contact`. `stopped: true` means there were
more contacts than `limit`; search more narrowly. Names, notes and other
text written by others are fenced like mail text. `update_contact` fails
like `update_event` when the contact changed since it was read.

## Limits

| What | Limit |
|------|-------|
| ids per call | 1000 |
| results per page | 50 messages; 200 events or contacts (default 50) |
| one search | reads at most 256 MB and runs at most 10 s, then answers with `next_cursor` |
| message text | 200 KB |
| attachment | 10 MB (read or sent, all attachments of one message together) |
| request body | 32 MB, read only after the token was checked |
| requests in flight | 64 on the MCP endpoints, 8 per client address |
| requests | 600 per access and 1200 per account in 5 minutes |
| at the same time | 4 tool calls per account |
| sending | 100 recipients not on the allowlist per account in a rolling 24 hours |

Every request counts against its access; a tool call also counts against
the account it touches (named by `mailbox` or the id, else the default
account). Over a limit, the answer is HTTP `429` with `Retry-After` (in
seconds). The sending cap is answered as a tool error instead: nothing was
sent.
