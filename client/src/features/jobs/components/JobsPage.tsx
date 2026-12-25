import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Archive, ChevronRight, Plus } from 'lucide-react'
import EmptyState from '@/components/EmptyState'
import Pagination from '@/components/Pagination'
import { SkeletonCard } from '@/components/Skeleton'
import { Page, PageHeader } from '@/components/Page'
import SearchInput from '@/components/ui/SearchInput'
import SortSelect from '@/components/ui/SortSelect'
import Action3DButton from '@/components/ui/Action3DButton'
import type { BackupSourceType } from '@/types'
import { JOBS_PER_PAGE, useJobsPage } from '../hooks/useJobsPage'
import { usePermissions } from '@/hooks/usePermissions'
import EditJobModal from './EditJobModal'
import NewJobModal from './NewJobModal'
import JobsMetricsStrip from './JobsMetricsStrip'
import JobRowCard from './JobRowCard'

const SOURCE_FILTERS: { label: string; value: BackupSourceType | '' }[] = [
  { label: 'All', value: '' },
  { label: 'Filesystem', value: 'FILESYSTEM' },
  { label: 'MSSQL Server', value: 'MSSQL_SERVER' },
  { label: 'PostgreSQL', value: 'POSTGRES' },
  { label: 'MongoDB', value: 'MONGODB' },
  { label: 'DBF Dataset', value: 'DBF' },
]

const JobsPage = () => {
  const navigate = useNavigate()
  const { canOperate, canAdmin } = usePermissions()
  const [editId, setEditId] = useState<string | null>(null)
  const [showNew, setShowNew] = useState(false)

  const {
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
    startingIds,
    loadJobs,
    runJobNow,
    toggleJob,
  } = useJobsPage()

  return (
    <Page className="pb-1">
      <PageHeader
        eyebrow={
          <div className="flex items-center gap-2 text-[12px] text-on-surface-variant mb-1">
            <span>VaultGuard</span>
            <ChevronRight size={14} />
            <span className="text-primary font-medium">Backup Jobs</span>
          </div>
        }
        title={
          <>
            Backup Jobs
            <span className="px-2 py-0.5 rounded-full bg-surface-container-high text-on-surface-variant text-[12px] font-medium">
              {counts.total} Workloads
            </span>
          </>
        }
        description="Configure, schedule, and monitor backup policies."
        actions={
          canOperate && (
            <Action3DButton onClick={() => setShowNew(true)}>
              <Plus size={16} />
              New Backup Job
            </Action3DButton>
          )
        }
      />

      <JobsMetricsStrip counts={counts} />

      {/* Search + filters */}
      <div className="flex flex-col gap-3 p-3 rounded-xl bg-surface-container-lowest shadow-sm border border-surface-variant">
        <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
          <div className="relative flex-1 min-w-[280px]">
            <SearchInput
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search jobs by name, path, or agent..."
              className="w-full"
            />
          </div>
          <div className="flex items-center gap-1.5 overflow-x-auto">
            <SortSelect
              value={sort}
              onChange={setSort}
              options={[
                { label: 'Name A–Z', value: 'name-asc' },
                { label: 'Name Z–A', value: 'name-desc' },
                { label: 'Enabled first', value: 'enabled-first' },
                { label: 'Disabled first', value: 'disabled-first' },
              ]}
            />
            {SOURCE_FILTERS.map((f) => (
              <button
                key={f.value}
                type="button"
                onClick={() => setSourceFilter(f.value)}
                className={`px-3 h-8 rounded-lg text-[12px] font-medium whitespace-nowrap transition-colors ${
                  sourceFilter === f.value
                    ? 'bg-primary text-on-primary shadow-sm'
                    : 'bg-surface-container-low text-on-surface-variant hover:bg-surface-container-high'
                }`}
              >
                {f.label}{' '}
                {f.value === '' ? `(${counts.total})` : `(${counts.by_source[f.value] ?? 0})`}
              </button>
            ))}
          </div>
        </div>
      </div>

      {/* Column headers */}
      <div className="hidden xl:grid grid-cols-12 gap-4 px-5 py-2 shrink-0 text-[12px] font-semibold uppercase tracking-wider text-on-surface-variant">
        <div className="col-span-4">Workload & Source</div>
        <div className="col-span-2">Agent & Storage</div>
        <div className="col-span-2">Schedule</div>
        <div className="col-span-2">Status</div>
        <div className="col-span-2 text-right">Actions</div>
      </div>

      {/* Job rows */}
      <div className="flex-1 min-h-0 overflow-y-auto flex flex-col gap-2.5 pr-0.5">
        {isLoading ? (
          [...Array(5)].map((_, i) => <SkeletonCard key={i} />)
        ) : total === 0 ? (
          <EmptyState
            icon={Archive}
            title="No backup jobs"
            description="Create your first backup job to start protecting your data."
            action={
              canOperate && (
                <button
                  type="button"
                  onClick={() => setShowNew(true)}
                  className="inline-flex items-center gap-1.5 px-4 h-9 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary/90 transition-colors"
                >
                  <Plus size={15} />
                  New Backup Job
                </button>
              )
            }
          />
        ) : (
          jobs.map((job) => (
            <JobRowCard
              key={job.id}
              job={job}
              isStarting={startingIds.includes(job.id)}
              onOpen={(id) => navigate(`/jobs/${id}`)}
              onRunNow={(j) => void runJobNow(j)}
              onToggle={(j) => void toggleJob(j)}
              onEdit={setEditId}
              canOperate={canOperate}
              canAdmin={canAdmin}
            />
          ))
        )}
      </div>

      <Pagination
        page={page}
        totalPages={Math.max(1, Math.ceil(total / JOBS_PER_PAGE))}
        total={total}
        perPage={JOBS_PER_PAGE}
        onPage={setPage}
      />

      {editId && (
        <EditJobModal jobId={editId} onClose={() => setEditId(null)} onSaved={loadJobs} />
      )}

      {showNew && <NewJobModal onClose={() => setShowNew(false)} onSaved={loadJobs} />}
    </Page>
  )
}

export default JobsPage
