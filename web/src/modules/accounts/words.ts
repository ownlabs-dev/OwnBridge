import type { Account, Capabilities, TestPart } from '../../shared/bridge/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { checkText } from '../../shared/servertexts/index.ts'

export function partText(part: TestPart): string {
  switch (part) {
    case 'imap':
      return t({ defaultMessage: 'Incoming mail server' })
    case 'smtp':
      return t({ defaultMessage: 'Outgoing mail server' })
    case 'caldav':
      return t({ defaultMessage: 'Calendars' })
    case 'carddav':
      return t({ defaultMessage: 'Contacts' })
    case 'jmap':
      return t({ defaultMessage: 'Modern mail access' })
    case 'sieve':
      return t({ defaultMessage: 'Out-of-office reply' })
  }
}

// What an account's servers may offer besides mail, in the order shown, with their names for people.
export function capabilityItems(caps: Capabilities | undefined): { key: string; label: string; on: boolean }[] {
  return [
    { key: 'out_of_office', label: t({ defaultMessage: 'Out-of-office reply' }), on: Boolean(caps?.out_of_office) },
    { key: 'shared', label: t({ defaultMessage: 'Shared mailboxes' }), on: Boolean(caps?.shared) },
    { key: 'quota', label: t({ defaultMessage: 'Storage used' }), on: Boolean(caps?.quota) },
  ]
}

// What a test found, in the words of the part: mail folders, calendars or address books.
export function foundText(part: TestPart, count: number): string {
  switch (part) {
    case 'caldav':
      return t({ defaultMessage: 'Signed in and found {count, plural, one {# calendar} other {# calendars}}.' }, { count })
    case 'carddav':
      return t({ defaultMessage: 'Signed in and found {count, plural, one {# address book} other {# address books}}.' }, { count })
    default:
      return t({ defaultMessage: 'Signed in and found {count, plural, one {# folder} other {# folders}}.' }, { count })
  }
}

export type AccountState = { tone: 'positive' | 'warning' | 'neutral'; label: string }

// The state of an account from its last connection test.
export function accountState(account: Pick<Account, 'checked_at' | 'check_code'>): AccountState {
  if (!account.checked_at) return { tone: 'neutral', label: t({ defaultMessage: 'Not tested yet' }) }
  if (!account.check_code) return { tone: 'positive', label: t({ defaultMessage: 'Works' }) }
  return { tone: 'warning', label: t({ defaultMessage: 'Problem' }) }
}

// What went wrong at the last test, in words, or null when nothing did.
export function accountProblem(account: Pick<Account, 'checked_at' | 'check_code'>): string | null {
  if (!account.checked_at || !account.check_code) return null
  return checkText(account.check_code, t({ defaultMessage: 'The last connection test failed.' }))
}
