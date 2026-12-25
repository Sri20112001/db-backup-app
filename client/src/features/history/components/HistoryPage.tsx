import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { runApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import type { BackupRun, BackupRunStatus } from '@/types'
import StatusBadge from '@/components/StatusBadge'
import EmptyState from '@/components/EmptyState'
import { SkeletonRow } from '@/components/Skeleton'
import RunDetailDrawer from './RunDetailDrawer'
import ArchiveInspectorModal from './ArchiveInspectorModal'
import Pagination from '@/components/Pagination'
import { useRealtimeStore, mergeRunPatch } from '@/store/realtimeStore'
import { formatBytes, formatDuration, formatRelative } from '@/utils/format'
import { History, Download, FileSearch, RotateCw } from 'lucide-react'
import SearchInput from '@/components/ui/SearchInput'
import SortableTh from '@/components/ui/SortableTh'
import { Page, PageHeader } from '@/components/Page'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import { useOptimisticQuery } from '@/hooks/useOptimisticQuery'
import type { SortDir } from '@/hooks/useSort'
import { exportToCsv } from '@/utils/exportCsv'

const STATUS_FILTERS: { label: string; value: BackupRunStatus | '' }[] = [
  { label: 'All', value: '' },
  { label: 'Completed', value: 'COMPLETED' },
  { label: 'Running', value: 'RUNNING' },
  { label: 'Failed', value: 'FAILED' },
  { label: 'Cancelled', value: 'CANCELLED' },
]

const RUN_SORT_KEYS = ['job', 'started', 'duration', 'uploaded'] as const
type RunSortKey = (typeof RUN_SORT_KEYS)[number]

const EMPTY_LIST: { runs: BackupRun[]; total: number } = { runs: [], total: 0 }

const HistoryPage = () => {
  const { currentOrg } = useAuthStore()
  const { addToast, openRunDetail, runDetailId } = useUIStore()
  const [page, setPage] = useState(1)
  const [statusFilter, setStatusFilter] = useState<BackupRunStatus | ''>('')
  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState<RunSortKey>('started')
  const [sortDir, setSortDir] = useState<SortDir>('desc')
  const [inspectorOpen, setInspectorOpen] = useState(false)
  const [inspectTarget, setInspectTarget] = useState<{ checksum?: string; jobName?: string }>({})
  const limit = 50
  const lastRunEvent = useRealtimeStore((s) => s.lastRunEvent)
  const debouncedSearch = useDebouncedValue(search)

  const toggleSort = (key: string) => {
    if (!RUN_SORT_KEYS.includes(key as RunSortKey)) return
    if (key === sortKey) setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'))
    else { setSortKey(key as RunSortKey); setSortDir('desc') }
    setPage(1)
  }

  const fetchHistory = useMemo(() => {
    if (!currentOrg) return null
    return async () => {
      const res = await runApi.list(currentOrg.id, {
        status: statusFilter || undefined,
        search: debouncedSearch || undefined,
        sort: sortKey,
        order: sortDir,
        page,
        limit,
      })
      return { runs: res.data, total: res.total }
    }
  }, [currentOrg, statusFilter, page, debouncedSearch, sortKey, sortDir, limit])

  const onLoadError = useCallback(() => addToast('error', 'Failed to load history'), [addToast])
  const { value, isLoading, reload: loadHistory, patchBase } = useOptimisticQuery(EMPTY_LIST, fetchHistory, onLoadError)
  const { runs, total } = value

  // Live patches: merge known rows in place, refetch when an unseen run
  // appears (new scheduled/manual run on page 1).
  const runsRef = useRef(runs)
  useEffect(() => { runsRef.current = runs })
  useEffect(() => {
    if (!lastRunEvent) return
    if (!runsRef.current.some((r) => r.id === lastRunEvent.id)) {
      if (page === 1) loadHistory()
      return
    }
    patchBase((l) => ({ ...l, runs: mergeRunPatch(l.runs, lastRunEvent) }))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lastRunEvent])

  const totalPages = Math.ceil(total / limit)

  const handleExportCsv = () => {
    if (runs.length === 0) {
      addToast('info', 'No runs available to export')
      return
    }
    const headers = [
      'ID',
      'Job Name',
      'Status',
      'Source',
      'Agent',
      'Started At',
      'Duration (seconds)',
      'Bytes Read',
      'Bytes Uploaded',
      'Storage Path',
    ]
    const rows = runs.map((r) => [
      r.id,
      r.backup_job?.name ?? '',
      r.status,
      r.source_type || r.backup_job?.source_type || '',
      r.agent_name ?? '',
      r.started_at,
      r.duration_seconds,
      r.bytes_read,
      r.bytes_uploaded,
      r.storage_path ?? '',
    ])
    exportToCsv(`vaultguard-history-${new Date().toISOString().slice(0, 10)}.csv`, headers, rows)
    addToast('success', `Exported ${runs.length} runs to CSV`)
  }

  const handleInspectRun = (run: BackupRun, e: React.MouseEvent) => {
    e.stopPropagation()
    setInspectTarget({
      checksum: run.checksum,
      jobName: run.backup_job?.name,
    })
    setInspectorOpen(true)
  }

  return (
    <Page>
      <PageHeader
        title="Backup History"
        description="All backup run executions across all jobs"
        actions={
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => {
                setInspectTarget({})
                setInspectorOpen(true)
              }}
              className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-primary/30 bg-primary/10 hover:bg-primary/20 text-[12.5px] font-medium text-primary transition-colors"
              title="Open client-side Wasm backup inspector & checksum verifier"
            >
              <FileSearch size={14} />
              Inspect Archive
            </button>
            <button
              type="button"
              onClick={handleExportCsv}
              disabled={runs.length === 0}
              className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-outline-variant/60 bg-surface-container-low hover:bg-surface-container-high text-[12.5px] font-medium text-on-surface transition-colors disabled:opacity-50"
              title="Download current run history as CSV"
            >
              <Download size={14} />
              Export CSV
            </button>
          </div>
        }
      />

      {/* Filters */}
      <div className="flex flex-col lg:flex-row lg:items-center gap-3">
        <SearchInput
          value={search}
          onChange={(e) => { setSearch(e.target.value); setPage(1) }}
          placeholder="Search by job name…"
          className="lg:max-w-xs"
        />
        <div className="flex items-center gap-1.5 overflow-x-auto">
          {STATUS_FILTERS.map((f) => (
            <button
              key={f.value}
              type="button"
              onClick={() => { setStatusFilter(f.value); setPage(1) }}
              className={`px-3 h-8 rounded-lg text-[12px] font-medium whitespace-nowrap transition-colors ${
                statusFilter === f.value
                  ? 'bg-primary text-on-primary shadow-sm'
                  : 'bg-surface-container-low text-on-surface-variant hover:bg-surface-container-high'
              }`}
            >
              {f.label}
            </button>
          ))}
        </div>
      </div>

      {/* Table */}
      <div className="flex-1 min-h-0 flex flex-col rounded-lg bg-surface-container-lowest shadow-sm overflow-hidden border border-surface-variant">
        <div className="flex-1 min-h-0 overflow-auto">
          <table className="w-full text-left border-collapse">
            <thead className="sticky top-0 z-10">
              <tr className="bg-surface-container-low text-[12px] font-semibold uppercase tracking-wider text-on-surface-variant">
                <th className="py-2.5 px-4 whitespace-nowrap">Status</th>
                <SortableTh label="Job Name" sortKey="job" activeKey={sortKey} dir={sortDir} onToggle={toggleSort} />
                <th className="py-2.5 px-4 whitespace-nowrap">Source</th>
                <th className="py-2.5 px-4 whitespace-nowrap">Agent</th>
                <SortableTh label="Started" sortKey="started" activeKey={sortKey} dir={sortDir} onToggle={toggleSort} />
                <SortableTh label="Duration" sortKey="duration" activeKey={sortKey} dir={sortDir} onToggle={toggleSort} />
                <th className="py-2.5 px-4 whitespace-nowrap">Original</th>
                <SortableTh label="Uploaded" sortKey="uploaded" activeKey={sortKey} dir={sortDir} onToggle={toggleSort} />
                <th className="py-2.5 px-4 whitespace-nowrap" />
              </tr>
            </thead>
            <tbody className="divide-y divide-surface-variant text-[14px] text-on-surface">
              {isLoading ? (
                [...Array(8)].map((_, i) => <SkeletonRow key={i} cols={9} />)
              ) : runs.length === 0 ? (
                <tr>
                  <td colSpan={9}>
                    <EmptyState icon={History} title="No backup runs" description="Backup runs will appear here once jobs execute." />
                  </td>
                </tr>
              ) : runs.map((run) => (
                <tr
                  key={run.id}
                  onClick={() => openRunDetail(run.id)}
                  className={`hover:bg-surface-container-low/50 transition-colors cursor-pointer ${run.status === 'FAILED' ? 'bg-error-container/10' : ''}`}
                >
                  <td className="py-3 px-4"><StatusBadge status={run.status} size="sm" /></td>
                  <td className="py-3 px-4 font-medium">
                    {run.backup_job?.name ?? '—'}
                    {run.retry_attempt > 0 && (
                      <span className="ml-1.5 inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-surface-container-high text-on-surface-variant font-mono text-[10px]" title={run.retry_of_run_id ? `Retry of run ${run.retry_of_run_id.slice(0, 8)}` : 'Automatic retry'}>
                        <RotateCw size={10} />
                        {run.retry_attempt}
                      </span>
                    )}
                  </td>
                  <td className="py-3 px-4">
                    <span className="px-1.5 py-0.5 rounded bg-surface-container-high text-on-surface-variant font-mono text-[11px]">
                      {run.source_type || run.backup_job?.source_type || '—'}
                    </span>
                  </td>
                  <td className="py-3 px-4 font-mono text-[12px] text-on-surface-variant">{run.agent_name ?? '—'}</td>
                  <td className="py-3 px-4 text-[12px] text-on-surface-variant">{formatRelative(run.started_at)}</td>
                  <td className="py-3 px-4 font-mono text-[12px]">{formatDuration(run.duration_seconds)}</td>
                  <td className="py-3 px-4 font-mono text-[12px]">{formatBytes(run.bytes_read)}</td>
                  <td className="py-3 px-4 font-mono text-[12px]">{formatBytes(run.bytes_uploaded)}</td>
                  <td className="py-3 px-4 text-right">
                    <div className="flex items-center justify-end gap-1">
                      {run.checksum && (
                        <button
                          type="button"
                          onClick={(e) => handleInspectRun(run, e)}
                          title="Inspect archive header and verify SHA-256"
                          className="px-2 py-1 rounded text-[11.5px] text-primary hover:bg-primary/10 transition-colors font-medium flex items-center gap-1"
                        >
                          <FileSearch size={12} />
                          Inspect
                        </button>
                      )}
                      <button type="button" className="px-2 py-1 rounded text-[12px] text-on-surface-variant hover:bg-surface-container-high transition-colors">
                        Details
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        {/* Pagination */}
        <div className="p-3 bg-surface-container-low/40 shrink-0">
          <Pagination page={page} totalPages={totalPages} total={total} perPage={limit} onPage={setPage} />
        </div>
      </div>

      {runDetailId && <RunDetailDrawer runId={runDetailId} />}

      {inspectorOpen && (
        <ArchiveInspectorModal
          onClose={() => setInspectorOpen(false)}
          expectedChecksum={inspectTarget.checksum}
          initialJobName={inspectTarget.jobName}
        />
      )}
    </Page>
  )
}

export default HistoryPage
