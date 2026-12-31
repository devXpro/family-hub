// The mock hub's state and its scenarios (`?mock=<name>`). Everything is plain JSON, so the state survives page loads
// in sessionStorage: a test walks setup → consent → connect → admin across reloads in one tab.

import type { InviteKind, Role } from '@devxpro/mcp-gatekeeper-ui'
import type { Confirm } from '@/lib/confirms'
import type { NotifyDevice } from '@/lib/notify'
import type { AdminAlert, Manifest, ModuleAccess, ModuleState } from '@/lib/types'
import { applyDemo } from './demo'
import { GENERIC, seedGeneric, type MGeneric } from './generic'
import type { MPages } from './pages'
import { PRODUCTION_MODULES, productionModule } from './resources'

export const SCENARIOS = [
  'default',
  'member',
  'last-owner',
  'signed-out',
  'not-set-up',
  'fresh',
  'trouble',
  'delete-fails',
  'delete-kept',
  'personal',
  'personal-member',
  'personal-off',
  'personal-off-owner',
  'personal-hidden',
  'tabs',
  'tabs-member',
  'tabs-unpinned',
  'tabs-old-hub',
  'tabs-forms',
  'tabs-pages',
  'tabs-polish',
  'confirms',
  'bundle',
  'bundle-member',
  'bundle-clean',
  'bundle-empty',
  'bundle-old-hub',
  'bundle-recovery',
  'live',
  'demo',
  'generic',
  'generic-calm',
  'resources',
  'resources-alert',
  'setup-code',
] as const
export type Scenario = (typeof SCENARIOS)[number]

export interface MAccount {
  id: string
  name: string
  created_at: string
}

export interface MPerson {
  id: string
  account: string
  name: string
  role: Role
  superadmin: boolean
  joined_at: string
  /** the notice "Access restored", until GET /api/me shows it once and it is acknowledged */
  notice?: { at: string; by: { id: string; name: string } }
}

/**
 * MBundleChoice is one person's saved bundle (internal/bundle): the module ids they ticked, and the ones the Services
 * card had shown them when they last saved (a shown module that is not in `seen` is "new").
 */
export interface MBundleChoice {
  account: string
  person: string
  modules: string[]
  seen: string[]
}

export interface MInvite {
  id: string
  token: string
  kind: InviteKind
  account?: string
  name: string
  expires_at: string
  used?: boolean
  /** a device or recovery link belongs to a person who exists */
  person?: string
  /** a recovery link: the person who made it */
  issued_by?: string
  created_at?: string
}

export interface MModule {
  id: string
  repo: string
  path: string
  commit: string
  prev_commit?: string
  /** the release tag the running version was deployed by */
  tag?: string
  prev_tag?: string
  state: ModuleState
  deployed_at: string
  visibility: { all: boolean; accounts: string[] }
  manifest: Manifest
}

export interface MSwitch {
  account: string
  module: string
  enabled: boolean
  set: Record<string, boolean>
  healthy: boolean
  error?: string
  /** who may use the module; absent: the whole family */
  access?: ModuleAccess
}

/** MPersonal is one person's own setup of a module with a personal setup (setup_scope "person"), as the module keeps it. */
export interface MPersonal {
  account: string
  person: string
  module: string
  set: Record<string, boolean>
  /** the step the module shows; none is the first */
  step?: string
  error?: string
  configured: boolean
  /** the codes the module shows at its step (PAIRING), and how often its waiting step was read since */
  codes?: Record<string, string>
  reads?: number
}

export interface MGrant {
  grant_id: string
  account: string
  person: string
  module: string
  assistant: string
  client_name: string
  created_at: string
  last_used_at?: string
}

export interface MPasskey {
  id: string
  person: string
  name: string
  created_at: string
  last_used_at?: string
  /** the application's app this passkey claims (auth.Options.Apps, by AAGUID): a hint, not proof */
  app?: string
}

/** MSession is a session of a person other than this browser's own (which the handlers make up from db.session). */
export interface MSession {
  id: string
  person: string
  kind: 'browser' | 'app'
  client: string | null
  platform: string | null
  created_at: string
  last_seen_at: string
}

export interface MTxn {
  id: string
  module: string
  assistant: string
  client_name: string
  redirect_uri: string
  state: string
  used?: boolean
  /** dcr: the client registered itself and named itself; cimd: the assistant publishes it */
  client_kind: 'dcr' | 'cimd'
  started_from: 'assistant' | 'elsewhere' | 'unknown'
  /** started in another browser: the hub's __Host-fh_txn cookie does not match */
  foreign?: boolean
}

export interface MJob {
  id: string
  module: string
  kind: string
  steps: string[]
  started: number
  /** the step that fails, if any */
  fail?: string
  applied?: boolean
  /** what the job does once it succeeds */
  effect:
    | { type: 'deploy'; repo: string; path: string; commit: string; tag?: string; manifest: Manifest }
    | { type: 'state'; to: ModuleState }
    | { type: 'rollback' }
    | { type: 'remove'; wipe: boolean }
    | { type: 'wipe' }
    | { type: 'clean' }
}

export interface MAudit {
  id: string
  at: string
  account?: string
  actor?: string
  action: string
  target?: string
  detail?: Record<string, string>
  ip?: string
}

