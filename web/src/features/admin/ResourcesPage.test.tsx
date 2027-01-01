import { configure, i18n, StepUpProvider } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AdminAlert, AdminModule, Job } from '@/lib/types'
import { seed } from '@/mocks/data'
import { diskView, moduleResourcesView, PRODUCTION_MODULES, resourcesView } from '@/mocks/resources'
import { AdminPage } from './AdminPage'
import { AlertsPage } from './AlertsPage'
import { ModuleResources } from './ModuleResources'
import { ResourcesPage } from './ResourcesPage'
import { ContainerItem } from './ResourcesParts'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})

// «Ресурсы» against a fake hub that answers the RES-API JSON of the mock (the production numbers). jsdom matches every
// min-width query, so the page is in its desktop layout: the sections are a segmented control under the title.

const db = seed('resources', false)
const modules: AdminModule[] = PRODUCTION_MODULES.map((m) => ({
  id: m.id,
  name: m.name,
  version: '1.0.0',
  repo: `github.com/example/${m.id}`,
  path: '',
  commit: 'a'.repeat(40),
  state: 'running',
  deployed_at: '2026-12-25T00:00:00.000Z',
  visibility: { all: true, accounts: [] },
  enabled_in: 1,
}))

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

type Handler = (url: string, init?: RequestInit) => Response | undefined

/** hub answers the page's GETs from the mock; `extra` answers first (the clean, a job, a failure). */
function hub(extra: Handler = () => undefined) {
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = String(input)
    const own = extra(url, init)
    if (own) return own
    if (url.includes('/api/admin/resources/disk')) return json(diskView(db))
    if (url.includes('/api/admin/resources')) return json(resourcesView(db, url.includes('history=1')))
    if (url.includes('/api/admin/modules')) return json(modules)
    if (url.includes('/api/admin/alerts/telegram')) return json({ chat_id: '', token_set: false, watched: [] })
    if (url.includes('/api/admin/alerts')) return json([])
    if (url.includes('/api/admin/allowlist')) return json({ patterns: [] })
    return json({ error: 'not_found', message: url }, 404)
  })
}

function Where() {
  const l = useLocation()
  return <output data-testid="where">{`${l.pathname}${l.search}`}</output>
}

function page(path = '/admin/resources', element = <ResourcesPage />, prime?: (qc: QueryClient) => void) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(qk.icons, {})
  prime?.(qc)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <StepUpProvider>
          <Routes>
            <Route path="*" element={element} />
          </Routes>
          <Where />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return qc
}

const nb = (s: string | null | undefined) => (s ?? '').replace(/[\u00a0\u202f]/g, ' ')

