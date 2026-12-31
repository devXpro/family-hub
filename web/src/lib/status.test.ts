import { describe, expect, it } from 'vitest'
import { needsAttention, serviceLook, stepStates } from './status'
import type { AccountModule, Job } from './types'

const job = (state: Job['state'], steps: [string, string][]): Pick<Job, 'state' | 'steps'> => ({
  state,
  steps: steps.map(([name, s]) => ({ name, state: s })),
})

const states = (j: Pick<Job, 'state' | 'steps'>) => stepStates(j).map((s) => `${s.step.name}:${s.state}`)

describe('stepStates', () => {
  it('maps the deployer words, and a running step', () => {
    const j = job('running', [
      ['fetch', 'succeeded'],
      ['build', 'running'],
      ['sandbox', 'queued'],
      ['swap', 'queued'],
    ])
    expect(states(j)).toEqual(['fetch:done', 'build:running', 'sandbox:pending', 'swap:pending'])
  })

  it('runs the first queued step of a running job whose steps name none', () => {
    expect(states(job('running', [['fetch', 'succeeded'], ['build', 'queued']]))).toEqual(['fetch:done', 'build:running'])
  })

  it('keeps the steps after a failure as not run', () => {
    const j = job('failed', [
      ['fetch', 'succeeded'],
      ['build', 'succeeded'],
      ['sandbox', 'failed'],
      ['swap', 'queued'],
    ])
    expect(states(j)).toEqual(['fetch:done', 'build:done', 'sandbox:failed', 'swap:pending'])
  })

  it('blames the first unfinished step when a failed job names no failed step', () => {
    expect(states(job('failed', [['fetch', 'succeeded'], ['build', 'running'], ['swap', 'queued']]))).toEqual([
      'fetch:done',
      'build:failed',
      'swap:pending',
    ])
  })

  it('shows every step done once the job succeeded, and copes with null steps', () => {
    expect(states(job('succeeded', [['fetch', 'running'], ['build', 'queued']]))).toEqual(['fetch:done', 'build:done'])
    expect(stepStates({ state: 'queued', steps: null })).toEqual([])
  })
})

describe('serviceLook', () => {
  it.each([
    [{ enabled: false, configured: true, healthy: true }, 'off'],
    [{ enabled: true, configured: false, healthy: true }, 'setup'],
    [{ enabled: true, configured: true, healthy: false }, 'down'],
    [{ enabled: true, configured: true, healthy: true }, 'ok'],
    [{ enabled: true, configured: false, healthy: true, has_setup: false }, 'ok'],
    [{ enabled: true, configured: false, healthy: false, has_setup: false }, 'down'],
    [{ enabled: true, configured: false, healthy: true, has_setup: true }, 'setup'],
  ] as const)('%j is %s', (m, look) => {
    expect(serviceLook(m)).toBe(look)
  })
})

describe('needsAttention', () => {
  const m = (over: Partial<AccountModule>): AccountModule => ({ id: 'x', name: 'X', description: '', enabled: true, configured: true, healthy: true, mcp_url: '', ...over })
  it.each([
    ['a family setup not done, to the owner', m({ configured: false }), true, true],
    ['a family setup not done, to a member', m({ configured: false }), false, false],
    ['a set-up service that is down', m({ healthy: false }), false, true],
    ['a switched-off one', m({ enabled: false, healthy: false }), true, false],
    ['a personal one, not set up by the family', m({ setup_scope: 'person', configured: false }), true, false],
    ['a personal one that is down', m({ setup_scope: 'person', healthy: false }), false, true],
    ['one without setup fields, configured or not', m({ configured: false, has_setup: false }), true, false],
    ['one without setup fields that is down', m({ configured: false, healthy: false, has_setup: false }), true, true],
    ['one of a hub without has_setup, not set up', m({ configured: false, has_setup: undefined }), true, true],
  ])('%s', (_why, x, owner, want) => {
    expect(needsAttention(x, owner)).toBe(want)
  })
})
