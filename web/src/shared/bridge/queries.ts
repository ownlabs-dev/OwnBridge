import { useQuery } from '../query/index.ts'
import { accountsKey, listAccounts, listPending, listSpaces, PENDING_POLL_MS, pendingKey, spacesKey } from './api.ts'

// Lists several areas show (the sidebar, the pages): one hook each, so they share one load.

export function useAccounts() {
  return useQuery({ queryKey: accountsKey, queryFn: listAccounts })
}

export function useSpaces() {
  return useQuery({ queryKey: spacesKey, queryFn: listSpaces })
}

// The messages waiting for a person to send or discard them, looked at again every half minute.
export function usePending() {
  return useQuery({ queryKey: pendingKey, queryFn: listPending, refetchInterval: PENDING_POLL_MS })
}
