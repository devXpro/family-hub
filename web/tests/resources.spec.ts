import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open, useRealWebAuthn } from './helpers'

// «Ресурсы» (/admin/resources) against the mock's scenario `resources` (the production server's numbers), under the
// production CSP: on a phone the four sections are a sub-tab bar right above the app's tab bar and `?tab=` keeps the
// section; «Free up space» goes through the sheet, the passkey step-up (Chrome's virtual authenticator), the job and
// the result. From 1024 px the sections are a segmented control under the title. With FH_SHOTS_DIR=<dir> it also saves
// dark phone pictures in Russian.

const phone = { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true }

const sections = (page: Page) => page.getByRole('navigation', { name: 'Resource sections' })

test.describe('a phone', () => {
  test.use(phone)

  test('the sub-tabs sit right above the tab bar and `?tab=` keeps the section', async ({ page }) => {
    const csp = await guardCSP(page)
    await open(page, '/admin/resources', 'resources')
    await expect(page.getByRole('heading', { name: 'Server', exact: true })).toBeVisible()
    const nav = sections(page)
    await expect(nav).toBeVisible()
    await expect(page.getByRole('radiogroup', { name: 'Resource sections' })).toHaveCount(0)
    // Right above the app's tab bar, the full width.
    const bar = await nav.boundingBox()
    const tabBar = await page.getByRole('link', { name: 'Admin' }).last().boundingBox()
    if (!bar || !tabBar) throw new Error('no layout')
    expect(bar.width).toBeGreaterThanOrEqual(389)
    expect(bar.y + bar.height).toBeLessThanOrEqual(tabBar.y + 1)
    expect(bar.y + bar.height).toBeGreaterThan(tabBar.y - 30)
    await expect(nav.getByRole('button', { name: 'Overview' })).toHaveAttribute('aria-current', 'page')

    await nav.getByRole('button', { name: 'Modules' }).click()
    await expect(page).toHaveURL(/[?&]tab=modules/)
    await expect(page.getByText('Modules · by memory')).toBeVisible()
    await page.getByRole('button', { name: /^Браузер/ }).click()
    await expect(page.getByText('Session · Роман')).toBeVisible()
    await page.reload()
    await expect(sections(page).getByRole('button', { name: 'Modules' })).toHaveAttribute('aria-current', 'page')
    await expect(page.getByText('Modules · by memory')).toBeVisible()

    await sections(page).getByRole('button', { name: 'Disk' }).click()
    await expect(page).toHaveURL(/[?&]tab=disk/)
    await expect(page.getByRole('button', { name: 'Free up space' })).toBeVisible()
    await sections(page).getByRole('button', { name: 'Families' }).click()
    await expect(page.getByText('Not reporting')).toBeVisible()
    await sections(page).getByRole('button', { name: 'Overview' }).click()
    await expect(page).not.toHaveURL(/tab=/)
    await csp.expectClean()
  })

  test('opened by a tap, the sub-tabs stand in their place from the first frame, whatever slides', async ({ page }) => {
    await open(page, '/admin', 'resources')
    const row = page.locator('main a[href="/admin/resources"]')
    await expect(row).toBeVisible()
    await page.waitForTimeout(500)
    await page.evaluate(() => {
      const w = window as unknown as { __at: string[] }
      w.__at = []
      const look = () => {
        const b = document.querySelector('nav[aria-label="Resource sections"]')?.getBoundingClientRect()
        if (b) w.__at.push(`${b.left} ${b.top}`)
        requestAnimationFrame(look)
      }
      requestAnimationFrame(look)
    })
    await row.click()
    await expect(sections(page)).toBeVisible()
    await page.waitForTimeout(700)
    const at = await page.evaluate(() => (window as unknown as { __at: string[] }).__at)
    expect(at.length).toBeGreaterThan(10)
    expect(new Set(at).size).toBe(1)
    expect(at[0]).toMatch(/^0 /)
  })

  test('«Free up space»: the sheet, the passkey, the job and what it freed', async ({ page }) => {
    const csp = await guardCSP(page)
    const auth = await useRealWebAuthn(page)
    await auth.addPasskey()
    await open(page, '/admin/resources?tab=disk', 'resources')
    await page.getByRole('button', { name: 'Free up space' }).click()
    const sheet = page.getByRole('dialog', { name: /^Free up ≈.18.GB\?$/ })
    await expect(sheet.getByText("Server's Docker build cache")).toBeVisible()
    await expect(sheet.getByText('Shared by everything on the server: the next builds take longer')).toBeVisible()
    await expect(sheet.getByText('Untouched: data, databases, module images (the current and the previous, for rollback).')).toBeVisible()
    await sheet.getByRole('button', { name: 'Free up', exact: true }).click()
    await page.getByRole('dialog', { name: "Confirm it's you" }).getByRole('button', { name: 'Confirm' }).click()
    const job = page.getByRole('dialog', { name: 'Freeing up space' })
    await expect(job.getByText('Space freed')).toBeVisible({ timeout: 15_000 })
    await job.getByRole('button', { name: 'Done' }).click()
    await expect(job).toBeHidden()
    await expect(page.getByText(/^17\.5.GB freed$/)).toBeVisible()
    await expect(page.getByRole('button', { name: 'Free up space' })).toHaveCount(0)
    // The hub log has it, with the bytes and nothing else.
    const audit = await page.evaluate(() => (JSON.parse(sessionStorage.getItem('fh.mock.db') ?? '{}') as { audit: { action: string; detail?: Record<string, string> }[] }).audit[0])
    expect(audit.action).toBe('resources.clean')
    expect(Object.keys(audit.detail ?? {})).toEqual(['freed'])
    await csp.expectClean()
  })

  test('a resource alert puts a red dot with its count on «Resources»', async ({ page }) => {
    await open(page, '/admin', 'resources-alert')
    const row = page.getByRole('link', { name: /^Resources/ })
    await expect(row.getByLabel('1 resource alert')).toBeVisible()
    await open(page, '/admin', 'resources')
    await expect(page.getByRole('link', { name: /^Resources/ })).toContainText('GB')
    await expect(page.getByRole('link', { name: /^Resources/ }).getByLabel(/resource alert/)).toHaveCount(0)
  })

  for (const tab of ['', 'modules', 'disk', 'families']) {
    test(`accessibility: «${tab || 'overview'}» has no serious axe violations (dark)`, async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('fh.theme', 'dark'))
      await open(page, `/admin/resources${tab ? `?tab=${tab}` : ''}`, 'resources')
      await expect(sections(page)).toBeVisible()
      await expect(page.getByText(/^Disk · updated|^Now · /).first()).toBeVisible()
      const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()
      expect(r.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([])
    })
  }
})

