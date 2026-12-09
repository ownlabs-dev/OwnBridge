import type { ComponentType } from 'react'
import type { PanelModule } from '../../modules/types.ts'
import type { Account, Space } from '../../shared/bridge/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import type { ColumnRow } from './Sidebar.tsx'

type Icons = { icon: ComponentType; addIcon: ComponentType; addLabel: string }

// The rows of the sidebar's column for the area that is open.

export function columnTitle(area: string | null, modules: PanelModule[]): string | null {
  if (area === 'spaces' || area === 'accounts') return modules.find((module) => module.id === area)?.label ?? null
  return t({ defaultMessage: 'Overview' })
}

// The spaces, "All accounts" first, then the person's own by name; the space of one account is on its page.
export function spaceRows(spaces: Space[], icons: Icons): ColumnRow[] {
  const listed = spaces
    .filter((space) => space.kind !== 'account')
    .sort((a, b) => (a.kind === 'all' ? -1 : b.kind === 'all' ? 1 : a.name.localeCompare(b.name)))
  return [
    ...listed.map((space) => ({ key: `space:${space.id}`, label: space.name, hint: `/${space.slug}`, href: hrefFor('spaces', space.id), icon: icons.icon })),
    { key: 'space:new', label: icons.addLabel, href: hrefFor('spaces', 'new'), icon: icons.addIcon },
  ]
}

export function accountRows(accounts: Account[], icons: Icons): ColumnRow[] {
  return [
    ...accounts.map((account): ColumnRow => {
      const status = !account.checked_at ? undefined : account.check_code ? 'attention' : 'live'
      return {
        key: `account:${account.id}`,
        label: account.name,
        hint: account.name !== account.address ? account.address : undefined,
        href: hrefFor('accounts', account.id),
        icon: icons.icon,
        status,
        statusText: status === 'attention' ? t({ defaultMessage: 'has a problem' }) : status === 'live' ? t({ defaultMessage: 'works' }) : undefined,
      }
    }),
    { key: 'account:new', label: icons.addLabel, href: hrefFor('accounts', 'new'), icon: icons.addIcon },
  ]
}

// The other areas, each one row with its number.
export function overviewRows(modules: PanelModule[]): ColumnRow[] {
  return modules.map((module) => ({ key: `area:${module.id}`, label: module.label, href: `#${module.basePath}`, icon: module.icon, useCount: module.useCount }))
}

// The row of the page that is open: a space or account and its sub-pages, or an area.
export function currentRow(rows: ColumnRow[], segments: string[]): string | null {
  const [area, item] = segments
  const keys = [area === 'spaces' && item ? `space:${item}` : null, area === 'accounts' && item ? `account:${item}` : null]
  for (const key of keys) if (key && rows.some((row) => row.key === key)) return key
  const areaRow = rows.find((row) => row.href === `#/${area}`)
  return areaRow?.key ?? null
}