/** MChoreForms is the state of the mock module's forms: the rows "Add" made, the renames, and whether the key trap went off. */
export interface MChoreForms {
  added: { id: string; title: string; due?: string; code?: boolean }[]
  renamed: Record<string, string>
  /** a form whose title is "expire" replaces the module's key once, so the first send gets key_expired */
  expired: boolean
  seq: number
}

/** MChores is what the people did on the chores tab (the mock module keeps it): the rows' state, by row id. */
export interface MChores {
  done: string[]
  gone: string[]
  later: string[]
  /** how many of the next reads of the tab fail with 502 upstream (the module does not answer); a test sets it */
  fail?: number
  /** the scenario "tabs-forms": the module also has forms (see chores.ts); what was added, renamed, and the key trap */
  forms?: MChoreForms
  /** the scenarios "tabs-pages" and "tabs-polish": the module of the tab redesign (people on rows, row pages, the newer form fields, and with "tabs-polish" leads, previews, taps and help; see pages.ts) */
  pages?: MPages
}

/** MConfirm is a confirmation of the mock hub: what the module asked, whose it is, and how it was decided (if it was). */
export interface MConfirm extends Confirm {
  person: string
  decided?: { decision: 'approved' | 'denied'; via: 'passkey' | 'session' }
}

/** MNotify is the push side of the mock hub: whether it can send, the viewer's devices and switches, and their tests. */
export interface MNotify {
  push: boolean
  devices: NotifyDevice[]
  /** module → kind → on; a switch never set is on */
  switches: Record<string, Partial<Record<'alert' | 'call', boolean>>>
  /** when the viewer asked for a test (ms), for the limit of 5 in 10 minutes */
  tests: number[]
}

export interface MockState {
  scenario: Scenario
  slow: boolean
  session: string | null
  stepUpUntil: number
  accounts: MAccount[]
  people: MPerson[]
  invites: MInvite[]
  modules: MModule[]
  switches: MSwitch[]
  /** the personal setups of the modules with setup_scope "person" */
  personal: MPersonal[]
  grants: MGrant[]
  passkeys: MPasskey[]
  /** the people's other sessions (GET /api/me/sessions); this browser's own is made up from session */
  sessions: MSession[]
  txns: MTxn[]
  jobs: MJob[]
  audit: MAudit[]
  allowlist: string[]
  /** the active admin alerts (internal/alerts): module, account id, since */
  alerts: AdminAlert[]
  /** «Ресурсы»: the last clean of the disk (POST /api/admin/resources/disk/clean), when and what it freed */
  resources?: { cleaned?: { at: number; freed: number } }
  /** the alerts' Telegram settings; the mock keeps the token only to say whether one is set */
  telegram: { chat_id: string; token: string }
  /** the modules the alerts watch (hub_settings "alerts"): none until the superadmin picks them */
  watched: string[]
  /** pushes and calls; without it the hub cannot send (the scenarios that have no app) */
  notify?: MNotify
  /** the open confirmations (the scenario "confirms"); without it the hub has no such route (an old hub) */
  confirms?: MConfirm[]
  /** the chores module's tab: what was done to its rows */
  chores?: MChores
  /** the scenarios "generic" and "generic-calm": the module of the UI build's generic elements and its workers (generic.ts) */
  generic?: MGeneric
  /** the people's saved bundle choices (GET and PUT /api/account/bundle); without it the hub has no bundle (an old hub) and both routes are 404 */
  bundles?: MBundleChoice[]
  /** the viewer's "Show in tab bar" pins by module id; without it the hub knows no pins and sends none (an old hub) */
  pins?: Record<string, boolean>
  /** how many of the next pin changes fail with 500; a test sets it */
  failPin?: number
  /** a registration between begin and finish */
  pending?: { token: string; name: string; account_name?: string }
  /** "delete-fails": the first delete of an account fails in this module */
  failDeleteOnce?: string
  seq: number
}

const NOW = Date.now()
export const ago = (ms: number) => new Date(NOW - ms).toISOString()
export const ahead = (ms: number) => new Date(NOW + ms).toISOString()
const H = 3_600_000
const D = 24 * H

export const commitOf = (seed: string) => {
  let h = 0x811c9dc5
  let out = ''
  for (let round = 0; out.length < 40; round++) {
    for (let i = 0; i < seed.length; i++) {
      h ^= seed.charCodeAt(i) + round
      h = Math.imul(h, 0x01000193) >>> 0
    }
    out += h.toString(16).padStart(8, '0')
  }
  return out.slice(0, 40)
}

export const SCHOOL: Manifest = {
  contract: 1,
  id: 'school',
  name: 'School diary',
  description: 'School diary: grades, timetable and messages from teachers.',
  version: '1.4.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'grades', title: 'Grades', access: 'read' },
    { name: 'timetable', title: 'Timetable', access: 'read' },
    { name: 'messages_list', title: 'Messages from teachers', access: 'read' },
    { name: 'announcements', title: 'School announcements', access: 'read' },
    { name: 'message_send', title: 'Write to a teacher', access: 'write' },
    { name: 'message_mark_read', title: 'Mark a message as read', access: 'write' },
  ],
  processes: { worker: { command: ['python', '-m', 'worker'] } },
  storage: { volume: true, database: 'mongo' },
  egress: ['portal.example.org', 'api.example.org'],
  setup: [
    { key: 'login', label: { en: 'Diary login' }, type: 'text', required: true },
    { key: 'password', label: { en: 'Diary password' }, type: 'secret', required: true },
  ],
}

