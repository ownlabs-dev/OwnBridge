import { ApiError, errorMessage } from '../api/index.ts'
import { t } from '../i18n/index.ts'

export function signInErrorMessage(error: unknown): string {
  if (error instanceof ApiError && error.status === 401) {
    return t({ defaultMessage: "That e-mail address and password don't match. Check them and try again." })
  }
  return errorMessage(error)
}
