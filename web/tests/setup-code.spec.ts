import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open, openCard, useRealWebAuthn } from './helpers'

// Setup codes (CONTRACT.md "Setup codes") against the mock API, scenario `setup-code`, under the production CSP: the
// linked phone (a personal setup) asks for a phone number (the dial pad), then shows the pairing code the module made,
// read-only with «Copy», and waits: the sheet reads the setup again every 3 s, and the mock app is linked on the third
// read (the done line in place, whichever read it was: "Check" is a GET too); reads that keep failing stop with "Try
// again"; "Sign out" then sends every key empty but the code's, and its toast on a phone sits over the tab bar, clear of
// the large title. The notes have no setup fields (`has_setup: false`): no Setup row and never "Needs setup". With
// FH_SHOTS_DIR=<dir> it saves dark pictures of the steps, the stalled wait, the toast and the notes' card.

/** setupBodies keeps the body of every setup PUT the page sends. */
function setupBodies(page: Page) {
  const bodies: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'PUT' && r.url().endsWith('/setup')) bodies.push(r.postData() ?? '')
  })
  return bodies
}

/** setupReads counts the setup GETs the page sends. */
function setupReads(page: Page) {
  const reads = { n: 0 }
  page.on('request', (r) => {
    if (r.method() === 'GET' && r.url().endsWith('/setup')) reads.n++
  })
  return reads
}

/** toCodeStep opens the linked phone's sheet, types the phone number and confirms the step-up: the code step. */
async function toCodeStep(page: Page) {
  const card = await openCard(page, 'Linked phone')
  await card.getByRole('button', { name: /^My Linked phone/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: Linked phone' })
  await sheet.getByLabel('Phone number').fill('+48 600 000 000')
  await sheet.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
  return sheet
}

const DONE = "You're signed in. To change anything, sign out and set it up again."

/** axeClean fails on serious or critical violations (WCAG 2.1 A and AA). */
async function axeClean(page: Page) {
  const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
  expect(serious).toEqual([])
}

test('a pairing code: the phone, the code with «Copy», linked by itself, then "Sign out" without the code key', async ({ page, context }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const bodies = setupBodies(page)
  await open(page, '/connect', 'setup-code')
  const card = await openCard(page, 'Linked phone')
  const row = card.getByRole('button', { name: /^My Linked phone/ })
  await expect(row).toContainText('Needs setup')
  await row.click()
  const sheet = page.getByRole('dialog', { name: 'Setup: Linked phone' })
  await expect(sheet.getByText('Step 1 of 2')).toBeVisible()
  // A phone number gets the dial pad; the footer of a step before the last talks of the next step, not of saving.
  await expect(sheet.getByLabel('Phone number')).toHaveAttribute('type', 'tel')
  await expect(sheet.getByLabel('Phone number')).toHaveAttribute('inputmode', 'tel')
  await expect(sheet.getByText('The service checks them on the next step.')).toBeVisible()
  await expect(sheet.getByText('The service checks them by itself once you save.')).toHaveCount(0)
  await sheet.getByLabel('Phone number').fill('+48 600 000 000')
  await sheet.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()

  // The waiting step: the code, read-only, with its help and the step's note; "Check" instead of "Save".
  await expect(sheet.getByText('Step 2 of 2')).toBeVisible()
  const group = sheet.getByRole('group', { name: 'Pairing code' })
  await expect(group.getByText('K7QD-2M9X')).toBeVisible()
  await expect(group).toContainText('It works for a few minutes. For a new one, start over.')
  await expect(sheet.getByText('On the phone, open the app, then Linked devices → Link with a code, and type this code.')).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await expect(sheet.getByRole('button', { name: 'Check' })).toBeVisible()
  // The code cannot be selected: «Copy» is the one way to copy it.
  expect(await group.getByText('K7QD-2M9X').evaluate((el) => getComputedStyle(el).userSelect)).toBe('none')
  await group.getByRole('button', { name: 'Copy' }).click()
  await expect(group.getByRole('button', { name: 'Copied' })).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('K7QD-2M9X')

  // The mock app is linked on the third read: the done line in place of the code, and the card follows.
  await expect(sheet.getByText("You're signed in. To change anything, sign out and set it up again.")).toBeVisible({ timeout: 15_000 })
  await expect(group).toBeHidden()
  await expect(row).toContainText('Done')
  await sheet.getByRole('button', { name: 'Sign out' }).click()
  await page.getByRole('alertdialog', { name: 'Sign out of “Linked phone”?' }).getByRole('button', { name: 'Sign out' }).click()
  await expect(page.getByText('Signed out of “Linked phone”').first()).toBeVisible()
  await expect(row).toContainText('Needs setup')
  // (The first PUT of the phone met the step-up and went again after it.)
  expect([...new Set(bodies)]).toEqual(['{"values":{"phone":"+48 600 000 000"}}', '{"values":{"phone":""}}'])
  await csp.expectClean()
})

test('"Check" reads the setup at once with a GET, never a PUT; done, the sheet shows the done line, no toast', async ({ page }) => {
  const csp = await guardCSP(page)
  const bodies = setupBodies(page)
  const reads = setupReads(page)
  await open(page, '/connect', 'setup-code')
  const sheet = await toCodeStep(page)
  const puts = bodies.length
  const before = reads.n
  await sheet.getByRole('button', { name: 'Check' }).click()
  await expect.poll(() => reads.n).toBeGreaterThan(before)
  await sheet.getByRole('button', { name: 'Check' }).click()
  await sheet.getByRole('button', { name: 'Check' }).click()
  await expect(sheet.getByText(DONE)).toBeVisible({ timeout: 15_000 })
  expect(bodies.length).toBe(puts)
  await expect(sheet).toBeVisible()
  await expect(page.getByText('Settings saved')).toHaveCount(0)
  await csp.expectClean()
})

test('reads that fail 5 times in a row stop with "Couldn\'t refresh" and "Try again"; the code stays', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'setup-code')
  // The module stops answering the waiting step's reads (a mock hook), before any of them.
  await page.evaluate(() => localStorage.setItem('fh.mock.setup-down', '1'))
  const reads = setupReads(page)
  const sheet = await toCodeStep(page)
  const start = reads.n
  const alert = sheet.getByRole('alert')
  await expect(alert).toContainText("Couldn't refresh — the code may be out of date.", { timeout: 25_000 })
  await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
  const stopped = reads.n
  expect(stopped - start).toBeGreaterThanOrEqual(5)
  expect(stopped - start).toBeLessThanOrEqual(6) // and a focus read, perhaps
  await page.waitForTimeout(6500)
  expect(reads.n).toBe(stopped)
  await page.evaluate(() => localStorage.removeItem('fh.mock.setup-down'))
  await alert.getByRole('button', { name: 'Try again' }).click()
  await expect(sheet.getByRole('alert')).toHaveCount(0)
  // The beat goes on: the mock app is linked on the third good read.
  await expect(sheet.getByText(DONE)).toBeVisible({ timeout: 15_000 })
  await csp.expectClean()
})

