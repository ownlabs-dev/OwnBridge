// The language of the interface: English (the language the texts are written in) or German. A choice made with
// the switch is kept in the browser; without one, the browser's languages decide.

export const LOCALES = ['en', 'de'] as const
export type Locale = (typeof LOCALES)[number]

/** The language the texts in the code are written in. */
export const SOURCE_LOCALE: Locale = 'en'

/** Names of the languages in their own language, for the switch. */
export const LOCALE_LABELS: Record<Locale, string> = { en: 'English', de: 'Deutsch' }

const STORAGE_KEY = 'ownbridge.language'

export function isLocale(value: unknown): value is Locale {
  return typeof value === 'string' && (LOCALES as readonly string[]).includes(value)
}

/** The first of the browser's languages OwnBridge has, else English. */
export function browserLocale(languages: readonly string[]): Locale {
  for (const tag of languages) {
    const base = tag.toLowerCase().replace('_', '-').split('-')[0]
    if (isLocale(base)) return base
  }
  return SOURCE_LOCALE
}

export function storedLocale(): Locale | null {
  try {
    const v = window.localStorage.getItem(STORAGE_KEY)
    return isLocale(v) ? v : null
  } catch {
    return null
  }
}

export function storeLocale(locale: Locale) {
  try {
    window.localStorage.setItem(STORAGE_KEY, locale)
  } catch {
    // Without storage the choice lasts until the page is left.
  }
}

/** The language to start with: the one chosen, else the browser's. */
export function initialLocale(): Locale {
  if (typeof window === 'undefined') return SOURCE_LOCALE
  return storedLocale() ?? browserLocale(window.navigator.languages ?? [window.navigator.language])
}
