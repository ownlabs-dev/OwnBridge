# Architecture

OwnBridge is a self-hosted program in Go that lets AI programs work with
**existing** mail, calendar and contact accounts through the Model Context
Protocol (MCP). A person signs in, adds connections to mail servers they
already use (IONOS, mailbox.org, Fastmail, their own server …) and groups
them into **spaces**. Every space has its own MCP address; AI programs
connect to a space and work with its accounts through OwnBridge.

- Mail over IMAP (reading, organising, drafts) and SMTP submission
  (sending), or over JMAP; each account has a mail driver (`internal/mail`).
- The out-of-office reply over ManageSieve (or JMAP), quota and shared
  mailboxes where the account's servers offer them (capabilities).
- Calendars over CalDAV, contacts over CardDAV (optional per account).
- Only standard protocols with a password or app password in this version:
  no Gmail/Microsoft OAuth, no WebDAV files.

The mail tools have the same names, inputs and outputs as OwnMail's
mailbox MCP (`/mcp` of an OwnMail server), so agents and prompts keep
working when someone moves to OwnMail.

## One process

`ownbridge serve` is one process with one HTTP listener:

| Path | What |
|---|---|
| `/` | the web interface (React, embedded with build tag `webui`) |
| `/api/…` | the web interface's JSON API (session cookie + `X-Ownbridge-Request: 1` on changes) |
| `/api/auth/…` | sign-in (sesam) |
| `/mcp`, `/mcp/{slug}`, `/mcp/a/{slug}` | MCP endpoints (Streamable HTTP, stateless, JSON responses) |
| `/oauth/…`, `/.well-known/…` | OAuth 2.1 for MCP programs (sesam `oauthserver`) |

Data lives in the data directory (`-data`, `OWNBRIDGE_DATA`):

| Path | What |
|---|---|
| `<data>/ownbridge.db` | SQLite (ablage + sesam tables) |
| `<data>/secret.key` | panzerschrank key that seals every account password and pending message. Losing it means entering every password again. |

## Packages

```
cmd/ownbridge/          serve, version, admin reset-password; flags with OWNBRIDGE_* env (flags.go)
internal/control/       the single place where operations and permission checks live (Actor)
internal/store/         ablage repositories (repos.go); no joins, batch-load related rows
internal/secrets/       panzerschrank box and the frozen purpose strings
internal/netguard/      which addresses OwnBridge may connect to; dialer; byte-budget connection
internal/remote/        shared types for remote endpoints (Endpoint, Creds, TLS pinning, sanitising errors)
internal/remote/imap/   IMAP connections: connect, pool per account, capabilities, folder roles, connection test
internal/remote/smtp/   SMTP submission: implicit TLS (465) or STARTTLS (587), never plaintext; connection test
internal/remote/dav/    CalDAV/CardDAV clients (emersion/go-webdav) with netguard transport and size limits; discovery
internal/autodetect/    settings for an address: built-in provider list, DNS SRV (RFC 6186), autoconfig.<domain>
internal/msgtext/       reading messages: header with a size cap, text parts, HTML to text (from OwnMail)
internal/compose/       building drafts, replies and forwards (from OwnMail's client/compose.go)
internal/mail/          the mail Backend interface, Capabilities and shared types (OwnMail's mail/client counterpart, no MCP)
internal/mail/imapdriver/ the IMAP/SMTP driver (mail.Driver); message ids are mailid ids
internal/mail/jmapdriver/ the JMAP driver (mail.Driver) on internal/remote/jmap; message ids <address>/j/<email id>
internal/calendar/      calendar operations over CalDAV
internal/contacts/      contact operations over CardDAV
internal/bridge/        wires remote, autodetect, mail, calendar and contacts to control (Remote, Sender, Accounts)
internal/mcpd/          the MCP endpoints: authentication, spaces, rights, limits, tools
internal/oauth/         OAuth for MCP programs (sesam oauthserver), consent with narrowing
internal/api/           the web interface's HTTP API, one file per area
internal/webui/         serves the embedded web interface (build tag webui; dist/ built from web/)
web/                    React + Vite + ui-sdk (see web/AGENTS.md)
```

