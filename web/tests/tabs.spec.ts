import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open, openCard } from './helpers'

// Module tabs and "Notifications and calls" against the mock API (scenarios `tabs` and `tabs-member`: a module "chores"
// with a tab and pushes, the photo album that only banners, and the viewer's iPhone and Apple Watch), under the
// production CSP like every browser test: a violation or a page error fails the test.

/** mockSaved waits until the mock hub has stored a change: its state is in sessionStorage, written after its answer. */
async function mockSaved(page: Page, saved: (db: MockDb) => boolean) {
  await expect
    .poll(async () => saved(await page.evaluate(() => JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as MockDb)))
    .toBe(true)
}

interface MockDb {
  notify: { switches: Record<string, { call?: boolean }>; devices: { id: string; ring: boolean }[] }
  pins?: Record<string, boolean>
  failPin?: number
}

/** The sidebar of a desktop window (the tests run at 1280 px). */
const nav = (page: Page) => page.getByRole('navigation', { name: /^(Sections|Bereiche|Sekcje)$/ })

test('the tab of a module comes first in the sidebar, "/" lands on it, and the document is drawn in the hub’s look', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/', 'tabs')
  await expect(page).toHaveURL(/\/tab\/chores$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  const links = await nav(page).getByRole('link').allInnerTexts()
  expect(links.map((l) => l.trim())).toEqual(['Chores', 'Services', 'Family', 'Admin'])
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveAttribute('aria-current', 'page')

  const today = page.getByRole('region', { name: 'Today' })
  await expect(today.getByText('Dishes')).toBeVisible()
  await expect(today.getByText('Alice · by 7 pm')).toBeVisible()
  await expect(today.getByText('in 2 h')).toBeVisible()
  await expect(today.getByText('🍽️')).toBeVisible()
  await expect(today.getByText('Soon')).toBeVisible()
  await expect(today.getByText('Overdue')).toBeVisible()
  await expect(page.getByText('The list updates every minute.')).toBeVisible()
  await csp.expectClean()
})

test('a member sees the tab of a service that is on for the family', async ({ page }) => {
  await open(page, '/', 'tabs-member')
  await expect(page).toHaveURL(/\/tab\/chores$/)
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Admin' })).toHaveCount(0)
})

test('without a module that has a tab, "/" still lands on "Services"', async ({ page }) => {
  await open(page, '/')
  await expect(page).toHaveURL(/\/connect$/)
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('every string of a module is plain text: markup is shown as it is and nothing is parsed', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs')
  const ideas = page.getByRole('region', { name: 'Ideas' })
  await expect(ideas.getByText('<b>Bold?</b> & <script>alert(1)</script>')).toBeVisible()
  await expect(ideas.getByText('<img src=x onerror=alert(1)> is only text here')).toBeVisible()
  await expect(page.locator('main img, main script, main b')).toHaveCount(0)
  await csp.expectClean()
})

test('an action without a question runs at once: the new document and the toast', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Today' })
  await today.getByRole('button', { name: 'Actions for Dishes' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Done' }).click()
  await expect(page.getByText('Marked done').first()).toBeVisible()
  await expect(today.getByText('Done').first()).toBeVisible()
  // Done: its actions are gone with it.
  await expect(today.getByRole('button', { name: 'Actions for Dishes' })).toHaveCount(0)
})

test('an action without a document in the answer loads the tab again', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Today' })
  await today.getByRole('button', { name: 'Actions for Dishes' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Tomorrow' }).click()
  await expect(page.getByText('Moved to tomorrow').first()).toBeVisible()
  await expect(today.getByText('tomorrow', { exact: true })).toBeVisible()
  await expect(today.getByText('in 2 h')).toHaveCount(0)
})

test('an action with a question asks it first, in a destructive sheet; cancel keeps the row, confirm removes it', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Today' })
  await today.getByRole('button', { name: 'Actions for Dishes' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('Delete "Dishes" from the list?')).toBeVisible()
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await expect(ask).toHaveCount(0)
  await expect(today.getByText('Dishes')).toBeVisible()

  await today.getByRole('button', { name: 'Actions for Dishes' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('Deleted').first()).toBeVisible()
  await expect(today.getByText('Dishes')).toHaveCount(0)
  await expect(today.getByText('Take out the trash')).toBeVisible()
})

test('a refused action shows the module’s own sentence and keeps the document', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Today' })
  await today.getByRole('button', { name: 'Actions for Take out the trash' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Hand over' }).click()
  await expect(page.getByText('Chores can be handed over on Mondays only.').first()).toBeVisible()
  await expect(today.getByText('Overdue')).toBeVisible()
})

test('a link shows its host first and opens in a new tab only after the person confirms', async ({ page, context }) => {
  await context.route('https://example.com/**', (r) => r.fulfill({ status: 200, contentType: 'text/html', body: '<!doctype html><title>Recipe</title><p>Pancakes</p>' }))
  await open(page, '/tab/chores', 'tabs')
  const popups: string[] = []
  context.on('page', (p) => popups.push(p.url()))
  await page.getByRole('button', { name: /Pancakes for breakfast/ }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('example.com opens in a new tab.')).toBeVisible()
  expect(popups).toEqual([])
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await expect(ask).toHaveCount(0)
  expect(popups).toEqual([])

  await page.getByRole('button', { name: /Pancakes for breakfast/ }).click()
  const [popup] = await Promise.all([context.waitForEvent('page'), page.getByRole('alertdialog').getByRole('button', { name: 'Open' }).click()])
  await popup.waitForLoadState()
  expect(popup.url()).toBe('https://example.com/recipes/pancakes')
  // noopener: the new tab has no window.opener.
  expect(await popup.evaluate(() => window.opener)).toBeNull()
})

test('the tab speaks the language of the person: its label and its document', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'pl'))
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('heading', { level: 1, name: 'Zadania na tydzień' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Obowiązki' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Dzisiaj' })).toBeVisible()
})

test('a language the manifest has no label for gets its English label and the module’s English document', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'de'))
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
})

