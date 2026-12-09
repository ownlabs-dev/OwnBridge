// The shapes of OwnBridge's web API (docs/Architecture.md, "Web API"; internal/control's types). Times come as
// RFC 3339 text; the format helpers (src/shared/format) also take whole seconds since 1970.
export type Time = string | number

export type Security = 'tls' | 'starttls'

export type Server = { host: string; port: number; tls: Security }

// pin is the trusted certificate's SHA-256 fingerprint ("" = normal verification).
export type AccountServer = Server & { user: string; pinned: boolean; pin: string }

export type Identity = { address: string; display_name: string }

export type SentCopy = 'auto' | 'on' | 'off'

// How OwnBridge reaches the account's mail: over the incoming and outgoing mail servers ("imap"), or over the
// provider's modern mail access ("jmap", a session address).
export type Protocol = 'imap' | 'jmap'

// What the account's servers offered at the last connection test.
export type Capabilities = {
  out_of_office: boolean
  quota: boolean
  shared: boolean
  sender_identities: boolean
  cross_folder_sort: boolean
}

export type Account = {
  id: string
  name: string
  address: string
  display_name: string
  // Older servers don't send it: "imap".
  protocol?: Protocol
  imap: AccountServer
  smtp: AccountServer
  dav: { calendar_url: string; contacts_url: string; user: string; pinned: boolean; pin: string }
  // The modern mail access ("" = none); token: it takes only an access token made at the provider.
  jmap?: { url: string; pinned: boolean; pin: string; token?: boolean }
  // The server of the out-of-office reply: "" and 0 mean the incoming mail server's name and its usual port.
  sieve?: { host: string; port: number; pinned: boolean; pin: string }
  // Which passwords are stored (the others fall back to the incoming mail server's).
  has: { imap: boolean; smtp: boolean; dav: boolean; jmap?: boolean }
  sent_copy: SentCopy
  // Folders chosen by hand ("" = found by OwnBridge).
  sent_folder: string
  drafts_folder: string
  trash_folder: string
  identities: Identity[]
  created_at: Time
  checked_at: Time | null
  // The result of the last connection test: "" when it worked.
  check_code: string
  // What the servers offered at the last connection test (older servers don't send it).
  capabilities?: Capabilities
  // The account's own space (kind "account"): its id, slug and address for AI programs.
  space_id: string
  space_slug: string
  space_url: string
}

export type Passwords = { imap?: string; smtp?: string; dav?: string; jmap?: string }

// SHA-256 fingerprints of certificates the person trusts ("" = normal verification).
export type Pins = { imap: string; smtp: string; dav: string; jmap: string; sieve: string }

// What the account forms send: POST /api/accounts, PATCH /api/accounts/{id} and POST /api/accounts/test.
export type AccountInput = {
  name: string
  address: string
  display_name: string
  imap: { host: string; port: number; tls: Security; user: string }
  smtp: { host: string; port: number; tls: Security; user: string }
  dav: { calendar_url: string; contacts_url: string; user: string }
  protocol?: Protocol
  // token: the modern mail access takes only an access token made at the provider (as the address lookup found).
  jmap?: { url: string; token?: boolean }
  sieve?: { host: string; port: number }
  // Only the certificates trusted (or trusted anew) in this form; the others stay as they are.
  pins: Partial<Pins>
  passwords: Passwords
  sent_copy?: SentCopy
  identities?: Identity[]
}

// What a connection test takes: the fields of a form, or the id of a stored account with only what changed (its
// stored passwords are used, for the servers they were entered for).
export type TestInput = (AccountInput & { id?: undefined }) | (Partial<AccountInput> & { id: string })

export type Detected = {
  imap: Server
  smtp: Server
  caldav_url: string
  carddav_url: string
  // The modern mail access the provider announces; "" (or missing) when none.
  jmap_url?: string
  // The modern mail access takes only an access token made at the provider, not the password; jmap_token_url is
  // the provider's page where it is made ("" when not known).
  jmap_token?: boolean
  jmap_token_url?: string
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

export type TestPart = 'imap' | 'smtp' | 'caldav' | 'carddav' | 'jmap' | 'sieve'

export type TestResults = {
  imap: TestResult
  smtp: TestResult
  caldav?: TestResult
  carddav?: TestResult
  // The modern mail access, when the account has one.
  jmap?: TestResult
  // The server of the out-of-office reply, when it was tried; optional: failing means there is no out-of-office reply.
  sieve?: TestResult
  capabilities?: Capabilities
}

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
  // The account programs use when they name none; "" when the space has no accounts.
  default_account_id: string
  // The account of a space of kind "account".
  account_id?: string
  accounts: SpaceAccount[]
  // How many connected programs and access keys use the space.
  accesses: number
  created_at: Time
}

export type SpaceInput = {
  name?: string
  slug?: string
  default_account_id?: string
  accounts?: SpaceAccount[]
}

export type Access = {
  id: string
  space_id: string
  name: string
  kind: 'token' | 'oauth'
  read_only: boolean
  no_send: boolean
  created_at: Time
  last_used_at: Time | null
  expires_at: Time | null
  // The key's time is up (it is kept until deleted, so the person sees why a program was turned away).
  expired: boolean
  client_name?: string
}

export type NewAccess = { name: string; read_only: boolean; no_send: boolean; expires_in_days?: number }

// A sender or recipient of a waiting message: its name and address (older servers send the address only).
export type PendingAddress = string | { name?: string; email: string }

// A file a waiting message carries.
export type PendingAttachment = { name: string; size: number }

// A waiting message. Servers before the full view send from, to, cc and a preview only; every field after subject
// may be missing.
export type Pending = {
  id: string
  space_id: string
  // The space's name.
  space: string
  account_id: string
  // The account's address.
  account: string
  from: PendingAddress
  to?: PendingAddress[] | null
  cc?: PendingAddress[] | null
  // Recipients only in the envelope, not in the message others see.
  bcc?: PendingAddress[] | null
  subject: string
  // The start of the text (older servers).
  preview?: string
  // The plain text, up to about 20 KB; text_cut when there is more.
  text?: string
  text_cut?: boolean
  // Whether the message also has a formatted (HTML) version.
  has_html?: boolean
  attachments?: PendingAttachment[] | null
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

// A person who can sign in (GET /api/users, admins only). The limits keep one person from using up a shared
// installation: 0 means no limit.
export type User = {
  id: string
  email: string
  admin: boolean
  language: string
  created_at: Time
  max_accounts: number
  max_spaces: number
  max_accesses: number
}

// A change of a person; fields left out stay as they are.
export type UserUpdate = Partial<Pick<User, 'admin' | 'max_accounts' | 'max_spaces' | 'max_accesses'>>

export type ConsentRequest = {
  client_name: string
  client_uri: string
  space: { name: string; accounts: SpaceAccount[] }
  redirect_host: string
}
