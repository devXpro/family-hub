import { configure } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient } from '@tanstack/react-query'
import { HouseHeart } from 'lucide-react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { docQuery, pageQuery, tabDiscovery, tabDocKey, tabPageKey } from './queries'
import { revOfCopy } from './revs'
import { applyAnswer, hold, heldTooLong, prefetchPages, seedRow, targetOf, visibleRows } from './screen'
import type { TabDocument, TabPage } from './tabs'

// The data side of «screen = one frame»: revisions (304 keeps the copy), batch pages, the page in answers, the hold.

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })

const PAGE: TabPage = { version: 1, title: 'example.com' }
const DOC: TabDocument = {
  version: 1,
  sections: [
    { id: 'logins', title: 'Logins', preview: 2, rows: ['l1', 'l2', 'l3', 'l4'].map((id) => ({ id, title: id, page: true })) },
    { id: 'notes', title: 'Notes', rows: [{ id: 'n1', title: 'n1' }] },
  ],
}

const json = (body: unknown, headers: Record<string, string> = {}) => new Response(JSON.stringify(body), { headers: { 'content-type': 'application/json', ...headers } })

const fetchMock = vi.fn<typeof fetch>()
beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } })
const header = (n: number, name: string) => (fetchMock.mock.calls[n][1]?.headers as Record<string, string>)[name]

describe('revisions', () => {
  it('a document read again names its rev; a 304 keeps the very same copy', async () => {
    const qc = client()
    fetchMock.mockResolvedValueOnce(json(DOC, { ETag: '"rev1"' }))
    const first = await qc.fetchQuery(docQuery('vault', 'en'))
    expect(revOfCopy(first)).toBe('rev1')
    expect(header(0, 'If-None-Match')).toBeUndefined()
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 304, headers: { ETag: '"rev1"' } }))
    const again = await qc.fetchQuery({ ...docQuery('vault', 'en'), staleTime: 0 })
    expect(header(1, 'If-None-Match')).toBe('"rev1"')
    expect(again).toBe(first)
  })

  it('a changed document keeps its new rev on the object the cache holds (unchanged parts are shared)', async () => {
    const qc = client()
    fetchMock.mockResolvedValueOnce(json(DOC, { ETag: '"rev1"' }))
    await qc.fetchQuery(docQuery('vault', 'en'))
    fetchMock.mockResolvedValueOnce(json({ ...DOC, title: 'Vault' }, { ETag: 'W/"rev2"' }))
    await qc.fetchQuery({ ...docQuery('vault', 'en'), staleTime: 0 })
    const held = qc.getQueryData<TabDocument>(tabDocKey('vault', 'en'))
    expect(held?.title).toBe('Vault')
    expect(revOfCopy(held)).toBe('rev2')
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 304, headers: { ETag: '"rev2"' } }))
    await qc.fetchQuery({ ...docQuery('vault', 'en'), staleTime: 0 })
    expect(header(2, 'If-None-Match')).toBe('"rev2"')
  })
})

