// MSW handlers for the whole hub API the SPA uses: docs/SECURITY.md §4 (auth, account, superadmin) and the consent API
// of §5.5. They follow the real rules where the SPA can see them: sessions, the CSRF header, owner and superadmin
// marks, step-up, invites that expire and are used once, one-time consent transactions, and deployer jobs that
// move step by step.

import type { AdminAccount, AuditEntry, Connection, ConsentTxn, CreatedDeviceLink, CreatedRecovery, DeviceLink, Me, Passkey, RecoveryLink, SelfDelete, Session } from '@devxpro/mcp-gatekeeper-ui'
import { delay, http, HttpResponse } from 'msw'
import { BUNDLE_ID } from '@/lib/bundle'
import type { AccountModule, AdminModule, FHAccount, Job, JobStep, LeavingModule, ModuleAccess, ModuleRelease, PlanResponse, ReleaseRef, SetupState } from '@/lib/types'
import type { TabPage } from '@/lib/tabs'
import { commitOf, genericManifest, KNOWN, RELEASES, SCENARIOS, seed, type MBundleChoice, type MInvite, type MJob, type MockState, type MPerson, type Scenario } from './data'
import { ICONS, iconBytes } from './icons'
import { openForm, pairingPut, pairingRead, personalPut, rotateKey, sealedForm, sealingKey, signOut } from './personal'
import { choresAction, choresDocument, choresForm, choresFormSend } from './chores'
import { liveAction, liveDocument, liveHandlers } from './live'
import { pagesCheck, pagesPage } from './pages'
import { configureTunnels, tunnelHandlers } from './tunnel'
import { genericAction, genericDocument, genericPage, workersView } from './generic'
import { cleanFreed, diskView, moduleResourcesView, resourcesView } from './resources'
import { configureUneven, hangs, uneven, unevenDelay } from './uneven'

// ---------------------------------------------------------------- state

const DB_KEY = 'fh.mock.db'
let db: MockState = seed('default', false)

/** configureFromUrl seeds a scenario from `?mock=` (and `?slow=1`, `?uneven=1`), or keeps the state of this tab. */
export function configureFromUrl() {
  const q = new URLSearchParams(window.location.search)
  const asked = q.get('mock')
  let saved: MockState | null
  try {
    saved = JSON.parse(sessionStorage.getItem(DB_KEY) ?? 'null') as MockState | null
  } catch {
    saved = null
  }
  const scenario = (SCENARIOS as readonly string[]).includes(asked ?? '') ? (asked as Scenario) : undefined
  const slow = q.has('slow') ? q.get('slow') !== '0' : (saved?.slow ?? false)
  if (q.has('revs')) sessionStorage.setItem('fh.mock.revs', q.get('revs') ?? '1')
  if (saved && (!scenario || scenario === saved.scenario)) {
    db = { ...saved, slow }
  } else {
    db = seed(scenario ?? (import.meta.env.VITE_FH_DEMO ? 'demo' : 'default'), slow)
  }
  save()
  configureUneven(q)
  configureTunnels()
}

function save() {
  sessionStorage.setItem(DB_KEY, JSON.stringify(db))
}

const ms = (fast: number) => (uneven() ? 0 : db.slow ? fast * 6 : fast)
/** The step-up window of internal/auth: a sign-in or a fresh passkey assertion. */
const STEP_UP_MS = 5 * 60_000
const rand = (n = 10) => Array.from(crypto.getRandomValues(new Uint8Array(n)), (b) => 'abcdefghijklmnopqrstuvwxyz234567'[b % 32]).join('')
const b64url = (bytes: Uint8Array) => btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
const randomB64 = (n: number) => b64url(crypto.getRandomValues(new Uint8Array(n)))
const nowIso = () => new Date().toISOString()
/** THIS_SESSION is the public id of this browser's session in GET /api/me/sessions. */
const THIS_SESSION = 'ses_thisbrowser22222'
const B64URL_43 = /^[A-Za-z0-9_-]{43}$/
/** sha256b64 is base64url(SHA-256(ASCII of s)), the PKCE S256 transform. */
const sha256b64 = async (s: string) => b64url(new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s))))
/** The live app-connect grants (the code's hash, the challenge): kept for the life of the page, like a real server's short-lived rows. */
const appGrants: { id: string; hash: string; challenge: string; person: string; expires: number }[] = []
const auditId = () => (Date.now().toString(16) + rand(8)).padEnd(24, '0').slice(0, 24)

// ---------------------------------------------------------------- answers

function fail(status: number, error: string, message: string, extra: Record<string, unknown> = {}, headers: Record<string, string> = {}) {
  return HttpResponse.json({ error, message, ...extra }, { status, headers })
}

const noContent = () => new HttpResponse(null, { status: 204 })

async function body<T>(request: Request): Promise<T> {
  try {
    return (await request.json()) as T
  } catch {
    return {} as T
  }
}

function viewer(): MPerson | undefined {
  return db.session ? db.people.find((p) => p.id === db.session) : undefined
}

type Guard = Response | undefined

/** guard applies the rules of §5.2 and §5.9: the CSRF header on writes, a session, the owner and superadmin marks, step-up. */
function guard(request: Request, need: { owner?: boolean; superadmin?: boolean; stepUp?: boolean; session?: boolean } = {}): Guard {
  if (request.method !== 'GET' && request.headers.get('X-Family-Hub') !== '1') return fail(403, 'forbidden', 'missing X-Family-Hub header')
  if (need.session === false) return undefined
  const v = viewer()
  if (!v) return fail(401, 'no_session', 'no session')
  if (need.superadmin && !v.superadmin) return fail(403, 'forbidden', 'superadmin only')
  if (need.owner && v.role !== 'owner') return fail(403, 'forbidden', 'owner only')
  if (need.stepUp && db.stepUpUntil < Date.now()) return fail(403, 'step_up_required', 'this needs a fresh passkey')
  return undefined
}

function audit(action: string, extra: { account?: string; target?: string; detail?: Record<string, string> } = {}) {
  db.audit.unshift({ id: auditId(), at: nowIso(), actor: db.session ?? undefined, action, ip: '203.0.113.7', ...extra })
}

function me(v: MPerson): Me {
  const a = db.accounts.find((x) => x.id === v.account)
  return {
    person: { id: v.id, name: v.name, role: v.role, superadmin: v.superadmin },
    account: { id: v.account, name: a?.name ?? '' },
    step_up_until: db.stepUpUntil > Date.now() ? new Date(db.stepUpUntil).toISOString() : null,
    ...(v.notice ? { recovery_notice: v.notice } : {}),
    // A live recovery link made for the person themselves: read only, so someone who can still sign in knows it exists.
    ...(pendingFor(v) ? { pending_recovery: pendingFor(v) } : {}),
  }
}

/** pendingFor is GET /api/me "pending_recovery": who made the live recovery link of person v, and until when. */
function pendingFor(v: MPerson) {
  const inv = db.invites.find((i) => i.kind === 'recovery' && i.person === v.id && pending(i))
  if (!inv) return undefined
  const by = db.people.find((p) => p.id === inv.issued_by)
  return { created_by: { id: by?.id ?? '', name: by?.name ?? '' }, expires_at: inv.expires_at }
}

const pending = (i: MInvite) => !i.used && new Date(i.expires_at).getTime() > Date.now()

/** liveRecovery is the person's live recovery link, as member rows show it (never its URL). */
function liveRecovery(personId: string): RecoveryLink | null {
  const inv = db.invites.find((i) => i.kind === 'recovery' && i.person === personId && pending(i))
  if (!inv) return null
  const by = db.people.find((p) => p.id === inv.issued_by)
  return { id: inv.id, created_at: inv.created_at ?? nowIso(), expires_at: inv.expires_at, created_by: { id: by?.id ?? '', name: by?.name ?? '' } }
}

function visibleTo(accountId: string) {
  return db.modules.filter((m) => m.visibility.all || m.visibility.accounts.includes(accountId))
}

function switchOf(accountId: string, moduleId: string) {
  let s = db.switches.find((x) => x.account === accountId && x.module === moduleId)
  if (!s) {
    s = { account: accountId, module: moduleId, enabled: false, set: {}, healthy: true }
    db.switches.push(s)
  }
  return s
}

/** accessOf is who may use a module, as the owner sees it: the stored access, or the whole family by default. */
function accessOf(accountId: string, moduleId: string): ModuleAccess {
  const a = switchOf(accountId, moduleId).access
  return a?.mode === 'selected' ? { mode: 'selected', people: [...(a.people ?? [])] } : { mode: 'all' }
}

/** mayUse: the person may use the module, apart from the family's switch (the owner always may). */
function mayUse(accountId: string, moduleId: string, personId: string | undefined) {
  const person = db.people.find((p) => p.id === personId)
  if (person?.role === 'owner') return true
  const a = accessOf(accountId, moduleId)
  return a.mode === 'all' || (!!personId && (a.people ?? []).includes(personId))
}

/** personalOf is the viewer's own setup of a module with a personal setup, as that module keeps it. */
function personalOf(v: MPerson, moduleId: string) {
  db.personal ??= []
  let p = db.personal.find((x) => x.account === v.account && x.person === v.id && x.module === moduleId)
  if (!p) {
    p = { account: v.account, person: v.id, module: moduleId, set: {}, configured: false }
    db.personal.push(p)
  }
  return p
}

/** connected: the viewer is signed in to their own setup of a personal module (the hub keeps a record of that). */
function connected(v: MPerson, moduleId: string) {
  return (db.personal ?? []).some((x) => x.account === v.account && x.person === v.id && x.module === moduleId && x.configured)
}

/**
 * writable is the module whose setup the viewer may read and write: one visible to the account, or a personal one
 * hidden from it that they are still signed in to, so that they can sign out of it.
 */
function writable(v: MPerson, moduleId: string) {
  const m = db.modules.find((x) => x.id === moduleId)
  if (!m) return undefined
  return visibleTo(v.account).includes(m) || (m.manifest.setup_scope === 'person' && connected(v, m.id)) ? m : undefined
}

/**
 * leavingOf is GET /api/account "leaving": the personal modules switched off for the viewer's account, or hidden from
 * it, that they are still signed in to.
 */
function leavingOf(v: MPerson): LeavingModule[] {
  return db.modules
    .filter((m) => m.manifest.setup_scope === 'person' && connected(v, m.id))
    .map((m) => ({ m, visible: visibleTo(v.account).includes(m) }))
    .filter(({ m, visible }) => !visible || !switchOf(v.account, m.id).enabled)
    .map(({ m, visible }) => ({ id: m.id, name: m.manifest.name, hidden: !visible }))
}

/** configured is the family's flag; a personal setup never writes it, so it stays false there, as in the hub. */
function configured(accountId: string, moduleId: string) {
  const m = db.modules.find((x) => x.id === moduleId)
  const s = switchOf(accountId, moduleId)
  const required = (m?.manifest.setup ?? []).filter((f) => f.required)
  return required.every((f) => s.set[f.key]) && !s.error
}

/** mockMcpUrl is a module's address; localStorage `fh.mock.mcpurl` (a test hook) swaps it for a long one, to check wrapping. */
function mockMcpUrl(moduleId: string): string {
  return window.localStorage.getItem('fh.mock.mcpurl') ?? `${window.location.origin}/mcp/${moduleId}`
}

function accountModule(accountId: string, moduleId: string): AccountModule {
  const m = db.modules.find((x) => x.id === moduleId)
  const s = switchOf(accountId, moduleId)
  const man = m?.manifest
  return {
    id: moduleId,
    name: man?.name ?? moduleId,
    description: man?.description ?? '',
    enabled: s.enabled,
    configured: configured(accountId, moduleId),
    healthy: s.healthy && m?.state === 'running',
    mcp_url: mockMcpUrl(moduleId),
    // The manifest's tab (label per language, icon), only when the module declares one.
    // The viewer's pin joins it on a hub that knows pins; a pin never set is off.
    ...(man?.tab ? { tab: db.pins ? { ...man.tab, pinned: db.pins[moduleId] === true } : man.tab } : {}),
    // The manifest's setup scope, steps and error texts, only when it declares them.
    ...(man?.setup_scope ? { setup_scope: man.setup_scope } : {}),
    ...(man?.setup_steps?.length ? { setup_steps: man.setup_steps } : {}),
    ...(man?.setup_errors && Object.keys(man.setup_errors).length > 0 ? { setup_errors: man.setup_errors } : {}),
    // Whether the manifest has setup fields at all: without any there is no Setup row and never "Needs setup".
    has_setup: (man?.setup ?? []).length > 0,
  }
}

