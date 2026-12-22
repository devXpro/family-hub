import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Browser, type Locator, type Page } from '@playwright/test'
import { assistantAnswers, blockToggle, cardToggle, expireStepUp, guardCSP, open, openAllCards, openBlock, openCard, useRealWebAuthn } from './helpers'

// Smoke tests against the mock API: the first
// run, an invite, consent with and without a session, /connect, step-up, a personal setup in steps with a sealed field
// and signing out of one that is switched off or hidden, where you are signed in, device links, recovery links (the notice with the person's connections, the pending-recovery
// banner) and the join pages for both, the iPhone app's links (the hub's meta tags: "Open in the app" never copies), the 14 languages on offer and right to left,
// "Delete everything", "Delete my account" and the admin's deploy wizard and module actions. Passkeys go through Chrome's virtual authenticator (real WebAuthn ceremonies), and every test
// fails on a CSP violation or a page error.

test('the walk: setup → connect → consent → connect → an admin deploy', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await assistantAnswers(page)

  // The first run, from the setup link the server printed.
  await open(page, '/setup#t=setup-ok', 'not-set-up')
  await expect(page.getByRole('heading', { name: 'Welcome to Family Hub' })).toBeVisible()
  expect(page.url()).not.toContain('#t=')
  await page.getByRole('button', { name: 'Get started' }).click()
  await page.getByRole('textbox', { name: 'Your name' }).fill('Alice')
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('textbox', { name: 'Family name' }).fill('Our family')
  await expect(page.getByText('Invitees will see: “Our family”')).toBeVisible()
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Alice!' })).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await page.getByRole('button', { name: 'Open the hub' }).click()
  await expect(page).toHaveURL(/\/admin$/)
  await expect(page.getByRole('heading', { name: 'Admin', level: 1 })).toBeVisible()

  // The owner switches the school diary on for the new family and sees its address.
  await page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Services' }).click()
  const school = await openCard(page, 'School diary')
  // The switch flips at once (optimistic); the walk goes on once the hub has answered.
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/account/modules/school/enable') && r.ok()),
    school.getByRole('switch', { name: 'On for the family' }).click(),
  ])
  await expect(blockToggle(school)).toContainText('Not connected')
  await openBlock(school)
  await expect(school.locator('code')).toHaveText(/\/mcp\/school$/)
  await expect(school.getByRole('link', { name: 'Connect in ChatGPT' })).toHaveAttribute('href', 'https://chatgpt.com/plugins')
  // Claude's button is its install link: the add-connector dialog opens with the service's name and address filled in.
  const address = (await school.locator('code').textContent()) ?? ''
  await expect(school.getByRole('link', { name: 'Connect in Claude' })).toHaveAttribute(
    'href',
    `https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=${encodeURIComponent('School diary')}&connectorUrl=${encodeURIComponent(address)}`,
  )

  // ChatGPT's connector window lands on the consent screen; Allow sends it back with code, state and iss. It is a new
  // connection, but the person registered a minute ago, which counts as Face ID: one tap, no extra prompt.
  await page.goto('/consent?txn=txn_school')
  await expect(page.getByRole('heading', { name: 'ChatGPT wants access to “School diary”' })).toBeVisible()
  await expect(page.getByText('Write to a teacher')).toBeVisible()
  await expect(page.getByText('chatgpt.com', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Allow' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector_platform_oauth_redirect\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('code')).toMatch(/^c_/)
  expect(back.searchParams.get('state')).toBe('st_school')
  expect(back.searchParams.get('iss')).toBe('http://localhost:4175')

  // /connect shows the new connection, and it can be revoked.
  await page.goto('/connect')
  const card = await openCard(page, 'School diary')
  await expect(blockToggle(card)).toContainText('Connected: ChatGPT')
  await openBlock(card)
  const revoke = card.getByRole('button', { name: 'Disconnect ChatGPT (Alice)' })
  await expect(revoke).toBeVisible()
  await revoke.click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Disconnect' }).click()
  await expect(card.getByText('Not connected to any assistant yet.')).toBeVisible()
  await expect(blockToggle(card)).toContainText('Not connected')

  // The superadmin installs a module: plan → step-up → the job, step by step. The step-up window of the registration
  // has run out by now.
  await expireStepUp(page)
  await page.goto('/admin/deploy')
  await page.getByRole('textbox', { name: 'Repository' }).fill('example/hello')
  await expect(page.getByRole('textbox', { name: 'Folder' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Check' }).click()
  await expect(page.getByRole('heading', { name: 'Notes' })).toBeVisible()
  await expect(page.getByText("What's inside")).toBeVisible()
  await page.getByRole('button', { name: 'Install “Notes”' }).click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To install “Notes”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByText('Building the image')).toBeVisible()
  await expect(page.getByText('“Notes” is installed')).toBeVisible({ timeout: 20_000 })
  await page.getByRole('button', { name: 'Open the module' }).click()
  await expect(page.getByRole('heading', { name: 'Notes', level: 1 })).toBeVisible()
  await expect(page.getByText('Running').first()).toBeVisible()
  await csp.expectClean()
})

test('consent without a session: sign in in place, then deny', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_photos', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Connecting to Family Hub' })).toBeVisible()
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'Claude wants access to “Photo album”' })).toBeVisible()
  await expect(page.getByText('Create an album')).toBeVisible()
  await page.getByRole('button', { name: 'Deny' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('error')).toBe('access_denied')
  expect(back.searchParams.get('state')).toBe('st_photos')
  await csp.expectClean()
})

test('consent refusals: an expired request and a service that is off', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/consent?txn=txn_gone')
  await expect(page.getByRole('heading', { name: 'This request has expired' })).toBeVisible()
  await open(page, '/consent?txn=txn_hello')
  await expect(page.getByRole('heading', { name: 'This service is off for your family' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open services' })).toHaveAttribute('href', '/connect')
  await csp.expectClean()
})

// ---------------------------------------------------------------- the consent hardening on screen

const stepUpDialog = (page: Page) => page.getByRole('dialog', { name: "Confirm it's you" })
/** toast is the live region the toaster announces a message in (the visible toast carries the same words). */
const toast = (page: Page, text: string) => page.getByRole('status').filter({ hasText: text })

test('consent, a new connection: Face ID first; cancel keeps the request, confirm sends the window back', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  // Alice has no Claude connection to the school diary, and her session is past the 5 minutes after sign-in.
  await open(page, '/consent?txn=txn_school_claude')
  await expect(page.getByRole('heading', { name: 'Claude wants access to “School diary”' })).toBeVisible()
  await expect(page.getByText('Allow only if you just pressed Connect in ChatGPT or Claude yourself.', { exact: false })).toBeVisible()
  const allow = page.getByRole('button', { name: 'Allow' })
  await allow.click()
  await expect(stepUpDialog(page).getByText('To connect Claude to “School diary”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Cancel' }).click()
  await expect(stepUpDialog(page)).toBeHidden()
  // Nothing was answered: the request is still here and both buttons work.
  await expect(allow).toBeEnabled()
  await expect(page).toHaveURL(/\/consent\?txn=txn_school_claude/)
  await allow.click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('code')).toMatch(/^c_/)
  expect(back.searchParams.get('state')).toBe('st_school_claude')
  await csp.expectClean()
})

