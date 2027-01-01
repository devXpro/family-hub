// The mock of the tunnel routes (docs/DESIGN.md §8.12): a family's tunnel (/api/account/tunnel, the owner's) and the
// hub's (/api/admin/tunnel, the superadmin's). `?tunnel=` picks the family's state and `?hubtunnel=` the hub's; both
// keep their state in the tab like the rest of the mock. The rules the SPA can see are kept: step-up for an upload, a
// removal and a module's home network opening (never for closing it), general settings of the kill switch alone,
// sessions that end when a kill switch in effect or a tick changes (not on a home-network change), 6 checks a minute.
// All data is invented: example.net hosts and RFC 5737 addresses.

import { delay, http, HttpResponse } from 'msw'
import { uneven } from './uneven'
import type { TunnelModule, TunnelProblem, TunnelSession, TunnelState } from '@/lib/tunnel'

export const TUNNEL_STATES = ['empty', 'connecting', 'up', 'off', 'down-blocked', 'down-direct', 'error', 'profile-error', 'unavailable'] as const
export const HUB_TUNNEL_STATES = ['up', 'down', 'empty', 'unavailable'] as const
type FamilyLook = (typeof TUNNEL_STATES)[number]
type HubLook = (typeof HUB_TUNNEL_STATES)[number]

interface Deps {
  guard: (request: Request, need?: { owner?: boolean; superadmin?: boolean; stepUp?: boolean }) => Response | undefined
  fail: (status: number, error: string, message: string, extra?: Record<string, unknown>) => Response
  slow: () => boolean
}

const KEY = 'fh.mock.tunnel'

/** wt is today (plus `days`) at hh:mm on the browser's clock (the tests run in Europe/Warsaw). */
function wt(h: number, m: number, days = 0) {
  const d = new Date()
  d.setDate(d.getDate() + days)
  d.setHours(h, m, 0, 0)
  return d.toISOString()
}
const ago = (ms: number) => new Date(Date.now() - ms).toISOString()

/** The modules' tab titles as the hub sends them (`title`); `name` is the manifest's, which the card shows only without a tab. */
const TITLES: Record<string, { en: string; ru: string }> = {
  browser: { en: 'Browser', ru: 'Браузер' },
  school: { en: 'School diary', ru: 'Школьный дневник' },
  photos: { en: 'Photo album', ru: 'Фотоальбом' },
  notes: { en: 'Notes', ru: 'Заметки' },
  reminders: { en: 'Reminders', ru: 'Напоминания' },
  vault: { en: 'Vault', ru: 'Сейф' },
}

interface MRow {
  id: string
  on: boolean
  kill_switch: boolean | null
  lan: boolean
  /** the module's own default (its manifest's `tunnel.kill_switch`) */
  moduleKill?: boolean
  route?: TunnelModule['route']
  sessions?: TunnelSession[]
}

interface MTunnel {
  scope: 'family' | 'hub'
  look: string
  available: boolean
  reason: string
  profile: TunnelState['profile']
  profile_error?: TunnelState['profile_error']
  kill_switch: boolean
  rows: MRow[]
  check: TunnelState['check']
  status: TunnelState['status']
  applied: boolean
  incident: TunnelState['incident']
  events: NonNullable<TunnelState['events']>
  broken?: { account: string; error: string }[]
  /** the times of the last checks, for the rate limit */
  checks: number[]
}

const PROFILE = (): NonNullable<TunnelState['profile']> => ({
  type: 'wireguard',
  address: '10.66.0.2/32',
  endpoint_host: 'vpn.example.net',
  endpoint_port: 51820,
  peer_fingerprint: 'xTIBA5rb',
  preshared_key: true,
  keepalive: 25,
  mtu: 0,
  warnings: [
    { code: 'conf_ipv6_dropped', line: 3, message: 'the IPv6 address is left out: the services reach the tunnel over IPv4 only', warning: true },
    { code: 'conf_dns_ignored', line: 4, message: "DNS is not used: the services keep the server's resolvers", warning: true },
  ],
  uploaded_at: wt(21, 0, -1),
})

/** A working tunnel's status: the router answered 20 s ago. */
const UP = (): NonNullable<TunnelState['status']> => ({
  state: 'up',
  latest_handshake: ago(20_000),
  down_since: null,
  rx_bytes: 9_400_000,
  tx_bytes: 1_200_000,
  error: '',
  error_code: '',
})

