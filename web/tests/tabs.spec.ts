import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open } from './helpers'

// Module tabs and «Уведомления и звонки» against the mock API (scenarios `tabs` and `tabs-member`: a module "chores"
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
}

/** The sidebar of a desktop window (the tests run at 1280 px). */
const nav = (page: Page) => page.getByRole('navigation', { name: /^(Разделы|Sections|Bereiche|Sekcje)$/ })

test('the tab of a module comes first in the sidebar, "/" lands on it, and the document is drawn in the hub’s look', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/', 'tabs')
  await expect(page).toHaveURL(/\/tab\/chores$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Дела на неделю' })).toBeVisible()
  const links = await nav(page).getByRole('link').allInnerTexts()
  expect(links.map((l) => l.trim())).toEqual(['Дела', 'Сервисы', 'Семья', 'Управление'])
  await expect(nav(page).getByRole('link', { name: 'Дела' })).toHaveAttribute('aria-current', 'page')

  const today = page.getByRole('region', { name: 'Сегодня' })
  await expect(today.getByText('Посуда')).toBeVisible()
  await expect(today.getByText('Алиса · до 19:00')).toBeVisible()
  await expect(today.getByText('через 2 ч')).toBeVisible()
  await expect(today.getByText('🍽️')).toBeVisible()
  await expect(today.getByText('Скоро')).toBeVisible()
  await expect(today.getByText('Просрочено')).toBeVisible()
  await expect(page.getByText('Список обновляется раз в минуту.')).toBeVisible()
  await csp.expectClean()
})

test('a member sees the tab of a service that is on for the family', async ({ page }) => {
  await open(page, '/', 'tabs-member')
  await expect(page).toHaveURL(/\/tab\/chores$/)
  await expect(nav(page).getByRole('link', { name: 'Дела' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Управление' })).toHaveCount(0)
})

test('without a module that has a tab, "/" still lands on «Сервисы»', async ({ page }) => {
  await open(page, '/')
  await expect(page).toHaveURL(/\/connect$/)
  await expect(nav(page).getByRole('link', { name: 'Дела' })).toHaveCount(0)
})

test('every string of a module is plain text: markup is shown as it is and nothing is parsed', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/chores', 'tabs')
  const ideas = page.getByRole('region', { name: 'Идеи' })
  await expect(ideas.getByText('<b>Bold?</b> & <script>alert(1)</script>')).toBeVisible()
  await expect(ideas.getByText('<img src=x onerror=alert(1)> is only text here')).toBeVisible()
  await expect(page.locator('main img, main script, main b')).toHaveCount(0)
  await csp.expectClean()
})

test('an action without a question runs at once: the new document and the toast', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Сегодня' })
  await today.getByRole('button', { name: 'Действия: Посуда' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Готово' }).click()
  await expect(page.getByText('Отмечено').first()).toBeVisible()
  await expect(today.getByText('Готово').first()).toBeVisible()
  // Done: its actions are gone with it.
  await expect(today.getByRole('button', { name: 'Действия: Посуда' })).toHaveCount(0)
})

test('an action without a document in the answer loads the tab again', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Сегодня' })
  await today.getByRole('button', { name: 'Действия: Посуда' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'На завтра' }).click()
  await expect(page.getByText('Перенесено на завтра').first()).toBeVisible()
  await expect(today.getByText('завтра', { exact: true })).toBeVisible()
  await expect(today.getByText('через 2 ч')).toHaveCount(0)
})

test('an action with a question asks it first, in a destructive sheet; cancel keeps the row, confirm removes it', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Сегодня' })
  await today.getByRole('button', { name: 'Действия: Посуда' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Удалить' }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('Удалить «Посуда» из списка?')).toBeVisible()
  await ask.getByRole('button', { name: 'Отмена' }).click()
  await expect(ask).toHaveCount(0)
  await expect(today.getByText('Посуда')).toBeVisible()

  await today.getByRole('button', { name: 'Действия: Посуда' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Удалить' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Удалить' }).click()
  await expect(page.getByText('Удалено').first()).toBeVisible()
  await expect(today.getByText('Посуда')).toHaveCount(0)
  await expect(today.getByText('Вынести мусор')).toBeVisible()
})

test('a refused action shows the module’s own sentence and keeps the document', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  const today = page.getByRole('region', { name: 'Сегодня' })
  await today.getByRole('button', { name: 'Действия: Вынести мусор' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Передать' }).click()
  await expect(page.getByText('Передать можно только в понедельник.').first()).toBeVisible()
  await expect(today.getByText('Просрочено')).toBeVisible()
})

test('a link shows its host first and opens in a new tab only after the person confirms', async ({ page, context }) => {
  await context.route('https://example.com/**', (r) => r.fulfill({ status: 200, contentType: 'text/html', body: '<!doctype html><title>Recipe</title><p>Pancakes</p>' }))
  await open(page, '/tab/chores', 'tabs')
  const popups: string[] = []
  context.on('page', (p) => popups.push(p.url()))
  await page.getByRole('button', { name: /Блины на завтрак/ }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('example.com откроется в новой вкладке.')).toBeVisible()
  expect(popups).toEqual([])
  await ask.getByRole('button', { name: 'Отмена' }).click()
  await expect(ask).toHaveCount(0)
  expect(popups).toEqual([])

  await page.getByRole('button', { name: /Блины на завтрак/ }).click()
  const [popup] = await Promise.all([context.waitForEvent('page'), page.getByRole('alertdialog').getByRole('button', { name: 'Открыть' }).click()])
  await popup.waitForLoadState()
  expect(popup.url()).toBe('https://example.com/recipes/pancakes')
  // noopener: the new tab has no window.opener.
  expect(await popup.evaluate(() => window.opener)).toBeNull()
})

test('the tab speaks the language of the person: its label and its document', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'en'))
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
})

test('a language the manifest has no label for gets its English label and the module’s English document', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'de'))
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('heading', { level: 1, name: 'Chores this week' })).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Chores' })).toBeVisible()
})

