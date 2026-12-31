// Wire types of Family Hub's own JSON API: a family's modules on GET /api/account, a module's setup and status
// and the deployer's (deployapi). The gatekeeper's types (auth, account, consent, superadmin) come
// from @devxpro/mcp-gatekeeper-ui. Times are RFC 3339 strings. Go encodes empty slices as null, so every list a Go
// struct sends may be null.

import type { Account } from '@devxpro/mcp-gatekeeper-ui'
import type { ResourceAlert } from './resources'
import type { ModuleTab } from './tabs'

// ---------------------------------------------------------------- account

/** contract.SetupScope*: "account" (the default, also when absent) or "person" (every person has their own setup) */
export type SetupScope = 'account' | 'person'

/** contract.SetupStep: a step of a stepped setup form and the static note above its fields (language → text). */
export interface SetupStep {
  id: string
  note?: Record<string, string> | null
}

/** Who may use a module (the owner always may): the whole family, or the owner and the listed people. */
export interface ModuleAccess {
  mode: 'all' | 'selected'
  /** person ids, sorted, never the owner's; only with mode "selected" */
  people?: string[]
}

export interface AccountModule {
  id: string
  name: string
  description: string
  enabled: boolean
  /** the family's setup; meaningless for a personal setup (setup_scope "person"), whose state is each person's own */
  configured: boolean
  healthy: boolean
  mcp_url: string
  setup_scope?: SetupScope
  /** the manifest's setup steps, in order */
  setup_steps?: SetupStep[] | null
  /** the manifest's texts for the module's setup error codes: code → language → text */
  setup_errors?: Record<string, Record<string, string>> | null
  /** the manifest's tab (label per language and icon), only when the module declares one (lib/tabs.ts) */
  tab?: ModuleTab
  /** who may use the module: sent to the owner only, and only by a hub that knows module access */
  access?: ModuleAccess
  /**
   * the manifest has at least one setup field; false: no Setup row and never "Needs setup". A hub that predates it
   * sends none, and then every service keeps its Setup row as before.
   */
  has_setup?: boolean
  /**
   * not sent by the API: the name the pages show, the tab's in the viewer's language (lib/setup.ts serviceCards), while
   * `name` stays the manifest's, the connector's (the gatekeeper's Resource.title)
   */
  title?: string
}

/**
 * GET /api/account "leaving": a module with a personal setup that is switched off for the account, or hidden from it,
 * while the viewer's own setup of it is still connected. The viewer may only sign out of it.
 */
export interface LeavingModule {
  id: string
  name: string
  /** hidden from the account by the superadmin, rather than switched off by the owner */
  hidden: boolean
}

/** One service on the bundle's card (GET /api/account/bundle): ticked or not, new since the last save, or in need of setup. */
export interface BundleModule {
  id: string
  name: string
  /** the icon's content hash, as GET /api/account/icons gives it; absent without an icon */
  icon?: string
  selected: boolean
  new?: boolean
  needs_setup?: boolean
}

/**
 * GET /api/account/bundle: the person's card of the one connector that carries the services they tick. `modules` is
 * what they may put in it (never null); `mcp_url` and `name` are the connector's own.
 */
export interface AccountBundle {
  name: string
  mcp_url: string
  saved: boolean
  modules: BundleModule[]
}

/** GET /api/account: the gatekeeper's account with the family's modules. */
export interface FHAccount extends Account {
  modules: AccountModule[] | null
  /** always sent by the hub */
  leaving?: LeavingModule[] | null
  /**
   * person id → palette index (0-7) of the family's people, in the order they joined: what a screen outside a tab
   * document uses for a member's colour. Absent on a hub that predates it. (The web draws people's circles only in
   * tab documents, pages and forms, where the hub sets `color` itself.)
   */
  people_colors?: Record<string, number>
}

/** A setup label is the module's map of language → text; a plain string is accepted too. */
export type Label = string | Record<string, string>

/**
 * A setup field's type; a sealed one is encrypted in the browser to the module's key (SetupState.key); a code one is
 * not typed: the module shows its value (SetupState.codes), and its key is never sent.
 */
export type SetupFieldType = 'text' | 'secret' | 'sealed' | 'code'

export interface SetupField {
  key: string
  label: Label
  /** a SetupFieldType, or a type of a newer contract that this client does not draw (lib/forms.ts setupFieldKnown) */
  type: string
  required: boolean
  set: boolean
  /** the id of the step the field belongs to, when the module declares setup_steps */
  step?: string
  /** an HTML autocomplete token of docs/snippets/autocomplete.json, put on the input as it is */
  autocomplete?: string
  /** where a sealed value goes: absent or "module" (the module's key); any other value is a newer contract's */
  seal?: string
  /** one line under the input, per language (the hub sends it as it is) */
  help?: Label
}

/** contract.SealKey: the module's public key for sealed fields, RSA 3072 (e = 65537) as base64 of the DER SPKI. */
export interface SealKey {
  kid: string
  alg: string
  spki: string
}

/**
 * GET and PUT /api/account/modules/{id}/setup. The fields after error come only for a module that declares steps or
 * sealed fields; note and error_text repeat the manifest's texts that the module's setup_steps and setup_errors hold.
 */
export interface SetupState {
  fields: SetupField[] | null
  configured: boolean
  error?: string
  /** the id of the step to show; the hub names the first when the module names none */
  step?: string
  /** the module's key for sealed values, while the current step has a sealed field */
  key?: SealKey | null
  /** the manifest's note of step */
  note?: Record<string, string> | null
  /** the manifest's text of error */
  error_text?: Record<string, string> | null
  /** the values of the current step's code fields (key → code, contract.ValidSetupCode); never sent back */
  codes?: Record<string, string> | null
}

