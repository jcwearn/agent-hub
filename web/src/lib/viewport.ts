// Fitting the app to the part of the screen the user can see. On a phone the
// on-screen keyboard covers the bottom of the page, and iOS scrolls the whole
// page to show the focused box; sizing the app to the visual viewport keeps
// the message box just above the keyboard and leaves the page nothing to
// scroll.
import { useEffect, useState } from 'react'

export interface Viewport {
  height: number
  /** How far the browser scrolled the page to show the focused box. */
  top: number
}

/** The visual viewport, or null where there is none or the page is pinch-
 * zoomed (then the layout must not shrink to the zoomed area). */
export function useVisualViewport(): Viewport | null {
  const [vp, setVp] = useState<Viewport | null>(null)
  useEffect(() => {
    const v = window.visualViewport
    if (!v) return
    const update = () =>
      setVp(Math.abs(v.scale - 1) < 0.01 ? { height: v.height, top: v.offsetTop } : null)
    update()
    v.addEventListener('resize', update)
    v.addEventListener('scroll', update)
    return () => {
      v.removeEventListener('resize', update)
      v.removeEventListener('scroll', update)
    }
  }, [])
  return vp
}

/** How far the chat must scroll one way before the header follows. */
export const SCROLL_SLOP = 12

/**
 * Whether the header hides after a scroll from `from` to `to`: hidden going
 * down through the chat (towards newer messages), shown going back up or near
 * the top. A move smaller than SCROLL_SLOP changes nothing (null).
 */
export function headerHiddenAfter(from: number, to: number): boolean | null {
  if (to < SCROLL_SLOP * 4) return false
  if (Math.abs(to - from) < SCROLL_SLOP) return null
  return to > from
}
