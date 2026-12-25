import { AlertCircle, CheckCircle, Layers, PauseCircle } from 'lucide-react'
import type { ListCounts } from '@/types'

interface JobsMetricsStripProps {
  counts: ListCounts
}

export default function JobsMetricsStrip({ counts }: JobsMetricsStripProps) {
  const metrics = [
    {
      label: 'Total',
      value: counts.total,
      Icon: Layers,
      color: 'text-primary',
      bg: 'bg-surface-container-high',
    },
    {
      label: 'Active',
      value: counts.enabled,
      Icon: CheckCircle,
      color: 'text-on-primary-container',
      bg: 'bg-primary-container/50',
    },
    {
      label: 'Last run failed',
      value: counts.failed,
      Icon: AlertCircle,
      color: 'text-error',
      bg: 'bg-error-container/60',
    },
    {
      label: 'Paused',
      value: counts.disabled,
      Icon: PauseCircle,
      color: 'text-on-surface-variant',
      bg: 'bg-surface-variant',
    },
  ]

  return (
    <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
      {metrics.map((m) => (
        <div
          key={m.label}
          className="flex items-center justify-between p-3.5 rounded-xl bg-surface-container-lowest shadow-sm border border-surface-variant"
        >
          <div>
            <span className="text-[12px] text-on-surface-variant">{m.label}</span>
            <p className="text-[22px] font-bold text-on-surface leading-tight">{m.value}</p>
          </div>
          <div className={`w-9 h-9 rounded-lg ${m.bg} flex items-center justify-center ${m.color}`}>
            <m.Icon size={18} />
          </div>
        </div>
      ))}
    </div>
  )
}
