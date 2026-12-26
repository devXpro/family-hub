import { AppProvider, configure, ConnectPage, i18n, StepUpProvider, type Me } from '@devxpro/mcp-gatekeeper-ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import { HouseHeart } from 'lucide-react'
import { MemoryRouter } from 'react-router'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'
import { ModuleTile } from '@/components/ui/tile'
import en from '@/i18n/en.json'
import ru from '@/i18n/ru.json'
import { qk } from '@/lib/queries'
import { serviceCards } from '@/lib/setup'
import type { AccountModule, FHAccount } from '@/lib/types'
import { ServiceDetail, ServiceEnd, ServiceSetup, ServiceStatus } from './slots'

// A service with a tab on /connect in Russian, wired as App wires it: the card says the tab's name («Браузер»), and
// Claude's add dialog gets the manifest's ASCII name, since Claude warns on each tool approval of a connector whose name
// is not ASCII.

configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })
beforeAll(async () => {
  await i18n.changeLanguage('ru')
})
afterAll(async () => {
  await i18n.changeLanguage('en')
})
afterEach(() => {
  vi.restoreAllMocks()
})

const browser: AccountModule = {
  id: 'browser',
  name: 'Browser',
  description: 'A real browser for your assistants.',
  enabled: true,
  configured: true,
  healthy: true,
  mcp_url: 'https://hub.example.test/mcp/browser',
  tab: { title: { en: 'Browser', ru: 'Браузер' }, icon: 'globe' },
}

const family: FHAccount = { id: 'acc_1', name: 'Example family', members: [], invites: [], modules: [browser] }

const me: Me = { person: { id: 'per_1', name: 'Member', role: 'owner', superadmin: false }, account: { id: 'acc_1', name: 'Example family' } }

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
}

it('titles the card by the tab and names Claude’s connector by the manifest', async () => {
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = String(input)
    if (url === '/api/me') return json(me)
    if (url === '/api/account') return json(family)
    if (url === '/api/account/connections' || url === '/api/me/passkeys') return json([])
    return json({ error: 'not_found', message: 'not found' }, 404)
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData<Me>(qk.me, me)
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <StepUpProvider>
          <AppProvider
            resources={(a) => serviceCards(a as FHAccount, 'ru')}
            ResourceTile={ModuleTile}
            connect={{ Badge: ServiceStatus, Note: ServiceDetail, BodyEnd: ServiceSetup, End: ServiceEnd }}
          >
            <ConnectPage />
          </AppProvider>
        </StepUpProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )

  const card = await screen.findByRole('region', { name: 'Браузер' })
  expect(within(card).getByRole('link', { name: /Подключить в Claude/ })).toHaveAttribute(
    'href',
    'https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=Browser&connectorUrl=https%3A%2F%2Fhub.example.test%2Fmcp%2Fbrowser',
  )
})