Code taken over from OwnMail carries a comment `// From ownmail <path> (<commit>), adapted: …`.

## Vocabulary

- **User**: a person who signs in. The first one becomes admin with the
  setup code from the log and invites others. Every user sees only their own
  accounts, spaces and accesses; admins additionally manage users. Nothing is
  shared between users.
- **Account** (Konto): one connection to an existing mail account: IMAP +
  SMTP, optionally JMAP, a ManageSieve server for the out-of-office reply,
  CalDAV and CardDAV, with sealed passwords. Has a primary address and
  further sender addresses (identities), a **protocol** (`imap` or `jmap`:
  which mail driver the tools use) and **capabilities** (what the last
  connection test found: `out_of_office`, `quota`, `shared`,
  `sender_identities`, `cross_folder_sort`).
- **Space** (Bereich): a set of accounts with its own MCP address and the
  rights per account. Three kinds:
  - `all`: "All accounts", one per user, created with the user. Slugs are
    unique on the server: the first user's is `all`, later users get
    `all-<local part of their email>` (a number appended when taken); the
    slug can be changed. Every new account is offered to it (pre-selected,
    read only) when it is added.
  - `custom`: chosen by the user (`/mcp/{slug}`, slug from the name, unique on the server).
  - `account`: exactly one account, created and deleted with the account,
    shown on the account's page, not in the list of spaces (`/mcp/a/{slug}`).
- **Access** (Zugang): a key to one space: an access token (`obr_…`, shown
  once, stored as SHA-256) or an OAuth connection of a program. An access can
  only narrow what the space allows (e.g. "read only"), never widen it.

## Rights

Per account in a space (`space_accounts` row):

| Right | Mail tools |
|---|---|
| `read` (always) | list_mailboxes, list_folders, search_messages, get_message, get_attachment, get_thread |
| `drafts` | save_draft, delete_draft |
| `organise` | set_flags, move_messages, copy_messages, delete_messages, create_folder, rename_folder, delete_folder |
| `send` | send_message, reply_message, forward_message |
| `read` + capability `out_of_office` | get_out_of_office |
| `organise` + capability `out_of_office` | set_out_of_office (turning it on also needs `send` with policy `anyone` and no `confirm`) |