/** The card of GET /api/account/bundle (internal/admin/bundle.go); the UI reads it, nothing else carries it. */
interface BundleCard {
  name: string
  mcp_url: string
  saved: boolean
  modules: { id: string; name: string; icon?: string; selected: boolean; new: boolean; needs_setup: boolean }[]
}

/** dropBundles keeps the saved choices that keep holds: a person's or an account's erase takes their choice along. */
function dropBundles(keep: (c: MBundleChoice) => boolean) {
  if (db.bundles) db.bundles = db.bundles.filter(keep)
}

/** pullFromBundles takes a module whose data is wiped out of every choice (BundleStore.DeleteModule). */
function pullFromBundles(moduleId: string) {
  if (db.bundles) db.bundles = db.bundles.map((c) => ({ ...c, modules: c.modules.filter((id) => id !== moduleId), seen: c.seen.filter((id) => id !== moduleId) }))
}

/** setUp: the module answers "configured" for this person (a personal setup is the person's own). */
function setUp(v: MPerson, moduleId: string) {
  const am = accountModule(v.account, moduleId)
  return am.setup_scope === 'person' ? personalOf(v, moduleId).configured : am.configured
}

/** bundleChoiceOf is the person's saved choice, if any. */
function bundleChoiceOf(v: MPerson): MBundleChoice | undefined {
  return (db.bundles ?? []).find((c) => c.account === v.account && c.person === v.id)
}

/**
 * bundleShown are the modules the person may put in the bundle now: running, on for the family, visible, and
 * allowed for them. The card shows those that are set up, and those they ticked before.
 */
function bundleShown(v: MPerson) {
  const choice = bundleChoiceOf(v)
  return visibleTo(v.account)
    .filter((m) => m.state === 'running' && switchOf(v.account, m.id).enabled && mayUse(v.account, m.id, v.id))
    .filter((m) => setUp(v, m.id) || (choice?.modules.includes(m.id) ?? false))
    .sort((a, b) => (a.id < b.id ? -1 : 1))
}

/** bundleCard is what the Services page reads: before a first save everything shown is ticked and nothing is new. */
function bundleCard(v: MPerson): BundleCard {
  const choice = bundleChoiceOf(v)
  return {
    name: 'Family Hub',
    mcp_url: `${window.location.origin}/mcp/all`,
    saved: choice !== undefined,
    modules: bundleShown(v).map((m) => {
      const selected = choice ? choice.modules.includes(m.id) : true
      return {
        id: m.id,
        name: m.manifest.name,
        ...(ICONS[m.id] ? { icon: ICONS[m.id].hash } : {}),
        selected,
        new: choice ? !choice.seen.includes(m.id) : false,
        needs_setup: choice ? selected && !setUp(v, m.id) : false,
      }
    }),
  }
}

/**
 * bundleTxn is the consent of a connection to the bundle: the tools of the services the person ticked, each under its
 * service's name (`group`). Nothing ticked is an empty list: the page offers no Allow then.
 */
function bundleTxn(v: MPerson, t: MockState['txns'][number]) {
  if (!db.bundles) return fail(404, 'not_found', 'no such transaction')
  const a = db.accounts.find((x) => x.id === v.account)
  const ticked = bundleCard(v).modules.filter((m) => m.selected)
  const out: ConsentTxn = {
    assistant: t.assistant,
    client_name: t.client_name,
    redirect_host: new URL(t.redirect_uri).host,
    resource: {
      id: BUNDLE_ID,
      name: 'Family Hub',
      description: 'One connector for the services you put in it on the Services page.',
      tools: ticked.flatMap((c) =>
        (db.modules.find((x) => x.id === c.id)?.manifest.tools ?? []).map((x) => ({ name: `${c.id}_${x.name}`, title: x.title, access: x.access, group: c.name })),
      ),
    },
    account: { id: v.account, name: a?.name ?? '' },
    already_granted: false,
    started_from: t.started_from,
    client_kind: t.client_kind,
  }
  return HttpResponse.json(out)
}

/** selfDeleteOf is GET /api/account "self_delete" (people.Options.SelfDelete): the superadmin never leaves, the last
 * owner of the account deletes the family instead, anyone else may delete their own account now. */
function selfDeleteOf(v: MPerson): SelfDelete {
  if (v.superadmin) return 'superadmin'
  const otherOwner = db.people.some((p) => p.account === v.account && p.id !== v.id && p.role === 'owner')
  return v.role === 'owner' && !otherOwner ? 'last_owner' : 'allowed'
}

function account(accountId: string): FHAccount {
  const a = db.accounts.find((x) => x.id === accountId)
  const v = viewer()
  return {
    id: accountId,
    name: a?.name ?? '',
    members: db.people
      .filter((p) => p.account === accountId)
      .map((p) => ({
        id: p.id,
        name: p.name,
        role: p.role,
        joined_at: p.joined_at,
        you: p.id === v?.id,
        // people.Options.Recovery: an owner's view of the others carries the live link, or null (never on their own row).
        ...(v?.role === 'owner' && p.id !== v.id ? { recovery: liveRecovery(p.id) } : {}),
      })),
    invites: db.invites
      .filter((i) => i.account === accountId && i.kind === 'member' && !i.used && new Date(i.expires_at).getTime() > Date.now())
      .map((i) => ({ id: i.id, name: i.name, expires_at: i.expires_at })),
    // The owner gets every module visible to the family, to switch it on, with who may use it; a member only the ones
    // that are on and that they may use, with no word of who else may.
    modules: visibleTo(accountId)
      .filter((m) => v?.role === 'owner' || (switchOf(accountId, m.id).enabled && mayUse(accountId, m.id, v?.id)))
      .map((m) => ({ ...accountModule(accountId, m.id), ...(v?.role === 'owner' ? { access: accessOf(accountId, m.id) } : {}) })),
    leaving: v ? leavingOf(v) : [],
    ...(v ? { self_delete: selfDeleteOf(v) } : {}),
    // The family's colours as the hub gives them (core.FamilyColors): by when each joined, ties by id, in the palette
    // order purple, teal, orange, pink, green, blue, indigo, brown.
    people_colors: Object.fromEntries(
      db.people
        .filter((p) => p.account === accountId)
        .sort((x, y) => x.joined_at.localeCompare(y.joined_at) || x.id.localeCompare(y.id))
        .map((p, i) => [p.id, [1, 4, 2, 3, 5, 0, 6, 7][i % 8]]),
    ),
  }
}

function enabledFor(accountId: string, moduleId: string) {
  return visibleTo(accountId).some((m) => m.id === moduleId) && switchOf(accountId, moduleId).enabled && db.modules.some((m) => m.id === moduleId && m.state !== 'failed')
}

/** grantOf is the person's active grant of the transaction's client and module, which approve reuses. */
function grantOf(v: MPerson, t: MockState['txns'][number]) {
  return db.grants.find((x) => x.person === v.id && x.module === t.module && x.assistant === t.assistant && x.client_name === t.client_name)
}

/** The words of the 403 when the transaction cookie of this browser does not match. */
const FOREIGN_TXN = 'this connection was started in another browser; start connecting from the assistant again'

function auditOut(list: MockState['audit'], url: URL): AuditEntry[] {
  const before = url.searchParams.get('before')
  const limit = Number(url.searchParams.get('limit') ?? 50) || 50
  const sorted = [...list].sort((a, b) => (a.id < b.id ? 1 : -1))
  const from = before ? sorted.findIndex((e) => e.id < before) : 0
  return (from < 0 ? [] : sorted.slice(from, from + limit)).map((e) => ({
    id: e.id,
    at: e.at,
    action: e.action,
    actor: e.actor ?? null,
    actor_name: e.actor ? db.people.find((p) => p.id === e.actor)?.name : undefined,
    target: e.target,
    detail: e.detail ?? null,
    ip: e.ip,
  }))
}

// ---------------------------------------------------------------- WebAuthn options a virtual authenticator can sign

// The hub answers {"options": <publicKey options>} (the inner part of go-webauthn's CredentialCreation/Assertion).
function creationOptions(name: string) {
  return {
    rp: { name: 'Family Hub', id: window.location.hostname },
    user: { id: randomB64(16), name: name || 'person', displayName: name || 'person' },
    challenge: randomB64(32),
    pubKeyCredParams: [
      { type: 'public-key', alg: -7 },
      { type: 'public-key', alg: -257 },
    ],
    timeout: 60000,
    authenticatorSelection: { residentKey: 'required', requireResidentKey: true, userVerification: 'required' },
    attestation: 'none',
  }
}

function requestOptions() {
  return { challenge: randomB64(32), rpId: window.location.hostname, timeout: 60000, userVerification: 'required', allowCredentials: [] }
}

// ---------------------------------------------------------------- jobs

const STEPS: Record<string, string[]> = {
  deploy: ['fetch', 'build', 'sandbox', 'swap'],
  rollback: ['rollback', 'start'],
  start: ['start'],
  stop: ['stop'],
  remove: ['stop', 'remove'],
  wipe: ['wipe'],
  clean: ['clean'],
}

function startJob(module: string, kind: string, effect: MJob['effect'], failAt?: string): Job {
  const job: MJob = { id: `job_${rand(8)}`, module, kind, steps: STEPS[kind] ?? [kind], started: Date.now(), effect, fail: failAt }
  db.jobs.push(job)
  return jobOut(job)
}

const STEP_MS = 1100

function jobOut(j: MJob): Job {
  const per = ms(STEP_MS)
  const elapsed = Date.now() - j.started
  const failIndex = j.fail ? j.steps.indexOf(j.fail) : -1
  const current = Math.floor(elapsed / per)
  const finished = failIndex >= 0 ? current > failIndex : current >= j.steps.length
  const failed = finished && failIndex >= 0
  if (finished && !failed && !j.applied) apply(j)
  // The deployer's step words: queued, running, succeeded, failed; after a failure the rest stay queued.
  const steps: JobStep[] = j.steps.map((name, i) => {
    let state = 'queued'
    if (i < current) state = 'succeeded'
    if (i === current) state = 'running'
    if (failed && i === failIndex) state = 'failed'
    if (failed && i > failIndex) state = 'queued'
    if (finished && !failed) state = 'succeeded'
    return { name, state, ...(state === 'failed' ? { detail: 'tools/list does not match the manifest' } : {}) }
  })
  const lines = [`#1 [internal] load build definition from Dockerfile`, `#2 [internal] load metadata for gcr.io/distroless/static:nonroot`]
  if (current >= 2 || finished) lines.push('#9 exporting to image', `#9 naming to fh-mod-${j.module}:${commitOf(j.module).slice(0, 12)} done`)
  if (failed) lines.push('conformance: tools/list: "status" is in the manifest but not served', 'sandbox: the module failed its checks; the old version keeps running')
  return {
    id: j.id,
    module: j.module,
    kind: j.kind,
    state: finished ? (failed ? 'failed' : 'succeeded') : elapsed < 300 ? 'queued' : 'running',
    steps,
    log_tail: j.kind === 'deploy' ? lines.join('\n') : '',
    started_at: new Date(j.started).toISOString(),
    ...(finished ? { finished_at: new Date(j.started + per * (failed ? failIndex + 1 : j.steps.length)).toISOString() } : {}),
  }
}

function apply(j: MJob) {
  j.applied = true
  const m = db.modules.find((x) => x.id === j.module)
  const e = j.effect
  if (e.type === 'deploy') {
    if (m) {
      m.prev_commit = m.commit
      m.prev_tag = m.tag
      m.commit = e.commit
      m.tag = e.tag
      m.repo = e.repo
      m.path = e.path
      m.manifest = e.manifest
      m.state = 'running'
      m.deployed_at = nowIso()
    } else {
      db.modules.push({ id: j.module, repo: e.repo, path: e.path, commit: e.commit, tag: e.tag, state: 'running', deployed_at: nowIso(), visibility: { all: false, accounts: [] }, manifest: e.manifest })
    }
    audit('module.deploy', { target: j.module })
  } else if (e.type === 'state' && m) {
    m.state = e.to
    audit(e.to === 'running' ? 'module.start' : 'module.stop', { target: j.module })
  } else if (e.type === 'rollback' && m) {
    if (m.prev_commit) {
      const { commit, tag } = m
      m.commit = m.prev_commit
      m.tag = m.prev_tag
      m.prev_commit = commit
      m.prev_tag = tag
    }
    m.state = 'running'
    m.deployed_at = nowIso()
    audit('module.rollback', { target: j.module })
  } else if (e.type === 'remove') {
    db.modules = db.modules.filter((x) => x.id !== j.module)
    db.grants = db.grants.filter((g) => g.module !== j.module)
    if (e.wipe) {
      db.switches = db.switches.filter((s) => s.module !== j.module)
      pullFromBundles(j.module)
    }
    audit('module.remove', { target: j.module })
  } else if (e.type === 'wipe') {
    // The kept data is erased: the families lose their switch rows and are free to delete themselves.
    db.switches = db.switches.filter((s) => s.module !== j.module)
    pullFromBundles(j.module)
    audit('module.remove.done', { target: j.module })
  } else if (e.type === 'clean') {
    // Everything reclaimable goes; the hub log gets the bytes freed (sizes only).
    const freed = cleanFreed()
    db.resources = { cleaned: { at: Date.now(), freed } }
    audit('resources.clean', { detail: { freed: String(freed) } })
  }
  save()
}

