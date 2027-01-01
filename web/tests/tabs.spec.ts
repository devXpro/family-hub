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
  // The subtitle's parts are parts of the meta line; its «·» are drawn by CSS (R3).
  await expect(today.getByText('Alice', { exact: true })).toBeVisible()
  await expect(today.getByText('by 7 pm')).toBeVisible()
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
  const card = await openCard(page, 'Chores')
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
  const card = await openCard(page, 'Chores')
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
  const again = await openCard(page, 'Chores')
  await again.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
  await mockSaved(page, (db) => db.pins?.chores === false)
})

test('"Show in tab bar" goes back and says why when the hub refuses', async ({ page }) => {
  await open(page, '/connect', 'tabs-unpinned')
  // The mock hub is up, and keeps what the test writes next.
  await expect(page.getByRole('heading', { level: 1, name: 'Services' })).toBeVisible()
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as MockDb
    db.failPin = 1
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/connect')
  const card = await openCard(page, 'Chores')
  await card.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(page.getByText('Something broke on the hub. Try later.').first()).toBeVisible()
  await expect(card.getByRole('switch', { name: 'Show in tab bar' })).not.toBeChecked()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('a member pins their own tab: the pin is the viewer’s, not the family’s', async ({ page }) => {
  await open(page, '/connect', 'tabs-member')
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  const card = await openCard(page, 'Chores')
  await expect(card.getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/tab/chores')
  await card.getByRole('switch', { name: 'Show in tab bar' }).click()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toHaveCount(0)
})

test('a hub without pins keeps every tab and has no switch', async ({ page }) => {
  await open(page, '/connect', 'tabs-old-hub')
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
  const card = await openCard(page, 'Chores')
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

  const chores = page.getByRole('region', { name: 'Chores' })
  const photos = page.getByRole('region', { name: 'Photo album' })
  await expect(chores.getByRole('switch', { name: /Notifications/ })).toBeChecked()
  await expect(chores.getByRole('switch', { name: /Calls/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Notifications/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Calls/ })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Diary' })).toHaveCount(0)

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

// ---------------------------------------------------------------- rows with people and pages (scenario `tabs-pages`)

test('the A3 list: emoji column, two-line titles, people chips, no "…" on a row with a page, a quiet one without', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs-pages')
  await expect(page.getByRole('heading', { level: 1, name: 'Reminders' })).toBeVisible()
  // The "+" is a round icon button in the header, named by its action.
  await expect(page.getByRole('button', { name: 'Add' })).toBeVisible()
  const today = page.getByRole('region', { name: 'Today' })
  const homework = today.getByRole('link', { name: /Check Bella's homework/ })
  await expect(homework).toHaveAttribute('href', '/tab/chores/today/homework')
  await expect(homework.getByTestId('people-chips')).toContainText('Alice')
  await expect(homework.getByTestId('people-chips')).toContainText('Bella')
  // Three people: stacked circles and a count.
  const later = page.getByRole('region', { name: 'Later' })
  await expect(later.getByText('3 people')).toBeVisible()
  await expect(later.getByRole('link', { name: /Tomorrow is the trip/ }).getByTestId('people-chips')).not.toContainText('Dana')
  // A long title ends in an ellipsis after two lines.
  const long = page.getByRole('region', { name: 'Soon' }).getByText(/Compare both quotes for the kitchen worktop/)
  const lines = await long.evaluate((el) => Math.round(el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)))
  expect(lines).toBeLessThanOrEqual(2)
  // No "…" on a row with a page; the one without a page has it.
  await expect(today.getByRole('button')).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Ideas' }).getByRole('button', { name: 'Actions for Buy milk' })).toBeVisible()
  await csp.expectClean()
})

test('list → page → edit → save: the page shows every block, the form has the four new field types, and the page and list follow', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs-pages')
  await page.getByRole('link', { name: /Check Bella's homework/ }).click()
  await expect(page).toHaveURL(/\/tab\/chores\/today\/homework$/)
  await expect(page.getByRole('heading', { level: 1, name: "Check Bella's homework" })).toBeVisible()
  await expect(page.getByText('call', { exact: true })).toBeVisible()
  await expect(page.getByText('today, 21:15').first()).toBeVisible()
  await expect(page.getByRole('region', { name: 'Text' })).toContainText('maths homework')
  await expect(page.getByRole('region', { name: 'Who' })).toContainText('Bella')
  await expect(page.getByRole('region', { name: 'When' }).getByText('Repeat')).toBeVisible()
  await expect(page.getByText('never shown')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Delete reminder' })).toBeVisible()

  await page.getByRole('button', { name: 'Edit' }).click()
  const sheet = page.getByRole('dialog', { name: 'Edit' })
  await expect(sheet.getByLabel('Title')).toHaveValue("Check Bella's homework")
  await expect(sheet.getByLabel('Icon')).toHaveValue('👧')
  await expect(sheet.getByLabel('Text')).toContainText('maths homework')
  // The people of this opening, "You" for the viewer, with the prefill checked.
  const who = sheet.getByRole('group', { name: 'Who for' })
  await expect(who.getByRole('button', { name: /You/ })).toHaveAttribute('aria-pressed', 'true')
  await expect(who.getByRole('button', { name: /Dana/ })).toHaveAttribute('aria-pressed', 'false')
  await who.getByRole('button', { name: /Dana/ }).click()
  await sheet.getByRole('radio', { name: 'List only' }).click()
  await sheet.getByLabel('Title').fill('Check homework')
  await sheet.getByLabel('Icon').fill('🧺')
  await sheet.getByRole('button', { name: 'Save' }).click()

  await expect(page.getByText('Saved').first()).toBeVisible()
  await expect(sheet).toHaveCount(0)
  // The page was read again: a new title, no "call" badge any more, Dana among the people.
  await expect(page.getByRole('heading', { level: 1, name: 'Check homework' })).toBeVisible()
  await expect(page.getByText('call', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Who' })).toContainText('Dana')

  await page.getByRole('button', { name: /Back/ }).click()
  await expect(page).toHaveURL(/\/tab\/chores(\?|$)/)
  const row = page.getByRole('link', { name: /Check homework/ })
  await expect(row).toContainText('🧺')
  await expect(row).toContainText('3 people')
  await csp.expectClean()
})

test('"+" in the header opens the empty form and a saved reminder is added to the list', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs-pages')
  await page.getByRole('button', { name: 'Add' }).click()
  const sheet = page.getByRole('dialog', { name: 'New reminder' })
  const save = sheet.getByRole('button', { name: 'Save' })
  await expect(save).toBeDisabled()
  await sheet.getByLabel('Title').fill('Water the cactus')
  await expect(save).toBeEnabled()
  // More than three options: a list.
  await sheet.getByLabel('Kind').selectOption('trip')
  await save.click()
  await expect(page.getByText('Added').first()).toBeVisible()
  await expect(page.getByRole('region', { name: 'Today' }).getByRole('link', { name: /Water the cactus/ })).toBeVisible()
})

test('an action on the page: the question first, then the row is gone and the person is back at the list', async ({ page }) => {
  await open(page, '/tab/chores/today/laundry', 'tabs-pages')
  await expect(page.getByRole('heading', { level: 1, name: 'Sort the laundry' })).toBeVisible()
  await page.getByRole('button', { name: 'Snooze' }).click()
  await expect(page.getByText('Snoozed').first()).toBeVisible()
  await expect(page.getByRole('region', { name: 'When' })).toContainText('snoozed')
  await page.getByRole('button', { name: 'Delete reminder' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete reminder' }).click()
  await expect(page).toHaveURL(/\/tab\/chores(\?|$)/)
  await expect(page.getByText('Sort the laundry')).toHaveCount(0)
})

test('a page of a row that is gone sends the person back to the list; the same page without a hub that serves pages too', async ({ page }) => {
  await open(page, '/tab/chores/today/nothing', 'tabs-pages')
  await expect(page).toHaveURL(/\/tab\/chores(\?|$)/)
  await open(page, '/tab/chores/today/homework', 'tabs')
  await expect(page).toHaveURL(/\/tab\/chores(\?|$)/)
})

test('a row’s actions open with the context menu, also on a row with a page', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs-pages')
  await expect(page.getByRole('link', { name: /Sort the laundry/ })).toBeVisible()
  await page.getByRole('button', { name: 'Actions for Buy milk' }).click()
  await expect(page.getByRole('dialog').getByRole('button', { name: 'Done' })).toBeVisible()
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
      ['/tab/chores', 'tabs-pages', "Check Bella's homework"],
      ['/tab/chores/today/homework', 'tabs-pages', 'See whether the maths homework'],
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
// The form sheet with the four new field types, axe in both themes (the "optional" badge of the package is left out in
// the light theme, as in forms.spec.ts).
for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the edit form with the newer field types (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    await open(page, '/tab/chores/today/homework', 'tabs-pages')
    await page.getByRole('button', { name: 'Edit' }).click()
    await expect(page.getByRole('dialog', { name: 'Edit' }).getByLabel('Title')).toBeVisible()
    await page.waitForTimeout(600)
    const axe = new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    const result = await (theme === 'light' ? axe.exclude('dialog span.rounded-xs') : axe).analyze()
    const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
    expect(serious).toEqual([])
  })
}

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

// ---------------------------------------------------------------- the polish round (scenario `tabs-polish`)

test('leads, preview, tap: monograms, a bare status symbol, «Show all», and a row whose tap opens its form', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs-polish')
  const connections = page.getByRole('region', { name: 'Connections' })
  await expect(connections.getByText('workstation-alice')).toBeVisible()
  // The action row: the accent title; its tap opens the form, and it has no "…".
  const connect = connections.getByRole('button', { name: /Connect a computer/ })
  await expect(connect.locator('span.line-clamp-2')).toHaveClass(/text-accent-text/)
  await expect(connections.getByRole('button', { name: /^Actions for/ })).toHaveCount(0)
  // Monograms in the logins, 4 of 7 and «Show all (7)».
  const logins = page.getByRole('region', { name: 'Logins' })
  await expect(logins.locator('[data-lead="monogram"]')).toHaveCount(4)
  await expect(logins.getByRole('link', { name: 'Show all (7)' })).toBeVisible()
  // Status symbols are bare: no tile behind them.
  const activity = page.getByRole('region', { name: 'Activity' })
  await expect(activity.locator('[data-lead="status"]')).toHaveCount(3)
  await expect(activity.locator('[data-lead="symbol"]')).toHaveCount(0)
  await connect.click()
  await expect(page.getByRole('dialog', { name: 'New reminder' })).toBeVisible()
  await csp.expectClean()
})

test('«Show all» opens the section page with every row and a local search; a row there opens its page', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs-polish')
  await page.getByRole('region', { name: 'Logins' }).getByRole('link', { name: 'Show all (7)' }).click()
  await expect(page).toHaveURL(/\/tab\/chores\/section\/logins$/)
  const list = page.getByRole('region', { name: 'Logins' })
  await expect(list.locator('[data-lead="monogram"]')).toHaveCount(7)
  await page.getByRole('searchbox', { name: 'Search' }).fill('WIKI')
  await expect(list.locator('[data-lead="monogram"]')).toHaveCount(1)
  await page.getByRole('searchbox', { name: 'Search' }).fill('no such login')
  await expect(page.getByText('Nothing found')).toBeVisible()
  await page.getByRole('searchbox', { name: 'Search' }).fill('')
  await list.getByRole('link', { name: /game\.example\.com/ }).click()
  await expect(page).toHaveURL(/\/tab\/chores\/logins\/login-game$/)
  await csp.expectClean()
  // A stale link to a section that is gone goes back to the tab.
  await page.goto('/tab/chores/section/gone')
  await expect(page).toHaveURL(/\/tab\/chores$/)
})

test('the row page: lead tile, a tinted first button, a neutral one, the facts and a destructive card; a spinner while it runs', async ({ page }) => {
  await open(page, '/tab/chores/logins/login-mail', 'tabs-polish')
  await expect(page.getByRole('heading', { level: 1, name: 'mail.example.org' })).toBeVisible()
  await expect(page.locator('[data-lead="monogram"]')).toHaveClass(/size-16/)
  const first = page.getByRole('button', { name: 'Show on iPhone' })
  const second = page.getByRole('button', { name: 'Rename' })
  await expect(first).toHaveClass(/text-accent-tinted/)
  await expect(second).not.toHaveClass(/text-accent-tinted/)
  await expect(page.getByText('Last sign-in')).toBeVisible()
  const del = page.getByRole('button', { name: 'Delete login' })
  expect(Math.round((await del.boundingBox())?.height ?? 0)).toBe(52)
  // Running: the button is busy and the others are off, until the answer arrives.
  await first.click()
  await expect(page.getByText('Done').first()).toBeVisible()
  await expect(first).toBeEnabled()
})

test('a form with help: the line sits under its input, and a refusal focuses its field', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs-polish')
  await page.getByRole('button', { name: 'Add' }).click()
  const dialog = page.getByRole('dialog', { name: 'New reminder' })
  const title = dialog.getByLabel('Title')
  await expect(title).toHaveAttribute('placeholder', 'Title')
  await expect(title).toHaveAccessibleDescription('This is how it reads in the list.')
  await expect(dialog.getByLabel('Text')).toHaveAttribute('placeholder', 'Optional')
  await title.fill('refuse')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('alert')).toHaveText('Pick another name.')
  await expect(title).toBeFocused()
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the polished tab, section page, row page and form (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    for (const [path, text] of [
      ['/tab/chores', 'workstation-alice'],
      ['/tab/chores/section/logins', 'game.example.com'],
      ['/tab/chores/logins/login-mail', 'Show on iPhone'],
    ]) {
      await open(page, path, 'tabs-polish')
      await expect(page.getByText(text).first()).toBeVisible()
      await page.waitForTimeout(500)
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
      const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${path} ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
    await open(page, '/tab/chores', 'tabs-polish')
    await page.getByRole('button', { name: 'Add' }).click()
    await expect(page.getByRole('dialog', { name: 'New reminder' }).getByLabel('Title')).toBeVisible()
    await page.waitForTimeout(600)
    const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
    const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `form ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
    expect(serious).toEqual([])
  })
}

// The generic elements of the UI build (scenario `generic`: a module whose tab has an attention card, a searchable
// section with file leads and badges, a danger row, and pages with qr, steps and mono facts; its sessions admin).
test('the generic elements: attention card, section search, QR page and the sessions admin, under the CSP', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/browser', 'generic')
  const waiting = page.getByRole('region', { name: 'Waiting for you' })
  await expect(waiting.getByRole('link', { name: 'Open browser screen' })).toHaveAttribute('href', '/live/browser/l-0123456789abcdef')
  await expect(nav(page).getByRole('link', { name: 'Browser' })).toBeVisible()
  await page.getByRole('link', { name: 'Search files' }).click()
  const field = page.getByRole('searchbox', { name: 'Search files' })
  await expect(field).toBeFocused()
  await field.fill('pdf')
  await expect(page.getByText('2 of 7 found')).toBeVisible()
  await open(page, '/tab/browser/vault/connected', 'generic')
  await expect(page.getByText('YWKM KTLR HZN7 PWC2')).toBeVisible()
  await open(page, '/tab/browser/vault/pair', 'generic-calm')
  await expect(page.getByRole('img', { name: 'K7QX M2PA R9TD W4HE' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'How to connect' }).getByRole('listitem')).toHaveCount(3)
  await open(page, '/admin/modules/browser', 'generic')
  await expect(page.getByRole('region', { name: 'Sessions · 2 running' })).toBeVisible()
  await expect(page.getByRole('button', { name: "Stop Alice's session" })).toBeVisible()
  await csp.expectClean()
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the generic elements (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    for (const [path, scenario, text] of [
      ['/tab/browser', 'generic', 'Solve the captcha on shop.example.net and tap “Done”'],
      ['/tab/browser/section/files?search=1', 'generic', 'Wrocław'],
      ['/tab/browser/vault/pair', 'generic-calm', 'How to connect'],
      ['/tab/browser/vault/connected', 'generic', 'Browser key'],
      ['/admin/modules/browser', 'generic', 'Alice'],
    ]) {
      await open(page, path, scenario)
      await expect(page.getByText(text).first()).toBeVisible()
      await page.waitForTimeout(500)
      // A monogram tile is decoration (aria-hidden; the row's title names the site), tinted from its key as before.
      const result = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).exclude('[data-lead="monogram"]').analyze()
      const serious = result.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${path} ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
  })
}
