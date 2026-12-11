import { generateKeyPairSync, randomBytes } from 'node:crypto'
import { expect, type Locator, type Page } from '@playwright/test'

/**
 * open loads a mock scenario (src/mocks/data.ts SCENARIOS). The mock state lives in the tab's sessionStorage, so a
 * test that then navigates without `mock=` keeps it, and every test starts fresh in its own context.
 */
export async function open(page: Page, path: string, scenario = 'default', extra = '') {
  const [base, hash] = path.split('#')
  const sep = base.includes('?') ? '&' : '?'
  await page.goto(`${base}${sep}mock=${scenario}${extra}${hash ? `#${hash}` : ''}`)
}

/**
 * useRealWebAuthn makes the mock app call navigator.credentials (instead of its fake prompt) and gives the page a
 * Chrome virtual authenticator with Touch ID-like user verification.
 */
export async function useRealWebAuthn(page: Page) {
  await page.addInitScript(() => localStorage.setItem('fh.mock.webauthn', 'real'))
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
  return {
    /** addPasskey stores a discoverable credential for localhost, as if the person had registered before. */
    async addPasskey() {
      const { privateKey } = generateKeyPairSync('ec', { namedCurve: 'P-256' })
      await cdp.send('WebAuthn.addCredential', {
        authenticatorId,
        credential: {
          credentialId: randomBytes(16).toString('base64'),
          isResidentCredential: true,
          rpId: 'localhost',
          privateKey: privateKey.export({ format: 'der', type: 'pkcs8' }).toString('base64'),
          userHandle: Buffer.from('alice').toString('base64'),
          signCount: 0,
        },
      })
    },
    async credentials() {
      const { credentials } = await cdp.send('WebAuthn.getCredentials', { authenticatorId })
      return credentials
    },
  }
}

/** guardCSP records Content-Security-Policy violations and uncaught errors; check them with expectClean. */
export async function guardCSP(page: Page) {
  const problems: string[] = []
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (e) => {
      const w = window as unknown as { __csp?: string[] }
      w.__csp = [...(w.__csp ?? []), `${e.violatedDirective} ${e.blockedURI}`]
    })
  })
  page.on('console', (m) => {
    if (m.type() === 'error' && /Content Security Policy|Refused to/i.test(m.text())) problems.push(m.text())
  })
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`))
  return {
    async expectClean() {
      const fromDom = await page.evaluate(() => (window as unknown as { __csp?: string[] }).__csp ?? []).catch(() => [])
      expect([...problems, ...fromDom]).toEqual([])
    },
  }
}

/** assistantAnswers stands in for ChatGPT and Claude: the consent screen's redirect lands on a tiny page. */
export async function assistantAnswers(page: Page) {
  for (const host of ['https://chatgpt.com/**', 'https://claude.ai/**']) {
    await page.route(host, (r) => r.fulfill({ status: 200, contentType: 'text/html', body: '<!doctype html><title>Assistant</title><p>Back in the assistant</p>' }))
  }
}

/**
 * expireStepUp ends the mock's step-up window, as if the 5 minutes after signing in had passed. The mock state lives
 * in sessionStorage and is read on the next page load, so call it right before a `page.goto`.
 */
export async function expireStepUp(page: Page) {
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { stepUpUntil?: number }
    db.stepUpUntil = 0
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
}

/** The button of a service card's header on /connect: the cards start collapsed, and it opens and closes one. */
export const cardToggle = (card: Locator, name: string) => card.getByRole('button', { name: `${name}: details` })

/** openCard opens the card of service `name` on /connect with a tap on its header and returns the card. */
export async function openCard(page: Page, name: string) {
  const card = page.getByRole('region', { name })
  await cardToggle(card, name).click()
  await expect(cardToggle(card, name)).toHaveAttribute('aria-expanded', 'true')
  return card
}

/** The header of a card's connect block (address, assistants, connections): folded by default, with who is connected. */
export const blockToggle = (card: Locator) => card.getByRole('button', { name: /^Assistants/ })

/** openBlock opens the connect block of an open card with a tap on its header. */
export async function openBlock(card: Locator) {
  const toggle = blockToggle(card)
  if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
}

/** openAllCards opens every collapsed card on /connect, for checks that span the whole page. */
export async function openAllCards(page: Page) {
  const toggles = page.getByRole('button', { name: /: details$/ })
  await expect(toggles.first()).toBeVisible()
  for (const toggle of await toggles.all()) {
    if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click()
    await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  }
}