/** GET /api/account/modules/{id}/status (contract.Status) */
export interface ModuleStatus {
  configured: boolean
  healthy: boolean
  detail?: string
}

// ---------------------------------------------------------------- superadmin: the deployer (deployapi)

export type ModuleState = 'deploying' | 'running' | 'stopped' | 'failed'

export interface Visibility {
  all: boolean
  accounts: string[] | null
}

/** GET /api/admin/modules */
export interface AdminModule {
  id: string
  name: string
  version: string
  repo: string
  path: string
  commit: string
  /** the release tag vX.Y.Z the running version was deployed by */
  tag?: string
  state: ModuleState
  deployed_at: string
  visibility: Visibility
  /** a count of accounts, or their ids */
  enabled_in: number | string[] | null
  /** the secret names the deployed version's manifest declares, never the values */
  secrets?: string[]
  /** the deployed version's manifest declares workers: only then is there a sessions admin to ask for */
  workers?: boolean
  /** the manifest's tab title per language, for a module with a tab: its name as the tab shows it (adminName) */
  title?: Record<string, string>
}

export interface ManifestTool {
  name: string
  title: string
  description?: string
  access: 'read' | 'write'
}

export interface ManifestSetupField {
  key: string
  label: Record<string, string>
  type: SetupFieldType
  required?: boolean
  step?: string
  help?: Record<string, string>
  autocomplete?: string
}

/** contract.Manifest as JSON */
export interface Manifest {
  contract: number
  id: string
  name: string
  description: string
  version: string
  http: { port: number; health: string; mcp: string }
  tools: ManifestTool[] | null
  processes?: Record<string, { command: string[] }> | null
  storage: { volume: boolean; database?: string }
  egress?: string[] | null
  setup?: ManifestSetupField[] | null
  setup_scope?: SetupScope
  setup_steps?: SetupStep[] | null
  setup_errors?: Record<string, Record<string, string>> | null
  person_delete?: boolean
  /** the kinds of pushes the module sends: alert, call */
  notify?: ('alert' | 'call')[] | null
  tab?: ModuleTab | null
  secrets?: string[] | null
  limits?: { memory?: string; cpus?: number; pids?: number }
}

export interface Problem {
  code: string
  message: string
  fatal: boolean
}

/** POST /api/admin/modules/plan (deployapi.PlanResponse) */
export interface PlanResponse {
  allowed: boolean
  commit: string
  /** the ref, when it is a release tag vX.Y.Z: a deploy of the commit names it again */
  tag?: string
  manifest: Manifest
  problems: Problem[] | null
}

/** update, latest, no_releases (the repo has no release tags) or unknown (the deployer could not read the repo) */
export type ReleaseState = 'update' | 'latest' | 'no_releases' | 'unknown'

/** deployapi.ReleaseRef: one version of a module in a release check */
export interface ReleaseRef {
  commit: string
  /** the release tag vX.Y.Z at the commit */
  tag?: string
  /** the installed manifest's version, or X.Y.Z of a release */
  version?: string
  /** the allowed branch whose head the commit is, for a repo without release tags */
  branch?: string
  /** the release's page on GitHub */
  url?: string
}

/** GET /api/admin/modules/{id}/release (deployapi.Release) */
export interface ModuleRelease {
  module: string
  state: ReleaseState
  update: boolean
  installed: ReleaseRef
  latest?: ReleaseRef | null
  message?: string
  checked_at?: string
}

export interface JobStep {
  name: string
  state: string
  detail?: string
}

export type JobState = 'queued' | 'running' | 'succeeded' | 'failed'

/** deployapi.Job */
export interface Job {
  id: string
  module: string
  kind: string
  state: JobState
  steps: JobStep[] | null
  log_tail: string
  started_at: string
  finished_at?: string
}

/** GET /api/admin/allowlist */
export interface Allowlist {
  patterns: string[] | null
}

// ---------------------------------------------------------------- superadmin: the admin alerts (internal/alerts)

/** GET /api/admin/alerts, kind `module`: a module unhealthy for a family (account) or, without one, not answering at all. */
export interface ModuleAlert {
  kind: 'module'
  module: string
  account?: string
  since: string
}

/** GET /api/admin/alerts: a module's alert, or a resource alert (a container near its memory limit, a full disk). */
export type AdminAlert = ModuleAlert | ResourceAlert

/** GET and PUT /api/admin/alerts/telegram: never the token, only whether one is set; and the watched modules. */
export interface TelegramSettings {
  chat_id: string
  token_set: boolean
  /** the module ids the hub checks for the alerts, sorted; none until the superadmin picks them */
  watched: string[]
}

/** One worker of GET /api/admin/modules/{id}/workers: the family's and the person's names, never their ids. */
export interface AdminWorker {
  id: string
  worker: string
  /** "" when the family is gone */
  family: string
  /** "" when the person is gone */
  person: string
  /** the person's people-palette index in their own family's order; null when gone, absent on an older hub */
  color?: number | null
  since: string
  state: 'starting' | 'running' | 'stopping'
  /** RFC 3339 while the module holds the worker open into the future, else null (display only) */
  hold_until?: string | null
}

/** GET /api/admin/modules/{id}/workers (and the answer of its PUT): the limit and the max of the module's first kind. */
export interface AdminWorkers {
  limit: number
  max: number
  workers: AdminWorker[] | null
  kinds: { worker: string; limit: number; max: number; running: number }[] | null
}