test('consent, reconnecting an existing connection is one tap', async ({ page }) => {
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_school')
  await expect(page.getByText("You've allowed this before.", { exact: false })).toBeVisible()
  await page.getByRole('button', { name: 'Allow' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector_platform_oauth_redirect\?/)
})

test('consent right after signing in: a new connection needs no second prompt', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_school_claude', 'signed-out')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'Claude wants access to “School diary”' })).toBeVisible()
  await page.getByRole('button', { name: 'Allow' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  expect(new URL(page.url()).searchParams.get('code')).toMatch(/^c_/)
  await csp.expectClean()
})

test('consent phishing: the red warning, the unverified name, then Deny', async ({ page }) => {
  const csp = await guardCSP(page)
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_phish')
  const warning = page.getByRole('alert').filter({ hasText: "This request wasn't opened from ChatGPT" })
  await expect(warning).toBeVisible()
  await expect(warning).toContainText('press Deny')
  await expect(page.getByText('Named by the app itself')).toBeVisible()
  await expect(page.getByText('Diary Helper')).toBeVisible()
  await expect(page.getByText('chatgpt.com', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Allow' })).toHaveAccessibleDescription(/Allow only if you just pressed Connect/)
  await page.getByRole('button', { name: 'Deny' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector\/oauth\/c_7f3k2m9q\?/)
  expect(new URL(page.url()).searchParams.get('error')).toBe('access_denied')
  await csp.expectClean()
})

test('consent started in another browser says to start again', async ({ page }) => {
  await open(page, '/consent?txn=txn_foreign')
  await expect(page.getByRole('heading', { name: 'Start connecting again' })).toBeVisible()
  await expect(page.getByText(/If someone sent you this link, just close it/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Allow' })).toHaveCount(0)
})

test('where you are signed in: this browser, the app and Safari; the app is signed out after a step-up', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/sessions')
  await expect(page.getByRole('heading', { name: "Where you're signed in" })).toBeVisible()
  await expect(page.getByText('This device')).toBeVisible()
  await expect(page.getByText('Chrome on Mac', { exact: true })).toBeVisible()
  await expect(page.getByText('Safari on iPhone', { exact: true })).toBeVisible()
  const app = 'Family Hub AI on iPhone'
  await expect(page.getByText(app, { exact: true })).toBeVisible()

  const ended = page.waitForRequest((r) => r.url().endsWith('/api/me/sessions/ses_aliceapp22222222') && r.method() === 'DELETE')
  await page.getByRole('button', { name: `Sign out: ${app}` }).click()
  await page.getByRole('alertdialog', { name: `Sign out of “${app}”?` }).getByRole('button', { name: 'Sign out' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  expect((await ended).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, `Signed out of “${app}”`)).toHaveCount(1)
  await expect(page.getByText(app, { exact: true })).toHaveCount(0)
  await expect(page.getByText('Safari on iPhone', { exact: true })).toBeVisible()
  await csp.expectClean()
})

test('sessions and passkeys: sign out other devices, and removing a passkey says they were signed out', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  // "Sign out other devices" lives on "Where you're signed in" once the hub lists sessions.
  await open(page, '/account/sessions')
  const revoked = page.waitForRequest((r) => r.url().endsWith('/api/me/sessions/revoke') && r.method() === 'POST')
  await page.getByRole('button', { name: 'Sign out other devices' }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Sign out of all other devices?' })
  await expect(confirm.getByText('This device stays signed in.', { exact: false })).toBeVisible()
  await confirm.getByRole('button', { name: 'Sign out' }).click()
  await expect(stepUpDialog(page).getByText('To sign out your other devices, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  expect((await revoked).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Other devices are signed out')).toHaveCount(1)

  await expect(page.getByText('Safari on iPhone', { exact: true })).toHaveCount(0)

  // The step-up window is open now: removing a passkey goes straight through.
  await open(page, '/account/passkeys')
  await page.getByRole('button', { name: /^MacBook Pro/ }).click()
  await page.getByRole('dialog', { name: 'MacBook Pro' }).getByRole('button', { name: 'Delete' }).click()
  const sure = page.getByRole('alertdialog')
  await expect(sure.getByText("Other devices you're signed in on will be signed out.", { exact: false })).toBeVisible()
  await sure.getByRole('button', { name: 'Delete' }).click()
  await expect(toast(page, 'Passkey removed; other devices are signed out')).toHaveCount(1)
  await expect(page.getByRole('button', { name: /^MacBook Pro/ })).toHaveCount(0)
  await csp.expectClean()
})

test('the account page counts where you are signed in and opens the list', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account')
  // This browser and the two sessions of Alice's iPhone.
  const row = page.getByRole('link', { name: /Where you're signed in/ })
  await expect(row).toContainText('3')
  await row.click()
  await expect(page).toHaveURL(/\/account\/sessions$/)
  await expect(page.getByRole('heading', { name: "Where you're signed in", level: 1 })).toBeVisible()
  await csp.expectClean()
})

test('device links: step-up, the one-time link with its QR code, a pending one withdrawn; the mock has no app', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/passkeys')
  // Alice has one link waiting already.
  await expect(page.getByText('Waiting to be opened')).toBeVisible()
  const pending = page.getByRole('button', { name: /^Revoke the device link that expires/ })
  await expect(pending).toHaveCount(1)

  await page.getByRole('button', { name: 'Connect a device' }).click()
  await expect(stepUpDialog(page).getByText('To connect a device, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect a device' })
  await expect(sheet.getByRole('img', { name: 'Device link QR code' })).toBeVisible()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByText('Single-use: whoever opens it signs in as Alice.')).toBeVisible()
  // The hub is not told about an app (no meta tags in the mock page): nothing about one shows.
  await expect(sheet.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(sheet.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  await expect(pending).toHaveCount(2)

  // Withdrawing needs no step-up.
  const withdrawn = page.waitForRequest((r) => /\/api\/me\/device-links\/inv_/.test(r.url()) && r.method() === 'DELETE')
  await pending.first().click()
  expect((await withdrawn).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Device link revoked')).toHaveCount(1)
  await expect(pending).toHaveCount(1)
  await csp.expectClean()
})

test('device links: the sixth pending link is refused and explained', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/passkeys')
  const pending = page.getByRole('button', { name: /^Revoke the device link that expires/ })
  await expect(pending).toHaveCount(1)
  for (let n = 2; n <= 5; n++) {
    await page.getByRole('button', { name: 'Connect a device' }).click()
    if (n === 2) await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
    const sheet = page.getByRole('dialog', { name: 'Connect a device' })
    await expect(sheet.getByRole('img', { name: 'Device link QR code' })).toBeVisible()
    await sheet.getByRole('button', { name: 'Done' }).click()
    await expect(sheet).toBeHidden()
    await expect(pending).toHaveCount(n)
  }
  await page.getByRole('button', { name: 'Connect a device' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect a device' })
  await expect(sheet.getByText('Five device links are waiting already. Revoke one of them first.')).toBeVisible()
  // The sheet's own "Close" is the last of the two (the first is the round one in its header).
  await sheet.getByRole('button', { name: 'Close' }).last().click()
  await expect(pending).toHaveCount(5)
  await csp.expectClean()
})

test('connections: only OAuth grants are listed; a member ends her own connection', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  await openBlock(school)
  await expect(school.getByText('Connection address')).toBeVisible()
  await expect(school.getByText(/Legacy ChatGPT Site/)).toHaveCount(0)
  await expect(school.getByRole('button', { name: /^Revoke the key/ })).toHaveCount(0)

  await open(page, '/connect', 'member')
  const hers = await openCard(page, 'School diary')
  await expect(blockToggle(hers)).toContainText('Connected: Claude')
  await openBlock(hers)
  await expect(hers.getByRole('button', { name: 'Disconnect Claude (Bob)' })).toBeVisible()
  await csp.expectClean()
})

test('services start collapsed with their status; the header opens and closes one; #<id> opens one and scrolls to it', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'trouble')
  const school = page.getByRole('region', { name: 'School diary' })
  const toggle = cardToggle(school, 'School diary')
  // Closed: the header with the status, nothing of the body or the switch.
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(school.getByText('Needs setup')).toBeVisible()
  await expect(page.getByText('Connection address')).toHaveCount(0)
  await expect(page.getByRole('switch')).toHaveCount(0)

  // A tap anywhere on the header opens it; the others stay closed.
  await school.getByText('School diary: grades, timetable and messages from teachers.').click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  // The card's connect block is folded inside it, with its own header and summary.
  await expect(school.getByRole('switch', { name: 'On for the family' })).toBeChecked()
  await expect(school.locator('code')).toHaveCount(0)
  await expect(blockToggle(school)).toHaveAttribute('aria-expanded', 'false')
  await openBlock(school)
  await expect(school.locator('code')).toHaveText(/\/mcp\/school$/)
  await expect(page.getByText('Connection address')).toHaveCount(1)
  const photos = await openCard(page, 'Photo album')
  await openBlock(photos)
  await expect(photos.locator('code')).toHaveText(/\/mcp\/photos$/)
  await expect(page.getByText('Connection address')).toHaveCount(2)

  // The keyboard: Enter and Space on the focused header.
  await toggle.focus()
  await page.keyboard.press('Enter')
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(school.locator('code')).toHaveCount(0)
  await page.keyboard.press('Space')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')

  // Nothing is remembered: a new load starts closed.
  await page.reload()
  await expect(cardToggle(school, 'School diary')).toHaveAttribute('aria-expanded', 'false')

  // A deep link on a phone opens its card alone and scrolls it under the nav bar (a short phone: the folded blocks leave
  // little page to scroll).
  await page.setViewportSize({ width: 390, height: 440 })
  await open(page, '/connect#school')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(cardToggle(photos, 'Photo album')).toHaveAttribute('aria-expanded', 'false')
  await expect(blockToggle(school)).toHaveAttribute('aria-expanded', 'false') // the card only
  await expect(blockToggle(school)).toBeInViewport()
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0)
  const top = (await school.boundingBox())?.y ?? -1
  expect(top).toBeGreaterThanOrEqual(44)
  expect(top).toBeLessThan(120)

  // A hash that changes on the page opens its card too, and scrolls to it once the card has opened.
  await open(page, '/connect', 'trouble')
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await page.evaluate(() => {
    window.location.hash = 'school'
  })
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0)
  await expect.poll(async () => (await school.boundingBox())?.y ?? -1).toBeLessThan(120)
  expect((await school.boundingBox())?.y ?? -1).toBeGreaterThanOrEqual(44)

  // ?connected (a return from a connect flow) opens the card and its connect block too.
  await open(page, '/connect?connected#school')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(blockToggle(school)).toHaveAttribute('aria-expanded', 'true')
  await expect(school.locator('code')).toHaveText(/\/mcp\/school$/)
  await csp.expectClean()
})

/** expectIcon waits for the module's own icon in scope to load (an <img> with pixels), and returns it. */
async function expectIcon(scope: Page | Locator, id: string) {
  const img = scope.locator(`img[src^="/api/account/icons/${id}?v="]`)
  await expect(img).toHaveCount(1)
  await expect.poll(() => img.evaluate((el: HTMLImageElement) => (el.complete ? el.naturalWidth : 0))).toBeGreaterThan(0)
  return img
}

test('the language page offers all 14 languages, and the hub says so in <html>', async ({ page }) => {
  await open(page, '/account/language')
  const names = ['English', '\u0420\u0443\u0441\u0441\u043a\u0438\u0439', '\u0423\u043a\u0440\u0430\u0457\u043d\u0441\u044c\u043a\u0430', 'Deutsch', 'Polski', 'Español', 'Français', 'Italiano', 'Português', 'Nederlands', 'Türkçe', 'العربية', '简体中文', '繁體中文']
  await expect(page.getByRole('radio')).toHaveCount(14)
  for (const name of names) await expect(page.getByRole('radio', { name: new RegExp(name) })).toBeVisible()
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.locator('html')).toHaveAttribute('dir', 'ltr')
  // A saved value that is not a language is not used.
  await page.evaluate(() => localStorage.setItem('fh.lang', 'xx'))
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
  await expect(page.locator('html')).toHaveAttribute('dir', 'ltr')
})

test.describe('a Polish browser with no saved choice', () => {
  test.use({ locale: 'pl-PL' })
  test('opens in Polish', async ({ page }) => {
    await open(page, '/account/language')
    await expect(page.locator('html')).toHaveAttribute('lang', 'pl')
    await expect(page.locator('html')).toHaveAttribute('dir', 'ltr')
    await expect(page.getByRole('radio', { name: /Polski/ })).toBeChecked()
  })
})

test('Arabic turns the page right to left and stays so', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account/language')
  await page.getByRole('radio', { name: 'العربية' }).click()
  const html = page.locator('html')
  await expect(html).toHaveAttribute('lang', 'ar')
  await expect(html).toHaveAttribute('dir', 'rtl')
  // The choice is saved, and the next page load is right to left from the start.
  await page.reload()
  await expect(html).toHaveAttribute('lang', 'ar')
  await expect(html).toHaveAttribute('dir', 'rtl')

  // The hub's own pages mirror: on a desktop the sidebar moves to the right edge.
  await page.goto('/admin')
  const nav = page.getByRole('navigation').first()
  await expect(nav).toBeVisible()
  const box = await nav.boundingBox()
  expect(box && box.x > 640).toBe(true)
  // Switching back to English turns it round.
  await page.goto('/account/language')
  await page.getByRole('radio', { name: '\u0420\u0443\u0441\u0441\u043a\u0438\u0439' }).click()
  await expect(html).toHaveAttribute('dir', 'ltr')
  await csp.expectClean()
})

for (const theme of ['dark', 'light'] as const) {
  test(`module icons: a module's own icon.png on its tile, the hub tile without one (${theme})`, async ({ page }) => {
    const csp = await guardCSP(page)
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    await open(page, '/connect')
    const school = page.getByRole('region', { name: 'School diary' })
    const photos = page.getByRole('region', { name: 'Photo album' })
    await expect(await expectIcon(school, 'school')).toHaveClass(/size-11/)
    await expect(photos.locator('img')).toHaveCount(0)
    await expect(photos.locator('svg.lucide-blocks')).toHaveCount(1)
    await openAllCards(page)
    await page.waitForTimeout(500) // the cards' opening motion
    // FH_SHOTS_DIR, when set, keeps full-page pictures of /connect for a review by eye.
    if (process.env.FH_SHOTS_DIR) {
      await page.screenshot({ path: `${process.env.FH_SHOTS_DIR}/e2e-connect-${theme}.png`, fullPage: true })
    }

    // The superadmin's pages show every installed module's tile: hello is hidden from every family.
    await open(page, '/admin')
    await expectIcon(page, 'school')
    await expectIcon(page, 'hello')
    await expect(page.locator('img[src^="/api/account/icons/photos"]')).toHaveCount(0)
    await open(page, '/admin/modules/school')
    await expect(page.getByRole('heading', { name: 'School diary', level: 1 })).toBeVisible()
    await expect(await expectIcon(page, 'school')).toHaveClass(/size-16/)
    await csp.expectClean()
  })
}

test('the family log: a member sees only their own entries, the owner everything', async ({ page }) => {
  await open(page, '/account', 'member')
  await page.getByRole('link', { name: 'My activity' }).click()
  await expect(page.getByRole('heading', { name: 'My activity', level: 1 })).toBeVisible()
  await expect(page.getByText('Only your own entries', { exact: false })).toBeVisible()
  await expect(page.getByText('Assistant connected')).toBeVisible()
  // Alice's sign-in (with her address) is not Bob's to see.
  await expect(page.getByText('Signed in', { exact: true })).toHaveCount(0)

  await open(page, '/account/audit')
  await expect(page.getByRole('heading', { name: 'Family log', level: 1 })).toBeVisible()
  await expect(page.getByText('Only your own entries', { exact: false })).toHaveCount(0)
  await expect(page.getByText('Signed in', { exact: true }).first()).toBeVisible()
})

test('join by invite as a member', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=member-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: "You're invited to the “Our family” family" })).toBeVisible()
  await page.getByRole('button', { name: 'Get started' }).click()
  await expect(page.getByRole('textbox', { name: 'Your name' })).toHaveValue('Grandma')
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Grandma!' })).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await page.getByRole('button', { name: 'Open services' }).click()
  await expect(page.getByRole('heading', { name: 'Services', level: 1 })).toBeVisible()
  await expect(page.getByRole('region', { name: 'School diary' })).toBeVisible()
  await openAllCards(page)
  // A member gets the addresses but neither the switches nor the setup forms.
  await expect(page.getByRole('switch')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Setup' })).toHaveCount(0)
  await csp.expectClean()
})

