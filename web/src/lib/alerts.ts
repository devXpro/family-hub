// The admin alerts (internal/alerts): a watched module unhealthy for a family for 15 minutes, or not answering at
// all. An alert names the module, the family's account id and since when, nothing more (docs/SECURITY.md).

import type { AdminModule, ModuleAlert } from './types'

/** adminBadge marks Управление when a module failed or an alert is active. */
export function adminBadge(modules: Pick<AdminModule, 'state'>[] | null | undefined, alerts: ModuleAlert[] | null | undefined): boolean {
  return (modules ?? []).some((m) => m.state === 'failed') || (alerts ?? []).length > 0
}

/** ModuleAlerts are one module's alerts: the module as a whole (it answers no family) and its families, by account id. */
export interface ModuleAlerts {
  whole?: ModuleAlert
  accounts: ModuleAlert[]
}

export function alertsOf(alerts: ModuleAlert[] | null | undefined, id: string): ModuleAlerts {
  const mine = (alerts ?? []).filter((a) => a.module === id)
  const whole = mine.find((a) => !a.account)
  const accounts = mine.filter((a) => !!a.account).sort((x, y) => (x.account ?? '').localeCompare(y.account ?? ''))
  return whole ? { whole, accounts } : { accounts }
}