test('a module with no tab is not found, and one switched off says so while its tab leaves the sidebar', async ({ page }) => {
  await open(page, '/tab/photos', 'tabs')
  await expect(page.getByText("This page doesn't exist").first()).toBeVisible()
  await open(page, '/tab/nowhere', 'tabs')
  await expect(page.getByText("This page doesn't exist").first()).toBeVisible()

  // The owner switches the service off elsewhere: the page says so, and the next account load drops the tab.
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { switches: { module: string; account: string; enabled: boolean }[] }
    for (const s of db.switches) if (s.module === 'chores') s.enabled = false
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/tab/chores')
  await expect(page.getByText('This service is switched off').first()).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('a module that does not answer gives the hub’s error words and a retry', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('region', { name: 'Today' })).toBeVisible()
  // The module fails once: the next read of the tab (a fresh page load) meets 502, the retry meets the module again.
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { chores: { fail?: number } }
    db.chores.fail = 1
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/tab/chores')
  await expect(page.getByText("The service didn't answer. Try later.").first()).toBeVisible()
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('region', { name: 'Today' })).toBeVisible()
})

// ---------------------------------------------------------------- pins: "Show in tab bar" and "Open"

test('a module the person has not pinned has no tab; "/" lands on "Services"', async ({ page }) => {
  await open(page, '/', 'tabs-unpinned')
  await expect(page).toHaveURL(/\/connect$/)
  const links = await nav(page).getByRole('link').allInnerTexts()
  expect(links.map((l) => l.trim())).toEqual(['Services', 'Family', 'Admin'])
})

