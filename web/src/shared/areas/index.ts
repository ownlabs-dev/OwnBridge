import { t } from '../i18n/index.ts'

// The names of OwnBridge's areas. The sidebar, page titles and links in text all use these, so an area is
// called the same everywhere (rules in web/AGENTS.md). Getters, so each read is in the current language.
export const AREA = {
  get spaces() {
    return t({ defaultMessage: 'Spaces' })
  },
  get accounts() {
    return t({ defaultMessage: 'Accounts' })
  },
  get pending() {
    return t({ defaultMessage: 'Waiting messages' })
  },
  get activity() {
    return t({ defaultMessage: 'Activity' })
  },
  get people() {
    return t({ defaultMessage: 'People' })
  },
}

// What the buttons that create something say.
export const ADD = {
  get account() {
    return t({ defaultMessage: 'Add account' })
  },
  get space() {
    return t({ defaultMessage: 'Create space' })
  },
  get accessKey() {
    return t({ defaultMessage: 'Create access key' })
  },
  get person() {
    return t({ defaultMessage: 'Add person' })
  },
}
