import { describe, expect, it } from 'vitest'
import { emptyTranscript, reduce, type StoredEvent } from '@/lib/transcript'
import { states } from './states'

const fold = (events: (typeof states)[number]['events']) =>
  events.reduce(
    (t, e, i) =>
      reduce(t, {
        type: 'event',
        event: { seq: i + 1, createdAt: '2026-12-08T12:00:00Z', ...e } satisfies StoredEvent,
      }),
    emptyTranscript,
  )

describe('preview states', () => {
  it('have unique, URL-safe names', () => {
    const names = states.map((s) => s.name)
    expect(new Set(names).size).toBe(names.length)
    for (const n of names) expect(n).toMatch(/^[a-z-]+$/)
  })

  // A fixture the reducer no longer understands would screenshot as a blank
  // thread, so each one must still show what it is named for.
  it.each(states.filter((s) => s.events.length > 0))('$name folds into a transcript', (s) => {
    const t = fold(s.events)
    expect(t.items.length).toBeGreaterThan(0)
  })

  it('show what their names promise', () => {
    const by = (name: string) => fold(states.find((s) => s.name === name)!.events)
    expect(by('working').turnId).not.toBeNull()
    expect(by('conversation').turnId).toBeNull()
    for (const [name, tool] of [
      ['questions', 'AskUserQuestion'],
      ['plan', 'ExitPlanMode'],
      ['permission', 'Bash'],
    ] as const) {
      expect(by(name).items.some((x) => x.kind === 'permission' && x.toolName === tool)).toBe(true)
    }
    expect(
      by('decided').items.some(
        (x) => x.kind === 'permission' && x.decision?.allow === false && x.decision.answers,
      ),
    ).toBe(true)
    expect(by('handoff').items.some((x) => x.kind === 'handoff')).toBe(true)
    expect(by('merge').items.some((x) => x.kind === 'handoff' && x.cardKind === 'merge')).toBe(true)
    for (const [name, status] of [
      ['secret-approval', 'needs_approval'],
      ['secret', 'pending'],
    ] as const) {
      expect(by(name).items.some((x) => x.kind === 'secret' && x.status === status)).toBe(true)
    }
  })
})
