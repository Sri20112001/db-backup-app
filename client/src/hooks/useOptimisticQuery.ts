import { useEffect, useState, useSyncExternalStore } from 'react'
import { OptimisticQuery } from '@/utils/optimisticQuery'

// Loads data and shows changes to it before the server confirms them.
// `fetcher` and `onLoadError` must be stable (useCallback): a new fetcher
// means new inputs and shows the loading state. Pass null to not load yet.
export function useOptimisticQuery<T>(
  initial: T,
  fetcher: (() => Promise<T>) | null,
  onLoadError?: (error: unknown) => void,
) {
  const [query] = useState(() => new OptimisticQuery<T>(initial))
  const { value, isLoading } = useSyncExternalStore(query.subscribe, query.getSnapshot)

  useEffect(() => {
    query.setFetcher(fetcher, { onLoadError })
    return query.stop
  }, [query, fetcher, onLoadError])

  return { value, isLoading, reload: query.reload, patchBase: query.patchBase, mutate: query.mutate }
}
