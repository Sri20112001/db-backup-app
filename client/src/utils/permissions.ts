import type { MemberRole } from '@/types'

export interface Permissions {
  /** Create and edit jobs, policies and connections; run, cancel, verify, restore. */
  canOperate: boolean
  /** Delete things, enable or disable jobs, manage agents, storage, members and org settings. */
  canAdmin: boolean
  /** Make, change or remove other owners. */
  canOwn: boolean
}

// Mirrors the RequireRole groups in the server's router.go. The server is the
// one that enforces them; this only avoids offering buttons that end in 403.
// An unknown role (a session saved before roles were stored) shows everything.
export function permissionsFor(role?: MemberRole): Permissions {
  const canAdmin = !role || role === 'OWNER' || role === 'ADMIN'
  return { canOwn: !role || role === 'OWNER', canAdmin, canOperate: canAdmin || role === 'OPERATOR' }
}