export const PHOTOS: Manifest = {
  contract: 1,
  id: 'photos',
  name: 'Photo album',
  description: 'Family albums and recent photos.',
  version: '0.9.2',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'albums', title: 'Albums', access: 'read' },
    { name: 'recent', title: 'Recent photos', access: 'read' },
    { name: 'search', title: 'Search by captions', access: 'read' },
    { name: 'album_create', title: 'Create an album', access: 'write' },
  ],
  storage: { volume: true },
  egress: ['photos.example.org'],
  setup: [
    { key: 'login', label: { en: 'Photo service login' }, type: 'text', required: true },
    { key: 'password', label: { en: 'Photo service password' }, type: 'secret', required: true },
  ],
}

export const HELLO: Manifest = {
  contract: 1,
  id: 'hello',
  name: 'Notes',
  description: 'An example module: the family\'s shared notes.',
  version: '0.1.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'note_list', title: 'List notes', access: 'read' },
    { name: 'note_add', title: 'Add a note', access: 'write' },
  ],
  storage: { volume: false },
}

/**
 * NOTES has a personal setup (setup_scope "person"): every person signs in to their own notebook in two steps, an
 * email address, then the code the notebook emails with the password, which the browser seals.
 */
export const NOTES: Manifest = {
  contract: 1,
  id: 'notes',
  name: 'Notebook',
  description: 'Personal notes: everyone in the family has their own notebook.',
  version: '0.3.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'note_search', title: 'Search notes', access: 'read' },
    { name: 'note_add', title: 'Add a note', access: 'write' },
  ],
  storage: { volume: false, database: 'mongo' },
  egress: ['notes.example.org'],
  person_delete: true,
  setup_scope: 'person',
  setup_steps: [
    { id: 'login', note: { en: 'The notebook emails a sign-in code to this address.' } },
    { id: 'code', note: { en: 'Enter the code from the email, and your notebook password if you set one.' } },
  ],
  setup: [
    { key: 'login', label: { en: 'Email' }, type: 'text', required: true, step: 'login' },
    { key: 'code', label: { en: 'Code from the email' }, type: 'text', required: true, step: 'code' },
    { key: 'password', label: { en: 'Password (if you set one)' }, type: 'sealed', step: 'code' },
  ],
  setup_errors: {
    invalid_code: { en: "That code didn't work. Check the email and enter it again." },
    password_required: { en: 'Your notebook has a password: enter it with the code.' },
  },
}

/**
 * PAIRING has a setup code (CONTRACT.md "Setup codes"), personal like NOTES: a phone number, then a pairing code the
 * person types in the app on the phone. That step has only the code, so it waits: the mock app is linked on the third
 * read of the step (mocks/personal.ts pairingRead).
 */
export const PAIRING: Manifest = {
  contract: 1,
  id: 'pairing',
  name: 'Linked phone',
  description: 'Messages from the app on your phone, once it is linked with a pairing code.',
  version: '1.1.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'chat_list', title: 'List chats', access: 'read' },
    { name: 'message_send', title: 'Send a message', access: 'write' },
  ],
  storage: { volume: true },
  egress: ['phone.example.org'],
  person_delete: true,
  setup_scope: 'person',
  setup_steps: [
    { id: 'phone', note: { en: 'The phone number of the app to link.' } },
    { id: 'code', note: { en: 'On the phone, open the app, then Linked devices → Link with a code, and type this code.' } },
  ],
  setup: [
    { key: 'phone', label: { en: 'Phone number' }, type: 'text', required: true, step: 'phone', autocomplete: 'tel' },
    { key: 'pairing_code', label: { en: 'Pairing code' }, type: 'code', step: 'code', help: { en: 'It works for a few minutes. For a new one, start over.' } },
  ],
}

/**
 * CHORES is a module with a tab and pushes: a document with every feature (sections with a header and a footer, rows
 * with a subtitle, a detail, an emoji and a badge of each tone, a link and actions with and without a question).
 */
export const CHORES: Manifest = {
  contract: 1,
  id: 'chores',
  name: 'Home chores',
  description: 'Who does what around the house this week.',
  version: '1.0.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [
    { name: 'chore_list', title: 'Chore list', access: 'read' },
    { name: 'chore_done', title: 'Mark as done', access: 'write' },
  ],
  storage: { volume: false },
  notify: ['alert', 'call'],
  tab: { title: { en: 'Chores', pl: 'Obowiązki' }, icon: 'checklist' },
}

/**
 * BROWSER is a module with live sessions (CONTRACT.md "Live sessions"): its tab opens the screen of a session, the
 * viewer at /live/browser/<session> (mocks/live.ts plays the module's side of the WebSocket).
 */
export const BROWSER: Manifest = {
  contract: 1,
  id: 'browser',
  name: 'Browser',
  description: 'A browser your assistant drives, with a screen you can take over.',
  version: '1.0.0',
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [{ name: 'browser_open', title: 'Open a page', access: 'write' }],
  storage: { volume: false },
  notify: ['alert'],
  tab: { title: { en: 'Browser', ru: 'Браузер' }, icon: 'globe' },
}

