import { describe, expect, it } from 'vitest'
import { dayOf, relativeTime } from './time'

const now = new Date('2026-12-07T12:00:00Z')
const ago = (seconds: number) => new Date(now.getTime() - seconds * 1000).toISOString()

describe('relativeTime', () => {
  it.each([
    [10, 'just now'],
    [120, '2m ago'],
    [3 * 3600, '3h ago'],
    [26 * 3600, 'yesterday'],
    [10 * 24 * 3600, 'last wk.'],
  ])('%is ago reads %s', (seconds, want) => {
    expect(relativeTime(ago(seconds), now)).toBe(want)
  })
})

describe('dayOf', () => {
  // Local times, so the test holds in any time zone.
  const at = (d: number, h: number) => new Date(2026, 11, d, h).toISOString()
  const noon = new Date(2026, 11, 8, 12)

  it('groups by calendar day, not by 24-hour spans', () => {
    expect(dayOf(at(8, 0), noon)).toBe('Today')
    expect(dayOf(at(7, 23), noon)).toBe('Yesterday')
    expect(dayOf(at(7, 0), noon)).toBe('Yesterday')
    expect(dayOf(at(6, 23), noon)).toBe('Earlier')
  })
})
