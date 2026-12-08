import { configure, StepUpProvider } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import type { AdminModule, Manifest, ModuleRelease, PlanResponse } from '@/lib/types'
import { PlanView, SourceForm } from './DeployPage'

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })

describe('SourceForm', () => {
  it('judges the repo only when «Проверить» is pressed, and has no folder to name', async () => {
    const user = userEvent.setup()
    const onPlan = vi.fn()
    render(<SourceForm onPlan={onPlan} />)
    const repo = screen.getByRole('textbox', { name: 'Repository' })
    const check = screen.getByRole('button', { name: 'Check' })
    expect(repo).toHaveAttribute('placeholder', 'owner/repo')
    expect(screen.getAllByRole('textbox')).toHaveLength(2) // the repo and the ref: no folder field
    expect(check).toBeDisabled()
    expect(screen.queryByRole('alert')).toBeNull()

    await user.type(repo, 'not a repo')
    expect(screen.queryByRole('alert')).toBeNull()
    await user.click(check)
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a GitHub repo')
    expect(onPlan).not.toHaveBeenCalled()

    await user.type(repo, 'x')
    expect(screen.queryByRole('alert')).toBeNull()
    await user.clear(repo)
    expect(check).toBeDisabled()
    await user.type(repo, 'someone/module{Enter}')
    expect(onPlan).toHaveBeenCalledWith({ repo: 'github.com/someone/module', ref: 'main' })
  })

  it('starts from the source it is given', () => {
    render(<SourceForm initial={{ repo: 'github.com/someone/module', ref: 'v2' }} onPlan={vi.fn()} />)
    expect(screen.getByRole('textbox', { name: 'Repository' })).toHaveValue('github.com/someone/module')
    expect(screen.getByRole('textbox', { name: 'Branch, tag or commit' })).toHaveValue('v2')
    expect(screen.getByRole('button', { name: 'Check' })).toBeEnabled()
  })
})

const c1 = '0655544' + 'a'.repeat(33)
const c2 = '5a664dc' + 'b'.repeat(33)
const repo = 'github.com/example/tasks'

const tasksModule: AdminModule = {
  id: 'tasks',
  name: 'Tasks',
  version: '1.0.0',
  repo,
  path: '',
  commit: c1,
  state: 'running',
  deployed_at: '2026-11-28T10:00:00.000Z',
  visibility: { all: true, accounts: [] },
  enabled_in: 1,
}

const manifest = (version: string): Manifest => ({
  contract: 1,
  id: 'tasks',
  name: 'Tasks',
  description: '',
  version,
  http: { port: 8080, health: '/healthz', mcp: '/mcp' },
  tools: [{ name: 'task_list', title: 'List', access: 'read' }],
  storage: { volume: true },
  secrets: ['API_KEY'],
})

/** planView renders the plan of ref with the deployer's answers already in the cache. */
function planView(ref: string, plan: PlanResponse, installed: AdminModule, onStarted = vi.fn()) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  qc.setQueryData(qk.plan(repo, ref), plan)
  qc.setQueryData(qk.adminModules, [installed])
  qc.setQueryData(qk.icons, {}) // no module icons: the tiles ask nothing
  qc.setQueryData(qk.release('tasks'), {
    module: 'tasks',
    state: 'update',
    update: true,
    installed: { commit: c1, tag: 'v1.0.0', version: '1.0.0' },
    latest: { commit: c2, tag: 'v1.1.0', version: '1.1.0' },
  } satisfies ModuleRelease)
  render(
    <QueryClientProvider client={qc}>
      <StepUpProvider>
        <MemoryRouter>
          <PlanView source={{ repo, ref }} updating="tasks" onEdit={vi.fn()} onStarted={onStarted} />
        </MemoryRouter>
      </StepUpProvider>
    </QueryClientProvider>,
  )
  return onStarted
}

describe('PlanView of an update', () => {
  it('shows v1.0.0 → v1.1.0 with the commits, and deploys the commit with its tag', async () => {
    const user = userEvent.setup()
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(JSON.stringify({ id: 'job_1', module: 'tasks', kind: 'deploy', state: 'queued', steps: [], log_tail: '', started_at: '' }), { status: 200, headers: { 'content-type': 'application/json' } }))
    const started = planView('v1.1.0', { allowed: true, commit: c2, tag: 'v1.1.0', manifest: manifest('1.1.0'), problems: [] }, tasksModule)
    expect(screen.getByText('v1.0.0 → v1.1.0')).toBeInTheDocument()
    expect(screen.getByText('0655544 → 5a664dc')).toBeInTheDocument()
    expect(screen.queryByText('The latest version is already installed')).toBeNull()

    await user.click(screen.getByRole('button', { name: /^Update/ }))
    expect(fetch).toHaveBeenCalledOnce()
    const [url, init] = fetch.mock.calls[0]
    expect(String(url)).toBe('/api/admin/modules/tasks/deploy')
    expect(JSON.parse(String(init?.body))).toEqual({ repo, commit: c2, tag: 'v1.1.0' })
    expect(started).toHaveBeenCalledWith('job_1', 'tasks', 'Tasks')
  })

  it('a plan of the installed commit says so and has no install button, whatever the source', () => {
    for (const ref of ['v1.0.0', 'main', c1]) {
      planView(ref, { allowed: true, commit: c1, ...(ref === 'v1.0.0' ? { tag: ref } : {}), manifest: manifest('1.0.0'), problems: [] }, tasksModule)
      expect(screen.getByRole('status')).toHaveTextContent('The latest version is already installed')
      expect(screen.getByText('v1.0.0 · 0655544')).toBeInTheDocument() // the installed tag, from the release check
      expect(screen.queryByRole('button', { name: /^Update/ })).toBeNull()
      expect(screen.queryByRole('textbox', { name: 'API_KEY' })).toBeNull() // no secrets either: nothing is deployed
      expect(screen.getByRole('button', { name: 'Change the source' })).toBeEnabled()
      cleanup()
    }
  })

  it('a module still running from a folder moves to the root even at the same commit', () => {
    planView('main', { allowed: true, commit: c1, manifest: manifest('1.0.0'), problems: [] }, { ...tasksModule, path: 'app' })
    expect(screen.queryByText('The latest version is already installed')).toBeNull()
    expect(screen.getByRole('button', { name: /^Update/ })).toBeEnabled()
  })

  it('a tag that does not match the manifest is blocked by its finding', () => {
    planView(
      'v1.1.0',
      {
        allowed: true,
        commit: c2,
        tag: 'v1.1.0',
        manifest: manifest('1.0.0'),
        problems: [{ code: 'release.version', message: 'tag v1.1.0 does not match the manifest version 1.0.0', fatal: true }],
      },
      tasksModule,
    )
    expect(screen.getByText('tag v1.1.0 does not match the manifest version 1.0.0')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Update/ })).toBeDisabled()
  })
})