/** KNOWN maps a repo to the manifest the mock deployer finds at its root. */
export const KNOWN: Record<string, Manifest> = {
  'github.com/example/school-module': SCHOOL,
  'github.com/example/photos-module': PHOTOS,
  'github.com/example/hello': HELLO,
  'github.com/example/notes-module': NOTES,
  'github.com/example/pairing-module': PAIRING,
}

/**
 * RELEASES are the release tags vX.Y.Z of the repos, the highest first, each at the commit of its version
 * (commitOf of the module and version): the school diary has an update to v1.5.0, the photo album runs its latest release, and
 * hello has no release tags (its branch main went on).
 */
export const RELEASES: Record<string, { tag: string; commit: string }[]> = {
  'github.com/example/school-module': [
    { tag: 'v1.5.0', commit: commitOf('school-1.5.0') },
    { tag: 'v1.4.0', commit: commitOf('school-1.4.0') },
    { tag: 'v1.3.2', commit: commitOf('school-1.3.2') },
  ],
  'github.com/example/photos-module': [
    { tag: 'v0.9.2', commit: commitOf('photos-0.9.2') },
    { tag: 'v0.9.1', commit: commitOf('photos-0.9.1') },
  ],
}

/** genericManifest is what an unknown repo "contains": one read tool, one secret, a non-fatal finding. */
export function genericManifest(repo: string): Manifest {
  const last = repo.split('/').pop() ?? 'module'
  const id = last.toLowerCase().replace(/[^a-z0-9-]/g, '-').replace(/^[^a-z]+/, '') || 'module'
  return {
    contract: 1,
    id: id.slice(0, 31),
    name: last.charAt(0).toUpperCase() + last.slice(1),
    description: `A module from ${repo}.`,
    version: '0.1.0',
    http: { port: 8080, health: '/healthz', mcp: '/mcp' },
    tools: [{ name: 'status', title: 'Status', access: 'read' }],
    storage: { volume: true },
    egress: ['api.example.com'],
    secrets: ['API_TOKEN'],
  }
}