test('"Open" shows the screen of an unpinned module under "Services", with a way back', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'tabs-unpinned')
  const card = await openCard(page, 'Home chores')
  await card.getByRole('link', { name: 'Open' }).click()
  await expect(page).toHaveURL(/\/module\/chores$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Services' })).toHaveAttribute('aria-current', 'page')
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
  // The screen works as its tab does.
  const today = page.getByRole('region', { name: 'Today' })
  await today.getByRole('button', { name: 'Actions for Dishes' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Done' }).click()
  await expect(page.getByText('Marked done').first()).toBeVisible()
  await page.getByRole('button', { name: 'Back: Services' }).click()
  await expect(page).toHaveURL(/\/connect(\?|$)/)
  await csp.expectClean()
})

test('/tab/:id of an unpinned module is the screen without a tab, and /module/:id of an unknown one is not found', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs-unpinned')
  await expect(page).toHaveURL(/\/module\/chores$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  await open(page, '/module/nowhere', 'tabs-unpinned')
  await expect(page.getByText("This page doesn't exist").first()).toBeVisible()
})

test('"Show in tab bar": the tab appears at once, "Open" follows it, and the pin stays', async ({ page }) => {
  await open(page, '/connect', 'tabs-unpinned')
  const card = await openCard(page, 'Home chores')
  const pin = card.getByRole('switch', { name: 'Show in tab bar' })
  await expect(pin).not.toBeChecked()
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/module/chores')
  await pin.click()
  await expect(pin).toBeChecked()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
  await mockSaved(page, (db) => db.pins?.chores === true)
  await page.reload()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  await nav(page).getByRole('link', { name: 'Chores' }).click()
  await expect(page).toHaveURL(/\/tab\/chores$/)
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveAttribute('aria-current', 'page')

  // Off again: the tab leaves the bar, and the open tab becomes the screen without a tab.
  await page.goto('/connect')
  const again = await openCard(page, 'Home chores')
  await again.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
  await mockSaved(page, (db) => db.pins?.chores === false)
})

test('"Show in tab bar" goes back and says why when the hub refuses', async ({ page }) => {
  await open(page, '/connect', 'tabs-unpinned')
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as MockDb
    db.failPin = 1
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/connect')
  const card = await openCard(page, 'Home chores')
  await card.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(page.getByText('Something broke on the hub. Try later.').first()).toBeVisible()
  await expect(card.getByRole('switch', { name: 'Show in tab bar' })).not.toBeChecked()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('a member pins their own tab: the pin is the viewer’s, not the family’s', async ({ page }) => {
  await open(page, '/connect', 'tabs-member')
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  const card = await openCard(page, 'Home chores')
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
  await card.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('a hub without pins keeps every tab and has no switch', async ({ page }) => {
  await open(page, '/connect', 'tabs-old-hub')
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  const card = await openCard(page, 'Home chores')
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
  await expect(card.getByRole('switch', { name: 'Show in tab bar' })).toHaveCount(0)
})

// ---------------------------------------------------------------- "Notifications and calls"

test('Family offers "Notifications and calls" only when the hub can send', async ({ page }) => {
  await open(page, '/account')
  await expect(page.getByRole('link', { name: 'Passkeys' }).first()).toBeVisible()
  await expect(page.getByRole('link', { name: 'Notifications and calls' })).toHaveCount(0)

  await open(page, '/account', 'tabs')
  await expect(page.getByRole('link', { name: 'Notifications and calls' })).toBeVisible()
})

test('the switches: only the kinds a service declared, optimistic, and they stay', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account', 'tabs')
  await page.getByRole('link', { name: 'Notifications and calls' }).click()
  await expect(page).toHaveURL(/\/account\/notifications$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Notifications and calls' })).toBeVisible()

  const chores = page.getByRole('region', { name: 'Home chores' })
  const photos = page.getByRole('region', { name: 'Photo album' })
  await expect(chores.getByRole('switch', { name: /Notifications/ })).toBeChecked()
  await expect(chores.getByRole('switch', { name: /Calls/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Notifications/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Calls/ })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'School diary' })).toHaveCount(0)

  await chores.getByRole('switch', { name: /Calls/ }).click()
  await expect(chores.getByRole('switch', { name: /Calls/ })).not.toBeChecked()
  await expect(chores.getByRole('switch', { name: /Notifications/ })).toBeChecked()
  await mockSaved(page, (db) => db.notify.switches.chores?.call === false)
  await page.reload()
  await expect(chores.getByRole('switch', { name: /Calls/ })).not.toBeChecked()
  await csp.expectClean()
})

test('the devices: ring, a test call, a test banner, the limit of five, and deleting one', async ({ page }) => {
  await open(page, '/account/notifications', 'tabs')
  const phone = page.getByRole('region', { name: 'iPhone' })
  const watch = page.getByRole('region', { name: 'Apple Watch' })
  await expect(phone.getByText(/Last used/)).toBeVisible()
  await expect(watch.getByRole('button', { name: 'Test notification' })).toHaveCount(0)

  await watch.getByRole('switch', { name: 'Ring this device' }).click()
  await expect(watch.getByRole('switch', { name: 'Ring this device' })).not.toBeChecked()
  await mockSaved(page, (db) => db.notify.devices.some((d) => d.id === 'dev_watch_0123456789a' && !d.ring))
  await page.reload()
  await expect(watch.getByRole('switch', { name: 'Ring this device' })).not.toBeChecked()

  await phone.getByRole('button', { name: 'Test call' }).click()
  await expect(page.getByText('Test call sent').first()).toBeVisible()
  await phone.getByRole('button', { name: 'Test notification' }).click()
  await expect(page.getByText('Test notification sent').first()).toBeVisible()
  for (let i = 0; i < 3; i++) {
    await phone.getByRole('button', { name: 'Test call' }).click()
    await expect(phone.getByRole('button', { name: 'Test call' })).toBeEnabled()
  }
  await phone.getByRole('button', { name: 'Test call' }).click()
  await expect(page.getByText('Too many tries. Wait a minute.').first()).toBeVisible()

  await watch.getByRole('button', { name: 'Delete Apple Watch' }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('Delete Apple Watch?')).toBeVisible()
  await ask.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('Device deleted').first()).toBeVisible()
  await expect(watch).toHaveCount(0)
  await expect(phone).toBeVisible()

  await phone.getByRole('button', { name: 'Delete iPhone' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('Install the Family Hub AI app on your iPhone to get notifications and calls.')).toBeVisible()
  // The hub can still send, so the row stays on Family.
  await open(page, '/account', 'tabs')
  await expect(page.getByRole('link', { name: 'Notifications and calls' })).toBeVisible()
})

// ---------------------------------------------------------------- accessibility

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the tab and on the notification settings (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    const screens: [string, string, string][] = [
      ['/tab/chores', 'tabs', 'Pancakes for breakfast'],
      ['/module/chores', 'tabs-unpinned', 'Pancakes for breakfast'],
      ['/connect#chores', 'tabs-unpinned', 'Show in tab bar'],
      ['/account/notifications', 'tabs', 'My devices'],
      ['/account', 'tabs', 'Notifications and calls'],
    ]
    for (const [path, scenario, text] of screens) {
      await open(page, path, scenario)
      await expect(page.getByText(text).first()).toBeVisible()
      await page.waitForTimeout(500)
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
      const serious = result.violations
        .filter((v) => v.impact === 'serious' || v.impact === 'critical')
        .map((v) => `${path} [${scenario}] ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
  })
}

// With FH_SHOTS_DIR=<dir> the two pages are also saved as pictures, on a phone and on a desktop, for a look by eye.
test('pictures of the tab and of the notification settings (FH_SHOTS_DIR)', async ({ browser }) => {
  const dir = process.env.FH_SHOTS_DIR
  test.skip(!dir, 'set FH_SHOTS_DIR to save pictures')
  for (const [device, viewport] of [['phone', { width: 390, height: 844 }], ['desktop', { width: 1280, height: 860 }]] as const) {
    for (const theme of ['dark', 'light'] as const) {
      const context = await browser.newContext({ viewport, locale: 'en-US', timezoneId: 'Europe/Warsaw' })
      const page = await context.newPage()
      await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
      for (const [name, path, text] of [['tab', '/tab/chores', 'Pancakes for breakfast'], ['notifications', '/account/notifications', 'My devices']] as const) {
        await open(page, path, 'tabs')
        await expect(page.getByText(text).first()).toBeVisible()
        await page.waitForTimeout(600)
        await page.screenshot({ path: `${dir}/tabs-${name}-${device}-${theme}.png`, fullPage: true })
      }
      await page.goto('/tab/chores')
      await page.getByRole('button', { name: 'Actions for Dishes' }).click()
      await page.waitForTimeout(600)
      await page.screenshot({ path: `${dir}/tabs-actions-${device}-${theme}.png` })
      await context.close()
    }
  }
})
