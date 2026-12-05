// Plain words for sizes and times: the same arithmetic the server uses for its own human strings.

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB']

/** 1536 -> "1.5 KB", 4e9 -> "4 GB", 1234 -> "1.2 KB"; whole bytes stay exact, 0 -> "0 B". */
export function bytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const exp = Math.min(Math.floor(Math.log(n) / Math.log(1000)), UNITS.length - 1)
  const value = n / 1000 ** exp
  const digits = exp === 0 ? 0 : value >= 100 ? 0 : value >= 10 ? 1 : 2
  // parseFloat drops the trailing zeros: 4 GB, not 4.00 GB
  return `${parseFloat(value.toFixed(digits))} ${UNITS[exp]}`
}

const SPANS: [number, string][] = [
  [365 * 24 * 3600, 'year'],
  [30 * 24 * 3600, 'month'],
  [7 * 24 * 3600, 'week'],
  [24 * 3600, 'day'],
  [3600, 'hour'],
  [60, 'minute'],
  [1, 'second'],
]

/** 3660 -> "1 hour"; a length of time in one or two units, never "1 hour, 1 minute and 5 seconds". */
export function duration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '0 seconds'
  const [unit, name] = SPANS.find(([span]) => seconds >= span) ?? SPANS[SPANS.length - 1]
  const count = Math.round(seconds / unit)
  return `${count} ${name}${count === 1 ? '' : 's'}`
}

/** A unix expiry as "in 59 minutes", "never", or "3 minutes ago". */
export function expiryWords(expiryUnix: number, now: number = Date.now()): string {
  if (!expiryUnix) return 'never'
  const left = expiryUnix - Math.floor(now / 1000)
  if (left > 0) return `in ${duration(left)}`
  return `${duration(-left)} ago`
}

/** The server's own words for an expiry choice: its label when it has one, else the span. */
export function expiryLabel(seconds: number, options: { seconds: number; label: string }[]): string {
  return options.find((o) => o.seconds === seconds)?.label ?? duration(seconds)
}

const DATE = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

/** A unix expiry as a local date and time for a <time> element's text. */
export function expiryDate(expiryUnix: number): string {
  return DATE.format(new Date(expiryUnix * 1000))
}