Sending has a **send policy**: `allowlist` (only to addresses/domains in
`allowed_recipients`, the counterpart of OwnMail's "send-inside") or
`anyone` (OwnMail's "send-outside"). Independently, **confirm** puts every
message into a queue in the web interface where a person sends or discards
it (expires after 24 hours). Recipients not on the allowlist count against a
cap of 100 per account in a rolling 24 hours (as OwnMail). A queued message
counts when it is queued; discarding it (or its removal with its access or
when its account leaves the space) gives the count back, and when it
expires the count leaves the 24-hour window with it. Sending it from the
queue checks the space's rights as they are then: the access that queued
it, the space and the account's place in it must still exist (else the
message is removed), and the access must still be allowed to send from the
account, the sender must still be one of its addresses and every recipient
must still pass the policy; recipients newly outside the allowlist count
against the cap. A refused message keeps waiting. Deleting an access, or
taking an account out of a space, removes the messages they queued there.

Calendar: `none`, `read`, `write`. Contacts: `none`, `read`, `write`.

The rights a program has are `space rights ∩ access narrowing`. A program
sees only the tools it may use in at least one account of the space; every
call checks the rights for the account it touches. In `list_mailboxes`
rights are named like OwnMail: `read`, `write` (drafts or organise),
plus `send-inside` / `send-outside` for the policy.

Rights are checked only in `internal/control` (`control.Access` and its
methods); `internal/mcpd` and `internal/api` only translate.

## MCP endpoints and spaces

- `/mcp/{slug}`, `/mcp/a/{slug}`: the space's endpoint. OAuth tokens are
  bound to this address (RFC 8707 resource); a token for another space is
  refused. Access tokens (`obr_…`) work only at their space's address.
- `/mcp`: accepts an access token and works in its space (for programs set
  up by hand with a fixed header). OAuth discovery points at the space
  addresses, not here.
- Protected-resource metadata per address (RFC 9728 path insertion):
  `/.well-known/oauth-protected-resource/mcp/{slug}`.
- The server instructions name the space and its accounts.
- `mailbox` (input) is an account's primary address; omitted means the
  space's default account (`own: true` in `list_mailboxes`).
- Message ids start with `<account address>/` (mcpd finds the account of
  an id by that prefix); the rest belongs to the account's mail driver.
  IMAP: `<account address>/<base64url folder name>/<uidvalidity>/<uid>`
  (`internal/mail/mailid`); JMAP: `<account address>/j/<email id>`. Opaque
  to programs. A renamed folder or a new UIDVALIDITY makes old IMAP ids
  answer "not found" instead of naming another message.
- Moving or copying between two accounts is not supported in this version.
- `get_out_of_office` / `set_out_of_office` are offered when at least one
  account of the space has the capability `out_of_office`; an account
  without it answers with a sentence saying so.

### Mail drivers

Every mail tool works through `mail.Backend`, one account behind its
driver: `bridge.Accounts.Mail` reads the account's settings, builds a
`mail.Account` and asks `Accounts.Drivers[protocol]` (`mail.Driver`) for
its Backend; a protocol without a driver gets `mail.Unsupported` (every
call answers `ErrNotSupported`). The optional parts (out-of-office reply,
quota, shared mailboxes) answer `mail.ErrNotSupported` unless the
Backend's `Capabilities()` has them, which is at most what the stored
capabilities say. The IMAP driver takes the out-of-office reply from a
`mail.Vacation` (ManageSieve, `bridge.Accounts.Vacation`), quota and
shared mailboxes from the IMAP server (QUOTA; NAMESPACE and ACL).

The connection test (`bridge.Remote`) finds the capabilities: for IMAP
accounts quota (`QUOTA`) and shared mailboxes (`ACL` and `NAMESPACE`) from
the IMAP server and the out-of-office reply from ManageSieve with the
`vacation` extension (`Remote.Sieve`); for JMAP accounts the out-of-office
reply and quota from the JMAP session (`Remote.JMAP`). Shared mailboxes are
not offered for JMAP accounts yet: the session's further accounts cannot be
reached through the account's folders. Settings lookup reports a JMAP server
found at `/.well-known/jmap` (`Remote.DiscoverJMAP`).

### Mail tools (OwnMail compatible)

See OwnMail `internal/mail/mcpd/tools.go` and `send.go` for the exact
schemas; OwnBridge keeps names, JSON field names and meanings
(`docs/MCP.md` lists every field). Differences:

- `sentOut` gains `pending` (bool) and `confirm_hint` (string) when the
  message waits for a person; `message_id` is then empty.
- The result of `set_flags`, `move_messages`, `copy_messages` and
  `delete_messages` gains `warning` (string).
- `list_mailboxes`: `rights` are `read`, `write`, `send-inside` /
  `send-outside` (no `manage`, `send-as`, `send-on-behalf`); `own` is the
  space's default account; `shared` is false for the accounts and `send_on_behalf`
  empty; `send_as` is the account's address and its identities.
- Out-of-office tools only for accounts with the capability; turning the
  reply on needs `send` with policy `anyone` and no `confirm` (OwnMail: the
  right to send outside); no moving or copying between accounts.
- `list_mailboxes` gains `quota` (`{used_bytes, limit_bytes?,
  used_messages?, limit_messages?}`) where the server tells it, and lists
  the shared mailboxes an account's server offers after the account
  (`shared: true` for public ones, `rights` at most the account's, empty
  `send_as`); its answer is fenced as data.
- After sending, the copy in Sent follows the account's `SentCopy`:
  `auto` skips it for submission servers known to keep one themselves
  (`internal/mail` `savesSent`: Gmail's and Microsoft's), `on`/`off`
  decide. Without `organise` a sent draft is kept and the original is not
  flagged (each with a `warning`).

### Calendar tools

| Tool | Right | Input → Output |
|---|---|---|
| `list_calendars` | read | `mailbox?` (omit: every account of the space) → `{calendars:[{id,name,description,color,mailbox,read_only}]}` |
| `search_events` | read | `calendar?` (id; omit: all of the space's calendars, or of `mailbox`), `mailbox?`, `start`, `end` (RFC 3339 or YYYY-MM-DD; a day as `end` includes that day; at most 366 days), `text?`, `limit?` (≤200, default 50) → `{events:[eventOut], stopped?}`; recurring events expanded within the range; `stopped` when more than `limit` |
| `get_event` | read | `id` → `eventOut` with description |
| `create_event` | write | `calendar`, `title`, `start`, `end` (all-day: the last day, included; omitted = one day), `all_day?`, `location?`, `description?`, `time_zone?` (omitted = UTC), `attendees?:[{email,name}]` (stored only; no invitations are sent), `recurrence?` (RRULE) → `{id, etag}` |
| `update_event` | write | `id` (the series), `etag` (from get_event; If-Match), changed fields (`start` and `end` together; `attendees` replace; `recurrence: ""` removes) → `{id, etag}` |
| `delete_event` | write | `id`, `confirm` → `{ok}` (a series as a whole) |

`eventOut`: `id` (`<account>/<b64url calendar path>/<b64url object name>[#<recurrence-id>]`),
`calendar`, `title`, `start`, `end` (RFC 3339; for all-day events days,
`end` the last day included), `all_day`, `time_zone`, `location`,
`description` (fenced, get_event only), `organizer`,
`attendees[{email,name,status}]`, `recurrence`, `etag`. Text written by others (titles, descriptions,
locations) is fenced like mail content.

### Contact tools

| Tool | Right | Input → Output |
|---|---|---|
| `list_address_books` | read | `mailbox?` (omit: every account of the space) → `{address_books:[{id,name,description,mailbox,read_only}]}` |
| `search_contacts` | read | `text?` (name, email, phone, organisation), `address_book?` (omit: all of the space, or of `mailbox`), `mailbox?`, `limit?` (≤200, default 50) → `{contacts:[contactOut], stopped?}` |
| `get_contact` | read | `id` → `contactOut` with notes |
| `create_contact` | write | `address_book`, `name`, `emails[]?`, `phones[]?`, `organization?`, `title?`, `addresses[]?`, `birthday?`, `notes?` → `{id, etag}` |
| `update_contact` | write | `id`, `etag`, changed fields (lists replace) → `{id, etag}` |
| `delete_contact` | write | `id`, `confirm` → `{ok}` |

`contactOut`: `id`, `address_book`, `name`, `emails[{email,type}]`,
`phones[{number,type}]`, `organization`, `title`,
`addresses[{street,city,region,postal_code,country,type}]`, `birthday`
(`YYYY-MM-DD` or `--MM-DD`), `notes` (fenced, get_contact only), `etag`.
Inputs use the same objects.

## Data model (`internal/store/repos.go`)

ablage rows; times are whole seconds; `*T` is optional.

```
userRow            ID, Email(unique), AuthUserID(*string ref auth_users unique), Admin bool, Language, CreatedAt,
                   SealedKey (the user's data key, sealed with the master key),
                   MaxAccounts, MaxSpaces, MaxAccesses int (0 = no limit; set by admins)
accountRow         ID, UserID(ref users cascade index), Name, Address, DisplayName,
                   IMAPHost, IMAPPort, IMAPTLS ("tls"|"starttls"), IMAPUser, IMAPPin (sha256 hex of leaf cert DER, "" = normal verification),
                   SMTPHost, SMTPPort, SMTPTLS, SMTPUser, SMTPPin,
                   DAVCalendarURL, DAVContactsURL, DAVUser, DAVPin,
                   SecretIMAP, SecretSMTP, SecretDAV (sealed; SMTP/DAV "" = same as IMAP),
                   SentCopy ("auto"|"on"|"off"), SentFolder, DraftsFolder, TrashFolder (overrides, "" = detect),
                   CreatedAt, CheckedAt(*), CheckCode (last test result code, "" = fine),
                   Protocol ("imap"|"jmap"; "" in older rows = "imap"),
                   JMAPURL (session address, "" = none), JMAPPin, SecretJMAP (sealed; "" = same as IMAP; signs in as IMAPUser),
                   JMAPToken bool (the JMAP server takes only an access token made at the provider; for the web interface),
                   SieveHost, SievePort, SievePin (ManageSieve; "" and 0 = IMAP host, port 4190; IMAPUser and the IMAP password),
                   Capabilities (names from the last test, space separated: out_of_office quota shared sender_identities cross_folder_sort)
identityRow        ID, AccountID(ref accounts cascade index), Address, DisplayName
spaceRow           ID, UserID(ref users cascade index), Name, Slug(unique), Kind ("all"|"custom"|"account"),
                   AccountID(*string ref accounts cascade unique; only for kind account), DefaultAccountID(*string ref accounts setnull), CreatedAt
spaceAccountRow    ID, SpaceID(ref spaces cascade index), AccountID(ref accounts cascade index),
                   Drafts, Organise, Send bool, SendPolicy ("allowlist"|"anyone"), Confirm bool,
                   Calendar, Contacts ("none"|"read"|"write")
allowedRecipientRow ID, SpaceAccountID(ref space_accounts cascade index), Pattern ("ann@x.de" or "@x.de", lowercased)
accessRow          ID, UserID(ref users cascade index), SpaceID(ref spaces cascade index), Name, Kind ("token"|"oauth"),
                   TokenHash(unique when token; "" for oauth), OAuthClientID, OAuthGrantID,
                   ReadOnly bool, NoSend bool (narrowing), CreatedAt, LastUsedAt(*), ExpiresAt(*)
pendingSendRow     ID, UserID, SpaceID, AccountID, AccessID(index), CreatedAt, ExpiresAt,
                   Sealed (envelope + message, sealed), Summary (sealed JSON read from the message: from, to/cc/bcc,
                   subject, text up to 20 KB, has_html, attachments; "v": 2), Marks (send marks counted at CreatedAt)
sendMarkRow        ID, AccountID(index), At  (recipients not on the allowlist, rolling 24 h)
activityRow        ID, Seq(unique), At, UserID, Actor, Action, Target, Detail  (never secrets, never mail content)
settingRow         ID, Value
```

## Secrets

- Envelope encryption. The **master key** comes from a replaceable key
  source (`secrets.KeySource`; default `<data>/secret.key`, panzerschrank;
  the source is an interface so the key can live somewhere other than a file). Every user has a random **data
  key**, sealed with the master key; the user's secrets are sealed with the
  data key. Deleting a user deletes the key, so their passwords cannot be
  opened from old backups once it is gone. Opened data keys are cached in
  memory for a few minutes, never logged.
- Purposes (frozen once released):
  - master key: `"ownbridge user key\x00" + userID`
  - user key: `"ownbridge account secret\x00" + accountID + "\x00" + ("imap"|"smtp"|"dav"|"jmap")`
  - user key: `"ownbridge pending send\x00" + pendingID`
- Binding the account id into the purpose means a sealed value copied to
  another row does not open.
- Passwords are opened only to sign in to the remote server and are never
  returned by the API (it says whether one is set).
- A stored password (IMAP's, or SMTP's or DAV's own) is only used for a
  server it was already used with, or typed in the same request. A server
  is host, port, TLS mode and user (DAV: calendar address, contacts
  address and user; JMAP: session address and user; ManageSieve: host,
  port and user, by default the IMAP host and port 4190); changing any of
  them needs that password again (`password_for_new_server`), a new pin of
  an unchanged server does not. ManageSieve always uses the IMAP password,
  so moving it needs the IMAP password typed again. Switching SMTP, DAV or
  JMAP to "the same as IMAP" needs the IMAP password typed again
  (`imap_password_again`) unless that kind already used it with an
  unchanged server. The connection test with a stored account follows the
  same rule. So a stolen session cannot point an account at its own
  server, in one request or several, to collect a password.
- Errors from remote servers go through `remote.Clean` (removes password and
  user name, cuts to 300 bytes, printable only); MCP tools return fixed
  sentences; only the connection test in the web interface shows the cleaned
  server text.

## Remote connections

- `netguard.Policy{AllowPrivate}`: resolve once, refuse non-public
  addresses unless `-allow-private-hosts`, dial exactly the checked address.
- TLS is required (implicit TLS or STARTTLS). Certificates are verified
  normally; for self-signed ones the connection test shows the SHA-256
  fingerprint and the person confirms it, which pins it (`*Pin` fields).
  There is never a "skip verification".
- Every connection has a byte budget and idle timeout
  (`netguard.LimitConn`, from OwnMail's `transfer.limitConn`).
- IMAP connections are pooled per account (at most 2, closed after 5
  minutes idle), only in memory. Settings are read from control for every
  call; when an account is changed or deleted (also with its user),
  `control.Service.OnAccountChanged` tells `internal/bridge`, which drops
  the account's pooled connections and cached DAV homes, so the next call
  uses the new settings.

## Limits (as OwnMail where it applies)

1000 ids per call; 50 results per page; one search reads at most 256 MB and
runs at most 10 s, then returns `next_cursor`; 200 KB message text; 10 MB
attachment; 32 MB request body on MCP (read only after the token was
checked), 1 MB on the API; no JSON-RPC batches; 64 MCP requests in flight
at once, 8 per client address (counted before authentication); 600 requests
per access and 1200 per account in 5 minutes, 4 concurrent tool calls per
account (`429` with `Retry-After`).

## Web API (`internal/api`)

JSON; times are RFC 3339 text. Errors are
`{"error": "<English text>", "code": "<stable code>", "params": {…}}`: the
web words every code in the person's language with the params (`{name}` in
the English text) and keeps the English text for a code it does not know.
A `field` param is the input's JSON name (`name`, `display_name`, `imap`,
`smtp`, `dav`, `calendar_url`, …), never English words. A test in
`internal/control` (`TestServerTexts`) writes every code with its English
text to `web/src/shared/servertexts/api.json`, the connection test's codes
(`internal/remote`'s `Code*`) to `checks.json` and the activity log's
actions to `actions.json`; the web's tests check its catalogs cover exactly
those. Changing requests need the session cookie and
`X-Ownbridge-Request: 1`. A `PATCH` lays the fields given over what is
stored; a list given (`identities`, `accounts`) replaces the whole list.
Not signed in: `401`; someone else's thing: `404`.

```
GET    /api/setup                         {needed: bool}
POST   /api/setup                         {code, email, password} → 201 user, and the session cookie
POST   /api/auth/signin                   {email, password} → user, and the session cookie ; POST /api/auth/signout → 204
GET    /api/me                            {id, email, admin, language} ; PATCH {language} → the same
POST   /api/me/password                   {current, new} → 204 (other sessions end)
       Passwords of people: 10 to 200 characters (control and web check the same).

GET    /api/users  (admin)                [user] ; POST {email, password, admin} → 201 user ; DELETE /api/users/{id} → 204
       user = {id, email, admin, language, created_at, max_accounts, max_spaces, max_accesses}
PATCH  /api/users/{id} (admin)           {admin?, max_accounts?, max_spaces?, max_accesses?} → user
                                          (limits on a shared installation, 0 = no limit; not one's own role)
GET    /healthz                           200 "ok" when the database answers (no sign-in)

POST   /api/autodetect                    {address} → {imap:{host,port,tls}, smtp:{…}, caldav_url, carddav_url, jmap_url, jmap_token, jmap_token_url, source}
                                          (jmap_url "" when the domain announces no JMAP server; jmap_token: it takes
                                          only an API token made at the provider, jmap_token_url the page for it or "")
                                          (404 settings_not_found when nothing is found)
POST   /api/accounts/test                 {account fields + passwords}, or {id, changed fields…} to test a stored
                                          account with its stored passwords (laid over it like PATCH) →
                                          {imap: testResult, smtp: testResult, caldav?: testResult, carddav?: testResult,
                                           jmap?: testResult, sieve?: testResult, capabilities}
       testResult = {ok, code ("" when ok), detail, cert:{fingerprint, trusted, subject, not_after}?, folders?:n}
       capabilities = {out_of_office, quota, shared, sender_identities, cross_folder_sort} (bools)
       With id, and only when the tested settings are the stored ones (servers, users, pins and passwords), the
       first failed code is kept as the account's check_code ("" = fine) with checked_at, and the capabilities
       with the account; a test of changed, unsaved settings only answers. The out-of-office server (sieve) is optional and never the failed code;
       jmap is when the account's protocol is jmap.
GET    /api/accounts                      [account]
       account = {id, name, address, display_name, protocol, imap:{host,port,tls,user,pinned,pin}, smtp:{…},
                  dav:{calendar_url, contacts_url, user, pinned, pin}, jmap:{url, pinned, pin, token},
                  sieve:{host, port, pinned, pin}, has:{imap,smtp,dav,jmap}, sent_copy,
                  sent_folder, drafts_folder, trash_folder, identities:[{address,display_name}], created_at,
                  checked_at, check_code, capabilities, space_id, space_slug, space_url}   (space_* = the account's own space)
POST   /api/accounts                      {… fields (protocol?, jmap?:{url, token?}, sieve?:{host, port}), passwords: {imap, smtp?, dav?, jmap?},
                                           pins: {imap, smtp, dav, jmap, sieve}, spaces: [space ids to add it to]} → 201 account
GET    /api/accounts/{id} ; PATCH /api/accounts/{id} (passwords optional) ; DELETE /api/accounts/{id} → 204
       PATCH (and a test with id) drops a kept pin of a server whose host (or URL host) changed; a pin given
       with the change is kept. A changed server (protocol, host, port, TLS, user, address) clears the stored
       capabilities until the next test.

GET    /api/spaces                        [space] of kind all and custom (an account's own space: GET /api/spaces/{space_id})
       space = {id, name, slug, kind, url, default_account_id ("" without accounts), account_id? (kind account),
                accounts:[spaceAccount], accesses: n, created_at}
       spaceAccount = {account_id, address, drafts, organise, send, send_policy, confirm, allowed_recipients:[…], calendar, contacts}
POST   /api/spaces                        {name, slug?, default_account_id?, accounts:[spaceAccount]} → 201 space
GET/PATCH/DELETE /api/spaces/{id}         (kind all/account: no delete; account space: accounts fixed, rights change)

GET    /api/spaces/{id}/accesses          [{id, space_id, name, kind, read_only, no_send, created_at, last_used_at,
                                            expires_at, expired, client_name?}]
POST   /api/spaces/{id}/accesses          {name, read_only, no_send, expires_in_days?} → 201 {access, token} (token only here)
DELETE /api/accesses/{id} → 204

GET    /api/pending                       [{id, space_id, space, account_id, account, from, to[], cc[], bcc[], subject,
                                            text, text_cut, has_html, attachments[], unreadable?, created_at, expires_at}]
                                            (space: its name; account: its address; from and each recipient {name, email},
                                            every envelope recipient once in to, cc or bcc; text up to 20 KB, text_cut when
                                            there is more; attachments [{name, size}], a forwarded message among them; all
                                            read from the message as it would be sent)
POST   /api/pending/{id}/send ; POST /api/pending/{id}/discard → 204

GET    /api/activity?limit=               [{id, at, actor, action, target, detail}] newest first (limit ≤ 500, default 100)
       action: setup, session.create, user.create|update|delete|password|password-reset, account.create|update|delete,
               space.create|update|delete, access.create|delete, pending.queue|send|discard

GET    /api/oauth/requests/{id}           consent: {client_name, client_uri, space:{name, accounts}, redirect_host}
POST   /api/oauth/requests/{id}           {approve: bool, read_only, no_send} → {redirect}
```

## Testing

- Unit tests per package; IMAP against go-imap's `imapmemserver`, SMTP
  against a go-smtp server, DAV against go-webdav's server in `httptest`.
- Fuzz tests for ids, cursors, MIME, iCalendar, vCard and DAV XML.
- Secret tests: a known password never appears in logs, API answers, tool
  errors or activity.
- End to end (`scripts/e2e.sh`): a local OwnMail as the remote server,
  OwnBridge with `-allow-private-hosts` and a pinned certificate, a real MCP
  client (go-sdk) through OAuth and an access token.
