import type { PanelModule } from '../modules/types.ts'

// The areas the person may open: People only for admins.
export function modulesFor(modules: PanelModule[], admin: boolean): PanelModule[] {
  return admin ? modules : modules.filter((module) => !module.adminOnly)
}

export function moduleFor(modules: PanelModule[], segments: string[]): { module: PanelModule; rest: string[] } | null {
  const [first, ...rest] = segments
  const module = modules.find((candidate) => candidate.basePath.replace(/^\//, '') === first)
  return module ? { module, rest } : null
}
