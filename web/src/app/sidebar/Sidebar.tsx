import { Button } from '@ui-sdk/react/button'
import {
  Menu,
  MenuContent,
  MenuGroup,
  MenuGroupLabel,
  MenuItem,
  MenuItemIcon,
  MenuItemIndicator,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuTrigger,
} from '@ui-sdk/react/menu'
import { NavigationMenu, NavigationMenuItem, NavigationMenuLink, NavigationMenuLinkIcon, NavigationMenuList } from '@ui-sdk/react/navigation-menu'
import { useShortcut, useShortcutHint } from '@ui-sdk/react/shortcuts'
import { createTooltipController, Tooltip, TooltipContent, TooltipTrigger } from '@ui-sdk/react/tooltip'
import { useCallback, useId, useState, type ComponentType, type ReactElement, type ReactNode } from 'react'
import type { PanelModule } from '../../modules/types.ts'
import { isLocale, LOCALE_LABELS, LOCALES, t, useKeepLanguage, useLanguage } from '../../shared/i18n/index.ts'
import { saveLanguage, useSession } from '../../shared/session/index.ts'
import { KeyIcon, PanelCollapseIcon, PanelExpandIcon, SignOutIcon } from '../../shared/ui/index.ts'
import { BrandMark } from '../Brand.tsx'
import { updatePrefs, useRailPrefs, withExpanded } from './railPrefs.ts'

type Tip = { title: string; detail?: string; shortcut?: string }

// A row of the column: a space, an account, or an area.
export type ColumnRow = {
  key: string
  label: string
  href: string
  icon: ComponentType
  hint?: string
  // A dot after the label: works, or needs attention.
  status?: 'live' | 'attention'
  statusText?: string
  // A number loaded by the area itself.
  useCount?: () => number | null
}

export type SidebarProps = {
  areas: PanelModule[]
  currentArea: string | null
  column: { title: string; summary: string; rows: ColumnRow[]; currentRow: string | null }
  startHref: string
  onChangePassword: () => void
  // The phone drawer always shows names next to the tiles.
  inDrawer?: boolean
}

const EXPAND_SHORTCUT = '['

// The shared tooltip keeps the payload it opened with, so the names toggle passes this marker and the content
// shows the toggle's current text.
const NAMES_TOGGLE: Tip = { title: '' }

function TipTrigger({ tips, tip, render, children }: { tips: ReturnType<typeof createTooltipController<Tip>>; tip: Tip; render: ReactElement; children: ReactNode }) {
  return (
    <TooltipTrigger controller={tips} payload={tip} render={render}>
      {children}
    </TooltipTrigger>
  )
}

function accountInitials(email: string): string {
  const name = email.split('@')[0] ?? ''
  const parts = name.split(/[._-]+/).filter(Boolean)
  const letters = parts.length >= 2 ? parts[0][0] + parts[1][0] : name.slice(0, 2)
  return letters.toUpperCase() || '?'
}

// The number on an area's tile (the waiting messages), loaded by the area.
function TileCount({ useCount }: { useCount: () => number | null }) {
  const count = useCount()
  if (!count) return null
  return (
    <span className="tile-badge" aria-hidden="true">
      {count > 99 ? '99+' : count}
    </span>
  )
}

// The label of an area's tile for screen readers, with its number.
function AreaLink({ area, current, tips }: { area: PanelModule; current: boolean; tips: ReturnType<typeof createTooltipController<Tip>> }) {
  const count = area.useCount?.() ?? null
  const label = count ? t({ defaultMessage: '{area}, {count}', description: 'An area in the sidebar with its number, like Waiting messages, 2' }, { area: area.label, count }) : area.label
  return (
    <TipTrigger tips={tips} tip={{ title: area.label }} render={<NavigationMenuLink href={`#${area.basePath}`} current={current} aria-label={label} className="tile" data-kind="entry" />}>
      <span className="tile-face">
        <area.icon />
        {area.useCount ? <TileCount useCount={area.useCount} /> : null}
      </span>
      <span className="tile-label" aria-hidden="true">
        {area.label}
      </span>
    </TipTrigger>
  )
}

