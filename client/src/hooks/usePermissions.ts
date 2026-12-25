import { useAuthStore } from '@/store/authStore'
import { permissionsFor, type Permissions } from '@/utils/permissions'

export const usePermissions = (): Permissions =>
  permissionsFor(useAuthStore((s) => s.currentOrg?.role))