test('a language the manifest does name gets that label', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('fh.lang', 'pl'))
  await open(page, '/tab/chores', 'tabs')
  await expect(nav(page).getByRole('link', { name: 'Obowiązki' })).toBeVisible()
})

test('a module with no tab is not found, and one switched off says so while its tab leaves the sidebar', async ({ page }) => {
  await open(page, '/tab/photos', 'tabs')
  await expect(page.getByText('Такой страницы нет').first()).toBeVisible()
  await open(page, '/tab/nowhere', 'tabs')
  await expect(page.getByText('Такой страницы нет').first()).toBeVisible()

  // The owner switches the service off elsewhere: the page says so, and the next account load drops the tab.
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { switches: { module: string; account: string; enabled: boolean }[] }
    for (const s of db.switches) if (s.module === 'chores') s.enabled = false
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/tab/chores')
  await expect(page.getByText('Сервис выключен').first()).toBeVisible()
  await expect(nav(page).getByRole('link', { name: 'Дела' })).toHaveCount(0)
})

test('a module that does not answer gives the hub’s error words and a retry', async ({ page }) => {
  await open(page, '/tab/chores', 'tabs')
  await expect(page.getByRole('region', { name: 'Сегодня' })).toBeVisible()
  // The module fails once: the next read of the tab (a fresh page load) meets 502, the retry meets the module again.
  await page.evaluate(() => {
    const db = JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { chores: { fail?: number } }
    db.chores.fail = 1
    sessionStorage.setItem('fh.mock.db', JSON.stringify(db))
  })
  await page.goto('/tab/chores')
  await expect(page.getByText('Сервис не ответил. Попробуйте позже.').first()).toBeVisible()
  await page.getByRole('button', { name: 'Повторить' }).click()
  await expect(page.getByRole('region', { name: 'Сегодня' })).toBeVisible()
})

// ---------------------------------------------------------------- «Уведомления и звонки»

test('«Семья» offers «Уведомления и звонки» only when the hub can send', async ({ page }) => {
  await open(page, '/account')
  await expect(page.getByRole('link', { name: 'Ключи входа' }).first()).toBeVisible()
  await expect(page.getByRole('link', { name: 'Уведомления и звонки' })).toHaveCount(0)

  await open(page, '/account', 'tabs')
  await expect(page.getByRole('link', { name: 'Уведомления и звонки' })).toBeVisible()
})