test('an expired invite says what to do', async ({ page }) => {
  await open(page, '/join#t=expired', 'signed-out')
  await expect(page.getByRole('heading', { name: "This link doesn't work" })).toBeVisible()
  await expect(page.getByText(/Ask whoever invited you/)).toBeVisible()
})

test('invite someone: step-up, then the link and its QR code', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account')
  await page.getByRole('button', { name: 'Invite to the family' }).click()
  const sheet = page.getByRole('dialog', { name: 'Invite' })
  await sheet.getByRole('textbox', { name: 'Their name' }).fill('Grandpa')
  await sheet.getByRole('button', { name: 'Create invite' }).click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To invite someone, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByRole('img', { name: 'Invite QR code' })).toBeVisible()
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('button', { name: /^Grandpa/ })).toBeVisible()
  await csp.expectClean()
})

test('recovery: the owner withdraws a live link, makes a new one after a step-up and withdraws that too', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account')
  // Bob has a live link that Alice made; Alice's own row has none, and offers none.
  const bobsLink = page.getByRole('button', { name: 'Revoke the recovery link: Bob' })
  await expect(bobsLink).toBeVisible()
  await expect(page.getByRole('button', { name: /^Revoke the recovery link/ })).toHaveCount(1)
  await expect(page.getByText(/Recovery link · expires/)).toBeVisible()

  // The person's sheet: the live link and "Restore access".
  await page.getByRole('button', { name: /^Bob/ }).click()
  const person = page.getByRole('dialog', { name: 'Bob' })
  await expect(person.getByText('Recovery link', { exact: true })).toBeVisible()
  await person.getByRole('button', { name: 'Restore access' }).click()
  const sheet = page.getByRole('dialog', { name: 'Restore access' })
  await expect(sheet.getByText('A link is waiting already: it expires', { exact: false })).toBeVisible()
  await expect(sheet.getByText('Bob: every old passkey and session is removed, on every device.')).toBeVisible()
  await sheet.getByRole('button', { name: 'Create a new link' }).click()
  await expect(stepUpDialog(page).getByText('To restore access (Bob), confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet.getByRole('img', { name: 'Recovery link QR code' })).toBeVisible()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByText('Single-use. Hand it over in person: whoever opens it signs in as Bob.')).toBeVisible()

  // "Revoke the link" withdraws it; the sheet closes and the row has no link any more.
  await sheet.getByRole('button', { name: 'Revoke the link' }).click()
  await expect(toast(page, 'Recovery link revoked')).toHaveCount(1)
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('button', { name: /^Revoke the recovery link/ })).toHaveCount(0)

  // Without a live link the sheet offers to make one, and nothing to withdraw.
  await page.getByRole('button', { name: /^Bob/ }).click()
  await page.getByRole('dialog', { name: 'Bob' }).getByRole('button', { name: 'Restore access' }).click()
  await expect(sheet.getByRole('button', { name: 'Create a recovery link' })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Revoke the link' })).toHaveCount(0)
  await csp.expectClean()
})

test('recovery: the live link on the row is withdrawn with one tap', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account')
  const revoked = page.waitForRequest((r) => /\/api\/account\/members\/per_bob\/recovery$/.test(r.url()) && r.method() === 'DELETE')
  await page.getByRole('button', { name: 'Revoke the recovery link: Bob' }).click()
  expect((await revoked).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Recovery link revoked')).toHaveCount(1)
  await expect(page.getByRole('button', { name: /^Revoke the recovery link/ })).toHaveCount(0)
  await csp.expectClean()
})

test('recovery: a member never sees it on anyone', async ({ page }) => {
  await open(page, '/account', 'member')
  await expect(page.getByRole('heading', { name: 'Family', level: 1 })).toBeVisible()
  await expect(page.getByRole('button', { name: /restore/i })).toHaveCount(0)
  await expect(page.getByText(/Recovery link/)).toHaveCount(0)
})

test('join by a device link: whose it is, no name asked, and the passkey of this device', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=device-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Connect this device' })).toBeVisible()
  await expect(page.getByText("You'll sign in as Alice in “Our family”.")).toBeVisible()
  await expect(page.getByText(/Your other passkeys and devices stay as they are/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Get started' }).click()
  // No name step: the passkey comes next.
  await expect(page.getByRole('textbox')).toHaveCount(0)
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Alice!' })).toBeVisible()
  await expect(page.getByText('This device is connected to “Our family”.')).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await csp.expectClean()
})

test('join by a recovery link: who made it, the consequences, and the notice once the person is back', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Restore access' })).toBeVisible()
  await expect(page.getByText('Link from Alice')).toBeVisible()
  await expect(page.getByText('Bob: every old passkey and session is removed, on every device.')).toBeVisible()
  await expect(page.getByText("If you aren't Bob, close this page: the link isn't meant for you.")).toBeVisible()
  await page.getByRole('button', { name: 'Next' }).click()
  await expect(page.getByRole('textbox')).toHaveCount(0)
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Bob!' })).toBeVisible()
  await expect(page.getByText('Your access to “Our family” is back. The old passkeys no longer work.')).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)

  // In the hub the shell tells Bob who restored his access, once.
  await page.getByRole('button', { name: 'Open services' }).click()
  const notice = page.getByRole('dialog', { name: 'Access restored' })
  await expect(notice.getByText('Alice restored your access', { exact: false })).toBeVisible()
  // A recovery keeps Bob's AI connections, so the notice lists them (the ones he has: Claude on the school diary).
  const connections = notice.getByRole('region', { name: 'Your assistant connections' })
  await expect(connections.getByText('Claude', { exact: true })).toBeVisible()
  await expect(connections.getByText(/School diary/)).toBeVisible()
  await expect(connections.getByRole('listitem')).toHaveCount(1)
  const acknowledged = page.waitForRequest((r) => r.url().endsWith('/api/me/recovery-notice') && r.method() === 'DELETE')
  await notice.getByRole('button', { name: 'OK' }).click()
  await acknowledged
  await expect(notice).toBeHidden()
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Services', level: 1 })).toBeVisible()
  await expect(page.getByRole('dialog', { name: 'Access restored' })).toHaveCount(0)
  await csp.expectClean()
})

