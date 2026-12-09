import { describe, expect, it } from 'vitest'
import type { SpaceAccount } from '../bridge/index.ts'
import {
  addRecipients,
  changed,
  commandName,
  narrowed,
  normalisePattern,
  problemsOf,
  readOnly,
  readOnlyRights,
  recipientAllowed,
  removeRecipient,
  rightKeys,
  sendMode,
  slugify,
  withAccount,
  withoutAccount,
  withRow,
  withSendMode,
} from './rights.ts'

const ann = { id: 'a1', address: 'ann@example.com' }
const bob = { id: 'b2', address: 'bob@example.org' }

const full: SpaceAccount = {
  ...readOnlyRights(ann),
  drafts: true,
  organise: true,
  send: true,
  send_policy: 'anyone',
  confirm: false,
  calendar: 'write',
  contacts: 'write',
}

describe('a newly added account', () => {
  it('may only read', () => {
    const row = readOnlyRights(ann)
    expect(row).toMatchObject({ account_id: 'a1', address: 'ann@example.com', drafts: false, organise: false, send: false })
    expect(readOnly(row)).toBe(true)
    expect(rightKeys(row)).toEqual(['read', 'calendar_read', 'contacts_read'])
  })

  it('reads calendars and contacts only where the account has them', () => {
    const row = readOnlyRights({ ...ann, dav: { calendar_url: 'https://dav.example.com/cal/', contacts_url: '' } })
    expect(rightKeys(row)).toEqual(['read', 'calendar_read'])
  })
})

describe('sending', () => {
  it('is off, to allowed recipients or to anyone', () => {
    const row = readOnlyRights(ann)
    expect(sendMode(row)).toBe('off')
    const allowlist = withSendMode(row, 'allowlist')
    expect(allowlist).toMatchObject({ send: true, send_policy: 'allowlist' })
    expect(sendMode(allowlist)).toBe('allowlist')
    expect(sendMode(withSendMode(row, 'anyone'))).toBe('anyone')
  })

  it('keeps the recipients and asking first when turned off and on again', () => {
    const row = { ...withSendMode(readOnlyRights(ann), 'allowlist'), allowed_recipients: ['@example.com'], confirm: false }
    const off = withSendMode(row, 'off')
    expect(off.send).toBe(false)
    expect(withSendMode(off, 'allowlist')).toEqual(row)
  })

  it('warns when only allowed recipients may be written to but there are none', () => {
    expect(problemsOf(withSendMode(readOnlyRights(ann), 'allowlist'))).toEqual(['allowlist_empty'])
    expect(problemsOf({ ...withSendMode(readOnlyRights(ann), 'allowlist'), allowed_recipients: ['@x.de'] })).toEqual([])
    expect(problemsOf(withSendMode(readOnlyRights(ann), 'anyone'))).toEqual([])
    expect(problemsOf(readOnlyRights(ann))).toEqual([])
  })

  it('names asking first only when the account may send', () => {
    expect(rightKeys({ ...readOnlyRights(ann), confirm: true })).not.toContain('confirm')
    expect(rightKeys({ ...withSendMode(readOnlyRights(ann), 'allowlist'), confirm: true })).toContain('confirm')
  })
})

