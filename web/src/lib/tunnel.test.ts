import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { HouseHeart } from 'lucide-react'
import { beforeAll, describe, expect, it } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import {
  endedByGeneralKill,
  endedByModuleKill,
  hasOwnSettings,
  lookOf,
  routeWords,
  statusWords,
  summaryParts,
  warningParts,
  type TunnelModule,
  type TunnelSession,
  type TunnelState,
} from './tunnel'

// The tunnel card's rules (docs/DESIGN.md §8.12, FORKS.md Part T): the look of a tunnel, its words, and which
// sessions a kill-switch change ends. A module's home network is its own switch and ends nothing.

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
const t = i18n.t.bind(i18n)

const at = '2026-12-22T11:10:00.000Z'
const alice: TunnelSession = { person: 'per_alice', name: 'Alice', color: 1, route: { state: 'tunnel', since: at, error: '', error_code: '' } }
const UP: NonNullable<TunnelState['status']> = { state: 'up', latest_handshake: at, down_since: null, rx_bytes: 0, tx_bytes: 0, error: '', error_code: '' }
const bob: TunnelSession = { ...alice, person: 'per_bob', name: 'Bob', color: 4 }

function mod(over: Partial<TunnelModule> = {}): TunnelModule {
  return {
    id: 'browser',
    name: 'Browser',
    eligible: true,
    on: true,
    kill_switch: null,
    lan: false,
    effective: { kill_switch: { value: true, source: 'module' } },
    defaults: { kill_switch: { value: true, source: 'module' } },
    route: null,
    sessions: [alice, bob],
    ...over,
  }
}

function state(over: Partial<TunnelState> = {}): TunnelState {
  return {
    scope: 'family',
    available: true,
    reason: '',
    profile: {
      type: 'wireguard',
      address: '10.66.0.2/32',
      endpoint_host: 'vpn.example.net',
      endpoint_port: 51820,
      peer_fingerprint: 'xTIBA5rb',
      preshared_key: true,
      keepalive: 25,
      mtu: 0,
      warnings: [],
      uploaded_at: at,
    },
    kill_switch: false,
    modules: [mod()],
    check: { ok: true, exit_ip: '203.0.113.7', country: 'PL', colo: 'WAW', error: '', at },
    route_counts: { tunnel: 2, pending: 0, blocked: 0, direct: 0, error: 0 },
    status: UP,
    status_at: at,
    applied: true,
    incident: null,
    events: [],
    updated_at: at,
    updated_by: 'per_alice',
    ...over,
  }
}

describe('the look of a tunnel', () => {
  it('reads the state in order: unavailable, empty, left out, error, down, applying, up', () => {
    expect(lookOf(state({ available: false }))).toBe('unavailable')
    expect(lookOf(state({ profile: null }))).toBe('empty')
    expect(lookOf(state({ profile_error: 'refused' }))).toBe('profile-error')
    expect(lookOf(state({ status: { ...UP, state: 'error', error_code: 'endpoint_unresolved' } }))).toBe('error')
    expect(lookOf(state({ incident: { since: at, blocked: true } }))).toBe('down-blocked')
    expect(lookOf(state({ incident: { since: at, blocked: false } }))).toBe('down-direct')
    expect(lookOf(state({ applied: false }))).toBe('connecting')
    expect(lookOf(state({ status: { ...UP, state: 'applying' } }))).toBe('connecting')
    expect(lookOf(state())).toBe('up')
  })

  it('says the exit of a working tunnel, the router before a check', () => {
    expect(statusWords(state(), 'up', t, 'en')).toEqual({ title: 'Working', parts: ['Exit via Poland', '203.0.113.7'] })
    expect(statusWords(state({ check: null }), 'up', t, 'en').parts).toEqual(['The router answers'])
  })

  it('gives a family fixed words for an error, the code’s or the generic one', () => {
    const err = (code: string) => state({ status: { ...UP, state: 'error', error: 'deployer words', error_code: code } })
    expect(statusWords(err('endpoint_unresolved'), 'error', t, 'en').parts[0]).toContain('vpn.example.net')
    expect(statusWords(err('address_refused'), 'error', t, 'en').parts[0]).toContain('10.66.0.2')
    expect(statusWords(err('something_new'), 'error', t, 'en').parts[0]).toBe(t('tunnel.error.tunnel_error'))
  })

  it('counts the hub’s waiting and direct modules from the answer’s route counts', () => {
    const hub = state({ scope: 'hub', incident: { since: at, blocked: true }, route_counts: { tunnel: 0, pending: 0, blocked: 2, direct: 1, error: 0 } })
    expect(statusWords(hub, 'down-blocked', t, 'en').parts[1]).toBe('2 modules wait, 1 goes direct')
    const waiting = { ...hub, route_counts: { ...hub.route_counts, direct: 0 } }
    expect(statusWords(waiting, 'down-blocked', t, 'en').parts[1]).toBe(t('tunnel.down.modules_wait'))
  })

  it('warns the superadmin of failed routes and broken family tunnels, never a family', () => {
    const counts = { tunnel: 1, pending: 0, blocked: 0, direct: 0, error: 1 }
    expect(warningParts(state({ scope: 'hub', route_counts: counts, broken: [{ account: 'acc_x', error: 'unreadable' }] }), t)).toEqual([
      '1 module not connected',
      '1 family tunnel with an error',
    ])
    expect(warningParts(state({ route_counts: counts }), t)).toEqual([])
  })

  it('draws a route without a report as waiting', () => {
    expect(routeWords(null, t, 'en')).toBe(t('tunnel.route.pending'))
    expect(routeWords({ state: 'direct', since: at, error: '', error_code: '' }, t, 'en')).toBe(t('tunnel.route.direct'))
  })
})

describe('a module row', () => {
  it('sums up the kill switch, who set it and the module’s own home network', () => {
    expect(summaryParts(mod(), t)).toEqual([t('tunnel.summary.block'), t('tunnel.summary.module')])
    expect(summaryParts(mod({ lan: true }), t)).toEqual([t('tunnel.summary.block'), t('tunnel.summary.module'), t('tunnel.summary.lan')])
    expect(hasOwnSettings(mod())).toBe(false)
    expect(hasOwnSettings(mod({ lan: true }))).toBe(true)
    expect(hasOwnSettings(mod({ kill_switch: false }))).toBe(true)
  })
})

describe('the sessions a kill-switch change ends', () => {
  it('ends a module’s sessions only when its kill switch in effect changes', () => {
    expect(endedByModuleKill(mod(), false)).toEqual([alice, bob])
    // The default already blocks: an explicit «Block» moves no traffic.
    expect(endedByModuleKill(mod(), true)).toEqual([])
    expect(endedByModuleKill(mod({ kill_switch: false, effective: { kill_switch: { value: false, source: 'override' } } }), null)).toEqual([alice, bob])
    expect(endedByModuleKill(mod({ on: false }), false)).toEqual([])
  })

  it('ends with the general switch only the sessions of the modules that follow it', () => {
    const follows = mod({ id: 'photos', effective: { kill_switch: { value: false, source: 'tunnel' } }, defaults: { kill_switch: { value: false, source: 'tunnel' } }, sessions: [bob] })
    const s = state({ modules: [mod(), follows] })
    expect(endedByGeneralKill(s, true)).toEqual([bob])
    expect(endedByGeneralKill(s, false)).toEqual([])
  })
})