/** The refusals of a profile with PostUp, a split tunnel and a public address (T02). */
export const BAD_PROFILE: TunnelProblem[] = [
  { code: 'conf_bad_address', line: 3, message: 'the address must be a private one' },
  { code: 'conf_unknown_key', line: 6, message: 'PostUp is not taken' },
  { code: 'conf_not_full_tunnel', line: 11, message: 'AllowedIPs must be 0.0.0.0/0' },
]

const route = (state: NonNullable<TunnelModule['route']>['state'], since: string | null, error = '', code = '') => ({ state, since, error, error_code: code })
const alice = (r: TunnelSession['route']): TunnelSession => ({ person: 'per_alice', name: 'Alice', color: 1, route: r })
const bob = (r: TunnelSession['route']): TunnelSession => ({ person: 'per_bob', name: 'Bob', color: 4, route: r })

function familySeed(look: FamilyLook): MTunnel {
  const direct = look === 'down-direct'
  const down = look === 'down-blocked' || direct
  const sessions =
    look === 'down-blocked'
      ? [alice(route('blocked', wt(12, 12)))]
      : direct
        ? [alice(route('direct', wt(12, 12)))]
        : look === 'up'
          ? [alice(route('tunnel', wt(12, 10))), bob(route('tunnel', wt(12, 14)))]
          : []
  const t: MTunnel = {
    scope: 'family',
    look,
    available: true,
    reason: '',
    profile: PROFILE(),
    kill_switch: false,
    rows: [{ id: 'browser', on: true, kill_switch: direct ? false : null, lan: false, moduleKill: true, sessions }],
    check: { ok: true, exit_ip: '203.0.113.7', country: 'PL', colo: 'WAW', error: '', at: wt(12, 15) },
    status: UP(),
    applied: true,
    incident: null,
    events: [
      { kind: 'restored', at: wt(9, 41) },
      { kind: 'down_blocked', at: wt(9, 18) },
      { kind: 'profile', at: wt(21, 0, -1) },
      { kind: 'restored', at: wt(18, 2, -2) },
      { kind: 'down_blocked', at: wt(17, 40, -2) },
    ],
    checks: [],
  }
  switch (look) {
    case 'empty':
      return { ...t, profile: null, rows: [{ ...t.rows[0], on: false, sessions: [] }], status: null, check: null, events: [] }
    case 'connecting':
      return { ...t, status: { ...UP(), state: 'applying', latest_handshake: null }, applied: false, events: [{ kind: 'profile', at: ago(60_000) }], check: null }
    case 'error':
      return { ...t, status: { ...UP(), state: 'error', latest_handshake: null, error: '', error_code: 'endpoint_unresolved' }, check: null }
    case 'profile-error':
      return { ...t, profile_error: 'refused', status: null, check: null }
    case 'off':
      // Working, the service not ticked, Alice and Bob in it the other way: a tick on would end both sessions.
      return { ...t, rows: [{ ...t.rows[0], on: false, sessions: [alice(null), bob(null)] }] }
    case 'unavailable':
      return { ...t, available: false, reason: 'this server cannot run tunnels', profile: null, status: null, check: null, events: [] }
  }
  if (down) {
    return {
      ...t,
      status: { ...UP(), state: 'down', latest_handshake: wt(12, 9), down_since: wt(12, 12) },
      incident: { since: wt(12, 12), blocked: !direct },
      events: [{ kind: direct ? 'down_direct' : 'down_blocked', at: wt(12, 12) }, ...t.events],
      check: null,
    }
  }
  return t
}

