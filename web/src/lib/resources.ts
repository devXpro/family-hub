// «Ресурсы» (DESIGN.md §8.7): the answers of the hub's admin API for the server's memory, CPU and disk
// (docs/briefs RES-API: GET /api/admin/resources, …/resources/disk, …/modules/{id}/resources), the one display rule
// every client follows, and the pure helpers of the page (the bars' parts, the colours, the levels). The hub knows no
// module: everything here works from ids, roles and the deployer's item names.

import { languageInfo, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import type { TFunction } from 'i18next'

// ---------------------------------------------------------------- the answers

/** A container's role (deployapi Role*); `service` names a compose service of the hub's own stack. */
export type ResRole = 'service' | 'builder' | 'tunnel' | 'main' | 'process' | 'db' | 'worker'

export interface ResContainer {
  name: string
  role: ResRole | string
  service?: string
  process?: string
  tunnel?: string
  worker?: string
  /** the worker's person, when the hub knows it: the name and the people palette index (or null) */
  person?: { name: string; color: number | null }
  /** bytes held without the file cache */
  mem: number
  /** the file cache, apart: the system takes it back when it needs to */
  mem_cache: number
  mem_limit: number
  /** a percentage of the whole machine */
  cpu: number
  started_at?: string
  peak_mem_1h?: number
  peak_cpu_1h?: number
  history?: { step_s: number; mem: number[]; cpu: number[] }
}

export interface ResGroup {
  kind: 'core' | 'module'
  /** the module's id (kind module) */
  id?: string
  mem: number
  cpu: number
  containers: ResContainer[]
}

/** GET /api/admin/resources[?history=1] */
export interface Resources {
  sampled_at: string
  interval_s: number
  host: { cpus: number; mem_total: number; mem_used: number; mem_free: number; cpu: number }
  hub: { mem: number; cpu: number; containers: number }
  other: { mem: number; cpu: number }
  /** core first, then the modules by memory */
  groups: ResGroup[]
}

export interface ModuleDisk {
  id: string
  total: number
  image: number
  image_versions: number
  db: number
  files: number
}

export interface DiskItem {
  item: string
  bytes: number
}

/** GET /api/admin/resources/disk */
export interface Disk {
  measured_at: string
  disk: { total: number; used: number; free: number; reserved: number }
  hub: { total: number; build_cache: number; images: number; data: number; files: number }
  other: number
  modules: ModuleDisk[]
  core: DiskItem[]
  reclaimable: { total: number; items: DiskItem[] }
  families: {
    items: { family_id: string; name: string; bytes: number; modules: { id: string; bytes: number }[] }[]
    shared: number
    not_reporting: string[]
  }
  clean: { running: boolean; job: string | null; last: { at: string; freed: number } | null }
}

/** GET /api/admin/modules/{id}/resources */
export interface ModuleResources {
  id: string
  mem: number
  cpu: number
  mem_limit: number
  disk: Omit<ModuleDisk, 'id'>
  containers: ResContainer[]
}

// ---------------------------------------------------------------- the display rule (RES-SPEC "Measures")

const KIB = 1024
const MIB = 1024 * KIB
const GIB = 1024 * MIB
const NBSP = '\u00a0'

const locale = (lang: Lang) => languageInfo(lang).locale
const unit = (lang: Lang, u: 'kilobyte' | 'megabyte' | 'gigabyte', n: number, digits: number) =>
  new Intl.NumberFormat(locale(lang), { style: 'unit', unit: u, unitDisplay: 'short', minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n)

/**
 * fmtBytes is a size of memory or disk: under 10 MB with one decimal, from 10 MB whole megabytes, from 1 GB gigabytes
 * with one decimal (1024-based); under 0.1 MB whole kilobytes. The units and the decimal sign are the language's.
 */
export function fmtBytes(bytes: number, lang: Lang): string {
  const b = Math.max(0, bytes)
  if (b === 0) return unit(lang, 'megabyte', 0, 0)
  // 1023.6 MB would round to «1024 МБ»: it is a gigabyte.
  if (b >= GIB - MIB / 2) return unit(lang, 'gigabyte', b / GIB, 1)
  const mb = b / MIB
  if (mb >= 9.95) return unit(lang, 'megabyte', mb, 0)
  if (mb >= 0.1) return unit(lang, 'megabyte', mb, 1)
  return unit(lang, 'kilobyte', Math.max(1, b / KIB), 0)
}

/** fmtCpu is a share of the whole machine: one decimal, and «< 0,1 %» below that. */
export function fmtCpu(pct: number, lang: Lang): string {
  const f = (n: number) => new Intl.NumberFormat(locale(lang), { style: 'percent', minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(n / 100)
  return pct < 0.1 ? `<${NBSP}${f(0.1)}` : f(pct)
}

/** fmtShare is a whole percentage of something (of a limit, of a disk). */
export function fmtShare(pct: number, lang: Lang): string {
  return new Intl.NumberFormat(locale(lang), { style: 'percent', maximumFractionDigits: 0 }).format(pct / 100)
}

/** fmtNumber is a plain number in the language (the cores). */
export const fmtNumber = (n: number, lang: Lang) => new Intl.NumberFormat(locale(lang)).format(n)

/** approxGB is «≈ 18 ГБ»: what can be freed, rounded to whole gigabytes (one decimal under 10). */
export function approxGB(bytes: number, lang: Lang): string {
  const gb = bytes / GIB
  const digits = gb < 9.95 ? 1 : 0
  return `≈${NBSP}${unit(lang, 'gigabyte', gb, digits)}`
}

/** uptime is how long a container has run, in whole minutes, hours or days (for `res.up.*`). */
export function uptime(startedAt: string | undefined, now: number): { unit: 'min' | 'h' | 'd'; count: number } | undefined {
  if (!startedAt) return undefined
  const t = Date.parse(startedAt)
  if (Number.isNaN(t) || t <= 0) return undefined
  const min = Math.floor(Math.max(0, now - t) / 60_000)
  if (min < 60) return { unit: 'min', count: Math.max(1, min) }
  const h = Math.floor(min / 60)
  if (h < 24) return { unit: 'h', count: h }
  return { unit: 'd', count: Math.floor(h / 24) }
}

// ---------------------------------------------------------------- levels

/** A container against its own memory limit: ≥ 75 % near, ≥ 90 % at the limit (always said in words too). */
export type Level = 'ok' | 'near' | 'critical'

export function levelOf(mem: number, limit: number): Level {
  if (!limit) return 'ok'
  const share = mem / limit
  return share >= 0.9 ? 'critical' : share >= 0.75 ? 'near' : 'ok'
}

/** worstLevel is the level of a group's container nearest to its limit. */
export function worstLevel(cs: ResContainer[]): Level {
  const levels = cs.map((c) => levelOf(c.mem, c.mem_limit))
  return levels.includes('critical') ? 'critical' : levels.includes('near') ? 'near' : 'ok'
}

// ---------------------------------------------------------------- colours and parts

/**
 * PALETTE is the modules' colours on the bars, in an order whose neighbours stay apart for colour-blind eyes and on the
 * dark card (blue, pink, indigo, teal, orange, purple, green). A module takes the colour of its place among the modules sorted
 * by id, so it never changes with the memory ranking; the hub's own core is gray: it is no module.
 */
export const PALETTE = ['var(--tile-blue)', 'var(--tile-pink)', 'var(--tile-indigo)', 'var(--tile-teal)', 'var(--tile-orange)', 'var(--tile-purple)', 'var(--tile-green)'] as const
export const CORE_COLOR = 'var(--tile-gray)'
export const OTHER_COLOR = 'var(--label-3)'
export const FREE_COLOR = 'var(--fill)'
export const RESERVE_FILL = 'repeating-linear-gradient(135deg, var(--label-3) 0 2px, transparent 2px 6px), var(--fill)'

/** The hub's disk by kind, and the colour of each on the disk bar. */
export const KINDS = ['build_cache', 'images', 'data', 'files'] as const
export type DiskKind = (typeof KINDS)[number]
export const KIND_COLOR: Record<DiskKind, string> = {
  build_cache: 'var(--tile-teal)',
  images: 'var(--tile-indigo)',
  data: 'var(--tile-green)',
  files: 'var(--tile-purple)',
}

/** kindOfItem is the kind a deployer item (deployapi Item*) counts as. */
export function kindOfItem(item: string): DiskKind {
  if (item === 'build_cache' || item === 'builder_cache') return 'build_cache'
  if (item.startsWith('images_')) return 'images'
  if (item === 'data_hub') return 'data'
  return 'files'
}

/** colorMap gives each module id its palette colour by its place among the sorted unique ids (as the iPhone app does). */
export function colorMap(ids: string[]): Record<string, string> {
  return Object.fromEntries([...new Set(ids)].sort().map((id, i) => [id, PALETTE[i % PALETTE.length]]))
}

/** moduleGroups are the module groups, by memory (the hub sends them so; sorted again so a client never depends on it). */
export function moduleGroups(r: Resources): (ResGroup & { id: string })[] {
  return r.groups.filter((g): g is ResGroup & { id: string } => g.kind === 'module' && !!g.id).sort((a, b) => b.mem - a.mem)
}

export const coreGroup = (r: Resources) => r.groups.find((g) => g.kind === 'core')

/** A part of a stacked bar; `color` may be a gradient (the merged small modules, the hatched reserve). */
export interface Part {
  key: string
  name: string
  color: string
  value: number
}

/** gradientOf draws several colours side by side in one part (the merged small modules). */
export const gradientOf = (colors: string[]) =>
  `linear-gradient(90deg, ${colors.map((c, i) => `${c} ${(i / colors.length) * 100}% ${((i + 1) / colors.length) * 100}%`).join(', ')})`

/**
 * cpuParts are the CPU bar's modules: each module from 1 % on is its own part; the smaller ones are one part, «the
 * other modules», drawn in their colours side by side (one small module alone keeps its own part).
 */
export function cpuSplit<T extends { id: string; cpu: number }>(modules: T[]): { big: T[]; small: T[] } {
  const big = modules.filter((g) => g.cpu >= 1)
  const small = modules.filter((g) => g.cpu < 1)
  return small.length > 1 ? { big, small } : { big: [...big, ...small], small: [] }
}

/** drawnParts are the parts a bar draws: none at zero or under 0.6 % of the whole. */
export function drawnParts(parts: Part[]): Part[] {
  const total = parts.reduce((s, p) => s + Math.max(0, p.value), 0)
  if (total <= 0) return []
  return parts.filter((p) => p.value > 0 && p.value / total >= 0.006)
}

/** changes says whether a history moves enough to be worth a sparkline: its range is over 5 % of its top and 1 MB. */
export function changes(points: number[] | undefined): boolean {
  if (!points || points.length < 2) return false
  const max = Math.max(...points)
  const min = Math.min(...points)
  return max - min > Math.max(max * 0.05, MIB)
}

// ---------------------------------------------------------------- alerts (GET /api/admin/alerts, kinds memory and disk)

export interface MemoryAlert {
  kind: 'memory'
  module?: string
  role: string
  container: string
  percent: number
  since: string
}

export interface DiskAlert {
  kind: 'disk'
  free_percent: number
  since: string
}

export type ResourceAlert = MemoryAlert | DiskAlert

export const isResourceAlert = (a: { kind?: string }): a is ResourceAlert => a.kind === 'memory' || a.kind === 'disk'

// ---------------------------------------------------------------- labels

/** containerLabel is a container's human name from its role (RES-SPEC "Labels"); an unknown service is shown raw. */
export function containerLabel(c: ResContainer, t: TFunction): string {
  switch (c.role) {
    case 'service':
      return c.service ? t(`res.service.${c.service}`, { defaultValue: c.service }) : c.name
    case 'process':
      return t('res.role.process', { name: c.process ?? '' })
    case 'worker':
      return c.person ? t('res.role.worker', { name: c.person.name }) : t('res.role.worker.anon')
    case 'tunnel':
      return t('res.role.tunnel', { name: c.tunnel ?? '' })
    case 'main':
    case 'db':
    case 'builder':
      return t(`res.role.${c.role}`)
    default:
      return c.name
  }
}