test('the recovery notice: "Disconnect all" ends the person’s connections that the recovery kept', async ({ page }) => {
  const csp = await guardCSP(page)
  await useRealWebAuthn(page)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await page.getByRole('button', { name: 'Open services' }).click()
  const notice = page.getByRole('dialog', { name: 'Access restored' })
  const connections = notice.getByRole('region', { name: 'Your assistant connections' })
  await expect(connections.getByRole('listitem')).toHaveCount(1)
  const ended = page.waitForRequest((r) => /\/api\/account\/connections\/grt_bob_school$/.test(r.url()) && r.method() === 'DELETE')
  await connections.getByRole('button', { name: 'Disconnect all' }).click()
  const sure = page.getByRole('alertdialog', { name: 'Disconnect all your assistants?' })
  await expect(sure.getByText('They lose access at once.')).toBeVisible()
  await sure.getByRole('button', { name: 'Disconnect all' }).click()
  // Registering counts as a fresh passkey, so no step-up is asked.
  expect((await ended).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'All connections disconnected')).toHaveCount(1)
  await expect(connections).toHaveCount(0)
  await notice.getByRole('button', { name: 'OK' }).click()
  await expect(notice).toBeHidden()
  await csp.expectClean()
})

test('a recovery link made for you shows as a read-only banner on the account and passkeys pages', async ({ page }) => {
  const csp = await guardCSP(page)
  // Bob has a live recovery link that Alice made for him; he can still sign in.
  await open(page, '/account', 'member')
  const banner = page.getByRole('note')
  await expect(banner).toContainText('Alice created a link to restore your access')
  await expect(banner).toContainText("If you didn't ask for it, tell Alice.")
  // Read only: nothing in it to tap, and no way to withdraw the link.
  await expect(banner.getByRole('button')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /Revoke the recovery link/ })).toHaveCount(0)
  await open(page, '/account/passkeys', 'member')
  await expect(page.getByRole('note')).toContainText('Alice created a link to restore your access')

  // Alice made it, so she has no banner.
  await open(page, '/account/passkeys')
  await expect(page.getByRole('heading', { name: 'Passkeys', level: 1 })).toBeVisible()
  await expect(page.getByRole('note')).toHaveCount(0)
  await csp.expectClean()
})

test('a passkey that only claims the app shows its name and the generic key icon', async ({ page }) => {
  await open(page, '/account/passkeys')
  const claims = page.getByRole('button', { name: /^iPhone/ })
  await expect(claims).toContainText('Family Hub AI')
  await expect(claims.locator('svg.lucide-key-round')).toHaveCount(1)
  // A key that claims nothing keeps the glyph of its device.
  await expect(page.getByRole('button', { name: /^MacBook Pro/ }).locator('svg.lucide-key-round')).toHaveCount(0)
})

test('an expired device link says what to do', async ({ page }) => {
  await open(page, '/join#t=expired', 'signed-out')
  await expect(page.getByRole('heading', { name: "This link doesn't work" })).toBeVisible()
})

// The meta tags the hub writes into index.html when it knows its iPhone app (internal/web: fh-app-scheme, fh-app-store-url
// and fh-app-name, with the Smart App Banner); the mock page has none, so the test adds them to the page it is served.
const APP_STORE = 'https://apps.apple.com/us/app/family-hub-ai/id1234567890'
async function hubKnowsTheApp(page: Page, tags: string) {
  await page.route('**/*', async (route) => {
    if (route.request().resourceType() !== 'document') return route.fallback()
    const response = await route.fetch()
    await route.fulfill({ response, body: (await response.text()).replace('</head>', `${tags}</head>`) })
  })
}

const ALL_APP_TAGS = `<meta name="fh-app-scheme" content="familyhub" /><meta name="fh-app-store-url" content="${APP_STORE}" /><meta name="fh-app-name" content="Family Hub AI" /><meta name="apple-itunes-app" content="app-id=1234567890" />`


