import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open } from './helpers'

// Pending confirmations against the mock API (scenario `confirms`: three open questions of Alice's, one of Bob's that she
// never sees, and her iPhone with key fingerprints), under the production CSP like every browser test. The mock hub
// follows the hub's rules: deny from any session, approve only what is `requires: any` without a bundle and after a fresh
// passkey (the mock's fake prompt answers after a short wait).

interface MockDb {
  confirms: { id: string; decided?: { decision: string; via: string } }[]
}

/** mockSaved waits until the mock hub has stored a change: its state is in sessionStorage, written after its answer. */
async function mockSaved(page: Page, saved: (db: MockDb) => boolean) {
  await expect
    .poll(async () => saved(await page.evaluate(() => JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as MockDb)))
    .toBe(true)
}
const decided = (id: string) => (db: MockDb) => db.confirms.find((c) => c.id === id)?.decided

/** The sidebar of a desktop window (the tests run at 1280 px). */
const nav = (page: Page) => page.getByRole('navigation', { name: /^(Sections|Bereiche|Sekcje)$/ })

test('"Family" carries a dot and a row with the number of open questions; the row opens the list', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account', 'confirms')
  const row = page.getByRole('link', { name: /Confirmations/ })
  await expect(row).toBeVisible()
  await expect(row).toContainText('3') // Bob's question is not Alice's
  await expect(row).toContainText('Waiting for your answer')
  await expect(nav(page).getByRole('link', { name: 'Family' }).locator('.bg-danger')).toHaveCount(1)
  await row.click()
  await expect(page).toHaveURL(/\/account\/confirmations$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Confirmations' })).toBeVisible()
  await csp.expectClean()
})

test('a hub without confirmations has no row and no dot', async ({ page }) => {
  await open(page, '/account', 'tabs')
  await expect(page.getByText('Notifications and calls').first()).toBeVisible()
  await expect(page.getByRole('link', { name: /Confirmations/ })).toHaveCount(0)
  await expect(nav(page).getByRole('link', { name: 'Family' }).locator('.bg-danger')).toHaveCount(0)
})

test('each question shows its service, title, lines, code, when it ends and the receiver; Bob’s is not there', async ({ page }) => {
  await open(page, '/account/confirmations', 'confirms')
  const web = page.getByRole('region', { name: 'Chores' })
  await expect(web.getByText('Hand over the chores?')).toBeVisible()
  await expect(web.getByText('To: Bob')).toBeVisible()
  await expect(web.getByText('Until: Sunday')).toBeVisible()
  await expect(web.getByText('4821')).toBeVisible()
  await expect(web.getByText(/^Expires in 5 min/)).toBeVisible()
  await expect(page.getByText('Secret of Bob')).toHaveCount(0)
  await expect(page.getByText('Receiver: Mac (Agent)')).toBeVisible()
  await expect(page.getByText('Fingerprint: YWKM KTLR HZN7 PWC2')).toBeVisible()
})

test('a question that needs the phone says so and cannot be approved here, but can be denied', async ({ page }) => {
  await open(page, '/account/confirmations', 'confirms')
  const card = page.getByRole('region', { name: 'Chores' }).filter({ hasText: 'Show the door code?' })
  await expect(card.getByText('Approve on your iPhone in the Family Hub app.')).toBeVisible()
  await expect(card.getByRole('button', { name: /^Approve/ })).toHaveCount(0)
  await expect(card.getByText('K7QX')).toBeVisible()
  await card.getByRole('button', { name: /^Deny/ }).click()
  await expect(page.getByText('Denied').first()).toBeVisible()
  await expect(page.getByText('Show the door code?')).toHaveCount(0)
  await mockSaved(page, (db) => decided('ntf_phone')(db)?.decision === 'denied')
})

test('Deny needs no passkey and reaches the hub with the session', async ({ page }) => {
  await open(page, '/account/confirmations', 'confirms')
  const card = page.getByRole('region', { name: 'Chores' }).filter({ hasText: 'Hand over the chores?' })
  await card.getByRole('button', { name: /^Deny/ }).click()
  await expect(page.getByText('Denied').first()).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await mockSaved(page, (db) => decided('ntf_web')(db)?.via === 'session')
})

test('Approve of a question for the web asks for the passkey, then goes through', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account/confirmations', 'confirms')
  const card = page.getByRole('region', { name: 'Chores' }).filter({ hasText: 'Hand over the chores?' })
  await card.getByRole('button', { name: /^Approve/ }).click()
  const dialog = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(dialog).toContainText('To approve a request from Chores, confirm with Face ID or Touch ID.')
  await dialog.getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByText('Approved').first()).toBeVisible()
  await expect(page.getByText('Hand over the chores?')).toHaveCount(0)
  await mockSaved(page, (db) => decided('ntf_web')(db)?.via === 'passkey')
  await csp.expectClean()
})

test('a cancelled passkey leaves the question open and undecided', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.mock.webauthn', 'cancel'))
  await open(page, '/account/confirmations', 'confirms')
  const card = page.getByRole('region', { name: 'Chores' }).filter({ hasText: 'Hand over the chores?' })
  await card.getByRole('button', { name: /^Approve/ }).click()
  const dialog = page.getByRole('dialog', { name: "Confirm it's you" })
  await dialog.getByRole('button', { name: 'Confirm' }).click()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(card.getByText('Hand over the chores?')).toBeVisible()
  expect(await page.evaluate(() => JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}').confirms.find((c: { id: string }) => c.id === 'ntf_web').decided)).toBeUndefined()
})

test('when the last question is answered, the list says so and the dot goes', async ({ page }) => {
  await open(page, '/account/confirmations', 'confirms')
  for (const left of [2, 1, 0]) {
    await page.getByRole('button', { name: /^Deny/ }).first().click()
    await expect(page.getByRole('button', { name: /^Deny/ })).toHaveCount(left)
  }
  await expect(page.getByText('Nothing to confirm')).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Family' }).locator('.bg-danger')).toHaveCount(0)
})

test('the devices page shows the key fingerprints of the iPhone, read-only', async ({ page }) => {
  await open(page, '/account/notifications', 'confirms')
  const phone = page.getByRole('region', { name: 'iPhone' })
  await expect(phone.getByText('Signing key')).toBeVisible()
  await expect(phone.getByText('YWKM KTLR HZN7 PWC2')).toBeVisible()
  await expect(phone.getByText('Encryption key')).toBeVisible()
  await expect(phone.getByText('B3DF 6SAX B3X2 OPHT')).toBeVisible()
  const watch = page.getByRole('region', { name: 'Apple Watch' })
  await expect(watch.getByText('Signing key')).toHaveCount(0)
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the list and on the devices with keys (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    for (const [path, text] of [
      ['/account/confirmations', 'Hand over the chores?'],
      ['/account', 'Waiting for your answer'],
      ['/account/notifications', 'Signing key'],
    ] as const) {
      await open(page, path, 'confirms')
      await expect(page.getByText(text).first()).toBeVisible()
      await page.waitForTimeout(500)
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
      const serious = result.violations
        .filter((v) => v.impact === 'serious' || v.impact === 'critical')
        .map((v) => `${path} ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
  })
}
