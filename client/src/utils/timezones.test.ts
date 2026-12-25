import { describe, expect, it } from 'vitest'
import { timezoneOptions } from './timezones'

describe('timezoneOptions', () => {
  it('offers India', () => {
    expect(timezoneOptions('UTC', 'UTC')).toContain('Asia/Kolkata')
  })

  it('always includes the saved zone and the local zone, once each', () => {
    const options = timezoneOptions('America/Bogota', 'Asia/Kathmandu')
    expect(options).toContain('America/Bogota')
    expect(options).toContain('Asia/Kathmandu')
    expect(new Set(options).size).toBe(options.length)
  })
})
