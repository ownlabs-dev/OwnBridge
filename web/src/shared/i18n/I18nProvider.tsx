import { useEffect, useState, type ReactNode } from 'react'
import { RawIntlProvider } from 'react-intl'
import { Language } from './language.ts'
import { initialLocale, storeLocale, type Locale } from './locale.ts'
import { currentIntl, loadMessages, setCurrentIntl } from './messages.ts'

/**
 * I18nProvider puts the interface in the chosen language. Until the German texts are loaded (a moment, the first
 * time), nothing is drawn; should they fail to load, the English texts are used. Changing the language draws the
 * whole interface again.
 */
export function I18nProvider({ children }: { children: ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(initialLocale)
  const [ready, setReady] = useState<Locale | null>(locale === 'en' ? 'en' : null)
  const [picked, setPicked] = useState(false)

  useEffect(() => {
    let current = true
    loadMessages(locale)
      .catch(() => ({}))
      .then((messages) => {
        if (!current) return
        setCurrentIntl(locale, messages)
        document.documentElement.lang = locale
        setReady(locale)
      })
    return () => {
      current = false
    }
  }, [locale])

  function setLocale(next: Locale) {
    storeLocale(next)
    setPicked(true)
    setLocaleState(next)
  }

  if (ready === null) return null
  return (
    <Language.Provider value={{ locale: ready, setLocale, picked }}>
      <RawIntlProvider key={ready} value={currentIntl()}>
        {children}
      </RawIntlProvider>
    </Language.Provider>
  )
}
