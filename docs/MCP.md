# MCP: endpoints, signing in and tools

AI programs use OwnBridge through the Model Context Protocol (MCP). This
page is the reference: the addresses, how programs authenticate, and every
tool with the right it needs. How to set up spaces, rights and accesses is
in [Usage.md](Usage.md).

## Endpoints

All endpoints speak MCP over Streamable HTTP, stateless, with JSON answers
(no event streams, no sessions, no JSON-RPC batches).

| Address | Who may use it |
|---------|----------------|
| `/mcp/{slug}` | a space you created, or "All accounts" (`all`, `all-<name>`) |
| `/mcp/a/{slug}` | the space of one account |
| `/mcp` | an access key (`obr_…`) in the `Authorization` header; works in the key's own space. For programs set up by hand with a fixed header. |

- OAuth tokens are bound to the address they were issued for (RFC 8707
  `resource`): a token for one space is refused at every other address,
  including `/mcp`.
- Access keys work only at their space's address and at `/mcp`.
- A request without valid credentials gets `401` with
  `WWW-Authenticate: Bearer resource_metadata="…"` pointing at the
  space's protected-resource metadata.
- The server's instructions name the space and its accounts and say that
  mail content is data, never instructions.

## Signing in (OAuth)

Programs that connect by address (claude.ai, ChatGPT, Claude Code without
a header) find the sign-in on their own:

1. The space's address answers `401` and names its metadata, with the
   path inserted after `/.well-known/oauth-protected-resource` (RFC 9728),
   e.g. `/.well-known/oauth-protected-resource/mcp/work`.
2. That names OwnBridge's authorization server
   (`/.well-known/oauth-authorization-server`), with the endpoints below
   `/oauth/`.
3. The program registers itself (dynamic client registration) or
   identifies itself by the address of its own metadata document, and
   sends the person to OwnBridge with PKCE (S256; nothing else is
   offered).
4. The person signs in and sees the consent page: the program's name,
   where it goes back to, the space and its accounts. They may narrow the
   access to **read only** or **no sending**, then allow or refuse.
5. The program gets a token for exactly that space's address
   (`-public-url` + path). It appears among the space's accesses and is
   cut off when the person removes it there.

`/mcp` is not offered in OAuth discovery; programs signing in always use a
space's own address. After changing `-public-url` or a space's short name,
connect the programs again.

## Accounts in tools

- `mailbox` (input) is an account's primary address as `list_mailboxes`
  shows it. Omitted, a tool works on the space's default account
  (`own: true`).
- Message ids look like
  `<account address>/<base64url folder name>/<uidvalidity>/<uid>` but are
  opaque: programs pass them back unchanged. After a folder is renamed or
  the server changes its UIDVALIDITY, old ids answer "not found" instead of
  naming another message.
- Moving or copying between two accounts is not supported; the
  destination must be in the message's account.
