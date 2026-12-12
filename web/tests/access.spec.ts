import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open, openCard, useRealWebAuthn } from './helpers'

// The owner's "Who can use it" on /connect against the mock API (the school diary is open to the family, the photo
// album is kept to Alice and Bob), under the production CSP like every browser test: a violation or a page error
// fails the test. The mock's step-up is a real WebAuthn ceremony with Chrome's virtual authenticator.

interface MockDb {
  switches: { module: string; account: string; access?: { mode: string; people?: string[] } }[]
}

/** mockAccess waits until the mock hub has stored the family's access of a module (its state is written after its answer). */
function mockAccess(page: Page, module: string) {
  const read = async () => (await page.evaluate(() => JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as MockDb)).switches.find((s) => s.module === module && s.account === 'acc_family')?.access
  return { read }
}

test('the owner picks selected people, ticks a member and saves after Face ID', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  const row = school.getByRole('button', { name: /^Who can use it/ })
  await expect(row).toContainText('Whole family')
  // The photo album is kept to Alice and Bob.
  const photos = await openCard(page, 'Photo album')
  await expect(photos.getByRole('button', { name: /^Who can use it/ })).toContainText('You, Bob')

  await row.click()
  const sheet = page.getByRole('dialog', { name: 'Who can use it' })
  await expect(sheet.getByRole('radio', { name: 'Whole family' })).toBeChecked()
  await expect(sheet.getByRole('checkbox')).toHaveCount(0)
  await sheet.getByRole('radio', { name: 'Selected people' }).click()
  // The owner first, ticked and locked; then a tick per member.
  const owner = sheet.getByRole('checkbox', { name: /^Alice/ })
  await expect(owner).toHaveAttribute('aria-checked', 'true')
  await expect(owner).toHaveAttribute('aria-disabled', 'true')
  await expect(owner).toContainText('Owner · always has access')
  await expect(sheet.getByText('People you leave out lose their connections to this service at once. Their data in it stays.')).toBeVisible()
  await sheet.getByRole('checkbox', { name: 'Bob' }).click()
  await expect(sheet.getByRole('checkbox', { name: 'Bob' })).toBeChecked()
  await sheet.getByRole('button', { name: 'Save' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByText('Saved').first()).toBeVisible()
  await expect(row).toContainText('You, Bob')
  const stored = mockAccess(page, 'school')
  await expect.poll(stored.read).toEqual({ mode: 'selected', people: ['per_bob'] })

  // And back to the whole family: the list goes, the row follows, nobody is asked again within the step-up window.
  await row.click()
  await sheet.getByRole('radio', { name: 'Whole family' }).click()
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row).toContainText('Whole family')
  await expect.poll(stored.read).toBeUndefined()
  await csp.expectClean()
})

test('a cancelled Face ID sends nothing and keeps the sheet', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  await school.getByRole('button', { name: /^Who can use it/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Who can use it' })
  await sheet.getByRole('radio', { name: 'Selected people' }).click()
  await sheet.getByRole('checkbox', { name: 'Bob' }).click()
  await sheet.getByRole('button', { name: 'Save' }).click()
  const confirm = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(confirm).toContainText('To change who can use “School diary”')
  await confirm.getByRole('button', { name: 'Cancel' }).click()
  await expect(confirm).toBeHidden()
  await expect(sheet).toBeVisible()
  await expect(sheet.getByRole('checkbox', { name: 'Bob' })).toBeChecked()
  expect(await mockAccess(page, 'school').read()).toBeUndefined()
  await csp.expectClean()
})

test('a member sees no "Who can use it"', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'member')
  const school = await openCard(page, 'School diary')
  await expect(school.getByRole('button', { name: /^Connect|Assistants/ }).first()).toBeVisible()
  await expect(page.getByRole('button', { name: /Who can use it/ })).toHaveCount(0)
  await csp.expectClean()
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: the access sheet has no serious axe violations (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    await open(page, '/connect')
    const photos = await openCard(page, 'Photo album')
    await expect(photos.getByRole('button', { name: /^Who can use it/ })).toContainText('You, Bob')
    for (const wholeFamily of [false, true]) {
      if (wholeFamily) {
        // The same sheet with the people list closed, in the whole-family mode, passes too.
        await page.getByRole('dialog', { name: 'Who can use it' }).getByRole('radio', { name: 'Whole family' }).click()
      } else {
        await photos.getByRole('button', { name: /^Who can use it/ }).click()
      }
      const sheet = page.getByRole('dialog', { name: 'Who can use it' })
      await expect(sheet).toBeVisible()
      await expect(sheet.getByRole('checkbox', { name: /^Alice/ })).toHaveCount(wholeFamily ? 0 : 1)
      await page.waitForTimeout(500)
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
      const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
  })
}

test('Arabic mirrors the row and the sheet', async ({ page }) => {
  const csp = await guardCSP(page)
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'ar'))
  // /connect#<id> opens that card.
  await open(page, '/connect#school')
  await expect(page.locator('html')).toHaveAttribute('dir', 'rtl')
  // The row: its title at the start (the right edge), its value and chevron after it (to the left).
  const row = page.getByRole('button', { name: /^من يمكنه استخدامها/ })
  await expect(row).toBeVisible()
  const rowBox = await row.boundingBox()
  const titleBox = await row.getByText('من يمكنه استخدامها', { exact: true }).boundingBox()
  const chevronBox = await row.locator('svg').last().boundingBox()
  expect(rowBox && titleBox && chevronBox).toBeTruthy()
  if (rowBox && titleBox && chevronBox) {
    expect(titleBox.x + titleBox.width).toBeGreaterThan(rowBox.x + rowBox.width / 2)
    expect(chevronBox.x + chevronBox.width).toBeLessThan(rowBox.x + rowBox.width / 2)
  }
  await row.click()
  const sheet = page.getByRole('dialog', { name: 'من يمكنه استخدامها' })
  await expect(sheet).toBeVisible()
  await sheet.getByRole('radio', { name: 'أشخاص محدّدون' }).click()
  // The locked owner: the name at the start (right), the lock and the check at the end (left).
  const owner = sheet.getByRole('checkbox', { name: /^Alice/ })
  await expect(owner).toBeVisible()
  const ownerBox = await owner.boundingBox()
  const nameBox = await owner.getByText('Alice', { exact: true }).boundingBox()
  const lockBox = await owner.locator('svg').first().boundingBox()
  const checkBox = await owner.locator('svg').last().boundingBox()
  expect(ownerBox && nameBox && lockBox && checkBox).toBeTruthy()
  if (ownerBox && nameBox && lockBox && checkBox) {
    expect(nameBox.x + nameBox.width).toBeGreaterThan(ownerBox.x + ownerBox.width / 2)
    expect(lockBox.x).toBeLessThan(ownerBox.x + ownerBox.width / 2)
    expect(checkBox.x).toBeLessThan(lockBox.x)
  }
  await csp.expectClean()
})
