import { useCallback, useEffect, useState } from 'react'
import { jobApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import { isRunFinished, useRealtimeStore } from '@/store/realtimeStore'
import type { BackupJob, BackupSourceType, ListCounts } from '@/types'

export const JOBS_PER_PAGE = 8

// Maps UI sort options onto the server's allowlisted column + direction.
const SORT_PARAMS: Record<string, { sort: string; order: 'asc' | 'desc' }> = {
  'name-asc': { sort: 'name', order: 'asc' },
  'name-desc': { sort: 'name', order: 'desc' },
  'enabled-first': { sort: 'enabled', order: 'desc' },
  'disabled-first': { sort: 'enabled', order: 'asc' },
}

export function useJobsPage() {
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()

  const [jobs, setJobs] = useState<BackupJob[]>([])
  const [isLoading, setIsLoading] = useState(true)
  const [search, setSearch] = useState('')
  const [sourceFilter, setSourceFilter] = useState<BackupSourceType | ''>('')
  const [sort, setSort] = useState('name-asc')
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [counts, setCounts] = useState<ListCounts>({
    total: 0,
    enabled: 0,
    disabled: 0,
    failed: 0,
    by_source: {},
  })

  const debouncedSearch = useDebouncedValue(search, 300)
  const jobsSeq = useRealtimeStore((s) => s.entitySeq.jobs)

  const loadJobs = useCallback(() => {
    if (!currentOrg) return
    setIsLoading(true)
    const sortParams = SORT_PARAMS[sort] ?? SORT_PARAMS['name-asc']
    jobApi
      .list(currentOrg.id, {
        page,
        limit: JOBS_PER_PAGE,
        search: debouncedSearch || undefined,
        source_type: sourceFilter || undefined,
        sort: sortParams.sort,
        order: sortParams.order,
      })
      // Normalize legacy 'SQL_SERVER' spelling so icons/labels treat it as MSSQL_SERVER.
      .then((res) => {
        setJobs(
          res.data.map((j) =>
            (j.source_type as string) === 'SQL_SERVER'
              ? { ...j, source_type: 'MSSQL_SERVER' as BackupSourceType }
              : j,
          ),
        )
        setTotal(res.total)
        setCounts(res.counts)
      })
      .catch(() => addToast('error', 'Failed to load backup jobs'))
      .finally(() => setIsLoading(false))
  }, [currentOrg, page, debouncedSearch, sourceFilter, sort, addToast])

  useEffect(() => {
    loadJobs()
  }, [loadJobs])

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
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lastRunEvent])

  const runJobNow = async (job: BackupJob) => {
    if (!currentOrg) return
    try {
      await jobApi.runNow(currentOrg.id, job.id)
      addToast('success', `${job.name} started`)
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to start backup')
    }
  }

  const toggleJob = async (job: BackupJob) => {
    if (!currentOrg) return
    try {
      if (job.enabled) await jobApi.disable(currentOrg.id, job.id)
      else await jobApi.enable(currentOrg.id, job.id)
      addToast('success', `${job.name} ${job.enabled ? 'disabled' : 'enabled'}`)
      loadJobs()
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to update job')
    }
  }

  return {
    jobs,
    isLoading,
    search,
    setSearch,
    sourceFilter,
    setSourceFilter,
    sort,
    setSort,
    page,
    setPage,
    total,
    counts,
    loadJobs,
    runJobNow,
    toggleJob,
  }
}
