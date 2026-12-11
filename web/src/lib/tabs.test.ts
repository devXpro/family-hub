import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { HouseHeart } from 'lucide-react'
import * as lucide from 'lucide-react'
import { beforeAll, describe, expect, it } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { badgeClass, canPin, hasTab, hostOf, isEmptyDocument, isPinned, moduleScreenPath, refreshMs, registerTabLabels, tabDefs, tabIcon, TAB_ICONS, tabLabel, withPinned, type TabDocument } from './tabs'
import type { AccountModule } from './types'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

const mod = (id: string, over: Partial<AccountModule> = {}): AccountModule => ({
  id,
  name: id,
  description: '',
  enabled: true,
  configured: true,
  healthy: true,
  mcp_url: `https://hub.example.com/mcp/${id}`,
  ...over,
})

describe('the icon map', () => {
  // docs/snippets/tab-icons.json is written from contract.TabIcons: the same names, the same lucide icons.
  const file = JSON.parse(readFileSync(resolve(process.cwd(), '../docs/snippets/tab-icons.json'), 'utf8')) as {
    icons: Record<string, { sf_symbol: string; lucide: string }>
  }

  it('has exactly the names of the contract', () => {
    expect(Object.keys(TAB_ICONS).sort()).toEqual(Object.keys(file.icons).sort())
  })

  it.each(Object.entries(file.icons))('%s draws lucide %s', (name, icon) => {
    const component = (lucide as unknown as Record<string, unknown>)[icon.lucide]
    expect(component, `lucide has no ${icon.lucide}`).toBeDefined()
    expect(TAB_ICONS[name]).toBe(component)
  })

  it('gives a name this hub does not know a plain list', () => {
    expect(tabIcon('from-the-future')).toBe(lucide.LayoutList)
    expect(tabIcon(undefined)).toBe(lucide.LayoutList)
    expect(tabIcon('bell')).toBe(lucide.Bell)
  })
})

describe('tab definitions', () => {
  const tab = { title: { en: 'Chores', pl: 'Obowiązki' }, icon: 'checklist' }

  it('makes one tab per module that is on and declares a tab, in the order of the account', () => {
    const defs = tabDefs([mod('school'), mod('chores', { tab }), mod('garden', { tab: { title: { en: 'Garden' }, icon: 'leaf' } }), mod('off', { tab, enabled: false })])
    expect(defs.map((d) => [d.id, d.root, d.label, d.icon])).toEqual([
      ['tab:chores', '/tab/chores', 'moduletab.chores', TAB_ICONS.checklist],
      ['tab:garden', '/tab/garden', 'moduletab.garden', TAB_ICONS.leaf],
    ])
  })

  it('has none while the account loads or when no module has a tab', () => {
    expect(tabDefs(undefined)).toEqual([])
    expect(tabDefs(null)).toEqual([])
    expect(tabDefs([mod('school')])).toEqual([])
  })

  it('counts a tab only for a module that is switched on', () => {
    expect(hasTab(mod('a', { tab }))).toBe(true)
    expect(hasTab(mod('a', { tab, enabled: false }))).toBe(false)
    expect(hasTab(mod('a'))).toBe(false)
  })

  it('reads the label in the language of the person, else English', () => {
    expect(tabLabel(tab, 'pl')).toBe('Obowiązki')
    expect(tabLabel(tab, 'de')).toBe('Chores')
    expect(tabLabel({ title: { pl: 'Obowiązki' }, icon: 'bell' }, 'de')).toBe('Obowiązki')
  })

  it('registers the label with i18next, so the shell finds it under moduletab.<id>', () => {
    registerTabLabels([mod('chores', { tab }), mod('other', { tab: { title: { en: 'Other' }, icon: 'bell' } })], 'pl')
    expect(i18n.t('moduletab.chores', { lng: 'pl' })).toBe('Obowiązki')
    // A language the manifest has no label for gets English.
    expect(i18n.t('moduletab.other', { lng: 'pl' })).toBe('Other')
  })
})

