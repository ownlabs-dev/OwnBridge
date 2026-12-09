import { AREA } from '../../shared/areas/index.ts'
import { ActivityIcon } from '../../shared/ui/index.ts'
import type { PanelModule } from '../types.ts'

export const activityModule: PanelModule = {
  id: 'activity',
  get label() {
    return AREA.activity
  },
  basePath: '/activity',
  icon: ActivityIcon,
  page: () => import('./ActivityPage.tsx').then((page) => page.ActivityPage),
}
