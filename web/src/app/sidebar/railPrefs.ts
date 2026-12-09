import { useSyncExternalStore } from 'react'

// What the person chose for the sidebar's rail on this browser: whether names show next to the tiles.
export type RailPrefs = {
  expanded: boolean
}

export const PREFS_KEY = 'ownbridge.sidebar.v1'

export const DEFAULT_PREFS: RailPrefs = { expanded: false }

export function parsePrefs(raw: string | null): RailPrefs {
  if (!raw) return DEFAULT_PREFS
  try {
    const value: unknown = JSON.parse(raw)
    if (!value || typeof value !== 'object') return DEFAULT_PREFS
    return { expanded: (value as Record<string, unknown>).expanded === true }
  } catch {
    return DEFAULT_PREFS
  }
}

export function withExpanded(prefs: RailPrefs, expanded: boolean): RailPrefs {
  return { ...prefs, expanded }
}

function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage
  } catch {
    return null
  }
}

const listeners = new Set<() => void>()
let cachedRaw: string | null | undefined
let cached: RailPrefs = DEFAULT_PREFS

function readRaw(): string | null {
  try {
    return storage()?.getItem(PREFS_KEY) ?? null
  } catch {
    return null
  }
}

export function readPrefs(): RailPrefs {
  const raw = readRaw()
  if (raw !== cachedRaw) {
    cachedRaw = raw
    cached = parsePrefs(raw)
  }
  return cached
}

export function updatePrefs(change: (prefs: RailPrefs) => RailPrefs) {
  const next = change(readPrefs())
  try {
    storage()?.setItem(PREFS_KEY, JSON.stringify(next))
  } catch {
    // Storage may be refused (private windows, full quota); the choice then lasts until reload.
  }
  cachedRaw = readRaw()
  cached = next
  listeners.forEach((listener) => listener())
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  const onStorage = (event: StorageEvent) => {
    if (event.key === PREFS_KEY || event.key === null) listener()
  }
  window.addEventListener('storage', onStorage)
  return () => {
    listeners.delete(listener)
    window.removeEventListener('storage', onStorage)
  }
}

export function useRailPrefs(): RailPrefs {
  return useSyncExternalStore(subscribe, readPrefs, () => DEFAULT_PREFS)
}
