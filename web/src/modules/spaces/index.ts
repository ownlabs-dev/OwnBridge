import { AREA } from '../../shared/areas/index.ts'
import { StackIcon } from '../../shared/ui/index.ts'
import type { PanelModule } from '../types.ts'

export const spacesModule: PanelModule = {
  id: 'spaces',
  get label() {
    return AREA.spaces
  },
  basePath: '/spaces',
  icon: StackIcon,
  page: () => import('./SpacesPage.tsx').then((page) => page.SpacesPage),
}