describe('ResourcesPage', () => {
  it('«Overview»: memory, CPU and disk of the server, and the whole hub', async () => {
    hub()
    page()
    const card = await screen.findByRole('region', { name: 'Server' })
    expect(nb(card.textContent)).toContain('4 cores · 7.8 GB')
    expect(within(card).getByRole('img', { name: /^Memory: Браузер 1\.5 GB/ })).toBeInTheDocument()
    expect(within(card).getByRole('img', { name: /^CPU: Браузер 10\.5%, Other modules/ })).toBeInTheDocument()
    expect(await within(card).findByRole('img', { name: /^Disk: Hub 41\.0 GB/ })).toBeInTheDocument()
    expect(nb(card.textContent)).toContain('The whole hub20 containers2.7 GB · 12.8%41.0 GB on disk')
    expect(within(card).getByText('Hub core')).toBeInTheDocument()
  })

  it('the live sections poll with ?watch=1; the history does not watch', async () => {
    const fetch = hub()
    page('/admin/resources?tab=modules')
    await screen.findByRole('button', { name: /Браузер/ })
    const reads = () => fetch.mock.calls.map(([u]) => String(u)).filter((u) => /\/api\/admin\/resources(\?|$)/.test(u))
    await waitFor(() => expect(reads()).toContain('/api/admin/resources?watch=1'))
    expect(reads().filter((u) => u.includes('history=1')).every((u) => !u.includes('watch'))).toBe(true)
  })

  it('switches sections with the segmented control and keeps the section in ?tab=', async () => {
    hub()
    page('/admin/resources?mock=x')
    const sections = await screen.findByRole('radiogroup', { name: 'Resource sections' })
    await userEvent.click(within(sections).getByRole('radio', { name: 'Disk' }))
    expect(screen.getByTestId('where')).toHaveTextContent('/admin/resources?mock=x&tab=disk')
    expect(await screen.findByText(/^Hub core on disk/)).toBeInTheDocument()
    await userEvent.click(within(sections).getByRole('radio', { name: 'Overview' }))
    expect(screen.getByTestId('where')).toHaveTextContent(/^\/admin\/resources\?mock=x$/)
  })

  it('«Modules»: by memory, each opening into its containers against their limits, then the hub core', async () => {
    hub()
    page('/admin/resources?tab=modules')
    const browser = await screen.findByRole('button', { name: /^Браузер/ })
    expect(within(browser).getByText('near the limit')).toBeInTheDocument()
    expect(browser).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(browser)
    expect(await screen.findByText('Session · Роман')).toBeInTheDocument()
    const worker = document.querySelector('[data-container="fh-mod-browser.w-7f3a"]') as HTMLElement
    expect(nb(worker.textContent)).toContain('76% of 2.0 GB')
    expect(nb(worker.textContent)).toContain('Peak in the last hour: 1.7 GB')
    // The session climbs over its 12 minutes: a sparkline. A flat container has none.
    expect(await within(worker).findByRole('img', { name: 'Memory over the last hour' })).toBeInTheDocument()
    const hubRow = document.querySelector('[data-container="fh-hub"]') as HTMLElement
    expect(within(hubRow).getByText('Hub')).toBeInTheDocument()
    expect(within(hubRow).queryByRole('img', { name: 'Memory over the last hour' })).toBeNull()
    expect(nb(document.querySelector('[data-container="fh-modules"]')?.textContent)).toContain('+ 1.4 GB of cache')
    expect(nb(screen.getByText(/^Hub core ·/).textContent)).toBe('Hub core · 331 MB · CPU 1.0%')
  })

  it('«Families»: the reports, what is shared and the modules that do not report', async () => {
    hub()
    page('/admin/resources?tab=families')
    const list = await screen.findByRole('region', { name: 'Families on disk' })
    expect(nb(list.textContent)).toContain('Наша семья38 MBLibrus 14 MB · Напоминания 9.5 MB · Сейф 6.1 MB · 2 more')
    expect(within(list).getByText('Shared, no family’s'.replace('’', "'"))).toBeInTheDocument()
    expect(within(list).getByText('Not reporting').nextSibling).toHaveTextContent('Садик, Браузер')
  })

  it('a deployer that does not answer is said in words, with a retry', async () => {
    hub((url) => (url.includes('/api/admin/resources') && !url.includes('/disk') ? json({ error: 'deployer_unavailable' }, 503) : undefined))
    page()
    expect(await screen.findByText(/The deployer is not answering/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })
})

describe('«Free up space»', () => {
  it('lists what goes and what stays, and asks for the passkey before the job', async () => {
    const fetch = hub((url, init) => (url.includes('/disk/clean') && init?.method === 'POST' ? json({ error: 'step_up_required', message: 'step up' }, 403) : undefined))
    page('/admin/resources?tab=disk')
    const button = await screen.findByRole('button', { name: 'Free up space' })
    expect(nb(document.body.textContent)).toContain("Server's Docker build cacheShared by everything on the server: the next builds take longer")
    expect(document.body).toHaveTextContent("the server's Docker build cache and old images; rollbacks stay")
    await userEvent.click(button)
    const sheet = await screen.findByRole('dialog', { name: /^Free up ≈.18.GB\?$/ })
    expect(nb(sheet.textContent)).toContain("Server's Docker build cacheShared by everything on the server: the next builds take longer11.0 GB")
    expect(nb(sheet.textContent)).toContain('Leftover images of builds5.2 GB')
    expect(nb(sheet.textContent)).toContain('Old hub versions (but the last, kept for rollback)1.3 GB')
    expect(nb(sheet.textContent)).toContain('Total17.5 GB')
    expect(sheet).toHaveTextContent('Untouched: data, databases, module images')
    await userEvent.click(within(sheet).getByRole('button', { name: 'Free up' }))
    expect(await screen.findByText(/free up ≈.18 GB on the server's disk/)).toBeInTheDocument()
    expect(fetch.mock.calls.filter(([u, i]) => String(u).includes('/disk/clean') && i?.method === 'POST')).toHaveLength(1)
  })

  it('stays on the question until the steps of the job are known', async () => {
    let answer!: (r: Response) => void
    const good = hub().getMockImplementation()
    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input)
      if (url.includes('/disk/clean') && init?.method === 'POST') return Promise.resolve(json({ job: 'job_clean' }, 202))
      if (url.includes('/api/admin/jobs/job_clean')) return new Promise((r) => (answer = r))
      return good?.(input, init) ?? Promise.reject(new Error(url))
    })
    page('/admin/resources?tab=disk')
    await userEvent.click(await screen.findByRole('button', { name: 'Free up space' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Free up' }))
    await waitFor(() => expect(answer).toBeDefined())
    const sheet = screen.getByRole('dialog', { name: /^Free up ≈/ })
    expect(sheet.querySelector('.fh-skeleton')).toBeNull()
    answer(json({ id: 'job_clean', module: '', kind: 'clean', state: 'running', steps: [{ name: 'clean', state: 'running' }], log_tail: '', started_at: '2026-12-25T06:00:00Z' }))
    const job = await screen.findByRole('dialog', { name: 'Freeing up space' })
    expect(job.querySelector('.fh-skeleton')).toBeNull()
  })

  it('follows the job to its end and reads the disk again', async () => {
    const done: Job = { id: 'job_clean', module: '', kind: 'clean', state: 'succeeded', steps: [{ name: 'clean', state: 'succeeded' }], log_tail: '', started_at: '2026-12-25T06:00:00Z', finished_at: '2026-12-25T06:00:09Z' }
    const fetch = hub((url, init) => {
      if (url.includes('/disk/clean') && init?.method === 'POST') return json({ job: 'job_clean' }, 202)
      if (url.includes('/api/admin/jobs/job_clean')) return json(done)
      return undefined
    })
    page('/admin/resources?tab=disk')
    await userEvent.click(await screen.findByRole('button', { name: 'Free up space' }))
    const disks = () => fetch.mock.calls.filter(([u]) => String(u).includes('/resources/disk') && !String(u).includes('clean')).length
    const before = disks()
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Free up' }))
    expect(await screen.findByText('Space freed')).toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: 'Freeing up space' })).toBeInTheDocument()
    await waitFor(() => expect(disks()).toBeGreaterThan(before))
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('after a clean, the card says what it freed', async () => {
    const cleaned = { ...db, resources: { cleaned: { at: Date.now() - 60_000, freed: 18.2 * 1024 ** 3 } } }
    hub((url) => (url.includes('/api/admin/resources/disk') ? json(diskView(cleaned)) : undefined))
    page('/admin/resources?tab=disk')
    expect(nb((await screen.findByText(/freed$/)).textContent)).toBe('18.2 GB freed')
    expect(screen.queryByRole('button', { name: 'Free up space' })).toBeNull()
  })
})

describe('the admin row and the alerts', () => {
  const memory: AdminAlert = { kind: 'memory', module: 'browser', role: 'worker', container: 'fh-mod-browser.w-7f3a', percent: 94, since: '2026-12-25T05:30:00Z' }
  const disk: AdminAlert = { kind: 'disk', free_percent: 8, since: '2026-12-25T05:30:00Z' }

  it('«Resources» after «Alerts» shows the whole hub, and a red dot with the count of resource alerts', async () => {
    const fetch = hub((url) => (url.includes('/api/admin/alerts?kinds=all') ? json([memory, disk, { kind: 'module', module: 'librus', since: memory.since }]) : undefined))
    page('/admin', <AdminPage />, (qc) => qc.setQueryData(['gatekeeper', 'families'], []))
    const row = await screen.findByRole('link', { name: /^Resources/ })
    expect(row).toHaveAttribute('href', '/admin/resources')
    await waitFor(() => expect(nb(row.textContent)).toContain('2.7 GB · 12.8%'))
    expect(within(row).getByLabelText('2 resource alerts')).toBeInTheDocument()
    const system = screen.getByRole('region', { name: 'System' })
    expect(within(system).getAllByRole('link').map((l) => l.getAttribute('href')).slice(0, 2)).toEqual(['/admin/alerts', '/admin/resources'])
    // The alerts are asked with every kind; the hub is read once, without watching.
    expect(fetch.mock.calls.some(([u]) => String(u).includes('/api/admin/alerts?kinds=all'))).toBe(true)
    const reads = fetch.mock.calls.map(([u]) => String(u)).filter((u) => u.includes('/api/admin/resources'))
    expect(reads.length).toBeGreaterThan(0)
    expect(reads.every((u) => !u.includes('watch'))).toBe(true)
  })

  it('no resource alert: no dot', async () => {
    hub()
    page('/admin', <AdminPage />, (qc) => qc.setQueryData(['gatekeeper', 'families'], []))
    const row = await screen.findByRole('link', { name: /^Resources/ })
    await waitFor(() => expect(nb(row.textContent)).toContain('2.7 GB'))
    expect(within(row).queryByLabelText(/resource alert/)).toBeNull()
  })

  it('the Alerts page lists the resource alerts, without any person or family', async () => {
    hub((url) => (url.includes('/api/admin/alerts?kinds=all') ? json([memory, disk]) : undefined))
    page('/admin/alerts', <AlertsPage />)
    const list = await screen.findByRole('region', { name: 'Resources' })
    const links = within(list).getAllByRole('link')
    expect(links[0]).toHaveAttribute('href', '/admin/resources?tab=modules')
    expect(nb(links[0].textContent)).toMatch(/^БраузерSession · 94% of its memory limit · since /)
    expect(links[1]).toHaveAttribute('href', '/admin/resources?tab=disk')
    expect(nb(links[1].textContent)).toMatch(/^Low disk space8% free · since /)
    expect(list.textContent).not.toContain('Роман')
    // The modules' own alerts stay apart: none here.
    expect(screen.getByText('Everything works')).toBeInTheDocument()
  })
})

describe('the module page block', () => {
  it('shows the module’s memory, CPU, disk and containers, and leads to the whole page', async () => {
    hub((url) => (url.includes('/api/admin/modules/librus/resources') ? json(moduleResourcesView(db, 'librus')) : undefined))
    page('/admin/modules/librus', <ModuleResources id="librus" />)
    const block = await screen.findByRole('region', { name: 'Resources' })
    expect(nb(block.textContent)).toContain('Memory296 MBof 3.3 GB')
    expect(nb(block.textContent)).toContain('Disk2.8 GBimage 2.3 GB · database 474 MB')
    expect(within(block).getByText('Background process · worker')).toBeInTheDocument()
    expect(within(block).getByRole('link', { name: 'All resources' })).toHaveAttribute('href', '/admin/resources?tab=modules')
  })

  it('shows nothing while the deployer cannot tell', async () => {
    const fetch = hub((url) => (url.includes('/resources') ? json({ error: 'deployer_unavailable' }, 503) : undefined))
    page('/admin/modules/librus', <ModuleResources id="librus" />)
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 20))
    expect(screen.queryByRole('region')).toBeNull()
  })
})

describe('a container', () => {
  const c = (mem: number, cache: number) => ({ name: 'fh-mod-notes', role: 'main', mem: mem * 1024 ** 2, mem_cache: cache * 1024 ** 2, mem_limit: 256 * 1024 ** 2, cpu: 0.1, started_at: '2026-12-25T06:00:00Z', peak_mem_1h: 30 * 1024 ** 2 })
  it('keeps the lines of its peak and its cache, whatever the next sample says', () => {
    const { rerender, container } = render(<ContainerItem c={c(10, 70)} now={0} />)
    const lines = () => nb(container.textContent).match(/Peak in the last hour|of cache, which/gi)?.length
    const before = lines()
    expect(before).toBe(2)
    rerender(<ContainerItem c={c(30, 60)} now={0} />)
    expect(lines()).toBe(before)
    expect(nb(container.textContent)).toContain('Peak in the last hour: 30')
  })
})
