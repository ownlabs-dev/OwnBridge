import { Drawer, DrawerBackdrop, DrawerContent, DrawerTitle, DrawerTrigger } from '@ui-sdk/react/drawer'
import { useEffect, useMemo, useRef, useState } from 'react'
import { modules } from '../modules/registry.ts'
import { ADD, AREA } from '../shared/areas/index.ts'
import { useAccounts, useSpaces } from '../shared/bridge/index.ts'
import { useCurrentPageTitle, useMediaQuery, usePageTitle } from '../shared/hooks/index.ts'
import { t } from '../shared/i18n/index.ts'
import { hrefFor, useRoute } from '../shared/routing/index.ts'
import { useSession } from '../shared/session/index.ts'
import { EmptyState, MailIcon, MenuIcon, PlusIcon, StackIcon } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'
import { ChangePasswordDialog } from './ChangePasswordDialog.tsx'
import { moduleFor, modulesFor } from './modules.ts'
import { ModulePage } from './ModulePage.tsx'
import { Sidebar, type ColumnRow, type SidebarProps } from './sidebar/Sidebar.tsx'
import { accountRows, columnTitle, currentRow, overviewRows, spaceRows } from './sidebar/column.ts'
import './sidebar/sidebar.css'

// After a page is opened, focus goes to its heading, so a screen reader starts there. A page whose code or data
// still loads has none yet: the main area holds focus until the heading appears.
function focusHeading(main: HTMLElement): () => void {
  const place = () => {
    const active = document.activeElement
    if (active !== main && active !== document.body && active !== null) return
    const heading = main.querySelector<HTMLElement>('h1')
    if (heading && !heading.hasAttribute('tabindex')) heading.tabIndex = -1
    if (heading) heading.focus({ preventScroll: true })
    else main.focus({ preventScroll: true })
  }
  main.focus({ preventScroll: true })
  place()
  const observer = new MutationObserver(place)
  observer.observe(main, { childList: true, subtree: true })
  const timer = window.setTimeout(() => observer.disconnect(), 5000)
  return () => {
    observer.disconnect()
    window.clearTimeout(timer)
  }
}

function NotFound() {
  usePageTitle(t({ defaultMessage: 'Page not found' }))
  return (
    <EmptyState
      title={t({ defaultMessage: 'Page not found' })}
      description={t({ defaultMessage: 'This page doesn’t exist.' })}
      action={<a href={hrefFor()}>{t({ defaultMessage: 'Go to the start page' })}</a>}
    />
  )
}

export function Shell() {
  const { me } = useSession()
  const shown = useMemo(() => modulesFor(modules, me.admin), [me.admin])
  const route = useRoute()
  // The start page is the list of spaces.
  const segments = route.segments.length === 0 ? ['spaces'] : route.segments
  const phone = useMediaQuery('(max-width: 760px)')
  const published = useCurrentPageTitle()
  const [menuOpen, setMenuOpen] = useState(false)
  const [changingPassword, setChangingPassword] = useState(false)
  const mainRef = useRef<HTMLElement>(null)
  const firstRender = useRef(true)
  const match = moduleFor(shown, segments)
  const routeKey = segments.join('/') + '?' + route.query.toString()
  const pageTitle = published && published.area === (route.segments[0] ?? '') ? published.title : null
  const area = match?.module.id ?? null

  const spaces = useSpaces()
  const accounts = useAccounts()

  // Following a link in the drawer closes it.
  const [shownRoute, setShownRoute] = useState(routeKey)
  if (shownRoute !== routeKey) {
    setShownRoute(routeKey)
    setMenuOpen(false)
  }

  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false
      return
    }
    const main = mainRef.current
    if (!main) return
    const active = document.activeElement
    if (active && active !== main && main.contains(active)) return
    return focusHeading(main)
  }, [routeKey])

  let rows: ColumnRow[]
  let summary: string
  if (area === 'spaces') {
    rows = spaceRows(spaces.data ?? [], { icon: StackIcon, addIcon: PlusIcon, addLabel: ADD.space })
    summary = spaces.status === 'success' ? t({ defaultMessage: 'Addresses for AI programs' }) : spaces.status === 'error' ? t({ defaultMessage: 'Couldn’t load the spaces' }) : t({ defaultMessage: 'Loading…' })
  } else if (area === 'accounts') {
    rows = accountRows(accounts.data ?? [], { icon: MailIcon, addIcon: PlusIcon, addLabel: ADD.account })
    summary = accounts.status === 'success' ? t({ defaultMessage: 'Your mail accounts' }) : accounts.status === 'error' ? t({ defaultMessage: 'Couldn’t load the accounts' }) : t({ defaultMessage: 'Loading…' })
  } else {
    rows = overviewRows(shown.filter((module) => module.id !== 'spaces' && module.id !== 'accounts'))
    summary = t({ defaultMessage: 'What happens' })
  }

  const sidebar: SidebarProps = {
    areas: shown,
    currentArea: area,
    startHref: hrefFor(),
    column: { title: columnTitle(area, shown) ?? AREA.activity, summary, rows, currentRow: currentRow(rows, segments) },
    onChangePassword: () => setChangingPassword(true),
  }

  return (
    <div className="shell" data-layout={phone ? 'phone' : 'wide'}>
      {phone ? (
        <header className="topbar">
          <Drawer side="left" open={menuOpen} onOpenChange={setMenuOpen}>
            <DrawerTrigger className="topbar-menu" aria-label={t({ defaultMessage: 'Open navigation' })}>
              <MenuIcon />
            </DrawerTrigger>
            <DrawerBackdrop className="nav-drawer-backdrop" />
            <DrawerContent className="nav-drawer">
              <DrawerTitle className="visually-hidden">{t({ defaultMessage: 'Navigation' })}</DrawerTitle>
              <Sidebar {...sidebar} inDrawer />
            </DrawerContent>
          </Drawer>
          <Brand href={hrefFor()} />
          <span className="topbar-context">{pageTitle ?? sidebar.column.title}</span>
        </header>
      ) : (
        <div className="shell-side">
          <Sidebar {...sidebar} />
        </div>
      )}
      <main className="shell-main" ref={mainRef} tabIndex={-1} aria-label={pageTitle ?? undefined}>
        <div className="shell-content">{match ? <ModulePage key={match.module.id} module={match.module} segments={match.rest} /> : <NotFound />}</div>
      </main>
      <ChangePasswordDialog open={changingPassword} onOpenChange={setChangingPassword} />
    </div>
  )
}
