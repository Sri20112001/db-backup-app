import { expect, it, vi } from 'vitest'
import { withCrossTabLock } from './crossTabLock'

it('never runs two holders at once without the Web Locks API', async () => {
  const disk = new Map<string, string>()
  vi.stubGlobal('navigator', {})
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => disk.get(k) ?? null,
    setItem: (k: string, v: string) => void disk.set(k, v),
    removeItem: (k: string) => void disk.delete(k),
  })
  let running = 0
  let most = 0
  const work = () =>
    withCrossTabLock('t', async () => {
      most = Math.max(most, ++running)
      await new Promise((r) => setTimeout(r, 20))
      running--
    })
  await Promise.all([work(), work(), work()])
  expect(most).toBe(1)
  expect(disk.size).toBe(0)
  vi.unstubAllGlobals()
})
