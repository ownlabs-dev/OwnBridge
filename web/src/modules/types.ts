import type { ComponentType } from 'react'

export type ModuleProps = {
  // The rest of the address after the area (#/spaces/<id> → ['<id>']).
  segments: string[]
}

export type PanelModule = {
  id: string
  // The area's name from AREA (src/shared/areas): sidebar entry and page title.
  label: string
  basePath: string
  icon: ComponentType
  // Only for admins: others neither see nor open it.
  adminOnly?: boolean
  // Loads the page on demand, so its code stays out of the first download.
  page: () => Promise<ComponentType<ModuleProps>>
  // A number shown next to the area in the sidebar (a hook: it may load data), null for none.
  useCount?: () => number | null
}