function hubSeed(look: HubLook): MTunnel {
  const down = look === 'down'
  const refused = 'route_refused: 10.77.0.0/24 overlaps fh-net-photos (10.77.0.0/24); give the tunnel another address'
  const t: MTunnel = {
    scope: 'hub',
    look,
    available: true,
    reason: '',
    profile: { ...PROFILE(), address: '10.77.0.2/32', endpoint_host: 'pl-exit.example.net', peer_fingerprint: 'Qm7cZ2vd', warnings: [], uploaded_at: wt(8, 55, -3) },
    kill_switch: true,
    rows: [
      { id: 'school', on: true, kill_switch: null, lan: false, route: down ? route('blocked', wt(12, 12)) : route('tunnel', wt(9, 2)) },
      { id: 'photos', on: true, kill_switch: false, lan: false, route: down ? route('direct', wt(12, 12)) : route('error', wt(9, 2), refused, 'route_refused') },
      { id: 'browser', on: true, kill_switch: null, lan: false, moduleKill: true, route: down ? route('blocked', wt(12, 12)) : route('pending', null) },
      { id: 'notes', on: false, kill_switch: null, lan: false },
      { id: 'reminders', on: false, kill_switch: null, lan: false },
      { id: 'vault', on: false, kill_switch: null, lan: true },
    ],
    check: down ? null : { ok: true, exit_ip: '198.51.100.24', country: 'PL', colo: 'WAW', error: '', at: wt(11, 58) },
    status: down
      ? { state: 'down', latest_handshake: wt(12, 9), down_since: wt(12, 12), rx_bytes: 0, tx_bytes: 0, error: 'no handshake for 3m (last 2026-12-22 11:09:12 UTC)', error_code: '' }
      : { state: 'up', latest_handshake: ago(35_000), down_since: null, rx_bytes: 88_000_000, tx_bytes: 9_000_000, error: '', error_code: '' },
    applied: true,
    incident: down ? { since: wt(12, 12), blocked: true } : null,
    events: down
      ? [{ kind: 'down_blocked', at: wt(12, 12) }, { kind: 'profile', at: wt(8, 55, -3) }]
      : [{ kind: 'restored', at: wt(7, 20) }, { kind: 'down_blocked', at: wt(6, 58) }, { kind: 'profile', at: wt(8, 55, -3) }],
    broken: [{ account: 'acc_7q2mxk', error: 'unreadable' }],
    checks: [],
  }
  if (look === 'empty') return { ...t, profile: null, rows: t.rows.map((r) => ({ ...r, on: false, route: null })), status: null, check: null, events: [], incident: null }
  if (look === 'unavailable') return { ...t, available: false, reason: 'deployer: the kernel has no WireGuard module (modprobe wireguard: not found)', profile: null, status: null, check: null, events: [], incident: null }
  return t
}

let family: MTunnel = familySeed('empty')
let hub: MTunnel = hubSeed('empty')

function save() {
  sessionStorage.setItem(KEY, JSON.stringify({ family, hub }))
}

/** configureTunnels seeds the tunnels from `?tunnel=` and `?hubtunnel=`, else keeps this tab's. */
export function configureTunnels() {
  const q = new URLSearchParams(window.location.search)
  type Saved = { family: MTunnel; hub: MTunnel } | null
  let saved: Saved
  try {
    saved = JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as Saved
  } catch {
    saved = null
  }
  const f = q.get('tunnel')
  const h = q.get('hubtunnel')
  family = f && (TUNNEL_STATES as readonly string[]).includes(f) ? familySeed(f as FamilyLook) : (saved?.family ?? familySeed('empty'))
  hub = h && (HUB_TUNNEL_STATES as readonly string[]).includes(h) ? hubSeed(h as HubLook) : (saved?.hub ?? hubSeed('empty'))
  save()
}

