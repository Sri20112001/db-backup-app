import { describe, expect, it } from 'vitest'
import normalizeWindowsPath from './normalizeWindowsPath'

describe('normalizeWindowsPath', () => {
  it('cleans up Windows paths', () => {
    expect(normalizeWindowsPath('D:/Backups//daily/')).toBe('D:\\Backups\\daily')
    expect(normalizeWindowsPath('\\\\server\\share\\')).toBe('\\\\server\\share')
  })

  it('leaves Linux paths and bucket names alone', () => {
    expect(normalizeWindowsPath('/var/backups/daily')).toBe('/var/backups/daily')
    expect(normalizeWindowsPath('my-bucket/daily/a.zst')).toBe('my-bucket/daily/a.zst')
  })
})
