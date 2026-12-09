import { parse, TYPE, type MessageFormatElement } from '@formatjs/icu-messageformat-parser'
import { afterEach, describe, expect, it } from 'vitest'
import de from './lang/de.json'
import en from './lang/en.json'
import { browserLocale } from './locale.ts'
import { setCurrentIntl, t, toMessages, type Catalog } from './messages.ts'

// The arguments a text uses ({name}, {count, plural, …}, <link>…</link>), so a translation can't lose or invent one.
function args(message: string): string[] {
  const out = new Set<string>()
  const walk = (els: MessageFormatElement[]) => {
    for (const el of els) {
      if (el.type === TYPE.literal || el.type === TYPE.pound) continue
      out.add(el.value)
      if (el.type === TYPE.plural || el.type === TYPE.select) for (const o of Object.values(el.options)) walk(o.value)
      if (el.type === TYPE.tag) walk(el.children)
    }
  }
  walk(parse(message))
  return [...out].sort()
}

describe('the German texts', () => {
  const source = en as Catalog
  const german = de as Catalog

  it('translate every text, and only texts that exist', () => {
    const missing = Object.keys(source).filter((id) => !(id in german))
    const extra = Object.keys(german).filter((id) => !(id in source))
    expect({ missing: missing.map((id) => source[id].defaultMessage), extra }).toEqual({ missing: [], extra: [] })
  })

  it('keep the placeholders of the English text', () => {
    const wrong = Object.entries(source)
      .filter(([id]) => id in german)
      .filter(([id, m]) => JSON.stringify(args(m.defaultMessage)) !== JSON.stringify(args(german[id].defaultMessage)))
      .map(([, m]) => m.defaultMessage)
    expect(wrong).toEqual([])
  })
})

describe('t', () => {
  afterEach(() => {
    setCurrentIntl('en', {})
  })

  it('writes the English text, or its translation', () => {
    expect(t({ defaultMessage: 'Language' })).toBe('Language')
    setCurrentIntl('de', toMessages(de as Catalog))
    // The build gave the call the id the catalog has.
    expect(t({ defaultMessage: 'Language' })).toBe('Sprache')
    // Plurals and selects keep the form they are written in, in the build as in the catalog.
    expect(t({ defaultMessage: '{count, plural, one {# message waits} other {# messages wait}}' }, { count: 2 })).toBe('2 Nachrichten warten')
  })
})

describe('browserLocale', () => {
  it('takes the first language OwnBridge has', () => {
    expect(browserLocale(['de-AT', 'en'])).toBe('de')
    expect(browserLocale(['fr', 'de_DE'])).toBe('de')
    expect(browserLocale(['fr', 'es'])).toBe('en')
    expect(browserLocale([])).toBe('en')
  })
})
