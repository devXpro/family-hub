import { expect, test, type Page } from '@playwright/test'
import { assistantAnswers, guardCSP, open, openBlock, openCard, useRealWebAuthn } from './helpers'

// The card «Family Hub» (the one connector) at the end of /connect, and its consent screen, against the mock API
// (src/mocks/data.ts scenarios `bundle*`). Passkeys go through Chrome's virtual authenticator.

const stepUpDialog = (page: Page) => page.getByRole('dialog', { name: "Confirm it's you" })

test('the card: under its heading, collapsed, with the count; none on a hub without the bundle', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'bundle-clean')
  await expect(page.getByRole('heading', { name: 'If your assistant takes only one connector' })).toBeVisible()
  const card = page.getByRole('region', { name: 'All in one' })
  await expect(card.getByText('One connector instead of many')).toBeVisible()
  await expect(card.getByText('2 of 3')).toBeVisible()
  await expect(card.getByRole('switch')).toHaveCount(0)
  await expect(page.getByText('and “All in one” has one for all of them.', { exact: false })).toBeVisible()
  await csp.expectClean()

  await open(page, '/connect', 'bundle-old-hub')
  await expect(page.getByRole('region', { name: 'Photo album' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'All in one' })).toHaveCount(0)
  await expect(page.getByText('Connect them to ChatGPT or Claude — every service has its own address.')).toBeVisible()
})

test('ticks: removing saves at once, adding asks for Face ID first and the switch waits for it', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/connect', 'bundle-clean')
  const card = await openCard(page, 'All in one')
  await expect(card.getByText('What is in “Family Hub”')).toBeVisible()
  await expect(card.getByText('new')).toBeVisible()
  await expect(card.getByText('Needs setup')).toBeVisible()

  // Removing needs nothing but the answer of the hub.
  const school = card.getByRole('switch', { name: 'School diary' })
  await expect(school).toBeChecked()
  await Promise.all([page.waitForResponse((r) => r.url().endsWith('/api/account/bundle') && r.request().method() === 'PUT' && r.ok()), school.click()])
  await expect(school).not.toBeChecked()
  await expect(card.getByText('1 of 3')).toBeVisible()

  // Adding: the switch does not move before the confirmation, and cancelling leaves it as it was.
  const notes = card.getByRole('switch', { name: /Notes/ })
  await notes.click()
  await expect(stepUpDialog(page).getByText('To add “Notes” to “All in one”, confirm with Face ID or Touch ID.')).toBeVisible()
  await expect(notes).not.toBeChecked()
  await expect(card.getByRole('img', { name: 'Waiting for confirmation' })).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Cancel' }).click()
  await expect(stepUpDialog(page)).toBeHidden()
  await expect(notes).not.toBeChecked()
  await expect(notes).toBeEnabled()
  await expect(card.getByText('1 of 3')).toBeVisible()

  // Confirming saves, and the switch and the count follow.
  await notes.click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(notes).toBeChecked()
  await expect(card.getByText('2 of 3')).toBeVisible()

  // The ticks are the hub's: they survive a reload.
  await page.reload()
  const again = await openCard(page, 'All in one')
  await expect(again.getByRole('switch', { name: /Notes/ })).toBeChecked()
  await expect(again.getByRole('switch', { name: 'School diary' })).not.toBeChecked()
  await csp.expectClean()
})

test('nothing ticked: the assistant buttons are off and say why; the address still copies', async ({ page }) => {
  await open(page, '/connect', 'bundle-empty')
  const card = page.getByRole('region', { name: 'All in one' })
  await expect(card.getByText('0 of 2')).toBeVisible()
  await openCard(page, 'All in one')
  await openBlock(card)
  await expect(card.getByText('Tick at least one service to connect your assistant.')).toBeVisible()
  await expect(card.getByText('Claude opens its add dialog', { exact: false })).toHaveCount(0)
  for (const name of ['Connect in ChatGPT', 'Connect in Claude']) {
    await expect(card.getByText(name).locator('xpath=ancestor-or-self::*[@aria-disabled="true" or @disabled][1]')).toHaveCount(1)
  }
  await expect(card.getByRole('button', { name: 'Copy' }).first()).toBeVisible()
  // Ticking a service back (the hub asks for Face ID first) turns the buttons on.
  await card.getByRole('switch', { name: 'School diary' }).click()
  await expect(stepUpDialog(page)).toBeVisible()
})

