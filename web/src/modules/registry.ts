import { accountsModule } from './accounts/index.ts'
import { activityModule } from './activity/index.ts'
import { pendingModule } from './pending/index.ts'
import { peopleModule } from './people/index.ts'
import { spacesModule } from './spaces/index.ts'
import type { PanelModule } from './types.ts'

// The areas in the order the sidebar shows them.
export const modules: PanelModule[] = [spacesModule, accountsModule, pendingModule, activityModule, peopleModule]
