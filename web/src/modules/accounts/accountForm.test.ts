import { describe, expect, it } from 'vitest'
import { emptyForm, formatFingerprint, needsTrust, testParts, testPassed, toInput, validate, withDetected, withSecurity } from './accountForm.ts'

describe('the account form', () => {
  it('takes the settings found for an address', () => {
    const form = withDetected(
      { ...emptyForm(), address: 'ann@example.com' },
      { imap: { host: 'imap.example.com', port: 993, tls: 'tls' }, smtp: { host: 'smtp.example.com', port: 587, tls: 'starttls' }, caldav_url: 'https://dav.example.com/cal', carddav_url: '', source: 'builtin' },
    )
    expect(form.imap).toMatchObject({ host: 'imap.example.com', port: '993', tls: 'tls' })
    expect(form.smtp).toMatchObject({ host: 'smtp.example.com', port: '587', tls: 'starttls' })
    expect(form.dav).toBe(true)
    expect(form.protocol).toBe('imap')
  })

  it('uses the modern mail access when the provider announces one', () => {
    const form = withDetected(
      { ...emptyForm(), address: 'ann@example.com' },
      { imap: { host: 'imap.example.com', port: 993, tls: 'tls' }, smtp: { host: 'smtp.example.com', port: 465, tls: 'tls' }, caldav_url: '', carddav_url: '', jmap_url: 'https://jmap.example.com/.well-known/jmap', source: 'builtin' },
    )
    expect(form.protocol).toBe('jmap')
    expect(form.jmapUrl).toBe('https://jmap.example.com/.well-known/jmap')
    const input = toInput({ ...form, password: 'secret', jmapPassword: 'other' })
    expect(input.protocol).toBe('jmap')
    expect(input.jmap).toEqual({ url: 'https://jmap.example.com/.well-known/jmap' })
    expect(input.passwords).toEqual({ imap: 'secret', jmap: 'other' })
    // Turned off, its address and password are not sent.
    const off = toInput({ ...form, protocol: 'imap', jmapPassword: 'other' })
    expect(off.jmap).toEqual({ url: '' })
    expect(off.passwords.jmap).toBeUndefined()
  })

  it('moves a default port along with the kind of security, but not one typed by hand', () => {
    expect(withSecurity({ host: 'x', port: '465', tls: 'tls', user: '' }, 'smtp', 'starttls').port).toBe('587')
    expect(withSecurity({ host: 'x', port: '2525', tls: 'tls', user: '' }, 'smtp', 'starttls').port).toBe('2525')
  })

  it('names what is missing', () => {
    expect(validate(emptyForm(), true)).toEqual({ address: true, password: true, imapHost: true, smtpHost: true })
    const filled = { ...emptyForm(), address: 'ann@example.com', imap: { host: 'imap.x.de', port: '993', tls: 'tls' as const, user: '' }, smtp: { host: 'smtp.x.de', port: '0', tls: 'tls' as const, user: '' } }
    expect(validate(filled, false)).toEqual({ smtpPort: true })
    const fine = { ...filled, smtp: { ...filled.smtp, port: '465' } }
    expect(validate({ ...fine, protocol: 'jmap', jmapUrl: 'http://jmap.x.de' }, false)).toEqual({ jmapUrl: true })
    expect(validate({ ...fine, sieveHost: 'not a host', sievePort: '99999' }, false)).toEqual({ sieveHost: true, sievePort: true })
    expect(toInput({ ...fine, sieveHost: ' sieve.x.de ', sievePort: '4190' }).sieve).toEqual({ host: 'sieve.x.de', port: 4190 })
    expect(toInput(fine).sieve).toEqual({ host: '', port: 0 })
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

  it('does not need the out-of-office server, nor the modern mail access unless the mail goes through it', () => {
    const failed = { ok: false, code: 'connect', detail: '' }
    expect(testPassed({ imap: ok, smtp: ok, sieve: failed, jmap: failed })).toBe(true)
    expect(testPassed({ imap: ok, smtp: ok, jmap: failed }, 'jmap')).toBe(false)
    expect(testPassed({ imap: ok, smtp: ok, jmap: ok, sieve: failed }, 'jmap')).toBe(true)
    expect(testParts({ imap: ok, smtp: ok, jmap: ok, sieve: failed })).toEqual(['jmap', 'imap', 'smtp', 'sieve'])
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
