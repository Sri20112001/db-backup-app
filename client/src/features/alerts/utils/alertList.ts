import type { Alert, AlertStatus } from '@/types'

export interface AlertList {
  alerts: Alert[]
  total: number
  /** The filters this page was loaded with. */
  unreadOnly: boolean
  status: AlertStatus | ''
}

export const markRead = (alert: Alert): Alert => (alert.read ? alert : { ...alert, read: true })

export const acknowledge = (alert: Alert): Alert =>
  alert.status === 'firing' ? { ...alert, status: 'acknowledged' } : alert

export const resolve = (alert: Alert): Alert =>
  alert.status === 'resolved' ? alert : { ...alert, status: 'resolved' }

// Changes the given alerts (all of them without `ids`) and drops the ones that
// no longer match the filters, as a refetch would.
export function updateAlerts(list: AlertList, change: (alert: Alert) => Alert, ids?: string[]): AlertList {
  const alerts = list.alerts
    .map((a) => (!ids || ids.includes(a.id) ? change(a) : a))
    .filter((a) => (!list.unreadOnly || !a.read) && (!list.status || a.status === list.status))
  return { ...list, alerts, total: list.total - (list.alerts.length - alerts.length) }
}