function adminModule(m: MockState['modules'][number]): AdminModule {
  return {
    id: m.id,
    name: m.manifest.name,
    version: m.manifest.version,
    repo: m.repo,
    path: m.path,
    commit: m.commit,
    ...(m.tag ? { tag: m.tag } : {}),
    state: m.state,
    deployed_at: m.deployed_at,
    visibility: m.visibility,
    enabled_in: db.switches.filter((s) => s.module === m.id && s.enabled).length,
    secrets: m.manifest.secrets ?? [],
    // The mock's one module with workers: the generic scenarios' browser, as the workers handlers below answer.
    workers: m.id === 'browser' && !!db.generic,
  }
}

/** RELEASE_TAG is a release tag vX.Y.Z; VERSION is X.Y.Z. Both strict, as the deployer reads them. */
const RELEASE_TAG = /^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/
const VERSION = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/

/**
 * An entry is `host/owner/name[@ref,ref]`: the repo part is compared without refs, and no `@` means the default branch
 * only. A release tag needs no entry of its own: the deployer checks that an allowed ref reaches its commit.
 */
function matchAllow(entry: string, repo: string, ref: string) {
  const [pattern, refs] = entry.split('@', 2)
  const r = repo.toLowerCase()
  const p = pattern.toLowerCase()
  const repoOk = p.endsWith('/*') ? r.startsWith(p.slice(0, -1)) : p === r
  return repoOk && (RELEASE_TAG.test(ref) || (refs ? refs.split(',') : ['main']).includes(ref))
}

/** above reports whether version a is higher than version b; both are X.Y.Z. */
function above(a: string, b: string) {
  const x = a.split('.').map(Number)
  const y = b.split('.').map(Number)
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] > y[i]
  return false
}

/**
 * release is the deployer's release check of a module: the highest tag of RELEASES against what runs, or the
 * head of main for a repo without releases. In the "trouble" scenario the deployer cannot read GitHub.
 */
function release(m: MockState['modules'][number]): ModuleRelease {
  const installed: ReleaseRef = { commit: m.commit, ...(m.tag ? { tag: m.tag } : {}), version: m.manifest.version }
  const base = { module: m.id, installed, checked_at: nowIso() }
  if (db.scenario === 'trouble') return { ...base, state: 'unknown', update: false, message: 'git clone: unable to access https://github.com/' }
  const tags = RELEASES[m.repo] ?? []
  installed.tag ??= tags.find((r) => r.commit === m.commit)?.tag
  if (tags.length === 0) {
    const head = commitOf(`${m.repo}@main`)
    return { ...base, state: 'no_releases', update: head !== m.commit, latest: { commit: head, branch: 'main' } }
  }
  const latest = tags[0]
  const version = latest.tag.slice(1)
  const update = latest.commit !== m.commit && (!VERSION.test(m.manifest.version) || above(version, m.manifest.version))
  return {
    ...base,
    state: update ? 'update' : 'latest',
    update,
    latest: { commit: latest.commit, tag: latest.tag, version, url: `https://${m.repo}/releases/tag/${latest.tag}` },
  }
}

/** Modules with switch rows but no registry entry: not installed, the families' data is kept. */
function keptModules() {
  const ids = new Set(db.switches.map((s) => s.module).filter((id) => !db.modules.some((m) => m.id === id)))
  return [...ids].sort().map((id) => ({ id, kept_in: new Set(db.switches.filter((s) => s.module === id).map((s) => s.account)).size }))
}

/** ROOT_ONLY is the hub's refusal of a module path: a module is always its repo's root. */
const ROOT_ONLY = "invalid: path must be empty: a module's hub-module.yaml and Dockerfile are at its repo's root"

function plan(repo: string, ref: string): PlanResponse {
  const allowed = db.allowlist.some((e) => matchAllow(e, repo, ref))
  if (!allowed) {
    return {
      allowed: false,
      commit: '',
      manifest: { contract: 0, id: '', name: '', description: '', version: '', http: { port: 0, health: '', mcp: '' }, tools: null, storage: { volume: false } },
      problems: [{ code: 'allowlist', message: `${repo} is not in the allowlist`, fatal: true }],
    }
  }
  const manifest = KNOWN[repo] ?? genericManifest(repo)
  const problems: PlanResponse['problems'] = []
  if (!KNOWN[repo]) problems.push({ code: 'egress.host', message: 'egress api.example.com: the module reaches the internet', fatal: false })
  if (ref === 'broken') problems.push({ code: 'manifest.tools', message: 'tools: at least one tool is required', fatal: true })
  if (RELEASE_TAG.test(ref)) {
    // A release is the manifest of its version at the tag's commit.
    const rel = (RELEASES[repo] ?? []).find((r) => r.tag === ref)
    if (!rel) return { allowed: true, commit: '', manifest, problems: [{ code: 'source.ref', message: `ref not found: ${repo} has no tag ${ref}`, fatal: true }] }
    return { allowed: true, commit: rel.commit, tag: ref, manifest: { ...manifest, version: ref.slice(1) }, problems }
  }
  return { allowed: true, commit: commitOf(`${repo}@${ref}`), manifest, problems }
}

// ---------------------------------------------------------------- revisions (SPEC-API: ETag, 304, batch pages)

/**
 * revsMode is how this mock hub serves revisions, batch pages and the page in answers, from `?revs=` (kept for the tab):
 * `1` (default) all of it, `0` none (an older hub), `limited` the batch answers 429, `nopage` actions and forms attach
 * no page (the failed-read fallback).
 */
function revsMode() {
  return sessionStorage.getItem('fh.mock.revs') ?? '1'
}
const revsOn = () => revsMode() !== '0'

/** mockRev is a fake's rev: the first 22 characters of the base64url SHA-256 of the body (SPEC-API §5). */
async function mockRev(text: string) {
  const d = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)))
  return btoa(String.fromCharCode(...d)).replace(/\+/g, '-').replace(/\//g, '_').slice(0, 22)
}