/** stateOf is the answer of GET …/tunnel, with the effective switches and the counts worked out as the hub does. */
function stateOf(t: MTunnel): TunnelState {
  const modules: TunnelModule[] = t.rows.map((r) => {
    const def = r.moduleKill !== undefined ? { value: r.moduleKill, source: 'module' as const } : { value: t.kill_switch, source: 'tunnel' as const }
    return {
      id: r.id,
      name: TITLES[r.id]?.en ?? r.id,
      ...(TITLES[r.id] && { title: TITLES[r.id] }),
      eligible: true,
      on: r.on,
      kill_switch: r.kill_switch,
      lan: r.lan,
      effective: { kill_switch: r.kill_switch !== null ? { value: r.kill_switch, source: 'override' } : def },
      defaults: { kill_switch: def },
      route: t.scope === 'hub' && r.on ? (r.route ?? null) : null,
      // The sessions a tick would end: through the tunnel on a row that is on, the other way on one that is off.
      sessions: r.sessions ?? [],
    }
  })
  const counts = { tunnel: 0, pending: 0, blocked: 0, direct: 0, error: 0 }
  const shown = t.scope === 'hub' ? modules.filter((m) => m.on).map((m) => m.route) : modules.flatMap((m) => (m.on ? (m.sessions ?? []) : []).map((x) => x.route))
  for (const r of shown) counts[r?.state ?? 'pending'] += 1
  return {
    scope: t.scope,
    available: t.available,
    reason: t.reason,
    profile: t.profile,
    ...(t.profile_error && { profile_error: t.profile_error }),
    kill_switch: t.kill_switch,
    modules,
    check: t.check,
    route_counts: counts,
    status: t.status,
    status_at: t.status ? ago(10_000) : null,
    applied: t.applied,
    incident: t.incident,
    events: t.events,
    updated_at: t.profile?.uploaded_at ?? null,
    updated_by: t.profile ? 'per_alice' : null,
    ...(t.scope === 'hub' && { broken: t.broken ?? [] }),
  }
}

/** killOf is a row's kill switch in effect: its own, else the module's default, else the general switch. */
const killOf = (r: MRow, general: boolean) => r.kill_switch ?? r.moduleKill ?? general

async function body<T>(request: Request): Promise<T> {
  try {
    return (await request.json()) as T
  } catch {
    return {} as T
  }
}

