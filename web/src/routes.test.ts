import { matchPath } from 'react-router'
import { describe, expect, it } from 'vitest'
import spec from '../tests/oneframe.spec.ts?raw'
import { publicRoutes, routes } from './routes'

describe('the route table', () => {
  it('every page of the hub is filmed by tests/oneframe.spec.ts: a new one is added to its list', () => {
    const filmed = [...spec.matchAll(/url: '([^'?#]+)/g)].map((m) => m[1])
    const paths = [...routes, ...publicRoutes].map((r) => `/${(r.path ?? '').replace(/^\//, '')}`)
    expect(paths.filter((path) => !filmed.some((url) => matchPath(path, url)))).toEqual([])
  })
})
