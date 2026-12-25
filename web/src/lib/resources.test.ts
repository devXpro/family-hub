import type { TFunction } from 'i18next'
import { describe, expect, it } from 'vitest'
import {
  approxGB,
  changes,
  colorMap,
  containerLabel,
  cpuSplit,
  drawnParts,
  fmtBytes,
  fmtCpu,
  fmtShare,
  kindOfItem,
  levelOf,
  PALETTE,
  uptime,
  worstLevel,
  type ResContainer,
} from './resources'

// The display rule of RES-SPEC ("Measures"), which the web and the app follow alike, and the page's pure helpers.

const KIB = 1024
const MIB = 1024 * KIB
const GIB = 1024 * MIB
const nb = (s: string) => s.replace(/[\u00a0\u202f]/g, ' ')

describe('fmtBytes', () => {
  it('under 10 MB one decimal, from 10 MB whole MB, from 1 GB GB with one decimal (1024-based)', () => {
    expect(nb(fmtBytes(9 * MIB, 'ru'))).toBe('9,0 МБ')
    expect(nb(fmtBytes(8.5 * MIB, 'ru'))).toBe('8,5 МБ')
    expect(nb(fmtBytes(10 * MIB, 'ru'))).toBe('10 МБ')
    expect(nb(fmtBytes(296 * MIB, 'ru'))).toBe('296 МБ')
    expect(nb(fmtBytes(3.4 * GIB, 'ru'))).toBe('3,4 ГБ')
    expect(nb(fmtBytes(72.7 * GIB, 'ru'))).toBe('72,7 ГБ')
  })

  it('never says «1024 МБ», and goes to kilobytes under 0.1 MB', () => {
    expect(nb(fmtBytes(1023.9 * MIB, 'ru'))).toBe('1,0 ГБ')
    expect(nb(fmtBytes(9.97 * MIB, 'ru'))).toBe('10 МБ')
    expect(nb(fmtBytes(1809, 'ru'))).toBe('2 кБ')
    expect(nb(fmtBytes(0, 'ru'))).toBe('0 МБ')
  })

  it('speaks the language: its units and its decimal sign', () => {
    expect(nb(fmtBytes(3.4 * GIB, 'en'))).toBe('3.4 GB')
    expect(nb(fmtBytes(296 * MIB, 'en'))).toBe('296 MB')
  })
})

describe('fmtCpu and fmtShare', () => {
  it('CPU has one decimal, «< 0,1 %» below that, and a space before % in Russian', () => {
    expect(nb(fmtCpu(14.3, 'ru'))).toBe('14,3 %')
    expect(nb(fmtCpu(0.1, 'ru'))).toBe('0,1 %')
    expect(nb(fmtCpu(0.08, 'ru'))).toBe('< 0,1 %')
    expect(nb(fmtCpu(0, 'ru'))).toBe('< 0,1 %')
    expect(nb(fmtCpu(12.8, 'en'))).toBe('12.8%')
  })

  it('a share is a whole percentage', () => {
    expect(nb(fmtShare(76.2, 'ru'))).toBe('76 %')
  })

  it('what can be freed is «≈ 18 ГБ», one decimal under 10', () => {
    expect(nb(approxGB(17.6 * GIB, 'ru'))).toBe('≈ 18 ГБ')
    expect(nb(approxGB(1.3 * GIB, 'ru'))).toBe('≈ 1,3 ГБ')
  })
})

describe('levels', () => {
  it('≥ 75 % of the own limit is near, ≥ 90 % at the limit', () => {
    expect(levelOf(74, 100)).toBe('ok')
    expect(levelOf(75, 100)).toBe('near')
    expect(levelOf(89.9, 100)).toBe('near')
    expect(levelOf(90, 100)).toBe('critical')
    expect(levelOf(5, 0)).toBe('ok')
  })

  it('a group is as near as its nearest container', () => {
    const c = (mem: number) => ({ mem, mem_limit: 100 }) as ResContainer
    expect(worstLevel([c(10), c(80)])).toBe('near')
    expect(worstLevel([c(95), c(80)])).toBe('critical')
    expect(worstLevel([])).toBe('ok')
  })
})

