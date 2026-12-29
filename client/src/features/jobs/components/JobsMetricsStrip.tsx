import { AlertCircle, CheckCircle, Layers, PauseCircle } from 'lucide-react'
import type { ListCounts } from '@/types'

interface JobsMetricsStripProps {
  counts: ListCounts
}

export default function JobsMetricsStrip({ counts }: JobsMetricsStripProps) {
  const metrics = [
    { label: 'Total', value: counts.total, Icon: Layers },
    { label: 'Active', value: counts.enabled, Icon: CheckCircle },
    { label: 'Last run failed', value: counts.failed, Icon: AlertCircle, isProblem: counts.failed > 0 },
    { label: 'Paused', value: counts.disabled, Icon: PauseCircle },
  ]

  return (
    <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
      {metrics.map((m) => (
        <div
          key={m.label}
          className="flex items-start justify-between px-4 py-3 rounded-lg bg-surface-container-lowest border border-surface-variant"
        >
          <div>
            <span className="text-[13px] text-on-surface-variant">{m.label}</span>
            <p className={`text-[22px] font-semibold tabular-nums leading-tight ${m.isProblem ? 'text-error' : 'text-on-surface'}`}>{m.value}</p>
          </div>
          <m.Icon size={16} aria-hidden="true" className={m.isProblem ? 'text-error' : 'text-on-surface-variant'} />
        </div>
      ))}
    </div>
  )
}
