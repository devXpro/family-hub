import { describe, expect, it } from 'vitest'
import { adminBadge, alertsOf, moduleAlerts, resourceAlerts } from './alerts'
import type { AdminAlert, ModuleAlert } from './types'

const since = '2026-11-30T14:05:00.000Z'
const alerts: ModuleAlert[] = [
  { kind: 'module', module: 'school', since },
  { kind: 'module', module: 'school', account: 'acc_b', since },
  { kind: 'module', module: 'school', account: 'acc_a', since },
  { kind: 'module', module: 'photos', account: 'acc_c', since },
]

describe('adminBadge', () => {
  it('marks "Admin" when a module failed or an alert is active', () => {
    expect(adminBadge([{ state: 'running' }], [])).toBe(false)
    expect(adminBadge([{ state: 'running' }, { state: 'failed' }], [])).toBe(true)
    expect(adminBadge([{ state: 'running' }], [{ kind: 'module', module: 'school', account: 'acc_a', since }])).toBe(true)
  })

  it('copes with lists that are not loaded yet or null', () => {
    expect(adminBadge(undefined, undefined)).toBe(false)
    expect(adminBadge(undefined, null)).toBe(false)
    expect(adminBadge(null, [{ kind: 'module', module: 'school', since }])).toBe(true)
  })
})

describe('alertsOf', () => {
  it('splits a module’s alerts into the module as a whole and its families, sorted', () => {
    expect(alertsOf(alerts, 'school')).toEqual({
      whole: { kind: 'module', module: 'school', since },
      accounts: [
        { kind: 'module', module: 'school', account: 'acc_a', since },
        { kind: 'module', module: 'school', account: 'acc_b', since },
      ],
    })
    expect(alertsOf(alerts, 'photos')).toEqual({ accounts: [{ kind: 'module', module: 'photos', account: 'acc_c', since }] })
    expect(alertsOf(null, 'school')).toEqual({ accounts: [] })
  })
})

describe('resource alerts', () => {
  const memory: AdminAlert = { kind: 'memory', module: 'school', role: 'worker', container: 'fh-mod-school.w-1', percent: 94, since }
  const disk: AdminAlert = { kind: 'disk', free_percent: 8, since }
  const mixed: AdminAlert[] = [...alerts, memory, disk]

  it('are kept apart from the modules’ alerts', () => {
    expect(resourceAlerts(mixed)).toEqual([memory, disk])
    expect(moduleAlerts(mixed)).toEqual(alerts)
    expect(resourceAlerts(null)).toEqual([])
  })

  it('never count as a module’s own alert, but mark «Admin»', () => {
    expect(alertsOf([memory], 'school')).toEqual({ accounts: [] })
    expect(adminBadge([{ state: 'running' }], [disk])).toBe(true)
  })
})
