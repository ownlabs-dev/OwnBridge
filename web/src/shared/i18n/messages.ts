import { createIntl, createIntlCache, type IntlShape, type MessageDescriptor } from 'react-intl'
import { SOURCE_LOCALE, type Locale } from './locale.ts'

// A catalog as extracted (lang/en.json) or translated (lang/de.json): id → the text and a note for translators.
export type Catalog = Record<string, { defaultMessage: string; description?: string }>

export type Messages = Record<string, string>

/** The texts of a language: none for English (the texts in the code), the German catalog loaded on demand. */
export async function loadMessages(locale: Locale): Promise<Messages> {
  if (locale === SOURCE_LOCALE) return {}
  const catalog = (await import('./lang/de.json')).default as Catalog
  return toMessages(catalog)
}

export function toMessages(catalog: Catalog): Messages {
  return Object.fromEntries(Object.entries(catalog).map(([id, m]) => [id, m.defaultMessage]))
}

const cache = createIntlCache()

function makeIntl(locale: Locale, messages: Messages): IntlShape {
  return createIntl(
    {
      locale,
      defaultLocale: SOURCE_LOCALE,
      messages,
      // A missing translation shows the English text; that is no error worth a log line in the browser.
      onError: (error) => {
        if (error.code !== 'MISSING_TRANSLATION' && import.meta.env?.DEV) console.error(error)
      },
    },
    cache,
  )
}

let current: IntlShape = makeIntl(SOURCE_LOCALE, {})

/** Makes locale with messages the language t() uses; I18nProvider calls it before rendering. */
export function setCurrentIntl(locale: Locale, messages: Messages): IntlShape {
  current = makeIntl(locale, messages)
  return current
}

export function currentIntl(): IntlShape {
  return current
}

/**
 * t translates a text: t({ defaultMessage: 'Delete {name}?' }, { name }). The text is written in the call, in
 * English (the build gives it its id), with a `description` for translators when the text alone is ambiguous.
 * It works in components and in plain functions alike, since the interface is drawn again when the language
 * changes.
 */
export function t(descriptor: MessageDescriptor, values?: Record<string, string | number | boolean | null | undefined | Date>): string {
  return current.formatMessage(descriptor, values as Record<string, string | number>)
}

/**
 * inSentence is a label as it reads inside a sentence: lower case in English ("Copy user name"), unchanged in
 * German, where nouns keep their capital ("Benutzername kopieren").
 */
export function inSentence(label: string): string {
  return current.locale === 'en' ? label.toLowerCase() : label
}
