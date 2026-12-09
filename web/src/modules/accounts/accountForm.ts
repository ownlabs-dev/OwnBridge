import type { Account, AccountInput, Detected, Pins, Protocol, Security, TestPart, TestResult, TestResults } from '../../shared/bridge/index.ts'

// The fields of the account forms (Add account, the account's page) and how they become what the API takes.

export type ServerForm = { host: string; port: string; tls: Security; user: string }

export type AccountForm = {
  name: string
  address: string
  display_name: string
  // The mail account's password; on the account's page "" keeps the stored one.
  password: string
  imap: ServerForm
  smtp: ServerForm
  // "" uses the incoming mail server's password.
  smtpPassword: string
  dav: boolean
  calendar_url: string
  contacts_url: string
  davUser: string
  davPassword: string
  // "jmap": the mail goes through the provider's modern mail access at jmapUrl.
  protocol: Protocol
  jmapUrl: string
  // "" uses the incoming mail server's password.
  jmapPassword: string
  // The provider's modern mail access takes only an access token made there (found by the address lookup), so
  // jmapPassword must be filled in; jmapTokenUrl is the provider's page where it is made, "" when not known.
  jmapToken: boolean
  jmapTokenUrl: string
  // The server of the out-of-office reply; "" uses the incoming mail server's name and the usual port.
  sieveHost: string
  sievePort: string
  // Certificates trusted in this form.
  pins: Partial<Pins>
}

// The usual port of the server for out-of-office replies.
export const SIEVE_PORT = 4190

export const DEFAULT_PORTS: Record<'imap' | 'smtp', Record<Security, number>> = {
  imap: { tls: 993, starttls: 143 },
  smtp: { tls: 465, starttls: 587 },
}

export function emptyForm(): AccountForm {
  return {
    name: '',
    address: '',
    display_name: '',
    password: '',
    imap: { host: '', port: '993', tls: 'tls', user: '' },
    smtp: { host: '', port: '465', tls: 'tls', user: '' },
    smtpPassword: '',
    dav: false,
    calendar_url: '',
    contacts_url: '',
    davUser: '',
    davPassword: '',
    protocol: 'imap',
    jmapUrl: '',
    jmapPassword: '',
    jmapToken: false,
    jmapTokenUrl: '',
    sieveHost: '',
    sievePort: '',
    pins: {},
  }
}

// The settings found for an address, in the form; what was typed already stays.
export function withDetected(form: AccountForm, found: Detected): AccountForm {
  const server = (s: Detected['imap'], kind: 'imap' | 'smtp'): ServerForm => ({
    host: s.host,
    port: String(s.port || DEFAULT_PORTS[kind][s.tls]),
    tls: s.tls === 'starttls' ? 'starttls' : 'tls',
    user: form[kind].user,
  })
  return {
    ...form,
    imap: found.imap?.host ? server(found.imap, 'imap') : form.imap,
    smtp: found.smtp?.host ? server(found.smtp, 'smtp') : form.smtp,
    dav: Boolean(found.caldav_url || found.carddav_url),
    calendar_url: found.caldav_url || form.calendar_url,
    contacts_url: found.carddav_url || form.contacts_url,
    // A provider with modern mail access: OwnBridge uses it.
    protocol: found.jmap_url ? 'jmap' : form.protocol,
    jmapUrl: found.jmap_url || form.jmapUrl,
    jmapToken: Boolean(found.jmap_url && found.jmap_token),
    jmapTokenUrl: found.jmap_url && found.jmap_token ? (found.jmap_token_url ?? '') : '',
  }
}

