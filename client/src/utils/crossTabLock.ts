const LEASE_MS = 15_000
const SETTLE_MS = 40
const POLL_MS = 100

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

// Runs fn while no other tab of this app runs it under the same name.
//
// The Web Locks API does this properly but only exists on HTTPS and localhost.
// Self-hosted servers are often opened over plain HTTP, so there a lease in
// localStorage does the job: write a claim, let concurrent writes settle, and
// go ahead only if ours is the one that stuck. The lease expires, so a closed
// tab cannot block the others.
export async function withCrossTabLock<T>(name: string, fn: () => Promise<T>): Promise<T> {
  if (typeof navigator !== 'undefined' && navigator.locks) {
    return (await navigator.locks.request(name, fn)) as T
  }
  if (typeof localStorage === 'undefined') return fn()

  const key = `${name}-lock`
  const id = Math.random().toString(36).slice(2)
  const holder = () => {
    const [owner, until] = (localStorage.getItem(key) ?? '').split(':')
    return owner && Number(until) > Date.now() ? owner : null
  }
  for (;;) {
    if (!holder()) {
      localStorage.setItem(key, `${id}:${Date.now() + LEASE_MS}`)
      await sleep(SETTLE_MS)
      if (holder() === id) break
    }
    await sleep(POLL_MS)
  }
  try {
    return await fn()
  } finally {
    if (holder() === id) localStorage.removeItem(key)
  }
}