test('on a phone a toast sits over the tab bar, never over the large title', async ({ browser }) => {
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, locale: 'en-US', timezoneId: 'Europe/Warsaw' })
  const page = await ctx.newPage()
  await open(page, '/connect', 'setup-code')
  const sheet = await toCodeStep(page)
  await expect(sheet.getByText(DONE)).toBeVisible({ timeout: 15_000 })
  await sheet.getByRole('button', { name: 'Sign out' }).click()
  await page.getByRole('alertdialog', { name: 'Sign out of “Linked phone”?' }).getByRole('button', { name: 'Sign out' }).click()
  const toast = page.locator('[popover]').getByText('Signed out of “Linked phone”')
  await expect(toast).toBeVisible()
  const title = await page.getByRole('heading', { level: 1, name: 'Services' }).boundingBox()
  const box = await toast.boundingBox()
  if (!title || !box) throw new Error('no title or toast box')
  expect(box.y).toBeGreaterThan(title.y + title.height)
  expect(box.y + box.height).toBeLessThanOrEqual(844 - 49)
  await ctx.close()
})

test('a service without setup fields has no Setup row and never "Needs setup"', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'setup-code')
  const card = await openCard(page, 'Notes')
  await expect(card.getByText('Working')).toBeVisible()
  await expect(card.getByText('Needs setup')).toHaveCount(0)
  await expect(card.getByRole('button', { name: /^Setup/ })).toHaveCount(0)
  // The switch is the owner's, as on every card.
  await expect(card.getByRole('switch', { name: 'On for the family' })).toBeVisible()
  await csp.expectClean()
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: the code step has no serious axe violations (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    await open(page, '/connect', 'setup-code')
    const card = await openCard(page, 'Linked phone')
    await card.getByRole('button', { name: /^My Linked phone/ }).click()
    const sheet = page.getByRole('dialog', { name: 'Setup: Linked phone' })
    await sheet.getByLabel('Phone number').fill('+48 600 000 000')
    await sheet.getByRole('button', { name: 'Next' }).click()
    await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
    await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
    await page.waitForTimeout(500)
    await axeClean(page)
  })
}

