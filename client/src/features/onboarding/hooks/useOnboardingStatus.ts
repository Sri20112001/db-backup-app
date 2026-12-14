import { useCallback, useEffect, useState } from 'react'
import { agentApi, jobApi, storageApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import type { Agent } from '@/types'

export interface OnboardingStatus {
  hasStorage: boolean
  hasAgent: boolean
  hasJob: boolean
  allDone: boolean
  isLoading: boolean
  reload: () => void
}

// An agent row is created in PENDING state when an enrollment token is minted;
// only treat an agent as registered once it has actually enrolled (and isn't revoked).
export function isEnrolledAgent(agent: Agent): boolean {
  if (agent.lifecycle) {
    return agent.lifecycle !== 'PENDING' && agent.lifecycle !== 'REVOKED'
  }
  return agent.status === 'ONLINE' || Boolean(agent.installed_at)
}

// Derives setup progress from live resources rather than a stored flag, so the
// wizard and checklist stay accurate for returning users (and after a refresh).
export const useOnboardingStatus = (): OnboardingStatus => {
  const { currentOrg } = useAuthStore()
  const orgId = currentOrg?.id
  const [counts, setCounts] = useState({ hasStorage: false, hasAgent: false, hasJob: false })
  const [isLoading, setIsLoading] = useState(true)
  const [tick, setTick] = useState(0)

  useEffect(() => {
    if (!orgId) {
      setCounts({ hasStorage: false, hasAgent: false, hasJob: false })
      setIsLoading(false)
      return
    }
    let cancelled = false
    setIsLoading(true)
    Promise.all([
      storageApi.list(orgId).then((s) => s.length > 0).catch(() => false),
      agentApi.list(orgId, { limit: 100 }).then((a) => a.data.some(isEnrolledAgent)).catch(() => false),
      jobApi.list(orgId, { limit: 1 }).then((j) => j.total > 0).catch(() => false),
    ])
      .then(([hasStorage, hasAgent, hasJob]) => {
        if (cancelled) return
        setCounts({ hasStorage, hasAgent, hasJob })
      })
      .finally(() => {
        if (!cancelled) setIsLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [orgId, tick])

  const reload = useCallback(() => setTick((t) => t + 1), [])

  return {
    ...counts,
    allDone: counts.hasStorage && counts.hasAgent && counts.hasJob,
    isLoading,
    reload,
  }
}
