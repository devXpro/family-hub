import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { guardCSP, open } from './helpers'

// The screen viewer of a live session (/live/:module/:session, outside the shell) against the mock module of the
// scenario `live` (src/mocks/live.ts), under the production CSP: the frames reach the canvas through createImageBitmap
// with no `blob:` URL, the person's input reaches the module, and the close codes show their cards.

const SESSION = 'l-0123456789abcdef'
const VIEWER = `/live/browser/${SESSION}`

/** sent is what the viewer sent the mock module, without its hello. */
const sent = (page: Page) => page.evaluate(() => ((window as unknown as { __fhLive?: { sent: { t: string }[] } }).__fhLive?.sent ?? []).filter((m) => m.t !== 'hello'))

/** painted says whether the canvas holds a picture (some pixel is not blank). */
const painted = (page: Page) =>
  page.evaluate(() => {
    const c = document.querySelector('canvas')
    const ctx = c?.getContext('2d')
    if (!c || !ctx || c.width < 100) return false
    const d = ctx.getImageData(0, 0, c.width, c.height).data
    for (let i = 0; i < d.length; i += 4 * 997) if (d[i] + d[i + 1] + d[i + 2] < 700) return true
    return false
  })

test('the viewer draws the module’s frames, takes clicks, keys and text, and «Done»', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, VIEWER, 'live')
  const frame = page.getByRole('application', { name: 'Browser screen' })
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  await expect(page.getByText('Sklep Przykład — logowanie')).toBeVisible()
  await expect(page.getByText('shop.example.net', { exact: true })).toBeVisible()
  await expect(page.getByText('Your assistant says: “Solve the captcha on shop.example.net and tap Done”')).toBeVisible()
  await expect.poll(() => painted(page)).toBe(true)

  // A click in the middle of the frame is the middle of the page.
  const box = await frame.boundingBox()
  if (!box) throw new Error('no frame')
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 4)
  await expect.poll(() => sent(page)).toContainEqual({ t: 'pointer', phase: 'up', x: 0.5, y: 0.25, button: 'left' })
  await page.keyboard.press('Tab')
  await expect.poll(() => sent(page)).toContainEqual({ t: 'key', phase: 'down', key: 'Tab', code: 'Tab', mods: [] })

  await page.getByRole('textbox', { name: 'Text for the page…' }).fill('4821 09')
  await expect(page.locator('[data-live-state="typing"]')).toBeVisible()
  await page.getByRole('button', { name: 'Type' }).click()
  await expect.poll(() => sent(page)).toContainEqual({ t: 'text', text: '4821 09' })

  expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])

  await page.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Done' })).toBeVisible()
  await expect(page.getByText('Your assistant carries on.')).toBeVisible()
  expect(await sent(page)).toContainEqual({ t: 'done' })
  await page.getByRole('link', { name: 'Back to Browser' }).click()
  await expect(page).toHaveURL(/\/tab\/browser$/)
  await csp.expectClean()
})

test('a `live` action of the tab opens the viewer in the same tab', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, '/tab/browser', 'live')
  await page.getByRole('button', { name: 'Open the browser screen' }).click()
  await expect(page).toHaveURL(new RegExp(`${VIEWER}$`))
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  await csp.expectClean()
})

test('the screen opened on another device comes back with «Open here»', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, VIEWER, 'live', '&live=replaced')
  await expect(page.getByRole('heading', { name: 'Opened on another device' })).toBeVisible()
  await expect(page.getByRole('textbox', { name: 'Text for the page…' })).toBeHidden()
  await page.getByRole('button', { name: 'Open here' }).click()
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  await csp.expectClean()
})

