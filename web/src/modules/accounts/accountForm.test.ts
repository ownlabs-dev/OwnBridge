import { describe, expect, it } from 'vitest'
import { emptyForm, formatFingerprint, needsTrust, testPassed, toInput, validate, withDetected, withSecurity } from './accountForm.ts'

describe('the account form', () => {
  it('takes the settings found for an address', () => {
    const form = withDetected(
      { ...emptyForm(), address: 'ann@example.com' },
      { imap: { host: 'imap.example.com', port: 993, tls: 'tls' }, smtp: { host: 'smtp.example.com', port: 587, tls: 'starttls' }, caldav_url: 'https://dav.example.com/cal', carddav_url: '', source: 'builtin' },
    )
    expect(form.imap).toMatchObject({ host: 'imap.example.com', port: '993', tls: 'tls' })
    expect(form.smtp).toMatchObject({ host: 'smtp.example.com', port: '587', tls: 'starttls' })
    expect(form.dav).toBe(true)
  })

  it('moves a default port along with the kind of security, but not one typed by hand', () => {
    expect(withSecurity({ host: 'x', port: '465', tls: 'tls', user: '' }, 'smtp', 'starttls').port).toBe('587')
    expect(withSecurity({ host: 'x', port: '2525', tls: 'tls', user: '' }, 'smtp', 'starttls').port).toBe('2525')
  })

  it('names what is missing', () => {
    expect(validate(emptyForm(), true)).toEqual({ address: true, password: true, imapHost: true, smtpHost: true })
    const filled = { ...emptyForm(), address: 'ann@example.com', imap: { host: 'imap.x.de', port: '993', tls: 'tls' as const, user: '' }, smtp: { host: 'smtp.x.de', port: '0', tls: 'tls' as const, user: '' } }
    expect(validate(filled, false)).toEqual({ smtpPort: true })
  })

  it('sends the address as user name and leaves out passwords not typed', () => {
    const input = toInput({ ...emptyForm(), address: ' ann@example.com ', password: 'secret', imap: { host: 'imap.x.de', port: '993', tls: 'tls', user: '' }, smtp: { host: 'smtp.x.de', port: '465', tls: 'tls', user: 'other' } })
    expect(input.name).toBe('ann@example.com')
    expect(input.imap).toEqual({ host: 'imap.x.de', port: 993, tls: 'tls', user: 'ann@example.com' })
    expect(input.smtp.user).toBe('other')
    expect(input.passwords).toEqual({ imap: 'secret' })
    expect(input.dav).toEqual({ calendar_url: '', contacts_url: '', user: '' })
  })
})

describe('the connection test', () => {
  const ok = { ok: true, code: '', detail: '' }
  it('passes when every part tested works', () => {
    expect(testPassed(null)).toBe(false)
    expect(testPassed({ imap: ok, smtp: ok })).toBe(true)
    expect(testPassed({ imap: ok, smtp: ok, caldav: { ok: false, code: 'auth_failed', detail: '' } })).toBe(false)
  })

  it('asks to trust a certificate only when one is shown', () => {
    const cert = { fingerprint: 'ab12', trusted: false, subject: 'CN=mail', not_after: '2030-01-01T00:00:00Z' }
    expect(needsTrust({ ok: false, code: 'cert_untrusted', detail: '', cert })).toBe(true)
    expect(needsTrust({ ok: false, code: 'cert_untrusted', detail: '' })).toBe(false)
    expect(needsTrust({ ok: false, code: 'auth_failed', detail: '', cert })).toBe(false)
  })

  it('writes fingerprints in pairs', () => {
    expect(formatFingerprint('ab12cd')).toBe('AB:12:CD')
    expect(formatFingerprint('AB:12:CD')).toBe('AB:12:CD')
  })
})
