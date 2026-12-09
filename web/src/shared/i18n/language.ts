import { createContext, useContext } from 'react'
import type { Locale } from './locale.ts'

// picked: the person chose the language on this page (rather than it coming from the browser or an earlier visit).
export type LanguageContext = { locale: Locale; setLocale: (locale: Locale) => void; picked: boolean }

export const Language = createContext<LanguageContext>({ locale: 'en', setLocale: () => {}, picked: false })

/** The language of the interface and the way to change it (LanguageSwitch). */
export function useLanguage(): LanguageContext {
  return useContext(Language)
}
