import { ArrowRight, RotateCcw } from 'lucide-react'
import StatusBadge from '@/components/StatusBadge'
import EmptyState from '@/components/EmptyState'
import Pagination from '@/components/Pagination'
import SearchInput from '@/components/ui/SearchInput'
import SortSelect from '@/components/ui/SortSelect'
import { Page, PageHeader } from '@/components/Page'
import { formatDate, formatRelative } from '@/utils/format'
import type { RestoreStatus } from '@/types'
import { RESTORE_PER_PAGE, useRestores } from '../hooks/useRestores'
import { usePermissions } from '@/hooks/usePermissions'
import RestoreWizardModal from './RestoreWizardModal'

const RESTORE_STATUS_FILTERS: { label: string; value: RestoreStatus | '' }[] = [
  { label: 'All', value: '' },
  { label: 'Pending', value: 'PENDING' },
  { label: 'Running', value: 'RUNNING' },
  { label: 'Completed', value: 'COMPLETED' },
  { label: 'Failed', value: 'FAILED' },
]

const RestoresPage = () => {
  const { canOperate } = usePermissions()
  const {
    restores,
    isLoading,
    search,
    setSearch,
    statusFilter,
    setStatusFilter,
    sort,
    setSort,
    page,
    setPage,
    total,
    showWizard,
    setShowWizard,
    wizardStep,
    setWizardStep,
    recentRuns,
    agents,
    form,
    setForm,
    isSubmitting,
    selectedRun,
    selectedConnection,
    openWizard,
    selectRun,
    handleCreate,
  } = useRestores()

  return (
    <Page>
      <PageHeader
        title="Restores"
        description="Restore data from backup recovery points"
        actions={
          canOperate && (
            <button
              type="button"
              onClick={() => void openWizard()}
              className="flex items-center gap-2 px-4 h-9 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary/90 transition-colors shadow-sm"
            >
              <RotateCcw size={16} />
              New Restore
            </button>
          )
        }
      />

      {/* Search + filters */}
      <div className="flex flex-col lg:flex-row lg:items-center gap-3">
        <SearchInput
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          placeholder="Search by job or destination…"
          className="lg:max-w-xs"
        />
        <div className="flex items-center gap-1.5 overflow-x-auto">
          <SortSelect
            value={sort}
            onChange={setSort}
            options={[
              { label: 'Newest first', value: 'newest' },
              { label: 'Oldest first', value: 'oldest' },
            ]}
          />
          {RESTORE_STATUS_FILTERS.map((f) => (
            <button
              key={f.value}
              type="button"
              onClick={() => setStatusFilter(f.value)}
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

      {isLoading ? (
        <div className="flex flex-col gap-2">
          {[...Array(4)].map((_, i) => (
            <div key={i} className="animate-pulse h-16 rounded-xl bg-surface-container-lowest border border-surface-variant" />
          ))}
        </div>
      ) : total === 0 ? (
        <EmptyState
          icon={RotateCcw}
          title="No restore jobs"
          description="Restore jobs will appear here once you initiate a restore from a recovery point."
          action={
            canOperate && (
              <button
                type="button"
                onClick={() => void openWizard()}
                className="px-4 h-9 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary/90 transition-colors"
              >
                Start First Restore
              </button>
            )
          }
        />
      ) : (
        <div className="flex-1 min-h-0 overflow-y-auto flex flex-col gap-2 pr-0.5">
          {restores.map((r) => (
            <div
              key={r.id}
              className="flex items-center gap-4 p-4 rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm hover:border-outline transition-all"
            >
              <StatusBadge status={r.status} />
              <div className="flex-1 min-w-0">
                <p className="text-[14px] font-medium text-on-surface truncate">
                  {r.backup_run?.backup_job?.name ?? 'Unknown Job'}
                </p>
                <p className="inline-flex items-center gap-1 font-mono text-[11px] text-on-surface-variant truncate max-w-full">
                  <ArrowRight size={11} className="shrink-0" />
                  <span className="truncate">{r.destination_path || r.target_database || 'Original location'}</span>
                </p>
              </div>
              <div className="text-right shrink-0">
                <p className="text-[12px] text-on-surface-variant">{formatRelative(r.created_at)}</p>
                {r.completed_at && (
                  <p className="text-[11px] text-on-surface-variant">Done: {formatDate(r.completed_at)}</p>
                )}
              </div>
              {r.error_message && (
                <div
                  className="px-2 py-1 rounded bg-error-container text-on-error-container text-[11px] font-mono max-w-[200px] truncate"
                  title={r.error_message}
                >
                  {r.error_message}
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      <Pagination
        page={page}
        totalPages={Math.max(1, Math.ceil(total / RESTORE_PER_PAGE))}
        total={total}
        perPage={RESTORE_PER_PAGE}
        onPage={setPage}
      />

      {showWizard && (
        <RestoreWizardModal
          onClose={() => setShowWizard(false)}
          wizardStep={wizardStep}
          setWizardStep={setWizardStep}
          recentRuns={recentRuns}
          agents={agents}
          form={form}
          setForm={setForm}
          isSubmitting={isSubmitting}
          selectedRun={selectedRun}
          selectedConnection={selectedConnection}
          onSelectRun={selectRun}
          onSubmit={() => void handleCreate()}
        />
      )}
    </Page>
  )
}

export default RestoresPage
