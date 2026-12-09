import type { Space } from '../../shared/bridge/index.ts'

// The spaces shown in the list: "All accounts" first, then the person's own, by name. The space of a single
// account belongs on that account's page.
export function listedSpaces(spaces: Space[]): Space[] {
  return spaces
    .filter((space) => space.kind !== 'account')
    .sort((a, b) => (a.kind === 'all' ? -1 : b.kind === 'all' ? 1 : a.name.localeCompare(b.name)))
}
