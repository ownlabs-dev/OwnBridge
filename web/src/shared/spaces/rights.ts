import type { Level, SendPolicy, SpaceAccount } from '../bridge/index.ts'

// The rules of the rights editor (RightsEditor.tsx): what one account may do in a space. Reading is always
// allowed; everything else is chosen per account. Pure functions, so the editor and its tests share them.

// Sending as people choose it: not at all, only to the allowed recipients, or to anyone.
export type SendMode = 'off' | SendPolicy

export const SEND_MODES: SendMode[] = ['off', 'allowlist', 'anyone']
export const LEVELS: Level[] = ['none', 'read', 'write']

// An account as the rights editor needs it: calendars and contacts only where the account has them.
export type RightsAccount = { id: string; address: string; dav?: { calendar_url: string; contacts_url: string } }

// The rights an account gets when it is added to a space: reading only (calendars and contacts where it has them,
// as the server does).
export function readOnlyRights(account: RightsAccount): SpaceAccount {
  return {
    account_id: account.id,
    address: account.address,
    drafts: false,
    organise: false,
    send: false,
    send_policy: 'allowlist',
    confirm: true,
    allowed_recipients: [],
    calendar: account.dav && !account.dav.calendar_url ? 'none' : 'read',
    contacts: account.dav && !account.dav.contacts_url ? 'none' : 'read',
  }
}

export function sendMode(row: Pick<SpaceAccount, 'send' | 'send_policy'>): SendMode {
  return row.send ? row.send_policy : 'off'
}

// Changes how the account may send. Turning sending off keeps the allowed recipients and the choice to ask
// first, so turning it on again brings them back.
export function withSendMode(row: SpaceAccount, mode: SendMode): SpaceAccount {
  if (mode === 'off') return { ...row, send: false }
  return { ...row, send: true, send_policy: mode }
}

