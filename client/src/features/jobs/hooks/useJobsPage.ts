import { useCallback, useEffect, useMemo, useState } from 'react'
import { jobApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import { useOptimisticQuery } from '@/hooks/useOptimisticQuery'
import { isRunFinished, useRealtimeStore } from '@/store/realtimeStore'
import type { BackupJob, BackupSourceType, JobListResponse } from '@/types'

export const JOBS_PER_PAGE = 8

// Maps UI sort options onto the server's allowlisted column + direction.
const SORT_PARAMS: Record<string, { sort: string; order: 'asc' | 'desc' }> = {
  'name-asc': { sort: 'name', order: 'asc' },
  'name-desc': { sort: 'name', order: 'desc' },
  'enabled-first': { sort: 'enabled', order: 'desc' },
  'disabled-first': { sort: 'enabled', order: 'asc' },
}

type JobList = Pick<JobListResponse, 'data' | 'total' | 'counts'>

const EMPTY_LIST: JobList = {
  data: [],
  total: 0,
  counts: { total: 0, enabled: 0, disabled: 0, failed: 0, by_source: {} },
}

// Leaves the list alone when the job already has that state, so the totals
// are never counted twice.
const withJobEnabled = (list: JobList, id: string, enabled: boolean): JobList => {
  if (!list.data.some((j) => j.id === id && j.enabled !== enabled)) return list
  const step = enabled ? 1 : -1
  return {
    ...list,
    data: list.data.map((j) => (j.id === id ? { ...j, enabled } : j)),
    counts: {
      ...list.counts,
      enabled: list.counts.enabled + step,
      disabled: list.counts.disabled - step,
    },
  }
}

export function useJobsPage() {
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()

  const [search, setSearch] = useState('')
  const [sourceFilter, setSourceFilter] = useState<BackupSourceType | ''>('')
  const [sort, setSort] = useState('name-asc')
  const [page, setPage] = useState(1)
  const [startingIds, setStartingIds] = useState<string[]>([])

  const debouncedSearch = useDebouncedValue(search, 300)
  const jobsSeq = useRealtimeStore((s) => s.entitySeq.jobs)

  const fetchJobs = useMemo(() => {
    if (!currentOrg) return null
    const sortParams = SORT_PARAMS[sort] ?? SORT_PARAMS['name-asc']
    return async (): Promise<JobList> => {
      const res = await jobApi.list(currentOrg.id, {
        page,
        limit: JOBS_PER_PAGE,
        search: debouncedSearch || undefined,
        source_type: sourceFilter || undefined,
        sort: sortParams.sort,
        order: sortParams.order,
      })
      // Normalize legacy 'SQL_SERVER' spelling so icons/labels treat it as MSSQL_SERVER.
      return {
        ...res,
        data: res.data.map((j) =>
          (j.source_type as string) === 'SQL_SERVER'
            ? { ...j, source_type: 'MSSQL_SERVER' as BackupSourceType }
            : j,
        ),
      }
    }
  }, [currentOrg, page, debouncedSearch, sourceFilter, sort])

  const onLoadError = useCallback(() => addToast('error', 'Failed to load backup jobs'), [addToast])
  const { value: list, isLoading, reload: loadJobs, mutate } = useOptimisticQuery(EMPTY_LIST, fetchJobs, onLoadError)

  useEffect(() => {
    setPage(1)
  }, [debouncedSearch, sourceFilter, sort])

  useEffect(() => {
    if (jobsSeq > 0) loadJobs()
  }, [jobsSeq, loadJobs])

  // A finished run can change the failed count and each card's last result.
  const lastRunEvent = useRealtimeStore((s) => s.lastRunEvent)
  useEffect(() => {
    if (isRunFinished(lastRunEvent?.status)) loadJobs()
  }, [lastRunEvent, loadJobs])

  const runJobNow = async (job: BackupJob) => {
    if (!currentOrg || startingIds.includes(job.id)) return
    setStartingIds((ids) => [...ids, job.id])
    try {
      await jobApi.runNow(currentOrg.id, job.id)
      addToast('success', `${job.name} started`)
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to start backup')
    } finally {
      setStartingIds((ids) => ids.filter((id) => id !== job.id))
    }
  }

  const toggleJob = async (job: BackupJob) => {
    if (!currentOrg) return
    const enabled = !job.enabled
    try {
      await mutate({
        keys: [job.id],
        patch: (l) => withJobEnabled(l, job.id, enabled),
        request: () => (enabled ? jobApi.enable : jobApi.disable)(currentOrg.id, job.id),
      })
      addToast('success', `${job.name} ${enabled ? 'enabled' : 'disabled'}`)
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to update job')
    }
  }

  return {
    jobs: list.data,
    isLoading,
    search,
    setSearch,
    sourceFilter,
    setSourceFilter,
    sort,
    setSort,
    page,
    setPage,
    total: list.total,
    counts: list.counts,
    startingIds,
    loadJobs,
    runJobNow,
    toggleJob,
  }
}
