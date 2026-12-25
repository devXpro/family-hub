// The admin alerts (internal/alerts): a watched module unhealthy for a family for 15 minutes, or not answering at
// all; and the resource alerts (kinds `memory` and `disk`, lib/resources.ts). An alert names the module, the family's
// account id or the container and since when, nothing more (docs/SECURITY.md).

import { isResourceAlert, type ResourceAlert } from './resources'
import type { AdminAlert, AdminModule, ModuleAlert } from './types'

/** adminBadge marks "Admin" when a module failed or an alert (of any kind) is active. */
export function adminBadge(modules: Pick<AdminModule, 'state'>[] | null | undefined, alerts: AdminAlert[] | null | undefined): boolean {
  return (modules ?? []).some((m) => m.state === 'failed') || (alerts ?? []).length > 0
}

/** moduleAlerts are the alerts of kind `module`: a module that does not work for a family or at all. */
export const moduleAlerts = (alerts: AdminAlert[] | null | undefined): ModuleAlert[] => (alerts ?? []).filter((a): a is ModuleAlert => a.kind === 'module')

/** resourceAlerts are the alerts of kinds `memory` and `disk`: the red dot on «Ресурсы». */
export const resourceAlerts = (alerts: AdminAlert[] | null | undefined): ResourceAlert[] => (alerts ?? []).filter(isResourceAlert)
/** ModuleAlerts are one module's alerts: the module as a whole (it answers no family) and its families, by account id. */
export interface ModuleAlerts {
  whole?: ModuleAlert
  accounts: ModuleAlert[]
}

export function alertsOf(alerts: AdminAlert[] | null | undefined, id: string): ModuleAlerts {
  const mine = moduleAlerts(alerts).filter((a) => a.module === id)
  const whole = mine.find((a) => !a.account)
  const accounts = mine.filter((a) => !!a.account).sort((x, y) => (x.account ?? '').localeCompare(y.account ?? ''))
  return whole ? { whole, accounts } : { accounts }
}
