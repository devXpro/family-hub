// The mock's bundle routes (GET and PUT /api/account/bundle) against the rules of internal/admin/bundle.go.
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { configureFromUrl, handlers } from './handlers'

const server = setupServer(...handlers)
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
afterEach(() => sessionStorage.clear())

/** open starts the mock in a scenario, optionally with a fresh passkey step-up. */
function open(scenario: string, stepUp = false) {
  sessionStorage.clear()
  window.history.pushState({}, '', `/?mock=${scenario}`)
  configureFromUrl()
  if (stepUp) {
    const saved = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { stepUpUntil: number }
    saved.stepUpUntil = Date.now() + 60_000
    sessionStorage.setItem('fh.mock.db', JSON.stringify(saved))
    configureFromUrl()
  }
}

const call = (method: string, path: string, body?: unknown) =>
  fetch(new URL(path, window.location.href), {
    method,
    headers: { 'Content-Type': 'application/json', 'X-Family-Hub': '1' },
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  })

interface Card {
  name: string
  mcp_url: string
  saved: boolean
  modules: { id: string; name: string; selected: boolean; new: boolean; needs_setup: boolean }[]
}
const card = async () => (await (await call('GET', '/api/account/bundle')).json()) as Card
const ticked = (c: Card) => c.modules.filter((m) => m.selected).map((m) => m.id)

describe('GET /api/account/bundle', () => {
  it('before a save shows what is set up, all ticked, nothing new', async () => {
    open('default')
    const c = await card()
    expect(c).toMatchObject({ name: 'Family Hub', saved: false })
    expect(c.mcp_url).toBe(`${window.location.origin}/mcp/all`)
    expect(c.modules.map((m) => m.id)).toEqual(['photos', 'school'])
    expect(c.modules.every((m) => m.selected && !m.new && !m.needs_setup)).toBe(true)
  })

  it('after a save marks what is new and what needs setting up', async () => {
    open('bundle')
    const c = await card()
    expect(c.saved).toBe(true)
    expect(c.modules).toEqual([
      expect.objectContaining({ id: 'hello', name: 'Notes', selected: false, new: true, needs_setup: false }),
      expect.objectContaining({ id: 'photos', selected: true, new: false, needs_setup: true }),
      expect.objectContaining({ id: 'school', selected: true, new: false, needs_setup: false }),
    ])
  })

  it('shows a member only what they may use, and the connection of the bundle is listed as resource all', async () => {
    open('bundle-member')
    expect((await card()).modules.map((m) => m.id)).toEqual(['hello', 'school'])
    open('bundle')
    const list = (await (await call('GET', '/api/account/connections')).json()) as { resource: string }[]
    expect(list.map((x) => x.resource)).toContain('all')
  })

  it('is 404 on a hub that has no bundle, and needs a session', async () => {
    open('bundle-old-hub')
    expect((await call('GET', '/api/account/bundle')).status).toBe(404)
    expect((await call('PUT', '/api/account/bundle', { modules: [] })).status).toBe(404)
    open('signed-out')
    expect((await call('GET', '/api/account/bundle')).status).toBe(401)
  })
})

describe('PUT /api/account/bundle', () => {
  it('takes a service out with no step-up and audits it', async () => {
    open('bundle')
    const res = await call('PUT', '/api/account/bundle', { modules: ['school'] })
    expect(res.status).toBe(200)
    const c = (await res.json()) as Card
    expect(ticked(c)).toEqual(['school'])
    // The photo album is not set up, so once it is unticked the card stops showing it.
    expect(c.modules.map((m) => m.id)).toEqual(['hello', 'school'])
    const audit = (await (await call('GET', '/api/account/audit')).json()) as { action: string; detail: Record<string, string> }[]
    expect(audit.find((e) => e.action === 'bundle.update')).toMatchObject({ detail: { removed: 'photos' } })
  })

  it('puts a service in only after a fresh passkey', async () => {
    open('bundle')
    let res = await call('PUT', '/api/account/bundle', { modules: ['hello', 'photos', 'school'] })
    expect(res.status).toBe(403)
    expect(((await res.json()) as { error: string }).error).toBe('step_up_required')
    expect(ticked(await card())).toEqual(['photos', 'school'])
    open('bundle', true)
    res = await call('PUT', '/api/account/bundle', { modules: ['hello', 'photos', 'school'] })
    expect(res.status).toBe(200)
    const c = (await res.json()) as Card
    expect(ticked(c)).toEqual(['hello', 'photos', 'school'])
    expect(c.modules.find((m) => m.id === 'hello')?.new).toBe(false)
  })

  it('saving the default as it is adds nothing, so it needs no step-up', async () => {
    open('default')
    const res = await call('PUT', '/api/account/bundle', { modules: ['photos', 'school'] })
    expect(res.status).toBe(200)
    expect((await card()).saved).toBe(true)
  })

  it('refuses a list that is not ids or names a service that is not on the card', async () => {
    open('bundle', true)
    for (const body of [{}, { modules: null }, { modules: 'school' }, { modules: [1] }, { modules: ['Bad Id'] }, { modules: ['weather'] }, { modules: ['hello', 'nope'] }]) {
      const res = await call('PUT', '/api/account/bundle', body)
      expect(res.status, JSON.stringify(body)).toBe(400)
      expect(((await res.json()) as { error: string }).error).toBe('invalid')
    }
    expect(ticked(await card())).toEqual(['photos', 'school'])
  })

  it('needs the CSRF header', async () => {
    open('bundle')
    const res = await fetch(new URL('/api/account/bundle', window.location.href), { method: 'PUT', body: JSON.stringify({ modules: [] }) })
    expect(res.status).toBe(403)
  })

  it('keeps one person\'s ticks apart from another\'s', async () => {
    open('bundle-member')
    await call('PUT', '/api/account/bundle', { modules: ['school'] })
    expect(ticked(await card())).toEqual(['school'])
    open('bundle')
    expect(ticked(await card())).toEqual(['photos', 'school'])
  })
})

describe('the consent of the bundle (txn_all)', () => {
  interface Txn {
    resource: { id: string; name: string; tools: { name: string; access: string; group?: string }[] }
  }
  const txn = async () => (await (await call('GET', '/api/oauth/txn/txn_all')).json()) as Txn

  it('lists the tools of the ticked services, each under its service', async () => {
    open('bundle-clean')
    const t = await txn()
    expect(t.resource).toMatchObject({ id: 'all', name: 'Family Hub' })
    expect([...new Set(t.resource.tools.map((x) => x.group))]).toEqual(['Photo album', 'School diary'])
    expect(t.resource.tools.find((x) => x.name === 'school_message_send')).toMatchObject({ access: 'write', group: 'School diary' })
  })

  it('lists nothing when nothing is ticked, and follows a save', async () => {
    open('bundle-empty')
    expect((await txn()).resource.tools).toEqual([])
    open('bundle-clean', true)
    await call('PUT', '/api/account/bundle', { modules: ['school'] })
    expect([...new Set((await txn()).resource.tools.map((x) => x.group))]).toEqual(['School diary'])
  })
})