export function tunnelHandlers({ guard, fail, slow }: Deps) {
  const ms = (n: number) => (uneven() ? 0 : slow() ? n * 6 : n)
  const scoped = (prefix: string, scope: 'family' | 'hub') => {
    const need = scope === 'hub' ? { superadmin: true } : { owner: true }
    const get = () => (scope === 'hub' ? hub : family)
    const put = (t: MTunnel) => {
      if (scope === 'hub') hub = t
      else family = t
      save()
    }
    const unavailable = (t: MTunnel) => (!t.available ? fail(503, 'unavailable', 'tunnels are not available on this server') : undefined)
    return [
      http.get(prefix, async ({ request }) => {
        await delay(ms(200))
        const g = guard(request, need)
        if (g) return g
        return HttpResponse.json(stateOf(get()))
      }),

      http.put(`${prefix}/profile`, async ({ request }) => {
        await delay(ms(400))
        const g = guard(request, need) ?? unavailable(get()) ?? guard(request, { ...need, stepUp: true })
        if (g) return g
        const { conf } = await body<{ conf?: string }>(request)
        if (typeof conf !== 'string' || !conf.trim()) return fail(400, 'invalid', 'conf is required')
        // The mock refuses a profile with PostUp as the hub would: three problems with their lines.
        if (/PostUp/i.test(conf)) return fail(400, 'invalid_profile', 'the profile is refused', { problems: BAD_PROFILE })
        const t = get()
        const fresh = scope === 'hub' ? hubSeed('up') : familySeed('up')
        const next: MTunnel = {
          ...t,
          profile: { ...(fresh.profile ?? PROFILE()), uploaded_at: new Date().toISOString() },
          profile_error: undefined,
          status: { ...UP(), state: 'applying', latest_handshake: null },
          applied: false,
          incident: null,
          check: null,
          rows: t.rows.map((r) => ({ ...r, sessions: [] })),
          events: [{ kind: 'profile' as const, at: new Date().toISOString() }, ...t.events].slice(0, 20),
        }
        put(next)
        // The deployer applies it a moment later.
        setTimeout(() => {
          const cur = get()
          if (cur.profile && !cur.applied) put({ ...cur, applied: true, status: { ...UP(), latest_handshake: new Date().toISOString() } })
        }, ms(2500))
        return HttpResponse.json(stateOf(next))
      }),

      http.delete(prefix, async ({ request }) => {
        await delay(ms(400))
        const g = guard(request, need) ?? guard(request, { ...need, stepUp: true })
        if (g) return g
        const t = get()
        put({ ...t, profile: null, profile_error: undefined, status: null, check: null, incident: null, events: [], applied: true, kill_switch: false, rows: t.rows.map((r) => ({ ...r, on: false, kill_switch: null, lan: false, sessions: [] })) })
        return new HttpResponse(null, { status: 204 })
      }),

      http.put(`${prefix}/settings`, async ({ request }) => {
        await delay(ms(250))
        const g = guard(request, need)
        if (g) return g
        const b = await body<{ kill_switch?: unknown }>(request)
        if (typeof b.kill_switch !== 'boolean') return fail(400, 'invalid', 'kill_switch must be a boolean')
        const t = get()
        // The sessions of the ticked modules that follow the general switch end when their kill switch in effect changes.
        const general = b.kill_switch
        const rows = t.rows.map((r) => (r.on && killOf(r, general) !== killOf(r, t.kill_switch) ? { ...r, sessions: [] } : r))
        put({ ...t, kill_switch: general, rows })
        return HttpResponse.json(stateOf(get()))
      }),

      http.put(`${prefix}/modules/:id`, async ({ request, params }) => {
        await delay(ms(250))
        const g = guard(request, need)
        if (g) return g
        const t = get()
        const row = t.rows.find((r) => r.id === params.id)
        if (!row) return fail(404, 'not_found', 'the tunnel may not route this module')
        const b = await body<{ on?: unknown; kill_switch?: unknown; lan?: unknown }>(request)
        if (typeof b.on !== 'boolean') return fail(400, 'invalid', 'on is required')
        if (b.kill_switch !== undefined && b.kill_switch !== null && typeof b.kill_switch !== 'boolean') return fail(400, 'invalid', 'kill_switch must be a boolean or null')
        const on = b.on
        const kill = (b.kill_switch ?? null) as boolean | null
        if (b.lan !== undefined && typeof b.lan !== 'boolean') return fail(400, 'invalid', 'lan must be a boolean')
        const lan = b.lan === true
        // Opening the home network to a route that did not reach it asks for a fresh passkey; closing it never does.
        if (on && lan && !(row.on && row.lan)) {
          const s = guard(request, { ...need, stepUp: true })
          if (s) return s
        }
        // A tick or a kill-switch change moves the workers' traffic: their sessions end. The home network does not.
        const ends = on !== row.on || (on && killOf({ ...row, kill_switch: kill }, t.kill_switch) !== killOf(row, t.kill_switch))
        const next = { ...row, on, kill_switch: kill, lan, sessions: ends ? [] : row.sessions, route: on && !row.on ? route('pending', null) : row.route }
        put({ ...t, rows: t.rows.map((r) => (r.id === row.id ? next : r)) })
        return HttpResponse.json(stateOf(get()))
      }),

      http.post(`${prefix}/check`, async ({ request }) => {
        await delay(ms(700))
        const g = guard(request, need)
        if (g) return g
        const t = get()
        if (!t.profile) return fail(409, 'no_profile', 'no profile')
        if (!t.applied) return fail(409, 'not_applied', 'the server has not applied the tunnel yet')
        const now = Date.now()
        t.checks = t.checks.filter((x) => now - x < 60_000)
        if (t.checks.length >= 6) return fail(429, 'rate_limited', 'at most 6 checks a minute')
        t.checks.push(now)
        const ok = t.status?.state === 'up'
        const check = ok
          ? { ok: true, exit_ip: scope === 'hub' ? '198.51.100.24' : '203.0.113.7', country: 'PL', colo: 'WAW', error: '', at: new Date().toISOString() }
          : { ok: false, exit_ip: '', country: '', colo: '', error: scope === 'hub' ? 'check: no answer through the tunnel within 5s' : 'the check through the tunnel failed', at: new Date().toISOString() }
        put({ ...t, check })
        return HttpResponse.json(check)
      }),
    ]
  }
  return [
    ...scoped('/api/account/tunnel', 'family'),
    ...scoped('/api/admin/tunnel', 'hub'),
    http.delete('/api/admin/tunnel/families/:account', async ({ request, params }) => {
      await delay(ms(300))
      const g = guard(request, { superadmin: true }) ?? guard(request, { superadmin: true, stepUp: true })
      if (g) return g
      if (!(hub.broken ?? []).some((b) => b.account === params.account)) return fail(404, 'not_found', 'no broken tunnel of that account')
      hub = { ...hub, broken: (hub.broken ?? []).filter((b) => b.account !== params.account) }
      save()
      return new HttpResponse(null, { status: 204 })
    }),
  ]
}
