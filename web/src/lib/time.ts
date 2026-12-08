const units: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 24 * 3600],
  ['month', 30 * 24 * 3600],
  ['week', 7 * 24 * 3600],
  ['day', 24 * 3600],
  ['hour', 3600],
  ['minute', 60],
]

const format = new Intl.RelativeTimeFormat('en', { numeric: 'auto', style: 'narrow' })

// relativeTime renders an ISO timestamp as "5m ago", "yesterday", and so on;
// anything under a minute is "just now".
export function relativeTime(iso: string, now: Date = new Date()): string {
  const seconds = Math.round((new Date(iso).getTime() - now.getTime()) / 1000)
  for (const [unit, size] of units) {
    if (Math.abs(seconds) >= size) return format.format(Math.round(seconds / size), unit)
  }
  return 'just now'
}

export type Day = 'Today' | 'Yesterday' | 'Earlier'

// dayOf places an ISO timestamp under Today, Yesterday or Earlier, by the
// local calendar day rather than by 24-hour spans.
export function dayOf(iso: string, now: Date = new Date()): Day {
  const start = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const days = Math.round((start(now) - start(new Date(iso))) / (24 * 3600 * 1000))
  return days <= 0 ? 'Today' : days === 1 ? 'Yesterday' : 'Earlier'
}
