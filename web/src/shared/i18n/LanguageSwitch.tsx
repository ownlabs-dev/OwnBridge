import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { useLanguage } from './language.ts'
import { LOCALE_LABELS, LOCALES, isLocale } from './locale.ts'
import { t } from './messages.ts'

/** LanguageSwitch changes the language of the interface; the choice is kept in this browser. */
export function LanguageSwitch() {
  const { locale, setLocale } = useLanguage()
  return (
    <Select value={locale} onValueChange={(value) => isLocale(value) && setLocale(value)}>
      <SelectTrigger className="language-switch" aria-label={t({ defaultMessage: 'Language' })}>
        <SelectValue>{LOCALE_LABELS[locale]}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {LOCALES.map((l) => (
          <SelectItem key={l} value={l} lang={l}>
            {LOCALE_LABELS[l]}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