test('the switches: only the kinds a service declared, optimistic, and they stay', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/account', 'tabs')
  await page.getByRole('link', { name: 'Уведомления и звонки' }).click()
  await expect(page).toHaveURL(/\/account\/notifications$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Уведомления и звонки' })).toBeVisible()

  const chores = page.getByRole('region', { name: 'Домашние дела' })
  const photos = page.getByRole('region', { name: 'Фотоальбом' })
  await expect(chores.getByRole('switch', { name: /Уведомления/ })).toBeChecked()
  await expect(chores.getByRole('switch', { name: /Звонки/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Уведомления/ })).toBeChecked()
  await expect(photos.getByRole('switch', { name: /Звонки/ })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Школьный дневник' })).toHaveCount(0)

  await chores.getByRole('switch', { name: /Звонки/ }).click()
  await expect(chores.getByRole('switch', { name: /Звонки/ })).not.toBeChecked()
  await expect(chores.getByRole('switch', { name: /Уведомления/ })).toBeChecked()
  await mockSaved(page, (db) => db.notify.switches.chores?.call === false)
  await page.reload()
  await expect(chores.getByRole('switch', { name: /Звонки/ })).not.toBeChecked()
  await csp.expectClean()
})

test('the devices: ring, a test call, a test banner, the limit of five, and deleting one', async ({ page }) => {
  await open(page, '/account/notifications', 'tabs')
  const phone = page.getByRole('region', { name: 'iPhone' })
  const watch = page.getByRole('region', { name: 'Apple Watch' })
  await expect(phone.getByText(/Последний раз/)).toBeVisible()
  await expect(watch.getByRole('button', { name: 'Тестовое уведомление' })).toHaveCount(0)

  await watch.getByRole('switch', { name: 'Звонить на это устройство' }).click()
  await expect(watch.getByRole('switch', { name: 'Звонить на это устройство' })).not.toBeChecked()
  await mockSaved(page, (db) => db.notify.devices.some((d) => d.id === 'dev_watch_0123456789a' && !d.ring))
  await page.reload()
  await expect(watch.getByRole('switch', { name: 'Звонить на это устройство' })).not.toBeChecked()

  await phone.getByRole('button', { name: 'Тестовый звонок' }).click()
  await expect(page.getByText('Тестовый звонок отправлен').first()).toBeVisible()
  await phone.getByRole('button', { name: 'Тестовое уведомление' }).click()
  await expect(page.getByText('Тестовое уведомление отправлено').first()).toBeVisible()
  for (let i = 0; i < 3; i++) {
    await phone.getByRole('button', { name: 'Тестовый звонок' }).click()
    await expect(phone.getByRole('button', { name: 'Тестовый звонок' })).toBeEnabled()
  }
  await phone.getByRole('button', { name: 'Тестовый звонок' }).click()
  await expect(page.getByText('Слишком много попыток. Подождите минуту.').first()).toBeVisible()

  await watch.getByRole('button', { name: 'Удалить Apple Watch' }).click()
  const ask = page.getByRole('alertdialog')
  await expect(ask.getByText('Удалить Apple Watch?')).toBeVisible()
  await ask.getByRole('button', { name: 'Удалить' }).click()
  await expect(page.getByText('Устройство удалено').first()).toBeVisible()
  await expect(watch).toHaveCount(0)
  await expect(phone).toBeVisible()

  await phone.getByRole('button', { name: 'Удалить iPhone' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Удалить' }).click()
  await expect(page.getByText('Установите приложение Family Hub AI на iPhone, чтобы получать уведомления и звонки.')).toBeVisible()
  // The hub can still send, so the row stays on «Семья».
  await open(page, '/account', 'tabs')
  await expect(page.getByRole('link', { name: 'Уведомления и звонки' })).toBeVisible()
})

// ---------------------------------------------------------------- accessibility

for (const theme of ['dark', 'light'] as const) {
  test(`accessibility: no serious axe violations on the tab and on the notification settings (${theme})`, async ({ page }) => {
    await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
    const screens: [string, string, string][] = [
      ['/tab/chores', 'tabs', 'Блины на завтрак'],
      ['/account/notifications', 'tabs', 'Мои устройства'],
      ['/account', 'tabs', 'Уведомления и звонки'],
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
      const context = await browser.newContext({ viewport, locale: 'ru-RU', timezoneId: 'Europe/Warsaw' })
      const page = await context.newPage()
      await page.addInitScript((t) => localStorage.setItem('fh.theme', t), theme)
      for (const [name, path, text] of [['tab', '/tab/chores', 'Блины на завтрак'], ['notifications', '/account/notifications', 'Мои устройства']] as const) {
        await open(page, path, 'tabs')
        await expect(page.getByText(text).first()).toBeVisible()
        await page.waitForTimeout(600)
        await page.screenshot({ path: `${dir}/tabs-${name}-${device}-${theme}.png`, fullPage: true })
      }
      await page.goto('/tab/chores')
      await page.getByRole('button', { name: 'Действия: Посуда' }).click()
      await page.waitForTimeout(600)
      await page.screenshot({ path: `${dir}/tabs-actions-${device}-${theme}.png` })
      await context.close()
    }
  }
})
