import { defineMessages, t } from '../../shared/i18n/index.ts'

// What an activity entry's action means, for the actions the server is known to record. Others are shown as the
// server names them.
const ACTIONS = defineMessages({
  sign_in: { defaultMessage: 'Signed in' },
  sign_out: { defaultMessage: 'Signed out' },
  password_changed: { defaultMessage: 'Changed the password' },
  user_created: { defaultMessage: 'Added a person' },
  user_deleted: { defaultMessage: 'Deleted a person' },
  account_created: { defaultMessage: 'Added an account' },
  account_changed: { defaultMessage: 'Changed an account' },
  account_deleted: { defaultMessage: 'Deleted an account' },
  space_created: { defaultMessage: 'Created a space' },
  space_changed: { defaultMessage: 'Changed a space' },
  space_deleted: { defaultMessage: 'Deleted a space' },
  access_created: { defaultMessage: 'Created an access key' },
  access_deleted: { defaultMessage: 'Removed a connected program' },
  oauth_connected: { defaultMessage: 'Connected a program' },
  message_sent: { defaultMessage: 'Sent a message' },
  message_queued: { defaultMessage: 'Put a message aside to ask you' },
  message_discarded: { defaultMessage: 'Discarded a message' },
})

export function actionText(action: string): string {
  const key = action.replace(/[.\s-]/g, '_')
  return Object.hasOwn(ACTIONS, key) ? t(ACTIONS[key as keyof typeof ACTIONS]) : action
}
