import { describe, expect, it } from 'vitest'
import { normalizeRepo, repoURL } from './links'

describe('normalizeRepo', () => {
  it('accepts owner/name, the github.com form and https links', () => {
    expect(normalizeRepo('example/school-module')).toBe('github.com/example/school-module')
    expect(normalizeRepo(' github.com/example/notes ')).toBe('github.com/example/notes')
    expect(normalizeRepo('https://github.com/devXpro/family-hub.git')).toBe('github.com/devXpro/family-hub')
    expect(normalizeRepo('https://github.com/devXpro/family-hub/')).toBe('github.com/devXpro/family-hub')
  })

  it('refuses other hosts, plain http and paths', () => {
    for (const v of ['', 'school', 'http://github.com/a/b', 'gitlab.com/a/b', 'github.com/a/b/tree/main', 'github.com/a b/c']) {
      expect(normalizeRepo(v)).toBeUndefined()
    }
  })
})

describe('repoURL', () => {
  it('links GitHub repos only', () => {
    expect(repoURL('github.com/example/notes')).toBe('https://github.com/example/notes')
    expect(repoURL('example.com/x/y')).toBeUndefined()
  })
})
