import { t } from '../i18n/index.ts'
import { API_ERRORS, paramsOf, serverText } from '../servertexts/index.ts'

const BASE_PATH = '/api'

export class ApiError extends Error {
  status: number
  /** Machine-readable reason the server gave, if any (e.g. "hand_written_filters"). */
  code: string
  /** The whole answer, for the few errors that carry more (e.g. "uses" with "in_use"); untrusted. */
  body: unknown

  constructor(status: number, message: string, code = '', body: unknown = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.body = body
  }
}

let unauthorizedHandler: (() => void) | null = null
const changeListeners = new Set<() => void>()

export function setUnauthorizedHandler(handler: (() => void) | null) {
  unauthorizedHandler = handler
}

// Runs after every request that changed something, so overviews like the sidebar can refresh.
export function onDataChange(listener: () => void): () => void {
  changeListeners.add(listener)
  return () => {
    changeListeners.delete(listener)
  }
}

export type RequestOptions = {
  method?: string
  body?: unknown
  rawBody?: Blob
  signal?: AbortSignal
  silentUnauthorized?: boolean
  // For a change that alters no data shown on the pages (signing out): the listeners of onDataChange
  // aren't told, so nothing loads again just before the session is gone.
  changesNoData?: boolean
}

const offlineMessage = () => t({ defaultMessage: "Can't reach OwnBridge. Check your connection and try again." })

export function fallbackMessage(status: number): string {
  if (status === 401) return t({ defaultMessage: 'Please sign in to continue.' })
  if (status === 403) return t({ defaultMessage: "You're not allowed to do that." })
  if (status === 404) return t({ defaultMessage: "That doesn't exist (anymore)." })
  if (status === 429) return t({ defaultMessage: 'Too many attempts. Wait a moment and try again.' })
  if (status === 413) return t({ defaultMessage: 'That file is too large.' })
  if (status >= 500) return t({ defaultMessage: 'Something went wrong on the server. Try again in a moment.' })
  return t({ defaultMessage: "The request didn't go through (status {status})." }, { status })
}

async function readError(response: Response): Promise<ApiError> {
  let message = ''
  let code = ''
  let body: unknown = null
  try {
    const data: unknown = await response.json()
    body = data
    if (data && typeof data === 'object' && 'error' in data && typeof data.error === 'string') {
      message = data.error.trim()
    }
    if (data && typeof data === 'object' && 'code' in data && typeof data.code === 'string') {
      code = data.code
      // A code the web knows is worded in the person's language; else the server's English text stays.
      if (message) message = serverText(API_ERRORS, code, paramsOf('params' in data ? data.params : null), message)
    }
  } catch {
    // Body was empty or not JSON; fall back to a generic message.
  }
  return new ApiError(response.status, message || fallbackMessage(response.status), code, body)
}

export async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET'
  const headers: Record<string, string> = {}
  if (method !== 'GET') headers['X-Ownbridge-Request'] = '1'

  let body: BodyInit | undefined
  if (options.rawBody) {
    headers['Content-Type'] = 'application/octet-stream'
    body = options.rawBody
  } else if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(options.body)
  }

  let response: Response
  try {
    response = await fetch(BASE_PATH + path, {
      method,
      headers,
      credentials: 'same-origin',
      body,
      signal: options.signal,
    })
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error
    throw new ApiError(0, offlineMessage())
  }

  const changed = () => {
    if (method !== 'GET' && !options.changesNoData) changeListeners.forEach((listener) => listener())
  }
  if (!response.ok) {
    const error = await readError(response)
    if (isSavedButNotApplied(error)) changed()
    if (error.status === 401 && !options.silentUnauthorized) unauthorizedHandler?.()
    throw error
  }
  changed()
  let data: T
  if (response.status === 204) {
    data = undefined as T
  } else {
    try {
      data = (await response.json()) as T
    } catch {
      throw new ApiError(response.status, fallbackMessage(500))
    }
  }
  return data
}

export function isUnauthorized(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401
}

// The change is saved, only something outside hasn't caught up. The server marks it with a code: a 502
// without it is an outside service (like a mail server) that failed, and nothing changed.
export function isSavedButNotApplied(error: unknown): boolean {
  return error instanceof ApiError && error.status === 502 && error.code === 'not_applied'
}

export function isNotFound(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message
  return t({ defaultMessage: 'Something went wrong. Try again.' })
}
