import { describe, expect, it } from 'vitest'
import { permissionsFor } from './permissions'

describe('permissionsFor', () => {
  it('matches the server role groups', () => {
    expect(permissionsFor('OWNER')).toEqual({ canOperate: true, canAdmin: true, canOwn: true })
    expect(permissionsFor('ADMIN')).toEqual({ canOperate: true, canAdmin: true, canOwn: false })
    expect(permissionsFor('OPERATOR')).toEqual({ canOperate: true, canAdmin: false, canOwn: false })
    expect(permissionsFor('VIEWER')).toEqual({ canOperate: false, canAdmin: false, canOwn: false })
  })

  it('does not hide anything while the role is unknown', () => {
    expect(permissionsFor(undefined)).toEqual({ canOperate: true, canAdmin: true, canOwn: true })
  })
})