const IPHONE_UA =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Mobile/15E148 Safari/604.1'

/** An iPhone or iPad is offered the app; a desktop and Android are not (the passkeys page shows a desktop a QR code). */
const onIPhone = (browser: Browser) => browser.newContext({ userAgent: IPHONE_UA, locale: 'en-US', timezoneId: 'Europe/Warsaw', baseURL: 'http://localhost:4175' })


test('app links: the join page offers the app only on its done screen, on an iPhone, and the first screen has no app buttons', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  const csp = await guardCSP(page)
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)
  await useRealWebAuthn(page)
  await open(page, '/join#t=member-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: "You're invited to the “Our family” family" })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await expect(page.getByText(/paste it only in the app/)).toHaveCount(0)
  await page.getByRole('button', { name: 'Get started' }).click()
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Grandma!' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveAttribute('href', APP_STORE)
  // "Open in the app" only opens <scheme>://open?hub=…&kind=connect: the hub's address, no token, nothing copied.
  await page.getByRole('button', { name: 'Open in the app' }).click()
  await expect
    .poll(() => navigations.find((u) => u.startsWith('familyhub://')))
    .toBe(`familyhub://open?hub=${encodeURIComponent('http://localhost:4175')}&kind=connect`)
  await csp.expectClean()
  await context.close()
})

test('app links: a desktop is offered no app on the join page, and the passkeys page shows it a QR code', async ({ page, browser }) => {
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  await open(page, '/join#t=member-ok', 'signed-out')
  await page.getByRole('button', { name: 'Get started' }).click()
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Grandma!' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)

  // A fresh browser context for the passkeys page: once the mock API's service worker controls a page, its later loads
  // no longer pass through page.route, so the meta tags could not be added.
  const fresh = await browser.newContext({ locale: 'en-US', timezoneId: 'Europe/Warsaw', baseURL: 'http://localhost:4175', viewport: { width: 1280, height: 860 } })
  const passkeys = await fresh.newPage()
  await useRealWebAuthn(passkeys)
  await hubKnowsTheApp(passkeys, ALL_APP_TAGS)
  await open(passkeys, '/account/passkeys')
  await passkeys.getByRole('button', { name: 'Connect the app' }).click()
  const sheet = passkeys.getByRole('dialog', { name: 'Connect the app' })
  await expect(sheet.getByRole('img', { name: 'QR code that opens the app' })).toBeVisible()
  await sheet.getByRole('button', { name: 'Done' }).click()
  await fresh.close()
})