function base(): Omit<MockState, 'scenario' | 'slow'> {
  const fam = 'acc_family'
  const friends = 'acc_kowalscy'
  const nowak = 'acc_nowak'
  return {
    session: 'per_alice',
    stepUpUntil: 0,
    accounts: [
      { id: fam, name: 'Our family', created_at: ago(40 * D) },
      { id: friends, name: 'The Browns', created_at: ago(12 * D) },
      { id: nowak, name: 'The Greens', created_at: ago(2 * H) },
    ],
    people: [
      { id: 'per_alice', account: fam, name: 'Alice', role: 'owner', superadmin: true, joined_at: ago(40 * D) },
      { id: 'per_bob', account: fam, name: 'Bob', role: 'member', superadmin: false, joined_at: ago(39 * D) },
      { id: 'per_marek', account: friends, name: 'Carlos', role: 'owner', superadmin: false, joined_at: ago(12 * D) },
      { id: 'per_ola', account: friends, name: 'Dana', role: 'member', superadmin: false, joined_at: ago(11 * D) },
      { id: 'per_kuba', account: friends, name: 'Eve', role: 'member', superadmin: false, joined_at: ago(9 * D) },
    ],
    invites: [
      { id: 'inv_grandma', token: 'member-ok', kind: 'member', account: fam, name: 'Grandma', expires_at: ahead(20 * H) },
      { id: 'inv_anna', token: 'owner-ok', kind: 'owner', account: nowak, name: 'Anna', expires_at: ahead(22 * H) },
      // The one-time links of docs/NATIVE.md: Alice's pending device link (passkeys page), and Bob's recovery link that
      // Alice made (his row on /account). Neither is a family invite: they have their own routes.
      { id: 'inv_device_alice', token: 'device-ok', kind: 'device', person: 'per_alice', name: 'Alice', created_at: ago(4 * H), expires_at: ahead(20 * H) },
      { id: 'inv_recovery_bob', token: 'recovery-ok', kind: 'recovery', account: fam, person: 'per_bob', name: 'Bob', issued_by: 'per_alice', created_at: ago(2 * H), expires_at: ahead(22 * H) },
    ],
    modules: [
      {
        id: 'school',
        repo: 'github.com/example/school-module',
        path: 'app',
        commit: commitOf('school-1.4.0'),
        prev_commit: commitOf('school-1.3.2'),
        state: 'running',
        deployed_at: ago(3 * D),
        visibility: { all: true, accounts: [] },
        manifest: SCHOOL,
      },
      {
        id: 'photos',
        repo: 'github.com/example/photos-module',
        path: '',
        commit: commitOf('photos-0.9.2'),
        state: 'running',
        deployed_at: ago(6 * D),
        visibility: { all: false, accounts: [fam] },
        manifest: PHOTOS,
      },
      {
        id: 'hello',
        repo: 'github.com/example/hello',
        path: '',
        commit: commitOf('hello-0.1.0'),
        state: 'stopped',
        deployed_at: ago(9 * D),
        visibility: { all: false, accounts: [] },
        manifest: HELLO,
      },
    ],
    switches: [
      { account: fam, module: 'school', enabled: true, set: { login: true, password: true }, healthy: true },
      // The photo album is kept to Alice and Bob; the school diary is open to the whole family.
      { account: fam, module: 'photos', enabled: true, set: { login: true, password: true }, healthy: true, access: { mode: 'selected', people: ['per_bob'] } },
      { account: friends, module: 'school', enabled: true, set: { login: true, password: true }, healthy: true },
      // "weather" is not deployed any more but its data was kept: it shows in /admin under "not installed".
      { account: friends, module: 'weather', enabled: true, set: {}, healthy: false },
      { account: nowak, module: 'weather', enabled: true, set: {}, healthy: false },
    ],
    grants: [
      { grant_id: 'grt_alice_school', account: fam, person: 'per_alice', module: 'school', assistant: 'chatgpt', client_name: 'ChatGPT', created_at: ago(3 * D), last_used_at: ago(25 * 60_000) },
      { grant_id: 'grt_bob_school', account: fam, person: 'per_bob', module: 'school', assistant: 'claude', client_name: 'Claude', created_at: ago(2 * D), last_used_at: ago(5 * H) },
      { grant_id: 'grt_alice_photos', account: fam, person: 'per_alice', module: 'photos', assistant: 'claude', client_name: 'Claude', created_at: ago(6 * D), last_used_at: ago(26 * H) },
    ],
    // A hub that has the bundle: nobody has saved a choice, so everyone's card shows what is set up, all ticked.
    bundles: [],
    passkeys: [
      { id: 'pk_iphone', person: 'per_alice', name: 'iPhone', created_at: ago(40 * D), last_used_at: ago(20 * 60_000), app: 'Family Hub AI' },
      { id: 'pk_mac', person: 'per_alice', name: 'MacBook Pro', created_at: ago(38 * D), last_used_at: ago(2 * D) },
      { id: 'pk_bob', person: 'per_bob', name: 'iPhone', created_at: ago(39 * D), last_used_at: ago(5 * H) },
    ],
    // Alice is also signed in on her iPhone, in the app and in Safari; this browser's own session is not listed here.
    sessions: [
      { id: 'ses_aliceapp22222222', person: 'per_alice', kind: 'app', client: 'Family Hub AI', platform: 'iPhone', created_at: ago(3 * D), last_seen_at: ago(40 * 60_000) },
      { id: 'ses_alicesafari22222', person: 'per_alice', kind: 'browser', client: 'Safari', platform: 'iPhone', created_at: ago(5 * D), last_seen_at: ago(6 * H) },
    ],
    txns: [
      // The ones the family meets every day: ChatGPT and Claude publish their clients (CIMD) and open the page themselves.
      { id: 'txn_school', module: 'school', assistant: 'chatgpt', client_name: 'ChatGPT', redirect_uri: 'https://chatgpt.com/connector_platform_oauth_redirect', state: 'st_school', client_kind: 'cimd', started_from: 'assistant' },
      { id: 'txn_photos', module: 'photos', assistant: 'claude', client_name: 'Claude', redirect_uri: 'https://claude.ai/api/mcp/auth_callback', state: 'st_photos', client_kind: 'cimd', started_from: 'assistant' },
      { id: 'txn_hello', module: 'hello', assistant: 'chatgpt', client_name: 'ChatGPT', redirect_uri: 'https://chatgpt.com/connector_platform_oauth_redirect', state: 'st_hello', client_kind: 'cimd', started_from: 'assistant' },
      // Alice has no Claude connection to the school diary yet: a new grant, so Allow asks for Face ID.
      // The bundle's consent: the services the person ticked, grouped by service (module "all").
      { id: 'txn_all', module: 'all', assistant: 'claude', client_name: 'Claude', redirect_uri: 'https://claude.ai/api/mcp/auth_callback', state: 'st_all', client_kind: 'cimd', started_from: 'assistant' },
      { id: 'txn_school_claude', module: 'school', assistant: 'claude', client_name: 'Claude', redirect_uri: 'https://claude.ai/api/mcp/auth_callback', state: 'st_school_claude', client_kind: 'cimd', started_from: 'assistant' },
      // Consent phishing: a self-registered client with a per-connector callback, opened from a link someone sent.
      { id: 'txn_phish', module: 'school', assistant: 'chatgpt', client_name: 'Diary Helper', redirect_uri: 'https://chatgpt.com/connector/oauth/c_7f3k2m9q', state: 'st_phish', client_kind: 'dcr', started_from: 'elsewhere' },
      // A consent link started in somebody else's browser: the transaction cookie does not match.
      { id: 'txn_foreign', module: 'photos', assistant: 'chatgpt', client_name: 'ChatGPT', redirect_uri: 'https://chatgpt.com/connector_platform_oauth_redirect', state: 'st_foreign', client_kind: 'cimd', started_from: 'unknown', foreign: true },
    ],
    jobs: [],
    audit: [
      { id: 'a0000000000000000000000a', at: ago(25 * 60_000), account: fam, actor: 'per_alice', action: 'auth.login', ip: '203.0.113.7' },
      { id: 'a00000000000000000000009', at: ago(5 * H), account: fam, actor: 'per_bob', action: 'oauth.grant.create', target: 'school', detail: { assistant: 'claude' }, ip: '203.0.113.9' },
      { id: 'a00000000000000000000008', at: ago(26 * H), account: fam, actor: 'per_alice', action: 'module.setup', target: 'photos' },
      { id: 'a00000000000000000000007', at: ago(3 * D), actor: 'per_alice', action: 'module.deploy', target: 'school', detail: { commit: commitOf('school-1.4.0').slice(0, 12) } },
      { id: 'a00000000000000000000006', at: ago(6 * D), actor: 'per_alice', action: 'module.deploy', target: 'photos' },
      { id: 'a00000000000000000000005', at: ago(12 * D), actor: 'per_alice', action: 'account.create', target: friends },
      { id: 'a00000000000000000000004', at: ago(39 * D), account: fam, actor: 'per_bob', action: 'auth.join' },
      { id: 'a00000000000000000000003', at: ago(40 * D), account: fam, actor: 'per_alice', action: 'auth.register' },
      { id: 'a00000000000000000000002', at: ago(40 * D), action: 'admin.setup-link' },
    ],
    // Exact repos with refs: `repo@ref,ref`; no `@` means the default branch only.
    allowlist: [
      'github.com/example/school-module@main,stable',
      'github.com/example/photos-module@main,stable',
      'github.com/example/hello@main',
      'github.com/example/weather-mcp@main',
      'github.com/example/broken-module@main',
    ],
    personal: [],
    alerts: [],
    telegram: { chat_id: '', token: '' },
    watched: [],
    seq: 100,
  }
}

