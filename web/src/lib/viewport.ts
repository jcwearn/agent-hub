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
