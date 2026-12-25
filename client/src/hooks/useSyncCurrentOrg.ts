import { useEffect } from 'react'
import { orgApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'

// Refreshes the stored organization when the app opens. The saved copy can be
// out of date: the role may have changed, or predate roles being stored.
export function useSyncCurrentOrg() {
  const orgId = useAuthStore((s) => s.currentOrg?.id)
  useEffect(() => {
    if (!orgId) return
    orgApi
      .list()
      .then((orgs) => {
        const fresh = orgs.find((o) => o.id === orgId)
        const { currentOrg, setCurrentOrg } = useAuthStore.getState()
        if (!fresh || currentOrg?.id !== orgId) return
        // Pages reload when this object changes, so replace it only if it did.
        if (fresh.role !== currentOrg.role || fresh.name !== currentOrg.name || fresh.user_limit !== currentOrg.user_limit) {
          setCurrentOrg({ ...currentOrg, ...fresh })
        }
      })
      .catch(() => { /* keep the saved copy */ })
  }, [orgId])
}