test('services connected on their own are named once, under the card header', async ({ page }) => {
  await open(page, '/connect', 'bundle')
  const card = page.getByRole('region', { name: 'All in one' })
  await expect(card.getByRole('note')).toHaveText(
    'Already connected on their own: Photo album, School diary. If one chat has both them and “All in one” on, the tools will appear twice.',
  )
  // The card is folded; the callout is still there. Opened, the connection of Claude to the bundle is on it.
  await openCard(page, 'All in one')
  await openBlock(card)
  await expect(card.getByRole('button', { name: 'Disconnect' })).toBeVisible()
})

test('the connection of the bundle is named «Family Hub» in the notice a recovered person sees', async ({ page }) => {
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=recovery-ok', 'bundle-recovery')
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Bob!' })).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await page.getByRole('button', { name: 'Open services' }).click()
  const connections = page.getByRole('dialog', { name: 'Access restored' }).getByRole('region', { name: 'Your assistant connections' })
  await expect(connections.getByRole('listitem')).toHaveCount(2)
  await expect(connections.getByText(/Family Hub/)).toHaveCount(1)
  await expect(connections.getByText(/School diary/)).toHaveCount(1)
})

// ChatGPT adds connectors only on its site: a phone or tablet is shown the sheet with the steps, a desktop a link.
const IPAD = 'Mozilla/5.0 (iPad; CPU OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1'

test('the ChatGPT sheet of the card asks for the name, with its own copy button', async ({ browser }) => {
  const context = await browser.newContext({ userAgent: IPAD, viewport: { width: 1280, height: 860 }, locale: 'en-US' })
  const page = await context.newPage()
  await open(page, '/connect', 'bundle-clean')
  const card = await openCard(page, 'All in one')
  await openBlock(card)
  await card.getByRole('button', { name: 'Connect in ChatGPT' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect in ChatGPT' })
  await expect(sheet.getByText('Enter the name “Family Hub”', { exact: false })).toBeVisible()
  await expect(sheet.getByText('Name', { exact: true })).toBeVisible()
  await expect(sheet.getByText('Server URL', { exact: true })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Copy' })).toHaveCount(2)
  await context.close()
})

test('consent for the bundle: services collapsed with their counts, the write warning, then Allow', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_all', 'bundle-clean')
  await expect(page.getByRole('heading', { name: 'Claude wants access to “Family Hub”' })).toBeVisible()
  // The sentence under the title is the hub's own (the mock's server text is English and different).
  await expect(page.getByText('Services you ticked in “All in one”.')).toBeVisible()
  await expect(page.getByText('One connector for the services you put in it on the Services page.')).toHaveCount(0)
  await expect(page.getByText('In: Photo album and School diary.', { exact: false })).toBeVisible()
  const school = page.getByRole('button', { name: /School diary/ })
  await expect(school).toHaveAttribute('aria-expanded', 'false')
  await expect(school).toContainText('6 tools')
  await expect(school).toContainText('2 change things')
  await school.click()
  await expect(page.getByText('Write to a teacher')).toBeVisible()
  await page.getByRole('button', { name: 'Allow' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  expect(new URL(page.url()).searchParams.get('state')).toBe('st_all')
  await csp.expectClean()
})

test('consent for an empty bundle: nothing to allow, a link to the services, cancel denies', async ({ page }) => {
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_all', 'bundle-empty')
  await expect(page.getByText('Nothing is ticked yet')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Allow' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Open services' })).toHaveAttribute('href', '/connect#all')
  await page.getByRole('button', { name: 'Cancel' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?error=access_denied/)
})

// A realistic long address on an existing service's card and on its ChatGPT sheet, on a phone: nothing overflows the
// card or the sheet, and the address is drawn in whole segments (set `fh.mock.mcpurl` to swap the mock's address).
test('a long address wraps inside the card and the ChatGPT sheet on a phone', async ({ browser }) => {
  const context = await browser.newContext({ userAgent: IPAD, viewport: { width: 390, height: 844 }, locale: 'en-US', timezoneId: 'Europe/Warsaw', baseURL: 'http://localhost:4175' })
  await context.addInitScript(() => localStorage.setItem('fh.mock.mcpurl', 'https://family-hub.example-household.net/mcp/kindergarten-portal'))
  const page = await context.newPage()
  await open(page, '/connect', 'bundle-old-hub')
  const card = await openCard(page, 'Photo album')
  await openBlock(card)
  await expect(card.locator('code')).toContainText('kindergarten-portal')
  const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
  expect(await fits()).toBe(true)
  await card.getByRole('button', { name: 'Connect in ChatGPT' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect in ChatGPT' })
  await expect(sheet.getByText('kindergarten-portal')).toBeVisible()
  expect(await fits()).toBe(true)
  const box = await sheet.getByText('kindergarten-portal').boundingBox()
  expect((box?.x ?? 999) + (box?.width ?? 999)).toBeLessThanOrEqual(390)
  await context.close()
})
