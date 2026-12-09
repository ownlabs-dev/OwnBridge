import { useEffect, useRef } from 'react'
import { useLanguage } from './language.ts'
import type { Locale } from './locale.ts'

/**
 * useKeepLanguage keeps the language of the signed-in person on the server, for the mails it writes to them
 * (internal/lang). saved is what the server has: "" before anything was saved, undefined when the server doesn't
 * know languages (an older version), and then nothing is sent. It sends the interface's language when the server has
 * none yet, and the one the person picks on this page; a language from the browser alone never replaces one saved
 * from another device.
 */
export function useKeepLanguage(saved: string | undefined, save: (locale: Locale) => Promise<unknown>) {
  const { locale, picked } = useLanguage()
  const sent = useRef<string | null>(null)
  useEffect(() => {
    if (!shouldSave(saved, locale, picked, sent.current)) return
    sent.current = locale
    save(locale).catch(() => {
      sent.current = null
    })
  }, [saved, locale, picked, save])
}

/** shouldSave tells whether locale goes to the server (see useKeepLanguage); sent is what this page sent last. */
export function shouldSave(saved: string | undefined, locale: Locale, picked: boolean, sent: string | null): boolean {
  if (saved === undefined || saved === locale || sent === locale) return false
  return saved === '' || picked
}