describe('tab pins', () => {
  const tab = { title: { en: 'Chores' }, icon: 'checklist' }
  const pinned = (p: boolean | undefined) => ({ ...tab, ...(p !== undefined && { pinned: p }) })

  it('puts only the pinned modules in the tab bar when the hub sends pins', () => {
    const defs = tabDefs([mod('a', { tab: pinned(true) }), mod('b', { tab: pinned(false) }), mod('c', { tab: pinned(true) })])
    expect(defs.map((d) => d.id)).toEqual(['tab:a', 'tab:c'])
  })

  it('has no tab when nothing is pinned (a pin never set is off)', () => {
    expect(tabDefs([mod('a', { tab: pinned(false) }), mod('b', { tab: pinned(false) })])).toEqual([])
  })

  it('puts every module with a tab in the bar on a hub without pins, as before', () => {
    expect(tabDefs([mod('a', { tab: pinned(undefined) }), mod('b', { tab: pinned(undefined) })]).map((d) => d.id)).toEqual(['tab:a', 'tab:b'])
  })

  it('knows whether the hub has pins, and whether a tab is in the bar', () => {
    expect(canPin(pinned(false))).toBe(true)
    expect(canPin(pinned(true))).toBe(true)
    expect(canPin(pinned(undefined))).toBe(false)
    expect(isPinned(pinned(true))).toBe(true)
    expect(isPinned(pinned(false))).toBe(false)
    expect(isPinned(pinned(undefined))).toBe(true)
  })

  it('links a pinned module to its tab and any other to the screen without a tab', () => {
    expect(moduleScreenPath(mod('a', { tab: pinned(true) }))).toBe('/tab/a')
    expect(moduleScreenPath(mod('a', { tab: pinned(undefined) }))).toBe('/tab/a')
    expect(moduleScreenPath(mod('a', { tab: pinned(false) }))).toBe('/module/a')
  })

  it('changes the pin of one module only, and none that has no tab', () => {
    const modules = [mod('a', { tab: pinned(false) }), mod('b', { tab: pinned(false) }), mod('c')]
    expect(withPinned(modules, 'a', true).map((m) => m.tab?.pinned)).toEqual([true, false, undefined])
    expect(withPinned(modules, 'c', true)[2]).toEqual(modules[2])
    expect(withPinned(undefined, 'a', true)).toEqual([])
    // the account it came from is untouched: the cache's rollback needs it
    expect(modules[0].tab?.pinned).toBe(false)
  })
})

describe('the document', () => {
  const doc = (over: Partial<TabDocument>): TabDocument => ({ version: 1, sections: [], ...over })

  it('is empty when no section has a row, also when Go sends null', () => {
    expect(isEmptyDocument(doc({ sections: [] }))).toBe(true)
    expect(isEmptyDocument(doc({ sections: null }))).toBe(true)
    expect(isEmptyDocument(doc({ sections: [{ id: 'a', rows: [] }, { id: 'b', rows: null }] }))).toBe(true)
    expect(isEmptyDocument(doc({ sections: [{ id: 'a', rows: [] }, { id: 'b', rows: [{ id: 'r', title: 'x' }] }] }))).toBe(false)
  })

  it('refreshes after refresh_after seconds, 15 to 3600, else never', () => {
    expect(refreshMs(doc({ refresh_after: 60 }))).toBe(60_000)
    expect(refreshMs(doc({ refresh_after: 15 }))).toBe(15_000)
    expect(refreshMs(doc({ refresh_after: 3600 }))).toBe(3_600_000)
    expect(refreshMs(doc({ refresh_after: 0 }))).toBe(false)
    expect(refreshMs(doc({ refresh_after: 5 }))).toBe(false)
    expect(refreshMs(doc({}))).toBe(false)
    expect(refreshMs(undefined)).toBe(false)
  })

  it('shows the host of an https URL and refuses anything else', () => {
    expect(hostOf('https://example.com/a/b?c=d')).toBe('example.com')
    expect(hostOf('https://example.com:8443/x')).toBe('example.com:8443')
    expect(hostOf('http://example.com')).toBeUndefined()
    expect(hostOf('javascript:alert(1)')).toBeUndefined()
    expect(hostOf('not a url')).toBeUndefined()
    expect(hostOf(undefined)).toBeUndefined()
  })

  it('gives every tone its colours, and an unknown tone the neutral ones', () => {
    expect(badgeClass('success')).toContain('text-success-text')
    expect(badgeClass('warning')).toContain('text-warning-text')
    expect(badgeClass('danger')).toContain('text-danger-text')
    expect(badgeClass('accent')).toContain('bg-accent-tint')
    expect(badgeClass('neutral')).toBe(badgeClass(undefined))
    expect(badgeClass('rainbow')).toBe(badgeClass('neutral'))
  })
})
