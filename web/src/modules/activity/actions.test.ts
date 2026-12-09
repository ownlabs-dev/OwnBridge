import { afterEach, describe, expect, it } from 'vitest'
import de from '../../shared/i18n/lang/de.json'
import { setCurrentIntl, toMessages, type Catalog } from '../../shared/i18n/messages.ts'
import actions from '../../shared/servertexts/actions.json'
import { ACTIONS, actionText } from './actions.ts'

describe('the actions of the activity log', () => {
  afterEach(() => setCurrentIntl('en', {}))

  it('are all worded, and only those the server records', () => {
    expect(Object.keys(ACTIONS).sort()).toEqual([...actions].sort())
  })

  it('have a German text', () => {
    const missing = Object.entries(ACTIONS)
      .filter(([, m]) => !m.id || !(m.id in (de as Catalog)))
      .map(([action]) => action)
    expect(missing).toEqual([])
  })

  it('keep an action it does not know as the server names it', () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    expect(actionText('space.create')).toBe('Einen Bereich angelegt')
    expect(actionText('something.new')).toBe('something.new')
  })
})
