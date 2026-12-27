import { describe, expect, it } from 'vitest'
import type { Alert } from '@/types'
import { acknowledge, markRead, resolve, updateAlerts, type AlertList } from './alertList'

const alert = (id: string, over: Partial<Alert> = {}) => ({ id, status: 'firing', read: false, ...over }) as Alert
const list = (over: Partial<AlertList> = {}): AlertList => ({
  alerts: [alert('a'), alert('b')], total: 60, unreadOnly: false, status: '', ...over,
})

describe('updateAlerts', () => {
  it('changes only the given alerts', () => {
    const next = updateAlerts(list(), acknowledge, ['a'])
    expect(next.alerts.map((a) => a.status)).toEqual(['acknowledged', 'firing'])
    expect(next.total).toBe(60)
  })

  it('drops alerts that stop matching the filters and lowers the total once', () => {
    const once = updateAlerts(list({ unreadOnly: true }), markRead, ['a'])
    expect(once.alerts.map((a) => a.id)).toEqual(['b'])
    expect(once.total).toBe(59)
    expect(updateAlerts(once, markRead, ['a']).total).toBe(59)
    expect(updateAlerts(list({ status: 'firing' }), resolve).alerts).toEqual([])
  })

  it('never reopens a resolved alert', () => {
    expect(acknowledge(alert('a', { status: 'resolved' })).status).toBe('resolved')
  })
})
