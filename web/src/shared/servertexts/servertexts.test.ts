import { parse, TYPE, type MessageFormatElement } from '@formatjs/icu-messageformat-parser'
import type { MessageDescriptor } from 'react-intl'
import { afterEach, describe, expect, it } from 'vitest'
import de from '../i18n/lang/de.json'
import { setCurrentIntl, toMessages, type Catalog } from '../i18n/messages.ts'
import apiTexts from './api.json'
import checkTexts from './checks.json'
import { API_ERRORS, CHECK_TEXTS, checkText, paramsOf, serverText } from './index.ts'

function args(message: string): string[] {
  const out = new Set<string>()
  const walk = (els: MessageFormatElement[]) => {
    for (const el of els) {
      if (el.type === TYPE.literal || el.type === TYPE.pound) continue
      out.add(el.value)
      if (el.type === TYPE.plural || el.type === TYPE.select) for (const o of Object.values(el.options)) walk(o.value)
    }
  }
  walk(parse(message, { ignoreTag: true }))
  return [...out].sort()
}

// The lists hold every code the server sends, with its English text: internal/control's TestServerTexts writes
// them from the backend's code (go test ./internal/control -run TestServerTexts -update-texts).
describe.each([
  ['the web API errors', apiTexts as Record<string, string>, API_ERRORS],
  ['the connection tests', checkTexts as Record<string, string>, CHECK_TEXTS],
])('the codes of %s', (_, texts, messages: Record<string, MessageDescriptor>) => {
  it('are all worded, and only those', () => {
    expect(Object.keys(messages).sort()).toEqual(Object.keys(texts).sort())
  })

  it('keep the values of the server text', () => {
    const wrong = Object.entries(texts).filter(
      ([code, text]) => code in messages && JSON.stringify(args(String(messages[code].defaultMessage))) !== JSON.stringify(args(text)),
    )
    expect(wrong).toEqual([])
  })

  it('have a German text', () => {
    const german = de as Catalog
    const missing = Object.entries(messages).filter(([, m]) => !m.id || !(m.id in german)).map(([code]) => code)
    expect(missing).toEqual([])
  })
})

describe('serverText', () => {
  afterEach(() => setCurrentIntl('en', {}))

  it('words a known code in the chosen language, with its values', () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    expect(serverText(API_ERRORS, 'slug_reserved', { slug: 'api' }, 'English')).toBe('„api“ ist reserviert. Wähle einen anderen Adressteil.')
    // The field an error is about is worded too; one the web doesn't know stays as the server names it.
    expect(serverText(API_ERRORS, 'port_invalid', { field: 'imap' }, 'English')).toBe('Posteingangsserver: Der Port muss zwischen 1 und 65535 liegen.')
    expect(serverText(API_ERRORS, 'field_required', { field: 'colour' }, 'English')).toBe('colour: Das muss ausgefüllt sein.')
    expect(serverText(API_ERRORS, 'limit_reached', { what: 'spaces', max: '3' }, 'English')).toBe('Du hast dein Limit für Bereiche erreicht (3). Bitte einen Admin, es zu erhöhen.')
    expect(checkText('auth', 'English')).toBe('Der Server hat den Benutzernamen oder das Passwort nicht angenommen.')
  })

  it("keeps the server's text for a code it doesn't know", () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    expect(serverText(API_ERRORS, 'something_new', {}, 'Something new')).toBe('Something new')
    expect(serverText(API_ERRORS, '', {}, 'No code')).toBe('No code')
    expect(checkText('new_check', 'A new check failed')).toBe('A new check failed')
  })

  it('takes only string values from the answer', () => {
    expect(paramsOf({ a: 'b', c: 1, d: null })).toEqual({ a: 'b' })
    expect(paramsOf(['a'])).toEqual({})
    expect(paramsOf('x')).toEqual({})
  })
})
