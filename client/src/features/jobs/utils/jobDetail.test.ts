import { describe, expect, it } from 'vitest'
import type { BackupJob, BackupRun } from '@/types'
import { STARTING_RUN_ID, withStartedRun, withStartingRun, type JobDetail } from './jobDetail'

const run = (id: string) => ({ id }) as BackupRun
const detail = (...ids: string[]): JobDetail => ({ job: { id: 'job' } as BackupJob, runs: ids.map(run), total: ids.length })
const ids = (d: JobDetail) => d.runs.map((r) => r.id)

describe('starting a run', () => {
  it('shows a pending row until the real run is known', () => {
    const shown = withStartingRun(detail('old'), new Set(['old']))
    expect(ids(shown)).toEqual([STARTING_RUN_ID, 'old'])
    expect(shown.runs[0].status).toBe('PENDING')
    expect(shown.total).toBe(2)
  })

  it('does not show the run twice when the socket delivers it first', () => {
    const withReal = detail('new', 'old')
    expect(withStartingRun(withReal, new Set(['old']))).toBe(withReal)
    expect(withStartedRun(withReal, run('new'))).toBe(withReal)
    expect(ids(withStartedRun(detail('old'), run('new')))).toEqual(['new', 'old'])
  })
})
