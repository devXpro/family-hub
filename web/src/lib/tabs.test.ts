import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { HouseHeart } from 'lucide-react'
import * as lucide from 'lucide-react'
import { beforeAll, describe, expect, it } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { badgeClass, canPin, filterRows, leadColumn, leadOf, menuActions, monogramOf, previewOf, sectionPagePath, tapActionOf, isStatusIcon, STATUS_ICONS, hasAnyPage, hasPage, knownBlocks, rowPagePath, splitHeaderActions, tintsFirstAction, hasTab, hostOf, isEmptyDocument, isPinned, moduleScreenPath, refreshMs, registerTabLabels, tabDefs, tabIcon, TAB_ICONS, tabLabel, withPinned, type TabDocument } from './tabs'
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

  it('has every name of the contract', () => {
    // The snippet may be older than this app (a name added to the contract draws here first), never newer.
    expect(Object.keys(TAB_ICONS)).toEqual(expect.arrayContaining(Object.keys(file.icons)))
  })

  it('has the names of the polish round, with the status ones marked', () => {
    const lucideOf = (name: string) => TAB_ICONS[name]
    const expected: Record<string, string> = {
      done: 'CircleCheck',
      failed: 'CircleX',
      skipped: 'CircleMinus',
      attention: 'TriangleAlert',
      waiting: 'Hourglass',
      laptop: 'Laptop',
      server: 'Server',
      link: 'Link',
      key: 'KeyRound',
      faceid: 'ScanFace',
      pencil: 'Pencil',
      trash: 'Trash2',
      eye: 'Eye',
      checkmark: 'Check',
      pause: 'Pause',
      play: 'Play',
      pin: 'Pin',
      qrcode: 'ScanQrCode',
      reset: 'RotateCcw',
      disconnect: 'CircleX',
    }
    for (const [name, icon] of Object.entries(expected)) expect(lucideOf(name), name).toBe((lucide as unknown as Record<string, unknown>)[icon])
    expect(STATUS_ICONS).toEqual(['done', 'failed', 'skipped', 'attention', 'waiting'])
    expect(isStatusIcon('done')).toBe(true)
    expect(isStatusIcon('laptop')).toBe(false)
  })

  it('draws the new "plus" as lucide Plus', () => {
    expect(TAB_ICONS.plus).toBe(lucide.Plus)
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

describe('rows with pages and the header', () => {
  const m = (pinned?: boolean) => ({ id: 'chores', tab: { title: { en: 'Chores' }, icon: 'list', ...(pinned !== undefined && { pinned }) } })

  it('a row’s page lives under the module’s own screen, ids encoded', () => {
    expect(rowPagePath(m(), 'today', 'r1')).toBe('/tab/chores/today/r1')
    expect(rowPagePath(m(false), 'to day', 'r/1')).toBe('/module/chores/to%20day/r%2F1')
  })

  it('a row has a page only when it says so and the hub serves pages', () => {
    expect(hasPage({ page: true }, { tab_pages: true })).toBe(true)
    expect(hasPage({ page: true }, { tab_pages: false })).toBe(false)
    expect(hasPage({ page: true }, undefined)).toBe(false)
    expect(hasPage({}, { tab_pages: true })).toBe(false)
    expect(hasAnyPage({ version: 1, sections: [{ id: 's', rows: [{ id: 'r', title: 'x', page: true }] }] })).toBe(true)
    expect(hasAnyPage({ version: 1, sections: [{ id: 's', rows: null }] })).toBe(false)
    expect(hasAnyPage(undefined)).toBe(false)
  })

  it('a document action with an icon goes to the header, the others stay buttons', () => {
    const { icons, buttons } = splitHeaderActions([{ id: 'add', title: 'Add', icon: 'plus' }, { id: 'clear', title: 'Clear' }])
    expect(icons.map((a) => a.id)).toEqual(['add'])
    expect(buttons.map((a) => a.id)).toEqual(['clear'])
    expect(splitHeaderActions(null)).toEqual({ icons: [], buttons: [] })
  })

  it('skips a block of an unknown type, and one without its content', () => {
    const blocks = [
      { type: 'text', text: 'hello' },
      { type: 'chart', text: 'future' },
      { type: 'text' },
      { type: 'facts', facts: [{ label: 'a', value: 'b' }] },
      { type: 'facts', facts: [] },
      { type: 'people', people: [{ id: 'alice', name: 'Alice' }] },
      { type: 'people', people: null },
    ]
    expect(knownBlocks(blocks).map((b) => b.type)).toEqual(['text', 'facts', 'people'])
    expect(knownBlocks(null)).toEqual([])
  })
})

describe('the polish round helpers', () => {
  const rows = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `r${i}`, title: `Row ${i}` }))

  it('previews the first rows only when more than preview + 1 are there', () => {
    expect(previewOf({ id: 's', preview: 3, rows: rows(5) })).toEqual({ rows: rows(3), total: 5 })
    // One hidden row would be a worse row than the row itself: all four are drawn.
    expect(previewOf({ id: 's', preview: 3, rows: rows(4) })).toEqual({ rows: rows(4) })
    expect(previewOf({ id: 's', preview: 0, rows: rows(9) })).toEqual({ rows: rows(9) })
    expect(previewOf({ id: 's', rows: rows(9) })).toEqual({ rows: rows(9) })
    expect(previewOf({ id: 's', preview: 2, rows: null })).toEqual({ rows: [] })
  })

  it('names the route of a section page under the tab, or under /module without a pin', () => {
    expect(sectionPagePath({ id: 'vault', tab: { title: { en: 'V' }, icon: 'list' } }, 'logins')).toBe('/tab/vault/section/logins')
    expect(sectionPagePath({ id: 'vault', tab: { title: { en: 'V' }, icon: 'list', pinned: false } }, 'a b')).toBe('/module/vault/section/a%20b')
  })

  it('finds the tap action of a row, unless a page or a URL wins', () => {
    const row = { id: 'r', title: 'T', tap: 'go', actions: [{ id: 'go', title: 'Go' }, { id: 'x', title: 'X' }] }
    expect(tapActionOf(row, undefined)?.id).toBe('go')
    expect(tapActionOf(row, '/page')).toBeUndefined()
    expect(tapActionOf({ ...row, url: 'https://example.com/a' }, undefined)).toBeUndefined()
    expect(tapActionOf({ ...row, tap: 'missing' }, undefined)).toBeUndefined()
    expect(tapActionOf({ ...row, tap: undefined }, undefined)).toBeUndefined()
  })

  it('filters rows by title, subtitle and detail, ignoring case', () => {
    const list = [
      { id: '1', title: 'Alpha', subtitle: 'beta.example.com' },
      { id: '2', title: 'Gamma', detail: '16 min ago' },
      { id: '3', title: 'Delta' },
    ]
    expect(filterRows(list, '').map((r) => r.id)).toEqual(['1', '2', '3'])
    expect(filterRows(list, '  ALPHA ').map((r) => r.id)).toEqual(['1'])
    expect(filterRows(list, 'beta').map((r) => r.id)).toEqual(['1'])
    expect(filterRows(list, 'MIN').map((r) => r.id)).toEqual(['2'])
    expect(filterRows(list, 'zzz')).toEqual([])
  })

  it('draws a lead it knows: a monogram, or a symbol of the icon map', () => {
    expect(leadOf({ lead: { monogram: 'a' } })?.monogram).toBe('a')
    expect(leadOf({ lead: { symbol: 'laptop' } })?.symbol).toBe('laptop')
    expect(leadOf({ lead: { symbol: 'from-the-future' } })).toBeUndefined()
    expect(leadOf({ lead: { monogram: '  ' } })).toBeUndefined()
    expect(leadOf({})).toBeUndefined()
    expect(monogramOf('ab')).toBe('AB')
    expect(monogramOf('abc')).toBe('AB')
    expect(monogramOf('élan')).toBe('ÉL')
  })

  it('sizes the leading column: 42 for an emoji tile, else 30 for a lead, else none', () => {
    expect(leadColumn([{ id: 'a', title: 'A' }])).toBe(0)
    expect(leadColumn([{ id: 'a', title: 'A', lead: { monogram: 'A' } }])).toBe(30)
    expect(leadColumn([{ id: 'a', title: 'A', emoji: '🍽️' }, { id: 'b', title: 'B' }])).toBe(42)
    expect(leadColumn([{ id: 'a', title: 'A', emoji: '🍽️', lead: { monogram: 'A' } }])).toBe(30)
    // A lead this app cannot draw falls back to the emoji.
    expect(leadColumn([{ id: 'a', title: 'A', emoji: '🍽️', lead: { symbol: 'from-the-future' } }])).toBe(42)
  })

  it('tints a page\'s first button only when its first action is a plain one', () => {
    expect(tintsFirstAction([{ id: 'show', title: 'Show' }, { id: 'd', title: 'D', style: 'destructive', confirm: 'Sure?' }])).toBe(true)
    expect(tintsFirstAction([{ id: 'reset', title: 'Forget', confirm: 'Forget?' }, { id: 'show', title: 'Show' }])).toBe(false)
    expect(tintsFirstAction([{ id: 'd', title: 'D', style: 'destructive' }, { id: 'show', title: 'Show' }])).toBe(false)
    expect(tintsFirstAction([])).toBe(false)
    expect(tintsFirstAction(undefined)).toBe(false)
  })

  it('puts the destructive actions last in the menu', () => {
    const m = menuActions([{ id: 'd', title: 'D', style: 'destructive' }, { id: 'a', title: 'A' }, { id: 'b', title: 'B', style: 'default' }])
    expect(m.normal.map((a) => a.id)).toEqual(['a', 'b'])
    expect(m.destructive.map((a) => a.id)).toEqual(['d'])
  })
})
