// The shapes of OwnBridge's web API (docs/Architecture.md, "Web API"). Times come as RFC 3339 text or as whole
// seconds since 1970; the format helpers (src/shared/format) take both.
export type Time = string | number

export type Security = 'tls' | 'starttls'

export type Server = { host: string; port: number; tls: Security }

export type AccountServer = Server & { user: string; pinned: boolean }

export type Identity = { address: string; display_name: string }

export type SentCopy = 'auto' | 'on' | 'off'

export type Account = {
  id: string
  name: string
  address: string
  display_name: string
  imap: AccountServer
  smtp: AccountServer
  dav: { calendar_url: string; contacts_url: string; user: string; pinned: boolean }
  // Which passwords are stored (SMTP and DAV fall back to the incoming mail server's).
  has: { imap: boolean; smtp: boolean; dav: boolean }
  sent_copy: SentCopy
  identities: Identity[]
  checked_at: Time | null
  // The result of the last connection test: "" when it worked.
  check_code: string
  // The slug of the account's own space (kind "account").
  space_slug: string
}

export type Passwords = { imap?: string; smtp?: string; dav?: string }

// SHA-256 fingerprints of certificates the person trusts ("" = normal verification).
export type Pins = { imap: string; smtp: string; dav: string }

// What the account forms send: POST /api/accounts, PATCH /api/accounts/{id} and POST /api/accounts/test.
export type AccountInput = {
  name: string
  address: string
  display_name: string
  imap: { host: string; port: number; tls: Security; user: string }
  smtp: { host: string; port: number; tls: Security; user: string }
  dav: { calendar_url: string; contacts_url: string; user: string }
  // Only the certificates trusted (or trusted anew) in this form; the others stay as they are.
  pins: Partial<Pins>
  passwords: Passwords
  sent_copy?: SentCopy
  identities?: Identity[]
}

export type Detected = {
  imap: Server
  smtp: Server
  caldav_url: string
  carddav_url: string
  // Where the settings came from (a built-in provider, DNS, the provider's autoconfig); "" when none were found.
  source: string
}

export type Certificate = { fingerprint: string; trusted: boolean; subject: string; not_after: Time }

export type TestResult = {
  ok: boolean
  code: string
  // The cleaned text of the remote server, if any.
  detail: string
  cert?: Certificate
  folders?: number
}

export type TestPart = 'imap' | 'smtp' | 'caldav' | 'carddav'

export type TestResults = { imap: TestResult; smtp: TestResult; caldav?: TestResult; carddav?: TestResult }

export type SendPolicy = 'allowlist' | 'anyone'

export type Level = 'none' | 'read' | 'write'

// The rights of one account in a space. Reading is always allowed.
export type SpaceAccount = {
  account_id: string
  address: string
  drafts: boolean
  organise: boolean
  send: boolean
  send_policy: SendPolicy
  confirm: boolean
  allowed_recipients: string[]
  calendar: Level
  contacts: Level
}

export type SpaceKind = 'all' | 'custom' | 'account'

export type Space = {
  id: string
  name: string
  slug: string
  kind: SpaceKind
  url: string
  default_account_id: string | null
  accounts: SpaceAccount[]
  // How many connected programs and access keys use the space.
  accesses: number
}

export type SpaceInput = {
  name?: string
  slug?: string
  default_account_id?: string | null
  accounts?: SpaceAccount[]
}

export type Access = {
  id: string
  name: string
  kind: 'token' | 'oauth'
  read_only: boolean
  no_send: boolean
  created_at: Time
  last_used_at: Time | null
  expires_at: Time | null
  client_name?: string
}

export type NewAccess = { name: string; read_only: boolean; no_send: boolean; expires_in_days?: number }

export type Pending = {
  id: string
  space: string
  account: string
  from: string
  to: string[]
  cc: string[]
  subject: string
  preview: string
  created_at: Time
  expires_at: Time
}

export type ActivityEntry = {
  id: string
  at: Time
  actor: string
  action: string
  target: string
  detail: string
}

export type User = { id: string; email: string; admin: boolean; created_at?: Time }

export type ConsentRequest = {
  client_name: string
  client_uri: string
  space: { name: string; accounts: SpaceAccount[] }
  redirect_host: string
}