test('connect on a phone: "Connect in ChatGPT" opens the three steps with the address and goes nowhere', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  const csp = await guardCSP(page)
  const navigations = await appNavigations(page)
  const popups: Page[] = []
  context.on('page', (p) => popups.push(p))
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  await openBlock(school)
  const address = (await school.locator('code').textContent()) ?? ''
  expect(address).toMatch(/\/mcp\/school$/)
  await expect(school.getByRole('link', { name: 'Connect in ChatGPT' })).toHaveCount(0)
  await expect(school.getByText(/ChatGPT adds connectors only on its website: the button shows you how/)).toBeVisible()
  // Claude stays its install link on a phone.
  await expect(school.getByRole('link', { name: 'Connect in Claude' })).toHaveAttribute('href', /connectorUrl=/)
  const before = page.url()

  await school.getByRole('button', { name: 'Connect in ChatGPT' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect in ChatGPT' })
  await expect(sheet).toBeVisible()
  await expect(sheet.getByRole('listitem')).toHaveCount(3)
  await expect(sheet.getByText('On a computer, open chatgpt.com in a browser and sign in.')).toBeVisible()
  await expect(sheet.getByLabel('Connection address')).toHaveText(address)
  await expect(sheet.getByRole('link')).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Done' }).click()
  await expect(sheet).toBeHidden()

  expect(page.url()).toBe(before)
  expect(popups).toHaveLength(0)
  expect(navigations.filter((u) => u.includes('chatgpt.com'))).toEqual([])
  await csp.expectClean()
  await context.close()
})

test('app links: the passkeys page of an iPhone opens the app, and the device-link sheet has no app buttons', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)
  await open(page, '/account/passkeys')
  await page.getByRole('button', { name: 'Connect a device' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  const sheet = page.getByRole('dialog', { name: 'Connect a device' })
  await expect(sheet.getByRole('img', { name: 'Device link QR code' })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(sheet.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Done' }).click()

  await page.getByRole('button', { name: 'Connect the app' }).click()
  await expect
    .poll(() => navigations.find((u) => u.startsWith('familyhub://')))
    .toBe(`familyhub://open?hub=${encodeURIComponent('http://localhost:4175')}&kind=connect`)

  await csp.expectClean()
  await context.close()
})

test('app links: the recovery link sheet has no app buttons, even on an iPhone', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  await open(page, '/account')
  await page.getByRole('button', { name: /^Bob/ }).click()
  await page.getByRole('dialog', { name: 'Bob' }).getByRole('button', { name: 'Restore access' }).click()
  const recovery = page.getByRole('dialog', { name: 'Restore access' })
  await recovery.getByRole('button', { name: 'Create a new link' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(recovery.getByRole('img', { name: 'Recovery link QR code' })).toBeVisible()
  await expect(recovery.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(recovery.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await context.close()
})

test('app links: the join page of a recovery link has no app buttons, even on an iPhone', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Restore access' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await context.close()
})

test('app links: a TestFlight-only app passes the scheme alone, and a scheme that is no custom one is ignored', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  await useRealWebAuthn(page)
  await hubKnowsTheApp(page, '<meta name="fh-app-scheme" content="familyhub" />')
  await open(page, '/join#t=member-ok', 'signed-out')
  await page.getByRole('button', { name: 'Get started' }).click()
  await page.getByRole('button', { name: 'Next' }).click()
  await page.getByRole('button', { name: 'Create passkey' }).click()
  await expect(page.getByRole('heading', { name: 'All set, Grandma!' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Open in the app' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)

  const other = await context.newPage()
  await useRealWebAuthn(other)
  await hubKnowsTheApp(other, '<meta name="fh-app-scheme" content="https" />')
  await open(other, '/join#t=member-ok', 'signed-out')
  await other.getByRole('button', { name: 'Get started' }).click()
  await other.getByRole('button', { name: 'Next' }).click()
  await other.getByRole('button', { name: 'Create passkey' }).click()
  await expect(other.getByRole('heading', { name: 'All set, Grandma!' })).toBeVisible()
  await expect(other.getByRole('button', { name: 'Open in the app' })).toHaveCount(0)
  await expect(other.getByRole('link', { name: 'Download on the App Store' })).toHaveCount(0)
  await context.close()
})

test('the owner sets a service up: a refused password, then a good one', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'trouble')
  const school = page.getByRole('region', { name: 'School diary' })
  await expect(school.getByText('Needs setup')).toBeVisible()
  await cardToggle(school, 'School diary').click()
  await school.getByRole('button', { name: /Setup/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: School diary' })
  await expect(sheet.getByText("The service couldn't sign in with these. Check the login and password.")).toBeVisible()
  await sheet.getByRole('textbox', { name: 'Diary login' }).fill('alice.k')
  await sheet.getByLabel('Diary password').fill('wrong')
  await sheet.getByRole('button', { name: 'Save' }).click()
  // A setup write needs a fresh passkey; the window it opens covers the second try.
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To change the setup of “School diary”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Confirm' }).click()
  // The module refused it: the password field is emptied for a new try, the login is kept as saved.
  await expect(sheet.getByLabel('Diary password')).toHaveValue('')
  await expect(sheet.getByRole('textbox', { name: 'Diary login' })).toHaveAttribute('placeholder', 'Saved — leave empty to keep')
  await expect(sheet.getByText("The service couldn't sign in with these. Check the login and password.")).toBeVisible()
  await sheet.getByLabel('Diary password').fill('right-one')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(school.getByText('Working')).toBeVisible()
  await csp.expectClean()
})

test('a personal setup: everyone signs in to their own in steps, the password sealed in the browser', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal')
  const notes = page.getByRole('region', { name: 'Notebook' })
  // The family's flag means nothing here: the owner sees her own setup, which she has not done yet.
  await expect(notes.getByText('Needs setup').first()).toBeVisible()
  await cardToggle(notes, 'Notebook').click()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toContainText('Needs setup')
  await notes.getByRole('button', { name: /My Notebook/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: Notebook' })
  await expect(sheet.getByText('Step 1 of 2')).toBeVisible()
  await expect(sheet.getByText('The notebook emails a sign-in code to this address.')).toBeVisible()
  await expect(sheet.getByLabel('Code from the email')).toHaveCount(0)
  await sheet.getByRole('textbox', { name: 'Email' }).fill('alice@example.org')
  await sheet.getByRole('button', { name: 'Next' }).click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To change the setup of “Notebook”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Confirm' }).click()

  await expect(sheet.getByText('Step 2 of 2')).toBeVisible()
  await expect(sheet.getByLabel('Email', { exact: true })).toHaveCount(0)
  // A mistyped address: "Start over" clears the sign-in at once and goes back to the first step.
  await sheet.getByRole('button', { name: 'Start over' }).click()
  await expect(sheet.getByText('Step 1 of 2')).toBeVisible()
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  await expect(sheet.getByRole('textbox', { name: 'Email' })).not.toHaveAttribute('placeholder')
  await expect(sheet.getByRole('button', { name: 'Start over' })).toHaveCount(0)
  await sheet.getByRole('textbox', { name: 'Email' }).fill('alice@example.org')
  await sheet.getByRole('button', { name: 'Next' }).click()
  await expect(sheet.getByText('Step 2 of 2')).toBeVisible()
  const password = sheet.getByLabel('Password (if you set one)')
  await expect(password).toHaveAttribute('type', 'password')
  await expect(password).toHaveAttribute('autocomplete', 'off')
  await expect(password).toHaveAttribute('data-1p-ignore', 'true')
  await expect(password).toHaveAttribute('data-lpignore', 'true')
  await expect(password).toHaveAttribute('data-bwignore', 'true')
  await sheet.getByRole('textbox', { name: 'Code from the email' }).fill('123456')
  await sheet.getByRole('button', { name: 'Save' }).click()
  // The module's own words for its error code, from its manifest.
  await expect(sheet.getByText('Your notebook has a password: enter it with the code.')).toBeVisible()
  // The step's caption, note, error and the sealed field's hint pass axe too.
  const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  expect(axe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])

  // The module replaces its key while the password is typed: the value sealed to the old one is refused, the new key
  // is fetched, and the password is asked again.
  await page.evaluate(() => (window as unknown as { __fhMock: { rotateKey: () => void } }).__fhMock.rotateKey())
  await password.fill('correct horse')
  const [put] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/api/account/modules/notes/setup')),
    sheet.getByRole('button', { name: 'Save' }).click(),
  ])
  const sent = put.postData() ?? ''
  expect(sent).not.toContain('correct horse')
  expect((JSON.parse(sent) as { values: Record<string, string> }).values).toEqual({ password: expect.stringMatching(/^sealed\.v1\.[A-Za-z0-9_-]{1,64}\.[A-Za-z0-9_-]{512}$/) })
  await expect(sheet.getByText('The encryption key changed while you were typing. Enter again: “Password (if you set one)”.')).toBeVisible()
  await expect(password).toHaveValue('')

  await password.fill('wrong')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet.getByText("The service didn't accept these. Check them and save again.")).toBeVisible()
  await expect(password).toHaveValue('')
  await password.fill('correct horse')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(notes.getByText('Working')).toBeVisible()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toContainText('Done')

  // Done: no form any more, only "Sign out", which forgets her; the step-up window of a moment ago still covers it.
  await notes.getByRole('button', { name: /My Notebook/ }).click()
  await expect(sheet.getByText("You're signed in. To change anything, sign out and set it up again.")).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Sign out' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Sign out of “Notebook”?' })
  await expect(ask.getByText('The service forgets you: it signs out of your account and erases your data. You can set it up again any time.')).toBeVisible()
  await ask.getByRole('button', { name: 'Sign out' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: 'Signed out of “Notebook”' })).toBeAttached()
  await expect(notes.getByText('Needs setup').first()).toBeVisible()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toContainText('Needs setup')
  // The family's setup of another service is the owner's, as before.
  await expect((await openCard(page, 'School diary')).getByRole('button', { name: /^Setup/ })).toBeVisible()
  await csp.expectClean()
})

test('a personal setup: a member has a row of their own and nothing of the family’s', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-member')
  const notes = page.getByRole('region', { name: 'Notebook' })
  await openAllCards(page)
  await expect(notes.getByText('Working')).toBeVisible()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toContainText('Done')
  await expect(page.getByRole('button', { name: /^Setup/ })).toHaveCount(0)
  // The owner's switches are not here (the ticks of the card «Family Hub» are the member's own).
  await expect(page.getByRole('switch', { name: 'On for the family' })).toHaveCount(0)
  await notes.getByRole('button', { name: /My Notebook/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: Notebook' })
  await expect(sheet.getByText("You're signed in. To change anything, sign out and set it up again.")).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await csp.expectClean()
})

// A personal service switched off for the family, or hidden from it, while people are still signed in to it: they may
// only sign out ("Sign out"), and nobody signs in until it is on again. The "Sign out" texts are the setup sheet's, with
// one of their own: signing in again waits for the switch.
const LEAVE_TEXT = "The service forgets you: it signs out of your account and erases your data. While it is off, you can't sign in again."

/** signOut confirms "Sign out" on the card and the step-up after it, and waits for the toast. */
async function signOut(page: Page, card: Locator) {
  await card.getByRole('button', { name: 'Sign out' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Sign out of “Notebook”?' })
  await expect(ask.getByText(LEAVE_TEXT)).toBeVisible()
  await ask.getByRole('button', { name: 'Sign out' }).click()
  await expect(stepUpDialog(page).getByText('To sign out of “Notebook”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await expect(toast(page, 'Signed out of “Notebook”')).toBeAttached()
}

test('a personal service switched off: a member still signed in gets a bare card, signs out and it is gone', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-off')
  const notes = page.getByRole('region', { name: 'Notebook' })
  await expect(notes.getByText('This service is switched off')).toBeVisible()
  await cardToggle(notes, 'Notebook').click()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toHaveCount(0)
  await expect(notes.getByRole('switch')).toHaveCount(0)
  await expect(notes.getByText('Connection address')).toHaveCount(0)
  await signOut(page, notes)
  await expect(notes).toHaveCount(0)
  // Out for good: a member who is not signed in sees nothing of a service that is off.
  await page.reload()
  await expect(page.getByRole('region', { name: 'School diary' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Notebook' })).toHaveCount(0)
  await csp.expectClean()
})

test('a personal service switched off: the owner signed in to it gets "Sign out" under the switch, and no way to sign in', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-off-owner')
  const notes = page.getByRole('region', { name: 'Notebook' })
  await expect(notes.getByText('Off', { exact: true })).toBeVisible()
  await cardToggle(notes, 'Notebook').click()
  await expect(notes.getByRole('switch', { name: 'On for the family' })).not.toBeChecked()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toHaveCount(0)
  // A sign-in is refused before step-up (module_off), the owner's too; only every key "" goes through.
  const refused = await page.evaluate(async () => {
    const r = await fetch('/api/account/modules/notes/setup', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json', 'X-Family-Hub': '1' },
      body: JSON.stringify({ values: { login: 'someone@example.org' } }),
    })
    return [r.status, ((await r.json()) as { error: string }).error]
  })
  expect(refused).toEqual([403, 'module_off'])
  await signOut(page, notes)
  await expect(notes.getByRole('button', { name: 'Sign out' })).toHaveCount(0)
  // Switched on again, it is hers to set up anew (the step-up of a moment ago still covers the switch).
  await notes.getByRole('switch', { name: 'On for the family' }).click()
  await expect(notes.getByRole('button', { name: /My Notebook/ })).toContainText('Needs setup')
  await csp.expectClean()
})

test('a personal service hidden from the family: a bare card for the owner too, "Sign out" and it is gone', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-hidden')
  const notes = page.getByRole('region', { name: 'Notebook' })
  await expect(notes.getByText('This service is no longer available')).toBeVisible()
  await cardToggle(notes, 'Notebook').click()
  await expect(notes.getByRole('switch')).toHaveCount(0)
  await expect(notes.getByText('Off', { exact: true })).toHaveCount(0)
  await expect(notes.getByText('Connection address')).toHaveCount(0)
  await signOut(page, notes)
  await expect(notes).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('region', { name: 'School diary' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Notebook' })).toHaveCount(0)
  await csp.expectClean()
})

test('the owner resets a family setup: a confirmation, step-up, and the service needs setting up again', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  await school.getByRole('button', { name: /^Setup/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Setup: School diary' })
  // A setup without steps keeps its form, with "Reset setup" under it.
  await expect(sheet.getByRole('textbox', { name: 'Diary login' })).toHaveAttribute('placeholder', 'Saved — leave empty to keep')
  await sheet.getByRole('button', { name: 'Reset setup' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Reset the setup of “School diary”?' })
  await expect(ask.getByText("The service forgets these settings and stops working for the family until it's set up again.")).toBeVisible()
  await ask.getByRole('button', { name: 'Reset setup' }).click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To reset the setup of “School diary”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Confirm' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: '“School diary” setup reset' })).toBeAttached()
  await expect(school.getByText('Needs setup').first()).toBeVisible()
  await csp.expectClean()
})

test('the owner switches a service off: step-up first, and a cancel puts the switch back', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'School diary')
  const toggle = school.getByRole('switch', { name: 'On for the family' })
  await expect(toggle).toBeChecked()
  await toggle.click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To switch off “School diary”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Cancel' }).click()
  await expect(stepUp).toBeHidden()
  await expect(toggle).toBeChecked()
  await toggle.click()
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/account/modules/school/disable') && r.ok()),
    stepUp.getByRole('button', { name: 'Confirm' }).click(),
  ])
  await expect(toggle).not.toBeChecked()
  await page.reload()
  await expect((await openCard(page, 'School diary')).getByRole('switch', { name: 'On for the family' })).not.toBeChecked()
  await csp.expectClean()
})

test('"Delete everything": typed confirmation, a module that fails, then a retry', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/delete', 'delete-fails')
  const remove = page.getByRole('button', { name: 'Delete everything' })
  await expect(remove).toBeDisabled()
  await page.getByRole('textbox', { name: "Type the family's name: Our family" }).fill('Our family')
  await remove.click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByText("“School diary” didn't answer. The family isn't deleted yet — try again.")).toBeVisible()
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('heading', { name: 'Everything is deleted' })).toBeVisible()
  await csp.expectClean()
})

test('"Delete everything": a module that is not installed blocks the owner, and the admin wipes its kept data', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/delete', 'delete-kept')
  await page.getByRole('textbox', { name: "Type the family's name: Our family" }).fill('Our family')
  await page.getByRole('button', { name: 'Delete everything' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByText(/“weather” isn't installed now/)).toBeVisible()

  // The superadmin (the same person here) wipes the kept data: typed id, the job.
  await page.goto('/admin')
  await page.getByRole('button', { name: /weather/ }).click()
  const sheet = page.getByRole('dialog', { name: /Erase the data/ })
  const wipe = sheet.getByRole('button', { name: 'Erase the data' })
  await expect(wipe).toBeDisabled()
  await sheet.getByRole('textbox').fill('weather')
  await wipe.click() // the step-up of the delete a moment ago is still valid
  // The last kept module is gone, so the section and its sheet leave with the toast.
  await expect(page.getByText('The data of “weather” is erased').first()).toBeVisible({ timeout: 15_000 })
  await expect(page.getByText('Not installed, data kept')).toHaveCount(0)
  await csp.expectClean()
})

/** mockPeople is the ids of the people the mock hub holds (its state is in sessionStorage). */
const mockPeople = async (page: Page) =>
  (await page.evaluate(() => JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { people: { id: string }[] })).people.map((p) => p.id)

test('"Delete my account": a member types their name, confirms with the passkey and is gone; the family stays', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account', 'member')
  await expect(page.getByText('Removes you from the “Our family” family. The family and its data stay.')).toBeVisible()
  await page.getByRole('button', { name: 'Delete my account' }).click()
  const sheet = page.getByRole('dialog', { name: 'Delete my account' })
  await expect(sheet.getByText("You'll leave the “Our family” family")).toBeVisible()
  const remove = sheet.getByRole('button', { name: 'Delete my account' })
  await expect(remove).toBeDisabled()
  await sheet.getByRole('textbox', { name: 'Type your name: Bob' }).fill('Bob')
  await remove.click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByRole('heading', { name: 'Your account is deleted' })).toBeVisible()
  await expect.poll(() => mockPeople(page)).not.toContain('per_bob')
  expect(await mockPeople(page)).toContain('per_alice')
  await csp.expectClean()
})

test('"Delete my account": the last owner is told why not and pointed to "Delete everything"; nothing is deleted', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account', 'last-owner')
  await page.getByRole('button', { name: 'Delete my account' }).click()
  const sheet = page.getByRole('dialog', { name: 'Delete my account' })
  await expect(sheet.getByText(/You're the last owner of the “The Browns” family/)).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await sheet.getByRole('link', { name: 'Delete everything' }).click()
  await expect(page).toHaveURL(/\/account\/delete/)
  expect(await mockPeople(page)).toContain('per_marek')
  await csp.expectClean()
})

test('admin: stop a module, change who can use it', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/admin/modules/school')
  await expect(page.getByRole('heading', { name: 'School diary', level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Stop' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Stop' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  const job = page.getByRole('dialog', { name: 'Stopping “School diary”' })
  await expect(job.getByText('“School diary” is stopped')).toBeVisible({ timeout: 15_000 })
  await job.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('button', { name: 'Start' })).toBeVisible()

  await page.getByRole('button', { name: /Who can use it/ }).click()
  const vis = page.getByRole('dialog', { name: 'Who can use it' })
  await vis.getByRole('switch', { name: 'All families' }).click()
  await vis.getByRole('checkbox', { name: 'The Browns' }).click()
  await vis.getByRole('button', { name: 'Save' }).click()
  await expect(vis).toBeHidden()
  await expect(page.getByText('1 family')).toBeVisible()
  await csp.expectClean()
})

test('admin: a module updates by its release tags, and the version that runs offers no update', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/admin/modules/school')
  const update = page.getByRole('link', { name: 'Update: v1.4.0 → v1.5.0' })
  await expect(update).toBeVisible()
  await expect(page.getByRole('link', { name: "What's new" })).toHaveAttribute('href', 'https://github.com/example/school-module/releases/tag/v1.5.0')

  // The update plans the latest release at once: from which tag to which, and the commits.
  await update.click()
  await expect(page.getByText('v1.4.0 → v1.5.0')).toBeVisible()
  await expect(page.getByText(/^[0-9a-f]{7} → [0-9a-f]{7}$/)).toBeVisible()
  await page.getByRole('button', { name: 'Update “School diary”' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByText('“School diary” is updated')).toBeVisible({ timeout: 20_000 })
  await page.getByRole('button', { name: 'Open the module' }).click()
  await expect(page.getByText('The latest version, v1.5.0, is installed')).toBeVisible()
  await expect(page.getByRole('link', { name: /^Update/ })).toHaveCount(0)
  await page.getByRole('button', { name: 'Check again' }).click()
  await expect(page.getByText('The latest version, v1.5.0, is installed')).toBeVisible()

  // The update page of the version that runs has nothing to install.
  await page.goto('/admin/deploy?module=school')
  await expect(page.getByText('The latest version is already installed')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Update “School diary”' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Change the source' })).toBeVisible()
  await csp.expectClean()
})

test('admin: without release tags the update names commits; when the deployer cannot tell, the plain "Update"', async ({ page }) => {
  await open(page, '/admin/modules/hello')
  await expect(page.getByRole('link', { name: /^Update: [0-9a-f]{7} → [0-9a-f]{7}$/ })).toBeVisible()
  await open(page, '/admin/modules/photos')
  await expect(page.getByText('The latest version, v0.9.2, is installed')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Check again' })).toBeVisible()
  await open(page, '/admin/modules/school', 'trouble')
  await expect(page.getByRole('link', { name: 'Update', exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Update', exact: true }).click()
  await expect(page.getByRole('textbox', { name: 'Branch, tag or commit' })).toHaveValue('main')
})

test('admin: a repo outside the allowlist is refused with the command to allow it', async ({ page }) => {
  await open(page, '/admin/deploy')
  await page.getByRole('textbox', { name: 'Repository' }).fill('https://github.com/someone/else')
  await page.getByRole('button', { name: 'Check' }).click()
  await expect(page.getByRole('heading', { name: "This repo isn't allowed" })).toBeVisible()
  await expect(page.getByText('docker compose exec deployer deployer allow add github.com/someone/else@main')).toBeVisible()
})

test('admin: alerts show where the modules are, and the Telegram settings never show the token', async ({ page }) => {
  await open(page, '/admin', 'trouble')
  await expect(page.getByText('Not working for 1 family')).toBeVisible()
  await page.getByRole('link', { name: /Alerts/ }).click()
  await expect(page.getByText('acc_kowalscy')).toBeVisible()
  await page.getByRole('button', { name: /^Telegram/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Telegram' })
  await expect(sheet.getByRole('textbox', { name: 'Bot token' })).toHaveValue('')
  await sheet.getByRole('textbox', { name: 'Chat ID' }).fill('-100777')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Telegram settings saved' })).toBeAttached()
  await expect(page.getByText('-100777')).toBeVisible()
  await page.getByRole('button', { name: 'Send a test message' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Message sent' })).toBeAttached()
})

test('admin: nothing is watched until the superadmin picks a module, with step-up, and the pick stays', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/admin/alerts')
  const watched = page.getByRole('region', { name: 'Watched modules' })
  const school = watched.getByRole('switch', { name: 'School diary' })
  await expect(school).not.toBeChecked()
  await expect(watched.getByRole('switch', { name: 'Photo album' })).not.toBeChecked()
  await school.click()
  const stepUp = page.getByRole('dialog', { name: "Confirm it's you" })
  await expect(stepUp.getByText('To start the alerts for “School diary”, confirm with Face ID or Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Cancel' }).click()
  await expect(stepUp).toBeHidden()
  await expect(school).not.toBeChecked()
  await school.click()
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/admin/alerts/telegram') && r.request().method() === 'PUT' && r.ok()),
    stepUp.getByRole('button', { name: 'Confirm' }).click(),
  ])
  await expect(school).toBeChecked()
  await page.reload()
  await expect(page.getByRole('region', { name: 'Watched modules' }).getByRole('switch', { name: 'School diary' })).toBeChecked()
  await expect(page.getByRole('region', { name: 'Watched modules' }).getByRole('switch', { name: 'Photo album' })).not.toBeChecked()
  await csp.expectClean()
})

test('a member never sees the admin', async ({ page }) => {
  await open(page, '/admin', 'member')
  await expect(page.getByRole('heading', { name: 'No access' })).toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Admin' })).toHaveCount(0)
})

test('the language switches at once and stays', async ({ page }) => {
  await open(page, '/account/language')
  await page.getByRole('radio', { name: 'English' }).click()
  await expect(page.getByRole('heading', { name: 'Language', level: 1 })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Language', level: 1 })).toBeVisible()
  await expect(page.locator('html')).toHaveAttribute('lang', 'en')
})

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    const screens: [string, string, string][] = [
      ['/login', 'signed-out', 'Sign in'],
      ['/setup#t=setup-ok', 'not-set-up', 'Welcome to Family Hub'],
      ['/consent?txn=txn_school', 'default', 'Allow'],
      ['/consent?txn=txn_phish', 'default', "This request wasn't opened from ChatGPT"],
      ['/connect#school', 'default', 'Assistants'],
      ['/connect?connected#school', 'default', 'Connection address'],
      ['/account', 'default', 'People'],
      ['/account/passkeys', 'default', 'MacBook Pro'],
      ['/account/sessions', 'default', 'This device'],
      ['/join#t=device-ok', 'signed-out', 'Connect this device'],
      ['/account/audit', 'member', 'Only your own entries'],
      ['/admin', 'default', 'Families'],
      ['/admin/modules/school', 'default', 'Source'],
      ['/admin/modules/photos', 'default', 'The latest version, v0.9.2, is installed'],
      ['/admin/deploy?module=school', 'default', 'v1.4.0 → v1.5.0'],
      ['/connect', 'trouble', 'Needs setup'],
      ['/connect#notes', 'personal', 'My Notebook'],
      ['/connect#notes', 'personal-off-owner', 'Sign out'],
      ['/connect', 'personal-hidden', 'This service is no longer available'],
      ['/connect', 'personal-off', 'This service is switched off'],
      ['/admin/alerts', 'trouble', 'acc_kowalscy'],
      ['/admin/modules/school', 'trouble', 'Not working for families'],
      ['/join#t=recovery-ok', 'signed-out', 'Restore access'],
    ]
    for (const [path, scenario, text] of screens) {
      await open(page, path, scenario)
      await expect(page.getByText(text).first()).toBeVisible()
      await page.waitForTimeout(500)
      // The bar's inline title is an aria-hidden copy of the large title that fades in as the page scrolls: a page
      // that an anchor scrolls a little (a taller card) leaves it half transparent, which is no contrast failure.
      const result = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
        .exclude('header .inset-x-\\[28\\%\\][aria-hidden="true"]')
        .analyze()
      const serious = result.violations
        .filter((v) => v.impact === 'serious' || v.impact === 'critical')
        .map((v) => `${path} [${scenario}] ${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
      expect(serious).toEqual([])
    }
  })
}

// App connect (auth.Options.AppConnect): the native app opens /connect-app#c=<challenge>&s=<state> in a system sheet;
// the person approves with their passkey and the page navigates to <scheme>://connect?code=…&state=…, which the sheet
// hands to the app. A fixed PKCE pair (the RFC 7636 appendix B one) keeps the test deterministic.
const PKCE_VERIFIER = 'dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk'
const PKCE_CHALLENGE = 'E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM'
const PKCE_STATE = 'c3RhdGUtc3RhdGUtMTIzNA'

/** appNavigations records the URLs the page tries to navigate to, including a custom scheme Chromium cannot open. */
async function appNavigations(page: Page) {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Page.enable')
  const urls: string[] = []
  cdp.on('Page.frameRequestedNavigation', (e: { url: string }) => urls.push(e.url))
  return urls
}

/** exchange is POST /api/auth/app-connect/token, made by the page's own fetch so that the mock API answers it. */
const exchange = (page: Page, code: string, verifier: string) =>
  page.evaluate(
    async ([c, v]) => {
      const r = await fetch('/api/auth/app-connect/token', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Family-Hub': '1' },
        body: JSON.stringify({ code: c, verifier: v }),
      })
      return { status: r.status, body: (await r.json()) as { token?: string } }
    },
    [code, verifier],
  )

test('app connect: /connect-app asks, the passkey approves, the page hands the code to the app, and only the verifier opens it', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)

  await open(page, `/connect-app#c=${PKCE_CHALLENGE}&s=${PKCE_STATE}`)
  await expect(page.getByRole('heading', { name: 'Connect Family Hub AI to your account?' })).toBeVisible()
  await expect(page.getByText('Continue only if, a moment ago, you tapped sign-in in Family Hub AI', { exact: false })).toBeVisible()
  // The challenge and the state are out of the address bar.
  expect(page.url()).not.toContain(PKCE_CHALLENGE)

  await page.getByRole('button', { name: 'Connect', exact: true }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Confirm' }).click()
  await expect.poll(() => navigations.find((u) => u.startsWith('familyhub://'))).toBeTruthy()
  const back = new URL(navigations.find((u) => u.startsWith('familyhub://')) as string)
  expect(back.protocol).toBe('familyhub:')
  expect(back.hostname).toBe('connect')
  expect(back.searchParams.get('state')).toBe(PKCE_STATE)
  expect(back.searchParams.get('iss')).toBe(new URL(page.url()).origin) // the app checks the issuer against the hub it opened
  const code = back.searchParams.get('code') as string
  expect(code).toMatch(/^[A-Za-z0-9_-]{43}$/)

  // The exchange: a wrong verifier gets 404 and leaves the code alive, the right one gets a token once.
  expect((await exchange(page, code, 'A'.repeat(43))).status).toBe(404)
  const ok = await exchange(page, code, PKCE_VERIFIER)
  expect(ok.status).toBe(200)
  expect(ok.body.token).toMatch(/^[A-Za-z0-9_-]{43}$/)
  expect((await exchange(page, code, PKCE_VERIFIER)).status).toBe(404)
  await csp.expectClean()
})

test('app connect: "Cancel" sends error=cancelled with the state, and a hub without an app says so', async ({ page }) => {
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)
  await open(page, `/connect-app#c=${PKCE_CHALLENGE}&s=${PKCE_STATE}`)
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect.poll(() => navigations.find((u) => u.startsWith('familyhub://'))).toBe(`familyhub://connect?error=cancelled&state=${PKCE_STATE}&iss=${encodeURIComponent(new URL(page.url()).origin)}`)

  const bare = await page.context().newPage()
  await open(bare, `/connect-app#c=${PKCE_CHALLENGE}&s=${PKCE_STATE}`)
  await expect(bare.getByRole('heading', { name: 'This hub has no app set up' })).toBeVisible()
})
