// The timezones offered wherever a schedule is edited. One list, so a zone
// added here shows up for jobs and policies alike.
const TIMEZONES = [
  'UTC',
  'America/Los_Angeles',
  'America/Denver',
  'America/Chicago',
  'America/New_York',
  'America/Sao_Paulo',
  'Europe/London',
  'Europe/Berlin',
  'Europe/Moscow',
  'Africa/Lagos',
  'Africa/Johannesburg',
  'Asia/Dubai',
  'Asia/Karachi',
  'Asia/Kolkata',
  'Asia/Dhaka',
  'Asia/Singapore',
  'Asia/Shanghai',
  'Asia/Tokyo',
  'Australia/Sydney',
  'Pacific/Auckland',
]

// Browsers may still report India's zone under its pre-1993 name.
const canonical = (tz: string) => (tz === 'Asia/Calcutta' ? 'Asia/Kolkata' : tz)

export const browserTimezone = (): string =>
  canonical(Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')

// Every zone to offer: the shared list, this browser's own zone, and always
// the saved value. A select silently shows its first option when its value is
// missing, which would misreport when a backup runs.
export const timezoneOptions = (current: string, local = browserTimezone()): string[] =>
  [...new Set([...TIMEZONES, local, current])].filter(Boolean)