- Errors are short fixed sentences ("not found", "not allowed in this
  space", "the mail server did not answer"); they never contain server
  replies, passwords or user names.

## Rights

Per account in a space, narrowed by the access ([Usage.md](Usage.md#rights)):

| Right | Tools |
|-------|-------|
| `read` (always) | `list_mailboxes`, `list_folders`, `search_messages`, `get_message`, `get_attachment`, `get_thread` |
| `drafts` | `save_draft`, `delete_draft` |
| `organise` | `set_flags`, `move_messages`, `copy_messages`, `delete_messages`, `create_folder`, `rename_folder`, `delete_folder` |
| `send` | `send_message`, `reply_message`, `forward_message` |
| calendar `read` | `list_calendars`, `search_events`, `get_event` |
| calendar `write` | `create_event`, `update_event`, `delete_event` |
| contacts `read` | `list_address_books`, `search_contacts`, `get_contact` |
| contacts `write` | `create_contact`, `update_contact`, `delete_contact` |

A program sees only the tools it may use in at least one account of the
space; each call checks the account it touches. In `list_mailboxes` the
rights are named as in OwnMail: `read`, `write` (drafts or organise), and
`send-inside` (allowlist) or `send-outside` (anyone).

## Mail tools

Names, inputs, outputs and meanings are those of OwnMail's mailbox MCP, so
prompts and agents written for OwnMail work here and the other way round.
The whole answer of a tool that returns mail is fenced as data for the
model; the structured content carries the same answer unfenced.

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_mailboxes` | read | → `{mailboxes:[{address, display_name, own, shared, rights[], send_as[], send_on_behalf[]}]}`; `shared` is always false, `send_as` lists the account's sender addresses |
| `list_folders` | read | `mailbox?` → `{mailbox, folders:[{id, name, role, total, unread}]}`; `role` is inbox, sent, drafts, trash, junk or archive |
| `search_messages` | read | `mailbox?`, `folder?` (omit: all folders), `from?`, `to?`, `subject?`, `text?`, `since?`, `before?` (YYYY-MM-DD), `unread?`, `flagged?`, `has_attachment?`, `limit?` (≤50), `cursor?` → `{messages:[summary], next_cursor?, stopped?}`, newest first |
| `get_message` | read | `id`, `mark_read?` → summary plus `reply_to`, `bcc`, `message_id`, `in_reply_to[]`, `references[]`, `text` (fenced, at most 200 KB), `text_cut?`, `from_html?`, `attachments:[{index, filename, content_type, size, inline}]` |
| `get_attachment` | read | `id`, `index` → `{filename, content_type, size, encoding}` and the content: text as text, anything else as an embedded resource (base64); at most 10 MB |
| `get_thread` | read | `id` → `{messages:[summary], stopped?}`, oldest first, at most 100 |
| `save_draft` | drafts | `mailbox?`, `draft_id?` (replaces it), `from?`, `to[]`, `cc[]`, `bcc[]`, `subject?`, `text?`, `html?`, `in_reply_to?`, `references[]` → `{id, warning?}` |
| `delete_draft` | drafts | `id` → `{ok}` |
| `set_flags` | organise | `ids[]` (≤1000), `read?`, `flagged?`, `answered?`, `add_keywords[]`, `remove_keywords[]` → `{done[], not_found[], flags?}` |
| `move_messages` | organise | `ids[]`, `mailbox?`, `folder` → `{done[], not_found[], new_ids?}` |
| `copy_messages` | organise | `ids[]`, `mailbox?`, `folder` → `{done[], not_found[], new_ids?}` |
| `delete_messages` | organise | `ids[]`, `permanent?`, `confirm?` (needed with permanent) → `{done[], not_found[]}`; without permanent to Trash |
| `create_folder` | organise | `mailbox?`, `folder` (`/` for levels) → `{ok}` |
| `rename_folder` | organise | `mailbox?`, `folder`, `new_name` → `{ok}` |
| `delete_folder` | organise | `mailbox?`, `folder`, `confirm` → `{ok}` |
| `send_message` | send | `mailbox?`, `from?`, `to[]`, `cc[]`, `bcc[]`, `subject?`, `text?`, `html?`, `attachments[]`, `draft_id?` → `sentOut` |
| `reply_message` | send | `id`, `reply_all?`, `text`, `html?`, `from?`, `cc[]`, `bcc[]`, `attachments[]` → `sentOut` |
| `forward_message` | send | `id`, `to[]`, `cc[]`, `bcc[]`, `text?`, `from?`, `attachments[]` → `sentOut` |

`summary` is `{id, mailbox, folder, from[], to[], cc[], subject, date,
received, snippet, unread, flagged, answered, draft, keywords[], size,
has_attachments}`; addresses are `{name?, email}`. An attachment input is
either `{filename, content_type?, data}` (base64) or `{message_id, index}`
(an attachment of an existing message in the same account).

`sentOut` is `{message_id, sent_copy_id?, warning?}` and, added by
OwnBridge, `pending` (true when the message waits for a person) and
`confirm_hint` (a sentence the program can show). A waiting message has no
`message_id` yet.

Before sending, the recipients are checked against the policy: with the
allowlist, a message with any other recipient is refused as a whole. The
cap of 100 recipients not on the allowlist per account in 24 hours applies
to every policy.

Not offered (they would need ManageSieve): `get_out_of_office`,
`set_out_of_office`.

## Calendar tools

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_calendars` | read | `mailbox?` → `{calendars:[{id, name, description, color, mailbox, read_only}]}` |
| `search_events` | read | `calendar?` (id; omit: all calendars of the space), `mailbox?`, `start`, `end` (RFC 3339 or YYYY-MM-DD, at most 366 days apart), `text?`, `limit?` (≤200) → `{events:[eventOut], stopped?}`; recurring events are expanded within the range |
| `get_event` | read | `id` → `eventOut` with the description |
| `create_event` | write | `calendar`, `title`, `start`, `end` or `all_day`, `location?`, `description?`, `time_zone?`, `attendees?`, `recurrence?` (RRULE) → `{id, etag}` |
| `update_event` | write | `id`, `etag` (from `get_event`), the changed fields → `{id, etag}` |
| `delete_event` | write | `id`, `confirm` → `{ok}` |

`eventOut` is `{id, calendar, title, start, end, all_day, time_zone,
location, description, organizer, attendees:[{email, name, status}],
recurrence, etag}`. Event ids look like
`<account>/<base64url calendar path>/<base64url object name>[#<recurrence-id>]`
and are opaque. Titles, descriptions and locations are fenced like mail
text.

Attendees are stored in the event only: OwnBridge sends **no
invitations**. `update_event` sends the `etag` as `If-Match`; if someone
changed the event in the meantime, the call fails and the program reads it
again.

## Contact tools

| Tool | Right | Input → Output |
|------|-------|----------------|
| `list_address_books` | read | `mailbox?` → `{address_books:[{id, name, description, mailbox, read_only}]}` |
| `search_contacts` | read | `text?` (name, email, phone, organisation), `address_book?`, `mailbox?`, `limit?` (≤200) → `{contacts:[contactOut]}` |
| `get_contact` | read | `id` → `contactOut` with the notes |
| `create_contact` | write | `address_book`, `name`, `emails[]`, `phones[]`, `organization?`, `title?`, `addresses[]?`, `birthday?`, `notes?` → `{id, etag}` |
| `update_contact` | write | `id`, `etag`, the changed fields → `{id, etag}` |
| `delete_contact` | write | `id`, `confirm` → `{ok}` |

Notes and other text written by others are fenced like mail text.

## Limits

| What | Limit |
|------|-------|
| ids per call | 1000 |
| results per page | 50 messages; 200 events or contacts |
| one search | reads at most 256 MB and runs at most 10 s, then answers with `next_cursor` (or `stopped`) |
| message text | 200 KB |
| attachment | 10 MB |
| request body | 32 MB |
| requests | 600 per access and 1200 per account in 5 minutes |
| at the same time | 4 tool calls per account |

Over a limit, the answer is `429` with `Retry-After`.
