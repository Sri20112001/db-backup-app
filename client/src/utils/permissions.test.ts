import { describe, expect, it } from 'vitest'
import { permissionsFor } from './permissions'

describe('permissionsFor', () => {
  it('matches the server role groups', () => {
    expect(permissionsFor('OWNER')).toEqual({ canOperate: true, canAdmin: true })
    expect(permissionsFor('ADMIN')).toEqual({ canOperate: true, canAdmin: true })
    expect(permissionsFor('OPERATOR')).toEqual({ canOperate: true, canAdmin: false })
    expect(permissionsFor('VIEWER')).toEqual({ canOperate: false, canAdmin: false })
  })

  it('does not hide anything while the role is unknown', () => {
    expect(permissionsFor(undefined)).toEqual({ canOperate: true, canAdmin: true })
  })
})