const ADDRESS = /^[^\s@]+@[^\s@]+\.[^\s@.]+$/
const DOMAIN = /^@[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/

// An allowed recipient as the server keeps it: "ann@example.com" or "@example.com" for a whole domain, in lower
// case; null when it is neither. A bare domain ("example.com") counts as the whole domain.
export function normalisePattern(input: string): string | null {
  let value = input.trim().toLowerCase()
  if (!value) return null
  if (!value.includes('@')) value = '@' + value
  if (value.startsWith('@')) return DOMAIN.test(value) ? value : null
  return ADDRESS.test(value) ? value : null
}

export type AddResult = { list: string[]; error: 'invalid' | 'duplicate' | null }

// Adds what was typed to the allowed recipients; several entries may be separated by commas, semicolons or spaces.
export function addRecipients(list: string[], input: string): AddResult {
  const parts = input.split(/[\s,;]+/).filter(Boolean)
  if (parts.length === 0) return { list, error: 'invalid' }
  const next = [...list]
  let duplicate = false
  for (const part of parts) {
    const pattern = normalisePattern(part)
    if (!pattern) return { list, error: 'invalid' }
    if (next.includes(pattern)) duplicate = true
    else next.push(pattern)
  }
  return { list: next, error: duplicate && next.length === list.length ? 'duplicate' : null }
}

export function removeRecipient(list: string[], pattern: string): string[] {
  return list.filter((entry) => entry !== pattern)
}

// Whether a recipient may be written to under the allowlist (the server has the final say).
export function recipientAllowed(list: string[], address: string): boolean {
  const lower = address.trim().toLowerCase()
  const at = lower.lastIndexOf('@')
  return list.includes(lower) || (at > 0 && list.includes(lower.slice(at)))
}

// Something in the rights people should know about before saving.
export type RightsProblem = 'allowlist_empty'

export function problemsOf(row: SpaceAccount): RightsProblem[] {
  return row.send && row.send_policy === 'allowlist' && row.allowed_recipients.length === 0 ? ['allowlist_empty'] : []
}

// The accounts of a space after one was added (read only) or removed. The default account follows: the first
// account becomes it when there was none, and removing the default one picks the next.
export type Draft = { accounts: SpaceAccount[]; default_account_id: string }

export function withAccount(draft: Draft, account: RightsAccount): Draft {
  if (draft.accounts.some((row) => row.account_id === account.id)) return draft
  const accounts = [...draft.accounts, readOnlyRights(account)]
  return { accounts, default_account_id: draft.default_account_id || account.id }
}

export function withoutAccount(draft: Draft, accountId: string): Draft {
  const accounts = draft.accounts.filter((row) => row.account_id !== accountId)
  const keep = draft.default_account_id !== accountId && accounts.some((row) => row.account_id === draft.default_account_id)
  return { accounts, default_account_id: keep ? draft.default_account_id : (accounts[0]?.account_id ?? '') }
}

export function withRow(draft: Draft, row: SpaceAccount): Draft {
  return { ...draft, accounts: draft.accounts.map((existing) => (existing.account_id === row.account_id ? row : existing)) }
}

// Whether the draft differs from what is saved, so the editor knows to offer saving.
export function changed(saved: Draft, draft: Draft): boolean {
  return JSON.stringify(normaliseDraft(saved)) !== JSON.stringify(normaliseDraft(draft))
}

function normaliseDraft(draft: Draft): Draft {
  return {
    default_account_id: draft.default_account_id,
    accounts: draft.accounts.map((row) => ({ ...row, allowed_recipients: [...row.allowed_recipients].sort() })),
  }
}

// Narrowing a program may get on top of the space's rights (an access or a connection by sign-in): it can only
// take rights away.
export type Narrowing = { read_only: boolean; no_send: boolean }

// The rights a program has in one account: the space's rights, narrowed.
export function narrowed(row: SpaceAccount, narrowing: Narrowing): SpaceAccount {
  if (narrowing.read_only) {
    return {
      ...row,
      drafts: false,
      organise: false,
      send: false,
      calendar: row.calendar === 'none' ? 'none' : 'read',
      contacts: row.contacts === 'none' ? 'none' : 'read',
    }
  }
  if (narrowing.no_send) return { ...row, send: false }
  return row
}

// The rights of a row in a fixed order, as keys the editor and the consent screen put into words.
export type RightKey =
  | 'read'
  | 'drafts'
  | 'organise'
  | 'send_allowlist'
  | 'send_anyone'
  | 'confirm'
  | 'calendar_read'
  | 'calendar_write'
  | 'contacts_read'
  | 'contacts_write'

export function rightKeys(row: SpaceAccount): RightKey[] {
  const keys: RightKey[] = ['read']
  if (row.drafts) keys.push('drafts')
  if (row.organise) keys.push('organise')
  if (row.send) {
    keys.push(row.send_policy === 'anyone' ? 'send_anyone' : 'send_allowlist')
    if (row.confirm) keys.push('confirm')
  }
  if (row.calendar !== 'none') keys.push(row.calendar === 'write' ? 'calendar_write' : 'calendar_read')
  if (row.contacts !== 'none') keys.push(row.contacts === 'write' ? 'contacts_write' : 'contacts_read')
  return keys
}

// Whether a row allows anything beyond reading mail, calendars and contacts.
export function readOnly(row: SpaceAccount): boolean {
  return !row.drafts && !row.organise && !row.send && row.calendar !== 'write' && row.contacts !== 'write'
}

// A name for a program from the name of its key, usable in a command line (claude mcp add <name> …).
export function commandName(name: string): string {
  const cleaned = slugify(name)
  return cleaned || 'ownbridge'
}

const FOLD: Record<string, string> = { ä: 'ae', ö: 'oe', ü: 'ue', ß: 'ss' }

// The address part of a space from its name: lower-case letters, digits and dashes ("Büro & Team" → "buero-team"),
// at most 40 like the server allows.
export function slugify(name: string): string {
  return name
    .toLowerCase()
    .replace(/[äöüß]/g, (char) => FOLD[char])
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
    .replace(/-+$/, '')
}
