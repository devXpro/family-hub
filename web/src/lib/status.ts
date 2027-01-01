// The glossary of DESIGN.md §10: technical states → a colour (tone) and an i18n key for the words. The tones and
// their classes are @devxpro/mcp-gatekeeper-ui's.

import type { Tone } from '@devxpro/mcp-gatekeeper-ui'
import { hasSetup, isPersonal } from './setup'
import type { AccountModule, Job, JobStep, ModuleState } from './types'
import type { SetupState } from './types'

/** ServiceLook is how a family sees one of its services on /connect. */
export type ServiceLook = 'off' | 'setup' | 'down' | 'ok'

/** serviceLook: a module without setup fields (`has_setup` false) never needs setting up, whatever `configured` says. */
export function serviceLook(m: Pick<AccountModule, 'enabled' | 'configured' | 'healthy' | 'has_setup'>): ServiceLook {
  if (!m.enabled) return 'off'
  if (!m.configured && hasSetup(m)) return 'setup'
  if (!m.healthy) return 'down'
  return 'ok'
}

/** asksSetup: a card of m shows the viewer's own setup (a personal service that is on and has setup fields). */
export const asksSetup = (m: AccountModule) => isPersonal(m) && m.enabled && hasSetup(m)

/** lookOf is how the viewer sees service m; `own` is their own setup of a personal one, undefined when it is not known. */
export function lookOf(m: AccountModule, own: SetupState | undefined): ServiceLook | undefined {
  if (!asksSetup(m)) return serviceLook(m)
  return own && serviceLook({ ...m, configured: own.configured })
}

/** asksStatus: the card says why m is not well. */
export const asksStatus = (m: AccountModule, own: SetupState | undefined) => {
  const look = lookOf(m, own)
  return m.enabled && !!look && look !== 'ok'
}

/**
 * needsAttention: service m marks "Services" for the viewer when it is on and unwell, or, to the owner, when the
 * family's setup is not done. A personal setup has no family-wide "configured": such a service marks it only when
 * down; one without setup fields never for its setup.
 */
export function needsAttention(m: AccountModule, owner: boolean) {
  if (!m.enabled) return false
  if (isPersonal(m)) return !m.healthy
  const look = serviceLook(m)
  return (owner && look === 'setup') || look === 'down'
}

const SERVICE_TONE: Record<ServiceLook, Tone> = { off: 'gray', setup: 'warning', down: 'danger', ok: 'success' }

export function serviceTone(look: ServiceLook): Tone {
  return SERVICE_TONE[look]
}

const MODULE_TONE: Record<ModuleState, Tone> = { deploying: 'warning', running: 'success', stopped: 'gray', failed: 'danger' }

export function moduleTone(s: ModuleState): Tone {
  return MODULE_TONE[s] ?? 'gray'
}

export type StepState = 'pending' | 'running' | 'done' | 'failed'

/**
 * stepStates maps a job's steps onto the StepList states. The deployer's step words are free-form, so anything that
 * means finished counts as done. A failed job whose steps name no failure failed at its first unfinished step; a
 * running job whose steps name no running step runs its first pending one.
 */
export function stepStates(job: Pick<Job, 'state' | 'steps'>): { step: JobStep; state: StepState }[] {
  const out = (job.steps ?? []).map((step) => ({ step, state: stepState(step.state) }))
  switch (job.state) {
    case 'succeeded':
      return out.map((s) => ({ ...s, state: 'done' }))
    case 'failed': {
      for (const s of out) if (s.state === 'running') s.state = 'failed'
      if (!out.some((s) => s.state === 'failed')) {
        const i = out.findIndex((s) => s.state !== 'done')
        if (i >= 0) out[i].state = 'failed'
      }
      return out
    }
    case 'running': {
      if (!out.some((s) => s.state === 'running')) {
        const i = out.findIndex((s) => s.state === 'pending')
        if (i >= 0) out[i].state = 'running'
      }
      return out
    }
    default:
      return out
  }
}

function stepState(v: string): StepState {
  switch (v) {
    case 'succeeded':
    case 'done':
    case 'ok':
    case 'skipped':
      return 'done'
    case 'running':
      return 'running'
    case 'failed':
      return 'failed'
    default:
      return 'pending'
  }
}

export function jobDone(job: Pick<Job, 'state'> | undefined) {
  return job?.state === 'succeeded' || job?.state === 'failed'
}
