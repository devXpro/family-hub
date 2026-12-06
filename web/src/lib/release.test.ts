import { describe, expect, it } from 'vitest'
import { abbrevCommit, isInstalled, releaseName, updateLook, updateRef } from './release'
import type { ModuleRelease } from './types'

const c1 = '0655544' + 'a'.repeat(33)
const c2 = '5a664dc' + 'b'.repeat(33)

const rel = (r: Partial<ModuleRelease>): ModuleRelease => ({ module: 'tasks', state: 'unknown', update: false, installed: { commit: c1 }, ...r })

describe('release looks', () => {
  it('names a version by its tag, else by 7 characters of its commit', () => {
    expect(abbrevCommit(c1)).toBe('0655544')
    expect(releaseName({ commit: c1, tag: 'v1.0.0' })).toBe('v1.0.0')
    expect(releaseName({ commit: c1 })).toBe('0655544')
  })

  it('an update goes from the installed tag to the latest one, with its page', () => {
    const r = rel({
      state: 'update',
      update: true,
      installed: { commit: c1, tag: 'v1.0.0', version: '1.0.0' },
      latest: { commit: c2, tag: 'v1.1.0', version: '1.1.0', url: 'https://github.com/example/tasks/releases/tag/v1.1.0' },
    })
    expect(updateLook(r)).toEqual({ kind: 'update', from: 'v1.0.0', to: 'v1.1.0', url: 'https://github.com/example/tasks/releases/tag/v1.1.0' })
    expect(updateRef(r)).toBe('v1.1.0')
  })

  it('an installed version without a tag is named by its commit', () => {
    const r = rel({ state: 'update', update: true, installed: { commit: c1, version: '1.0.0-hub' }, latest: { commit: c2, tag: 'v1.1.0', version: '1.1.0' } })
    expect(updateLook(r)).toEqual({ kind: 'update', from: '0655544', to: 'v1.1.0' })
  })

  it('the latest version runs: by its tag, or by its commit', () => {
    expect(updateLook(rel({ state: 'latest', installed: { commit: c2, tag: 'v1.1.0' }, latest: { commit: c2, tag: 'v1.1.0' } }))).toEqual({
      kind: 'latest',
      tag: 'v1.1.0',
      commit: '5a664dc',
    })
    expect(updateLook(rel({ state: 'latest', installed: { commit: c2, version: '2.0.0' }, latest: { commit: c1, tag: 'v1.1.0' } }))).toEqual({
      kind: 'latest',
      commit: '5a664dc',
    })
  })

  it('a repo without release tags compares commits, and plans its branch', () => {
    const update = rel({ state: 'no_releases', update: true, latest: { commit: c2, branch: 'main' } })
    expect(updateLook(update)).toEqual({ kind: 'update', from: '0655544', to: '5a664dc' })
    expect(updateRef(update)).toBe('main')
    expect(updateLook(rel({ state: 'no_releases', installed: { commit: c2 }, latest: { commit: c2, branch: 'main' } }))).toEqual({
      kind: 'latest',
      commit: '5a664dc',
    })
  })

  it('unknown, still asking or a failed request is the plain «Обновить», and the form starts at main', () => {
    expect(updateLook(undefined)).toEqual({ kind: 'plain' })
    expect(updateLook(rel({ state: 'unknown', message: 'git clone: timed out' }))).toEqual({ kind: 'plain' })
    expect(updateRef(undefined)).toBeUndefined()
    expect(updateRef(rel({ state: 'unknown' }))).toBeUndefined()
  })

  it('a plan of the installed commit at the root has nothing to deploy', () => {
    expect(isInstalled({ commit: c2 }, { commit: c2, path: '' })).toBe(true)
    expect(isInstalled({ commit: c2 }, { commit: c1, path: '' })).toBe(false)
    expect(isInstalled({ commit: c2 }, { commit: c2, path: 'app' })).toBe(false) // the move to the root
    expect(isInstalled({ commit: c2 }, undefined)).toBe(false) // a new module
    expect(isInstalled({ commit: '' }, { commit: '', path: '' })).toBe(false) // a failed plan
  })
})
