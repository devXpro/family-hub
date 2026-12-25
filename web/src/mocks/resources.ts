// The mock hub's «Ресурсы» (docs/briefs RES-API): GET /api/admin/resources, …/resources/disk, POST …/disk/clean and
// GET /api/admin/modules/{id}/resources, built from the mock's installed modules. The numbers are the production
// server's of 25.12 (4 vCPU, 7.75 GiB; the disk 72.7 GiB, 44.3 used): the scenario `resources` installs the same
// modules, so the page looks as it does there. A module the table does not know gets one small container.

import type { Disk, ModuleResources, ResContainer, ResGroup, Resources } from '@/lib/resources'
import { genericManifest, type MModule, type MockState } from './data'

const MIB = 1024 * 1024
const GIB = 1024 * MIB
const MIN = 60_000
const H = 60 * MIN
const D = 24 * H

/** Row: name suffix, role, memory MiB, limit MiB, CPU %, uptime ms, the rest of the container. */
type Row = [suffix: string, role: string, mem: number, limit: number, cpu: number, up: number, extra?: Partial<ResContainer>]

const CORE: Row[] = [
  ['fh-hub', 'service', 27, 256, 0.35, 5 * H, { service: 'hub', peak_mem_1h: 30 * MIB }],
  ['fh-mongo', 'service', 104, 2048, 0.55, 14 * D, { service: 'mongo' }],
  ['fh-deployer', 'service', 16, 1024, 0.05, 13 * H, { service: 'deployer' }],
  ['fh-cloudflared', 'service', 24, 256, 0.08, 14 * D, { service: 'cloudflared' }],
  ['fh-modules', 'builder', 160, 2048, 0, 14 * D, { mem_cache: 1.43 * GIB }],
]

/** The containers of the production modules, by module id (the suffix follows `fh-mod-<id>`). */
const MODULES: Record<string, Row[]> = {
  browser: [
    ['', 'main', 9, 384, 0.03, 5 * H],
    ['.w-7f3a', 'worker', 1556, 2048, 10.5, 12 * MIN, { worker: 'w-7f3a', peak_mem_1h: 1.71 * GIB, peak_cpu_1h: 34.6 }],
  ],
  librus: [
    ['', 'main', 81, 1200, 0.06, 13 * H],
    ['_worker', 'process', 66, 1200, 0.01, 13 * H, { process: 'worker' }],
    ['.db', 'db', 149, 1024, 0.17, 13 * H],
  ],
  telegram: [
    ['', 'main', 11, 256, 0, 13 * H],
    ['.db', 'db', 113, 1024, 0.14, 13 * H],
  ],
  reminders: [
    ['', 'main', 8.5, 256, 0.03, 13 * H],
    ['_worker', 'process', 8, 256, 0.04, 13 * H, { process: 'worker' }],
    ['.db', 'db', 106, 1024, 0.29, 13 * H],
  ],
  vault: [
    ['', 'main', 8.5, 256, 0.06, 10 * H],
    ['.db', 'db', 105, 1024, 0.26, 10 * H],
  ],
  monobank: [
    ['', 'main', 6, 256, 0, 13 * H],
    ['.db', 'db', 105, 1024, 0.13, 13 * H],
  ],
  kindergarten: [['', 'main', 87.5, 1024, 0.05, 13 * H]],
}

/** The production modules: the scenario `resources` installs them (names as the admin list shows them). */
export const PRODUCTION_MODULES: { id: string; name: string }[] = [
  { id: 'browser', name: 'Браузер' },
  { id: 'librus', name: 'Librus' },
  { id: 'telegram', name: 'Telegram' },
  { id: 'reminders', name: 'Напоминания' },
  { id: 'vault', name: 'Сейф' },
  { id: 'monobank', name: 'monobank' },
  { id: 'kindergarten', name: 'Садик' },
]

/** productionModule is one of them as the mock's installed module. */
export function productionModule(id: string, name: string, commit: string, deployedAt: string): MModule {
  const repo = `github.com/example/${id}`
  return { id, repo, path: '', commit, state: 'running', deployed_at: deployedAt, visibility: { all: true, accounts: [] }, manifest: { ...genericManifest(repo), id, name, version: '1.0.0' } }
}

/** The page's first load: started_at stays fixed for the life of the page, so the uptimes tick. */
const loadedAt = Date.now()

const running = (db: MockState) => db.modules.filter((m) => m.state === 'running')