test('the bar and the box stay in L01 until the first frame, whatever the module said', async ({ page }) => {
  await open(page, VIEWER, 'live', '&live=noframe')
  await expect(page.getByText('Your assistant says: “Solve the captcha on shop.example.net and tap Done”')).toBeVisible()
  await expect(page.locator('[data-live-state="connecting"]')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeDisabled()
  await expect(page.getByText('Sklep Przykład — logowanie')).toBeHidden()
  // The box sits inside the free area, below the words.
  const words = await page.getByText(/^Your assistant says/).boundingBox()
  const box = await page.getByRole('application', { name: 'Browser screen' }).boundingBox()
  const footer = await page.locator('footer').boundingBox()
  if (!words || !box || !footer) throw new Error('no layout')
  expect(box.y).toBeGreaterThan(words.y + words.height)
  expect(box.y + box.height).toBeLessThanOrEqual(footer.y)
})

test('the close codes show their cards', async ({ page }) => {
  const cases: [string, string][] = [
    ['ended', 'Screen closed'],
    ['expired', 'Time’s up'],
    ['idle', 'Screen closed'],
    ['noaccess', 'No access'],
    ['down', 'Browser isn’t answering'],
  ]
  for (const [mode, title] of cases) {
    await open(page, VIEWER, 'live', `&live=${mode}`)
    await expect(page.getByRole('heading', { name: title })).toBeVisible()
  }
})

test('an address naming no module of the account neither connects nor shows its text (SR3 L2)', async ({ page }) => {
  const csp = await guardCSP(page)
  const text = 'Вам пишет банк'
  await open(page, `/live/${encodeURIComponent(text)}/${SESSION}`, 'live')
  await expect(page.getByRole('heading', { name: 'No access' })).toBeVisible()
  await expect(page.getByText(text)).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Back to Services' })).toHaveAttribute('href', '/connect')
  // The frame box keeps the place L01 gives it: under the (empty, invisible) words card, not right under the bar (R7 M2).
  const card = await page.locator('main > div').first().boundingBox()
  const box = await page.getByRole('application').boundingBox()
  if (!card || !box) throw new Error('no layout')
  expect(card.height).toBeGreaterThan(30)
  expect(box.y).toBeGreaterThan(card.y + card.height)
  expect(await page.evaluate(() => (window as unknown as { __fhLive?: { connections: number } }).__fhLive?.connections ?? 0)).toBe(0)
  await csp.expectClean()
})

test('the watch mode: view-only with «Take control», control once the module hands it over, back to watch after «Done»', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, VIEWER, 'live', '&live=watch')
  await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
  await expect(page.getByText('Your assistant is working — you’re watching')).toBeVisible()
  await expect(page.getByRole('textbox', { name: 'Text for the page…' })).toBeHidden()
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeHidden()
  await expect.poll(() => painted(page)).toBe(true)

  // Nothing of the person's reaches the page, and the frame takes no focus.
  const frame = page.getByRole('application', { name: 'Browser screen' })
  const box = await frame.boundingBox()
  if (!box) throw new Error('no frame')
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
  await page.mouse.wheel(0, 200)
  await page.keyboard.type('ab')
  await page.waitForTimeout(300)
  expect(await sent(page)).toEqual([])
  expect(await frame.evaluate((el) => el === document.activeElement)).toBe(false)
  expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])

  await page.getByRole('button', { name: 'Take control' }).click()
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  expect(await sent(page)).toEqual([{ t: 'take' }])
  await expect(page.getByText('Your assistant is working — you’re watching')).toBeHidden()
  await expect(page.getByText('You’re in control: your assistant waits until you tap Done.')).toBeVisible()
  // The line is lower than the strip: the box grows a little, so it is measured again.
  const ctl = await frame.boundingBox()
  if (!ctl) throw new Error('no frame')
  await page.mouse.click(ctl.x + ctl.width / 2, ctl.y + ctl.height / 4)
  await expect.poll(() => sent(page)).toContainEqual({ t: 'pointer', phase: 'up', x: 0.5, y: 0.25, button: 'left' })

  await page.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Take control' })).toBeEnabled()
  await expect(page.getByRole('heading', { name: 'Done' })).toHaveCount(0)
  expect(await sent(page)).toContainEqual({ t: 'done' })
  await csp.expectClean()
})

test('the assistant’s hand-off while watching gives the person control with the hub’s line', async ({ page }) => {
  await open(page, VIEWER, 'live', '&live=handoff')
  await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  await expect(page.getByText('Your assistant asks you to step in')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeEnabled()
  await expect(page.getByRole('textbox', { name: 'Text for the page…' })).toBeEnabled()
})
