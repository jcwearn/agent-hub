import { describe, expect, it } from 'vitest'
import { relativeTime } from './time'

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
