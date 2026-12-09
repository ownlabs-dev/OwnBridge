import { useCallback, useMemo, type ReactNode } from 'react'
import { useMutation, wentThrough } from '../query/index.ts'
import { SessionContext, type Session } from './context.ts'
import { loadSession, signOutNow } from './store.ts'
import type { Me } from './types.ts'

export function SessionProvider({ me, children }: { me: Me; children: ReactNode }) {
  // mutateAsync keeps the same function across renders, so the callback below stays stable.
  const { mutateAsync: signOutHere } = useMutation({ mutationFn: signOutNow, meta: { errorToast: true, changesNoData: true } })

  const signOut = useCallback(async () => {
    if (await wentThrough(signOutHere())) window.location.hash = ''
  }, [signOutHere])

  const value = useMemo<Session>(() => ({ me, refresh: () => loadSession(), signOut }), [me, signOut])
  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}
