import { describe, expect, it } from 'vitest'
import { shouldSave } from './keepLanguage.ts'

describe('shouldSave', () => {
  it('saves the language when the server has none, and what the person picks', () => {
    expect(shouldSave('', 'de', false, null)).toBe(true)
    expect(shouldSave('en', 'de', true, null)).toBe(true)
  })

  it("keeps a language saved elsewhere when this browser's comes only from its settings", () => {
    expect(shouldSave('de', 'en', false, null)).toBe(false)
  })

  it('sends nothing to a server without languages, nothing it has, nothing twice', () => {
    expect(shouldSave(undefined, 'de', true, null)).toBe(false)
    expect(shouldSave('de', 'de', true, null)).toBe(false)
    expect(shouldSave('en', 'de', true, 'de')).toBe(false)
  })
})
