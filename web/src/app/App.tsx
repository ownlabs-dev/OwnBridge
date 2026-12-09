import { OverlayHost } from '@ui-sdk/react/overlays'
import { useEffect, useSyncExternalStore } from 'react'
import { t } from '../shared/i18n/index.ts'
import { useRoute } from '../shared/routing/index.ts'
import { getSessionState, loadSession, SessionProvider, subscribeSession } from '../shared/session/index.ts'
import { ErrorState, LoadingState } from '../shared/ui/index.ts'
import { consentId } from './consent.ts'
import { ConsentScreen } from './ConsentScreen.tsx'
import { SetupScreen } from './SetupScreen.tsx'
import { Shell } from './Shell.tsx'
import { SignInScreen } from './SignInScreen.tsx'

function Screen() {
  const state = useSyncExternalStore(subscribeSession, getSessionState)
  const route = useRoute()
  const consent = consentId(route.segments)

  useEffect(() => {
    void loadSession()
  }, [])

  switch (state.status) {
    case 'loading':
      return (
        <div className="gate">
          <LoadingState />
        </div>
      )
    case 'unreachable':
      return (
        <div className="gate">
          <ErrorState title={t({ defaultMessage: 'Can’t open OwnBridge' })} message={state.message} onRetry={() => void loadSession()} />
        </div>
      )
    case 'setup':
      return <SetupScreen />
    case 'signedOut':
      return <SignInScreen notice={state.notice ?? (consent ? t({ defaultMessage: 'Sign in to connect a program to OwnBridge.' }) : null)} />
    case 'signedIn':
      if (consent) return <ConsentScreen id={consent} />
      return (
        <SessionProvider me={state.me}>
          <Shell />
        </SessionProvider>
      )
  }
}

export function App() {
  return (
    <>
      <Screen />
      <OverlayHost />
    </>
  )
}