function container(name: string, [, role, mem, limit, cpu, up, extra]: Row, history: boolean): ResContainer {
  const c: ResContainer = { name, role, mem: Math.round(mem * MIB), mem_cache: 0, mem_limit: limit * MIB, cpu, started_at: new Date(loadedAt - up).toISOString(), ...extra }
  if (history) {
    // The last hour, one point every 10 s: a session that started 12 minutes ago climbs; everything else is flat.
    const n = 360
    const start = n - Math.round(up / 10_000)
    const mems = Array.from({ length: n }, (_, i) => (i < start ? 0 : i === n - 1 ? c.mem : Math.round(c.mem * Math.min(1, ((i - start) / (n - start)) * 1.1) * (0.92 + 0.08 * Math.sin(i / 7)))))
    const cpus = Array.from({ length: n }, (_, i) => (i < start ? 0 : cpu))
    c.history = { step_s: 10, mem: up < H ? mems : Array(n).fill(c.mem), cpu: up < H ? cpus : Array(n).fill(cpu) }
  }
  return c
}

/** moduleContainers are a module's containers; a worker gets the superadmin's name and colour, as the registry gives. */
function moduleContainers(db: MockState, id: string, history: boolean): ResContainer[] {
  const rows: Row[] = MODULES[id] ?? [['', 'main', 12, 256, 0.02, 2 * D]]
  const admin = db.people.find((p) => p.superadmin)
  return rows.map((row) => {
    const c = container(`fh-mod-${id}${row[0]}`, row, history)
    if (c.role === 'worker' && admin) c.person = { name: admin.name, color: 1 }
    if (db.scenario === 'resources-alert' && c.role === 'worker') c.mem = Math.round(0.94 * c.mem_limit)
    return c
  })
}

const sum = (cs: ResContainer[], k: 'mem' | 'cpu') => cs.reduce((s, c) => s + c[k], 0)
const round = (n: number) => Math.round(n * 100) / 100

const HOST_TOTAL = 8326922240
const OTHER_MEM = 767138201
const OTHER_CPU = 1.5

/** resourcesView is GET /api/admin/resources: the core first, then the modules by memory. */
export function resourcesView(db: MockState, history = false): Resources {
  const core = CORE.map((row) => container(row[0], row, history))
  const groups: ResGroup[] = [
    { kind: 'core', mem: sum(core, 'mem'), cpu: round(sum(core, 'cpu')), containers: core },
    ...running(db)
      .map((m) => {
        const cs = moduleContainers(db, m.id, history)
        return { kind: 'module' as const, id: m.id, mem: sum(cs, 'mem'), cpu: round(sum(cs, 'cpu')), containers: cs }
      })
      .sort((a, b) => b.mem - a.mem),
  ]
  const all = groups.flatMap((g) => g.containers)
  const hubMem = sum(all, 'mem')
  const hubCpu = round(sum(all, 'cpu'))
  return {
    sampled_at: new Date().toISOString(),
    interval_s: 2,
    host: { cpus: 4, mem_total: HOST_TOTAL, mem_used: hubMem + OTHER_MEM, mem_free: HOST_TOTAL - hubMem - OTHER_MEM, cpu: round(hubCpu + OTHER_CPU) },
    hub: { mem: hubMem, cpu: hubCpu, containers: all.length },
    other: { mem: OTHER_MEM, cpu: OTHER_CPU },
    groups,
  }
}

// ---------------------------------------------------------------- disk (measured 25.12 06:20)

const g = (n: number) => Math.round(n * GIB)
const m = (n: number) => Math.round(n * MIB)

/** The modules on disk: image (current and previous), database, files. */
const DISK: Record<string, [image: number, db: number, files: number]> = {
  kindergarten: [4233000000, 0, 1809],
  browser: [g(3.0), 0, m(0.5)],
  librus: [g(2.3), m(474), 0],
  reminders: [m(40), m(452), 0],
  monobank: [m(39), m(438), 0],
  telegram: [m(47), m(402), 0],
  vault: [m(41), m(369), 0],
}

/** What each module keeps per family (its usage report), for the families in the mock's order; absent: no report. */
const USAGE: Record<string, number[]> = {
  librus: [m(14), 0, 0],
  reminders: [m(9.5), m(3.1), m(0.7)],
  vault: [m(6.1), m(1.8), m(0.3)],
  telegram: [m(5.4), m(1.1), 0],
  monobank: [m(2.6), 0, 0],
  school: [m(3.2), m(1.4), 0],
  photos: [m(220), 0, 0],
}