/** revised answers a document with its ETag, or 304 when If-None-Match names it (a weak one too). */
async function revised(request: Request, body: object) {
  if (!revsOn()) return HttpResponse.json(body as Record<string, unknown>)
  const text = JSON.stringify(body)
  const rev = await mockRev(text)
  const named = (request.headers.get('If-None-Match') ?? '').split(',').map((x) => x.trim().replace(/^W\//, ''))
  const headers = { ETag: `"${rev}"`, 'Cache-Control': 'no-store' }
  if (named.includes(`"${rev}"`)) return new HttpResponse(null, { status: 304, headers })
  return new HttpResponse(text, { headers: { ...headers, 'Content-Type': 'application/json' } })
}

/** chorePage is a row's page of the mock modules: the page, null when the row is gone, undefined without pages. */
function chorePage(id: string, lang: string, row: string): TabPage | null | undefined {
  if (id === 'browser' && db.generic) return genericPage(lang, row) ?? null
  if (id !== 'chores' || !db.chores?.pages) return undefined
  return pagesPage(db.chores.pages, lang, row) ?? null
}

/** withPage adds what `page=1` asks for to an action's or a form's answer: the row's page after it, or page_gone. */
async function withPage(request: Request, id: string, lang: string, row: string, result: object | undefined) {
  const out: Record<string, unknown> = { ...(result ?? {}) }
  if (!revsOn()) return out
  if (out.document) out.document_rev = await mockRev(JSON.stringify(out.document))
  if (new URL(request.url).searchParams.get('page') !== '1' || row === '' || revsMode() === 'nopage') return out
  const page = chorePage(id, lang, row)
  if (page === undefined) return out
  if (page === null) out.page_gone = true
  else {
    out.page = page
    out.page_rev = await mockRev(JSON.stringify(page))
  }
  return out
}

// ---------------------------------------------------------------- handlers

export const handlers = [
  // `?uneven=1`: every endpoint takes its own time (uneven.ts), then its handler below answers at once.
  http.all('*', async ({ request }) => {
    const { pathname } = new URL(request.url)
    if (hangs(request.method, pathname)) await delay('infinite')
    if (uneven()) await delay(unevenDelay(request.method, pathname))
  }),
  // ------------------------------------------------ discovery (the part the module tabs read)
  // A hub of this build serves the screen viewer of live sessions; "tabs-old-hub" predates it.
  http.get('/.well-known/family-hub', () =>
    HttpResponse.json({
      tab_pages: !!db.chores?.pages || !!db.generic,
      form_fields: db.chores?.pages ? ['textarea', 'emoji', 'choice', 'people'] : [],
      live: db.scenario !== 'tabs-old-hub',
      // Revisions, batch pages and the page in answers (SPEC-API): "tabs-old-hub" and `?revs=0` predate them.
      ...(db.scenario !== 'tabs-old-hub' && revsOn() && { tab_etag: true, tab_pages_batch: true, tab_action_page: true }),
    }),
  ),

  // ------------------------------------------------ auth
  http.get('/api/me', async () => {
    await delay(ms(150))
    const v = viewer()
    if (!v) return fail(401, 'no_session', 'no session')
    return HttpResponse.json(me(v))
  }),

  // "Delete my account" (people.Options.SelfDelete): the refusals come before the step-up, the name confirms, and the
  // person goes with everything of theirs, as in a removal; the family stays.
  http.delete('/api/me', async ({ request }) => {
    await delay(ms(400))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const state = selfDeleteOf(v)
    if (state === 'last_owner') return fail(409, 'last_owner', 'you are the last owner of the account: delete the account instead')
    if (state === 'superadmin') return fail(409, 'superadmin', 'the superadmin cannot delete their own account here: the operator manages it on the server')
    const s = guard(request, { stepUp: true })
    if (s) return s
    const { confirm } = await body<{ confirm?: unknown }>(request)
    if (confirm !== v.name) return fail(400, 'invalid', 'confirm must equal your name')
    db.people = db.people.filter((x) => x !== v)
    db.grants = db.grants.filter((x) => x.person !== v.id)
    db.passkeys = db.passkeys.filter((x) => x.person !== v.id)
    db.sessions = (db.sessions ?? []).filter((x) => x.person !== v.id)
    db.invites = db.invites.filter((x) => x.person !== v.id)
    db.personal = (db.personal ?? []).filter((x) => x.person !== v.id)
    dropBundles((c) => c.person !== v.id)
    for (const sw of db.switches) {
      if (sw.access?.mode === 'selected') sw.access = { mode: 'selected', people: (sw.access.people ?? []).filter((id) => id !== v.id) }
    }
    // The pins and the devices of the mock are the viewer's.
    if (db.pins) db.pins = {}
    if (db.notify) db.notify = { ...db.notify, devices: [], switches: {} }
    audit('account.member.leave', { account: v.account, target: v.name, detail: { role: v.role } })
    db.session = null
    db.stepUpUntil = 0
    save()
    return noContent()
  }),

  http.post('/api/auth/token', async ({ request }) => {
    await delay(ms(400))
    const g = guard(request, { session: false })
    if (g) return g
    const { token } = await body<{ token?: string }>(request)
    const inv = db.invites.find((i) => i.token === token && pending(i))
    if (!inv) return fail(404, 'not_found', 'invalid or expired token')
    // A device or recovery link is a person's: the name is theirs, today's, and a recovery link says who made it.
    const owner = inv.person ? db.people.find((p) => p.id === inv.person) : undefined
    if (inv.person && !owner) return fail(404, 'not_found', 'invalid or expired token')
    const issuer = inv.kind === 'recovery' ? db.people.find((p) => p.id === inv.issued_by) : undefined
    const accountId = inv.account ?? owner?.account
    const accountName = accountId ? db.accounts.find((a) => a.id === accountId)?.name : undefined
    return HttpResponse.json({
      kind: inv.kind,
      name: owner?.name ?? inv.name,
      ...(accountName ? { account_name: accountName } : {}),
      ...(issuer ? { issued_by: issuer.name } : {}),
    })
  }),

  http.post('/api/auth/register/begin', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request, { session: false })
    if (g) return g
    const b = await body<{ token?: string; name?: string; account_name?: string }>(request)
    const inv = db.invites.find((i) => i.token === b.token && pending(i))
    if (!inv) return fail(404, 'not_found', 'invalid or expired token')
    // A device or recovery link belongs to a person who exists: the token alone, no name.
    const owner = inv.person ? db.people.find((p) => p.id === inv.person) : undefined
    if (inv.person && !owner) return fail(404, 'not_found', 'invalid or expired token')
    if (!owner && !b.name?.trim()) return fail(400, 'invalid', 'name is required')
    if (!owner && inv.kind !== 'member' && !b.account_name?.trim()) return fail(400, 'invalid', 'account_name is required')
    const name = owner?.name ?? (b.name ?? '').trim()
    db.pending = { token: inv.token, name, account_name: b.account_name?.trim() }
    save()
    return HttpResponse.json({ options: creationOptions(name) })
  }),

  http.post('/api/auth/register/finish', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { session: false })
    if (g) return g
    const p = db.pending
    const inv = p && db.invites.find((i) => i.token === p.token && !i.used)
    if (!p || !inv) return fail(404, 'not_found', 'invalid or expired token')
    const owner = inv.person ? db.people.find((x) => x.id === inv.person) : undefined
    if (owner) {
      // A device link adds a passkey of this device to the person. A recovery link replaces them all: the old passkeys,
      // sessions and pending device links go, and the person sees the notice once.
      const device = inv.kind === 'device'
      if (!device) {
        db.passkeys = db.passkeys.filter((k) => k.person !== owner.id)
        db.sessions = (db.sessions ?? []).filter((s) => s.person !== owner.id)
        db.invites = db.invites.filter((i) => !(i.kind === 'device' && i.person === owner.id))
        const by = db.people.find((x) => x.id === inv.issued_by)
        owner.notice = { at: nowIso(), by: { id: by?.id ?? '', name: by?.name ?? '' } }
      }
      db.passkeys.push({ id: `pk_${rand()}`, person: owner.id, name: /iPhone|iPad/.test(navigator.userAgent) ? 'iPhone' : 'Mac', created_at: nowIso(), last_used_at: nowIso() })
      inv.used = true
      db.pending = undefined
      db.session = owner.id
      db.stepUpUntil = Date.now() + STEP_UP_MS
      audit(device ? 'auth.device' : 'auth.recover', { account: owner.account })
      save()
      const m = me(owner)
      return HttpResponse.json({ person: m.person, account: m.account })
    }
    let accountId = inv.account
    if (inv.kind === 'setup') {
      accountId = `acc_${rand()}`
      db.accounts.push({ id: accountId, name: p.account_name ?? '', created_at: nowIso() })
    } else if (inv.kind === 'owner' && p.account_name) {
      const a = db.accounts.find((x) => x.id === accountId)
      if (a) a.name = p.account_name
    }
    const person: MPerson = {
      id: `per_${rand()}`,
      account: accountId ?? '',
      name: p.name,
      role: inv.kind === 'member' ? 'member' : 'owner',
      superadmin: inv.kind === 'setup',
      joined_at: nowIso(),
    }
    db.people.push(person)
    db.passkeys.push({ id: `pk_${rand()}`, person: person.id, name: /iPhone|iPad/.test(navigator.userAgent) ? 'iPhone' : 'Mac', created_at: nowIso(), last_used_at: nowIso() })
    inv.used = true
    db.pending = undefined
    db.session = person.id
    // A fresh registration counts as step-up for 5 minutes (internal/auth newSession), like a sign-in.
    db.stepUpUntil = Date.now() + STEP_UP_MS
    audit(inv.kind === 'member' ? 'auth.join' : 'auth.register', { account: accountId })
    save()
    const m = me(person)
    return HttpResponse.json({ person: m.person, account: m.account })
  }),

  http.post('/api/auth/login/begin', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { session: false })
    if (g) return g
    return HttpResponse.json({ options: requestOptions() })
  }),

  http.post('/api/auth/login/finish', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { session: false })
    if (g) return g
    // The mock does not verify signatures: any assertion signs in the first person with a passkey.
    const owner = db.people.find((p) => db.passkeys.some((k) => k.person === p.id))
    if (!owner) return fail(400, 'invalid', 'unknown passkey')
    db.session = owner.id
    // Signing in counts as step-up for 5 minutes: a connector added right after it is still one click.
    db.stepUpUntil = Date.now() + STEP_UP_MS
    audit('auth.login', { account: owner.account })
    save()
    const m = me(owner)
    return HttpResponse.json({ person: m.person, account: m.account })
  }),

  http.post('/api/auth/stepup/begin', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request)
    if (g) return g
    return HttpResponse.json({ options: requestOptions() })
  }),

  http.post('/api/auth/stepup/finish', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    db.stepUpUntil = Date.now() + STEP_UP_MS
    audit('auth.stepup', { account: viewer()?.account })
    save()
    return HttpResponse.json({ step_up_until: new Date(db.stepUpUntil).toISOString() })
  }),

  http.post('/api/auth/logout', async ({ request }) => {
    await delay(ms(120))
    const g = guard(request, { session: false })
    if (g) return g
    db.session = null
    db.stepUpUntil = 0
    save()
    return noContent()
  }),

  http.get('/api/me/passkeys', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const list: Passkey[] = db.passkeys
      .filter((k) => k.person === db.session)
      .map((k) => ({ id: k.id, name: k.name, created_at: k.created_at, last_used_at: k.last_used_at ?? null, ...(k.app ? { app: k.app } : {}) }))
    return HttpResponse.json(list)
  }),

  http.post('/api/me/passkeys/begin', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request, { stepUp: true })
    if (g) return g
    return HttpResponse.json({ options: creationOptions(viewer()?.name ?? '') })
  }),

  http.post('/api/me/passkeys/finish', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    const n = db.passkeys.filter((k) => k.person === db.session).length + 1
    const pk = { id: `pk_${rand()}`, person: db.session ?? '', name: `Passkey ${n}`, created_at: nowIso() }
    db.passkeys.push(pk)
    audit('auth.passkey.add', { account: viewer()?.account })
    save()
    return HttpResponse.json({ id: pk.id, name: pk.name, created_at: pk.created_at, last_used_at: null }, { status: 201 })
  }),

  http.patch('/api/me/passkeys/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const pk = db.passkeys.find((k) => k.id === params.id && k.person === db.session)
    if (!pk) return fail(404, 'not_found', 'no such passkey')
    const { name } = await body<{ name?: string }>(request)
    if (!name?.trim()) return fail(400, 'invalid', 'name is required')
    pk.name = name.trim()
    save()
    return HttpResponse.json({ id: pk.id, name: pk.name, created_at: pk.created_at, last_used_at: pk.last_used_at ?? null })
  }),

  http.delete('/api/me/passkeys/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { stepUp: true })
    if (g) return g
    const mine = db.passkeys.filter((k) => k.person === db.session)
    if (!mine.some((k) => k.id === params.id)) return fail(404, 'not_found', 'no such passkey')
    if (mine.length <= 1) return fail(409, 'conflict', 'the last passkey cannot be deleted')
    db.passkeys = db.passkeys.filter((k) => k.id !== params.id)
    // The person's other sessions end with it; this browser gets a fresh cookie (the mock has one session).
    audit('auth.passkey.delete', { account: viewer()?.account })
    save()
    return noContent()
  }),

  // "Sign out other devices": ends every other session of the person.
  http.post('/api/me/sessions/revoke', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request, { stepUp: true })
    if (g) return g
    db.sessions = (db.sessions ?? []).filter((s) => s.person !== db.session)
    audit('auth.sessions.revoke', { account: viewer()?.account })
    save()
    return noContent()
  }),

  // "Where you're signed in": this browser (made up from the mock's one session) first, then the person's others.
  http.get('/api/me/sessions', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request)
    if (g) return g
    const expires = (from: string) => new Date(Date.parse(from) + 7 * 24 * 3_600_000).toISOString()
    const others = (db.sessions ?? []).filter((s) => s.person === db.session)
    const signedIn = new Date(Date.now() - 10 * 60_000).toISOString()
    const list: Session[] = [
      { id: THIS_SESSION, kind: 'browser', label: 'Chrome on Mac', client: 'Chrome', platform: 'Mac', created_at: signedIn, last_seen_at: nowIso(), expires_at: expires(signedIn), current: true },
      ...others
        .sort((a, b) => b.last_seen_at.localeCompare(a.last_seen_at))
        .map(({ person: _, ...s }) => ({ ...s, label: `${s.client ?? (s.kind === 'app' ? 'App' : 'Browser')} on ${s.platform}`, expires_at: expires(s.created_at), current: false })),
    ]
    return HttpResponse.json(list)
  }),

  // "Sign out" on one session: this one signs out; another one needs a step-up.
  http.delete('/api/me/sessions/:id', async ({ request, params }) => {
    await delay(ms(200))
    if (params.id === THIS_SESSION) {
      const g = guard(request)
      if (g) return g
      db.session = null
      save()
      return noContent()
    }
    const g = guard(request, { stepUp: true })
    if (g) return g
    const mine = (db.sessions ?? []).find((s) => s.id === params.id && s.person === db.session)
    if (!mine) return fail(404, 'not_found', 'no such session')
    db.sessions = db.sessions.filter((s) => s !== mine)
    audit('auth.session.revoke', { account: viewer()?.account, detail: { session: mine.id } })
    save()
    return noContent()
  }),

  // "Connect a device" (auth.Options.DeviceLinks): the person's pending links, one-time links of at most 24 hours.
  http.get('/api/me/device-links', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request)
    if (g) return g
    const list: DeviceLink[] = db.invites
      .filter((i) => i.kind === 'device' && i.person === db.session && pending(i))
      .map((i) => ({ id: i.id, created_at: i.created_at ?? nowIso(), expires_at: i.expires_at }))
    return HttpResponse.json(list)
  }),

  http.post('/api/me/device-links', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    if (db.invites.filter((i) => i.kind === 'device' && i.person === v.id && pending(i)).length >= 5) {
      return fail(409, 'conflict', 'five device links are pending already')
    }
    const token = rand(24)
    const inv: MInvite = { id: `inv_${rand()}`, token, kind: 'device', person: v.id, name: v.name, created_at: nowIso(), expires_at: new Date(Date.now() + 24 * 3_600_000).toISOString() }
    db.invites.push(inv)
    audit('auth.device-link.create', { account: v.account })
    save()
    const made: CreatedDeviceLink = { id: inv.id, url: `${window.location.origin}/join#t=${token}`, expires_at: inv.expires_at }
    return HttpResponse.json(made, { status: 201 })
  }),

  http.delete('/api/me/device-links/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const inv = db.invites.find((i) => i.id === params.id && i.kind === 'device' && i.person === db.session && pending(i))
    if (!inv) return fail(404, 'not_found', 'no such device link')
    db.invites = db.invites.filter((i) => i !== inv)
    audit('auth.device-link.revoke', { account: viewer()?.account })
    save()
    return noContent()
  }),

  // "Connect the app" (auth.Options.AppConnect): the person approves a native app's challenge and gets a one-time
  // code; the app exchanges it, with its verifier, for a device link token. A grant lives 5 minutes and is used once,
  // at most 5 are live per person.
  http.post('/api/me/app-connect', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    const { challenge } = await body<{ challenge?: string }>(request)
    if (typeof challenge !== 'string' || !B64URL_43.test(challenge)) return fail(400, 'invalid', 'the challenge is 43 base64url characters')
    const now = Date.now()
    if (appGrants.filter((a) => a.person === v.id && a.expires > now).length >= 5) return fail(409, 'conflict', 'finish or wait out the other connection')
    const code = randomB64(32)
    const grant = { id: `gr_${rand()}`, hash: await sha256b64(code), challenge, person: v.id, expires: now + 5 * 60_000 }
    appGrants.push(grant)
    audit('auth.app-connect.approve', { account: v.account, target: v.id, detail: { grant: grant.id } })
    save()
    return HttpResponse.json({ code, expires_at: new Date(grant.expires).toISOString() }, { status: 201 })
  }),

  http.post('/api/auth/app-connect/token', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request, { session: false })
    if (g) return g
    const { code, verifier } = await body<{ code?: string; verifier?: string }>(request)
    // Every refusal is the same 404, a malformed value included; a wrong verifier does not use the grant up.
    const refused = () => fail(404, 'not_found', 'no such code')
    if (typeof code !== 'string' || typeof verifier !== 'string' || !B64URL_43.test(code) || !B64URL_43.test(verifier)) return refused()
    const hash = await sha256b64(code)
    const grant = appGrants.find((a) => a.hash === hash && a.expires > Date.now())
    if (!grant || grant.challenge !== (await sha256b64(verifier))) return refused()
    appGrants.splice(appGrants.indexOf(grant), 1)
    return HttpResponse.json({ token: randomB64(32), expires_at: new Date(Date.now() + 5 * 60_000).toISOString() })
  }),

  // The notice "Access restored" is acknowledged.
  http.delete('/api/me/recovery-notice', async ({ request }) => {
    await delay(ms(100))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    v.notice = undefined
    save()
    return noContent()
  }),

  // ------------------------------------------------ consent
  http.get('/api/oauth/txn/:txn', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const t = db.txns.find((x) => x.id === params.txn && !x.used)
    if (t?.module === BUNDLE_ID) return bundleTxn(v, t)
    const m = t && db.modules.find((x) => x.id === t.module)
    if (!t || !m) return fail(404, 'not_found', 'no such transaction')
    if (t.foreign) return fail(403, 'other_browser', FOREIGN_TXN)
    if (!enabledFor(v.account, m.id)) return fail(403, 'forbidden', 'the module is not on for your account')
    const a = db.accounts.find((x) => x.id === v.account)
    const out: ConsentTxn = {
      assistant: t.assistant,
      client_name: t.client_name,
      redirect_host: new URL(t.redirect_uri).host,
      resource: {
        id: m.id,
        name: m.manifest.name,
        description: m.manifest.description,
        tools: (m.manifest.tools ?? []).map((x) => ({ name: x.name, title: x.title, access: x.access })),
      },
      account: { id: v.account, name: a?.name ?? '' },
      already_granted: !!grantOf(v, t),
      started_from: t.started_from,
      client_kind: t.client_kind,
    }
    return HttpResponse.json(out)
  }),

  http.post('/api/oauth/txn/:txn/:answer', async ({ request, params }) => {
    await delay(ms(400))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const t = db.txns.find((x) => x.id === params.txn && !x.used)
    if (!t || (params.answer !== 'approve' && params.answer !== 'deny')) return fail(404, 'not_found', 'no such transaction')
    if (t.foreign) return fail(403, 'other_browser', FOREIGN_TXN)
    if (t.module === BUNDLE_ID ? !db.bundles : !enabledFor(v.account, t.module)) return fail(403, 'forbidden', 'the module is not on for your account')
    const approve = params.answer === 'approve'
    // FH_CONSENT_STEPUP=stepup: a NEW grant needs a fresh passkey; reusing the person's grant of this client does not.
    if (approve && !grantOf(v, t) && db.stepUpUntil < Date.now()) return fail(403, 'step_up_required', 'approving a new connection needs a fresh passkey')
    t.used = true
    const iss = encodeURIComponent(window.location.origin)
    let url: string
    if (approve) {
      if (!grantOf(v, t)) {
        db.grants.push({ grant_id: `grt_${rand()}`, account: v.account, person: v.id, module: t.module, assistant: t.assistant, client_name: t.client_name, created_at: nowIso() })
        audit('oauth.grant.create', { account: v.account, target: t.module, detail: { assistant: t.assistant } })
      }
      url = `${t.redirect_uri}?code=c_${rand(16)}&state=${t.state}&iss=${iss}`
    } else {
      url = `${t.redirect_uri}?error=access_denied&state=${t.state}&iss=${iss}`
    }
    save()
    return HttpResponse.json({ redirect_url: url })
  }),

  // ------------------------------------------------ account
  http.get('/api/account', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    return HttpResponse.json(account((viewer() as MPerson).account))
  }),

  // The bundle card (internal/admin/bundle.go): the person's own ticks. A hub without it answers 404 and the page draws no card.
  http.get('/api/account/bundle', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    if (!db.bundles) return fail(404, 'not_found', 'not found')
    return HttpResponse.json(bundleCard(viewer() as MPerson), { headers: { 'Cache-Control': 'no-store' } })
  }),

  // Saving the ticks: any signed-in person, their own. Taking a service out needs nothing; putting one in needs a fresh
  // passkey, as a new consent does. An id that is not on the person's card is a 400 and nothing is saved.
  http.put('/api/account/bundle', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    if (!db.bundles) return fail(404, 'not_found', 'not found')
    const v = viewer() as MPerson
    const b = await body<{ modules?: unknown }>(request)
    if (!Array.isArray(b.modules) || b.modules.length > 100 || b.modules.some((x) => typeof x !== 'string' || !/^[a-z][a-z0-9-]{1,30}$/.test(x))) {
      return fail(400, 'invalid', 'modules must be a list of module ids')
    }
    const want = [...new Set(b.modules as string[])].sort()
    const shown = bundleShown(v)
    const unknown = want.find((id) => !shown.some((m) => m.id === id))
    if (unknown) return fail(400, 'invalid', `${unknown} is not one of your services`)
    const before = bundleCard(v).modules.filter((m) => m.selected).map((m) => m.id)
    const added = want.filter((id) => !before.includes(id))
    const removed = before.filter((id) => !want.includes(id))
    if (added.length > 0 && db.stepUpUntil < Date.now()) return fail(403, 'step_up_required', 'confirm with your passkey first')
    // Ticks of services that are not on the card now (stopped for an update, left out for the person) are kept as they were.
    const old = bundleChoiceOf(v)
    const shownIds = shown.map((m) => m.id)
    const kept = (old?.modules ?? []).filter((id) => !shownIds.includes(id))
    const choice: MBundleChoice = { account: v.account, person: v.id, modules: [...want, ...kept].sort(), seen: [...shownIds, ...kept].sort() }
    db.bundles = [...db.bundles.filter((c) => c !== old), choice]
    if (added.length > 0 || removed.length > 0) {
      audit('bundle.update', { account: v.account, target: v.id, detail: { ...(added.length ? { added: added.join(',') } : {}), ...(removed.length ? { removed: removed.join(',') } : {}) } })
    }
    save()
    return HttpResponse.json(bundleCard(v))
  }),

  // ------------------------------------------------ a module's workers for the superadmin (internal/workers/admin.go)
  http.get('/api/admin/modules/:id/workers', async ({ request, params }) => {
    await delay(ms(150))
    const g = guard(request, { superadmin: true })
    if (g) return g
    if (params.id !== 'browser' || !db.generic) return fail(404, 'not_found', 'the module declares no workers')
    return HttpResponse.json(workersView(db.generic))
  }),
  http.put('/api/admin/modules/:id/workers', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    if (params.id !== 'browser' || !db.generic) return fail(404, 'not_found', 'the module declares no workers')
    const b = await body<{ limit?: number }>(request)
    const n = b.limit ?? 0
    if (!Number.isInteger(n) || n < 1 || n > db.generic.max) return fail(400, 'invalid', `the limit must be 1 to ${db.generic.max}`)
    db.generic.limit = n
    save()
    return HttpResponse.json(workersView(db.generic))
  }),
  http.post('/api/admin/modules/:id/workers/:wid/stop', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const w = params.id === 'browser' ? db.generic?.workers.find((x) => x.id === params.wid) : undefined
    if (!w) return fail(404, 'not_found', 'no such worker')
    w.state = 'stopping'
    save()
    return HttpResponse.json({ id: w.id, state: 'stopping' }, { status: 202 })
  }),

  // ------------------------------------------------ module tabs (CONTRACT.md "Tabs", internal/tabs)
  http.get('/api/account/modules/:id/tab', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    if (m.id === 'browser' && db.generic) return revised(request, genericDocument(db.generic, new URL(request.url).searchParams.get('lang') ?? 'en', new URL(request.url).origin))
    if (m.id === 'browser') return revised(request, liveDocument(new URL(request.url).searchParams.get('lang') ?? 'en'))
    if (m.id !== 'chores' || !db.chores) return revised(request, { version: 1, sections: [] })
    if (db.chores.fail) {
      db.chores.fail -= 1
      save()
      return fail(502, 'upstream', 'the module chores did not answer', { module: 'chores' })
    }
    return revised(request, choresDocument(db.chores, new URL(request.url).searchParams.get('lang') ?? 'en'))
  }),

  // A row's own page (docs/CONTRACT.md "Tabs"): 404 `gone` when the module no longer has the row.
  http.get('/api/account/modules/:id/tab/page', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    const q = new URL(request.url).searchParams
    const page = chorePage(m.id, q.get('lang') ?? 'en', q.get('row') ?? '')
    if (page === undefined) return fail(404, 'not_found', 'no such page')
    return page ? revised(request, page) : fail(404, 'gone', 'that is gone')
  }),

  // The pages of up to 20 rows in one read (SPEC-API §2): `row=<section>/<row>[/<rev>]`, answered in the request's order.
  http.get('/api/account/modules/:id/tab/pages', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    if (!revsOn()) return fail(404, 'not_found', 'no such route')
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    if (revsMode() === 'limited') return fail(429, 'rate_limited', 'slow down', {}, { 'Retry-After': '2' })
    const q = new URL(request.url).searchParams
    const rows = q.getAll('row')
    const seen = new Set<string>()
    const want: { section: string; row: string; rev?: string }[] = []
    for (const r of rows) {
      const [section, row, rev, ...rest] = r.split('/')
      if (!section || !row || rest.length > 0 || seen.has(`${section}/${row}`)) return fail(400, 'invalid', 'check the rows')
      seen.add(`${section}/${row}`)
      want.push({ section, row, rev })
    }
    if (want.length === 0 || want.length > 20) return fail(400, 'invalid', 'check the rows')
    const pages = []
    for (const w of want) {
      const page = chorePage(m.id, q.get('lang') ?? 'en', w.row)
      if (page === undefined) pages.push({ section: w.section, row: w.row, status: 'error', error: 'upstream' })
      else if (page === null) pages.push({ section: w.section, row: w.row, status: 'gone' })
      else {
        const rev = await mockRev(JSON.stringify(page))
        pages.push(rev === w.rev ? { section: w.section, row: w.row, status: 'same', rev } : { section: w.section, row: w.row, status: 'page', rev, page })
      }
    }
    return HttpResponse.json({ pages }, { headers: { 'Cache-Control': 'no-store' } })
  }),

  http.post('/api/account/modules/:id/tab/action', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    const b = await body<{ section?: string; row?: string; action?: string }>(request)
    const lang = new URL(request.url).searchParams.get('lang') ?? 'en'
    if (m.id === 'browser' && db.generic) return HttpResponse.json(await withPage(request, m.id, lang, b.row ?? '', genericAction(lang, b.action ?? '')))
    if (m.id === 'browser') {
      const res = liveAction(b.action ?? '')
      return res ? HttpResponse.json(res) : fail(422, 'action_refused', 'Update the app to use this.')
    }
    if (m.id !== 'chores' || !db.chores) return fail(404, 'not_found', 'no such module')
    const out = choresAction(db.chores, lang, b.section ?? '', b.row ?? '', b.action ?? '')
    save()
    return out.refused ? fail(422, 'action_refused', out.refused) : HttpResponse.json(await withPage(request, m.id, lang, b.row ?? '', out.result))
  }),

  // ------------------------------------------------ module forms (docs/CONTRACT.md "Forms", DESIGN.md §8.9)
  http.get('/api/account/modules/:id/forms/:form', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    const q = new URL(request.url).searchParams
    const def = m.id === 'chores' && db.chores && choresForm(db.chores, q.get('lang') ?? 'en', String(params.form), { section: q.get('section') ?? '', row: q.get('row') ?? '', action: q.get('action') ?? '' })
    if (!def) return fail(404, 'not_found', 'no such form')
    // The module's key goes with a form that has a field sealed to the module (never one sealed to the device).
    const key = def.fields?.some((f) => f.type === 'sealed' && f.seal !== 'device') ? await sealingKey() : undefined
    return HttpResponse.json({ ...def, ...(key && { key: { kid: key.kid, alg: 'RSA-OAEP-256', spki: key.spki } }) })
  }),

  http.post('/api/account/modules/:id/forms/:form', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.id && x.manifest.tab)
    if (!m) return fail(404, 'not_found', 'no such module')
    if (!switchOf(v.account, m.id).enabled) return fail(403, 'module_off', 'the module is switched off for the account')
    const b = await body<{ values?: Record<string, string>; section?: string; row?: string; action?: string }>(request)
    const lang = new URL(request.url).searchParams.get('lang') ?? 'en'
    const opener = { section: b.section ?? '', row: b.row ?? '', action: b.action ?? '' }
    const form = String(params.form)
    const def = m.id === 'chores' && db.chores && choresForm(db.chores, lang, form, opener)
    if (!def || !(db.chores?.forms || db.chores?.pages)) return fail(404, 'not_found', 'no such form')
    // The hub's own checks: the form's keys only, 4 KiB at most, and a sealed field takes "" or a sealed value, never a plaintext.
    const values = b.values ?? {}
    // The hub takes no value of a field sealed to the device from the web: its key never travels in `values`, and there is no bundle.
    if ((def.fields ?? []).some((f) => f.seal === 'device') || (b as { bundle?: string }).bundle) return fail(400, 'invalid', 'this hub does not take values sealed to the device from the web')
    const keys = (def.fields ?? []).map((f) => f.key)
    for (const [k, val] of Object.entries(values)) {
      const f = def.fields?.find((x) => x.key === k)
      if (!f || typeof val !== 'string' || val.length > 4096) return fail(400, 'invalid', 'check what you entered')
      if (f.type === 'sealed' && !sealedForm(val)) return fail(400, 'invalid', `the value of ${k} must be sealed in the browser`)
      if (f.type === 'datetime' && val !== '' && !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}([+-]\d{2}:\d{2}|Z)$/.test(val)) return fail(400, 'invalid', 'check what you entered')
    }
    if (!Object.keys(values).every((k) => keys.includes(k))) return fail(400, 'invalid', 'check what you entered')
    // The module replaces its key once when the title is "expire": a value sealed to the old key is key_expired.
    const sealedField = def.fields?.find((f) => f.type === 'sealed')
    // The newer field types: the hub's own checks (textarea length, one emoji, offered options, the order of people).
    const bad = pagesCheck(def, values)
    if (bad) return fail(400, 'invalid', bad)
    if (values.title?.trim() === 'expire' && db.chores.forms && !db.chores.forms.expired) {
      db.chores.forms.expired = true
      rotateKey()
      save()
    }
    let code = false
    for (const f of def.fields ?? []) {
      if (f.type !== 'sealed' || !values[f.key]) continue
      const opened = await openForm(values[f.key], { module: m.id, account: v.account, person: v.id, form, field: f.key })
      if ('error' in opened) {
        if (opened.error === 'refused') return fail(400, 'invalid', 'check what you entered')
        return fail(422, 'form_refused', 'The form expired. Send it again.', { field: sealedField?.key, code: 'key_expired' })
      }
      code = opened.plain.length > 0
    }
    const out = choresFormSend(db.chores, lang, form, opener, values, code)
    save()
    return out.refused
      ? fail(422, 'form_refused', out.refused.message, { ...(out.refused.field && { field: out.refused.field }), ...(out.refused.code && { code: out.refused.code }) })
      : HttpResponse.json(await withPage(request, m.id, lang, opener.row, out.result))
  }),

  // ------------------------------------------------ confirmations (docs/PUSH.md "Confirmations", session routes)
  http.get('/api/me/confirms', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    if (!db.confirms) return fail(404, 'not_found', 'not found')
    const now = Date.now()
    const mine = db.confirms.filter((c) => c.person === db.session && !c.decided && new Date(c.expires_at).getTime() > now)
    // Newest first; the hub's own fields only.
    const list = mine
      .sort((a, b) => b.created_at.localeCompare(a.created_at))
      .map(({ person: _person, decided: _decided, ...c }) => c)
    return HttpResponse.json({ confirms: list.length > 0 ? list : null })
  }),

  http.post('/api/me/confirms/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const c = db.confirms?.find((x) => x.id === params.id && x.person === db.session)
    if (!c) return fail(404, 'not_found', 'no such confirmation')
    const { decision } = await body<{ decision?: string }>(request)
    if (decision !== 'approved' && decision !== 'denied') return fail(400, 'invalid', 'check what you entered')
    // The hub's order: a phone-only one is refused first, then the step-up of an approval, then what became of it.
    if (decision === 'approved' && !c.web) return fail(403, 'device_required', 'approve this on your iPhone')
    if (decision === 'approved' && db.stepUpUntil < Date.now()) return fail(403, 'step_up_required', 'this needs a fresh passkey')
    if (c.decided) return fail(409, 'decided', 'already decided', { state: c.decided.decision })
    if (new Date(c.expires_at).getTime() <= Date.now()) return fail(410, 'expired', 'this confirmation has expired')
    c.decided = { decision, via: decision === 'approved' ? 'passkey' : 'session' }
    audit(`confirm.${decision}`, { target: c.id })
    save()
    return noContent()
  }),

  // ------------------------------------------------ the viewer's tab bar (docs/CONTRACT.md "Tabs", PLAN §9)
  http.get('/api/me/tabs', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    if (!db.pins) return fail(404, 'not_found', 'not found')
    const pins = db.pins
    const v = viewer() as MPerson
    return HttpResponse.json({
      modules: visibleTo(v.account)
        .filter((m) => m.manifest.tab && switchOf(v.account, m.id).enabled)
        .map((m) => ({ id: m.id, name: m.manifest.name, pinned: pins[m.id] === true })),
    })
  }),

  http.put('/api/me/tabs/:module', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.module && x.manifest.tab && switchOf(v.account, x.id).enabled)
    if (!m || !db.pins) return fail(404, 'not_found', 'no such module')
    const b = await body<{ pinned?: unknown }>(request)
    if (typeof b.pinned !== 'boolean') return fail(400, 'invalid', 'check what you entered')
    // A failure a test asks for (db.failPin): the switch must come back.
    if (db.failPin) {
      db.failPin -= 1
      save()
      return fail(500, 'internal', 'something went wrong')
    }
    db.pins[m.id] = b.pinned
    save()
    return noContent()
  }),

  // ------------------------------------------------ pushes and calls (docs/PUSH.md)
  http.get('/api/me/notify', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const n = db.notify
    return HttpResponse.json({
      push: n?.push ?? false,
      modules: visibleTo(v.account)
        .filter((m) => switchOf(v.account, m.id).enabled && (m.manifest.notify ?? []).length > 0)
        .map((m) => ({
          id: m.id,
          name: m.manifest.name,
          kinds: m.manifest.notify,
          alert: n?.switches[m.id]?.alert ?? true,
          call: n?.switches[m.id]?.call ?? true,
        })),
      devices: n?.devices ?? [],
    })
  }),

  http.put('/api/me/notify/:module', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = visibleTo(v.account).find((x) => x.id === params.module && (x.manifest.notify ?? []).length > 0)
    const b = await body<{ alert?: boolean; call?: boolean }>(request)
    const kinds = Object.keys(b)
    if (!m || !db.notify || kinds.length === 0 || kinds.some((k) => !(m.manifest.notify as string[]).includes(k) || typeof (b as Record<string, unknown>)[k] !== 'boolean')) {
      return fail(400, 'invalid', 'check what you entered')
    }
    db.notify.switches[m.id] = { ...db.notify.switches[m.id], ...b }
    save()
    return noContent()
  }),

  http.patch('/api/me/devices/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const d = db.notify?.devices.find((x) => x.id === params.id)
    if (!d) return fail(404, 'not_found', 'no such device')
    const b = await body<{ ring?: boolean }>(request)
    if (typeof b.ring !== 'boolean') return fail(400, 'invalid', 'check what you entered')
    d.ring = b.ring
    save()
    return HttpResponse.json({ device: d })
  }),

  http.delete('/api/me/devices/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    if (!db.notify?.devices.some((x) => x.id === params.id)) return fail(404, 'not_found', 'no such device')
    db.notify.devices = db.notify.devices.filter((x) => x.id !== params.id)
    save()
    return noContent()
  }),

  /** A test call or banner: 5 per person in 10 minutes, then 429. */
  http.post('/api/me/devices/:id/test', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request)
    if (g) return g
    const n = db.notify
    if (!n?.devices.some((x) => x.id === params.id)) return fail(404, 'not_found', 'no such device')
    const b = await body<{ kind?: string }>(request)
    if (b.kind !== 'call' && b.kind !== 'alert') return fail(400, 'invalid', 'check what you entered')
    n.tests = n.tests.filter((t) => Date.now() - t < 10 * 60_000)
    if (n.tests.length >= 5) return HttpResponse.json({ error: 'rate_limited', message: 'too many tests' }, { status: 429, headers: { 'Retry-After': '120' } })
    n.tests.push(Date.now())
    save()
    return HttpResponse.json({ id: `ntf_${rand(12)}` }, { status: 202 })
  }),

  http.post('/api/account/invites', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const { name } = await body<{ name?: string }>(request)
    if (!name?.trim()) return fail(400, 'invalid', 'name is required')
    const token = rand(24)
    const inv = { id: `inv_${rand()}`, token, kind: 'member' as const, account: (viewer() as MPerson).account, name: name.trim(), expires_at: new Date(Date.now() + 24 * 3_600_000).toISOString() }
    db.invites.push(inv)
    audit('account.invite.create', { account: inv.account, target: inv.name })
    save()
    return HttpResponse.json({ id: inv.id, url: `${window.location.origin}/join#t=${token}`, expires_at: inv.expires_at })
  }),

  http.delete('/api/account/invites/:id', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { owner: true })
    if (g) return g
    const v = viewer() as MPerson
    const inv = db.invites.find((i) => i.id === params.id && i.account === v.account)
    if (!inv) return fail(404, 'not_found', 'no such invite')
    db.invites = db.invites.filter((i) => i !== inv)
    audit('account.invite.revoke', { account: v.account, target: inv.name })
    save()
    return noContent()
  }),

  http.delete('/api/account/members/:id', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    if (params.id === v.id) return fail(400, 'invalid', 'you cannot remove yourself')
    const p = db.people.find((x) => x.id === params.id && x.account === v.account)
    if (!p) return fail(404, 'not_found', 'no such member')
    db.people = db.people.filter((x) => x !== p)
    db.grants = db.grants.filter((x) => x.person !== p.id)
    db.passkeys = db.passkeys.filter((x) => x.person !== p.id)
    db.sessions = (db.sessions ?? []).filter((x) => x.person !== p.id)
    db.invites = db.invites.filter((x) => x.person !== p.id)
    db.personal = (db.personal ?? []).filter((x) => x.person !== p.id)
    dropBundles((c) => c.person !== p.id)
    audit('account.member.remove', { account: v.account, target: p.name })
    save()
    return noContent()
  }),

  // "Restore access" (people.Options.Recovery): an owner makes a one-time link for another person of the family;
  // it replaces the person's live link, and redeeming it replaces their passkeys.
  http.post('/api/account/members/:id/recovery', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    const p = db.people.find((x) => x.id === params.id && x.account === v.account)
    if (!p) return fail(404, 'not_found', 'no such member')
    if (p.id === v.id) return fail(403, 'recovery_refused', 'you cannot restore your own access')
    db.invites = db.invites.filter((i) => !(i.kind === 'recovery' && i.person === p.id))
    const token = rand(24)
    const inv: MInvite = {
      id: `inv_${rand()}`,
      token,
      kind: 'recovery',
      account: v.account,
      person: p.id,
      name: p.name,
      issued_by: v.id,
      created_at: nowIso(),
      expires_at: new Date(Date.now() + 24 * 3_600_000).toISOString(),
    }
    db.invites.push(inv)
    audit('account.recovery.create', { account: v.account, target: p.name })
    save()
    const made: CreatedRecovery = { id: inv.id, url: `${window.location.origin}/join#t=${token}`, expires_at: inv.expires_at, person: { id: p.id, name: p.name } }
    return HttpResponse.json(made, { status: 201 })
  }),

  http.delete('/api/account/members/:id/recovery', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { owner: true })
    if (g) return g
    const v = viewer() as MPerson
    const p = db.people.find((x) => x.id === params.id && x.account === v.account)
    const inv = p && db.invites.find((i) => i.kind === 'recovery' && i.person === p.id && pending(i))
    if (!p || !inv) return fail(404, 'not_found', 'no live recovery link')
    db.invites = db.invites.filter((i) => i !== inv)
    audit('account.recovery.revoke', { account: v.account, target: p.name })
    save()
    return noContent()
  }),

  // Who may use a module (PUT /api/account/modules/{id}/access): the owner's, with step-up; allowed while it is off.
  http.put('/api/account/modules/:id/access', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    if (!visibleTo(v.account).some((m) => m.id === params.id)) return fail(404, 'not_found', 'no such module')
    const b = await body<{ mode?: string; people?: unknown }>(request)
    if (b.mode === 'all') {
      if (b.people !== undefined && b.people !== null) return fail(400, 'invalid', 'people only go with the mode selected')
      const stored: ModuleAccess = { mode: 'all' }
      delete switchOf(v.account, params.id as string).access
      audit('module.access', { account: v.account, target: params.id as string, detail: { mode: 'all', people: '0', revoked: '0' } })
      save()
      return HttpResponse.json(stored)
    }
    if (b.mode !== 'selected' || !Array.isArray(b.people) || b.people.length > 100) return fail(400, 'invalid', 'a mode of all or selected, and a list of people')
    const family = db.people.filter((p) => p.account === v.account)
    const ids = b.people.filter((x): x is string => typeof x === 'string')
    if (ids.length !== b.people.length || ids.some((id) => !family.some((p) => p.id === id))) return fail(400, 'invalid', 'a person is not in the family')
    // The owner is dropped, duplicates too; the list is sorted.
    const people = [...new Set(ids)].filter((id) => family.find((p) => p.id === id)?.role !== 'owner').sort()
    const stored: ModuleAccess = { mode: 'selected', people }
    switchOf(v.account, params.id as string).access = stored
    // The mock keeps no one else's grants or pins, so "revoked" only counts the people left out.
    const revoked = family.filter((p) => p.role !== 'owner' && !people.includes(p.id)).length
    audit('module.access', { account: v.account, target: params.id as string, detail: { mode: 'selected', people: String(people.length), revoked: String(revoked) } })
    save()
    return HttpResponse.json(stored)
  }),

  http.post('/api/account/modules/:id/:switch', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    if (params.switch !== 'enable' && params.switch !== 'disable') return fail(404, 'not_found', 'no such action')
    if (!visibleTo(v.account).some((m) => m.id === params.id)) return fail(404, 'not_found', 'no such module')
    switchOf(v.account, params.id as string).enabled = params.switch === 'enable'
    audit(params.switch === 'enable' ? 'module.enable' : 'module.disable', { account: v.account, target: params.id as string })
    save()
    return noContent()
  }),

  http.get('/api/account/modules/:id/setup', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const m = writable(v, params.id as string)
    if (!m) return fail(404, 'not_found', 'no such module')
    // The linked phone's waiting step: each read is a look whether the code was typed on the phone. localStorage
    // `fh.mock.setup-down` (a test hook) makes the module not answer while it waits.
    if (m.id === 'pairing' && window.localStorage.getItem('fh.mock.setup-down') && personalOf(v, m.id).step === 'code') return fail(502, 'upstream', 'the module did not answer')
    if (m.id === 'pairing') {
      pairingRead(personalOf(v, m.id))
      save()
    }
    return HttpResponse.json(await setupState(v, m.id))
  }),

  http.put('/api/account/modules/:id/setup', async ({ request, params }) => {
    await delay(ms(700))
    const g0 = guard(request)
    if (g0) return g0
    // Everyone writes their own personal setup (still with step-up); any other setup is the owner's, and a member is
    // told so before step-up. A personal one switched off or hidden for the family takes a sign-out only (every key
    // ""), the owner's too; anything else there is module_off, also before step-up.
    const v = viewer() as MPerson
    const m = writable(v, params.id as string)
    const personal = m?.manifest.setup_scope === 'person'
    const { values = {} } = await body<{ values?: Record<string, string> }>(request)
    const on = m && visibleTo(v.account).includes(m) && switchOf(v.account, m.id).enabled
    if (m && personal && !on && !signOut(m.manifest.setup ?? [], values)) return fail(403, 'module_off', 'the module is switched off for the account')
    const g = guard(request, { owner: !personal, stepUp: true })
    if (g) return g
    if (!m) return fail(404, 'not_found', 'no such module')
    // The hub's own checks: the manifest's keys only, and a sealed field takes "" or a sealed value, never a plaintext.
    for (const [k, val] of Object.entries(values)) {
      const f = (m.manifest.setup ?? []).find((x) => x.key === k)
      if (!f) return fail(400, 'invalid', `${k} is not a setup field of this module`)
      if (f.type === 'code') return fail(400, 'invalid', `${k} is a code the module shows, never sent`)
      if (f.type === 'sealed' && !sealedForm(val)) return fail(400, 'invalid', `the value of ${k} must be sealed in the browser`)
    }
    if (m.id === 'pairing') {
      pairingPut(personalOf(v, m.id), m.manifest.setup ?? [], values)
    } else if (personal) {
      if ((await personalPut(personalOf(v, m.id), m.manifest.setup ?? [], values)) === 'refused') return fail(400, 'invalid', 'the module refused the values')
    } else {
      const s = switchOf(v.account, m.id)
      // A value sets its field, "" clears it (every key "" resets the family's setup).
      for (const [k, val] of Object.entries(values)) s.set[k] = val !== ''
      // The mock portal refuses the password "wrong", like a real one refusing bad credentials.
      s.error = values.password === 'wrong' ? 'invalid_credentials' : undefined
      if (s.error) s.set.password = false
      else s.healthy = true
    }
    audit('module.setup', { account: v.account, target: m.id })
    save()
    return HttpResponse.json(await setupState(v, m.id))
  }),

  http.get('/api/account/modules/:id/status', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const am = accountModule(v.account, params.id as string)
    // A personal setup's status is the viewer's own.
    if (am.setup_scope === 'person') return HttpResponse.json({ configured: personalOf(v, am.id).configured, healthy: am.healthy })
    const s = switchOf(v.account, params.id as string)
    // A module's own short words for what is wrong; never personal data (contract.Status.detail).
    const detail = s.error === 'invalid_credentials' ? 'The portal refused the saved login.' : !am.healthy ? 'The portal does not answer (HTTP 503).' : undefined
    return HttpResponse.json({ configured: am.configured, healthy: am.healthy, ...(detail ? { detail } : {}) })
  }),

  // The tiles' icons: the modules the family sees, every installed one for the superadmin (internal/admin/icons.go).
  http.get('/api/account/icons', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const mods = v.superadmin ? db.modules : visibleTo(v.account)
    return HttpResponse.json(Object.fromEntries(mods.filter((m) => ICONS[m.id]).map((m) => [m.id, ICONS[m.id].hash])))
  }),

  http.get('/api/account/icons/:id', async ({ request, params }) => {
    await delay(ms(100))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const id = params.id as string
    const m = (v.superadmin ? db.modules : visibleTo(v.account)).find((x) => x.id === id)
    const icon = m ? ICONS[id] : undefined
    if (!icon) return fail(404, 'not_found', 'no such icon')
    const cache = new URL(request.url).searchParams.get('v') === icon.hash ? 'private, max-age=31536000, immutable' : 'no-store'
    return new HttpResponse(iconBytes(icon.png), { headers: { 'Content-Type': 'image/png', 'Cache-Control': cache } })
  }),

  http.get('/api/account/connections', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const name = (id: string) => db.people.find((p) => p.id === id)?.name ?? ''
    const grants: Connection[] = db.grants
      .filter((x) => x.account === v.account && (v.role === 'owner' || x.person === v.id))
      .map((x) => ({
        grant_id: x.grant_id,
        resource: x.module,
        assistant: x.assistant,
        client_name: x.client_name,
        person: { id: x.person, name: name(x.person) },
        created_at: x.created_at,
        last_used_at: x.last_used_at ?? null,
      }))
    return HttpResponse.json(grants)
  }),

  http.delete('/api/account/connections/:id', async ({ request, params }) => {
    await delay(ms(250))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const grant = db.grants.find((x) => x.grant_id === params.id && x.account === v.account)
    if (!grant) return fail(404, 'not_found', 'no such connection')
    if (grant.person !== v.id && v.role !== 'owner') return fail(403, 'forbidden', 'not yours')
    db.grants = db.grants.filter((x) => x !== grant)
    audit('oauth.grant.revoke', { account: v.account, target: grant.module })
    save()
    return noContent()
  }),

  http.delete('/api/account', async ({ request }) => {
    await delay(ms(900))
    const g = guard(request, { owner: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    const a = db.accounts.find((x) => x.id === v.account)
    const { confirm } = await body<{ confirm?: string }>(request)
    if (!a || confirm !== a.name) return fail(400, 'invalid', 'confirm must equal the account name')
    if (db.failDeleteOnce) {
      const module = db.failDeleteOnce
      db.failDeleteOnce = undefined
      save()
      return fail(502, 'upstream', 'a module did not erase the account', { module })
    }
    const kept = db.switches.find((x) => x.account === a.id && !db.modules.some((m) => m.id === x.module))
    if (kept) return fail(502, 'upstream', 'a module is not installed and may hold the family data', { module: kept.module, reason: 'not_deployed' })
    const people = db.people.filter((p) => p.account === a.id).map((p) => p.id)
    db.accounts = db.accounts.filter((x) => x !== a)
    db.people = db.people.filter((p) => p.account !== a.id)
    db.passkeys = db.passkeys.filter((k) => !people.includes(k.person))
    db.sessions = (db.sessions ?? []).filter((s) => !people.includes(s.person))
    db.grants = db.grants.filter((x) => x.account !== a.id)
    db.switches = db.switches.filter((x) => x.account !== a.id)
    db.personal = (db.personal ?? []).filter((x) => x.account !== a.id)
    dropBundles((c) => c.account !== a.id)
    db.invites = db.invites.filter((x) => x.account !== a.id && !(x.person && people.includes(x.person)))
    db.audit = db.audit.filter((x) => x.account !== a.id)
    db.audit.unshift({ id: auditId(), at: nowIso(), action: 'account.delete', target: a.id })
    db.session = null
    save()
    return HttpResponse.json({})
  }),

  http.get('/api/account/audit', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request)
    if (g) return g
    const v = viewer() as MPerson
    const family = db.audit.filter((e) => e.account === v.account)
    if (v.role === 'owner') return HttpResponse.json(auditOut(family, new URL(request.url)))
    // A member sees what they did or what was done to them, and no one else's address.
    const own = family.filter((e) => e.actor === v.id || e.target === v.id).map((e) => (e.actor === v.id ? e : { ...e, ip: undefined }))
    return HttpResponse.json(auditOut(own, new URL(request.url)))
  }),

  // ------------------------------------------------ superadmin
  http.get('/api/admin/accounts', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const list: AdminAccount[] = db.accounts.map((a) => ({
      id: a.id,
      name: a.name,
      members: db.people.filter((p) => p.account === a.id).length,
      modules: db.switches.filter((s) => s.account === a.id && s.enabled && db.modules.some((m) => m.id === s.module)).length,
      created_at: a.created_at,
    }))
    return HttpResponse.json(list)
  }),

  http.post('/api/admin/accounts', async ({ request }) => {
    await delay(ms(350))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const b = await body<{ name?: string; owner_name?: string }>(request)
    if (!b.name?.trim() || !b.owner_name?.trim()) return fail(400, 'invalid', 'name and owner_name are required')
    const a = { id: `acc_${rand()}`, name: b.name.trim(), created_at: nowIso() }
    db.accounts.push(a)
    const token = rand(24)
    const inv = { id: `inv_${rand()}`, token, kind: 'owner' as const, account: a.id, name: b.owner_name.trim(), expires_at: new Date(Date.now() + 24 * 3_600_000).toISOString() }
    db.invites.push(inv)
    audit('account.create', { target: a.id })
    save()
    return HttpResponse.json({ account: { id: a.id, name: a.name }, invite: { url: `${window.location.origin}/join#t=${token}`, expires_at: inv.expires_at } })
  }),

  http.delete('/api/admin/accounts/:id', async ({ request, params }) => {
    await delay(ms(600))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const v = viewer() as MPerson
    if (params.id === v.account) return fail(409, 'conflict', 'not your own account')
    const a = db.accounts.find((x) => x.id === params.id)
    if (!a) return fail(404, 'not_found', 'no such account')
    const { confirm } = await body<{ confirm?: string }>(request)
    if (confirm !== a.name) return fail(400, 'invalid', 'confirm must equal the account name')
    db.accounts = db.accounts.filter((x) => x !== a)
    db.people = db.people.filter((p) => p.account !== a.id)
    db.switches = db.switches.filter((x) => x.account !== a.id)
    db.personal = (db.personal ?? []).filter((x) => x.account !== a.id)
    dropBundles((c) => c.account !== a.id)
    db.grants = db.grants.filter((x) => x.account !== a.id)
    audit('account.delete', { target: a.id })
    save()
    return noContent()
  }),

  http.get('/api/admin/modules/kept', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json(keptModules())
  }),

  http.get('/api/admin/modules', async ({ request }) => {
    await delay(ms(250))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json(db.modules.map(adminModule))
  }),

  http.get('/api/admin/modules/:id/release', async ({ request, params }) => {
    await delay(ms(400))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const m = db.modules.find((x) => x.id === params.id)
    if (!m) return fail(404, 'not_found', 'no such module')
    return HttpResponse.json(release(m))
  }),

  http.post('/api/admin/modules/plan', async ({ request }) => {
    await delay(ms(1100))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const b = await body<{ repo?: string; ref?: string; path?: string }>(request)
    if (!b.repo) return fail(400, 'invalid', 'repo is required')
    if (b.path) return fail(400, 'invalid', ROOT_ONLY)
    return HttpResponse.json(plan(b.repo, b.ref || 'main'))
  }),

  http.post('/api/admin/modules/:id/deploy', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const b = await body<{ repo?: string; commit?: string; tag?: string; path?: string; secrets?: Record<string, string> }>(request)
    if (!b.repo || !b.commit || !/^[0-9a-f]{40}$/.test(b.commit)) return fail(400, 'invalid', 'repo and a 40-character commit are required')
    if (b.path) return fail(400, 'invalid', ROOT_ONLY)
    if (b.tag && !RELEASE_TAG.test(b.tag)) return fail(400, 'invalid', `tag ${b.tag} is not a release tag vMAJOR.MINOR.PATCH`)
    if (db.jobs.some((j) => j.module === params.id && !jobOut(j).finished_at)) return fail(409, 'conflict', 'a job is running for this module')
    // The deployer never deploys the version that runs.
    const cur = db.modules.find((x) => x.id === params.id)
    if (cur && cur.commit === b.commit && !cur.path) return fail(409, 'conflict', `conflict: already installed: ${cur.id} runs commit ${b.commit.slice(0, 12)}`)
    const known = KNOWN[b.repo] ?? genericManifest(b.repo)
    const manifest = b.tag ? { ...known, version: b.tag.slice(1) } : known
    const effect = { type: 'deploy' as const, repo: b.repo, path: '', commit: b.commit, ...(b.tag ? { tag: b.tag } : {}), manifest }
    const job = startJob(params.id as string, 'deploy', effect, b.repo.includes('broken') ? 'sandbox' : undefined)
    save()
    return HttpResponse.json(job)
  }),

  http.get('/api/admin/jobs/:id', async ({ request, params }) => {
    await delay(ms(120))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const j = db.jobs.find((x) => x.id === params.id)
    if (!j) return fail(404, 'not_found', 'no such job')
    return HttpResponse.json(jobOut(j))
  }),

  http.post('/api/admin/modules/:id/:action', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const m = db.modules.find((x) => x.id === params.id)
    if (!m) return fail(404, 'not_found', 'no such module')
    const action = params.action as string
    let job: Job
    if (action === 'start') job = startJob(m.id, 'start', { type: 'state', to: 'running' })
    else if (action === 'stop') job = startJob(m.id, 'stop', { type: 'state', to: 'stopped' })
    else if (action === 'rollback') {
      if (!m.prev_commit) return fail(409, 'conflict', 'there is no previous version')
      job = startJob(m.id, 'rollback', { type: 'rollback' })
    } else return fail(404, 'not_found', 'no such action')
    save()
    return HttpResponse.json(job)
  }),

  http.delete('/api/admin/modules/:id', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const m = db.modules.find((x) => x.id === params.id)
    if (!m) {
      // A module the registry lacks: only its kept data can be wiped, with the id typed.
      if (new URL(request.url).searchParams.get('data') !== 'wipe') return fail(404, 'not_found', 'no such module')
      const { confirm } = await body<{ confirm?: string }>(request)
      if (confirm !== params.id) return fail(400, 'invalid', 'confirm must equal the module id')
      if (!db.switches.some((s) => s.module === params.id)) return noContent()
      const job = startJob(params.id as string, 'wipe', { type: 'wipe' })
      save()
      return HttpResponse.json(job, { status: 202 })
    }
    const data = new URL(request.url).searchParams.get('data')
    if (data !== 'keep' && data !== 'wipe') return fail(400, 'invalid', 'data must be keep or wipe')
    const job = startJob(m.id, 'remove', { type: 'remove', wipe: data === 'wipe' })
    save()
    return HttpResponse.json(job)
  }),

  http.put('/api/admin/modules/:id/secrets', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    if (!db.modules.some((x) => x.id === params.id)) return fail(404, 'not_found', 'no such module')
    const { values } = await body<{ values?: Record<string, string> }>(request)
    if (!values || Object.keys(values).some((k) => !/^[A-Z][A-Z0-9_]{0,63}$/.test(k))) return fail(400, 'invalid', 'bad secret name')
    audit('module.secrets', { target: params.id as string, detail: { names: Object.keys(values).join(',') } })
    save()
    return noContent()
  }),

  http.put('/api/admin/modules/:id/visibility', async ({ request, params }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const m = db.modules.find((x) => x.id === params.id)
    if (!m) return fail(404, 'not_found', 'no such module')
    const b = await body<{ all?: boolean; accounts?: string[] }>(request)
    m.visibility = { all: !!b.all, accounts: b.all ? [] : (b.accounts ?? []) }
    audit('module.visibility', { target: m.id })
    save()
    return HttpResponse.json(adminModule(m))
  }),

  http.get('/api/admin/allowlist', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json({ patterns: db.allowlist })
  }),

  // «Ресурсы» (RES-API). The real hub answers 503 deployer_unavailable while the deployer is down; the mock always has one.
  http.get('/api/admin/resources', async ({ request }) => {
    await delay(ms(150))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json(resourcesView(db, new URL(request.url).searchParams.get('history') === '1'))
  }),

  http.get('/api/admin/resources/disk', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const running = db.jobs.find((j) => j.kind === 'clean' && !jobOut(j).finished_at)
    return HttpResponse.json(diskView(db, running ? { job: running.id } : null))
  }),

  http.post('/api/admin/resources/disk/clean', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    if (db.jobs.some((j) => !jobOut(j).finished_at)) return fail(409, 'busy', 'a clean or a deploy job is running')
    const job = startJob('', 'clean', { type: 'clean' })
    save()
    return HttpResponse.json({ job: job.id }, { status: 202 })
  }),

  http.get('/api/admin/modules/:id/resources', async ({ request, params }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true })
    if (g) return g
    const r = moduleResourcesView(db, params.id as string)
    return r ? HttpResponse.json(r) : fail(404, 'not_found', 'no such module')
  }),

  http.get('/api/admin/alerts', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true })
    if (g) return g
    // A plain GET is the modules' alerts only (released apps decode no other kind); `?kinds=all` adds the resource alerts.
    const all = new URL(request.url).searchParams.get('kinds') === 'all'
    return HttpResponse.json((db.alerts ?? []).filter((a) => all || a.kind === 'module'))
  }),

  http.get('/api/admin/alerts/telegram', async ({ request }) => {
    await delay(ms(200))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json(telegramOut())
  }),

  http.put('/api/admin/alerts/telegram', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true, stepUp: true })
    if (g) return g
    const b = await body<{ chat_id?: string; token?: string; watched?: string[] }>(request)
    if (b.watched !== undefined && (!Array.isArray(b.watched) || !b.watched.every((id) => /^[a-z][a-z0-9-]{1,30}$/.test(id))))
      return fail(400, 'invalid', 'watched must hold module ids')
    if (b.chat_id && !/^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$/.test(b.chat_id)) return fail(400, 'invalid', 'chat_id must be a numeric chat id or an @channel')
    if (b.token && !/^[0-9]{1,20}:[A-Za-z0-9_-]{1,100}$/.test(b.token)) return fail(400, 'invalid', 'token must be a Telegram bot token')
    const tg = db.telegram ?? { chat_id: '', token: '' }
    const fields: string[] = []
    if (b.chat_id !== undefined) {
      tg.chat_id = b.chat_id
      fields.push('chat_id')
    }
    if (b.token !== undefined) {
      tg.token = b.token
      fields.push('token')
    }
    db.telegram = tg
    if (fields.length > 0) audit('alerts.telegram', { target: 'telegram', detail: { fields: fields.join(',') } })
    if (b.watched !== undefined) {
      const next = [...new Set(b.watched)].sort()
      if (next.join(',') !== (db.watched ?? []).join(',')) {
        db.watched = next
        audit('alerts.watched', { target: 'alerts', detail: { modules: next.join(',') } })
      }
    }
    save()
    return HttpResponse.json(telegramOut())
  }),

  http.post('/api/admin/alerts/telegram/test', async ({ request }) => {
    await delay(ms(500))
    const g = guard(request, { superadmin: true })
    if (g) return g
    if (!db.telegram?.token || !db.telegram.chat_id) return fail(400, 'invalid', 'set the bot token and the chat id first')
    return noContent()
  }),

  http.get('/api/admin/audit', async ({ request }) => {
    await delay(ms(300))
    const g = guard(request, { superadmin: true })
    if (g) return g
    return HttpResponse.json(auditOut(db.audit.filter((e) => !e.account), new URL(request.url)))
  }),
  ...liveHandlers,
  ...tunnelHandlers({ guard, fail, slow: () => db.slow && !uneven() }),
]

