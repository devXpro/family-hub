import { matchPath } from 'react-router'
import { describe, expect, it } from 'vitest'
import spec from '../tests/oneframe.spec.ts?raw'
import type { Read } from '@devxpro/mcp-gatekeeper-ui'
import { publicRoutes, reads, routes } from './routes'

describe('the frame', () => {
  it('waits for no answer that only an administrator’s dot needs, and the consent not for the account', () => {
    const me = { person: { id: 'p_1', name: 'Alice', role: 'owner', superadmin: true }, account: { id: 'a_1', name: 'Example family' } }
    const c = { params: {}, search: new URLSearchParams(), lang: 'en', get: () => me as never }
    const waits = (list: Read[] = []) => Object.fromEntries(list.map((r) => [r.queryKey.join('/'), r.wait]))
    expect(waits(reads.frame?.(c))).toMatchObject({ 'admin/modules': 0, 'admin/alerts': 0 })
    expect(waits(reads.consent?.(c))).toMatchObject({ account: 0 })
  })
})

describe('the route table', () => {
  it('every page of the hub is filmed by tests/oneframe.spec.ts: a new one is added to its list', () => {
    const filmed = [...spec.matchAll(/url: '([^'?#]+)/g)].map((m) => m[1])
    const paths = [...routes, ...publicRoutes].map((r) => `/${(r.path ?? '').replace(/^\//, '')}`)
    expect(paths.filter((path) => !filmed.some((url) => matchPath(path, url)))).toEqual([])
  })
})