const CORE_ITEMS: [string, number][] = [
  ['build_cache', g(12.4)],
  ['builder_cache', g(7.2)],
  ['images_dangling', 5590000000],
  ['images_stack_old', 1390000000],
  ['images_db', g(1.2)],
  ['images_builder', g(0.7)],
  ['images_stack', g(0.6)],
  ['data_hub', g(0.5)],
  ['files', g(0.4)],
]

/** What the clean job removes now (the deployer's estimate). */
const RECLAIM: [string, number][] = [
  ['build_cache', g(11.0)],
  ['images_dangling', 5590000000],
  ['images_stack_old', 1390000000],
]

const TOTAL = g(72.7)
const RESERVED = g(3.7)
const USED = g(44.3)

/** diskView is GET /api/admin/resources/disk; after a clean, what it removed is gone. */
export function diskView(db: MockState, cleaning?: { job: string } | null): Disk {
  const cleaned = db.resources?.cleaned
  const removed = (item: string) => (cleaned ? RECLAIM.filter(([i]) => i === item).reduce((s, [, b]) => s + b, 0) : 0)
  const core = CORE_ITEMS.map(([item, bytes]) => ({ item, bytes: bytes - removed(item) })).filter((x) => x.bytes > 0)
  const modules = running(db)
    .map((mod) => {
      const [image, dbBytes, files] = DISK[mod.id] ?? [m(45), m(380), 0]
      return { id: mod.id, total: image + dbBytes + files, image, image_versions: mod.prev_commit || DISK[mod.id] ? 2 : 1, db: dbBytes, files }
    })
    .sort((a, b) => b.total - a.total)
  const coreOf = (pred: (item: string) => boolean) => core.filter((x) => pred(x.item)).reduce((s, x) => s + x.bytes, 0)
  const hub = {
    build_cache: coreOf((i) => i === 'build_cache' || i === 'builder_cache'),
    images: coreOf((i) => i.startsWith('images_')) + modules.reduce((s, x) => s + x.image, 0),
    data: coreOf((i) => i === 'data_hub') + modules.reduce((s, x) => s + x.db + x.files, 0),
    files: coreOf((i) => i === 'files'),
    total: 0,
  }
  hub.total = hub.build_cache + hub.images + hub.data + hub.files
  const freed = RECLAIM.reduce((s, [, b]) => s + b, 0)
  const used = cleaned ? USED - freed : USED
  const reporting = modules.filter((x) => USAGE[x.id])
  const items = db.accounts.map((a, i) => {
    const mods = reporting.map((x) => ({ id: x.id, bytes: USAGE[x.id][i] ?? 0 })).filter((x) => x.bytes > 0)
    return { family_id: a.id, name: a.name, bytes: mods.reduce((s, x) => s + x.bytes, 0), modules: mods }
  })
  const claimed = items.reduce((s, f) => s + f.bytes, 0)
  return {
    measured_at: new Date(cleaned ? cleaned.at : loadedAt - 5 * MIN).toISOString(),
    disk: { total: TOTAL, used, free: TOTAL - used - RESERVED, reserved: RESERVED },
    hub,
    other: Math.max(0, used - hub.total),
    modules,
    core,
    reclaimable: cleaned ? { total: 0, items: [] } : { total: freed, items: RECLAIM.map(([item, bytes]) => ({ item, bytes })) },
    families: {
      items,
      shared: Math.max(0, modules.reduce((s, x) => s + x.db + x.files, 0) - claimed),
      not_reporting: modules.filter((x) => !USAGE[x.id]).map((x) => x.id),
    },
    clean: { running: !!cleaning, job: cleaning?.job ?? null, last: cleaned ? { at: new Date(cleaned.at).toISOString(), freed: cleaned.freed } : null },
  }
}

/** cleanFreed is what the mock's clean job frees. */
export const cleanFreed = () => RECLAIM.reduce((s, [, b]) => s + b, 0)

/** moduleResourcesView is GET /api/admin/modules/{id}/resources, or undefined for a module that is not running. */
export function moduleResourcesView(db: MockState, id: string): ModuleResources | undefined {
  const r = resourcesView(db)
  const grp = r.groups.find((x) => x.kind === 'module' && x.id === id)
  const d = diskView(db).modules.find((x) => x.id === id)
  if (!grp || !d) return undefined
  const { id: _, ...disk } = d
  return { id, mem: grp.mem, cpu: grp.cpu, mem_limit: grp.containers.reduce((s, c) => s + c.mem_limit, 0), disk, containers: grp.containers }
}