/**
 * setupState is a module's setup as the hub answers it (internal/admin setupOf), the viewer's own for a personal
 * setup: the manifest's fields with the module's flags; with steps, the step to show (the first when the module names
 * none) and its note; the module's key while that step has a sealed field; the manifest's text of the error code.
 */
async function setupState(v: MPerson, moduleId: string): Promise<SetupState> {
  const man = db.modules.find((x) => x.id === moduleId)?.manifest
  const own = man?.setup_scope === 'person' ? personalOf(v, moduleId) : undefined
  const s = own ?? switchOf(v.account, moduleId)
  const fields = man?.setup ?? []
  const steps = man?.setup_steps ?? []
  const step = steps.find((x) => x.id === own?.step) ?? steps[0]
  const key = fields.some((f) => f.type === 'sealed' && (!step || f.step === step.id)) ? await sealingKey() : undefined
  const errorText = s.error ? man?.setup_errors?.[s.error] : undefined
  return {
    fields: fields.map((f) => ({ key: f.key, label: f.label, type: f.type, required: !!f.required, set: !!s.set[f.key], ...(f.step ? { step: f.step } : {}), ...(f.help ? { help: f.help } : {}), ...(f.autocomplete ? { autocomplete: f.autocomplete } : {}) })),
    configured: own ? own.configured : configured(v.account, moduleId),
    ...(s.error ? { error: s.error } : {}),
    ...(step ? { step: step.id } : {}),
    ...(key ? { key: { kid: key.kid, alg: 'RSA-OAEP-256', spki: key.spki } } : {}),
    ...(step?.note ? { note: step.note } : {}),
    ...(errorText ? { error_text: errorText } : {}),
    // The values of the step's code fields, as the module made them (the linked phone's pairing code).
    ...(own?.codes && step ? { codes: Object.fromEntries(Object.entries(own.codes).filter(([k]) => fields.some((f) => f.key === k && f.step === step.id && f.type === 'code'))) } : {}),
  }
}

