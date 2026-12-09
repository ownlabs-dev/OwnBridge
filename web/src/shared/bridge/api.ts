import { encodeSegment, request } from '../api/index.ts'
import type {
  Access,
  Account,
  AccountInput,
  ActivityEntry,
  ConsentRequest,
  Detected,
  NewAccess,
  Pending,
  Space,
  SpaceAccount,
  SpaceInput,
  TestInput,
  TestResults,
  User,
  UserUpdate,
} from './types.ts'

// Loaders and changes of OwnBridge's web API, with the query keys that belong to them: one key always means
// the same loader.

export const accountsKey = ['accounts'] as const
export const accountKey = (id: string) => ['accounts', id] as const
export const spacesKey = ['spaces'] as const
export const spaceKey = (id: string) => ['spaces', id] as const
export const accessesKey = (spaceId: string) => ['spaces', spaceId, 'accesses'] as const
export const pendingKey = ['pending'] as const
export const activityKey = (limit: number) => ['activity', limit] as const
export const usersKey = ['users'] as const
export const consentKey = (id: string) => ['consent', id] as const

// How often the waiting messages are looked at again (their count is in the sidebar).
export const PENDING_POLL_MS = 30_000

const seg = encodeSegment

export const listAccounts = () => request<Account[]>('/accounts')
export const getAccount = (id: string) => request<Account>(`/accounts/${seg(id)}`)
export const createAccount = (input: AccountInput & { spaces: string[] }) => request<Account>('/accounts', { method: 'POST', body: input })
export const updateAccount = (id: string, input: Partial<AccountInput>) =>
  request<Account>(`/accounts/${seg(id)}`, { method: 'PATCH', body: input })
export const deleteAccount = (id: string) => request<void>(`/accounts/${seg(id)}`, { method: 'DELETE' })
export const detectSettings = (address: string) => request<Detected>('/autodetect', { method: 'POST', body: { address }, changesNoData: true })
// Tests a connection: with the fields of a form, or with id (and what changed) to test a stored account. A test of
// a stored account is kept as its last test, so the pages load it again.
export const testAccount = (input: TestInput) =>
  request<TestResults>('/accounts/test', { method: 'POST', body: input, changesNoData: !input.id })

export const listSpaces = () => request<Space[]>('/spaces')
export const getSpace = (id: string) => request<Space>(`/spaces/${seg(id)}`)
export const createSpace = (input: { name: string; slug?: string; accounts: SpaceAccount[] }) =>
  request<Space>('/spaces', { method: 'POST', body: input })
export const updateSpace = (id: string, input: SpaceInput) => request<Space>(`/spaces/${seg(id)}`, { method: 'PATCH', body: input })
export const deleteSpace = (id: string) => request<void>(`/spaces/${seg(id)}`, { method: 'DELETE' })

export const listAccesses = (spaceId: string) => request<Access[]>(`/spaces/${seg(spaceId)}/accesses`)
export const createAccess = (spaceId: string, input: NewAccess) =>
  request<{ access: Access; token: string }>(`/spaces/${seg(spaceId)}/accesses`, { method: 'POST', body: input })
export const deleteAccess = (id: string) => request<void>(`/accesses/${seg(id)}`, { method: 'DELETE' })

export const listPending = () => request<Pending[]>('/pending')
export const sendPending = (id: string) => request<unknown>(`/pending/${seg(id)}/send`, { method: 'POST' })
export const discardPending = (id: string) => request<unknown>(`/pending/${seg(id)}/discard`, { method: 'POST' })

export const listActivity = (limit: number) => request<ActivityEntry[]>(`/activity?limit=${limit}`)

export const listUsers = () => request<User[]>('/users')
export const createUser = (input: { email: string; password: string; admin: boolean }) =>
  request<User>('/users', { method: 'POST', body: input })
export const updateUser = (id: string, input: UserUpdate) => request<User>(`/users/${seg(id)}`, { method: 'PATCH', body: input })
export const deleteUser = (id: string) => request<void>(`/users/${seg(id)}`, { method: 'DELETE' })

export const getConsent = (id: string) => request<ConsentRequest>(`/oauth/requests/${seg(id)}`)
export const answerConsent = (id: string, answer: { approve: boolean; read_only: boolean; no_send: boolean }) =>
  request<{ redirect: string }>(`/oauth/requests/${seg(id)}`, { method: 'POST', body: answer, changesNoData: true })