test('a desktop: a segmented control under the title, no sub-tab bar', async ({ page }) => {
  await open(page, '/admin/resources', 'resources')
  const seg = page.getByRole('radiogroup', { name: 'Resource sections' })
  await expect(seg).toBeVisible()
  await expect(sections(page)).toHaveCount(0)
  await seg.getByRole('radio', { name: 'Families' }).click()
  await expect(page).toHaveURL(/[?&]tab=families/)
  await expect(page.getByText('Families on disk')).toBeVisible()
})

test('pictures of «Ресурсы» on a phone, dark (FH_SHOTS_DIR)', async ({ browser }) => {
  const dir = process.env.FH_SHOTS_DIR
  test.skip(!dir, 'set FH_SHOTS_DIR to save pictures')
  const ctx = await browser.newContext({ ...phone, deviceScaleFactor: 2, locale: 'ru-RU', timezoneId: 'Europe/Warsaw', colorScheme: 'dark' })
  await ctx.addInitScript(() => {
    localStorage.setItem('fh.theme', 'dark')
    localStorage.setItem('fh.lang', 'ru')
  })
  const page = await ctx.newPage()
  const shot = async (name: string) => {
    await page.waitForTimeout(700)
    await page.screenshot({ path: `${dir}/${name}.png` })
  }
  const nav = sections(page).or(page.getByRole('navigation', { name: 'Разделы ресурсов' }))
  await open(page, '/admin/resources', 'resources')
  await expect(page.getByText('Хаб целиком')).toBeVisible()
  await expect(page.getByText(/на диске$/)).toBeVisible()
  await shot('W-1-overview')
  await nav.getByRole('button', { name: 'Модули' }).click()
  await page.getByRole('button', { name: /^Браузер/ }).click()
  await expect(page.getByText('Сессия · Роман')).toBeVisible()
  await page.evaluate(() => window.scrollTo(0, 60))
  await shot('W-2-modules')
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight))
  await shot('W-2b-modules-core')
  await nav.getByRole('button', { name: 'Диск' }).click()
  await expect(page.getByRole('button', { name: 'Освободить место' })).toBeVisible()
  await shot('W-3-disk')
  await page.evaluate(() => window.scrollTo(0, 820))
  await shot('W-3b-disk-modules')
  await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight))
  await shot('W-3c-disk-core')
  await page.evaluate(() => window.scrollTo(0, 0))
  await page.getByRole('button', { name: 'Освободить место' }).click()
  await expect(page.getByText('Уйдёт только то, что хабу больше не нужно:')).toBeVisible()
  await shot('W-5-clean-sheet')
  await page.getByRole('button', { name: 'Освободить', exact: true }).click()
  await page.getByRole('dialog', { name: 'Подтвердите, что это вы' }).getByRole('button', { name: 'Подтвердить' }).click()
  await expect(page.getByText('Место освобождено')).toBeVisible({ timeout: 15_000 })
  await shot('W-6-clean-job')
  await page.getByRole('button', { name: 'Готово' }).click()
  await expect(page.getByText(/освобождено|Освобождено/).first()).toBeVisible()
  await shot('W-7-cleaned')
  await nav.getByRole('button', { name: 'Семьи' }).click()
  await expect(page.getByText('Не сообщают')).toBeVisible()
  await shot('W-4-families')
  await open(page, '/admin/modules/librus', 'resources')
  await expect(page.getByText('Все ресурсы')).toBeVisible()
  await page.getByText('Все ресурсы').scrollIntoViewIfNeeded()
  await page.evaluate(() => window.scrollBy(0, -420))
  await shot('W-8-module-block')
  await open(page, '/admin', 'resources-alert')
  await expect(page.getByRole('link', { name: /^Ресурсы/ })).toContainText('ГБ')
  await page.getByRole('link', { name: /^Ресурсы/ }).scrollIntoViewIfNeeded()
  await shot('W-9-admin-row-alert')
  await open(page, '/admin', 'resources')
  await expect(page.getByRole('link', { name: /^Ресурсы/ })).toContainText('ГБ')
  await page.getByRole('link', { name: /^Ресурсы/ }).scrollIntoViewIfNeeded()
  await shot('W-9-admin-row')
  await open(page, '/admin/alerts', 'resources-alert')
  await expect(page.getByText(/^Сессия · 94/)).toBeVisible()
  await page.getByText(/^Сессия · 94/).scrollIntoViewIfNeeded()
  await shot('W-10-alerts')
  await ctx.close()
})
