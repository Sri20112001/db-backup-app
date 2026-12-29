import type { LucideIcon } from 'lucide-react'

interface MetricTileProps {
  Icon: LucideIcon
  iconBg: string
  iconColor: string
  label: string
  value: React.ReactNode | number
  valueFormatter?: (val: number) => string
  sub: string
  hasAlert?: boolean
}

// Flat tile: a hairline border, no glow, lift or count-up. Numbers appear
// as they are, so a reader can trust them at a glance.
const MetricTile = ({
  Icon,
  iconBg,
  iconColor,
  label,
  value,
  valueFormatter,
  sub,
  hasAlert = false,
}: MetricTileProps) => {
  const shown =
    typeof value === 'number' && valueFormatter ? valueFormatter(value) : value

  return (
    <div
      className={`flex flex-col justify-between gap-3 rounded-lg border bg-surface-container-lowest p-4 ${
        hasAlert ? 'border-error/40' : 'border-outline-variant'
      }`}
    >
      <div className="flex items-center justify-between">
        <span className="text-xs font-medium text-on-surface-variant">{label}</span>
        <div className={`flex h-8 w-8 items-center justify-center rounded-md ${iconBg}`}>
          <Icon className={`h-4 w-4 ${iconColor}`} aria-hidden="true" />
        </div>
      </div>
      <div className="flex flex-col gap-0.5">
        <div className="font-mono text-2xl font-semibold tracking-tight text-on-surface tabular-nums">
          {shown}
        </div>
        <span className={`text-xs font-medium ${hasAlert ? 'text-error' : 'text-on-surface-variant'}`}>
          {sub}
        </span>
      </div>
    </div>
  )
}

export default MetricTile
