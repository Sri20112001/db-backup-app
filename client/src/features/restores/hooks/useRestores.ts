import { useCallback, useEffect, useMemo, useState } from 'react'
import { agentApi, connectionsApi, restoreApi, runApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { useDebouncedValue } from '@/hooks/useDebouncedValue'
import { useOptimisticQuery } from '@/hooks/useOptimisticQuery'
import { useRealtimeStore } from '@/store/realtimeStore'
import type { Agent, BackupRun, DatabaseConnection, RestoreJob, RestoreStatus } from '@/types'

export const RESTORE_PER_PAGE = 8

export interface RestoreFormState {
  backup_run_id: string
  agent_id: string
  destination_path: string
  target_database: string
}

const INITIAL_FORM: RestoreFormState = {
  backup_run_id: '',
  agent_id: '',
  destination_path: '',
  target_database: '',
}

const EMPTY_LIST: { restores: RestoreJob[]; total: number } = { restores: [], total: 0 }

export function useRestores() {
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()

  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<RestoreStatus | ''>('')
  const [sort, setSort] = useState('newest')
  const [page, setPage] = useState(1)

  const [showWizard, setShowWizard] = useState(false)
  const [wizardStep, setWizardStep] = useState(0)
  const [recentRuns, setRecentRuns] = useState<BackupRun[]>([])
  const [agents, setAgents] = useState<Agent[]>([])
  const [connections, setConnections] = useState<DatabaseConnection[]>([])
  const [form, setForm] = useState<RestoreFormState>(INITIAL_FORM)
  const [isSubmitting, setIsSubmitting] = useState(false)

  const debouncedSearch = useDebouncedValue(search, 300)
  const restoresSeq = useRealtimeStore((s) => s.entitySeq.restores)
  const lastRunEvent = useRealtimeStore((s) => s.lastRunEvent)

  const fetchRestores = useMemo(() => {
    if (!currentOrg) return null
    return async () => {
      const res = await restoreApi.list(currentOrg.id, {
        page,
        limit: RESTORE_PER_PAGE,
        search: debouncedSearch || undefined,
        status: statusFilter || undefined,
        sort: 'created',
        order: sort === 'oldest' ? 'asc' : 'desc',
      })
      return { restores: res.data, total: res.total }
    }
  }, [currentOrg, page, debouncedSearch, statusFilter, sort])

  const onLoadError = useCallback(() => addToast('error', 'Failed to load restores'), [addToast])
  const { value, isLoading, reload: loadRestores } = useOptimisticQuery(EMPTY_LIST, fetchRestores, onLoadError)
  const { restores, total } = value

  useEffect(() => {
    setPage(1)
  }, [debouncedSearch, statusFilter, sort])

  useEffect(() => {
    if (restoresSeq > 0) loadRestores()
  }, [restoresSeq, loadRestores])

  useEffect(() => {
    if (!lastRunEvent) return
    const s = lastRunEvent.status ?? ''
    if (s === 'COMPLETED' || s === 'FAILED' || s === 'CANCELLED') {
      loadRestores()
    }
  }, [lastRunEvent, loadRestores])

  const openWizard = async () => {
    if (!currentOrg) return
    try {
      const [runs, ags, conns] = await Promise.all([
        runApi.list(currentOrg.id, { status: 'COMPLETED', limit: 50 }),
        agentApi.list(currentOrg.id, { limit: 200 }),
        connectionsApi.list(currentOrg.id, { limit: 200 }),
      ])
      setForm(INITIAL_FORM)
      setRecentRuns(runs.data)
      setAgents(ags.data)
      setConnections(conns.data)
      setShowWizard(true)
      setWizardStep(0)
    } catch {
      addToast('error', 'Failed to load data')
    }
  }

  const selectRun = (run: BackupRun) => {
    // Database restores must run on the connection's agent. Files default to
    // the agent that made the backup, which for local storage also holds it.
    const connection = connections.find((c) => c.id === run.backup_job?.connection_id)
    setForm((f) => ({
      ...f,
      backup_run_id: run.id,
      agent_id: connection?.agent_id ?? run.agent_id,
    }))
  }

  const handleCreate = async () => {
    if (!currentOrg) return
    setIsSubmitting(true)
    try {
      await restoreApi.create(currentOrg.id, {
        ...form,
        destination_path: form.destination_path.trim(),
        target_database: form.target_database.trim(),
        confirmed: true,
      })
      addToast('success', 'Restore job started')
      setShowWizard(false)
      setForm(INITIAL_FORM)
      loadRestores()
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to start restore')
    } finally {
      setIsSubmitting(false)
    }
  }

  const selectedRun = recentRuns.find((r) => r.id === form.backup_run_id)
  const selectedConnection = connections.find((c) => c.id === selectedRun?.backup_job?.connection_id)

  return {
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
  }
}
