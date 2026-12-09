import type { MessageDescriptor } from 'react-intl'
import { t } from '../i18n/index.ts'
import { CHECK_TEXTS } from './checks.ts'

export { API_ERRORS } from './api.ts'
export { CHECK_TEXTS } from './checks.ts'

// Texts the server sends carry a stable code and named values besides their English text. The
// web words a code it knows in the person's language; for one it doesn't know (a newer server), the English text
// stays.

/** The named values of an answer, only those that are strings (the answer is untrusted). */
export function paramsOf(value: unknown): Record<string, string> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
  return Object.fromEntries(Object.entries(value).filter((e): e is [string, string] => typeof e[1] === 'string'))
}

/** serverText words code with params from messages, or returns fallback (the server's English text) for a code that isn't there. */
export function serverText(
  messages: Record<string, MessageDescriptor>,
  code: string,
  params: Record<string, string>,
  fallback: string,
): string {
  if (!code || !Object.hasOwn(messages, code)) return fallback
  return t(messages[code], params)
}

/** checkText words the code of a connection test, or returns fallback for one it doesn't know. */
export function checkText(code: string, fallback: string): string {
  return serverText(CHECK_TEXTS, code, {}, fallback)
}
