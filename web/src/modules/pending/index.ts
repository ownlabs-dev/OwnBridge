import { AREA } from '../../shared/areas/index.ts'
import { usePending } from '../../shared/bridge/index.ts'
import { SendIcon } from '../../shared/ui/index.ts'
import type { PanelModule } from '../types.ts'

export const pendingModule: PanelModule = {
  id: 'pending',
  get label() {
    return AREA.pending
  },
  basePath: '/waiting',
  icon: SendIcon,
  page: () => import('./PendingPage.tsx').then((page) => page.PendingPage),
  useCount: () => {
    const pending = usePending()
    return pending.data ? pending.data.length : null
  },
}