describe('the bars', () => {
  it('modules take the palette by rank, and wrap around after it', () => {
    const ids = Array.from({ length: PALETTE.length + 1 }, (_, i) => `m${i}`)
    const map = colorMap(ids)
    expect(map.m0).toBe('var(--tile-blue)')
    expect(map.m1).toBe('var(--tile-pink)')
    expect(map[`m${PALETTE.length}`]).toBe(map.m0)
  })

  it('colours follow the sorted ids, not the order given', () => {
    const a = colorMap(['vault', 'browser', 'reminders'])
    const b = colorMap(['reminders', 'vault', 'browser'])
    expect(b).toEqual(a)
    expect(a.browser).toBe('var(--tile-blue)')
    expect(a.reminders).toBe('var(--tile-pink)')
    expect(a.vault).toBe('var(--tile-indigo)')
  })

  it('on the CPU bar the modules under 1 % are one part, unless only one is', () => {
    const m = (id: string, cpu: number) => ({ id, cpu })
    expect(cpuSplit([m('a', 10.5), m('b', 0.2), m('c', 0.1)])).toEqual({ big: [m('a', 10.5)], small: [m('b', 0.2), m('c', 0.1)] })
    expect(cpuSplit([m('a', 10.5), m('b', 0.2)])).toEqual({ big: [m('a', 10.5), m('b', 0.2)], small: [] })
  })

  it('a part at zero or under 0.6 % of the whole draws nothing', () => {
    const p = (key: string, value: number) => ({ key, name: key, color: '', value })
    expect(drawnParts([p('a', 1000), p('b', 5), p('c', 0), p('d', 10)]).map((x) => x.key)).toEqual(['a', 'd'])
    expect(drawnParts([p('a', 0)])).toEqual([])
  })

  it('a history is worth a sparkline only when it moves', () => {
    expect(changes([100 * MIB, 100 * MIB, 100 * MIB])).toBe(false)
    expect(changes([100 * MIB, 101 * MIB])).toBe(false)
    expect(changes([0, 1.5 * GIB])).toBe(true)
    expect(changes(undefined)).toBe(false)
  })

  it('the deployer’s items count as their kind', () => {
    expect(kindOfItem('builder_cache')).toBe('build_cache')
    expect(kindOfItem('images_dangling')).toBe('images')
    expect(kindOfItem('data_hub')).toBe('data')
    expect(kindOfItem('files')).toBe('files')
  })
})

describe('labels and uptime', () => {
  const t = ((key: string, o?: Record<string, unknown>) => (o?.defaultValue !== undefined && key.startsWith('res.service.x') ? o.defaultValue : `${key}${o?.name !== undefined ? `:${String(o.name)}` : ''}`)) as unknown as TFunction
  const c = (x: Partial<ResContainer>) => ({ name: 'n', mem: 0, mem_cache: 0, mem_limit: 0, cpu: 0, ...x }) as ResContainer

  it('names a container by its role; a worker by its person; an unknown service raw', () => {
    expect(containerLabel(c({ role: 'main' }), t)).toBe('res.role.main')
    expect(containerLabel(c({ role: 'process', process: 'worker' }), t)).toBe('res.role.process:worker')
    expect(containerLabel(c({ role: 'worker', worker: 'w-1', person: { name: 'Роман', color: 1 } }), t)).toBe('res.role.worker:Роман')
    expect(containerLabel(c({ role: 'worker', worker: 'w-1' }), t)).toBe('res.role.worker.anon')
    expect(containerLabel(c({ role: 'service', service: 'hub' }), t)).toBe('res.service.hub')
    expect(containerLabel(c({ role: 'service', service: 'xredis' }), t)).toBe('xredis')
    expect(containerLabel(c({ role: 'something', name: 'fh-x' }), t)).toBe('fh-x')
  })

  it('uptime is whole minutes, hours or days', () => {
    const now = Date.parse('2026-12-25T06:00:00Z')
    expect(uptime('2026-12-25T05:48:00Z', now)).toEqual({ unit: 'min', count: 12 })
    expect(uptime('2026-12-25T05:59:50Z', now)).toEqual({ unit: 'min', count: 1 })
    expect(uptime('2026-12-25T01:00:00Z', now)).toEqual({ unit: 'h', count: 5 })
    expect(uptime('2026-12-11T06:00:00Z', now)).toEqual({ unit: 'd', count: 14 })
    expect(uptime(undefined, now)).toBeUndefined()
    expect(uptime('0001-01-01T00:00:00Z', now)).toBeUndefined()
  })
})
