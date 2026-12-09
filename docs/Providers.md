# Providers

Server settings and notes for common mail providers. OwnBridge fills in
these settings by itself for the providers it knows
([Usage.md](Usage.md#adding-an-account)); this page is for checking them,
for entering them by hand, and for what each provider needs on its side.

Providers change their settings. Anything marked **unverified** comes from
the providers' public help pages or general knowledge and has not been
tried with OwnBridge yet; if you tried it, please say so in an issue or a
pull request ([CONTRIBUTING.md](../CONTRIBUTING.md)).

In all tables: user name is the full e-mail address unless the notes say
otherwise; "TLS" is implicit TLS, "STARTTLS" upgrades the connection
first. OwnBridge always needs one of the two. When a provider offers both
for SMTP, port 465 with TLS is the better choice.

## App passwords

Many providers refuse the normal password from mail programs, or refuse it
once two-factor sign-in is on, and want an **app password** instead: a
separate password made in the provider's settings for one program. Use one
for OwnBridge wherever the provider offers it, even when the normal
password would work: you can revoke it without changing your password, and
it does not open the provider's web settings.

## IONOS

| | Host | Port | Security |
|---|---|---|---|
| IMAP | `imap.ionos.de` | 993 | TLS |
| SMTP | `smtp.ionos.de` | 465 | TLS (587 STARTTLS also offered) |

- Outside Germany the hosts end in the country's domain, e.g.
  `imap.ionos.com`, `imap.ionos.co.uk` (**unverified** for each country).
- The normal mailbox password works; IONOS has no app passwords for mail
  (**unverified**).
- Calendars and contacts: the basic mail packages offer no CalDAV/CardDAV
  for third-party programs (**unverified**); leave them out.

## mailbox.org

| | Host / address | Port | Security |
|---|---|---|---|
| IMAP | `imap.mailbox.org` | 993 | TLS |
| SMTP | `smtp.mailbox.org` | 465 | TLS (587 STARTTLS also offered) |
| CalDAV | `https://dav.mailbox.org/caldav/` | | |
| CardDAV | `https://dav.mailbox.org/carddav/` | | |

- With two-factor sign-in on, use an app password for mail and for
  calendars and contacts (**unverified**: whether one app password covers
  both).
- The calendar and address book addresses are found from the base
  addresses above (**unverified**).

## Fastmail

| | Host / address | Port | Security |
|---|---|---|---|
| IMAP | `imap.fastmail.com` | 993 | TLS |
| SMTP | `smtp.fastmail.com` | 465 | TLS (587 STARTTLS also offered) |
| CalDAV | `https://caldav.fastmail.com/` | | |
| CardDAV | `https://carddav.fastmail.com/` | | |

- Fastmail requires an **app password** for programs other than its own;
  the normal password does not work. When you create it, give it access
  to mail, calendars and contacts as you need them.
- Fastmail saves sent mail itself only for its own apps; OwnBridge's
  automatic setting puts a copy into Sent (**unverified**).
- **JMAP** (modern mail access, [Usage.md](Usage.md#modern-mail-access-jmap)):
  OwnBridge fills in `https://api.fastmail.com/jmap/session` and uses it
  for the mail. Fastmail's JMAP takes only an **API token** (Settings →
  Privacy & Security → API tokens), not the app password. When you add
  the account, the connection step asks for this token and links to
  `https://app.fastmail.com/settings/security/tokens` (**unverified**
  address of that page); the account's page asks for the access token as
  well. OwnBridge sends it as a
  Bearer token for `api.fastmail.com` and for tokens starting with
  `fmu1-`. Give the token access to mail, and to the vacation response
  for the out-of-office reply (**unverified** against Fastmail itself; the
  JMAP part is tested against Stalwart and OwnMail).

## Posteo

| | Host / address | Port | Security |
|---|---|---|---|
| IMAP | `posteo.de` | 993 | TLS |
| SMTP | `posteo.de` | 465 | TLS (587 STARTTLS also offered) |
| CalDAV | `https://posteo.de:8443/` | | |
| CardDAV | `https://posteo.de:8443/` | | |

- User name: the Posteo address (also when you send from an alias).
- Posteo has no app passwords; the normal password is used
  (**unverified**: how two-factor sign-in affects mail programs).
- Calendars and contacts must be used at least once in Posteo's web
  interface before they are found (**unverified**).

## GMX

| | Host / address | Port | Security |
|---|---|---|---|
| IMAP | `imap.gmx.net` | 993 | TLS |
| SMTP | `mail.gmx.net` | 465 | TLS (587 STARTTLS also offered) |
| CalDAV | `https://caldav.gmx.net/` (**unverified**) | | |
| CardDAV | `https://carddav.gmx.net/` (**unverified**) | | |

- Access from mail programs (IMAP/SMTP) must first be allowed in GMX's
  settings (POP3/IMAP access); until then the connection test reports a
  wrong password.
- With two-factor sign-in on, an app password is needed (**unverified**).
- Free accounts may be limited in sending to many recipients
  (**unverified**).

## WEB.DE

| | Host / address | Port | Security |
|---|---|---|---|
| IMAP | `imap.web.de` | 993 | TLS |
| SMTP | `smtp.web.de` | 587 | STARTTLS (465 TLS **unverified**) |
| CalDAV | `https://caldav.web.de/` (**unverified**) | | |
| CardDAV | `https://carddav.web.de/` (**unverified**) | | |

- Same company and rules as GMX: allow access from mail programs in the
  settings first; app password with two-factor sign-in (**unverified**).

## Strato

| | Host | Port | Security |
|---|---|---|---|
| IMAP | `imap.strato.de` | 993 | TLS |
| SMTP | `smtp.strato.de` | 465 | TLS (587 STARTTLS also offered) |

- The normal mailbox password works (**unverified**).
- Calendars and contacts: no CalDAV/CardDAV settings known for Strato's
  mail packages (**unverified**); leave them out.

## Your own server (Dovecot, Postfix, OwnMail, …)

| | Typical setting |
|---|---|
| IMAP | your mail server's name, 993 TLS (or 143 STARTTLS) |
| SMTP | the same name, 465 TLS or 587 STARTTLS (submission, with sign-in) |
| CalDAV/CardDAV | wherever your calendar server runs (Radicale, Baïkal, Nextcloud, SOGo, …); OwnMail serves them at `https://<mail server name>/dav/` |

- **Settings lookup:** OwnBridge finds the settings when the domain has
  SRV records (`_imaps._tcp`, `_submissions._tcp`, `_submission._tcp`,
  `_caldavs._tcp`, `_carddavs._tcp`; RFC 6186 and RFC 6764) or serves
  `https://autoconfig.<domain>/mail/config-v1.1.xml`. It never asks
  anyone else.
- **Self-signed certificate:** the connection test shows its fingerprint.
  Compare it with the server's
  (`openssl x509 -in cert.pem -noout -fingerprint -sha256`) and confirm it
  ([Security.md](Security.md#certificates)).
- **Server in your own network** (a private address such as
  `192.168.1.10`): OwnBridge refuses it unless it runs with
  `-allow-private-hosts` ([Reference.md](Reference.md#flags-of-ownbridge-serve)).
- **Dovecot** user names are often the full address, sometimes only the
  local part, depending on its configuration.
- **JMAP**: when your domain answers at `https://<domain>/.well-known/jmap`,
  OwnBridge finds it and uses it for the mail
  ([Usage.md](Usage.md#modern-mail-access-jmap)); otherwise enter the
  session address under *Modern mail access*. **Stalwart** serves it at
  `https://<server name>/jmap/session` (also through
  `/.well-known/jmap`) and signs in with the account's address and
  password; out-of-office reply and storage come along. **OwnMail** serves
  JMAP at its web address (`https://<mail server name>/jmap/session`); a
  folder cannot be moved to another level there yet. Both are tested with
  OwnBridge (`scripts/e2e.sh`, [CONTRIBUTING.md](../CONTRIBUTING.md)).
- **OwnMail**: an app password of the mailbox works for IMAP, SMTP and
  DAV. If you run OwnMail, its own MCP endpoint (`/mcp`) may be all you
  need; OwnBridge is for bringing several accounts together or accounts
  elsewhere.

## Not supported in this version

- **Gmail, Google Workspace**: only with an app password (needs two-step
  verification on the Google account; Workspace administrators may turn
  app passwords off). Google calendars and contacts over CalDAV/CardDAV
  need Google's own sign-in, which OwnBridge does not offer.
- **Outlook.com, Microsoft 365**: Microsoft has turned off sign-in with a
  password for IMAP and SMTP in most cases; OwnBridge has no Microsoft
  sign-in yet.
- **iCloud**: IMAP `imap.mail.me.com` 993 and SMTP `smtp.mail.me.com` 587
  with an app-specific password should work (**unverified**); calendars at
  `https://caldav.icloud.com/` (**unverified**).
