import { t } from '../i18n/index.ts'

// Dates and times follow the browser's locale (a German browser gets 02.12.2028 and 18:00, an
// American one Dec 2, 2028 and 6:00 PM), everywhere in the interface: format them only through
// these helpers, never with a fixed locale. The words around them are in the interface's language
// (src/shared/i18n). Tests pass a locale and a time zone.
export type DateFormatOptions = { locale?: string; timeZone?: string }

// A moment as the API sends it: RFC 3339 text, or whole seconds since 1970.
export type When = string | number | Date

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(style: Intl.DateTimeFormatOptions, { locale, timeZone }: DateFormatOptions = {}): Intl.DateTimeFormat {
  const key = JSON.stringify([locale ?? '', timeZone ?? '', style])
  let found = formatters.get(key)
  if (!found) {
    found = new Intl.DateTimeFormat(locale, { ...style, timeZone })
    formatters.set(key, found)
  }
  return found
}

// The hour as the locale writes it in a short time (6:00 PM, 18:00, 06:00), for formats that add
// a weekday and so cannot use timeStyle.
function shortTime(options?: DateFormatOptions): Intl.DateTimeFormatOptions {
  const twelve = formatter({ timeStyle: 'short' }, options).resolvedOptions().hour12
  return { hour: twelve ? 'numeric' : '2-digit', minute: '2-digit' }
}

function parse(value: When): Date | null {
  const date = value instanceof Date ? value : typeof value === 'number' ? new Date(value * 1000) : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

function format(value: When, style: Intl.DateTimeFormatOptions, options?: DateFormatOptions): string {
  const date = parse(value)
  return date ? formatter(style, options).format(date) : t({ defaultMessage: 'Unknown date' })
}

/** Date and time: "Dec 2, 2028, 6:00 PM", "02.12.2028, 18:00". */
export function formatDateTime(value: When, options?: DateFormatOptions): string {
  return format(value, { dateStyle: 'medium', timeStyle: 'short' }, options)
}

/** The date alone: "Dec 2, 2028", "02.12.2028". */
export function formatDate(value: When, options?: DateFormatOptions): string {
  return format(value, { dateStyle: 'medium' }, options)
}

/** The time alone: "6:00 PM", "18:00". */
export function formatTime(value: When, options?: DateFormatOptions): string {
  return format(value, { timeStyle: 'short' }, options)
}

/** The day's short name: "Tue", "Di.". */
export function formatWeekday(value: When, options?: DateFormatOptions): string {
  return format(value, { weekday: 'short' }, options)
}

/** The day's short name and the time: "Tue 6:00 PM", "Di., 18:00". */
export function formatWeekdayTime(value: When, options?: DateFormatOptions): string {
  return format(value, { weekday: 'short', ...shortTime(options) }, options)
}

export function isoTimestamp(value: When): string | undefined {
  return parse(value)?.toISOString()
}

/** Whether the moment is in the past (now: for tests). */
export function isPast(value: When, now: Date = new Date()): boolean {
  const date = parse(value)
  return date !== null && date.getTime() <= now.getTime()
}

/** A size in bytes, rounded to what a person can take in: "820 byte", "12 kB", "3.4 MB". */
export function formatBytes(bytes: number, { locale }: { locale?: string } = {}): string {
  const units: [string, number][] = [
    ['byte', 1],
    ['kilobyte', 1e3],
    ['megabyte', 1e6],
    ['gigabyte', 1e9],
  ]
  let [unit, size] = units[0]
  for (const [u, s] of units) if (bytes >= s) [unit, size] = [u, s]
  const value = bytes / size
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'short', maximumFractionDigits: value < 10 && size > 1 ? 1 : 0 }).format(value)
}
