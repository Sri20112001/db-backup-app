import { Plus } from 'lucide-react'
import type { DashboardOverview } from '@/types'
import Action3DButton from '@/components/ui/Action3DButton'

interface DashboardHeaderProps {
  overview: DashboardOverview | null
  /** Omitted when the user's role cannot create jobs. */
  onNewJob?: () => void
}

const agentsDot = ({ agents_online, agents_offline }: DashboardOverview) => {
  if (agents_offline > 0) return 'bg-error'
  return agents_online > 0 ? 'bg-success' : 'bg-inactive'
}

const DashboardHeader = ({ overview, onNewJob }: DashboardHeaderProps) => (
  <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 shrink-0">
    <div className="flex items-baseline gap-3 min-w-0">
      <h1 className="text-[18px] font-heading font-semibold text-on-surface tracking-tight whitespace-nowrap">Command Center</h1>
      <p className="text-[13px] text-on-surface-variant truncate hidden xl:block">
        Backups, agents and storage at a glance.
      </p>
    </div>
    <div className="flex items-center gap-2 shrink-0">
      {overview && (
        <div className="flex items-center gap-2 px-3 py-1 rounded-full bg-surface-container-lowest shadow-sm border border-surface-variant">
          <span className={`h-2 w-2 rounded-full ${agentsDot(overview)}`} />
          <span className="text-[12px] font-medium text-on-surface whitespace-nowrap">
            Agents: <strong className="font-semibold">{overview.agents_online}/{overview.agents_online + overview.agents_offline} online</strong>
          </span>
        </div>
      )}
      {onNewJob && (
        <Action3DButton onClick={onNewJob}>
          <Plus size={15} />
          New Backup Job
        </Action3DButton>
      )}
    </div>
  </div>
)

export default DashboardHeader