export function seed(scenario: Scenario, slow: boolean): MockState {
  const s: MockState = { scenario, slow, ...base() }
  switch (scenario) {
    case 'default':
      break
    case 'generic':
    case 'generic-calm': {
      // The mock-ups' names: the family and its neighbours in Russian, the module on and pinned for the family.
      const names: Record<string, string> = { acc_family: 'Наша семья', acc_kowalscy: 'Брауны', acc_nowak: 'Грины' }
      s.accounts = s.accounts.map((a) => ({ ...a, name: names[a.id] ?? a.name }))
      s.modules.push({ id: 'browser', repo: 'github.com/example/browser-module', path: '', commit: commitOf('browser-0.1.0'), state: 'running', deployed_at: ago(D), visibility: { all: true, accounts: [] }, manifest: GENERIC })
      s.allowlist.push('github.com/example/browser-module@main')
      s.switches.push({ account: 'acc_family', module: 'browser', enabled: true, set: {}, healthy: true })
      s.pins = { browser: true }
      s.generic = seedGeneric(scenario === 'generic-calm')
      break
    }
    case 'resources':
    case 'resources-alert': {
      // «Ресурсы» as on the production server: its modules, the families and the superadmin in Russian.
      const names: Record<string, string> = { acc_family: 'Наша семья', acc_kowalscy: 'Брауны', acc_nowak: 'Грины' }
      s.accounts = s.accounts.map((a) => ({ ...a, name: names[a.id] ?? a.name }))
      s.people = s.people.map((p) => (p.id === 'per_alice' ? { ...p, name: 'Роман' } : p))
      s.modules = PRODUCTION_MODULES.map((m) => productionModule(m.id, m.name, commitOf(`${m.id}-1.0.0`), ago(13 * H)))
      s.switches = PRODUCTION_MODULES.map((m) => ({ account: 'acc_family', module: m.id, enabled: true, set: {}, healthy: true }))
      s.grants = []
      s.allowlist = PRODUCTION_MODULES.map((m) => `github.com/example/${m.id}@main`)
      // The browser's session at 94 % of its limit for minutes: the alert is on.
      if (scenario === 'resources-alert') {
        s.alerts = [{ kind: 'memory', module: 'browser', role: 'worker', container: 'fh-mod-browser.w-7f3a', percent: 94, since: ago(6 * 60_000) }]
      }
      break
    }
    case 'member':
      s.session = 'per_bob'
      break
    case 'last-owner':
      // Carlos, the only owner of The Browns and not the superadmin: he may delete the family, not leave it.
      s.session = 'per_marek'
      break
    case 'signed-out':
      s.session = null
      break
    case 'not-set-up':
      s.session = null
      s.accounts = []
      s.people = []
      s.passkeys = []
      s.sessions = []
      s.grants = []
      s.switches = []
      s.audit = s.audit.filter((a) => a.action === 'admin.setup-link')
      s.invites = [{ id: 'inv_setup', token: 'setup-ok', kind: 'setup', name: '', expires_at: ahead(15 * 60_000) }]
      s.modules = s.modules.filter((m) => m.id !== 'hello').map((m) => ({ ...m, visibility: { all: true, accounts: [] } }))
      break
    case 'fresh':
      s.accounts = s.accounts.filter((a) => a.id === 'acc_family')
      s.people = s.people.filter((p) => p.id === 'per_alice')
      s.invites = []
      s.modules = []
      s.switches = []
      s.grants = []
      s.audit = s.audit.filter((a) => a.action.startsWith('auth.') || a.action.startsWith('admin.'))
      break
    case 'trouble':
      s.switches = s.switches.map((x) =>
        x.account !== 'acc_family' ? x : x.module === 'school' ? { ...x, set: {}, healthy: false, error: 'invalid_credentials' } : { ...x, healthy: false },
      )
      s.modules = s.modules.map((m) => (m.id === 'hello' ? { ...m, state: 'failed' } : m))
      // The school diary has not worked for the Kowalskis for 40 minutes; the Telegram message went out.
      s.alerts = [{ kind: 'module', module: 'school', account: 'acc_kowalscy', since: ago(40 * 60_000) }]
      s.telegram = { chat_id: '-1001234567890', token: 'set' }
      s.watched = ['school']
      break
    case 'delete-fails':
      s.failDeleteOnce = 'school'
      break
    case 'delete-kept':
      s.switches.push({ account: 'acc_family', module: 'weather', enabled: true, set: {}, healthy: false })
      break
    case 'personal':
    case 'personal-member':
    case 'personal-off':
    case 'personal-off-owner':
    case 'personal-hidden': {
      // A personal service on for the family: Bob has set up his own notebook, Alice not yet.
      const notes: MModule = {
        id: 'notes',
        repo: 'github.com/example/notes-module',
        path: '',
        commit: commitOf('notes-0.3.0'),
        state: 'running',
        deployed_at: ago(D),
        visibility: { all: false, accounts: ['acc_family'] },
        manifest: NOTES,
      }
      const on: MSwitch = { account: 'acc_family', module: 'notes', enabled: true, set: {}, healthy: true }
      s.modules.push(notes)
      s.allowlist.push('github.com/example/notes-module@main')
      s.switches.push(on)
      s.personal = [{ account: 'acc_family', person: 'per_bob', module: 'notes', set: { login: true }, configured: true }]
      if (scenario === 'personal-member' || scenario === 'personal-off') s.session = 'per_bob'
      // Then switched off for the family, or hidden from it by the superadmin, while people are still signed in to it:
      // they may only sign out. In the owner's two, Alice is signed in too.
      if (scenario === 'personal-off' || scenario === 'personal-off-owner') on.enabled = false
      if (scenario === 'personal-hidden') notes.visibility = { all: false, accounts: [] }
      if (scenario === 'personal-off-owner' || scenario === 'personal-hidden') {
        s.personal.push({ account: 'acc_family', person: 'per_alice', module: 'notes', set: { login: true }, configured: true })
      }
      break
    }
    case 'setup-code': {
      // A personal service with a setup code, nobody linked yet, and the notes (no setup fields) on for the family.
      const fam = 'acc_family'
      s.modules = s.modules.map((m) => (m.id === 'hello' ? { ...m, state: 'running', visibility: { all: false, accounts: [fam] } } : m))
      s.switches.push({ account: fam, module: 'hello', enabled: true, set: {}, healthy: true })
      s.modules.push({
        id: 'pairing',
        repo: 'github.com/example/pairing-module',
        path: '',
        commit: commitOf('pairing-1.1.0'),
        state: 'running',
        deployed_at: ago(D),
        visibility: { all: false, accounts: [fam] },
        manifest: PAIRING,
      })
      s.allowlist.push('github.com/example/pairing-module@main')
      s.switches.push({ account: fam, module: 'pairing', enabled: true, set: {}, healthy: true })
      s.personal = []
      break
    }
    case 'bundle':
    case 'bundle-member':
    case 'bundle-clean':
    case 'bundle-empty':
    case 'bundle-old-hub':
    case 'bundle-recovery': {
      // The family's card shows three services: the school diary (set up, ticked), the photo album (ticked, but its login
      // was lost, so it needs setting up) and the notes (running and set up since the last save: new, so unticked).
      // "bundle-member" is Bob, who has never saved: his card shows what is set up, all ticked. "bundle-old-hub" has no bundle.
      const fam = 'acc_family'
      s.modules = s.modules.map((m) => (m.id === 'hello' ? { ...m, state: 'running', visibility: { all: false, accounts: [fam] } } : m))
      s.switches = s.switches.map((x) => (x.account === fam && x.module === 'photos' ? { ...x, access: { mode: 'all' as const }, set: {} } : x))
      s.switches.push({ account: fam, module: 'hello', enabled: true, set: {}, healthy: true })
      if (scenario === 'bundle') s.bundles = [{ account: fam, person: 'per_alice', modules: ['photos', 'school'], seen: ['photos', 'school'] }]
      // Alice's Claude is connected to the bundle (resource "all"); the connections list shows it as «Family Hub».
      if (scenario === 'bundle') s.grants.push({ grant_id: 'grt_alice_all', account: fam, person: 'per_alice', module: 'all', assistant: 'claude', client_name: 'Claude', created_at: ago(D), last_used_at: ago(H) })
      // "bundle-recovery": Bob's recovery link is open (the signed-out page) and his Claude is on the bundle as well as on the school diary.
      if (scenario === 'bundle-recovery') {
        s.session = null
        s.grants.push({ grant_id: 'grt_bob_all', account: fam, person: 'per_bob', module: 'all', assistant: 'claude', client_name: 'Claude', created_at: ago(D), last_used_at: ago(H) })
      }
      if (scenario === 'bundle-member') s.session = 'per_bob'
      // "bundle-clean": the services are not connected on their own (no «also connected separately» callout), the bundle is not either.
      // "bundle-empty": the same, and Alice ticked nothing.
      if (scenario === 'bundle-clean' || scenario === 'bundle-empty') {
        s.grants = s.grants.filter((g) => g.person !== 'per_alice')
        s.bundles = [{ account: fam, person: 'per_alice', modules: scenario === 'bundle-empty' ? [] : ['photos', 'school'], seen: ['photos', 'school'] }]
      }
      if (scenario === 'bundle-old-hub') delete s.bundles
      break
    }
    case 'live': {
      // A module with a live session for Alice: its tab opens the screen; /live/browser/<session> shows it.
      s.modules.push({
        id: 'browser',
        repo: 'github.com/example/browser-module',
        path: '',
        commit: commitOf('browser-1.0.0'),
        state: 'running',
        deployed_at: ago(D),
        visibility: { all: false, accounts: ['acc_family'] },
        manifest: BROWSER,
      })
      s.allowlist.push('github.com/example/browser-module@main')
      s.switches.push({ account: 'acc_family', module: 'browser', enabled: true, set: {}, healthy: true })
      s.pins = { browser: true }
      break
    }
    case 'tabs':
    case 'tabs-member':
    case 'tabs-unpinned':
    case 'tabs-old-hub':
    case 'tabs-forms':
    case 'tabs-pages':
    case 'tabs-polish':
    case 'confirms':
    case 'demo': {
      // A module with a tab and pushes on for the family, a second one that only banners, and the viewer's two devices.
      s.modules.push({
        id: 'chores',
        repo: 'github.com/example/chores-module',
        path: '',
        commit: commitOf('chores-1.0.0'),
        state: 'running',
        deployed_at: ago(D),
        visibility: { all: false, accounts: ['acc_family'] },
        manifest: CHORES,
      })
      s.allowlist.push('github.com/example/chores-module@main')
      s.switches.push({ account: 'acc_family', module: 'chores', enabled: true, set: {}, healthy: true })
      s.modules = s.modules.map((m) => (m.id === 'photos' ? { ...m, manifest: { ...PHOTOS, notify: ['alert'] } } : m))
      s.chores = { done: [], gone: [], later: [], ...(scenario === 'tabs-forms' && { forms: { added: [], renamed: {}, expired: false, seq: 0 } }), ...((scenario === 'tabs-pages' || scenario === 'tabs-polish' || scenario === 'demo') && { pages: { done: [], gone: [], snoozed: [], edits: {}, added: [], seq: 0, ...(scenario === 'tabs-polish' && { polish: true }) } }) }
      s.notify = {
        push: true,
        devices: [
          {
            id: 'dev_iphone_0123456789',
            platform: 'ios',
            name: 'iPhone',
            ring: true,
            alerts: true,
            created_at: ago(9 * D),
            last_used_at: ago(20 * 60_000),
            ...(scenario === 'confirms' && { keys: { sign: 'YWKM KTLR HZN7 PWC2', agree: 'B3DF 6SAX B3X2 OPHT', set_at: ago(2 * D) } }),
          },
          { id: 'dev_watch_0123456789a', platform: 'watchos', name: 'Apple Watch', ring: true, alerts: false, created_at: ago(9 * D), last_used_at: ago(3 * H) },
        ],
        switches: {},
        tests: [],
      }
      // The tab is pinned, except in "tabs-unpinned" (a pin never set is off); "tabs-old-hub" has no pins at all.
      if (scenario !== 'tabs-old-hub') s.pins = scenario === 'tabs-unpinned' ? {} : { chores: true }
      if (scenario === 'tabs-member') s.session = 'per_bob'
      if (scenario === 'confirms' || scenario === 'demo') {
        // Three questions of the chores module for Alice (the viewer): one the web may approve, one that needs the phone, one
        // that names a receiver; and one of Bob's, which she never sees.
        const open = (id: string, over: Partial<MConfirm>): MConfirm => ({
          id,
          module: 'chores',
          module_name: 'Chores',
          title: 'Hand over the chores?',
          lines: [],
          requires: 'any',
          created_at: ago(30_000),
          expires_at: ahead(5 * 60_000),
          web: true,
          person: 'per_alice',
          ...over,
        })
        s.confirms = [
          open('ntf_web', { title: 'Hand over the chores?', lines: ['To: Bob', 'Until: Sunday'], code: '4821' }),
          open('ntf_phone', { title: 'Show the door code?', lines: ['Door: Front'], requires: 'device', web: false, code: 'K7QX', created_at: ago(20_000), expires_at: ahead(4 * 60_000) }),
          open('ntf_receiver', {
            title: 'Log in to example.com?',
            lines: ['Site: https://login.example.com'],
            requires: 'device',
            web: false,
            created_at: ago(10_000),
            expires_at: ahead(2 * 60_000),
            receiver: { name: 'Mac (Agent)', fingerprint: 'YWKM KTLR HZN7 PWC2' },
          }),
          open('ntf_bob', { title: 'Secret of Bob', person: 'per_bob' }),
        ]
      }
      break
    }
  }
  return scenario === 'demo' ? applyDemo(s) : s
}
