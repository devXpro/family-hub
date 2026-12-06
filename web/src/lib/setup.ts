// A module's setup as the connect page and the setup sheet read it (DESIGN.md §8.4): its scope, its steps and the
// words for its setup error codes. Every text comes from the manifest or the hub's strings, never from what a module
// answers at runtime.

import { label, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import type { TFunction } from 'i18next'
import type { AccountModule, SetupState, SetupStep } from './types'

/** isPersonal: every person of the family has their own setup of m (setup_scope "person"), members included. */
export function isPersonal(m: Pick<AccountModule, 'setup_scope'>) {
  return m.setup_scope === 'person'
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
