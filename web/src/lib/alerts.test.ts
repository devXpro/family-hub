import { describe, expect, it } from 'vitest'
import { adminBadge, alertsOf } from './alerts'
import type { ModuleAlert } from './types'

const since = '2026-11-30T14:05:00.000Z'
const alerts: ModuleAlert[] = [
  { module: 'school', since },
  { module: 'school', account: 'acc_b', since },
  { module: 'school', account: 'acc_a', since },
  { module: 'photos', account: 'acc_c', since },
]

describe('adminBadge', () => {
  it('marks Управление when a module failed or an alert is active', () => {
    expect(adminBadge([{ state: 'running' }], [])).toBe(false)
    expect(adminBadge([{ state: 'running' }, { state: 'failed' }], [])).toBe(true)
    expect(adminBadge([{ state: 'running' }], [{ module: 'school', account: 'acc_a', since }])).toBe(true)
  })

  it('copes with lists that are not loaded yet or null', () => {
    expect(adminBadge(undefined, undefined)).toBe(false)
    expect(adminBadge(undefined, null)).toBe(false)
    expect(adminBadge(null, [{ module: 'school', since }])).toBe(true)
  })
})

describe('alertsOf', () => {
  it('splits a module’s alerts into the module as a whole and its families, sorted', () => {
    expect(alertsOf(alerts, 'school')).toEqual({
      whole: { module: 'school', since },
      accounts: [
        { module: 'school', account: 'acc_a', since },
        { module: 'school', account: 'acc_b', since },
      ],
    })
    expect(alertsOf(alerts, 'photos')).toEqual({ accounts: [{ module: 'photos', account: 'acc_c', since }] })
    expect(alertsOf(null, 'school')).toEqual({ accounts: [] })
  })
})
