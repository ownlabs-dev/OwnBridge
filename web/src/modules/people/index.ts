import { AREA } from '../../shared/areas/index.ts'
import { PeopleIcon } from '../../shared/ui/index.ts'
import type { PanelModule } from '../types.ts'

export const peopleModule: PanelModule = {
  id: 'people',
  get label() {
    return AREA.people
  },
  basePath: '/people',
  icon: PeopleIcon,
  adminOnly: true,
  page: () => import('./PeoplePage.tsx').then((page) => page.PeoplePage),
}
