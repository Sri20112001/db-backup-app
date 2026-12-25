import { describe, expect, it, vi } from 'vitest'
import { OptimisticQuery } from './optimisticQuery'

type Row = { id: string; on: boolean }

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 5))
const set = (id: string, on: boolean) => (rows: Row[]) => rows.map((r) => (r.id === id ? { ...r, on } : r))
const off = (...ids: string[]): Row[] => ids.map((id) => ({ id, on: false }))

async function loaded(fetcher: () => Promise<Row[]>, onLoadError?: () => void) {
  const query = new OptimisticQuery<Row[]>([])
  query.setFetcher(fetcher, { onLoadError })
  await flush()
  return query
}

describe('OptimisticQuery', () => {
  it('shows a change before the server answers and keeps it afterwards', async () => {
    let server = off('a')
    const query = await loaded(async () => server)
    const request = deferred<void>()
    const done = query.mutate({ keys: ['a'], patch: set('a', true), request: () => request.promise })
    expect(query.getSnapshot().value[0].on).toBe(true)

    server = [{ id: 'a', on: true }]
    request.resolve()
    await done
    expect(query.getSnapshot().value[0].on).toBe(true)
    await flush()
    expect(query.getSnapshot().value[0].on).toBe(true)
  })

  it('undoes only the failed change and keeps data that arrived meanwhile', async () => {
    let server = off('a', 'b')
    const query = await loaded(async () => server)
    const request = deferred<void>()
    const done = query.mutate({ keys: ['a'], patch: set('a', true), request: () => request.promise })

    server = [...off('a'), { id: 'b', on: true }]
    query.reload()
    await flush()
    expect(query.getSnapshot().value.map((r) => r.on)).toEqual([true, true])

    request.reject(new Error('nope'))
    await expect(done).rejects.toThrow('nope')
    expect(query.getSnapshot().value.map((r) => r.on)).toEqual([false, true])
  })

  it('ignores a response that was read before the change was saved', async () => {
    const stale = deferred<Row[]>()
    const responses: Promise<Row[]>[] = [
      Promise.resolve(off('a')),
      stale.promise,
      Promise.resolve([{ id: 'a', on: true }]),
    ]
    const query = await loaded(() => responses.shift()!)
    query.reload()
    await flush()

    await query.mutate({ keys: ['a'], patch: set('a', true), request: async () => {} })
    stale.resolve(off('a'))
    await Promise.resolve()
    expect(query.getSnapshot().value[0].on).toBe(true)
    await flush()
    expect(query.getSnapshot().value[0].on).toBe(true)
  })

  it('sends changes to the same row in order, even after a failure', async () => {
    const query = await loaded(async () => off('a', 'b'))
    const first = deferred<void>()
    const sent: string[] = []
    const send = (name: string, promise: Promise<void>) => () => { sent.push(name); return promise }

    const one = query.mutate({ keys: ['a'], patch: set('a', true), request: send('a on', first.promise) })
    const two = query.mutate({ keys: ['a'], patch: set('a', false), request: send('a off', Promise.resolve()) })
    const other = query.mutate({ keys: ['b'], patch: set('b', true), request: send('b on', Promise.resolve()) })
    await other
    expect(sent).toEqual(['a on', 'b on'])
    expect(query.getSnapshot().value[0].on).toBe(false)

    first.reject(new Error('nope'))
    await expect(one).rejects.toThrow()
    await two
    expect(sent).toEqual(['a on', 'b on', 'a off'])
  })

  it('shows the loading state for new inputs but not for a reload', async () => {
    const query = await loaded(async () => off('a'))
    const seen: boolean[] = []
    query.subscribe(() => seen.push(query.getSnapshot().isLoading))
    query.reload()
    await flush()
    expect(seen).toEqual([false])

    query.setFetcher(async () => off('b'))
    expect(query.getSnapshot().isLoading).toBe(true)
    await flush()
    expect(query.getSnapshot()).toEqual({ value: off('b'), isLoading: false })
  })

  it('reports a failed load once and stays quiet after a failed change', async () => {
    const onLoadError = vi.fn()
    const query = await loaded(async () => { throw new Error('offline') }, onLoadError)
    expect(onLoadError).toHaveBeenCalledTimes(1)
    expect(query.getSnapshot().isLoading).toBe(false)

    await query.mutate({ keys: ['a'], patch: (r) => r, request: () => Promise.reject(new Error('offline')) }).catch(() => {})
    await flush()
    expect(onLoadError).toHaveBeenCalledTimes(1)
  })

  it('makes one request for reloads in the same tick', async () => {
    const fetcher = vi.fn(async () => off('a'))
    const query = await loaded(fetcher)
    query.reload()
    query.reload()
    await flush()
    expect(fetcher).toHaveBeenCalledTimes(2)
  })
})
