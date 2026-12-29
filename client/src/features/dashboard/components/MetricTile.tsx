import type { LucideIcon } from 'lucide-react'

interface MetricTileProps {
  Icon: LucideIcon
  label: string
  value: React.ReactNode
  sub: string
  /** Shows the second line as a problem. */
  hasAlert?: boolean
}

const MetricTile = ({ Icon, label, value, sub, hasAlert = false }: MetricTileProps) => (
  <div className="flex flex-col gap-1 rounded-lg border border-surface-variant bg-surface-container-lowest px-4 py-3.5">
    <div className="flex items-center justify-between text-on-surface-variant">
      <span className="text-[13px]">{label}</span>
      <Icon size={16} aria-hidden="true" />
    </div>
    <p className="text-[24px] leading-8 font-semibold tracking-tight tabular-nums text-on-surface">{value}</p>
    <p className={`text-[12px] ${hasAlert ? 'font-medium text-error' : 'text-on-surface-variant'}`}>{sub}</p>
  </div>
)

export default MetricTile
