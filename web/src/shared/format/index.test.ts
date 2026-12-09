import { describe, expect, it } from 'vitest'
import { formatBytes, formatDate, formatDateTime, formatTime, formatWeekday, formatWeekdayTime } from './index.ts'

// Saturday 2 December 2028, 18:05 in UTC.
const AT = '2028-12-02T18:05:00Z'
const UTC = { timeZone: 'UTC' }

describe('dates and times follow the locale', () => {
  it('in a German browser', () => {
    const de = { locale: 'de-DE', ...UTC }
    expect(formatDate(AT, de)).toBe('02.12.2028')
    expect(formatDateTime(AT, de)).toBe('02.12.2028, 18:05')
    expect(formatTime(AT, de)).toBe('18:05')
    expect(formatWeekday(AT, de)).toMatch(/^Sa/)
    expect(formatWeekdayTime(AT, de)).toBe('Sa., 18:05')
  })

  it('in an American browser', () => {
    const us = { locale: 'en-US', ...UTC }
    expect(formatDate(AT, us)).toBe('Dec 2, 2028')
    expect(formatDateTime(AT, us)).toBe('Dec 2, 2028, 6:05 PM')
    expect(formatTime(AT, us)).toBe('6:05 PM')
    expect(formatWeekday(AT, us)).toBe('Sat')
    expect(formatWeekdayTime(AT, us)).toBe('Sat 6:05 PM')
  })

  it('in a British browser, with 24 hours but English words', () => {
    const gb = { locale: 'en-GB', ...UTC }
    expect(formatDate(AT, gb)).toBe('2 Dec 2028')
    expect(formatTime(AT, gb)).toBe('18:05')
    expect(formatWeekdayTime(AT, gb)).toBe('Sat 18:05')
  })

  it('writes a morning hour the same with and without the day', () => {
    const morning = '2028-12-02T06:05:00Z'
    for (const locale of ['de-DE', 'en-US', 'en-GB', 'fr-FR']) {
      const time = formatTime(morning, { locale, ...UTC })
      expect(formatWeekdayTime(morning, { locale, ...UTC }).endsWith(time)).toBe(true)
    }
  })

  it('in the time zone it is given', () => {
    expect(formatTime(AT, { locale: 'de-DE', timeZone: 'Europe/Berlin' })).toBe('19:05')
  })

  it('takes a Date as well as a string', () => {
    expect(formatDate(new Date(AT), { locale: 'de-DE', ...UTC })).toBe('02.12.2028')
  })

  it('says so when the date cannot be read', () => {
    expect(formatDate('not a date')).toBe('Unknown date')
    expect(formatTime('')).toBe('Unknown date')
  })

  it('takes whole seconds since 1970, as the server keeps them', () => {
    expect(formatDateTime(Date.parse(AT) / 1000, { locale: 'de-DE', ...UTC })).toBe('02.12.2028, 18:05')
  })
})

describe('sizes', () => {
  it('rounds to a unit a person can take in', () => {
    expect(formatBytes(820, { locale: 'en-US' })).toBe('820 byte')
    expect(formatBytes(12_345, { locale: 'en-US' })).toBe('12 kB')
    expect(formatBytes(3_400_000, { locale: 'en-US' })).toBe('3.4 MB')
    expect(formatBytes(3_400_000, { locale: 'de-DE' })).toBe('3,4 MB')
  })
})
