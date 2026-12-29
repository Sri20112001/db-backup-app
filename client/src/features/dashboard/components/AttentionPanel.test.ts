import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { JobHealth } from '@/types'
import AttentionPanel from './AttentionPanel'

const job = (status: JobHealth['status']) => ({ job_id: status, job_name: status, status }) as JobHealth

const render = (jobs: JobHealth[]) =>
  renderToStaticMarkup(
    createElement(AttentionPanel, {
      jobs,
      failedJobs: jobs.filter((j) => j.status === 'FAILED'),
      anomalies: [],
      isLoading: false,
      startingIds: [],
      onSelectJob: () => {},
      onReviewAlerts: () => {},
    }),
  )

describe('AttentionPanel', () => {
  it('says nothing when there are no jobs, instead of "All clear"', () => {
    expect(render([])).toBe('')
  })

  it('does not call jobs healthy before they have completed a backup', () => {
    const html = render([job('HEALTHY'), job('UNKNOWN')])
    expect(html).not.toContain('All clear')
    expect(html).toContain('1 of 2 jobs haven’t completed a backup yet')
  })

  it('says all clear when every job is healthy', () => {
    expect(render([job('HEALTHY')])).toContain('All clear')
  })

  it('lists failed jobs', () => {
    expect(render([job('FAILED')])).toContain('Needs attention')
  })
})