// A stored account in the form; passwords stay empty (the API never returns them).
export function formOf(account: Account): AccountForm {
  const server = (s: Account['imap']): ServerForm => ({ host: s.host, port: String(s.port), tls: s.tls, user: s.user })
  return {
    name: account.name,
    address: account.address,
    display_name: account.display_name,
    password: '',
    imap: server(account.imap),
    smtp: server(account.smtp),
    smtpPassword: '',
    dav: Boolean(account.dav.calendar_url || account.dav.contacts_url),
    calendar_url: account.dav.calendar_url,
    contacts_url: account.dav.contacts_url,
    davUser: account.dav.user,
    davPassword: '',
    protocol: account.protocol === 'jmap' ? 'jmap' : 'imap',
    jmapUrl: account.jmap?.url ?? '',
    jmapPassword: '',
    jmapToken: Boolean(account.jmap?.url && account.jmap.token),
    jmapTokenUrl: '',
    sieveHost: account.sieve?.host ?? '',
    sievePort: account.sieve?.port ? String(account.sieve.port) : '',
    pins: {},
  }
}

// Changing the kind of security moves a default port along with it.
export function withSecurity(server: ServerForm, kind: 'imap' | 'smtp', tls: Security): ServerForm {
  const defaults = Object.values(DEFAULT_PORTS[kind]).map(String)
  const port = !server.port || defaults.includes(server.port) ? String(DEFAULT_PORTS[kind][tls]) : server.port
  return { ...server, tls, port }
}

export type FormErrors = Partial<
  Record<'address' | 'password' | 'imapHost' | 'imapPort' | 'smtpHost' | 'smtpPort' | 'dav' | 'jmapUrl' | 'jmapPassword' | 'sieveHost' | 'sievePort', true>
>

const ADDRESS = /^[^\s@]+@[^\s@]+\.[^\s@.]+$/
const HOST = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/i

function portOk(port: string): boolean {
  const n = Number(port)
  return /^\d+$/.test(port) && n > 0 && n < 65536
}

// What is missing or can't be right; passwordNeeded: false on the account's page, where "" keeps the stored one.
export function validate(form: AccountForm, passwordNeeded: boolean): FormErrors {
  const errors: FormErrors = {}
  if (!ADDRESS.test(form.address.trim())) errors.address = true
  if (passwordNeeded && !form.password) errors.password = true
  if (!HOST.test(form.imap.host.trim())) errors.imapHost = true
  if (!portOk(form.imap.port)) errors.imapPort = true
  if (!HOST.test(form.smtp.host.trim())) errors.smtpHost = true
  if (!portOk(form.smtp.port)) errors.smtpPort = true
  if (form.dav && !form.calendar_url.trim() && !form.contacts_url.trim()) errors.dav = true
  if (form.protocol === 'jmap' && !HTTPS.test(form.jmapUrl.trim())) errors.jmapUrl = true
  // The password would not work there: the provider's access token is needed.
  if (passwordNeeded && tokenNeeded(form) && !form.jmapPassword) errors.jmapPassword = true
  if (form.sieveHost.trim() && !HOST.test(form.sieveHost.trim())) errors.sieveHost = true
  if (form.sievePort && !portOk(form.sievePort)) errors.sievePort = true
  return errors
}

const HTTPS = /^https:\/\/[^\s/]+/i

// Whether the form asks for the provider's access token for the modern mail access.
export function tokenNeeded(form: AccountForm): boolean {
  return form.protocol === 'jmap' && form.jmapToken
}

// What the API takes. Empty user names mean the address; passwords that weren't typed are left out.
export function toInput(form: AccountForm): AccountInput {
  const address = form.address.trim()
  const server = (s: ServerForm) => ({ host: s.host.trim(), port: Number(s.port), tls: s.tls, user: s.user.trim() || address })
  const passwords: AccountInput['passwords'] = {}
  if (form.password) passwords.imap = form.password
  if (form.smtpPassword) passwords.smtp = form.smtpPassword
  if (form.dav && form.davPassword) passwords.dav = form.davPassword
  const jmapUrl = form.protocol === 'jmap' ? form.jmapUrl.trim() : ''
  if (jmapUrl && form.jmapPassword) passwords.jmap = form.jmapPassword
  return {
    name: form.name.trim() || address,
    address,
    display_name: form.display_name.trim(),
    imap: server(form.imap),
    smtp: server(form.smtp),
    dav: form.dav
      ? { calendar_url: form.calendar_url.trim(), contacts_url: form.contacts_url.trim(), user: form.davUser.trim() || address }
      : { calendar_url: '', contacts_url: '', user: '' },
    protocol: form.protocol,
    jmap: { url: jmapUrl, token: Boolean(jmapUrl && form.jmapToken) },
    sieve: { host: form.sieveHost.trim(), port: form.sievePort ? Number(form.sievePort) : 0 },
    pins: form.pins,
    passwords,
  }
}

