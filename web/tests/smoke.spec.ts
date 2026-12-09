import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Browser, type Locator, type Page } from '@playwright/test'
import { assistantAnswers, cardToggle, expireStepUp, guardCSP, open, openAllCards, openCard, useRealWebAuthn } from './helpers'

// Smoke tests against the mock API: the first
// run, an invite, consent with and without a session, /connect, step-up, a personal setup in steps with a sealed field
// and signing out of one that is switched off or hidden, where you are signed in, device links, recovery links (the notice with the person's connections, the pending-recovery
// banner) and the join pages for both, the iPhone app's links (the hub's meta tags: «Открыть в приложении» never copies), the 14 languages on offer and right to left,
// «Удалить всё» and the admin's deploy wizard and module actions. Passkeys go through Chrome's virtual authenticator (real WebAuthn ceremonies), and every test
// fails on a CSP violation or a page error.

test('the walk: setup → connect → consent → connect → an admin deploy', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await assistantAnswers(page)

  // The first run, from the setup link the server printed.
  await open(page, '/setup#t=setup-ok', 'not-set-up')
  await expect(page.getByRole('heading', { name: 'Добро пожаловать в Family Hub' })).toBeVisible()
  expect(page.url()).not.toContain('#t=')
  await page.getByRole('button', { name: 'Начать' }).click()
  await page.getByRole('textbox', { name: 'Ваше имя' }).fill('Алиса')
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('textbox', { name: 'Название семьи' }).fill('Наша семья')
  await expect(page.getByText('Приглашённые увидят: «Наша семья»')).toBeVisible()
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Алиса!' })).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await page.getByRole('button', { name: 'Открыть хаб' }).click()
  await expect(page).toHaveURL(/\/admin$/)
  await expect(page.getByRole('heading', { name: 'Управление', level: 1 })).toBeVisible()

  // The owner switches the school diary on for the new family and sees its address.
  await page.getByRole('navigation', { name: 'Разделы' }).getByRole('link', { name: 'Сервисы' }).click()
  const school = await openCard(page, 'Школьный дневник')
  // The switch flips at once (optimistic); the walk goes on once the hub has answered.
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/account/modules/school/enable') && r.ok()),
    school.getByRole('switch', { name: 'Включён для семьи' }).click(),
  ])
  await expect(school.locator('code')).toHaveText(/\/mcp\/school$/)
  await expect(school.getByRole('link', { name: 'Подключить в ChatGPT' })).toHaveAttribute('href', 'https://chatgpt.com/plugins')
  // Claude's button is its install link: the add-connector dialog opens with the service's name and address filled in.
  const address = (await school.locator('code').textContent()) ?? ''
  await expect(school.getByRole('link', { name: 'Подключить в Claude' })).toHaveAttribute(
    'href',
    `https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=${encodeURIComponent('Школьный дневник')}&connectorUrl=${encodeURIComponent(address)}`,
  )

  // ChatGPT's connector window lands on the consent screen; Allow sends it back with code, state and iss. It is a new
  // connection, but the person registered a minute ago, which counts as Face ID: one tap, no extra prompt.
  await page.goto('/consent?txn=txn_school')
  await expect(page.getByRole('heading', { name: 'ChatGPT просит доступ к «Школьный дневник»' })).toBeVisible()
  await expect(page.getByText('Написать учителю')).toBeVisible()
  await expect(page.getByText('chatgpt.com', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Разрешить' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector_platform_oauth_redirect\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('code')).toMatch(/^c_/)
  expect(back.searchParams.get('state')).toBe('st_school')
  expect(back.searchParams.get('iss')).toBe('http://localhost:4175')

  // /connect shows the new connection, and it can be revoked.
  await page.goto('/connect')
  const card = await openCard(page, 'Школьный дневник')
  const revoke = card.getByRole('button', { name: 'Отключить ChatGPT (Алиса)' })
  await expect(revoke).toBeVisible()
  await revoke.click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Отключить' }).click()
  await expect(card.getByText('Пока не подключён ни к одному ассистенту.')).toBeVisible()

  // The superadmin installs a module: plan → step-up → the job, step by step. The step-up window of the registration
  // has run out by now.
  await expireStepUp(page)
  await page.goto('/admin/deploy')
  await page.getByRole('textbox', { name: 'Репозиторий' }).fill('example/hello')
  await expect(page.getByRole('textbox', { name: 'Папка в репозитории' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Проверить' }).click()
  await expect(page.getByRole('heading', { name: 'Заметки' })).toBeVisible()
  await expect(page.getByText('Что внутри')).toBeVisible()
  await page.getByRole('button', { name: 'Установить «Заметки»' }).click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы установить «Заметки», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByText('Собираем образ')).toBeVisible()
  await expect(page.getByText('«Заметки» установлен')).toBeVisible({ timeout: 20_000 })
  await page.getByRole('button', { name: 'Открыть модуль' }).click()
  await expect(page.getByRole('heading', { name: 'Заметки', level: 1 })).toBeVisible()
  await expect(page.getByText('Работает').first()).toBeVisible()
  await csp.expectClean()
})

test('consent without a session: sign in in place, then deny', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_photos', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Подключение к Family Hub' })).toBeVisible()
  await page.getByRole('button', { name: 'Войти' }).click()
  await expect(page.getByRole('heading', { name: 'Claude просит доступ к «Фотоальбом»' })).toBeVisible()
  await expect(page.getByText('Создать альбом')).toBeVisible()
  await page.getByRole('button', { name: 'Отказать' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('error')).toBe('access_denied')
  expect(back.searchParams.get('state')).toBe('st_photos')
  await csp.expectClean()
})

