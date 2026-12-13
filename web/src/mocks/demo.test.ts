import { describe, expect, it } from 'vitest'
import { seed } from './data'

describe('the demo scenario', () => {
  const s = seed('demo', false)

  it('starts signed in as the owner of a family of four', () => {
    expect(s.people.find((p) => p.id === s.session)).toMatchObject({ name: 'Alice', role: 'owner', superadmin: true })
    expect(s.people.filter((p) => p.account === 'acc_family').map((p) => p.name)).toEqual(['Alice', 'Bella', 'Carlos', 'Dana'])
  })

  it('has every kind of page: a module tab with pages, a personal setup and open questions', () => {
    expect(s.chores?.pages).toBeDefined()
    expect(s.modules.map((m) => m.id)).toContain('notes')
    expect(s.confirms?.some((c) => c.person === s.session)).toBe(true)
  })

  it('carries no stray names or ids', () => {
    expect(/Bob|kowalscy|nowak|marek|per_ola|per_kuba/i.test(JSON.stringify(s))).toBe(false)
  })

  it('names the module with a tab like its pages: Reminders, not chores', () => {
    const m = s.modules.find((x) => x.id === 'chores')
    expect(m?.manifest.name).toBe('Reminders')
    expect(m?.manifest.tab?.title).toEqual({ en: 'Reminders', pl: 'Przypomnienia' })
    expect(s.confirms?.every((c) => c.module_name === 'Reminders')).toBe(true)
  })
})
