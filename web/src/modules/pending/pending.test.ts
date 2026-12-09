import { describe, expect, it } from 'vitest'
import type { Pending } from '../../shared/bridge/index.ts'
import { addresses, addressText, attachmentsOf, bodyOf } from './pending.ts'

const base: Pending = {
  id: 'p1',
  space_id: 's1',
  space: 'Work',
  account_id: 'a1',
  account: 'ann@example.com',
  from: 'ann@example.com',
  subject: 'Hello',
  created_at: '2028-12-02T18:05:00Z',
  expires_at: '2028-12-03T18:05:00Z',
}

describe('waiting messages', () => {
  it('reads the old form: addresses as text, a preview', () => {
    const old = { ...base, to: ['bob@example.com'], cc: [], preview: 'Hi Bob' }
    expect(addresses(old.to)).toEqual(['bob@example.com'])
    expect(addresses(old.bcc)).toEqual([])
    expect(attachmentsOf(old)).toEqual([])
    expect(bodyOf(old)).toEqual({ text: 'Hi Bob', full: false })
  })

  it('reads the new form: names, Bcc, the full text and attachments', () => {
    const next: Pending = {
      ...base,
      from: { name: 'Ann', email: 'ann@example.com' },
      to: [{ name: 'Bob Example', email: 'bob@example.com' }, { name: '', email: 'cid@example.com' }],
      bcc: [{ email: 'boss@example.com' }],
      text: '<b>not markup</b>\nline two',
      text_cut: true,
      has_html: true,
      attachments: [{ name: 'offer.pdf', size: 1234 }],
    }
    expect(addressText(next.from)).toBe('Ann <ann@example.com>')
    expect(addresses(next.to)).toEqual(['Bob Example <bob@example.com>', 'cid@example.com'])
    expect(addresses(next.bcc)).toEqual(['boss@example.com'])
    expect(bodyOf(next)).toEqual({ text: '<b>not markup</b>\nline two', full: true })
    expect(attachmentsOf(next)).toHaveLength(1)
  })

  it('tolerates missing lists', () => {
    expect(addresses(null)).toEqual([])
    expect(attachmentsOf({ ...base, attachments: null })).toEqual([])
    expect(bodyOf(base)).toEqual({ text: '', full: false })
  })
})
