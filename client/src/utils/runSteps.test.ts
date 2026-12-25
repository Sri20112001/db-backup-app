import { describe, expect, it } from 'vitest'
import type { BackupRunStatus } from '@/types'
import { runSteps } from './runSteps'

const states = (status: BackupRunStatus, started_at: string | null = '2026-01-01', bytes_uploaded = 0) =>
  runSteps({ status, started_at, bytes_uploaded }).map((s) => s.state)

describe('runSteps', () => {
  it('advances through the stages', () => {
    expect(states('PENDING', null)).toEqual(['active', 'waiting', 'waiting', 'waiting', 'waiting'])
    expect(states('UPLOADING')).toEqual(['done', 'done', 'active', 'waiting', 'waiting'])
    expect(states('COMPLETED')).toEqual(['done', 'done', 'done', 'done', 'done'])
  })

  it('marks where a failed or cancelled run stopped', () => {
    expect(states('FAILED')).toEqual(['done', 'stopped', 'waiting', 'waiting', 'waiting'])
    expect(states('FAILED', '2026-01-01', 10)).toEqual(['done', 'done', 'stopped', 'waiting', 'waiting'])
    expect(states('CANCELLED', null)).toEqual(['stopped', 'waiting', 'waiting', 'waiting', 'waiting'])
    expect(runSteps({ status: 'FAILED', started_at: null, bytes_uploaded: 0 })[0].label).toBe('FAILED')
  })
})
