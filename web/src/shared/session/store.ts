import { ApiError, errorMessage, request, setUnauthorizedHandler } from '../api/index.ts'
import type { Me } from './types.ts'
import { t } from '../i18n/index.ts'

export type SessionState =
  | { status: 'loading' }
  | { status: 'unreachable'; message: string }
  | { status: 'setup' }
  | { status: 'signedOut'; notice: string | null }
  | { status: 'signedIn'; me: Me }

export const signedOutNotice = () => t({ defaultMessage: 'You were signed out. Sign in again to continue where you left off.' })
export const passwordChangedNotice = () => t({ defaultMessage: 'Your password was changed. Sign in with the new one.' })

const listeners = new Set<() => void>()
let state: SessionState = { status: 'loading' }

function update(next: SessionState) {
  state = next
  listeners.forEach((listener) => listener())
}

export function getSessionState(): SessionState {
  return state
}

export function subscribeSession(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

function fetchMe(): Promise<Me> {
  return request<Me>('/me', { silentUnauthorized: true })
}

// Asks who is signed in; without a session, whether the first person still has to be set up.
export async function loadSession(notice: string | null = null): Promise<void> {
  try {
    const me = await fetchMe()
    update({ status: 'signedIn', me })
  } catch (error) {
    let failure = error
    if (error instanceof ApiError && error.status === 401) {
      try {
        const setup = await request<{ needed: boolean }>('/setup', { silentUnauthorized: true })
        update(setup.needed ? { status: 'setup' } : { status: 'signedOut', notice })
        return
      } catch (setupError) {
        failure = setupError
      }
    }
    if (state.status === 'loading' || state.status === 'unreachable') {
      update({ status: 'unreachable', message: errorMessage(failure) })
    }
  }
}

export async function signIn(email: string, password: string): Promise<void> {
  await request<unknown>('/auth/signin', { method: 'POST', body: { email, password }, silentUnauthorized: true })
  update({ status: 'signedIn', me: await fetchMe() })
}

// Updates the signed-in person as shown, e.g. after saving the language.
export function updateMe(changes: Partial<Me>) {
  if (state.status === 'signedIn') update({ ...state, me: { ...state.me, ...changes } })
}

// Saves the interface's language for the signed-in person.
export async function saveLanguage(language: string): Promise<void> {
  await request<unknown>('/me', { method: 'PATCH', body: { language }, changesNoData: true })
  updateMe({ language })
}

// Creates the first admin with the one-time code from the server's log and signs them in.
export async function completeSetup(code: string, email: string, password: string): Promise<void> {
  await request<unknown>('/setup', { method: 'POST', body: { code, email, password }, silentUnauthorized: true })
  update({ status: 'signedIn', me: await fetchMe() })
}

export async function signOutNow(): Promise<void> {
  await request<void>('/auth/signout', { method: 'POST', silentUnauthorized: true, changesNoData: true })
  update({ status: 'signedOut', notice: null })
}

export function endSession() {
  if (state.status !== 'signedIn') return
  update({ status: 'signedOut', notice: signedOutNotice() })
}

export async function changePassword(current: string, next: string): Promise<void> {
  try {
    await request<void>('/me/password', { method: 'POST', body: { current, new: next }, silentUnauthorized: true })
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      // A 401 here can mean a wrong current password or an ended session; ask which.
      try {
        await fetchMe()
      } catch (meError) {
        if (meError instanceof ApiError && meError.status === 401) endSession()
      }
    }
    throw error
  }
}

setUnauthorizedHandler(endSession)
