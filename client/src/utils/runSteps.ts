import type { BackupRun } from '@/types'

export interface RunStep {
  label: string
  state: 'done' | 'active' | 'stopped' | 'waiting'
}

const STAGES = ['PENDING', 'RUNNING', 'UPLOADING', 'VERIFYING', 'COMPLETED']

// The stages a run goes through, for the progress strip. A run that failed or
// was cancelled no longer records which stage it stopped in, so its evidence
// decides: bytes uploaded, then a start time. That stage is marked instead of
// leaving the strip blank.
export function runSteps(run: Pick<BackupRun, 'status' | 'started_at' | 'bytes_uploaded'>): RunStep[] {
  const stopped = run.status === 'FAILED' || run.status === 'CANCELLED'
  let current = STAGES.indexOf(run.status)
  if (stopped) current = run.bytes_uploaded > 0 ? 2 : run.started_at ? 1 : 0

  return STAGES.map((stage, i) => {
    if (i === current && stopped) return { label: run.status, state: 'stopped' }
    if (i < current || (i === current && run.status === 'COMPLETED')) return { label: stage, state: 'done' }
    return { label: stage, state: i === current ? 'active' : 'waiting' }
  })
}
