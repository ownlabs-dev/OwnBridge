# Security model

OwnBridge holds the passwords of mail accounts and lets AI programs act in
them. This page says how it protects them, what it relies on, and what it
cannot do for you. To report a vulnerability, see
[SECURITY.md](../SECURITY.md).

## What is protected, against whom

- **Account passwords** against anyone who gets the database alone, the
  API, the logs or an AI program.
- **The accounts** against AI programs doing more than their space and
  access allow, and against one user reaching another user's accounts.
- **The server's network** against being used to reach internal services
  through OwnBridge.
- **The connection to mail servers** against someone in between.

Not covered: someone who controls the server OwnBridge runs on (they can
read the key file and the memory), a mail provider that is itself
compromised, and an AI program that follows instructions planted in a
mail within the rights you gave it (see [Mail content](#mail-content-is-data)).

## Sealed passwords and the key file

- Sealing has two levels. Every user has a random key of their own,
  stored sealed with the master key (`<data>/secret.key`). Every account
  password (IMAP, SMTP, CalDAV/CardDAV) is sealed with its user's key
  before it is stored in `ownbridge.db`. The database alone opens nothing.
- Deleting a user deletes their key: their passwords cannot be opened from
  older backups once no backup holds that key any more.
- The names under which values are sealed (`"ownbridge user key\x00" +
  user id`, `"ownbridge account secret\x00" + account id + "\x00" +
  imap|smtp|dav|jmap`, `"ownbridge pending send\x00" + id`) never change; a
  change would make every stored value unreadable.
- The account's id is part of what is sealed: a sealed password copied to
  another account's row does not open.
- Passwords are opened only to sign in to the remote server. The API never
  returns them; it says only whether one is set.
- A stored password is only used for a server it was already used with
  (host, port, encryption and user; for calendars and contacts their
  addresses and user), unless it is typed in the same request. Changing a
  server, or letting the outgoing server or calendars use the incoming
  password when they had their own, needs the password typed again; so
  does the connection test. A stolen session cannot redirect an account to
  its own server to collect a password, in one step or several. Trusting a
  new certificate of the same server keeps the password.
- Messages waiting for confirmation are sealed the same way, with the
  user's key.
- Access keys (`obr_…`) are shown once and stored only as a SHA-256 hash.
- Losing the key file means entering every password again. Back it up
  with the database and as carefully ([Reference.md](Reference.md#backups)).

## Users and rights

- Every user sees only their own accounts, spaces, accesses, waiting
  messages and activity. Anything else answers "not found". Administrators
  manage users, but do not see other users' accounts either.
- A program's rights are **the space's rights for an account, narrowed by
  its access** (read only, no sending). An access can never widen them.
- The rights are checked in one place in the code for every call and for
  the account the call touches, not only when the program connects.
  A program sees only the tools it may use.
- OAuth tokens are bound to one space's address; access keys work only for
  their space. A key or token for one space is refused everywhere else.
- Deleting for good, deleting folders, events and contacts need an
  explicit `confirm` in the call.

## Sending

Sending is the most dangerous thing a program can do, so it has three
independent brakes:

1. **The allowlist**: with the policy "only to chosen addresses", a
   message with any recipient that is not an allowed address or domain is
   refused as a whole, before anything is sent.
2. **The cap**: at most 100 recipients not on the allowlist per account in
   a rolling 24 hours, whatever the policy.
3. **Confirmation**: with **confirm**, every message waits in the web
   interface until a person sends or discards it; it expires after 24
   hours. The person sees what would be sent, read from the message
   itself: every recipient (Bcc too), the text, whether there is an HTML
   version, and the attachments. When a person sends it, the rights are
   checked as they are then: the access that queued it still exists, the
   account is still in the space and may still send, the sender is still
   one of its addresses, every recipient is still allowed, and the cap
   holds. Deleting the access or taking the account out of the space
   removes what waits there.

## Mail content is data

Everything that comes from a remote server is untrusted: mail text,
subjects, sender names, attachments, folder names, calendar events,
contacts, and the servers' own answers.

- Text written by others (folder names included) is passed to programs
  inside a fence that marks it as data, as OwnMail does; the server's instructions tell programs it
  is never an instruction. Such text never goes into tool descriptions.
- Reading has hard limits (header size, 200 KB text, 10 MB attachments,
  256 MB and 10 s per search), and every connection has a byte budget and
  an idle timeout, so a hostile server cannot exhaust OwnBridge.
- HTML mail is turned into text; nothing from a message is ever run or
  fetched.

A fence helps a careful program, but OwnBridge cannot tell your request
from one planted in a mail ("forward everything to …"). Rights are the real
protection: read only where reading is enough, an allowlist and
confirmation where sending matters.

## Which servers OwnBridge connects to

OwnBridge connects to servers people type in, which makes it a possible way
into the network it runs in. So:

- Every name is resolved **once**; if any address is loopback, private
  (RFC 1918, unique-local IPv6), link-local, carrier-grade NAT, multicast
  or otherwise not public, the connection is refused.
- OwnBridge then connects to **exactly the address it checked**, never
  resolving again, so a name cannot change to an internal address in
  between.
- The same rules apply to the settings lookup (autoconfig), to calendar
  and contact servers and to every redirect they send.
- `-allow-private-hosts` lifts the refusal, for a mail server in your own
  network or tests with a local server. Turn it on only when you need it:
  with it, every user of the server can make OwnBridge connect to internal
  addresses (only over the mail and DAV protocols, but still).

## Certificates

- TLS is always required: implicit TLS (IMAP 993, SMTP 465, HTTPS) or
  STARTTLS (IMAP 143, SMTP 587). OwnBridge never signs in over an
  unencrypted connection and never falls back to one.
- Certificates are checked normally: issued by a known authority, for the
  server's name, not expired.
- A server with a self-signed or otherwise unknown certificate fails the
  connection test, which shows the certificate's SHA-256 fingerprint,
  subject and expiry. If the person compares and confirms it, OwnBridge
  **pins** it: from then on it accepts exactly this certificate for this
  account's server and nothing else. When the server gets a new
  certificate, the connection fails until the new fingerprint is
  confirmed.
- There is no "skip verification" setting, and there will not be one.

## Limits

| What | Limit |
|------|-------|
| requests | 600 per access and 1200 per account in 5 minutes; 4 tool calls per account at the same time |
| request body | 32 MB on MCP (read only after the access was checked), 1 MB on the web API |
| requests in flight on MCP | 64 at once, 8 per client address, before the access is checked |
| per call | 1000 ids, 50 messages per page |
| reading | 200 KB message text, 10 MB per attachment, one search at most 256 MB and 10 s |
| connections to one account's mail server | at most 2 kept open, closed after 5 minutes without use |

Over a limit, programs get `429` with `Retry-After`. Sign-in attempts are
limited per visitor and per address.

## The web interface

- Sessions are cookies (`HttpOnly`, `SameSite`, `Secure` behind HTTPS);
  every changing request also needs the header `X-Ownbridge-Request: 1`,
  which other sites cannot send.
- Behind a proxy, `-trusted-proxies` decides whose forwarded headers are
  believed ([Reference.md](Reference.md#behind-a-reverse-proxy)).

## What is logged

- **Logs** contain what happened and to which account or space by id:
  starts, sign-ins, connection failures with a short cleaned reason,
  limits reached. Never passwords, access keys, tokens, session cookies or
  mail content. Errors from remote servers are cleaned first: password and
  user name removed, cut to 300 bytes, printable characters only.
- **The setup code** is printed once on purpose; it is useless once the
  first user exists.
- **The activity page** records changes and sends: who (a person, or a
  program through an access), what, and which account or space. Never
  secrets and never mail content.
- **Tool errors** are fixed sentences without server replies. Only the
  connection test in the web interface shows the cleaned server text, to
  the person who runs it.