/** telegramOut is the alerts' settings as the hub shows them: never the token. */
function telegramOut() {
  return { chat_id: db.telegram?.chat_id ?? '', token_set: !!db.telegram?.token, watched: db.watched ?? [] }
}

/**
 * changeAll is for the browser tests: somebody else changed what many pages show (a new person, a passkey, a module that
 * failed, an alert, a repo on the list), so the next refresh of a page has news in several of its answers at once.
 */
export function changeAll() {
  const v = viewer()
  const account = v?.account ?? 'acc_family'
  db.people.push({ id: 'per_new', account, name: 'Frank', role: 'member', superadmin: false, joined_at: nowIso() })
  db.passkeys.push({ id: 'pk_new', person: v?.id ?? 'per_alice', name: 'iPad', created_at: nowIso() })
  db.sessions.push({ id: 'ses_new222222222222222', person: v?.id ?? 'per_alice', kind: 'browser', client: 'Firefox', platform: 'Windows', created_at: nowIso(), last_seen_at: nowIso() })
  db.accounts.push({ id: 'acc_new', name: 'The Whites', created_at: nowIso() })
  db.allowlist.push('github.com/example/new-module@main')
  db.modules = db.modules.map((m, i) => (i === 0 ? { ...m, state: 'failed' } : m))
  db.switches = db.switches.map((s) => ({ ...s, healthy: false }))
  db.alerts = [...db.alerts, { kind: 'module', module: db.modules[0]?.id ?? 'school', account, since: nowIso() }]
  save()
}

/** failHandler is for the browser tests: every answer of the hub is a failure of its own (not offline). */
export const failHandler = http.all('/api/*', ({ request }) => (new URL(request.url).pathname === '/api/me' ? undefined : fail(500, 'internal', 'internal error')))

/** setOffline is for the browser tests: every API call fails as if the hub were down. */
export const offlineHandler = http.all('/api/*', () => HttpResponse.error())
