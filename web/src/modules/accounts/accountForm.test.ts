import { describe, expect, it } from 'vitest'
import { emptyForm, formatFingerprint, formOf, needsTrust, testParts, testPassed, tokenNeeded, toInput, validate, withDetected, withoutMovedPins, withSecurity } from './accountForm.ts'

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
    expect(input.jmap).toEqual({ url: 'https://jmap.example.com/.well-known/jmap', token: false })
    expect(input.passwords).toEqual({ imap: 'secret', jmap: 'other' })
    // Turned off, its address and password are not sent.
    const off = toInput({ ...form, protocol: 'imap', jmapPassword: 'other' })
    expect(off.jmap).toEqual({ url: '', token: false })
    expect(off.passwords.jmap).toBeUndefined()
  })

  it('asks for the provider’s access token when its modern mail access takes only that', () => {
    const found = { imap: { host: 'imap.fastmail.com', port: 993, tls: 'tls' as const }, smtp: { host: 'smtp.fastmail.com', port: 465, tls: 'tls' as const }, caldav_url: '', carddav_url: '', source: 'provider' }
    const form = withDetected(
      { ...emptyForm(), address: 'ann@fastmail.com', password: 'app-password' },
      { ...found, jmap_url: 'https://api.fastmail.com/jmap/session', jmap_token: true, jmap_token_url: 'https://app.fastmail.com/settings/security/tokens' },
    )
    expect(form.jmapToken).toBe(true)
    expect(form.jmapTokenUrl).toBe('https://app.fastmail.com/settings/security/tokens')
    expect(tokenNeeded(form)).toBe(true)
    expect(validate(form, true)).toEqual({ jmapPassword: true })
    expect(validate({ ...form, jmapPassword: 'fmu1-token' }, true)).toEqual({})
    expect(toInput({ ...form, jmapPassword: 'fmu1-token' }).passwords).toEqual({ imap: 'app-password', jmap: 'fmu1-token' })
    // Without the modern mail access, the token is not asked for.
    expect(validate({ ...form, protocol: 'imap' }, true)).toEqual({})
    // A provider without the flag keeps the password.
    expect(withDetected(emptyForm(), { ...found, jmap_url: 'https://jmap.example.com/' }).jmapToken).toBe(false)
  })

  it('keeps knowing that the modern mail access takes only an access token', () => {
    const found = { imap: { host: 'imap.fastmail.com', port: 993, tls: 'tls' as const }, smtp: { host: 'smtp.fastmail.com', port: 465, tls: 'tls' as const }, caldav_url: '', carddav_url: '', source: 'provider' }
    const form = withDetected({ ...emptyForm(), address: 'ann@fastmail.com', password: 'pw' }, { ...found, jmap_url: 'https://api.fastmail.com/jmap/session', jmap_token: true })
    expect(toInput(form).jmap).toEqual({ url: 'https://api.fastmail.com/jmap/session', token: true })
    expect(toInput({ ...form, protocol: 'imap' }).jmap).toEqual({ url: '', token: false })
    const server = { host: 'imap.fastmail.com', port: 993, tls: 'tls' as const, user: 'ann@fastmail.com', pinned: false, pin: '' }
    const account = {
      id: 'a1', name: 'Fastmail', address: 'ann@fastmail.com', display_name: '', protocol: 'jmap' as const,
      imap: server, smtp: { ...server, host: 'smtp.fastmail.com', port: 465 },
      dav: { calendar_url: '', contacts_url: '', user: '', pinned: false, pin: '' },
      jmap: { url: 'https://api.fastmail.com/jmap/session', pinned: false, pin: '', token: true },
      has: { imap: true, smtp: false, dav: false, jmap: true }, sent_copy: 'auto' as const,
      sent_folder: '', drafts_folder: '', trash_folder: '', identities: [], created_at: '2026-01-01T00:00:00Z',
      checked_at: null, check_code: '', space_id: 's', space_slug: 's', space_url: '',
    }
    const stored = formOf(account)
    expect(tokenNeeded(stored)).toBe(true)
    // On the account's page the stored token is kept unless a new one is typed.
    expect(validate(stored, false)).toEqual({})
    expect(tokenNeeded(formOf({ ...account, jmap: { ...account.jmap, token: false } }))).toBe(false)
  })

  it('drops a trusted certificate when its server’s address changes', () => {
    const form = {
      ...emptyForm(),
      imap: { host: 'mail.example.com', port: '993', tls: 'tls' as const, user: '' },
      smtp: { host: 'mail.example.com', port: '465', tls: 'tls' as const, user: '' },
      jmapUrl: 'https://mail.example.com/jmap',
      calendar_url: 'https://dav.example.com/cal/',
      pins: { imap: 'aa', smtp: 'bb', jmap: 'cc', dav: 'dd', sieve: 'ee' },
    }
    const moved = withoutMovedPins(form, { ...form, imap: { ...form.imap, host: 'imap.other.example' } })
    // The out-of-office server has no name of its own, so it moves with the incoming one.
    expect(moved.pins).toEqual({ smtp: 'bb', jmap: 'cc', dav: 'dd' })
    expect(withoutMovedPins(form, { ...form, jmapUrl: 'https://jmap.other.example/' }).pins).toEqual({ imap: 'aa', smtp: 'bb', dav: 'dd', sieve: 'ee' })
    expect(withoutMovedPins(form, { ...form, calendar_url: 'https://dav.example.com/other/' })).toEqual({ ...form, calendar_url: 'https://dav.example.com/other/' })
    expect(withoutMovedPins(form, { ...form, smtp: { ...form.smtp, port: '587' } }).pins).toEqual(form.pins)
    expect(withoutMovedPins(form, { ...form, sieveHost: 'sieve.example.com' }).pins).toEqual({ imap: 'aa', smtp: 'bb', jmap: 'cc', dav: 'dd' })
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
