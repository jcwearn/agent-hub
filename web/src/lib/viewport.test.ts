import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useVisualViewport } from './viewport'

describe('useVisualViewport', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('follows the visual viewport, and lets go when pinch-zoomed', () => {
    const listeners: Record<string, () => void> = {}
    const v = {
      height: 800,
      offsetTop: 0,
      scale: 1,
      addEventListener: (k: string, f: () => void) => (listeners[k] = f),
      removeEventListener: vi.fn(),
    }
    vi.stubGlobal('visualViewport', v)
    const { result, unmount } = renderHook(() => useVisualViewport())
    expect(result.current).toEqual({ height: 800, top: 0 })

    // The keyboard opens and iOS scrolls the page to the box.
    act(() => {
      v.height = 450
      v.offsetTop = 120
      listeners.resize()
    })
    expect(result.current).toEqual({ height: 450, top: 120 })

    act(() => {
      v.scale = 2
      listeners.resize()
    })
    expect(result.current).toBeNull()
    unmount()
    expect(v.removeEventListener).toHaveBeenCalledTimes(2)
  })
})
