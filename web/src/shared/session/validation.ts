import { t } from '../i18n/index.ts'

export const PASSWORD_MIN = 10
export const PASSWORD_MAX = 200

export function validatePassword(value: string): string | null {
  if (!value) return t({ defaultMessage: 'Enter a password.' })
  const length = [...value].length
  if (length < PASSWORD_MIN) return t({ defaultMessage: 'Use at least {count} characters.' }, { count: PASSWORD_MIN })
  if (length > PASSWORD_MAX) return t({ defaultMessage: 'Use at most {count} characters.' }, { count: PASSWORD_MAX })
  return null
}

export type PasswordPairErrors = { password?: string; repeat?: string }

export function validatePasswordPair(password: string, repeat: string): PasswordPairErrors {
  const errors: PasswordPairErrors = {}
  const passwordError = validatePassword(password)
  if (passwordError) errors.password = passwordError
  if (!repeat) errors.repeat = t({ defaultMessage: 'Enter the password again.' })
  else if (repeat !== password) errors.repeat = t({ defaultMessage: "The two passwords don't match." })
  return errors
}

const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@.]+$/

// A plausible address; the server has the final say.
export function validateEmail(value: string): string | null {
  const email = value.trim()
  if (!email) return t({ defaultMessage: 'Enter an e-mail address.' })
  if (!EMAIL.test(email)) return t({ defaultMessage: 'Enter a valid e-mail address, like name@example.com.' })
  return null
}