// The host of a server address ("" for none); an address that can't be read counts as itself.
function hostOf(address: string): string {
  const trimmed = address.trim()
  if (!trimmed) return ''
  try {
    return new URL(trimmed).hostname.toLowerCase()
  } catch {
    return trimmed.toLowerCase()
  }
}

// A trusted certificate belongs to the server it was shown by: when a server's address changes from prev to next,
// the certificate trusted for it in this form is dropped (the out-of-office server moves with the incoming one when
// it has no name of its own).
export function withoutMovedPins(prev: AccountForm, next: AccountForm): AccountForm {
  const sieveHost = (f: AccountForm) => (f.sieveHost.trim() || f.imap.host.trim()).toLowerCase()
  const moved: Record<keyof Pins, boolean> = {
    imap: prev.imap.host.trim().toLowerCase() !== next.imap.host.trim().toLowerCase(),
    smtp: prev.smtp.host.trim().toLowerCase() !== next.smtp.host.trim().toLowerCase(),
    dav: hostOf(prev.calendar_url) !== hostOf(next.calendar_url) || hostOf(prev.contacts_url) !== hostOf(next.contacts_url),
    jmap: hostOf(prev.jmapUrl) !== hostOf(next.jmapUrl),
    sieve: sieveHost(prev) !== sieveHost(next),
  }
  const pins = { ...next.pins }
  let changed = false
  for (const part of Object.keys(moved) as (keyof Pins)[]) {
    if (moved[part] && pins[part] !== undefined) {
      delete pins[part]
      changed = true
    }
  }
  return changed ? { ...next, pins } : next
}

// Which certificate a part of the test belongs to: calendars and contacts share one server.
export function pinOf(part: TestPart): keyof Pins {
  return part === 'caldav' || part === 'carddav' ? 'dav' : part
}

// Parts whose failure only means the account lacks something optional (the out-of-office reply).
export function optionalPart(part: TestPart, protocol: Protocol): boolean {
  return part === 'sieve' || (part === 'jmap' && protocol !== 'jmap')
}

// A result that waits for the person to trust the server's certificate.
export function needsTrust(result: TestResult | undefined): boolean {
  return Boolean(result && !result.ok && (result.code === 'cert_untrusted' || result.code === 'cert_pin_mismatch') && result.cert?.fingerprint)
}

// The parts of a test, in the order they are shown; calendars and contacts only when they were tested.
export function testParts(results: TestResults): TestPart[] {
  const parts: TestPart[] = []
  if (results.jmap) parts.push('jmap')
  parts.push('imap', 'smtp')
  if (results.caldav) parts.push('caldav')
  if (results.carddav) parts.push('carddav')
  if (results.sieve) parts.push('sieve')
  return parts
}

// Whether the account may be saved after this test: mail in and out works (and the modern mail access, when the
// mail goes through it), and calendars and contacts work if they are used. The out-of-office server is optional.
export function testPassed(results: TestResults | null, protocol: Protocol = 'imap'): boolean {
  if (!results) return false
  return testParts(results).every((part) => optionalPart(part, protocol) || results[part]?.ok)
}

// A fingerprint in readable groups: "AB:CD:…" (the server sends hex, with or without colons).
export function formatFingerprint(fingerprint: string): string {
  const hex = fingerprint.replace(/[^0-9a-f]/gi, '').toUpperCase()
  return hex.match(/.{1,2}/g)?.join(':') ?? fingerprint
}
