import { describe, expect, it } from 'vitest'
import { canApproveHere, openConfirms, type Confirm } from './confirms'

const NOW = Date.parse('2026-12-12T10:00:00Z')

const confirm = (over: Partial<Confirm> = {}): Confirm => ({
  id: 'ntf_1',
  module: 'chores',
  module_name: 'Chores',
  title: 'Hand over the chores?',
  requires: 'any',
  created_at: '2026-12-12T09:59:00.000Z',
  expires_at: '2026-12-12T10:05:00.000Z',
  web: true,
  ...over,
})

describe('openConfirms', () => {
  it('keeps the order the hub gave and drops what has run out (the hub drops it a little later)', () => {
    const list = [confirm({ id: 'a' }), confirm({ id: 'b', expires_at: '2026-12-12T09:59:59.000Z' }), confirm({ id: 'c', expires_at: '2026-12-12T10:00:00.000Z' }), confirm({ id: 'd' })]
    expect(openConfirms({ confirms: list }, NOW).map((c) => c.id)).toEqual(['a', 'd'])
  })

  it('reads null (what Go sends for none) and a missing list as none', () => {
    expect(openConfirms({ confirms: null }, NOW)).toEqual([])
    expect(openConfirms(undefined, NOW)).toEqual([])
  })
})

describe('canApproveHere', () => {
  it('only a question that is `requires: any` and that the hub marks web', () => {
    expect(canApproveHere(confirm())).toBe(true)
    expect(canApproveHere(confirm({ web: false }))).toBe(false)
    expect(canApproveHere(confirm({ requires: 'device' }))).toBe(false)
    expect(canApproveHere(confirm({ requires: 'device', web: true }))).toBe(false)
  })
})
