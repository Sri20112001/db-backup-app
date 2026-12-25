import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import type { User, Organization } from '../types'
import { API_BASE_URL as BASE } from '../CONSTANTS'

const STORAGE_KEY = 'vaultguard-auth'

interface AuthState {
  user: User | null
  accessToken: string | null
  refreshToken: string | null
  currentOrg: Organization | null
  setAuth: (user: User, accessToken: string, refreshToken: string) => void
  setCurrentOrg: (org: Organization) => void
  logout: () => void
}

export const useAuthStore = create<AuthState>()(
  persist(
    (set, get) => ({
      user: null,
      accessToken: null,
      refreshToken: null,
      currentOrg: null,
      setAuth: (user, accessToken, refreshToken) => {
        set({ user, accessToken, refreshToken })
      },
      setCurrentOrg: (org) => set({ currentOrg: org }),
      logout: () => {
        const rt = get().refreshToken
        if (rt) {
          // Fire-and-forget: revoke server-side refresh token
          fetch(`${BASE}/auth/logout`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ refresh_token: rt }),
          }).catch(() => {})
        }
        set({ user: null, accessToken: null, refreshToken: null, currentOrg: null })
      },
    }),
    {
      name: STORAGE_KEY,
      partialize: (s) => ({
        user: s.user,
        currentOrg: s.currentOrg,
        accessToken: s.accessToken,
        refreshToken: s.refreshToken,
      }),
    }
  )
)

// Adopts the session another tab wrote to localStorage. Refresh tokens are
// single use, so a tab still holding an old one would get everybody signed
// out. The selected organization stays per tab unless the user changed.
export function syncSessionFromStorage() {
  if (typeof localStorage === 'undefined') return
  const raw = localStorage.getItem(STORAGE_KEY)
  if (!raw) return
  let stored: Partial<AuthState>
  try {
    stored = JSON.parse(raw).state ?? {}
  } catch {
    return
  }
  const { user, accessToken, refreshToken, currentOrg } = stored
  const mine = useAuthStore.getState()
  if (refreshToken === mine.refreshToken && accessToken === mine.accessToken) return
  useAuthStore.setState({
    user: user ?? null,
    accessToken: accessToken ?? null,
    refreshToken: refreshToken ?? null,
    ...(user?.id !== mine.user?.id ? { currentOrg: currentOrg ?? null } : {}),
  })
}

if (typeof window !== 'undefined') {
  window.addEventListener?.('storage', (e) => {
    if (e.key === STORAGE_KEY) syncSessionFromStorage()
  })
}
