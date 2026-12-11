import type { Mode } from './api'

/** Permission modes, as Claude Code names them. */
export const MODES: { value: Mode; label: string }[] = [
  { value: 'default', label: 'Ask before edits' },
  { value: 'acceptEdits', label: 'Accept edits' },
  { value: 'auto', label: 'Auto mode' },
  { value: 'plan', label: 'Plan mode' },
]

/** The mode after this one in the picker's order, wrapping round; Shift+Tab
 * in the message box steps through them. */
export function nextMode(mode: string): Mode {
  const i = MODES.findIndex((m) => m.value === mode)
  return MODES[(i + 1) % MODES.length].value
}
