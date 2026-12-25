import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { expireStepUp, guardCSP, open } from './helpers'

// The tunnel card (FORKS.md Part T; docs/DESIGN.md §8.12) against the mock routes (src/mocks/tunnel.ts) under the
// production CSP: a family owner's «Family internet» from upload to working, a module's own sheet (the home network
// opens with step-up and ends no session, the kill switch asks before it ends sessions), and the superadmin's «Hub
// tunnel» with its warnings and a family's broken tunnel.

const stepUp = (page: Page) => page.getByRole('dialog', { name: "Confirm it's you" })
const BAD = '[Interface]\nPrivateKey = (test)\nAddress = 203.0.113.50/32\n\nPostUp = iptables -A FORWARD -j ACCEPT\n\n[Peer]\nPublicKey = (test)\nEndpoint = vpn.example.net:51820\nAllowedIPs = 0.0.0.0/1\n'
const GOOD = '[Interface]\nPrivateKey = (test)\nAddress = 10.66.0.2/32\n\n[Peer]\nPublicKey = (test)\nEndpoint = vpn.example.net:51820\nAllowedIPs = 0.0.0.0/0\n'

/** axe checks the screen once its transitions are over: no serious or critical violation (DESIGN.md §11). */
async function axe(page: Page) {
  await page.waitForTimeout(500)
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
  expect(serious).toEqual([])
}

test('a family owner uploads a profile: refused with its lines, then accepted, connecting, working', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account', 'default', '&tunnel=empty')
  // «Family internet» is the owner's row on «Family», with the tunnel's state at its end.
  const entry = page.getByRole('link', { name: /Family internet/ })
  await expect(entry).toContainText('Not set up')
  await entry.click()
  await expect(page).toHaveURL(/\/account\/internet$/)
  await expect(page.getByRole('heading', { name: 'No tunnel yet' })).toBeVisible()
  await axe(page)

  const file = page.getByTestId('tunnel-file')
  await file.setInputFiles({ name: 'router.conf', mimeType: 'text/plain', buffer: Buffer.from(BAD) })
  await expect(stepUp(page).getByText('To upload the tunnel profile, confirm with your passkey.')).toBeVisible()
  await stepUp(page).getByRole('button', { name: 'Confirm' }).click()
  const problems = page.getByRole('alert').filter({ hasText: "This profile doesn't fit" })
  await expect(problems).toContainText('Line 6:')
  await expect(problems.getByRole('listitem')).toHaveCount(3)

  // The step-up window is open now: the next upload goes straight through.
  await file.setInputFiles({ name: 'router.conf', mimeType: 'text/plain', buffer: Buffer.from(GOOD) })
  await expect(page.getByTestId('tunnel-status')).toContainText('Connecting…')
  // The card reads the tunnel again while the server applies it.
  await expect(page.getByTestId('tunnel-status')).toContainText('Working', { timeout: 15_000 })
  await expect(page.getByRole('button', { name: 'Check' })).toBeVisible()
  // The service is not ticked yet: its row is its name alone, until it goes through the tunnel.
  const browser = page.getByTestId('tunnel-module-browser')
  await expect(browser).not.toContainText('Block if it drops')
  await browser.getByRole('switch', { name: 'Browser' }).click()
  await expect(browser).toContainText('Block if it drops')
  // No session ran yet, so the tick asked nothing.
  await expect(page.getByRole('alertdialog')).toHaveCount(0)

  // Removal: the profile sheet, the confirmation, then the step-up window still open; back to the upload card.
  await page.getByRole('button', { name: /^Profile/ }).click()
  await page.getByRole('dialog', { name: 'Tunnel profile' }).getByRole('button', { name: 'Remove tunnel' }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask).toContainText('Services go direct from the server again.')
  await ask.getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByText('Tunnel removed').first()).toBeVisible()
  await expect(page.getByRole('heading', { name: 'No tunnel yet' })).toBeVisible()
  await csp.expectClean()
})

