import { beforeEach, describe, expect, it, vi } from 'vitest'
import { orgApi } from './api'
import { useAuthStore } from '../store/authStore'

const user = { id: 'u1', email: 'a@x.io', name: 'A' }
const KEY = 'vaultguard-auth'
let disk: Map<string, string>

const reply = (status: number, body: unknown = {}) => ({ status, ok: status < 400, json: async () => body })

// Serves /organizations only for the current access token, like the API does.
function serve(valid: string, refresh: (sent: string) => ReturnType<typeof reply>) {
  const refreshes: string[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/auth/refresh')) {
      const sent = JSON.parse(init!.body as string).refresh_token
      refreshes.push(sent)
      return refresh(sent)
    }
    const auth = (init?.headers as Record<string, string>)?.Authorization
    return auth === `Bearer ${valid}` ? reply(200, []) : reply(401)
  }))
  return refreshes
}

beforeEach(() => {
  vi.unstubAllGlobals()
  disk = new Map()
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => disk.get(k) ?? null,
    setItem: (k: string, v: string) => void disk.set(k, v),
    removeItem: (k: string) => void disk.delete(k),
  })
  vi.stubGlobal('window', { location: { pathname: '/vaultguard/jobs', href: '' } })
  vi.stubGlobal('navigator', {}) // plain HTTP: no Web Locks
  useAuthStore.setState({ user, accessToken: 'old', refreshToken: 'r1', currentOrg: null })
})

describe('session refresh', () => {
  it('refreshes once for concurrent requests and retries them', async () => {
    const refreshes = serve('new', () => reply(200, { access_token: 'new', refresh_token: 'r2' }))
    await Promise.all([orgApi.list(), orgApi.list()])
    expect(refreshes).toEqual(['r1'])
    expect(useAuthStore.getState().refreshToken).toBe('r2')
  })

  it('uses the tokens another tab already fetched instead of the spent one', async () => {
    const refreshes = serve('new', () => reply(401))
    disk.set(KEY, JSON.stringify({ state: { user, accessToken: 'new', refreshToken: 'r2' } }))
    await orgApi.list()
    expect(refreshes).toEqual([])
    expect(useAuthStore.getState()).toMatchObject({ user, accessToken: 'new', refreshToken: 'r2' })
  })

  it('keeps the session when the server is unavailable', async () => {
    serve('new', () => reply(502))
    await expect(orgApi.list()).rejects.toThrow(/not available/)
    expect(useAuthStore.getState()).toMatchObject({ user, refreshToken: 'r1' })
  })

  it('signs out when the server rejects the refresh token', async () => {
    serve('new', () => reply(401))
    await expect(orgApi.list()).rejects.toThrow('session expired')
    expect(useAuthStore.getState().user).toBeNull()
  })
})
