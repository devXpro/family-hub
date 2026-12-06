import { describe, expect, it } from 'vitest'
import { serviceLook, stepStates } from './status'
import type { Job } from './types'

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
  ] as const)('%j is %s', (m, look) => {
    expect(serviceLook(m)).toBe(look)
  })
})
