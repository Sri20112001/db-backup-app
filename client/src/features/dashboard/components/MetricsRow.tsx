import { BadgeCheck, FolderArchive, LayoutGrid, Radio } from 'lucide-react'
import { SkeletonCard } from '@/components/Skeleton'
import { formatBytes } from '@/utils/format'
import type { DashboardOverview } from '@/types'
import MetricTile from './MetricTile'

interface MetricsRowProps {
  overview: DashboardOverview | null
  isLoading: boolean
}

// Single-row KPI strip (always 4 tiles). An SLA-breach count folds into the
// execution tile so the row never wraps to a second line.
const MetricsRow = ({ overview, isLoading }: MetricsRowProps) => {
  const breaches = overview?.sla_breaches_24h ?? 0
  const failed = overview?.failed_runs ?? 0
  const online = overview?.agents_online ?? 0
  const offline = overview?.agents_offline ?? 0
  const agentsTotal = online + offline

  let agentsSub = 'All online'
  if (agentsTotal === 0) agentsSub = 'None added yet'
  else if (offline > 0) agentsSub = `${offline} offline`

  let runsSub = failed > 0 ? `${failed} failed in 24 hours` : 'None failed in 24 hours'
  if (breaches > 0) runsSub += `, ${breaches} over the time limit`

  return (
    <div className="grid grid-cols-2 xl:grid-cols-4 gap-3 shrink-0">
      {isLoading ? (
        [...Array(4)].map((_, i) => <SkeletonCard key={i} />)
      ) : (
        <>
          <MetricTile
            Icon={LayoutGrid}
            label="Backup jobs"
            value={overview?.total_jobs ?? 0}
            sub={`${overview?.enabled_jobs ?? 0} active`}
          />
          <MetricTile
            Icon={Radio}
            label="Agents online"
            value={agentsTotal === 0 ? 0 : `${online} of ${agentsTotal}`}
            sub={agentsSub}
            hasAlert={offline > 0}
          />
          <MetricTile
            Icon={FolderArchive}
            label="Storage"
            value={formatBytes(overview?.total_bytes ?? 0)}
            sub="Total uploaded"
          />
          <MetricTile
            Icon={BadgeCheck}
            label="Successful runs"
            value={overview?.successful_runs ?? 0}
            sub={runsSub}
            hasAlert={failed > 0 || breaches > 0}
          />
        </>
      )}
    </div>
  )
}

export default MetricsRow
