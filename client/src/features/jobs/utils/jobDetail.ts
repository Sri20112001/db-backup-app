import type { BackupJob, BackupRun } from '@/types'

export interface JobDetail {
  job: BackupJob | null
  runs: BackupRun[]
  total: number
}

/** Id of the row shown until the server returns the real run. */
export const STARTING_RUN_ID = 'starting'

// Shows a pending run at the top. The socket can deliver the real run before
// the request answers, so any run unknown at click time replaces the stand-in.
export function withStartingRun(detail: JobDetail, knownIds: Set<string>): JobDetail {
  const { job, runs, total } = detail
  if (!job || runs.some((r) => !knownIds.has(r.id))) return detail
  const starting: BackupRun = {
    id: STARTING_RUN_ID,
    organization_id: job.organization_id,
    backup_job_id: job.id,
    agent_id: job.agent_id,
    storage_target_id: job.storage_target_id,
    status: 'PENDING',
    started_at: null,
    completed_at: null,
    bytes_read: 0,
    bytes_compressed: 0,
    bytes_uploaded: 0,
    duration_seconds: 0,
    source_type: job.source_type,
    error_message: '',
    failure_category: '',
    storage_path: '',
    checksum: '',
    retry_attempt: 0,
    backup_job: job,
    created_at: new Date().toISOString(),
  }
  return { ...detail, runs: [starting, ...runs], total: total + 1 }
}

export function withStartedRun(detail: JobDetail, run: BackupRun): JobDetail {
  if (detail.runs.some((r) => r.id === run.id)) return detail
  return { ...detail, runs: [run, ...detail.runs], total: detail.total + 1 }
}