test('a module’s sheet: the home network opens with step-up and ends no session; the kill switch asks first', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account/internet', 'default', '&tunnel=up')
  await expect(page.getByTestId('tunnel-session-per_alice')).toContainText(/through the tunnel since/)

  // Turning the service off would end both running sessions: T17 asks first, and «Cancel» keeps them.
  await page.getByTestId('tunnel-module-browser').getByRole('switch', { name: 'Browser' }).click()
  const tick = page.getByRole('alertdialog')
  await expect(tick).toContainText('End 2 sessions?')
  await tick.getByRole('button', { name: 'Cancel' }).click()
  await expect(tick).toBeHidden()
  await expect(page.getByTestId('tunnel-module-browser').getByRole('switch', { name: 'Browser' })).toBeChecked()
  await expect(page.getByTestId('tunnel-session-per_bob')).toBeVisible()
  await axe(page)

  const writes: { url: string; body: unknown }[] = []
  page.on('request', (r) => {
    if (r.method() === 'PUT') writes.push({ url: new URL(r.url()).pathname, body: r.postDataJSON() })
  })

  await page.getByRole('button', { name: 'Settings: Browser' }).click()
  const sheet = page.getByRole('dialog', { name: 'Browser in the tunnel' })
  await sheet.getByRole('switch', { name: /Home network/ }).click()
  await expect(stepUp(page).getByText(/open your home network to the service “Browser”/)).toBeVisible()
  await axe(page)
  await stepUp(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet.getByRole('switch', { name: /Home network/ })).toBeChecked()
  // A home-network change keeps the exit address: no «End 2 sessions?», and both sessions run on.
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()
  const row = page.getByTestId('tunnel-module-browser')
  await expect(row).toContainText('home network')
  await expect(row).toContainText('own settings')
  await expect(page.getByTestId('tunnel-session-per_bob')).toBeVisible()

  // Closing it never asks, even once the step-up window has run out.
  await expireStepUp(page)
  // Without the scenario in the URL, so the tab keeps the mock's state (only the step-up window has run out).
  await page.goto('/account/internet')
  await page.getByRole('button', { name: 'Settings: Browser' }).click()
  await expect(sheet.getByRole('switch', { name: /Home network/ })).toBeChecked()
  await sheet.getByRole('switch', { name: /Home network/ }).click()
  await expect(sheet.getByRole('switch', { name: /Home network/ })).not.toBeChecked()
  await expect(page.getByTestId('tunnel-module-browser')).not.toContainText('home network')
  await expect(stepUp(page)).toHaveCount(0)

  // «Direct» moves the sessions' traffic: T17 asks, then the sessions end.
  await sheet.getByRole('radio', { name: /^Direct/ }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask).toContainText('End 2 sessions?')
  await expect(ask).toContainText('Alice and Bob start again with the new address.')
  await ask.getByRole('button', { name: 'End' }).click()
  await expect(sheet.getByRole('radio', { name: /^Direct/ })).toBeChecked()
  await expect(ask).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()
  await expect(page.getByTestId('tunnel-session-per_alice')).toHaveCount(0)

  // The general settings carry the kill switch alone; nothing follows it here, so nothing is asked.
  await page.getByRole('switch', { name: /Block if it drops/ }).click()
  await expect(page.getByRole('switch', { name: /Block if it drops/ })).toBeChecked()
  await expect(page.getByRole('alertdialog')).toHaveCount(0)

  expect(writes).toEqual([
    { url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: null, lan: true } },
    { url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: null, lan: true } },
    { url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: null, lan: false } },
    { url: '/api/account/tunnel/modules/browser', body: { on: true, kill_switch: false, lan: false } },
    { url: '/api/account/tunnel/settings', body: { kill_switch: true } },
  ])
  await csp.expectClean()
})

test('ticking a service on asks before it ends the sessions running the other way, and «Cancel» writes nothing', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account/internet', 'default', '&tunnel=off')
  const writes: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'PUT') writes.push(new URL(r.url()).pathname)
  })
  const tick = page.getByTestId('tunnel-module-browser').getByRole('switch', { name: 'Browser' })
  await expect(tick).not.toBeChecked()
  // The sessions of a service that is off are not the tunnel's: no rows of them under it.
  await expect(page.getByTestId('tunnel-session-per_alice')).toHaveCount(0)
  await tick.click()
  const ask = page.getByRole('alertdialog')
  await expect(ask).toContainText('End 2 sessions?')
  await expect(ask).toContainText('Alice and Bob')
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await expect(ask).toBeHidden()
  await expect(tick).not.toBeChecked()
  expect(writes).toEqual([])

  await tick.click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'End' }).click()
  await expect(tick).toBeChecked()
  expect(writes).toEqual(['/api/account/tunnel/modules/browser'])
  await csp.expectClean()
})

test('the superadmin’s hub tunnel: routes, the deployer’s words, warnings and a family’s broken tunnel', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/admin', 'default', '&hubtunnel=up')
  await page.getByRole('link', { name: /Hub tunnel/ }).click()
  await expect(page).toHaveURL(/\/admin\/tunnel$/)
  await expect(page.getByTestId('tunnel-warning')).toContainText('1 module not connected')
  await expect(page.getByTestId('tunnel-warning')).toContainText('1 family tunnel with an error')
  const photos = page.getByTestId('tunnel-module-photos')
  await expect(photos).toContainText('route error')
  await expect(photos).toContainText('route_refused: 10.77.0.0/24 overlaps')
  await expect(page.getByTestId('tunnel-module-browser')).toContainText('waiting for the tunnel')
  await expect(page.getByTestId('tunnel-module-vault')).toContainText('home network')
  await axe(page)

  const broken = page.getByRole('region', { name: 'Family tunnels with errors' })
  await broken.getByRole('button', { name: 'Remove' }).click()
  await expect(stepUp(page).getByText("To remove a family's broken tunnel, confirm with your passkey.")).toBeVisible()
  await stepUp(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(broken).toHaveCount(0)
  await expect(page.getByTestId('tunnel-warning')).not.toContainText('family tunnel')
  await csp.expectClean()
})

test('a member never sees «Family internet»', async ({ page }) => {
  await open(page, '/account', 'member', '&tunnel=up')
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: /Family internet/ })).toHaveCount(0)
})
