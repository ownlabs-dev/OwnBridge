import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DEFAULT_PREFS, parsePrefs, PREFS_KEY, readPrefs, updatePrefs, withExpanded } from './railPrefs.ts'

class MemoryStorage {
  items = new Map<string, string>()
  getItem(key: string) {
    return this.items.get(key) ?? null
  }
  setItem(key: string, value: string) {
    this.items.set(key, value)
  }
  removeItem(key: string) {
    this.items.delete(key)
  }
}

describe('reading the choice', () => {
  it('reads stored choices defensively', () => {
    expect(parsePrefs(null)).toEqual(DEFAULT_PREFS)
    expect(parsePrefs('not json')).toEqual(DEFAULT_PREFS)
    expect(parsePrefs('[1]')).toEqual(DEFAULT_PREFS)
    expect(parsePrefs('{"expanded":"yes"}')).toEqual({ expanded: false })
    expect(parsePrefs('{"expanded":true,"tiles":{"a.com":"icon"}}')).toEqual({ expanded: true })
  })
})

describe('stored in the browser', () => {
  let storage: MemoryStorage
  beforeEach(() => {
    storage = new MemoryStorage()
    vi.stubGlobal('localStorage', storage)
  })
  afterEach(() => vi.unstubAllGlobals())

  it('persists the expanded rail and reads it back after a reload', () => {
    expect(readPrefs().expanded).toBe(false)
    updatePrefs((prefs) => withExpanded(prefs, !prefs.expanded))
    expect(JSON.parse(storage.getItem(PREFS_KEY)!).expanded).toBe(true)

    const reloaded = new MemoryStorage()
    reloaded.setItem(PREFS_KEY, storage.getItem(PREFS_KEY)!)
    vi.stubGlobal('localStorage', reloaded)
    expect(readPrefs().expanded).toBe(true)
    updatePrefs((prefs) => withExpanded(prefs, !prefs.expanded))
    expect(readPrefs().expanded).toBe(false)
  })

  it('keeps the choice for the page when storage refuses it', () => {
    vi.stubGlobal('localStorage', {
      getItem: () => null,
      setItem: () => {
        throw new Error('quota')
      },
    })
    updatePrefs((prefs) => withExpanded(prefs, true))
    expect(readPrefs().expanded).toBe(true)
  })
})
