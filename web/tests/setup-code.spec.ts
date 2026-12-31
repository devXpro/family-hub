import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open, openCard, useRealWebAuthn } from './helpers'

// Setup codes (CONTRACT.md "Setup codes") against the mock API, scenario `setup-code`, under the production CSP: the
// linked phone (a personal setup) asks for a phone number, then shows the pairing code the module made, read-only with
// «Copy», and waits: the sheet reads the setup again every 3 s, and the mock app is linked on the third read (the done
// line in place); "Sign out" then sends every key empty but the code's. The notes have no setup fields (`has_setup: false`): no Setup row and
// never "Needs setup". With FH_SHOTS_DIR=<dir> it saves dark pictures of the code step and of the notes' card.

/** setupBodies keeps the body of every setup PUT the page sends. */
function setupBodies(page: Page) {
  const bodies: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'PUT' && r.url().endsWith('/setup')) bodies.push(r.postData() ?? '')
  })
  return bodies
}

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

test('"Check" reads the setup at once with a PUT of no values', async ({ page }) => {
  const csp = await guardCSP(page)
  const bodies = setupBodies(page)
  await open(page, '/connect', 'setup-code')
  const card = await openCard(page, 'Linked phone')
  await card.getByRole('button', { name: /^My Linked phone/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: Linked phone' })
  await sheet.getByLabel('Phone number').fill('+48 600 000 000')
  await sheet.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
  const before = bodies.length
  await sheet.getByRole('button', { name: 'Check' }).click()
  await expect.poll(() => bodies.length).toBe(before + 1)
  expect(bodies.at(-1)).toBe('{"values":{}}')
  await csp.expectClean()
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
    await sheet.getByLabel('Phone number').fill('+48 600 000 000')
    await sheet.getByRole('button', { name: 'Next' }).click()
    await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
    await expect(sheet.getByText('K7QD-2M9X')).toBeVisible()
    await page.waitForTimeout(700)
    await page.screenshot({ path: `${dir}/code-step-${name}.png` })
    await ctx.close()
  }
})
