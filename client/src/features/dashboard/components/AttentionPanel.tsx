import { AlertTriangle, ArrowRight, CheckCircle2, ChevronRight, Clock, Play, TrendingDown } from 'lucide-react'
import StatusBadge from '@/components/StatusBadge'
import { formatRelative } from '@/utils/format'
import type { JobHealth, SizeAnomaly } from '@/types'

interface AttentionPanelProps {
  /** Every job, used to tell "all healthy" from "nothing has run yet". */
  jobs: JobHealth[]
  failedJobs: JobHealth[]
  anomalies: SizeAnomaly[]
  isLoading: boolean
  /** Jobs with a Run Now request in progress. */
  startingIds: string[]
  /** Omitted when the user's role cannot run jobs. */
  onRunNow?: (jobId: string, jobName: string) => void
  onSelectJob: (jobId: string) => void
  onReviewAlerts: () => void
}

// Actionable issues lane: failed/warning jobs (with instant run + details)
// and backup-size anomalies. Collapses to a slim all-clear strip when empty.
const AttentionPanel = ({ jobs, failedJobs, anomalies, isLoading, startingIds, onRunNow, onSelectJob, onReviewAlerts }: AttentionPanelProps) => {
  // While the first load is in flight we have no data yet — show a neutral
  // placeholder rather than a premature (and false) all-clear.
  if (isLoading) {
    return (
      <div className="flex items-center gap-2.5 px-4 py-2 rounded-lg bg-surface-container-low border border-surface-variant/60 shrink-0 animate-pulse" aria-hidden="true">
        <div className="w-4 h-4 rounded-full bg-surface-container-high shrink-0" />
        <div className="h-3.5 w-64 rounded bg-surface-container-high" />
      </div>
    )
  }

  const empty = failedJobs.length === 0 && anomalies.length === 0

  // No jobs means nothing is protected yet, so there is nothing to call healthy.
  if (empty && jobs.length === 0) return null

  const notRun = jobs.filter((j) => j.status === 'UNKNOWN').length

  if (empty && notRun > 0) {
    return (
      <div className="flex items-center gap-2.5 px-4 py-2 rounded-lg bg-surface-container-lowest border border-surface-variant shrink-0">
        <Clock size={15} className="text-on-surface-variant shrink-0" />
        <p className="text-[13px] text-on-surface">
          No failures. {notRun} of {jobs.length} {jobs.length === 1 ? 'job hasn’t' : 'jobs haven’t'} completed a backup yet.
        </p>
      </div>
    )
  }

  if (empty) {
    return (
      <div className="flex items-center gap-2.5 px-4 py-2 rounded-lg bg-success-container border border-success/30 shrink-0">
        <CheckCircle2 size={15} className="text-success shrink-0" />
        <p className="text-[13px] font-medium text-on-success-container">
          All clear. Every backup job is healthy.
        </p>
      </div>
    )
  }

  return (
    <div className="flex flex-col rounded-lg bg-surface-container-lowest shadow-sm overflow-hidden border border-surface-variant shrink-0">
      <div className="px-4 py-2 flex items-center justify-between bg-error-container/30 shrink-0">
        <div className="flex items-center gap-2">
          <AlertTriangle size={14} className="text-error" />
          <h2 className="text-[13px] font-semibold text-on-surface">
            Needs attention
            <span className="ml-1.5 px-1.5 py-0.5 rounded-full bg-error text-on-primary text-[11px] font-medium">
              {failedJobs.length + anomalies.length}
            </span>
          </h2>
        </div>
        {failedJobs.length > 0 && (
          <button type="button" onClick={onReviewAlerts} className="inline-flex items-center gap-1 text-[12px] text-primary hover:underline shrink-0">
            Review alerts
            <ArrowRight size={13} />
          </button>
        )}
      </div>
      <div className="max-h-36 overflow-y-auto divide-y divide-surface-variant">
        {failedJobs.map((job) => (
          <div key={job.job_id} className="px-4 py-2 flex items-center gap-3 hover:bg-surface-container-low/40 transition-colors">
            <StatusBadge status={job.status} size="sm" />
            <div className="flex-1 min-w-0">
              <p className="text-[13px] font-medium text-on-surface truncate">{job.job_name}</p>
              <p className="text-[11px] text-on-surface-variant truncate">
                {job.status === 'FAILED' && job.last_failure_at
                  ? `Failed ${formatRelative(job.last_failure_at)}`
                  : job.last_success_at
                    ? `Last success ${formatRelative(job.last_success_at)}`
                    : 'Never completed successfully'}
              </p>
            </div>
            <div className="flex items-center gap-1 shrink-0">
              {onRunNow && (
                <button
                  type="button"
                  onClick={() => onRunNow(job.job_id, job.job_name)}
                  className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-primary/10 text-primary hover:bg-primary hover:text-on-primary transition-all duration-200 shrink-0 disabled:opacity-50 text-[12px] font-medium"
                  title="Run now (with pre-flight check)"
                  disabled={startingIds.includes(job.job_id)}
                >
                  <Play size={12} className="fill-current" />
                  {startingIds.includes(job.job_id) ? 'Starting…' : 'Retry'}
                </button>
              )}
              <button
                type="button"
                onClick={() => onSelectJob(job.job_id)}
                className="p-1 rounded-lg text-on-surface-variant hover:bg-surface-container-high transition-colors"
                title="View job details"
              >
                <ChevronRight size={15} />
              </button>
            </div>
          </div>
        ))}
        {anomalies.map((a) => (
          <div key={a.run_id} className="px-4 py-2 flex items-center gap-3">
            <TrendingDown size={14} className="text-warning shrink-0" />
            <p className="text-[12px] text-on-surface-variant truncate">
              <span className="font-medium text-on-surface">{a.job_name}</span>
              {' — size '}
              <span className="font-mono font-medium text-warning">
                {a.pct_change > 0 ? '+' : ''}{a.pct_change}%
              </span>
              {' vs baseline'}
            </p>
          </div>
        ))}
      </div>
    </div>
  )
}

export default AttentionPanel
