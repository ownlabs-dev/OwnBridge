import { defineMessages, t } from '../../shared/i18n/index.ts'

// What an activity entry's action means. The keys are the actions the server records (src/shared/servertexts/
// actions.json, written by the backend's test); actions.test.ts checks every one is here. One from a newer server
// is shown as the server names it.
export const ACTIONS = defineMessages({
  setup: { defaultMessage: 'Set up OwnBridge' },
  'session.create': { defaultMessage: 'Signed in' },
  'user.password': { defaultMessage: 'Changed the password' },
  'user.password-reset': { defaultMessage: 'The password was reset on the server' },
  'user.create': { defaultMessage: 'Added a person' },
  'user.update': { defaultMessage: 'Changed a person’s role or limits' },
  'user.delete': { defaultMessage: 'Deleted a person' },
  'account.create': { defaultMessage: 'Added an account' },
  'account.update': { defaultMessage: 'Changed an account' },
  'account.delete': { defaultMessage: 'Deleted an account' },
  'space.create': { defaultMessage: 'Created a space' },
  'space.update': { defaultMessage: 'Changed a space' },
  'space.delete': { defaultMessage: 'Deleted a space' },
  'access.create': { defaultMessage: 'Connected a program or created an access key' },
  'access.delete': { defaultMessage: 'Disconnected a program or deleted an access key' },
  'pending.queue': { defaultMessage: 'A program wrote a message that waits for you' },
  'pending.send': { defaultMessage: 'Sent a waiting message' },
  'pending.discard': { defaultMessage: 'Discarded a waiting message' },
})

export function actionText(action: string): string {
  return Object.hasOwn(ACTIONS, action) ? t(ACTIONS[action as keyof typeof ACTIONS]) : action
}