test('consent refusals: an expired request and a service that is off', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/consent?txn=txn_gone')
  await expect(page.getByRole('heading', { name: 'Запрос устарел' })).toBeVisible()
  await open(page, '/consent?txn=txn_hello')
  await expect(page.getByRole('heading', { name: 'Сервис выключен в вашей семье' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Открыть сервисы' })).toHaveAttribute('href', '/connect')
  await csp.expectClean()
})

// ---------------------------------------------------------------- the consent hardening on screen

const stepUpDialog = (page: Page) => page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
/** toast is the live region the toaster announces a message in (the visible toast carries the same words). */
const toast = (page: Page, text: string) => page.getByRole('status').filter({ hasText: text })

test('consent, a new connection: Face ID first; cancel keeps the request, confirm sends the window back', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  // Alice has no Claude connection to the school diary, and her session is past the 5 minutes after sign-in.
  await open(page, '/consent?txn=txn_school_claude')
  await expect(page.getByRole('heading', { name: 'Claude просит доступ к «Школьный дневник»' })).toBeVisible()
  await expect(page.getByText('Разрешайте, только если вы сами только что нажали «Подключить» в ChatGPT или Claude.', { exact: false })).toBeVisible()
  const allow = page.getByRole('button', { name: 'Разрешить' })
  await allow.click()
  await expect(stepUpDialog(page).getByText('Чтобы подключить Claude к «Школьный дневник», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Отмена' }).click()
  await expect(stepUpDialog(page)).toBeHidden()
  // Nothing was answered: the request is still here and both buttons work.
  await expect(allow).toBeEnabled()
  await expect(page).toHaveURL(/\/consent\?txn=txn_school_claude/)
  await allow.click()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  const back = new URL(page.url())
  expect(back.searchParams.get('code')).toMatch(/^c_/)
  expect(back.searchParams.get('state')).toBe('st_school_claude')
  await csp.expectClean()
})

test('consent, reconnecting an existing connection is one tap', async ({ page }) => {
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_school')
  await expect(page.getByText('Вы уже разрешали это раньше.', { exact: false })).toBeVisible()
  await page.getByRole('button', { name: 'Разрешить' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector_platform_oauth_redirect\?/)
})

test('consent right after signing in: a new connection needs no second prompt', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_school_claude', 'signed-out')
  await page.getByRole('button', { name: 'Войти' }).click()
  await expect(page.getByRole('heading', { name: 'Claude просит доступ к «Школьный дневник»' })).toBeVisible()
  await page.getByRole('button', { name: 'Разрешить' }).click()
  await page.waitForURL(/^https:\/\/claude\.ai\/api\/mcp\/auth_callback\?/)
  expect(new URL(page.url()).searchParams.get('code')).toMatch(/^c_/)
  await csp.expectClean()
})

test('consent phishing: the red warning, the unverified name, then Deny', async ({ page }) => {
  const csp = await guardCSP(page)
  await assistantAnswers(page)
  await open(page, '/consent?txn=txn_phish')
  const warning = page.getByRole('alert').filter({ hasText: 'Запрос открыт не из ChatGPT' })
  await expect(warning).toBeVisible()
  await expect(warning).toContainText('нажмите «Отказать»')
  await expect(page.getByText('Название указало само приложение')).toBeVisible()
  await expect(page.getByText('Diary Helper')).toBeVisible()
  await expect(page.getByText('chatgpt.com', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Разрешить' })).toHaveAccessibleDescription(/только если вы сами только что нажали/)
  await page.getByRole('button', { name: 'Отказать' }).click()
  await page.waitForURL(/^https:\/\/chatgpt\.com\/connector\/oauth\/c_7f3k2m9q\?/)
  expect(new URL(page.url()).searchParams.get('error')).toBe('access_denied')
  await csp.expectClean()
})

test('consent started in another browser says to start again', async ({ page }) => {
  await open(page, '/consent?txn=txn_foreign')
  await expect(page.getByRole('heading', { name: 'Начните подключение заново' })).toBeVisible()
  await expect(page.getByText(/Если ссылку вам прислали, просто закройте её/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Разрешить' })).toHaveCount(0)
})

test('where you are signed in: this browser, the app and Safari; the app is signed out after a step-up', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/sessions')
  await expect(page.getByRole('heading', { name: 'Где выполнен вход' })).toBeVisible()
  await expect(page.getByText('Это устройство')).toBeVisible()
  await expect(page.getByText('Chrome на Mac', { exact: true })).toBeVisible()
  await expect(page.getByText('Safari на iPhone', { exact: true })).toBeVisible()
  const app = 'Family Hub AI на iPhone'
  await expect(page.getByText(app, { exact: true })).toBeVisible()

  const ended = page.waitForRequest((r) => r.url().endsWith('/api/me/sessions/ses_aliceapp22222222') && r.method() === 'DELETE')
  await page.getByRole('button', { name: `Выйти: ${app}` }).click()
  await page.getByRole('alertdialog', { name: `Выйти на «${app}»?` }).getByRole('button', { name: 'Выйти' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  expect((await ended).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, `Вход на «${app}» завершён`)).toHaveCount(1)
  await expect(page.getByText(app, { exact: true })).toHaveCount(0)
  await expect(page.getByText('Safari на iPhone', { exact: true })).toBeVisible()
  await csp.expectClean()
})

test('sessions and passkeys: sign out other devices, and removing a passkey says they were signed out', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  // «Выйти на других устройствах» lives on «Где выполнен вход» once the hub lists sessions.
  await open(page, '/account/sessions')
  const revoked = page.waitForRequest((r) => r.url().endsWith('/api/me/sessions/revoke') && r.method() === 'POST')
  await page.getByRole('button', { name: 'Выйти на других устройствах' }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Выйти на всех других устройствах?' })
  await expect(confirm.getByText('Это устройство останется в хабе.', { exact: false })).toBeVisible()
  await confirm.getByRole('button', { name: 'Выйти' }).click()
  await expect(stepUpDialog(page).getByText('Чтобы выйти на других устройствах, нужен Face ID или Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  expect((await revoked).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Другие устройства вышли из хаба')).toHaveCount(1)

  await expect(page.getByText('Safari на iPhone', { exact: true })).toHaveCount(0)

  // The step-up window is open now: removing a passkey goes straight through.
  await open(page, '/account/passkeys')
  await page.getByRole('button', { name: /^MacBook Pro/ }).click()
  await page.getByRole('dialog', { name: 'MacBook Pro' }).getByRole('button', { name: 'Удалить' }).click()
  const sure = page.getByRole('alertdialog')
  await expect(sure.getByText('Другие устройства, где вы вошли, выйдут из хаба.', { exact: false })).toBeVisible()
  await sure.getByRole('button', { name: 'Удалить' }).click()
  await expect(toast(page, 'Ключ удалён, другие устройства вышли из хаба')).toHaveCount(1)
  await expect(page.getByRole('button', { name: /^MacBook Pro/ })).toHaveCount(0)
  await csp.expectClean()
})

test('the account page counts where you are signed in and opens the list', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account')
  // This browser and the two sessions of Alice's iPhone.
  const row = page.getByRole('link', { name: /Где выполнен вход/ })
  await expect(row).toContainText('3')
  await row.click()
  await expect(page).toHaveURL(/\/account\/sessions$/)
  await expect(page.getByRole('heading', { name: 'Где выполнен вход', level: 1 })).toBeVisible()
  await csp.expectClean()
})

test('device links: step-up, the one-time link with its QR code, a pending one withdrawn; the mock has no app', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/passkeys')
  // Alice has one link waiting already.
  await expect(page.getByText('Ждут подключения')).toBeVisible()
  const pending = page.getByRole('button', { name: /^Отозвать ссылку для устройства, которая истекает/ })
  await expect(pending).toHaveCount(1)

  await page.getByRole('button', { name: 'Подключить устройство' }).click()
  await expect(stepUpDialog(page).getByText('Чтобы подключить устройство, нужен Face ID или Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  const sheet = page.getByRole('dialog', { name: 'Подключить устройство' })
  await expect(sheet.getByRole('img', { name: 'QR-код для устройства' })).toBeVisible()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByText('Ссылка одноразовая: кто её откроет, тот войдёт как Алиса.')).toBeVisible()
  // The hub is not told about an app (no meta tags in the mock page): nothing about one shows.
  await expect(sheet.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(sheet.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Готово' }).click()
  await expect(sheet).toBeHidden()
  await expect(pending).toHaveCount(2)

  // Withdrawing needs no step-up.
  const withdrawn = page.waitForRequest((r) => /\/api\/me\/device-links\/inv_/.test(r.url()) && r.method() === 'DELETE')
  await pending.first().click()
  expect((await withdrawn).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Ссылка для устройства отозвана')).toHaveCount(1)
  await expect(pending).toHaveCount(1)
  await csp.expectClean()
})

test('device links: the sixth pending link is refused and explained', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/passkeys')
  const pending = page.getByRole('button', { name: /^Отозвать ссылку для устройства, которая истекает/ })
  await expect(pending).toHaveCount(1)
  for (let n = 2; n <= 5; n++) {
    await page.getByRole('button', { name: 'Подключить устройство' }).click()
    if (n === 2) await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
    const sheet = page.getByRole('dialog', { name: 'Подключить устройство' })
    await expect(sheet.getByRole('img', { name: 'QR-код для устройства' })).toBeVisible()
    await sheet.getByRole('button', { name: 'Готово' }).click()
    await expect(sheet).toBeHidden()
    await expect(pending).toHaveCount(n)
  }
  await page.getByRole('button', { name: 'Подключить устройство' }).click()
  const sheet = page.getByRole('dialog', { name: 'Подключить устройство' })
  await expect(sheet.getByText('Уже ждут пять ссылок для устройств. Сначала отзовите одну из них.')).toBeVisible()
  // The sheet's own «Закрыть» is the last of the two (the first is the round one in its header).
  await sheet.getByRole('button', { name: 'Закрыть' }).last().click()
  await expect(pending).toHaveCount(5)
  await csp.expectClean()
})

test('connections: only OAuth grants are listed; a member ends her own connection', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'Школьный дневник')
  await expect(school.getByText('Адрес для подключения')).toBeVisible()
  await expect(school.getByText(/Старый сайт ChatGPT/)).toHaveCount(0)
  await expect(school.getByRole('button', { name: /^Отозвать ключ/ })).toHaveCount(0)

  await open(page, '/connect', 'member')
  const hers = await openCard(page, 'Школьный дневник')
  await expect(hers.getByRole('button', { name: 'Отключить Claude (Боб)' })).toBeVisible()
  await csp.expectClean()
})

test('services start collapsed with their status; the header opens and closes one; #<id> opens one and scrolls to it', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'trouble')
  const school = page.getByRole('region', { name: 'Школьный дневник' })
  const toggle = cardToggle(school, 'Школьный дневник')
  // Closed: the header with the status, nothing of the body or the switch.
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(school.getByText('Нужна настройка')).toBeVisible()
  await expect(page.getByText('Адрес для подключения')).toHaveCount(0)
  await expect(page.getByRole('switch')).toHaveCount(0)

  // A tap anywhere on the header opens it; the others stay closed.
  await school.getByText('Школьный дневник: оценки, расписание и сообщения от учителей.').click()
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(school.locator('code')).toHaveText(/\/mcp\/school$/)
  await expect(school.getByRole('switch', { name: 'Включён для семьи' })).toBeChecked()
  await expect(page.getByText('Адрес для подключения')).toHaveCount(1)
  const photos = await openCard(page, 'Фотоальбом')
  await expect(photos.locator('code')).toHaveText(/\/mcp\/photos$/)
  await expect(page.getByText('Адрес для подключения')).toHaveCount(2)

  // The keyboard: Enter and Space on the focused header.
  await toggle.focus()
  await page.keyboard.press('Enter')
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(school.locator('code')).toHaveCount(0)
  await page.keyboard.press('Space')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')

  // Nothing is remembered: a new load starts closed.
  await page.reload()
  await expect(cardToggle(school, 'Школьный дневник')).toHaveAttribute('aria-expanded', 'false')

  // A deep link on a phone opens its card alone and scrolls it under the nav bar.
  await page.setViewportSize({ width: 390, height: 640 })
  await open(page, '/connect#school')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(cardToggle(photos, 'Фотоальбом')).toHaveAttribute('aria-expanded', 'false')
  await expect(school.locator('code')).toBeInViewport()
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
  const names = ['English', 'Русский', 'Українська', 'Deutsch', 'Polski', 'Español', 'Français', 'Italiano', 'Português', 'Nederlands', 'Türkçe', 'العربية', '简体中文', '繁體中文']
  await expect(page.getByRole('radio')).toHaveCount(14)
  for (const name of names) await expect(page.getByRole('radio', { name: new RegExp(name) })).toBeVisible()
  await expect(page.locator('html')).toHaveAttribute('lang', 'ru')
  await expect(page.locator('html')).toHaveAttribute('dir', 'ltr')
  // A saved value that is not a language is not used.
  await page.evaluate(() => localStorage.setItem('fh.lang', 'xx'))
  await page.reload()
  await expect(page.locator('html')).toHaveAttribute('lang', 'ru')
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
  // Switching back to Russian turns it round.
  await page.goto('/account/language')
  await page.getByRole('radio', { name: 'Русский' }).click()
  await expect(html).toHaveAttribute('dir', 'ltr')
  await csp.expectClean()
})

for (const theme of ['dark', 'light'] as const) {
  test(`module icons: a module's own icon.png on its tile, the hub tile without one (${theme})`, async ({ page }) => {
    const csp = await guardCSP(page)
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    await open(page, '/connect')
    const school = page.getByRole('region', { name: 'Школьный дневник' })
    const photos = page.getByRole('region', { name: 'Фотоальбом' })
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
    await expect(page.getByRole('heading', { name: 'Школьный дневник', level: 1 })).toBeVisible()
    await expect(await expectIcon(page, 'school')).toHaveClass(/size-16/)
    await csp.expectClean()
  })
}

test('the family log: a member sees only their own entries, the owner everything', async ({ page }) => {
  await open(page, '/account', 'member')
  await page.getByRole('link', { name: 'Мой журнал' }).click()
  await expect(page.getByRole('heading', { name: 'Мой журнал', level: 1 })).toBeVisible()
  await expect(page.getByText('Здесь только ваши записи', { exact: false })).toBeVisible()
  await expect(page.getByText('Подключён ассистент')).toBeVisible()
  // Alice's sign-in (with her address) is not Bob's to see.
  await expect(page.getByText('Вход', { exact: true })).toHaveCount(0)

  await open(page, '/account/audit')
  await expect(page.getByRole('heading', { name: 'Журнал семьи', level: 1 })).toBeVisible()
  await expect(page.getByText('Здесь только ваши записи', { exact: false })).toHaveCount(0)
  await expect(page.getByText('Вход', { exact: true }).first()).toBeVisible()
})

test('join by invite as a member', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=member-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Вас зовут в семью «Наша семья»' })).toBeVisible()
  await page.getByRole('button', { name: 'Начать' }).click()
  await expect(page.getByRole('textbox', { name: 'Ваше имя' })).toHaveValue('Бабушка')
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Бабушка!' })).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await page.getByRole('button', { name: 'Открыть сервисы' }).click()
  await expect(page.getByRole('heading', { name: 'Сервисы', level: 1 })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Школьный дневник' })).toBeVisible()
  await openAllCards(page)
  // A member gets the addresses but neither the switches nor the setup forms.
  await expect(page.getByRole('switch')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Настройка' })).toHaveCount(0)
  await csp.expectClean()
})

test('an expired invite says what to do', async ({ page }) => {
  await open(page, '/join#t=expired', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Ссылка не работает' })).toBeVisible()
  await expect(page.getByText(/Попросите того, кто вас пригласил/)).toBeVisible()
})

test('invite someone: step-up, then the link and its QR code', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account')
  await page.getByRole('button', { name: 'Пригласить в семью' }).click()
  const sheet = page.getByRole('dialog', { name: 'Пригласить' })
  await sheet.getByRole('textbox', { name: 'Как зовут?' }).fill('Дедушка')
  await sheet.getByRole('button', { name: 'Создать приглашение' }).click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы пригласить человека, нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Подтвердить' }).click()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByRole('img', { name: 'QR-код приглашения' })).toBeVisible()
  await sheet.getByRole('button', { name: 'Готово' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('button', { name: /^Дедушка/ })).toBeVisible()
  await csp.expectClean()
})

test('recovery: the owner withdraws a live link, makes a new one after a step-up and withdraws that too', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account')
  // Bob has a live link that Alice made; Alice's own row has none, and offers none.
  const bobsLink = page.getByRole('button', { name: 'Отозвать ссылку восстановления: Боб' })
  await expect(bobsLink).toBeVisible()
  await expect(page.getByRole('button', { name: /^Отозвать ссылку восстановления/ })).toHaveCount(1)
  await expect(page.getByText(/Ссылка восстановления · истекает/)).toBeVisible()

  // The person's sheet: the live link and «Восстановить доступ».
  await page.getByRole('button', { name: /^Боб/ }).click()
  const person = page.getByRole('dialog', { name: 'Боб' })
  await expect(person.getByText('Ссылка восстановления', { exact: true })).toBeVisible()
  await person.getByRole('button', { name: 'Восстановить доступ' }).click()
  const sheet = page.getByRole('dialog', { name: 'Восстановить доступ' })
  await expect(sheet.getByText('Ссылка уже есть: истекает', { exact: false })).toBeVisible()
  await expect(sheet.getByText('Боб: все старые ключи входа и сеансы удалятся на всех устройствах.')).toBeVisible()
  await sheet.getByRole('button', { name: 'Создать новую ссылку' }).click()
  await expect(stepUpDialog(page).getByText('Чтобы восстановить доступ (Боб), нужен Face ID или Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(sheet.getByRole('img', { name: 'QR-код ссылки восстановления' })).toBeVisible()
  await expect(sheet.locator('code')).toContainText('/join#t=')
  await expect(sheet.getByText('Ссылка одноразовая. Передайте её лично: кто её откроет, тот войдёт как Боб.')).toBeVisible()

  // «Отозвать ссылку» withdraws it; the sheet closes and the row has no link any more.
  await sheet.getByRole('button', { name: 'Отозвать ссылку' }).click()
  await expect(toast(page, 'Ссылка восстановления отозвана')).toHaveCount(1)
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('button', { name: /^Отозвать ссылку восстановления/ })).toHaveCount(0)

  // Without a live link the sheet offers to make one, and nothing to withdraw.
  await page.getByRole('button', { name: /^Боб/ }).click()
  await page.getByRole('dialog', { name: 'Боб' }).getByRole('button', { name: 'Восстановить доступ' }).click()
  await expect(sheet.getByRole('button', { name: 'Создать ссылку восстановления' })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Отозвать ссылку' })).toHaveCount(0)
  await csp.expectClean()
})

test('recovery: the live link on the row is withdrawn with one tap', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account')
  const revoked = page.waitForRequest((r) => /\/api\/account\/members\/per_bob\/recovery$/.test(r.url()) && r.method() === 'DELETE')
  await page.getByRole('button', { name: 'Отозвать ссылку восстановления: Боб' }).click()
  expect((await revoked).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Ссылка восстановления отозвана')).toHaveCount(1)
  await expect(page.getByRole('button', { name: /^Отозвать ссылку восстановления/ })).toHaveCount(0)
  await csp.expectClean()
})

test('recovery: a member never sees it on anyone', async ({ page }) => {
  await open(page, '/account', 'member')
  await expect(page.getByRole('heading', { name: 'Семья', level: 1 })).toBeVisible()
  await expect(page.getByRole('button', { name: /восстановить/i })).toHaveCount(0)
  await expect(page.getByText(/Ссылка восстановления/)).toHaveCount(0)
})

test('join by a device link: whose it is, no name asked, and the passkey of this device', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=device-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Подключить это устройство' })).toBeVisible()
  await expect(page.getByText('Вы войдёте как Алиса в семью «Наша семья».')).toBeVisible()
  await expect(page.getByText(/Остальные ключи и устройства не изменятся/)).toBeVisible()
  await expect(page.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await page.getByRole('button', { name: 'Начать' }).click()
  // No name step: the passkey comes next.
  await expect(page.getByRole('textbox')).toHaveCount(0)
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Алиса!' })).toBeVisible()
  await expect(page.getByText('Это устройство подключено к «Наша семья».')).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)
  await csp.expectClean()
})

test('join by a recovery link: who made it, the consequences, and the notice once the person is back', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Восстановление доступа' })).toBeVisible()
  await expect(page.getByText('Ссылку выдал(а) Алиса')).toBeVisible()
  await expect(page.getByText('Боб: все старые ключи входа и сеансы удалятся на всех устройствах.')).toBeVisible()
  await expect(page.getByText('Если вы не Боб, закройте страницу: ссылка не для вас.')).toBeVisible()
  await page.getByRole('button', { name: 'Дальше' }).click()
  await expect(page.getByRole('textbox')).toHaveCount(0)
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Боб!' })).toBeVisible()
  await expect(page.getByText('Доступ к «Наша семья» восстановлен. Старые ключи входа больше не работают.')).toBeVisible()
  expect(await auth.credentials()).toHaveLength(1)

  // In the hub the shell tells Bob who restored his access, once.
  await page.getByRole('button', { name: 'Открыть сервисы' }).click()
  const notice = page.getByRole('dialog', { name: 'Доступ восстановлен' })
  await expect(notice.getByText('Алиса восстановил(а) ваш доступ', { exact: false })).toBeVisible()
  // A recovery keeps Bob's AI connections, so the notice lists them (the ones he has: Claude on the school diary).
  const connections = notice.getByRole('region', { name: 'Ваши подключения ассистентов' })
  await expect(connections.getByText('Claude', { exact: true })).toBeVisible()
  await expect(connections.getByText(/Школьный дневник/)).toBeVisible()
  await expect(connections.getByRole('listitem')).toHaveCount(1)
  const acknowledged = page.waitForRequest((r) => r.url().endsWith('/api/me/recovery-notice') && r.method() === 'DELETE')
  await notice.getByRole('button', { name: 'Понятно' }).click()
  await acknowledged
  await expect(notice).toBeHidden()
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Сервисы', level: 1 })).toBeVisible()
  await expect(page.getByRole('dialog', { name: 'Доступ восстановлен' })).toHaveCount(0)
  await csp.expectClean()
})

test('the recovery notice: «Отключить все» ends the person’s connections that the recovery kept', async ({ page }) => {
  const csp = await guardCSP(page)
  await useRealWebAuthn(page)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await page.getByRole('button', { name: 'Открыть сервисы' }).click()
  const notice = page.getByRole('dialog', { name: 'Доступ восстановлен' })
  const connections = notice.getByRole('region', { name: 'Ваши подключения ассистентов' })
  await expect(connections.getByRole('listitem')).toHaveCount(1)
  const ended = page.waitForRequest((r) => /\/api\/account\/connections\/grt_bob_school$/.test(r.url()) && r.method() === 'DELETE')
  await connections.getByRole('button', { name: 'Отключить все' }).click()
  const sure = page.getByRole('alertdialog', { name: 'Отключить всех ваших ассистентов?' })
  await expect(sure.getByText('Они сразу потеряют доступ.')).toBeVisible()
  await sure.getByRole('button', { name: 'Отключить все' }).click()
  // Registering counts as a fresh passkey, so no step-up is asked.
  expect((await ended).headers()['x-family-hub']).toBe('1')
  await expect(toast(page, 'Все подключения отключены')).toHaveCount(1)
  await expect(connections).toHaveCount(0)
  await notice.getByRole('button', { name: 'Понятно' }).click()
  await expect(notice).toBeHidden()
  await csp.expectClean()
})

test('a recovery link made for you shows as a read-only banner on the account and passkeys pages', async ({ page }) => {
  const csp = await guardCSP(page)
  // Bob has a live recovery link that Alice made for him; he can still sign in.
  await open(page, '/account', 'member')
  const banner = page.getByRole('note')
  await expect(banner).toContainText('Алиса создал(а) ссылку для восстановления вашего доступа')
  await expect(banner).toContainText('Если вы не просили, скажите Алиса.')
  // Read only: nothing in it to tap, and no way to withdraw the link.
  await expect(banner.getByRole('button')).toHaveCount(0)
  await expect(page.getByRole('button', { name: /Отозвать ссылку восстановления/ })).toHaveCount(0)
  await open(page, '/account/passkeys', 'member')
  await expect(page.getByRole('note')).toContainText('Алиса создал(а) ссылку для восстановления вашего доступа')

  // Alice made it, so she has no banner.
  await open(page, '/account/passkeys')
  await expect(page.getByRole('heading', { name: 'Ключи входа', level: 1 })).toBeVisible()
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
  await expect(page.getByRole('heading', { name: 'Ссылка не работает' })).toBeVisible()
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
const onIPhone = (browser: Browser) => browser.newContext({ userAgent: IPHONE_UA, locale: 'ru-RU', timezoneId: 'Europe/Warsaw', baseURL: 'http://localhost:4175' })


test('app links: the join page offers the app only on its done screen, on an iPhone, and the first screen has no app buttons', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  const csp = await guardCSP(page)
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)
  await useRealWebAuthn(page)
  await open(page, '/join#t=member-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Вас зовут в семью «Наша семья»' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await expect(page.getByText(/вставьте её только в приложение/)).toHaveCount(0)
  await page.getByRole('button', { name: 'Начать' }).click()
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Бабушка!' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveAttribute('href', APP_STORE)
  // «Открыть в приложении» only opens <scheme>://open?hub=…&kind=connect: the hub's address, no token, nothing copied.
  await page.getByRole('button', { name: 'Открыть в приложении' }).click()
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
  await page.getByRole('button', { name: 'Начать' }).click()
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Бабушка!' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)

  // A fresh browser context for the passkeys page: once the mock API's service worker controls a page, its later loads
  // no longer pass through page.route, so the meta tags could not be added.
  const fresh = await browser.newContext({ locale: 'ru-RU', timezoneId: 'Europe/Warsaw', baseURL: 'http://localhost:4175', viewport: { width: 1280, height: 860 } })
  const passkeys = await fresh.newPage()
  await useRealWebAuthn(passkeys)
  await hubKnowsTheApp(passkeys, ALL_APP_TAGS)
  await open(passkeys, '/account/passkeys')
  await passkeys.getByRole('button', { name: 'Подключить приложение' }).click()
  const sheet = passkeys.getByRole('dialog', { name: 'Подключить приложение' })
  await expect(sheet.getByRole('img', { name: 'QR-код, который открывает приложение' })).toBeVisible()
  await sheet.getByRole('button', { name: 'Готово' }).click()
  await fresh.close()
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
  await page.getByRole('button', { name: 'Подключить устройство' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  const sheet = page.getByRole('dialog', { name: 'Подключить устройство' })
  await expect(sheet.getByRole('img', { name: 'QR-код для устройства' })).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(sheet.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Готово' }).click()

  await page.getByRole('button', { name: 'Подключить приложение' }).click()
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
  await page.getByRole('button', { name: /^Боб/ }).click()
  await page.getByRole('dialog', { name: 'Боб' }).getByRole('button', { name: 'Восстановить доступ' }).click()
  const recovery = page.getByRole('dialog', { name: 'Восстановить доступ' })
  await recovery.getByRole('button', { name: 'Создать новую ссылку' }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(recovery.getByRole('img', { name: 'QR-код ссылки восстановления' })).toBeVisible()
  await expect(recovery.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(recovery.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await context.close()
})

test('app links: the join page of a recovery link has no app buttons, even on an iPhone', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  await open(page, '/join#t=recovery-ok', 'signed-out')
  await expect(page.getByRole('heading', { name: 'Восстановление доступа' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await context.close()
})

test('app links: a TestFlight-only app passes the scheme alone, and a scheme that is no custom one is ignored', async ({ browser }) => {
  const context = await onIPhone(browser)
  const page = await context.newPage()
  await useRealWebAuthn(page)
  await hubKnowsTheApp(page, '<meta name="fh-app-scheme" content="familyhub" />')
  await open(page, '/join#t=member-ok', 'signed-out')
  await page.getByRole('button', { name: 'Начать' }).click()
  await page.getByRole('button', { name: 'Дальше' }).click()
  await page.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(page.getByRole('heading', { name: 'Готово, Бабушка!' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Открыть в приложении' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)

  const other = await context.newPage()
  await useRealWebAuthn(other)
  await hubKnowsTheApp(other, '<meta name="fh-app-scheme" content="https" />')
  await open(other, '/join#t=member-ok', 'signed-out')
  await other.getByRole('button', { name: 'Начать' }).click()
  await other.getByRole('button', { name: 'Дальше' }).click()
  await other.getByRole('button', { name: 'Создать ключ' }).click()
  await expect(other.getByRole('heading', { name: 'Готово, Бабушка!' })).toBeVisible()
  await expect(other.getByRole('button', { name: 'Открыть в приложении' })).toHaveCount(0)
  await expect(other.getByRole('link', { name: 'Скачать в App Store' })).toHaveCount(0)
  await context.close()
})

test('the owner sets a service up: a refused password, then a good one', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'trouble')
  const school = page.getByRole('region', { name: 'Школьный дневник' })
  await expect(school.getByText('Нужна настройка')).toBeVisible()
  await cardToggle(school, 'Школьный дневник').click()
  await school.getByRole('button', { name: /Настройка/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Настройка: Школьный дневник' })
  await expect(sheet.getByText('Сервис не смог войти с этими данными. Проверьте логин и пароль.')).toBeVisible()
  await sheet.getByRole('textbox', { name: 'Логин дневника' }).fill('alice.k')
  await sheet.getByLabel('Пароль дневника').fill('wrong')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  // A setup write needs a fresh passkey; the window it opens covers the second try.
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы поменять настройки «Школьный дневник», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Подтвердить' }).click()
  // The module refused it: the password field is emptied for a new try, the login is kept as saved.
  await expect(sheet.getByLabel('Пароль дневника')).toHaveValue('')
  await expect(sheet.getByRole('textbox', { name: 'Логин дневника' })).toHaveAttribute('placeholder', 'Сохранено — пусто значит не менять')
  await expect(sheet.getByText('Сервис не смог войти с этими данными. Проверьте логин и пароль.')).toBeVisible()
  await sheet.getByLabel('Пароль дневника').fill('right-one')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  await expect(sheet).toBeHidden()
  await expect(school.getByText('Работает')).toBeVisible()
  await csp.expectClean()
})

test('a personal setup: everyone signs in to their own in steps, the password sealed in the browser', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal')
  const notes = page.getByRole('region', { name: 'Блокнот' })
  // The family's flag means nothing here: the owner sees her own setup, which she has not done yet.
  await expect(notes.getByText('Нужна настройка')).toBeVisible()
  await cardToggle(notes, 'Блокнот').click()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toContainText('Нужно настроить')
  await notes.getByRole('button', { name: /Мой Блокнот/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Настройка: Блокнот' })
  await expect(sheet.getByText('Шаг 1 из 2')).toBeVisible()
  await expect(sheet.getByText('Блокнот пришлёт на эту почту код для входа.')).toBeVisible()
  await expect(sheet.getByLabel('Код из письма')).toHaveCount(0)
  await sheet.getByRole('textbox', { name: 'Почта' }).fill('alice@example.org')
  await sheet.getByRole('button', { name: 'Дальше' }).click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы поменять настройки «Блокнот», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Подтвердить' }).click()

  await expect(sheet.getByText('Шаг 2 из 2')).toBeVisible()
  await expect(sheet.getByLabel('Почта')).toHaveCount(0)
  // A mistyped address: «Начать заново» clears the sign-in at once and goes back to the first step.
  await sheet.getByRole('button', { name: 'Начать заново' }).click()
  await expect(sheet.getByText('Шаг 1 из 2')).toBeVisible()
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  await expect(sheet.getByRole('textbox', { name: 'Почта' })).not.toHaveAttribute('placeholder')
  await expect(sheet.getByRole('button', { name: 'Начать заново' })).toHaveCount(0)
  await sheet.getByRole('textbox', { name: 'Почта' }).fill('alice@example.org')
  await sheet.getByRole('button', { name: 'Дальше' }).click()
  await expect(sheet.getByText('Шаг 2 из 2')).toBeVisible()
  const password = sheet.getByLabel('Пароль (если включён)')
  await expect(password).toHaveAttribute('type', 'password')
  await expect(password).toHaveAttribute('autocomplete', 'off')
  await expect(password).toHaveAttribute('data-1p-ignore', 'true')
  await expect(password).toHaveAttribute('data-lpignore', 'true')
  await expect(password).toHaveAttribute('data-bwignore', 'true')
  await sheet.getByRole('textbox', { name: 'Код из письма' }).fill('123456')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  // The module's own words for its error code, from its manifest.
  await expect(sheet.getByText('В Блокноте включён пароль: введите его вместе с кодом.')).toBeVisible()
  // The step's caption, note, error and the sealed field's hint pass axe too.
  const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  expect(axe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([])

  // The module replaces its key while the password is typed: the value sealed to the old one is refused, the new key
  // is fetched, and the password is asked again.
  await page.evaluate(() => (window as unknown as { __fhMock: { rotateKey: () => void } }).__fhMock.rotateKey())
  await password.fill('correct horse')
  const [put] = await Promise.all([
    page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/api/account/modules/notes/setup')),
    sheet.getByRole('button', { name: 'Сохранить' }).click(),
  ])
  const sent = put.postData() ?? ''
  expect(sent).not.toContain('correct horse')
  expect((JSON.parse(sent) as { values: Record<string, string> }).values).toEqual({ password: expect.stringMatching(/^sealed\.v1\.[A-Za-z0-9_-]{1,64}\.[A-Za-z0-9_-]{512}$/) })
  await expect(sheet.getByText('Ключ шифрования сменился, пока вы вводили данные. Введите ещё раз: «Пароль (если включён)».')).toBeVisible()
  await expect(password).toHaveValue('')

  await password.fill('wrong')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  await expect(sheet.getByText('Сервис не принял эти данные. Проверьте их и сохраните ещё раз.')).toBeVisible()
  await expect(password).toHaveValue('')
  await password.fill('correct horse')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  await expect(sheet).toBeHidden()
  await expect(notes.getByText('Работает')).toBeVisible()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toContainText('Готово')

  // Done: no form any more, only «Выйти», which forgets her; the step-up window of a moment ago still covers it.
  await notes.getByRole('button', { name: /Мой Блокнот/ }).click()
  await expect(sheet.getByText('Вы вошли. Чтобы что-то поменять, выйдите и настройте заново.')).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await sheet.getByRole('button', { name: 'Выйти' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Выйти из «Блокнот»?' })
  await expect(ask.getByText('Сервис забудет вас: выйдет из вашей учётной записи и сотрёт ваши данные. Настроить заново можно в любой момент.')).toBeVisible()
  await ask.getByRole('button', { name: 'Выйти' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: 'Вы вышли из «Блокнот»' })).toBeAttached()
  await expect(notes.getByText('Нужна настройка')).toBeVisible()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toContainText('Нужно настроить')
  // The family's setup of another service is the owner's, as before.
  await expect((await openCard(page, 'Школьный дневник')).getByRole('button', { name: /^Настройка/ })).toBeVisible()
  await csp.expectClean()
})

test('a personal setup: a member has a row of their own and nothing of the family’s', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-member')
  const notes = page.getByRole('region', { name: 'Блокнот' })
  await openAllCards(page)
  await expect(notes.getByText('Работает')).toBeVisible()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toContainText('Готово')
  await expect(page.getByRole('button', { name: /^Настройка/ })).toHaveCount(0)
  await expect(page.getByRole('switch')).toHaveCount(0)
  await notes.getByRole('button', { name: /Мой Блокнот/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Настройка: Блокнот' })
  await expect(sheet.getByText('Вы вошли. Чтобы что-то поменять, выйдите и настройте заново.')).toBeVisible()
  await expect(sheet.getByRole('button', { name: 'Выйти' })).toBeVisible()
  await expect(sheet.getByRole('textbox')).toHaveCount(0)
  await csp.expectClean()
})

// A personal service switched off for the family, or hidden from it, while people are still signed in to it: they may
// only sign out («Выйти»), and nobody signs in until it is on again. The «Выйти» texts are the setup sheet's, with
// one of their own: signing in again waits for the switch.
const LEAVE_TEXT = 'Сервис забудет вас: выйдет из вашей учётной записи и сотрёт ваши данные. Пока он выключен, войти снова не получится.'

/** signOut confirms «Выйти» on the card and the step-up after it, and waits for the toast. */
async function signOut(page: Page, card: Locator) {
  await card.getByRole('button', { name: 'Выйти' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Выйти из «Блокнот»?' })
  await expect(ask.getByText(LEAVE_TEXT)).toBeVisible()
  await ask.getByRole('button', { name: 'Выйти' }).click()
  await expect(stepUpDialog(page).getByText('Чтобы выйти из «Блокнот», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(toast(page, 'Вы вышли из «Блокнот»')).toBeAttached()
}

test('a personal service switched off: a member still signed in gets a bare card, signs out and it is gone', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-off')
  const notes = page.getByRole('region', { name: 'Блокнот' })
  await expect(notes.getByText('Сервис выключен')).toBeVisible()
  await cardToggle(notes, 'Блокнот').click()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toHaveCount(0)
  await expect(notes.getByRole('switch')).toHaveCount(0)
  await expect(notes.getByText('Адрес для подключения')).toHaveCount(0)
  await signOut(page, notes)
  await expect(notes).toHaveCount(0)
  // Out for good: a member who is not signed in sees nothing of a service that is off.
  await page.reload()
  await expect(page.getByRole('region', { name: 'Школьный дневник' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Блокнот' })).toHaveCount(0)
  await csp.expectClean()
})

test('a personal service switched off: the owner signed in to it gets «Выйти» under the switch, and no way to sign in', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-off-owner')
  const notes = page.getByRole('region', { name: 'Блокнот' })
  await expect(notes.getByText('Выключен', { exact: true })).toBeVisible()
  await cardToggle(notes, 'Блокнот').click()
  await expect(notes.getByRole('switch', { name: 'Включён для семьи' })).not.toBeChecked()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toHaveCount(0)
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
  await expect(notes.getByRole('button', { name: 'Выйти' })).toHaveCount(0)
  // Switched on again, it is hers to set up anew (the step-up of a moment ago still covers the switch).
  await notes.getByRole('switch', { name: 'Включён для семьи' }).click()
  await expect(notes.getByRole('button', { name: /Мой Блокнот/ })).toContainText('Нужно настроить')
  await csp.expectClean()
})

test('a personal service hidden from the family: a bare card for the owner too, «Выйти» and it is gone', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect', 'personal-hidden')
  const notes = page.getByRole('region', { name: 'Блокнот' })
  await expect(notes.getByText('Сервис больше недоступен')).toBeVisible()
  await cardToggle(notes, 'Блокнот').click()
  await expect(notes.getByRole('switch')).toHaveCount(0)
  await expect(notes.getByText('Выключен', { exact: true })).toHaveCount(0)
  await expect(notes.getByText('Адрес для подключения')).toHaveCount(0)
  await signOut(page, notes)
  await expect(notes).toHaveCount(0)
  await page.reload()
  await expect(page.getByRole('region', { name: 'Школьный дневник' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Блокнот' })).toHaveCount(0)
  await csp.expectClean()
})

test('the owner resets a family setup: a confirmation, step-up, and the service needs setting up again', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'Школьный дневник')
  await school.getByRole('button', { name: /^Настройка/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Настройка: Школьный дневник' })
  // A setup without steps keeps its form, with «Сбросить настройку» under it.
  await expect(sheet.getByRole('textbox', { name: 'Логин дневника' })).toHaveAttribute('placeholder', 'Сохранено — пусто значит не менять')
  await sheet.getByRole('button', { name: 'Сбросить настройку' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Сбросить настройку «Школьный дневник»?' })
  await expect(ask.getByText('Сервис забудет эти настройки и перестанет работать для семьи, пока его не настроят снова.')).toBeVisible()
  await ask.getByRole('button', { name: 'Сбросить настройку' }).click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы сбросить настройку «Школьный дневник», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Подтвердить' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: 'Настройка «Школьный дневник» сброшена' })).toBeAttached()
  await expect(school.getByText('Нужна настройка')).toBeVisible()
  await csp.expectClean()
})

test('the owner switches a service off: step-up first, and a cancel puts the switch back', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/connect')
  const school = await openCard(page, 'Школьный дневник')
  const toggle = school.getByRole('switch', { name: 'Включён для семьи' })
  await expect(toggle).toBeChecked()
  await toggle.click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы выключить «Школьный дневник», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Отмена' }).click()
  await expect(stepUp).toBeHidden()
  await expect(toggle).toBeChecked()
  await toggle.click()
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/account/modules/school/disable') && r.ok()),
    stepUp.getByRole('button', { name: 'Подтвердить' }).click(),
  ])
  await expect(toggle).not.toBeChecked()
  await page.reload()
  await expect((await openCard(page, 'Школьный дневник')).getByRole('switch', { name: 'Включён для семьи' })).not.toBeChecked()
  await csp.expectClean()
})

test('«Удалить всё»: typed confirmation, a module that fails, then a retry', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/delete', 'delete-fails')
  const remove = page.getByRole('button', { name: 'Удалить всё' })
  await expect(remove).toBeDisabled()
  await page.getByRole('textbox', { name: 'Введите название семьи: Наша семья' }).fill('Наша семья')
  await remove.click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByText('Сервис «Школьный дневник» не ответил. Семья пока не удалена — попробуйте ещё раз.')).toBeVisible()
  await page.getByRole('button', { name: 'Повторить' }).click()
  await expect(page.getByRole('heading', { name: 'Всё удалено' })).toBeVisible()
  await csp.expectClean()
})

test('«Удалить всё»: a module that is not installed blocks the owner, and the admin wipes its kept data', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/account/delete', 'delete-kept')
  await page.getByRole('textbox', { name: 'Введите название семьи: Наша семья' }).fill('Наша семья')
  await page.getByRole('button', { name: 'Удалить всё' }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByText(/Сервис «weather» сейчас не установлен/)).toBeVisible()

  // The superadmin (the same person here) wipes the kept data: typed id, the job.
  await page.goto('/admin')
  await page.getByRole('button', { name: /weather/ }).click()
  const sheet = page.getByRole('dialog', { name: /Стереть данные/ })
  const wipe = sheet.getByRole('button', { name: 'Стереть данные' })
  await expect(wipe).toBeDisabled()
  await sheet.getByRole('textbox').fill('weather')
  await wipe.click() // the step-up of the delete a moment ago is still valid
  // The last kept module is gone, so the section and its sheet leave with the toast.
  await expect(page.getByText('Данные «weather» стёрты').first()).toBeVisible({ timeout: 15_000 })
  await expect(page.getByText('Не установлены, данные сохранены')).toHaveCount(0)
  await csp.expectClean()
})

test('admin: stop a module, change who can use it', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/admin/modules/school')
  await expect(page.getByRole('heading', { name: 'Школьный дневник', level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Остановить' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Остановить' }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  const job = page.getByRole('dialog', { name: 'Остановка «Школьный дневник»' })
  await expect(job.getByText('«Школьный дневник» остановлен')).toBeVisible({ timeout: 15_000 })
  await job.getByRole('button', { name: 'Готово' }).click()
  await expect(page.getByRole('button', { name: 'Запустить' })).toBeVisible()

  await page.getByRole('button', { name: /Кому доступен/ }).click()
  const vis = page.getByRole('dialog', { name: 'Кому доступен' })
  await vis.getByRole('switch', { name: 'Всем семьям' }).click()
  await vis.getByRole('checkbox', { name: 'Ковальские' }).click()
  await vis.getByRole('button', { name: 'Сохранить' }).click()
  await expect(vis).toBeHidden()
  await expect(page.getByText('1 семье')).toBeVisible()
  await csp.expectClean()
})

test('admin: a module updates by its release tags, and the version that runs offers no update', async ({ page }) => {
  const csp = await guardCSP(page)
  const auth = await useRealWebAuthn(page)
  await auth.addPasskey()
  await open(page, '/admin/modules/school')
  const update = page.getByRole('link', { name: 'Обновить: v1.4.0 → v1.5.0' })
  await expect(update).toBeVisible()
  await expect(page.getByRole('link', { name: 'Что нового' })).toHaveAttribute('href', 'https://github.com/example/school-module/releases/tag/v1.5.0')

  // The update plans the latest release at once: from which tag to which, and the commits.
  await update.click()
  await expect(page.getByText('v1.4.0 → v1.5.0')).toBeVisible()
  await expect(page.getByText(/^[0-9a-f]{7} → [0-9a-f]{7}$/)).toBeVisible()
  await page.getByRole('button', { name: 'Обновить «Школьный дневник»' }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByText('«Школьный дневник» обновлён')).toBeVisible({ timeout: 20_000 })
  await page.getByRole('button', { name: 'Открыть модуль' }).click()
  await expect(page.getByText('Установлена последняя версия v1.5.0')).toBeVisible()
  await expect(page.getByRole('link', { name: /^Обновить/ })).toHaveCount(0)
  await page.getByRole('button', { name: 'Проверить снова' }).click()
  await expect(page.getByText('Установлена последняя версия v1.5.0')).toBeVisible()

  // The update page of the version that runs has nothing to install.
  await page.goto('/admin/deploy?module=school')
  await expect(page.getByText('Уже стоит последняя версия')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Обновить «Школьный дневник»' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Изменить источник' })).toBeVisible()
  await csp.expectClean()
})

test('admin: without release tags the update names commits; when the deployer cannot tell, the plain «Обновить»', async ({ page }) => {
  await open(page, '/admin/modules/hello')
  await expect(page.getByRole('link', { name: /^Обновить: [0-9a-f]{7} → [0-9a-f]{7}$/ })).toBeVisible()
  await open(page, '/admin/modules/photos')
  await expect(page.getByText('Установлена последняя версия v0.9.2')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Проверить снова' })).toBeVisible()
  await open(page, '/admin/modules/school', 'trouble')
  await expect(page.getByRole('link', { name: 'Обновить', exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Обновить', exact: true }).click()
  await expect(page.getByRole('textbox', { name: 'Ветка, тег или коммит' })).toHaveValue('main')
})

test('admin: a repo outside the allowlist is refused with the command to allow it', async ({ page }) => {
  await open(page, '/admin/deploy')
  await page.getByRole('textbox', { name: 'Репозиторий' }).fill('https://github.com/someone/else')
  await page.getByRole('button', { name: 'Проверить' }).click()
  await expect(page.getByRole('heading', { name: 'Репозиторий не разрешён' })).toBeVisible()
  await expect(page.getByText('docker compose exec deployer deployer allow add github.com/someone/else@main')).toBeVisible()
})

test('admin: alerts show where the modules are, and the Telegram settings never show the token', async ({ page }) => {
  await open(page, '/admin', 'trouble')
  await expect(page.getByText('Не работает у 1 семьи')).toBeVisible()
  await page.getByRole('link', { name: /Оповещения/ }).click()
  await expect(page.getByText('acc_kowalscy')).toBeVisible()
  await page.getByRole('button', { name: /^Telegram/ }).click()
  const sheet = page.getByRole('dialog', { name: 'Telegram' })
  await expect(sheet.getByRole('textbox', { name: 'Токен бота' })).toHaveValue('')
  await sheet.getByRole('textbox', { name: 'ID чата' }).fill('-100777')
  await sheet.getByRole('button', { name: 'Сохранить' }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Настройки Telegram сохранены' })).toBeAttached()
  await expect(page.getByText('-100777')).toBeVisible()
  await page.getByRole('button', { name: 'Отправить тестовое сообщение' }).click()
  await expect(page.getByRole('status').filter({ hasText: 'Сообщение отправлено' })).toBeAttached()
})

test('admin: nothing is watched until the superadmin picks a module, with step-up, and the pick stays', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/admin/alerts')
  const watched = page.getByRole('region', { name: 'Какие модули проверять' })
  const school = watched.getByRole('switch', { name: 'Школьный дневник' })
  await expect(school).not.toBeChecked()
  await expect(watched.getByRole('switch', { name: 'Фотоальбом' })).not.toBeChecked()
  await school.click()
  const stepUp = page.getByRole('dialog', { name: 'Подтвердите, что это вы' })
  await expect(stepUp.getByText('Чтобы включить оповещения о «Школьный дневник», нужен Face ID или Touch ID.')).toBeVisible()
  await stepUp.getByRole('button', { name: 'Отмена' }).click()
  await expect(stepUp).toBeHidden()
  await expect(school).not.toBeChecked()
  await school.click()
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/admin/alerts/telegram') && r.request().method() === 'PUT' && r.ok()),
    stepUp.getByRole('button', { name: 'Подтвердить' }).click(),
  ])
  await expect(school).toBeChecked()
  await page.reload()
  await expect(page.getByRole('region', { name: 'Какие модули проверять' }).getByRole('switch', { name: 'Школьный дневник' })).toBeChecked()
  await expect(page.getByRole('region', { name: 'Какие модули проверять' }).getByRole('switch', { name: 'Фотоальбом' })).not.toBeChecked()
  await csp.expectClean()
})

test('a member never sees the admin', async ({ page }) => {
  await open(page, '/admin', 'member')
  await expect(page.getByRole('heading', { name: 'Нет доступа' })).toBeVisible()
  await expect(page.getByRole('navigation', { name: 'Разделы' }).getByRole('link', { name: 'Управление' })).toHaveCount(0)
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
      ['/login', 'signed-out', 'Войти'],
      ['/setup#t=setup-ok', 'not-set-up', 'Добро пожаловать в Family Hub'],
      ['/consent?txn=txn_school', 'default', 'Разрешить'],
      ['/consent?txn=txn_phish', 'default', 'Запрос открыт не из ChatGPT'],
      ['/connect#school', 'default', 'Адрес для подключения'],
      ['/account', 'default', 'Люди'],
      ['/account/passkeys', 'default', 'MacBook Pro'],
      ['/account/sessions', 'default', 'Это устройство'],
      ['/join#t=device-ok', 'signed-out', 'Подключить это устройство'],
      ['/account/audit', 'member', 'Здесь только ваши записи'],
      ['/admin', 'default', 'Семьи'],
      ['/admin/modules/school', 'default', 'Источник'],
      ['/admin/modules/photos', 'default', 'Установлена последняя версия v0.9.2'],
      ['/admin/deploy?module=school', 'default', 'v1.4.0 → v1.5.0'],
      ['/connect', 'trouble', 'Нужна настройка'],
      ['/connect#notes', 'personal', 'Мой Блокнот'],
      ['/connect#notes', 'personal-off-owner', 'Выйти'],
      ['/connect', 'personal-hidden', 'Сервис больше недоступен'],
      ['/connect', 'personal-off', 'Сервис выключен'],
      ['/admin/alerts', 'trouble', 'acc_kowalscy'],
      ['/admin/modules/school', 'trouble', 'Не работает у семей'],
      ['/join#t=recovery-ok', 'signed-out', 'Восстановление доступа'],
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
  await expect(page.getByRole('heading', { name: 'Подключить Family Hub AI к вашему аккаунту?' })).toBeVisible()
  await expect(page.getByText('Продолжайте, только если минуту назад сами нажали вход в приложении Family Hub AI', { exact: false })).toBeVisible()
  // The challenge and the state are out of the address bar.
  expect(page.url()).not.toContain(PKCE_CHALLENGE)

  await page.getByRole('button', { name: 'Подключить', exact: true }).click()
  await stepUpDialog(page).getByRole('button', { name: 'Подтвердить' }).click()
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

test('app connect: «Отмена» sends error=cancelled with the state, and a hub without an app says so', async ({ page }) => {
  await hubKnowsTheApp(page, ALL_APP_TAGS)
  const navigations = await appNavigations(page)
  await open(page, `/connect-app#c=${PKCE_CHALLENGE}&s=${PKCE_STATE}`)
  await page.getByRole('button', { name: 'Отмена' }).click()
  await expect.poll(() => navigations.find((u) => u.startsWith('familyhub://'))).toBe(`familyhub://connect?error=cancelled&state=${PKCE_STATE}&iss=${encodeURIComponent(new URL(page.url()).origin)}`)

  const bare = await page.context().newPage()
  await open(bare, `/connect-app#c=${PKCE_CHALLENGE}&s=${PKCE_STATE}`)
  await expect(bare.getByRole('heading', { name: 'На этом хабе не настроено приложение' })).toBeVisible()
})