describe('allowed recipients', () => {
  it('are addresses or whole domains, in lower case', () => {
    expect(normalisePattern(' Ann@Example.COM ')).toBe('ann@example.com')
    expect(normalisePattern('@Example.com')).toBe('@example.com')
    expect(normalisePattern('example.com')).toBe('@example.com')
    expect(normalisePattern('ann@')).toBeNull()
    expect(normalisePattern('@nodot')).toBeNull()
    expect(normalisePattern('two words')).toBeNull()
    expect(normalisePattern('')).toBeNull()
  })

  it('can be added several at once and not twice', () => {
    expect(addRecipients([], 'ann@example.com, @example.org; bob@x.de')).toEqual({
      list: ['ann@example.com', '@example.org', 'bob@x.de'],
      error: null,
    })
    expect(addRecipients(['@example.org'], 'ann@example.com @Example.org')).toEqual({ list: ['@example.org', 'ann@example.com'], error: null })
    expect(addRecipients(['@example.org'], '@example.org')).toEqual({ list: ['@example.org'], error: 'duplicate' })
  })

  it('stay as they were when something typed is not valid', () => {
    expect(addRecipients(['@a.de'], 'ann@example.com, nonsense')).toEqual({ list: ['@a.de'], error: 'invalid' })
    expect(addRecipients(['@a.de'], '  ')).toEqual({ list: ['@a.de'], error: 'invalid' })
  })

  it('can be removed', () => {
    expect(removeRecipient(['@a.de', 'ann@b.de'], '@a.de')).toEqual(['ann@b.de'])
  })

  it('allow an address on its own or by its domain', () => {
    const list = ['ann@example.com', '@example.org']
    expect(recipientAllowed(list, 'Ann@example.com')).toBe(true)
    expect(recipientAllowed(list, 'anyone@example.org')).toBe(true)
    expect(recipientAllowed(list, 'bob@example.com')).toBe(false)
    expect(recipientAllowed(list, 'x@sub.example.org')).toBe(false)
  })
})

describe('the accounts of a space', () => {
  it('get a default account with the first one added', () => {
    const one = withAccount({ accounts: [], default_account_id: '' }, ann)
    expect(one.default_account_id).toBe('a1')
    const two = withAccount(one, bob)
    expect(two.accounts.map((row) => row.account_id)).toEqual(['a1', 'b2'])
    expect(two.default_account_id).toBe('a1')
    expect(withAccount(two, ann)).toBe(two)
  })

  it('pick another default account when the default one is removed', () => {
    const draft = withAccount(withAccount({ accounts: [], default_account_id: '' }, ann), bob)
    expect(withoutAccount(draft, 'a1')).toMatchObject({ default_account_id: 'b2' })
    expect(withoutAccount(draft, 'b2')).toMatchObject({ default_account_id: 'a1' })
    expect(withoutAccount(withoutAccount(draft, 'a1'), 'b2')).toEqual({ accounts: [], default_account_id: '' })
  })

  it('know when something was changed', () => {
    const saved = withAccount({ accounts: [], default_account_id: '' }, ann)
    expect(changed(saved, saved)).toBe(false)
    const edited = withRow(saved, { ...saved.accounts[0], drafts: true })
    expect(changed(saved, edited)).toBe(true)
    // The order of the recipients doesn't count.
    const a = withRow(saved, { ...saved.accounts[0], allowed_recipients: ['@a.de', '@b.de'] })
    const b = withRow(saved, { ...saved.accounts[0], allowed_recipients: ['@b.de', '@a.de'] })
    expect(changed(a, b)).toBe(false)
  })
})

describe('narrowing for a program', () => {
  it('only takes rights away', () => {
    expect(narrowed(full, { read_only: false, no_send: false })).toEqual(full)
    expect(narrowed(full, { read_only: false, no_send: true })).toEqual({ ...full, send: false })
    const reading = narrowed(full, { read_only: true, no_send: false })
    expect(readOnly(reading)).toBe(true)
    expect(rightKeys(reading)).toEqual(['read', 'calendar_read', 'contacts_read'])
    // What the space doesn't allow stays off.
    expect(narrowed({ ...full, calendar: 'none' }, { read_only: true, no_send: false }).calendar).toBe('none')
  })

  it('lists every right in a fixed order', () => {
    expect(rightKeys(full)).toEqual(['read', 'drafts', 'organise', 'send_anyone', 'calendar_write', 'contacts_write'])
  })
})

describe('names for addresses and commands', () => {
  it('make an address part from a name', () => {
    expect(slugify('Büro & Team')).toBe('buero-team')
    expect(slugify('  Café Zürich ')).toBe('cafe-zuerich')
    expect(slugify('***')).toBe('')
    expect(slugify('a'.repeat(60)).length).toBe(40)
  })

  it('make a program name for the command line', () => {
    expect(commandName('Claude Code (Laptop)')).toBe('claude-code-laptop')
    expect(commandName('???')).toBe('ownbridge')
  })
})
