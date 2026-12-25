export type Patch<T> = (value: T) => T

export interface OptimisticSnapshot<T> {
  /** Server data with every unconfirmed change applied on top. */
  value: T
  /** True only while data for new inputs loads, never for a background reload. */
  isLoading: boolean
}

export interface Mutation<T, R> {
  /**
   * Mutations that share a key are sent one at a time, in click order, so a
   * quick off/on can't reach the server as on/off.
   */
  keys: string[]
  /**
   * The change to show right away. It is applied again whenever server data
   * arrives, so it must do nothing to data that already contains the change.
   */
  patch: Patch<T>
  request: () => Promise<R>
  /** What to keep once the server confirms. Defaults to `patch`. */
  commit?: (value: T, result: R) => T
}

export interface OptimisticQueryOptions {
  onLoadError?: (error: unknown) => void
}

// Holds the last server response and the changes the server has not confirmed
// yet. Rolling back is dropping a change, so data that arrived in the meantime
// survives a failure.
export class OptimisticQuery<T> {
  private base: T
  private pending: { patch: Patch<T> }[] = []
  private isLoading = true
  private snapshot: OptimisticSnapshot<T>
  private listeners = new Set<() => void>()
  private fetcher: (() => Promise<T>) | null = null
  private options: OptimisticQueryOptions = {}
  private loadSeq = 0
  private reloadTimer: ReturnType<typeof setTimeout> | null = null
  private queues = new Map<string, Promise<unknown>>()

  constructor(initial: T) {
    this.base = initial
    this.snapshot = { value: initial, isLoading: true }
  }

  getSnapshot = () => this.snapshot

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }

  /** Point at new inputs (org, page, filters) and load them. */
  setFetcher = (fetcher: (() => Promise<T>) | null, options: OptimisticQueryOptions = {}) => {
    this.stop()
    this.fetcher = fetcher
    this.options = options
    if (!fetcher) return
    this.isLoading = true
    this.emit()
    this.scheduleReload(true)
  }

  /** Refresh in the background, keeping the current data on screen. */
  reload = () => this.scheduleReload(true)

  /** Ignore responses in flight. Mutations still finish. */
  stop = () => {
    this.loadSeq++
    this.fetcher = null
    if (this.reloadTimer) clearTimeout(this.reloadTimer)
    this.reloadTimer = null
  }

  /** Change the server data itself, for updates pushed by the server. */
  patchBase = (patch: Patch<T>) => {
    this.base = patch(this.base)
    this.emit()
  }

  /** Show a change now and undo it if the request fails. Rejects on failure. */
  mutate = async <R>({ keys, patch, request, commit }: Mutation<T, R>): Promise<R> => {
    const entry = { patch }
    this.pending.push(entry)
    this.emit()

    const result = Promise.all(keys.map((key) => this.queues.get(key))).then(request)
    const settled = result.catch(() => {})
    for (const key of keys) this.queues.set(key, settled)

    try {
      const response = await result
      this.base = commit ? commit(this.base, response) : patch(this.base)
      return response
    } finally {
      this.pending = this.pending.filter((p) => p !== entry)
      for (const key of keys) {
        if (this.queues.get(key) === settled) this.queues.delete(key)
      }
      this.emit()
      // Also drops any response read before this change reached the database.
      this.scheduleReload(false)
    }
  }

  // Callers often fire together (a mutation and the socket event it causes),
  // so reloads in the same tick become one request.
  private scheduleReload(reportError: boolean) {
    if (!this.fetcher) return
    this.loadSeq++
    if (this.reloadTimer) clearTimeout(this.reloadTimer)
    this.reloadTimer = setTimeout(() => {
      this.reloadTimer = null
      void this.load(reportError)
    }, 0)
  }

  private async load(reportError: boolean) {
    if (!this.fetcher) return
    const seq = ++this.loadSeq
    try {
      const value = await this.fetcher()
      if (seq !== this.loadSeq) return
      this.base = value
    } catch (error) {
      if (seq !== this.loadSeq) return
      if (reportError || this.isLoading) this.options.onLoadError?.(error)
    }
    this.isLoading = false
    this.emit()
  }

  private emit() {
    this.snapshot = {
      value: this.pending.reduce((value, { patch }) => patch(value), this.base),
      isLoading: this.isLoading,
    }
    this.listeners.forEach((listener) => listener())
  }
}
