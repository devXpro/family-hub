// A module's setup as the connect page and the setup sheet read it (DESIGN.md §8.4): its scope, its steps and the
// words for its setup error codes. Every text comes from the manifest or the hub's strings, never from what a module
// answers at runtime.

import { ApiError, label, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import type { TFunction } from 'i18next'
import { tabLabel } from './tabs'
import type { AccountModule, FHAccount, LeavingModule, SetupField, SetupState, SetupStep } from './types'

/** isPersonal: every person of the family has their own setup of m (setup_scope "person"), members included. */
export function isPersonal(m: Pick<AccountModule, 'setup_scope'>) {
  return m.setup_scope === 'person'
}

/**
 * A card of /connect: one of the family's modules, with `leaving` while the viewer is still signed in to its personal
 * setup though it is switched off (the owner's card of it), or a bare one.
 */
export type ServiceCard = (AccountModule & { leaving?: LeavingModule; bare?: undefined }) | BareCard

/**
 * BareCard is a personal service the account does not list, a member's switched-off one or one hidden from the family,
 * that the viewer is still signed in to: the name, why it is gone and "Sign out", nothing else. The gatekeeper's page
 * shows it to a member too (listed), without the card's body, as it does every card that is off.
 */
export interface BareCard {
  bare: true
  id: string
  name: string
  mcp_url: ''
  enabled: false
  listed: true
  setup_scope: 'person'
  leaving: LeavingModule
}

/**
 * serviceCards are the cards of /connect for account a: its modules, then the bare cards of what it no longer lists. A
 * module with a tab is titled as its tab is, in language lang (the admin pages' adminName), and keeps its manifest
 * name: that is the connector's name in Claude's add dialog, and Claude warns on each tool approval when it is not
 * ASCII.
 */
export function serviceCards(a: FHAccount, lang: string): ServiceCard[] {
  const modules = a.modules ?? []
  const leaving = a.leaving ?? []
  return [
    ...modules.map((m) => {
      const l = leaving.find((x) => x.id === m.id)
      const label = m.tab ? tabLabel(m.tab, lang) : ''
      const titled = label ? { ...m, title: label } : m
      return l ? { ...titled, leaving: l } : titled
    }),
    ...leaving
      .filter((l) => !modules.some((m) => m.id === l.id))
      .map((l): BareCard => ({ bare: true, id: l.id, name: l.name, mcp_url: '', enabled: false, listed: true, setup_scope: 'person', leaving: l })),
  ]
}

/** StepAt is the step a stepped setup form shows, and where it stands among the module's steps. */
export interface StepAt {
  step: SetupStep
  index: number
  total: number
}

/** stepOf is the step to show: the one the module names, else the first; undefined for a form without steps. */
export function stepOf(m: Pick<AccountModule, 'setup_steps'>, state: Pick<SetupState, 'step'>): StepAt | undefined {
  const steps = m.setup_steps ?? []
  if (steps.length === 0) return undefined
  const index = Math.max(0, steps.findIndex((s) => s.id === state.step))
  return { step: steps[index], index, total: steps.length }
}

/** stepFields are the fields the sheet shows: the current step's, or every field of a setup without steps. */
export function stepFields(m: Pick<AccountModule, 'setup_steps'>, state: Pick<SetupState, 'step' | 'fields'>): SetupField[] {
  const at = stepOf(m, state)
  return (state.fields ?? []).filter((f) => !at || f.step === at.step.id)
}

/** isCode: a field of type `code` is not typed, the module shows its value; its key is never sent. */
export const isCode = (f: Pick<SetupField, 'type'>) => f.type === 'code'

/** clearKeys are the keys a reset, a sign-out or "start over" sends empty: every setup field but the code fields. */
export const clearKeys = (fields: SetupField[]) => fields.filter((f) => !isCode(f)).map((f) => f.key)

/** SETUP_WAIT_MS is how often an open waiting step reads the setup again (contract.SetupWaitSeconds). */
export const SETUP_WAIT_MS = 3_000

/** RETRY_AFTER_MAX_MS bounds a 429's Retry-After: a waiting step reads again within a minute, whatever a proxy says. */
export const RETRY_AFTER_MAX_MS = 60_000

/** SETUP_WAIT_FAILS is how many reads in a row may fail (a 429 aside) before a waiting step stops reading by itself. */
export const SETUP_WAIT_FAILS = 5

/** SETUP_CODE is a code the sheet may show (contract.ValidSetupCode): 1..32 of A-Z, 0-9 and "-", not at either end. */
const SETUP_CODE = /^[A-Z0-9](?:[A-Z0-9-]{0,30}[A-Z0-9])?$/

/**
 * codeOf is the code of field key in a setup answer: the answer's own entry (never one an object inherits, such as
 * `constructor`), and only one the hub itself would let through; anything else is no code.
 */
export function codeOf(state: Pick<SetupState, 'codes'>, key: string): string | undefined {
  const codes = state.codes
  if (!codes || !Object.hasOwn(codes, key)) return undefined
  const code: unknown = codes[key]
  return typeof code === 'string' && SETUP_CODE.test(code) ? code : undefined
}

/**
 * waiting: the step to show has only code fields, so it waits for something outside the hub (the person types the code
 * on another device); a finished setup waits for nothing.
 */
export function waiting(m: Pick<AccountModule, 'setup_steps'>, state: Pick<SetupState, 'step' | 'fields' | 'configured' | 'error'>) {
  if (state.configured && !state.error) return false
  const fields = stepFields(m, state)
  return fields.length > 0 && fields.every(isCode)
}

/** turnedAway: a read the hub's limit turned away (429 rate_limited), which is no error for a waiting step. */
export const turnedAway = (error: unknown) => error instanceof ApiError && error.status === 429

/**
 * waitMs is when an open waiting step reads the setup again: SETUP_WAIT_MS, or after the hub's Retry-After (at most a
 * minute) when the last read was turned away; false for any other step, and once `failures` reads in a row failed
 * otherwise (SETUP_WAIT_FAILS): the sheet then says so and reads again only when asked.
 */
export function waitMs(m: Pick<AccountModule, 'setup_steps'>, state: SetupState | undefined, error: Error | null, failures = 0): number | false {
  if (!state || !waiting(m, state)) return false
  if (turnedAway(error)) {
    const after = (error as ApiError).retryAfter
    return after ? Math.min(RETRY_AFTER_MAX_MS, Math.max(SETUP_WAIT_MS, after * 1000)) : SETUP_WAIT_MS
  }
  return failures >= SETUP_WAIT_FAILS ? false : SETUP_WAIT_MS
}

/** hasSetup: the module has setup fields; a hub that predates `has_setup` is taken to have them, as before. */
export const hasSetup = (m: Pick<AccountModule, 'has_setup'>) => m.has_setup !== false

/**
 * setupErrorText words a setup error code: the manifest's text for it (given, as a setup state brings it, else the
 * module's setup_errors), else the hub's own, else the generic one.
 */
export function setupErrorText(
  m: Pick<AccountModule, 'setup_errors'>,
  code: string,
  lang: Lang,
  t: TFunction,
  vars: Record<string, string> = {},
  given?: Record<string, string> | null,
) {
  return label(given ?? m.setup_errors?.[code] ?? undefined, lang) || t(`setup.error.${code}`, { ...vars, defaultValue: t('setup.error.generic') })
}
