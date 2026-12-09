import { AREA } from '../../shared/areas/index.ts'
import { MailIcon } from '../../shared/ui/index.ts'
import type { PanelModule } from '../types.ts'

export const accountsModule: PanelModule = {
  id: 'accounts',
  get label() {
    return AREA.accounts
  },
  basePath: '/accounts',
  icon: MailIcon,
  page: () => import('./AccountsPage.tsx').then((page) => page.AccountsPage),
}
