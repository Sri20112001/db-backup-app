import { useCallback, useMemo, useState } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { agentApi, machineApi, jobApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { usePermissions } from '@/hooks/usePermissions'
import { useOptimisticQuery } from '@/hooks/useOptimisticQuery'
import type { Agent, Machine, BackupJob } from '@/types'
import { typeLabel } from '@/components/ui/typeLabel'
import { describeSchedule } from '@/utils/schedule'
import StatusBadge from '@/components/StatusBadge'
import { Page } from '@/components/Page'
import Pagination from '@/components/Pagination'
import { usePagination } from '@/hooks/usePagination'
import NewJobModal from '@/features/jobs/components/NewJobModal'
import { formatRelative } from '@/utils/format'
import { ChevronRight, Server, Loader2, Monitor, Archive, Pencil, Check, X } from 'lucide-react'

interface AgentDetail {
  agent: Agent | null
  machines: Machine[]
  jobs: BackupJob[]
}

const EMPTY_DETAIL: AgentDetail = { agent: null, machines: [], jobs: [] }

const AgentDetailPage = () => {
  const { id } = useParams<{ id: string }>()
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()
  const { canOperate, canAdmin } = usePermissions()
  const navigate = useNavigate()
  const [showNew, setShowNew] = useState(false)
  const [editingName, setEditingName] = useState(false)
  const [draftName, setDraftName] = useState('')

  const fetchDetail = useMemo(() => {
    if (!currentOrg || !id) return null
    return async (): Promise<AgentDetail> => {
      const [agent, machines, jobs] = await Promise.all([
        agentApi.get(currentOrg.id, id),
        machineApi.list(currentOrg.id),
        jobApi.list(currentOrg.id, { limit: 200 }),
      ])
      return {
        agent,
        machines: machines.filter((machine) => machine.agent_id === id),
        jobs: jobs.data.filter((job) => job.agent_id === id),
      }
    }
  }, [currentOrg, id])

  const onLoadError = useCallback(() => addToast('error', 'Failed to load agent'), [addToast])
  const { value, isLoading, reload, mutate } = useOptimisticQuery(EMPTY_DETAIL, fetchDetail, onLoadError)
  const { agent, machines, jobs } = value
  const pagedMachines = usePagination(machines, 4, id)
  const pagedJobs = usePagination(jobs, 4, id)

  const handleRename = async () => {
    const name = draftName.trim()
    if (!currentOrg || !id || !name) return
    setEditingName(false)
    try {
      await mutate({
        keys: [id],
        patch: (d) => (d.agent ? { ...d, agent: { ...d.agent, name } } : d),
        request: () => agentApi.rename(currentOrg.id, id, name),
      })
      addToast('success', 'Agent renamed')
    } catch {
      addToast('error', 'Failed to rename agent')
      // Bring back what they typed so they can try again.
      setDraftName(name)
      setEditingName(true)
    }
  }

  if (isLoading) {
    return (
      <div className="flex items-center justify-center h-64">
        <Loader2 size={32} className="text-outline animate-spin" />
      </div>
    )
  }

  if (!agent) return null

  return (
    <Page scroll>
      {/* Breadcrumb */}
      <div className="flex items-center gap-2 text-[12px] text-on-surface-variant">
        <button type="button" onClick={() => navigate('/agents')} className="hover:text-primary">
          Agents & Machines
        </button>
        <ChevronRight size={14} />
        <span className="text-primary font-medium">{agent.name}</span>
      </div>

      {/* Header card */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 p-5 rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm">
        <div className="flex items-center gap-4">
          <div className={`w-12 h-12 rounded-xl flex items-center justify-center ${agent.status === 'ONLINE' ? 'bg-primary-container/40 text-on-primary-container' : 'bg-surface-variant text-on-surface-variant'}`}>
            <Server size={24} />
          </div>
          <div>
            <h1 className="text-[20px] font-semibold text-on-surface flex items-center gap-2">
              {editingName ? (
                <>
                  <input
                    value={draftName}
                    onChange={(e) => setDraftName(e.target.value)}
                    maxLength={100}
                    autoFocus
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') void handleRename()
                      if (e.key === 'Escape') setEditingName(false)
                    }}
                    className="h-8 px-2 rounded-lg border border-surface-variant bg-surface-container-low text-[16px] text-on-surface focus:outline-none focus:ring-2 focus:ring-primary/20 focus:border-primary"
                  />
                  <button type="button" onClick={() => void handleRename()} aria-label="Save name"
                    className="p-1 rounded text-primary hover:bg-surface-container-high">
                    <Check size={15} />
                  </button>
                  <button type="button" onClick={() => setEditingName(false)} aria-label="Cancel rename"
                    className="p-1 rounded text-on-surface-variant hover:bg-surface-container-high">
                    <X size={15} />
                  </button>
                </>
              ) : (
                <>
                  {agent.name}
                  {canAdmin && (
                    <button type="button" aria-label="Rename agent"
                      onClick={() => { setDraftName(agent.name); setEditingName(true) }}
                      className="p-1 rounded text-on-surface-variant hover:text-primary hover:bg-surface-container-high transition-colors">
                      <Pencil size={14} />
                    </button>
                  )}
                </>
              )}
            </h1>
            <div className="flex items-center gap-2 mt-1">
              <StatusBadge status={agent.status} size="sm" />
              <span className="font-mono text-[12px] text-on-surface-variant">v{agent.version || '—'}</span>
              <span className="text-[12px] text-on-surface-variant">Last seen: {formatRelative(agent.last_seen_at)}</span>
            </div>
          </div>
        </div>
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
        {/* Machines */}
        <div className="flex flex-col gap-3">
          <h2 className="text-[13px] font-semibold text-on-surface-variant flex items-center gap-2">
            <Monitor size={14} />
            Registered Machines ({machines.length})
          </h2>
          {machines.length === 0 ? (
            <div className="p-5 rounded-xl bg-surface-container-lowest border border-surface-variant text-center text-[13px] text-on-surface-variant">
              No machines registered for this agent yet.
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              {pagedMachines.pageItems.map((m) => (
                <div key={m.id} className="p-4 rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm">
                  <div className="flex items-center justify-between">
                    <p className="text-[14px] font-semibold text-on-surface">{m.hostname}</p>
                    <span className="font-mono text-[11px] text-on-surface-variant">{m.ip_address}</span>
                  </div>
                  <p className="text-[12px] text-on-surface-variant mt-0.5">{m.os || '—'}</p>
                </div>
              ))}
              <Pagination
                page={pagedMachines.page}
                totalPages={pagedMachines.totalPages}
                total={pagedMachines.total}
                perPage={pagedMachines.perPage}
                onPage={pagedMachines.setPage}
              />
            </div>
          )}
        </div>

        {/* Backup jobs */}
        <div className="flex flex-col gap-3">
          <h2 className="text-[13px] font-semibold text-on-surface-variant flex items-center gap-2">
            <Archive size={14} />
            Assigned Backup Jobs ({jobs.length})
          </h2>
          {jobs.length === 0 ? (
            <div className="p-5 rounded-xl bg-surface-container-lowest border border-surface-variant text-center text-[13px] text-on-surface-variant">
              No backup jobs assigned to this agent.{' '}
              {canOperate && (
                <button type="button" onClick={() => setShowNew(true)} className="text-primary hover:underline">
                  Create one
                </button>
              )}
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              {pagedJobs.pageItems.map((job) => (
                <button
                  key={job.id}
                  type="button"
                  onClick={() => navigate(`/jobs/${job.id}`)}
                  className="flex items-center justify-between p-4 rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm hover:border-outline transition-all text-left"
                >
                  <div>
                    <p className="text-[14px] font-semibold text-on-surface">{job.name}</p>
                    <p className="text-[12px] text-on-surface-variant mt-0.5">
                      {typeLabel(job.source_type)} · {job.schedule ? describeSchedule(job.schedule.cron_expr, job.schedule.timezone) : 'No schedule'}
                    </p>
                  </div>
                  <StatusBadge status={job.enabled ? 'ENABLED' : 'DISABLED'} size="sm" />
                </button>
              ))}
              <Pagination
                page={pagedJobs.page}
                totalPages={pagedJobs.totalPages}
                total={pagedJobs.total}
                perPage={pagedJobs.perPage}
                onPage={pagedJobs.setPage}
              />
            </div>
          )}
        </div>
      </div>

      {/* Agent details */}
      <div className="p-5 rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm">
        <h3 className="text-[12px] font-semibold text-on-surface-variant mb-3">Agent Details</h3>
        <div className="grid grid-cols-2 md:grid-cols-4 gap-4 text-[13px]">
          {[
            { label: 'Agent ID', value: agent.id, mono: true },
            { label: 'Version', value: agent.version || '—', mono: true },
            { label: 'Status', value: agent.status },
            { label: 'Registered', value: formatRelative(agent.created_at) },
          ].map((item) => (
            <div key={item.label}>
              <p className="text-[11px] font-semibold text-on-surface-variant mb-0.5">{item.label}</p>
              <p className={`text-on-surface break-all ${item.mono ? 'font-mono text-[11px]' : 'font-medium'}`}>
                {item.value}
              </p>
            </div>
          ))}
        </div>
      </div>

      {showNew && (
        <NewJobModal onClose={() => setShowNew(false)} onSaved={reload} />
      )}
    </Page>
  )
}

export default AgentDetailPage
