import { describe, expect, it } from 'vitest'
import { nextMode } from './modes'

describe('nextMode', () => {
  it('steps through the modes in the picker order and wraps', () => {
    expect(nextMode('default')).toBe('acceptEdits')
    expect(nextMode('acceptEdits')).toBe('auto')
    expect(nextMode('auto')).toBe('plan')
    expect(nextMode('plan')).toBe('default')
  })

  it('starts over from an unknown mode', () => {
    expect(nextMode('bypassPermissions')).toBe('default')
  })
})
