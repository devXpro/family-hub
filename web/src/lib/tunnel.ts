// The tunnel card's wire types (docs/DESIGN.md §8.12) and the rules that turn a tunnel's state into the card's words.
// One component draws a family's tunnel («Family internet», /api/account/tunnel) and the hub's («Hub tunnel»,
// /api/admin/tunnel): the family's card says fixed words, the hub's adds the deployer's own. The home network has no
// general switch: each module's own `lan` opens it for that module alone.

import { dayDiff, fmtDate, fmtTime, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import type { TFunction } from 'i18next'

export type TunnelScope = 'hub' | 'family'
export type RouteState = 'pending' | 'tunnel' | 'direct' | 'blocked' | 'error'
export type SettingSource = 'override' | 'module' | 'tunnel'
export type TunnelEventKind = 'profile' | 'down_blocked' | 'down_direct' | 'restored'

export interface TunnelProblem {
  code: string
  line?: number
  message: string
  warning?: boolean
}

export interface TunnelProfile {
  type: string
  address: string
  endpoint_host: string
  endpoint_port: number
  peer_fingerprint: string
  preshared_key: boolean
  keepalive: number
  mtu: number
  warnings: TunnelProblem[]
  uploaded_at: string
}

export interface TunnelRoute {
  state: RouteState
  since: string | null
  error: string
  error_code: string
}

export interface TunnelSession {
  /** the person id */
  person: string
  /** "" when the person is gone */
  name: string
  /** the people palette index in the family order; null when the person is gone */
  color: number | null
  /** null before the deployer reported it: drawn as waiting */
  route: TunnelRoute | null
}

export interface TunnelModule {
  id: string
  /** the manifest's name: shown only for a module without a tab (adminName) */
  name: string
  /** the manifest's tab title per language, for a module with a tab: its name as the person reads it */
  title?: Record<string, string>
  /** false: a row kept from before; it can be turned off, not on */
  eligible: boolean
  on: boolean
  /** the row's own kill switch; null: the default (`defaults.kill_switch`) */
  kill_switch: boolean | null
  /** the module's own home-network switch: true opens the home network to this module alone */
  lan: boolean
  effective: { kill_switch: { value: boolean; source: SettingSource } }
  defaults: { kill_switch: { value: boolean; source: 'module' | 'tunnel' } }
  /** the hub tunnel's route of an `on` module; always null on a family's rows */
  route: TunnelRoute | null
  /**
   * the workers of the module that the row's tick would end: of an `on` row, those through the tunnel; of one that is
   * off, those the tunnel would take (a family's: the family's other ones; the hub's: the direct ones)
   */
  sessions?: TunnelSession[]
}

export interface TunnelStatus {
  state: 'applying' | 'up' | 'down' | 'error'
  latest_handshake: string | null
  down_since: string | null
  rx_bytes: number
  tx_bytes: number
  error: string
  error_code: string
}

export interface TunnelCheck {
  ok: boolean
  exit_ip: string
  country: string
  colo: string
  error: string
  at: string
}

export type RouteCounts = Record<RouteState, number>

export interface TunnelState {
  scope: TunnelScope
  available: boolean
  reason: string
  profile: TunnelProfile | null
  profile_error?: 'unreadable' | 'invalid' | 'refused' | 'too_many'
  kill_switch: boolean
  modules: TunnelModule[]
  check: TunnelCheck | null
  route_counts: RouteCounts
  status: TunnelStatus | null
  status_at: string | null
  applied: boolean
  incident: { since: string; blocked: boolean } | null
  events: { kind: TunnelEventKind; at: string }[]
  updated_at: string | null
  updated_by: string | null
  /** the superadmin's answer only: the families' tunnels the server leaves out */
  broken?: { account: string; error: string }[]
}

/** The body of PUT …/modules/{id}: the row, whole. */
export interface TunnelModuleRow {
  on: boolean
  kill_switch: boolean | null
  lan: boolean
}

export const tunnelPath = (scope: TunnelScope) => (scope === 'hub' ? '/admin/tunnel' : '/account/tunnel')

/** The look of the whole tunnel: what its status row says, in which colour, and the entry row's word. */
export type TunnelLook = 'empty' | 'connecting' | 'up' | 'down-blocked' | 'down-direct' | 'error' | 'profile-error' | 'unavailable'

export function lookOf(s: TunnelState): TunnelLook {
  if (!s.available) return 'unavailable'
  if (!s.profile) return 'empty'
  if (s.profile_error) return 'profile-error'
  const st = s.status?.state
  if (st === 'error') return 'error'
  if (s.incident) return s.incident.blocked ? 'down-blocked' : 'down-direct'
  if (st === 'down') return s.kill_switch ? 'down-blocked' : 'down-direct'
  if (!s.applied || st !== 'up') return 'connecting'
  return 'up'
}

export const isDown = (look: TunnelLook) => look === 'down-blocked' || look === 'down-direct'
export const isBroken = (look: TunnelLook) => look === 'error' || look === 'profile-error'

/** The status tile's colour (D2): working green, down orange in both modes, an error red, the rest grey. */
export function lookTone(look: TunnelLook): 'success' | 'warning' | 'danger' | 'neutral' {
  if (look === 'up') return 'success'
  if (isDown(look)) return 'warning'
  if (isBroken(look)) return 'danger'
  return 'neutral'
}

/** The entry row's short word for a look («Работает», «Не настроен»…). */
export function lookWord(look: TunnelLook): string {
  switch (look) {
    case 'empty':
      return 'tunnel.entry.empty'
    case 'connecting':
      return 'tunnel.entry.connecting'
    case 'up':
      return 'tunnel.entry.up'
    case 'down-blocked':
    case 'down-direct':
      return 'tunnel.entry.down'
    case 'error':
    case 'profile-error':
      return 'tunnel.entry.error'
    case 'unavailable':
      return 'tunnel.entry.unavailable'
  }
}

/** routeTone is a route badge's tone (P2): through the tunnel green, waiting or held grey, direct orange, error red. */
export function routeTone(state: RouteState | undefined): 'success' | 'warning' | 'danger' | 'neutral' {
  if (state === 'tunnel') return 'success'
  if (state === 'direct') return 'warning'
  if (state === 'error') return 'danger'
  return 'neutral'
}

/** routeWords is a route badge's words, the same for a module of the hub tunnel and a family's session. */
export function routeWords(route: TunnelRoute | null, t: TFunction, lang: Lang): string {
  switch (route?.state) {
    case 'tunnel':
      return route.since ? t('tunnel.route.tunnel', { time: fmtTime(route.since, lang) }) : t('tunnel.route.tunnel_now')
    case 'direct':
      return t('tunnel.route.direct')
    case 'error':
      return t('tunnel.route.error')
    default:
      return t('tunnel.route.pending')
  }
}

/** hasOwnSettings: the row sets the kill switch itself or opens the home network. */
export const hasOwnSettings = (m: TunnelModule) => m.kill_switch !== null || m.lan

/** summaryParts is a module row's meta line: what it does when the tunnel drops, who decided, and the home network. */
export function summaryParts(m: TunnelModule, t: TFunction): string[] {
  const k = m.effective.kill_switch
  const parts = [t(k.value ? 'tunnel.summary.block' : 'tunnel.summary.direct')]
  if (k.source === 'module') parts.push(t('tunnel.summary.module'))
  if (m.lan) parts.push(t('tunnel.summary.lan'))
  return parts
}

/** sessionsOf is every session that runs through the tunnel, of the modules that are on. */
export function sessionsOf(s: TunnelState): TunnelSession[] {
  return s.modules.flatMap((m) => (m.on ? (m.sessions ?? []) : []))
}

/** endedByModuleKill is the sessions a module's own kill switch `kill` ends: its sessions, when the value in effect changes. */
export function endedByModuleKill(m: TunnelModule, kill: boolean | null): TunnelSession[] {
  const next = kill ?? m.defaults.kill_switch.value
  return m.on && next !== m.effective.kill_switch.value ? (m.sessions ?? []) : []
}

/** endedByTick is the sessions a module's tick `on` ends: a change of the tick moves its sessions' traffic. */
export function endedByTick(m: TunnelModule, on: boolean): TunnelSession[] {
  return on !== m.on ? (m.sessions ?? []) : []
}

/** endedByGeneralKill is the sessions the general kill switch `kill` ends: those of the modules that follow it. */
export function endedByGeneralKill(s: TunnelState, kill: boolean): TunnelSession[] {
  return s.modules.flatMap((m) => (m.on && m.effective.kill_switch.source === 'tunnel' && m.effective.kill_switch.value !== kill ? (m.sessions ?? []) : []))
}

/** joinNames is «Alice», «Alice и Bob», «Alice, Bob и Carlos». */
export function joinNames(names: string[], t: TFunction): string {
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} ${t('tunnel.and')} ${names[names.length - 1]}`
}

/** statusWords is the status row's title and the parts of its subtitle. */
export function statusWords(s: TunnelState, look: TunnelLook, t: TFunction, lang: Lang): { title: string; parts: string[] } {
  switch (look) {
    case 'connecting':
      return { title: t('tunnel.connecting.title'), parts: [t('tunnel.connecting.text')] }
    case 'up':
      return {
        title: t('tunnel.up.title'),
        parts: s.check?.ok ? [t('tunnel.up.exit', { country: countryVia(s.check.country, t, lang) }), s.check.exit_ip] : [t('tunnel.up.answers')],
      }
    case 'down-blocked':
    case 'down-direct': {
      const since = s.incident?.since ?? s.status?.down_since
      const cause = since ? t('tunnel.down.since', { time: fmtTime(since, lang) }) : t('tunnel.down.cause')
      if (s.scope === 'family') return { title: t('tunnel.down.title'), parts: [cause, t(look === 'down-blocked' ? 'tunnel.down.wait' : 'tunnel.down.direct')] }
      const c = s.route_counts
      const what =
        c.blocked && c.direct
          ? `${t('tunnel.down.n_wait', { count: c.blocked })}, ${t('tunnel.down.n_direct', { count: c.direct })}`
          : c.direct
            ? t('tunnel.down.modules_direct')
            : c.blocked
              ? t('tunnel.down.modules_wait')
              : ''
      return { title: t('tunnel.down.title'), parts: what ? [cause, what] : [cause] }
    }
    case 'error': {
      const code = s.status?.error_code
      const known = ['address_refused', 'endpoint_refused', 'endpoint_unresolved', 'tunnel_error']
      const key = `tunnel.error.${code && known.includes(code) ? code : 'tunnel_error'}`
      return { title: t('tunnel.error.title'), parts: [t(key, { address: s.profile?.address.replace(/\/32$/, '') ?? '', host: s.profile?.endpoint_host ?? '' })] }
    }
    case 'profile-error':
      return { title: t(profileErrorKey(s.profile_error)), parts: [t('tunnel.profile_error.text')] }
    default:
      return { title: '', parts: [] }
  }
}

// The copy keys of the profile errors: `too_many` is `full` and `no_room`, since a key ending in `_many` would read as
// a plural form.
const PROFILE_ERROR_KEY: Record<string, string> = { unreadable: 'unreadable', invalid: 'invalid', refused: 'refused', too_many: 'full' }
const BROKEN_KEY: Record<string, string> = { unreadable: 'unreadable', invalid: 'invalid', refused: 'refused', too_many: 'no_room' }

/** profileErrorKey is the title of a tunnel the server leaves out (`profile_error`); an unknown one reads as invalid. */
export const profileErrorKey = (e: string | undefined) => `tunnel.profile_error.${PROFILE_ERROR_KEY[e ?? ''] ?? 'invalid'}`

/** brokenKey is the words of a family's broken tunnel in the hub's list. */
export const brokenKey = (e: string) => `tunnel.broken.${BROKEN_KEY[e] ?? e}`

/** warningParts is the hub's warning line: modules whose route failed and families whose tunnel is broken. */
export function warningParts(s: TunnelState, t: TFunction): string[] {
  if (s.scope !== 'hub') return []
  const failed = s.route_counts.error
  const broken = (s.broken ?? []).length
  const parts: string[] = []
  if (failed > 0) parts.push(t('tunnel.warning.failed', { count: failed }))
  if (broken > 0) parts.push(t('tunnel.warning.broken', { count: broken }))
  return parts
}

/**
 * countryVia is «через Польшу» / "via Poland": a translation may name the country itself
 * (`tunnel.country.<CODE>`, Russian needs the accusative after «через»), else Intl's name in the language.
 */
export function countryVia(code: string, t: TFunction, lang: Lang): string {
  const key = `tunnel.country.${code.toUpperCase()}`
  const own = t(key, { defaultValue: '' })
  if (own) return own
  try {
    return new Intl.DisplayNames([lang], { type: 'region' }).of(code.toUpperCase()) ?? code
  } catch {
    return code
  }
}

/** agoShort is «20 с назад», «3 мин назад», «2 ч назад»: how long ago the router answered. */
export function agoShort(iso: string, now: number, t: TFunction): string {
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000))
  if (s < 60) return t('tunnel.ago.s', { n: s })
  if (s < 3600) return t('tunnel.ago.m', { n: Math.round(s / 60) })
  return t('tunnel.ago.h', { n: Math.round(s / 3600) })
}

/** dayTime is «сегодня, 09:41», «вчера, 21:00», «19 декабря, 08:55» (iD10). */
export function dayTime(iso: string, lang: Lang, now: number, t: TFunction): string {
  const d = new Date(iso)
  const diff = dayDiff(d, new Date(now))
  const day = diff === 0 ? t('tunnel.today') : diff === -1 ? t('tunnel.yesterday') : fmtDate(iso, lang, new Date(now))
  return `${day}, ${fmtTime(iso, lang)}`
}

/** problemText is a refusal's or a warning's words by its code, else the hub's English message. */
export function problemText(p: TunnelProblem, t: TFunction): string {
  const key = `tunnel.${p.warning ? 'warn' : 'code'}.${p.code}`
  const s = t(key, { defaultValue: '' })
  return s || p.message
}