describe('batch pages', () => {
  const on = (qc: QueryClient, batch = true) => qc.setQueryData(tabDiscovery.queryKey, { tab_pages: true, tab_pages_batch: batch })

  it('reads the drawn rows in one request, with the rev of a page it holds, and stores each answer', async () => {
    const qc = client()
    on(qc)
    fetchMock.mockResolvedValueOnce(json(PAGE, { ETag: '"p1"' }))
    await qc.fetchQuery(pageQuery('vault', 'logins', 'l1', 'en'))
    // Held, but no longer fresh: it goes with its rev.
    qc.getQueryCache().find({ queryKey: tabPageKey('vault', 'logins', 'l1', 'en') })?.setState({ dataUpdatedAt: Date.now() - 60_000 })
    const held = qc.getQueryData(tabPageKey('vault', 'logins', 'l1', 'en'))
    fetchMock.mockResolvedValueOnce(
      json({
        pages: [
          { section: 'logins', row: 'l1', status: 'same', rev: 'p1' },
          { section: 'logins', row: 'l2', status: 'page', rev: 'p2', page: { version: 1, title: 'two' } },
          { section: 'logins', row: 'l3', status: 'gone' },
          { section: 'logins', row: 'l4', status: 'error', error: 'upstream' },
        ],
      }),
    )
    qc.setQueryData(tabPageKey('vault', 'logins', 'l3', 'en'), { version: 1, title: 'three' })
    qc.getQueryCache().find({ queryKey: tabPageKey('vault', 'logins', 'l3', 'en') })?.setState({ dataUpdatedAt: 0 })
    await prefetchPages(qc, 'vault', 'en', ['l1', 'l2', 'l3', 'l4'].map((row) => ({ section: 'logins', row })))
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(String(fetchMock.mock.calls[1][0])).toBe('/api/account/modules/vault/tab/pages?lang=en&row=logins%2Fl1%2Fp1&row=logins%2Fl2&row=logins%2Fl3&row=logins%2Fl4')
    const l1 = qc.getQueryState(tabPageKey('vault', 'logins', 'l1', 'en'))
    expect(l1?.data).toBe(held)
    expect(Date.now() - (l1?.dataUpdatedAt ?? 0)).toBeLessThan(1000)
    const l2 = qc.getQueryData(tabPageKey('vault', 'logins', 'l2', 'en'))
    expect(l2).toEqual({ version: 1, title: 'two' })
    expect(revOfCopy(l2)).toBe('p2')
    expect(qc.getQueryData(tabPageKey('vault', 'logins', 'l3', 'en'))).toBeUndefined()
    expect(qc.getQueryData(tabPageKey('vault', 'logins', 'l4', 'en'))).toBeUndefined()
  })

  it('skips fresh pages, asks nothing when all are fresh, and nothing on a hub without the route', async () => {
    const qc = client()
    on(qc)
    qc.setQueryData(tabPageKey('vault', 'logins', 'l1', 'en'), PAGE)
    await prefetchPages(qc, 'vault', 'en', [{ section: 'logins', row: 'l1' }])
    expect(fetchMock).not.toHaveBeenCalled()
    on(qc, false)
    await prefetchPages(qc, 'vault', 'en', [{ section: 'logins', row: 'l2' }])
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('a refused batch (429) changes nothing and throws nothing', async () => {
    const qc = client()
    on(qc)
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ error: 'rate_limited', message: 'slow down' }), { status: 429, headers: { 'content-type': 'application/json', 'Retry-After': '2' } }))
    await expect(prefetchPages(qc, 'vault', 'en', [{ section: 'logins', row: 'l1' }])).resolves.toBeUndefined()
  })

  it('the drawn rows: each section’s preview with a page, every row on a section’s own page, 20 at most', () => {
    const has = (r: { page?: boolean }) => !!r.page
    expect(visibleRows(DOC, undefined, has)).toEqual([
      { section: 'logins', row: 'l1' },
      { section: 'logins', row: 'l2' },
    ])
    expect(visibleRows(DOC, 'logins', has).map((r) => r.row)).toEqual(['l1', 'l2', 'l3', 'l4'])
    const many: TabDocument = { version: 1, sections: [{ id: 's', title: 'S', rows: Array.from({ length: 30 }, (_, i) => ({ id: `r${i}`, title: 'r', page: true })) }] }
    expect(visibleRows(many, undefined, has)).toHaveLength(20)
  })
})

describe('the answer of an action', () => {
  it('stores the list and the page with their revs, or says the row is gone, or that nothing came', () => {
    const qc = client()
    expect(applyAnswer(qc, 'vault', 'en', { section: 'logins', row: 'l1' }, { document: DOC, document_rev: 'd1', page: PAGE, page_rev: 'p1' })).toBe('page')
    expect(revOfCopy(qc.getQueryData(tabDocKey('vault', 'en')))).toBe('d1')
    expect(revOfCopy(qc.getQueryData(tabPageKey('vault', 'logins', 'l1', 'en')))).toBe('p1')
    expect(applyAnswer(qc, 'vault', 'en', { section: 'logins', row: 'l1' }, { document: DOC, page_gone: true })).toBe('gone')
    expect(applyAnswer(qc, 'vault', 'en', { section: 'logins', row: 'l1' }, { toast: 'Done' })).toBe('none')
    expect(applyAnswer(qc, 'vault', 'en', { section: '', row: '' }, { document: DOC, page: PAGE })).toBe('none')
  })
})

describe('the hold and the seed', () => {
  it('waits for the data at most 300 ms, and says so when it ran out', async () => {
    vi.useFakeTimers()
    try {
      const qc = client()
      fetchMock.mockImplementation(() => new Promise(() => undefined))
      const done = hold(qc, docQuery('vault', 'en'))
      await vi.advanceTimersByTimeAsync(300)
      await done
      expect(heldTooLong()).toBe(true)
    } finally {
      vi.useRealTimers()
    }
  })

  it('a cached copy answers at once', async () => {
    const qc = client()
    qc.setQueryData(tabDocKey('vault', 'en'), DOC)
    await hold(qc, docQuery('vault', 'en'))
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('seeds a page from the cached list’s row and reads the screen of a path', () => {
    const qc = client()
    qc.setQueryData(tabDocKey('vault', 'en'), DOC)
    expect(seedRow(qc, 'vault', 'en', 'logins', 'l3')?.title).toBe('l3')
    expect(seedRow(qc, 'vault', 'en', 'logins', 'zz')).toBeUndefined()
    expect(targetOf('/tab/vault/logins/l1')).toEqual({ kind: 'page', id: 'vault', section: 'logins', row: 'l1' })
    expect(targetOf('/module/vault/section/logins?search')).toEqual({ kind: 'doc', id: 'vault' })
    expect(targetOf('/tab/vault')).toEqual({ kind: 'doc', id: 'vault' })
    expect(targetOf('/connect')).toBeUndefined()
  })
})