test('pictures of the code step and of a service without setup, dark (FH_SHOTS_DIR)', async ({ browser }) => {
  const dir = process.env.FH_SHOTS_DIR
  test.skip(!dir, 'set FH_SHOTS_DIR to save pictures')
  for (const [name, viewport] of [
    ['phone', { width: 390, height: 844 }],
    ['desktop', { width: 1280, height: 860 }],
  ] as const) {
    const ctx = await browser.newContext({ viewport, deviceScaleFactor: 2, colorScheme: 'dark', locale: 'en-US', timezoneId: 'Europe/Warsaw', ...(name === 'phone' && { hasTouch: true, isMobile: true }) })
    await ctx.addInitScript(() => localStorage.setItem('fh.theme', 'dark'))
    const page = await ctx.newPage()
    await open(page, '/connect', 'setup-code')
    const notes = await openCard(page, 'Notes')
    await notes.scrollIntoViewIfNeeded()
    await page.waitForTimeout(700)
    await page.screenshot({ path: `${dir}/no-setup-${name}.png` })
    const card = await openCard(page, 'Linked phone')
    await card.getByRole('button', { name: /^My Linked phone/ }).click()
    const sheet = page.getByRole('dialog', { name: 'Setup: Linked phone' })
    await expect(sheet.getByText('The service checks them on the next step.')).toBeVisible()
    await page.waitForTimeout(700)
    await page.screenshot({ path: `${dir}/phone-step-${name}.png` })
    await sheet.getByLabel('Phone number').fill('+48 600 000 000')
    await sheet.getByRole('button', { name: 'Next' }).click()
    await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
    await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
    await page.waitForTimeout(700)
    await page.screenshot({ path: `${dir}/code-step-${name}.png` })
    await expect(sheet.getByText(DONE)).toBeVisible({ timeout: 15_000 })
    await page.waitForTimeout(500)
    await page.screenshot({ path: `${dir}/done-${name}.png` })
    await ctx.close()
  }
})

test('pictures of a phone in Russian, dark: the card, reads that stopped, the toast (FH_SHOTS_DIR)', async ({ browser }) => {
  const dir = process.env.FH_SHOTS_DIR
  test.skip(!dir, 'set FH_SHOTS_DIR to save pictures')
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, colorScheme: 'dark', locale: 'ru-RU', timezoneId: 'Europe/Warsaw', hasTouch: true, isMobile: true })
  await ctx.addInitScript(() => {
    localStorage.setItem('fh.theme', 'dark')
    localStorage.setItem('fh.lang', 'ru')
  })
  const page = await ctx.newPage()
  await open(page, '/connect', 'setup-code')
  const card = page.getByRole('region', { name: 'Linked phone' })
  await card.getByRole('button', { name: /^Linked phone: / }).click()
  await expect(card.getByRole('button', { name: /^Мой Linked phone/ })).toContainText('Нужна настройка')
  await page.waitForTimeout(700)
  await page.screenshot({ path: `${dir}/ru-card-phone.png` })
  await page.evaluate(() => localStorage.setItem('fh.mock.setup-down', '1'))
  await card.getByRole('button', { name: /^Мой Linked phone/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Настройка: Linked phone' })
  await expect(sheet.getByText('Сервис проверит данные на следующем шаге.')).toBeVisible()
  await page.waitForTimeout(700)
  await page.screenshot({ path: `${dir}/ru-phone-step-phone.png` })
  await sheet.getByLabel('Phone number').fill('+48 600 000 000')
  await sheet.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(sheet.getByRole('alert')).toContainText('Не удалось обновить', { timeout: 25_000 })
  await page.waitForTimeout(700)
  await page.screenshot({ path: `${dir}/ru-stalled-phone.png` })
  await page.evaluate(() => localStorage.removeItem('fh.mock.setup-down'))
  await sheet.getByRole('alert').getByRole('button').click()
  await expect(sheet.getByRole('button', { name: 'Выйти' })).toBeVisible({ timeout: 15_000 })
  await page.waitForTimeout(500)
  await page.screenshot({ path: `${dir}/ru-done-phone.png` })
  await sheet.getByRole('button', { name: 'Выйти' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Выйти' }).click()
  await expect(page.locator('[popover]').getByText(/Linked phone/)).toBeVisible()
  await page.waitForTimeout(400)
  await page.screenshot({ path: `${dir}/ru-toast-phone.png` })
  await ctx.close()
})
