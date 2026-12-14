// Shared SLA / RPO display helpers for the dashboard feature.

export function slaColor(s: string) {
  if (s === 'OK') return 'text-success'
  if (s === 'BREACH') return 'text-error'
  return 'text-on-surface-variant'
}

export function slaLabel(s: string) {
  if (s === 'OK') return 'OK'
  if (s === 'BREACH') return 'BREACH'
  return '—'
}

export function fmtMinutes(m: number) {
  if (m <= 0) return '—'
  if (m < 60) return `${m}m`
  const h = Math.floor(m / 60)
  const rem = m % 60
  return rem > 0 ? `${h}h ${rem}m` : `${h}h`
}
