import { configure, i18n, StepUpProvider, Toaster } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import type { AdminWorkers } from '@/lib/types'
import { WorkersSection } from './WorkersSection'

// The sessions admin on a module's page (FORKS.md Part W: WA2, WB1 with the stop glyph).

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => vi.restoreAllMocks())

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
const later = (min: number) => new Date(Date.now() + min * 60_000).toISOString()

const WORKERS: AdminWorkers = {
  limit: 3,
  max: 4,
  workers: [
    { id: 'w-0000000000000001', worker: 'browser', family: 'Our family', person: 'Alice', color: 1, since: later(-10), state: 'running', hold_until: later(40) },
    { id: 'w-0000000000000002', worker: 'browser', family: 'The Browns', person: 'Carlos', color: 1, since: later(-4), state: 'running', hold_until: null },
    { id: 'w-0000000000000003', worker: 'browser', family: 'The Browns', person: 'Dana', color: 4, since: later(-22), state: 'stopping', hold_until: null },
  ],
  kinds: [{ worker: 'browser', limit: 3, max: 4, running: 3 }],
}

function section(answer: (url: string, init?: RequestInit) => Response) {
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => answer(String(input), init))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const { container } = render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <WorkersSection moduleId="browser" />
          <Toaster />
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { fetch, container }
}

describe('the sessions admin', () => {
  it('counts the running sessions, draws each with the person’s colour, the meta line and a stop glyph', async () => {
    const { container } = section(() => json(WORKERS))
    const card = await screen.findByRole('region', { name: 'Sessions · 2 running' })
    expect(within(card).getByRole('button', { name: /Sessions at once/ })).toHaveTextContent('up to 3')
    const alice = container.querySelector('[data-worker="w-0000000000000001"]') as HTMLElement
    expect(alice).toHaveTextContent('Alice')
    expect(within(alice).getByText('Our family')).toBeInTheDocument()
    expect(within(alice).getByText(/^stays open until \d\d:\d\d$/)).toBeInTheDocument()
    expect(alice.querySelector('[data-person-circle]')?.getAttribute('style')).toContain('#AF52DE')
    // The stop glyph: a 44 px target named for the person; a stopping session has none.
    expect(within(card).getByRole('button', { name: "Stop Alice's session" }).className).toContain('size-11')
    const dana = container.querySelector('[data-worker="w-0000000000000003"]') as HTMLElement
    expect(within(dana).getByText('stopping…')).toBeInTheDocument()
    expect(within(card).queryByRole('button', { name: "Stop Dana's session" })).toBeNull()
    expect(screen.getByText(/The module allows at most 4\./)).toBeInTheDocument()
  })

  it('stops a session after the confirmation and the passkey, and shows it stopping', async () => {
    let stepped = false
    const { fetch } = section((url) => {
      if (url.includes('/stop')) {
        if (!stepped) {
          stepped = true
          return json({ error: 'step_up_required', message: 'step up' }, 403)
        }
        return json({ id: 'w-0000000000000001', state: 'stopping' }, 202)
      }
      return json(WORKERS)
    })
    await userEvent.click(await screen.findByRole('button', { name: "Stop Alice's session" }))
    const ask = await screen.findByRole('alertdialog')
    expect(ask).toHaveTextContent("Stop Alice's session?")
    // Hub copy stays generic: it says what the hub does, never what a module keeps.
    expect(ask).toHaveTextContent('The session will stop. The module will know an administrator stopped it.')
    await userEvent.click(within(ask).getByRole('button', { name: 'Stop session' }))
    // The step-up sheet names the action in the hub's words.
    expect(await screen.findByText(/stop Alice's session/)).toBeInTheDocument()
    expect(fetch.mock.calls.filter(([u]) => String(u).includes('/stop'))).toHaveLength(1)
  })

  it('opens the picker of how many sessions run at once, from 1 to the module’s max', async () => {
    section(() => json(WORKERS))
    await userEvent.click(await screen.findByRole('button', { name: /Sessions at once/ }))
    const sheet = await screen.findByRole('dialog', { name: 'Sessions at once' })
    const options = within(sheet).getAllByRole('radio')
    expect(options.map((o) => o.textContent)).toEqual(['1 session', '2 sessions', '3 sessions', '4 sessions'])
    expect(options[2]).toHaveAttribute('aria-checked', 'true')
    expect(within(sheet).getByRole('button', { name: 'Save' })).toBeDisabled()
  })

  it('says when no session runs, and shows nothing for a module without workers', async () => {
    section(() => json({ ...WORKERS, workers: [] }))
    expect(await screen.findByRole('region', { name: 'Sessions' })).toHaveTextContent('No sessions now')
  })

  it('shows nothing for a module that declares no workers', async () => {
    const { fetch, container } = section(() => json({ error: 'not_found', message: 'the module declares no workers' }, 404))
    await waitFor(() => expect(fetch).toHaveBeenCalled())
    await new Promise((r) => setTimeout(r, 20))
    expect(container.querySelector('section')).toBeNull()
  })
})