function Rail({ areas, currentArea, startHref, onChangePassword, inDrawer = false }: SidebarProps) {
  const [tips] = useState(() => createTooltipController<Tip>())
  const { me, signOut } = useSession()
  const { locale, setLocale } = useLanguage()
  // The language chosen here is kept for the person on the server too.
  useKeepLanguage(inDrawer ? undefined : me.language, saveLanguage)
  const prefs = useRailPrefs()
  const railId = useId()
  const expanded = inDrawer || prefs.expanded
  const toggle = useCallback(() => updatePrefs((current) => withExpanded(current, !current.expanded)), [])
  useShortcut(inDrawer ? null : EXPAND_SHORTCUT, toggle, { description: t({ defaultMessage: 'Show or hide names in the sidebar' }) })
  const hint = useShortcutHint(EXPAND_SHORTCUT)
  const namesTip: Tip = { title: expanded ? t({ defaultMessage: 'Hide names' }) : t({ defaultMessage: 'Show names' }), shortcut: hint.text }

  return (
    <div className="rail" id={railId} data-expanded={expanded ? '' : undefined}>
      {inDrawer ? null : (
        <a className="rail-brand" href={startHref} aria-label={t({ defaultMessage: 'OwnBridge, start page' })}>
          <span className="rail-brand-face">
            <BrandMark />
          </span>
          <span className="brand-name rail-brand-name" aria-hidden="true">
            OwnBridge
          </span>
        </a>
      )}
      <div className="rail-scroll">
        <NavigationMenu aria-label={t({ defaultMessage: 'Areas' })} orientation="vertical" className="rail-nav">
          <NavigationMenuList>
            {areas.map((area) => (
              <NavigationMenuItem key={area.id}>
                <AreaLink area={area} current={currentArea === area.id} tips={tips} />
              </NavigationMenuItem>
            ))}
          </NavigationMenuList>
        </NavigationMenu>
      </div>

      <div className="rail-bottom">
        <Menu>
          <TipTrigger
            tips={tips}
            tip={{ title: me.email, detail: t({ defaultMessage: 'Your account' }) }}
            render={<MenuTrigger className="tile" data-kind="account" aria-label={t({ defaultMessage: 'Account of {email}' }, { email: me.email })} />}
          >
            <span className="tile-face">
              <span aria-hidden="true">{accountInitials(me.email)}</span>
            </span>
            <span className="tile-label" aria-hidden="true">
              {me.email}
            </span>
          </TipTrigger>
          <MenuContent side="right" align="end">
            <MenuGroup>
              <MenuGroupLabel>{me.email}</MenuGroupLabel>
              <MenuItem onSelect={onChangePassword}>
                <MenuItemIcon>
                  <KeyIcon />
                </MenuItemIcon>
                {t({ defaultMessage: 'Change password' })}
              </MenuItem>
            </MenuGroup>
            <MenuSeparator />
            <MenuRadioGroup name="language" value={locale} onValueChange={(value) => isLocale(value) && setLocale(value)}>
              <MenuGroupLabel>{t({ defaultMessage: 'Language' })}</MenuGroupLabel>
              {LOCALES.map((l) => (
                <MenuRadioItem key={l} value={l} lang={l}>
                  <MenuItemIndicator />
                  {LOCALE_LABELS[l]}
                </MenuRadioItem>
              ))}
            </MenuRadioGroup>
            <MenuSeparator />
            <MenuItem onSelect={signOut}>
              <MenuItemIcon>
                <SignOutIcon />
              </MenuItemIcon>
              {t({ defaultMessage: 'Sign out' })}
            </MenuItem>
          </MenuContent>
        </Menu>

        {inDrawer ? null : (
          <TipTrigger
            tips={tips}
            tip={NAMES_TOGGLE}
            render={<Button className="tile" data-kind="toggle" aria-expanded={expanded} aria-controls={railId} aria-keyshortcuts={hint.ariaKeyshortcuts} onClick={toggle} />}
          >
            <span className="tile-face">{expanded ? <PanelCollapseIcon /> : <PanelExpandIcon />}</span>
            <span className="tile-label">{expanded ? t({ defaultMessage: 'Hide names' }) : t({ defaultMessage: 'Show names' })}</span>
          </TipTrigger>
        )}
      </div>

      <Tooltip controller={tips}>
        <TooltipContent<Tip> side="right" sideOffset={10} className="rail-tip">
          {(state) => {
            const tip = state.payload === NAMES_TOGGLE ? namesTip : state.payload
            return tip ? (
              <>
                <span className="rail-tip-title">
                  {tip.title}
                  {tip.shortcut ? (
                    <kbd className="rail-tip-key" aria-hidden="true">
                      {tip.shortcut}
                    </kbd>
                  ) : null}
                </span>
                {tip.detail ? <span className="rail-tip-detail">{tip.detail}</span> : null}
              </>
            ) : null
          }}
        </TooltipContent>
      </Tooltip>
    </div>
  )
}

function RowCount({ useCount }: { useCount: () => number | null }) {
  const count = useCount()
  return count === null ? null : <span className="nav-row-count">{count}</span>
}

function Row({ row, current }: { row: ColumnRow; current: boolean }) {
  return (
    <NavigationMenuItem>
      <NavigationMenuLink href={row.href} current={current} className="nav-row">
        <NavigationMenuLinkIcon>
          <row.icon />
        </NavigationMenuLinkIcon>
        <span className="nav-row-text">
          {/* The commas between the parts are read, not shown. They end the text before them: each part is
              its own box, so a comma of its own would be read with a space before it ("All accounts , /all"). */}
          <span className="nav-row-label">
            {row.label}
            {row.hint || row.statusText ? <span className="spoken-only">,</span> : null}
          </span>
          {row.hint ? (
            <span className="nav-row-hint">
              {row.hint}
              {row.statusText ? <span className="spoken-only">,</span> : null}
            </span>
          ) : null}
        </span>
        {row.useCount ? <RowCount useCount={row.useCount} /> : null}
        {row.status ? (
          <>
            <span className="nav-row-dot" data-status={row.status} aria-hidden="true" />
            <span className="visually-hidden">{row.statusText}</span>
          </>
        ) : null}
      </NavigationMenuLink>
    </NavigationMenuItem>
  )
}

function Column({ column }: SidebarProps) {
  const { me } = useSession()
  return (
    <div className="column">
      <header className="column-head">
        <h2 className="column-title">{column.title}</h2>
        <span className="column-summary">{column.summary}</span>
      </header>
      <div className="column-scroll">
        <NavigationMenu aria-label={t({ defaultMessage: 'Pages of {title}' }, { title: column.title })} orientation="vertical" className="column-nav">
          <NavigationMenuList>
            {column.rows.map((row) => (
              <Row key={row.key} row={row} current={column.currentRow === row.key} />
            ))}
          </NavigationMenuList>
        </NavigationMenu>
      </div>
      <footer className="column-status">
        <span className="column-status-dot" aria-hidden="true" />
        <span>{t({ defaultMessage: 'Signed in as {email}' }, { email: me.email })}</span>
      </footer>
    </div>
  )
}

export function Sidebar(props: SidebarProps) {
  return (
    <div className="sidebar" data-in-drawer={props.inDrawer ? '' : undefined}>
      <Rail {...props} />
      <Column {...props} />
    </div>
  )
}
