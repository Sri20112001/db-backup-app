import { useCallback, useEffect, useMemo, useState } from 'react'
import { agentApi, connectionsApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { agentLifecycleOf, connectionBadge } from '@/utils/connectionStatus'
import { formatBytes } from '@/utils/format'
import type { Agent, DatabaseConnection, TableInfo } from '@/types'

export type ConnectionTab = 'databases' | 'settings'

export function useConnectionDetail(id: string) {
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()

  const [conn, setConn] = useState<DatabaseConnection | null>(null)
  const [agents, setAgents] = useState<Agent[]>([])
  const [isLoading, setIsLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [refreshing, setRefreshing] = useState(false)

  const [activeTab, setActiveTab] = useState<ConnectionTab>('databases')
  const [filter, setFilter] = useState('')
  const [tableFilter, setTableFilter] = useState('')
  const [copiedDb, setCopiedDb] = useState<string | null>(null)
  const [selectedDb, setSelectedDb] = useState<string | null>(null)
  const [tables, setTables] = useState<Record<string, TableInfo[]>>({})
  const [loadingTables, setLoadingTables] = useState<string | null>(null)
  const [tablesError, setTablesError] = useState<string | null>(null)

  // A background load keeps the page on screen, e.g. after saving an edit.
  const load = useCallback((background = false) => {
    if (!currentOrg || !id) return
    if (!background) setIsLoading(true)
    setLoadError(null)
    Promise.all([
      connectionsApi.get(currentOrg.id, id),
      agentApi.list(currentOrg.id, { limit: 200 }),
    ])
      .then(([c, a]) => {
        setConn(c)
        setAgents(a.data)
        setSelectedDb((prev) => prev ?? c.databases[0]?.name ?? null)
      })
      .catch((e: unknown) => setLoadError(e instanceof Error ? e.message : 'Connection not found.'))
      .finally(() => setIsLoading(false))
  }, [currentOrg, id])

  useEffect(() => {
    load()
  }, [load])

  const agentObj = conn ? (conn.agent ?? agents.find((a) => a.id === conn.agent_id)) : undefined
  const agentName = conn ? (conn.agent?.name ?? agentObj?.name ?? '—') : '—'
  const lifecycle = conn ? (conn.agent_lifecycle ?? agentLifecycleOf(agentObj)) : undefined
  const agentOnline = lifecycle ? lifecycle === 'ONLINE' : agentObj?.status === 'ONLINE'
  const badge = conn ? connectionBadge(conn) : null

  const filteredDatabases = useMemo(() => {
    if (!conn || !filter.trim()) return conn?.databases ?? []
    const q = filter.toLowerCase().trim()
    return conn.databases.filter((db) => db.name.toLowerCase().includes(q))
  }, [conn, filter])

  const visibleTables = useMemo(() => {
    if (!selectedDb || !tables[selectedDb]) return []
    if (!tableFilter.trim()) return tables[selectedDb]
    const q = tableFilter.toLowerCase().trim()
    return tables[selectedDb].filter(
      (t) => t.name.toLowerCase().includes(q) || (t.schema && t.schema.toLowerCase().includes(q)),
    )
  }, [tables, selectedDb, tableFilter])

  const selectedStats = useMemo(() => {
    const list = selectedDb ? tables[selectedDb] : null
    if (!list) return null
    const totalRows = list.reduce((acc, t) => acc + (t.rows > 0 ? t.rows : 0), 0)
    return { tableCount: list.length, totalRows }
  }, [tables, selectedDb])

  const fmtSize = (b: number) => (b >= 0 ? formatBytes(b) : '—')

  const fetchTables = async (dbName: string) => {
    setSelectedDb(dbName)
    setTablesError(null)
    setTableFilter('')
    if (tables[dbName] || !currentOrg || !conn) return

    setLoadingTables(dbName)
    try {
      const res = await connectionsApi.tables(currentOrg.id, conn.id, dbName)
      setTables((prev) => ({ ...prev, [dbName]: res.tables }))
    } catch (e) {
      setTablesError(e instanceof Error ? e.message : 'Could not inspect schema.')
    } finally {
      setLoadingTables(null)
    }
  }

  const handleCopy = (val: string) => {
    navigator.clipboard.writeText(val)
    setCopiedDb(val)
    setTimeout(() => setCopiedDb(null), 1500)
  }

  const handleRefresh = async () => {
    if (!currentOrg || !conn) return
    setRefreshing(true)
    try {
      const res = await connectionsApi.databases(currentOrg.id, conn.id)
      setConn({ ...conn, databases: res.databases, database_count: res.databases.length })
      addToast(
        'success',
        res.cached
          ? `Using cached list (${res.databases.length} databases)`
          : `Found ${res.databases.length} databases`,
      )
    } catch {
      addToast('error', 'Failed to refresh databases')
    } finally {
      setRefreshing(false)
    }
  }

  return {
    conn,
    agents,
    isLoading,
    loadError,
    refreshing,
    activeTab,
    setActiveTab,
    filter,
    setFilter,
    tableFilter,
    setTableFilter,
    copiedDb,
    selectedDb,
    tables,
    loadingTables,
    tablesError,
    agentName,
    lifecycle,
    agentOnline,
    badge,
    filteredDatabases,
    visibleTables,
    selectedStats,
    fmtSize,
    load,
    fetchTables,
    handleCopy,
    handleRefresh,
  }
}
