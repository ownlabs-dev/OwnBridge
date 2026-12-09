import type { Level } from '../bridge/index.ts'
import { t } from '../i18n/index.ts'
import type { RightKey, SendMode } from './rights.ts'

// The rights in words. Functions, so each read is in the current language.

export function rightText(key: RightKey): string {
  switch (key) {
    case 'read':
      return t({ defaultMessage: 'Read mail' })
    case 'drafts':
      return t({ defaultMessage: 'Write drafts' })
    case 'organise':
      return t({ defaultMessage: 'Organise mail' })
    case 'send_allowlist':
      return t({ defaultMessage: 'Send to allowed recipients' })
    case 'send_anyone':
      return t({ defaultMessage: 'Send to anyone' })
    case 'confirm':
      return t({ defaultMessage: 'Asks you before sending' })
    case 'calendar_read':
      return t({ defaultMessage: 'Read calendars' })
    case 'calendar_write':
      return t({ defaultMessage: 'Change calendars' })
    case 'contacts_read':
      return t({ defaultMessage: 'Read contacts' })
    case 'contacts_write':
      return t({ defaultMessage: 'Change contacts' })
  }
}

export function sendModeText(mode: SendMode): string {
  switch (mode) {
    case 'off':
      return t({ defaultMessage: 'Off', description: 'Sending mail: not allowed' })
    case 'allowlist':
      return t({ defaultMessage: 'Only to allowed recipients' })
    case 'anyone':
      return t({ defaultMessage: 'To anyone' })
  }
}

export function levelText(level: Level): string {
  switch (level) {
    case 'none':
      return t({ defaultMessage: 'None', description: 'Calendars or contacts: no access' })
    case 'read':
      return t({ defaultMessage: 'Read', description: 'Calendars or contacts: may only read' })
    case 'write':
      return t({ defaultMessage: 'Read and change', description: 'Calendars or contacts: may read and change' })
  }
}
