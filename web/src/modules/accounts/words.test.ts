import { describe, expect, it } from 'vitest'
import { foundText } from './words.ts'

describe('what a connection test found', () => {
  it('names what each part has', () => {
    expect(foundText('imap', 12)).toBe('Signed in and found 12 folders.')
    expect(foundText('caldav', 1)).toBe('Signed in and found 1 calendar.')
    expect(foundText('carddav', 2)).toBe('Signed in and found 2 address books.')
  })
})
