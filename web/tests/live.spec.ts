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

  // No text bar (T1), and a computer has no stick or ⌨: the frame takes the keys.
  await expect(page.getByRole('textbox')).toHaveCount(0)
  await expect(page.getByRole('group', { name: 'Page scroll' })).toHaveCount(0)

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
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeHidden()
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
  if (!words || !box) throw new Error('no layout')
  expect(box.y).toBeGreaterThan(words.y + words.height)
  expect(box.y + box.height).toBeLessThanOrEqual(page.viewportSize()?.height ?? 0)
})

test('the close codes show their cards', async ({ page }) => {
  const cases: [string, string, string][] = [
    ['ended', 'Screen closed', 'Your assistant managed by itself.'],
    ['expired', 'Time’s up', 'If you still need it, ask your assistant again.'],
    ['idle', 'Screen closed', 'Two minutes without any action. Open it again if you still need it.'],
    // 4004 on a fresh viewer: the person's own screen that has just closed, never «No access».
    ['gone', 'Screen closed', 'This screen has already closed. Open it again if you still need it.'],
    ['down', 'Browser isn’t answering', 'Try again in a minute. If that doesn’t help, tell your administrator.'],
  ]
  for (const [mode, title, text] of cases) {
    await open(page, VIEWER, 'live', `&live=${mode}`)
    await expect(page.getByRole('heading', { name: title })).toBeVisible()
    await expect(page.getByText(text)).toBeVisible()
  }
})

test('a restart of the program behind the screen shows the hub’s line above the words, and the screen goes on', async ({ page }) => {
  const csp = await guardCSP(page)
  await open(page, VIEWER, 'live', '&live=restart')
  const line = page.getByRole('status').filter({ hasText: 'The screen restarted: a page used too much memory.' })
  await expect(line).toBeVisible()
  await expect(page.locator('[data-live-state="live"]')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeEnabled()
  const words = await page.getByText(/^Your assistant says/).boundingBox()
  const box = await line.boundingBox()
  if (!words || !box) throw new Error('no layout')
  expect(box.y + box.height).toBeLessThanOrEqual(words.y)
  expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])
  await csp.expectClean()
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
})

// A phone, upright and on its side: each mode uses all its space. In watch the field's bar is out of the layout; in
// control the line is as tall as its text. Take, «Готово» and a hand-off re-fit the picture once: the whole frame fits
// the new area, a zoom keeps its scale and the point under the centre. The zoom fills the whole free area; upright a
// double tap fills its height. In watch nothing reaches the page, in control each tap lands exactly where the picture
// shows it. The remote page keeps its size.
for (const [name, viewport] of [
  ['portrait', { width: 390, height: 844 }],
  ['landscape', { width: 844, height: 390 }],
] as const) {
  test.describe(`a phone in ${name}`, () => {
    test.use({ viewport, hasTouch: true })

    /** frame is the screen's box, whatever the language names it. */
    const frame = (page: Page) => page.getByRole('application')
    /** area is the free area the frame sits in: the zoomed window fills it. */
    const area = (page: Page) => frame(page).locator('xpath=../..')
    const rect = async (l: ReturnType<Page['locator']>) => {
      const b = await l.boundingBox()
      if (!b) throw new Error('no layout')
      return b
    }
    const doubleTap = async (page: Page, x: number, y: number) => {
      await page.touchscreen.tap(x, y)
      await page.touchscreen.tap(x, y)
    }
    /** drag moves one finger by (dx, dy) in steps (Playwright's touchscreen only taps). */
    const drag = async (page: Page, from: { x: number; y: number }, dx: number, dy: number) => {
      const cdp = await page.context().newCDPSession(page)
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [from] })
      for (let i = 1; i <= 6; i++) {
        await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: from.x + (dx * i) / 6, y: from.y + (dy * i) / 6 }] })
      }
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
      await cdp.detach()
    }
    const expectFills = async (page: Page) => {
      const a = await rect(area(page))
      const w = await rect(frame(page))
      expect(Math.abs(w.height - a.height)).toBeLessThan(1)
      expect(Math.abs(w.width - a.width)).toBeLessThan(1)
    }
    /** misfit is how far the whole frame is from fitting the free area, centred and as wide or as tall as it: 0 fits. */
    const misfit = async (page: Page) => {
      const a = await rect(area(page))
      const b = await rect(frame(page))
      return Math.max(
        Math.abs(b.x + b.width / 2 - (a.x + a.width / 2)),
        Math.abs(b.y + b.height / 2 - (a.y + a.height / 2)),
        Math.min(Math.abs(b.width - a.width), Math.abs(b.height - a.height)),
      )
    }
    /** expectTapZoom checks a double tap's zoom from the whole frame: upright the picture fills the area's height, on its side 2.5×. */
    const expectTapZoom = async (page: Page) => {
      if (name === 'landscape') {
        await expect(frame(page)).toHaveAttribute('data-zoom', '2.5')
        return
      }
      await expect(frame(page)).not.toHaveAttribute('data-zoom', '1')
      // The picture from the area's top to its bottom: the old 2.5× left bands above and below it.
      const a = await rect(area(page))
      const c = await rect(page.locator('canvas'))
      expect(Math.abs(c.y - a.y)).toBeLessThan(1)
      expect(Math.abs(c.height - a.height)).toBeLessThan(1)
    }
    /** expectTapAt taps a place of the screen in control and checks the click went to the page's point `want`. */
    const expectTapAt = async (page: Page, at: { x: number; y: number }, want: { x: number; y: number }) => {
      const n = (await sent(page)).length
      await page.touchscreen.tap(at.x, at.y)
      await expect.poll(async () => (await sent(page)).length).toBe(n + 2)
      const up = (await sent(page))[n + 1] as unknown as { phase: string; x: number; y: number }
      expect(up.phase).toBe('up')
      expect(up.x).toBeCloseTo(want.x, 2)
      expect(up.y).toBeCloseTo(want.y, 2)
    }
    /** expectControlLine checks the control line is the only line, as tall as its text: none is kept to hold a slot. */
    const expectControlLine = async (page: Page) => {
      await expect(page.locator('main [inert]')).toHaveCount(0)
      const line = page.locator('main > [role=status]')
      const pad = name === 'landscape' ? 12 : 24
      expect((await rect(line)).height - (await rect(line.locator('p'))).height).toBeLessThanOrEqual(pad + 1)
    }
    const compact = async (page: Page) => {
      // On its side the hint goes and the bar is slimmer; upright both stay as built.
      const bar = await rect(page.locator('header'))
      if (name === 'landscape') {
        expect(bar.height).toBeLessThanOrEqual(49)
        await expect(page.locator('footer p')).toBeHidden()
      } else {
        expect(bar.height).toBeGreaterThanOrEqual(60)
      }
    }

    test('watch: the area runs to the bottom, the zoom (double tap, ctrl + wheel) fills it, and nothing reaches the page', async ({ page }) => {
      await open(page, VIEWER, 'live', '&live=watch')
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      await expect.poll(() => painted(page)).toBe(true)
      await compact(page)
      // The field's bar is out of the layout: the free area goes down to the page's own margin.
      await expect(page.locator('footer')).toBeHidden()
      const a0 = await rect(area(page))
      expect(a0.y + a0.height).toBeGreaterThan(viewport.height - 13)
      // The strip alone: no control line kept under it to hold a slot.
      await expect(page.locator('main [inert]')).toHaveCount(0)
      await expect(page.locator('main > [role=status]')).toHaveCount(0)
      await expect.poll(() => misfit(page)).toBeLessThan(1.5)
      const b0 = await rect(frame(page))
      // A tap is no click.
      await page.touchscreen.tap(b0.x + b0.width / 2, b0.y + b0.height / 2)
      // One finger and two fingers at no zoom move nothing: no drag, no scroll.
      await drag(page, { x: b0.x + b0.width / 2, y: b0.y + b0.height / 2 }, 0, -60)
      const cdp = await page.context().newCDPSession(page)
      const two = (dy: number) => [{ x: b0.x + b0.width / 2 - 40, y: b0.y + b0.height / 2 + dy, id: 1 }, { x: b0.x + b0.width / 2 + 40, y: b0.y + b0.height / 2 + dy, id: 2 }]
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: two(0) })
      for (const dy of [-10, -20, -30, -40]) await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: two(dy) })
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
      await cdp.detach()
      await expect(frame(page)).toHaveAttribute('data-zoom', '1')
      await page.waitForTimeout(400)
      await doubleTap(page, b0.x + b0.width / 2, b0.y + b0.height / 2)
      await expectTapZoom(page)
      await expectFills(page)
      // One finger pans the zoomed frame.
      const c0 = await rect(page.locator('canvas'))
      await drag(page, { x: b0.x + b0.width / 2, y: b0.y + b0.height / 2 }, 60, 40)
      const c1 = await rect(page.locator('canvas'))
      expect(Math.abs(c1.x - c0.x) + Math.abs(c1.y - c0.y)).toBeGreaterThan(20)
      await page.waitForTimeout(400)
      await doubleTap(page, b0.x + 20, b0.y + 20)
      await expect(frame(page)).toHaveAttribute('data-zoom', '1')
      await page.mouse.move(b0.x + b0.width / 2, b0.y + b0.height / 2)
      await page.keyboard.down('Control')
      await page.mouse.wheel(0, -200)
      await page.keyboard.up('Control')
      await expect.poll(async () => Number(await frame(page).getAttribute('data-zoom'))).toBeGreaterThan(2)
      await expectFills(page)
      await page.waitForTimeout(400)
      expect(await sent(page)).toEqual([])
    })

    test('control: the picture re-fits once on take, the zoom fills the area, and a tap lands exactly where the picture shows it', async ({ page }) => {
      await open(page, VIEWER, 'live', '&live=watch')
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      const watchArea = await rect(area(page))
      await page.getByRole('button', { name: 'Take control' }).tap()
      await expect(page.locator('[data-live-state="live"]')).toBeVisible()
      await compact(page)
      await expectControlLine(page)
      // The line is lower than the strip and there is no text bar (T1): a taller area, and the whole frame fits it
      // again, centred.
      await expect.poll(async () => (await rect(area(page))).height).toBeGreaterThan(watchArea.height + 8)
      await expect.poll(() => misfit(page)).toBeLessThan(1.5)
      const b0 = await rect(frame(page))
      await expectTapAt(page, { x: b0.x + b0.width / 2, y: b0.y + b0.height / 4 }, { x: 0.5, y: 0.25 })
      await page.waitForTimeout(400)

      await doubleTap(page, b0.x + b0.width / 2, b0.y + b0.height / 2)
      await expectTapZoom(page)
      await expectFills(page)
      await page.waitForTimeout(400)
      // One finger pans the zoomed frame: the picture moves, nothing reaches the page.
      const c0 = await rect(page.locator('canvas'))
      await drag(page, { x: b0.x + b0.width / 2, y: b0.y + b0.height / 2 }, -60, -40)
      const c1 = await rect(page.locator('canvas'))
      expect(Math.abs(c1.x - c0.x) + Math.abs(c1.y - c0.y)).toBeGreaterThan(20)
      expect(await sent(page)).toHaveLength(3)
      // A point of the area outside the old box: where the zoomed picture (the canvas, transform and all) shows it.
      const a = await rect(area(page))
      const c = await rect(page.locator('canvas'))
      const p = { x: a.x + a.width * 0.3, y: a.y + a.height - 8 }
      await page.touchscreen.tap(p.x, p.y)
      await expect.poll(async () => (await sent(page)).length).toBe(5)
      const up = (await sent(page))[4] as unknown as { phase: string; x: number; y: number }
      expect(up.phase).toBe('up')
      expect(up.x).toBeCloseTo((p.x - c.x) / c.width, 3)
      expect(up.y).toBeCloseTo((p.y - c.y) / c.height, 3)
    })

    test('take and «Done» re-fit a zoomed picture once: its zoom and the point under the centre stay, and a tap lands on it', async ({ page }) => {
      await open(page, VIEWER, 'live', '&live=watch')
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      await expect.poll(() => painted(page)).toBe(true)
      const b0 = await rect(frame(page))
      await doubleTap(page, b0.x + b0.width / 2 - 30, b0.y + b0.height / 2)
      await expectTapZoom(page)
      const zoom = String(await frame(page).getAttribute('data-zoom'))
      /** centre is the page's point under the free area's centre, read off the picture as it is drawn. */
      const centre = async () => {
        const a = await rect(area(page))
        const c = await rect(page.locator('canvas'))
        return { x: (a.x + a.width / 2 - c.x) / c.width, y: (a.y + a.height / 2 - c.y) / c.height }
      }
      const p0 = await centre()
      const watchArea = await rect(area(page))

      await page.getByRole('button', { name: 'Take control' }).tap()
      await expect(page.locator('[data-live-state="live"]')).toBeVisible()
      await expect.poll(async () => (await rect(area(page))).height).toBeGreaterThan(watchArea.height + 8)
      await expect.poll(async () => (await centre()).y).toBeCloseTo(p0.y, 2)
      expect((await centre()).x).toBeCloseTo(p0.x, 2)
      await expect(frame(page)).toHaveAttribute('data-zoom', zoom)
      await expectFills(page)
      // A tap at the centre is that point of the page.
      const a1 = await rect(area(page))
      await expectTapAt(page, { x: a1.x + a1.width / 2, y: a1.y + a1.height / 2 }, p0)

      // «Done»: back to watch, the area shrinks back under the strip; the same zoom, the same point under the centre.
      await page.getByRole('button', { name: 'Done', exact: true }).tap()
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      await expect.poll(async () => (await rect(area(page))).height).toBeLessThan(a1.height - 8)
      await expect.poll(async () => (await centre()).y).toBeCloseTo(p0.y, 2)
      expect((await centre()).x).toBeCloseTo(p0.x, 2)
      await expect(frame(page)).toHaveAttribute('data-zoom', zoom)
      await expectFills(page)
    })

    test('the dark screen: off in a light app, on with a tap, the picture alone inverted, and a tap lands where it did', async ({ page }) => {
      await page.addInitScript(() => localStorage.setItem('fh.theme', 'light'))
      await open(page, VIEWER, 'live', '&live=watch')
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      const dark = page.getByRole('switch', { name: 'Dark screen' })
      const filter = (l: ReturnType<Page['locator']>) => l.evaluate((el) => getComputedStyle(el).filter)
      await expect(dark).toHaveAttribute('aria-checked', 'false')
      expect(await filter(page.locator('canvas'))).toBe('none')
      await page.getByRole('button', { name: 'Take control' }).tap()
      await expect(page.locator('[data-live-state="live"]')).toBeVisible()
      await expect.poll(() => misfit(page)).toBeLessThan(1.5)
      const b0 = await rect(frame(page))
      await doubleTap(page, b0.x + b0.width / 2, b0.y + b0.height / 2)
      await expectTapZoom(page)
      const zoom = String(await frame(page).getAttribute('data-zoom'))
      await page.waitForTimeout(400)
      const a = await rect(area(page))
      const p = { x: a.x + a.width * 0.3, y: a.y + a.height * 0.6 }
      await page.touchscreen.tap(p.x, p.y)
      await expect.poll(async () => (await sent(page)).length).toBe(3)

      await dark.tap()
      await expect(dark).toHaveAttribute('aria-checked', 'true')
      expect(await filter(page.locator('canvas'))).toBe('invert(0.9) hue-rotate(180deg)')
      expect(await filter(frame(page))).toBe('none')
      await expect(frame(page)).toHaveAttribute('data-zoom', zoom)
      await page.waitForTimeout(400)
      await page.touchscreen.tap(p.x, p.y)
      await expect.poll(async () => (await sent(page)).length).toBe(5)
      const s = await sent(page)
      expect(s.slice(3)).toEqual(s.slice(1, 3))
    })

    test.describe('in Portuguese, whose control line wraps longer than its strip', () => {
      test.use({ locale: 'pt-BR' })
      test('the line keeps all its text, and the picture re-fits under it on take', async ({ page }) => {
        await open(page, VIEWER, 'live', '&live=watch')
        await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
        await page.getByRole('button', { name: 'Assumir o controle' }).tap()
        await expect(page.locator('[data-live-state="live"]')).toBeVisible()
        await expectControlLine(page)
        await expect.poll(() => misfit(page)).toBeLessThan(1.5)
        const line = await rect(page.locator('main > [role=status]'))
        const b = await rect(frame(page))
        expect(b.y).toBeGreaterThan(line.y + line.height)
        await expectTapAt(page, { x: b.x + b.width / 2, y: b.y + b.height / 4 }, { x: 0.5, y: 0.25 })
      })
    })
  })
}

// A phone in control (JK): the scroll stick sends wheel notches one at a time at a human cadence, whatever the zoom;
// a tap on a page's field raises the phone's keyboard through the hidden field with that field's traits (the mock
// module reports the focus as the Browser module does), typing goes live, and the blur, «Hide» and watch take it down.
test.describe('a phone: the scroll stick and the keyboard', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true })

  interface Wire { t: string; phase?: string; key?: string; x?: number; y?: number; dx?: number; dy?: number; text?: string }
  const wire = (page: Page) => sent(page) as Promise<Wire[]>
  /** times are when the mock module got each message, the hello included (performance.now(), ms). */
  const times = (page: Page) => page.evaluate(() => (window as unknown as { __fhLive?: { times?: number[]; sent: { t: string }[] } }).__fhLive)
  const rect = async (l: ReturnType<Page['locator']>) => {
    const b = await l.boundingBox()
    if (!b) throw new Error('no layout')
    return b
  }
  /** hold puts one finger down at `from`, moves it by (dx, dy) and keeps it there for `ms`, then lifts it. */
  const hold = async (page: Page, from: { x: number; y: number }, dx: number, dy: number, ms: number) => {
    const cdp = await page.context().newCDPSession(page)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [from] })
    for (let i = 1; i <= 4; i++) await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: from.x + (dx * i) / 4, y: from.y + (dy * i) / 4 }] })
    await page.waitForTimeout(ms)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
    await cdp.detach()
  }
  const centre = (b: { x: number; y: number; width: number; height: number }) => ({ x: b.x + b.width / 2, y: b.y + b.height / 2 })
  /** pageAt is where the picture shows the page's point (x, y), 0..1. */
  const pageAt = async (page: Page, x: number, y: number) => {
    const c = await rect(page.locator('canvas'))
    return { x: c.x + c.width * x, y: c.y + c.height * y }
  }
  const field = (page: Page) => page.getByLabel('Typing into the page')
  const stick = (page: Page) => page.getByTestId('scroll-stick')

  test('the stick scrolls with one notch per message at a human cadence, zoomed too, and moves to another corner', async ({ page }) => {
    const csp = await guardCSP(page)
    await open(page, VIEWER, 'live')
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    // The stick in the free area's bottom right corner, ⌨ above it; no text bar (the hidden field is the only textbox).
    await expect(page.getByRole('textbox')).toHaveCount(1)
    await expect(page.locator('footer')).toHaveCount(0)
    const area = await rect(page.getByRole('application').locator('xpath=../..'))
    const s0 = await rect(stick(page))
    const kbd = await rect(page.getByRole('button', { name: 'Keyboard' }))
    expect(s0.width).toBe(64)
    expect(Math.abs(area.x + area.width - 14 - (s0.x + s0.width))).toBeLessThan(1)
    expect(Math.abs(area.y + area.height - 14 - (s0.y + s0.height))).toBeLessThan(1)
    expect(kbd.y + kbd.height).toBeLessThan(s0.y)
    expect(kbd.width).toBe(44)

    // A full pull down for a second: about 24 notches, each its own message of exactly one notch, at one anchor.
    await hold(page, centre(s0), 0, 44, 1000)
    await page.waitForTimeout(300)
    const w = (await wire(page)).filter((m) => m.t === 'wheel')
    expect(w.length).toBeGreaterThanOrEqual(16)
    expect(w.length).toBeLessThanOrEqual(28)
    for (const m of w) expect(m).toEqual({ t: 'wheel', x: 0.5, y: 0.5, dx: 0, dy: 100 })
    // Never a burst: tens of milliseconds apart, and not evenly (the jitter).
    const live = await times(page)
    const at = (live?.times ?? []).filter((_, i) => live?.sent[i]?.t === 'wheel')
    const gaps = at.slice(1).map((t, i) => t - at[i])
    expect(Math.min(...gaps)).toBeGreaterThan(25)
    expect(Math.max(...gaps) - Math.min(...gaps)).toBeGreaterThan(3)
    // Released: nothing more goes.
    const n = w.length
    await page.waitForTimeout(300)
    expect((await wire(page)).filter((m) => m.t === 'wheel')).toHaveLength(n)

    // Zoomed: the stick stays, and scrolls around the centre of the part of the page on screen.
    const b = await rect(page.getByRole('application'))
    await page.touchscreen.tap(b.x + b.width * 0.25, b.y + b.height * 0.75)
    await page.touchscreen.tap(b.x + b.width * 0.25, b.y + b.height * 0.75)
    await expect(page.getByRole('application')).not.toHaveAttribute('data-zoom', '1')
    await page.waitForTimeout(400)
    const s1 = await rect(stick(page))
    await hold(page, centre(s1), -44, 0, 300)
    await page.waitForTimeout(200)
    const left = (await wire(page)).filter((m) => m.t === 'wheel').slice(n)
    expect(left.length).toBeGreaterThanOrEqual(4)
    const c = await rect(page.locator('canvas'))
    const a = await rect(page.getByRole('application'))
    for (const m of left) {
      expect(m).toMatchObject({ dx: -100, dy: 0 })
      expect(m.x).toBeCloseTo((a.x + a.width / 2 - c.x) / c.width, 2)
      expect(m.y).toBeCloseTo((a.y + a.height / 2 - c.y) / c.height, 2)
    }

    // A long press picks it up; dropped near the top left, it stays there, on this device.
    const cdp = await page.context().newCDPSession(page)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [centre(s1)] })
    await page.waitForTimeout(700)
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x: area.x + 60, y: area.y + 80 }] })
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
    await cdp.detach()
    await expect(page.locator('[data-stick]')).toHaveAttribute('data-stick', 'tl')
    const s2 = await rect(stick(page))
    expect(Math.abs(s2.x - (area.x + 14))).toBeLessThan(1)
    expect(Math.abs(s2.y - (area.y + 14))).toBeLessThan(1)
    expect(await page.evaluate(() => localStorage.getItem('fh.live.stick'))).toBe('tl')
    expect((await wire(page)).filter((m) => m.t === 'wheel').length).toBe(n + left.length)
    expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])
    await csp.expectClean()
  })

  test('a tap on the page’s field raises the keyboard with its traits, typing goes live, the blur and «Hide» lower it', async ({ page }) => {
    const csp = await guardCSP(page)
    await open(page, VIEWER, 'live')
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    // The e-mail field of the page: the module reports its focus, the hidden field takes it with the e-mail keyboard.
    const email = await pageAt(page, 0.3, 0.295)
    await page.touchscreen.tap(email.x, email.y)
    await expect(field(page)).toBeFocused()
    await expect(field(page)).toHaveAttribute('inputmode', 'email')
    await expect(field(page)).toHaveAttribute('type', 'text')
    await expect(field(page)).toHaveAttribute('enterkeyhint', 'next')
    await expect(field(page)).toHaveAttribute('autocomplete', 'email')
    await expect(field(page)).toHaveAttribute('autocorrect', 'off')
    await expect(field(page)).toHaveAttribute('autocapitalize', 'none')
    await expect(field(page)).toHaveAttribute('spellcheck', 'false')
    await expect(page.locator('[data-live-state="typing"]')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Hide' })).toBeVisible()
    await expect(stick(page)).toHaveCount(0)
    // The picture zoomed so the field reads, and the field is on screen.
    await expect.poll(async () => Number(await page.getByRole('application').getAttribute('data-zoom'))).toBeCloseTo((0.74 * 1280) / 366, 3)
    const onScreen = await pageAt(page, 0.3, 0.295)
    const area = await rect(page.getByRole('application'))
    expect(onScreen.y).toBeGreaterThan(area.y)
    expect(onScreen.y).toBeLessThan(area.y + area.height)

    // Live typing: characters as text, Backspace and Enter as keys; the field keeps nothing.
    const n = (await wire(page)).length
    await page.keyboard.type('ol')
    await page.keyboard.press('Backspace')
    await page.keyboard.press('Enter')
    await expect.poll(async () => (await wire(page)).slice(n)).toEqual([
      { t: 'text', text: 'o' },
      { t: 'text', text: 'l' },
      { t: 'key', phase: 'down', key: 'Backspace', code: 'Backspace', mods: [] },
      { t: 'key', phase: 'up', key: 'Backspace', code: 'Backspace', mods: [] },
      { t: 'key', phase: 'down', key: 'Enter', code: 'Enter', mods: [] },
      { t: 'key', phase: 'up', key: 'Enter', code: 'Enter', mods: [] },
    ])
    expect(await field(page).inputValue()).toBe(' ')
    // «⇥ Tab» goes to the page's next field, the password: secure entry, the keyboard stays.
    await page.getByRole('button', { name: 'Tab' }).tap()
    await expect(field(page)).toHaveAttribute('type', 'password')
    await expect(field(page)).toHaveAttribute('autocomplete', 'off')
    await expect(field(page)).toBeFocused()
    expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])

    // «Hide»: down, the stick back, the key row's height back to the picture; a tap on the field raises it again.
    const typing = await rect(page.locator('canvas'))
    await page.getByRole('button', { name: 'Hide' }).tap()
    await expect(field(page)).not.toBeFocused()
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect(stick(page)).toBeVisible()
    // The picture re-fits to the taller area, keeping the point under its centre: it moves down by half the row.
    await expect.poll(async () => (await rect(page.locator('canvas'))).y).toBeGreaterThan(typing.y + 10)
    const pw = await pageAt(page, 0.3, 0.39)
    await page.touchscreen.tap(pw.x, pw.y)
    await expect(field(page)).toBeFocused()
    // A tap on the page outside any field: the module's blur takes the keyboard down.
    await page.waitForTimeout(400)
    const blank = await pageAt(page, 0.3, 0.6)
    const a = await rect(page.getByRole('application'))
    await page.touchscreen.tap(Math.max(a.x + 4, Math.min(blank.x, a.x + a.width - 100)), Math.min(blank.y, a.y + a.height - 8))
    await expect(field(page)).not.toBeFocused()
    await expect(page.getByRole('button', { name: 'Hide' })).toHaveCount(0)
    await csp.expectClean()
  })

  test('⌨ raises the keyboard by hand, and watch takes the stick, ⌨ and the keyboard away', async ({ page }) => {
    await open(page, VIEWER, 'live', '&live=watch')
    await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
    await expect(stick(page)).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Keyboard' })).toHaveCount(0)
    await page.getByRole('button', { name: 'Take control' }).tap()
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await page.getByRole('button', { name: 'Keyboard' }).tap()
    await expect(field(page)).toBeFocused()
    await expect(field(page)).toHaveAttribute('inputmode', 'text')
    await page.keyboard.type('a')
    await expect.poll(async () => (await wire(page)).filter((m) => m.t === 'text')).toEqual([{ t: 'text', text: 'a' }])
    await page.getByRole('button', { name: 'Done', exact: true }).tap()
    await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
    await expect(field(page)).not.toBeFocused()
    await expect(stick(page)).toHaveCount(0)
  })

  test.describe('on its side', () => {
    test.use({ viewport: { width: 844, height: 390 } })
    test('the keyboard takes the bottom of the screen: the viewer re-fits above it, folds the words and zooms the field again', async ({ page }) => {
      // A visual viewport the test shrinks as a phone's keyboard does (headless Chromium raises none).
      await page.addInitScript(() => {
        const vv = new EventTarget()
        let h = window.innerHeight
        Object.defineProperty(vv, 'height', { get: () => h })
        Object.defineProperty(vv, 'offsetTop', { get: () => 0 })
        Object.defineProperty(window, 'visualViewport', { get: () => vv })
        ;(window as unknown as { kbd: (n: number) => void }).kbd = (n: number) => {
          h = window.innerHeight - n
          vv.dispatchEvent(new Event('resize'))
        }
      })
      await open(page, VIEWER, 'live')
      await expect(page.locator('[data-live-state="live"]')).toBeVisible()
      await expect.poll(() => painted(page)).toBe(true)
      const email = await pageAt(page, 0.3, 0.295)
      await page.touchscreen.tap(email.x, email.y)
      await expect(field(page)).toBeFocused()
      await page.evaluate(() => (window as unknown as { kbd: (n: number) => void }).kbd(196))
      // The viewer is the part above the keyboard, the key row last; the words fold.
      await expect.poll(async () => {
        const b = await rect(page.getByRole('button', { name: 'Hide' }))
        return b.y + b.height
      }).toBeLessThanOrEqual(390 - 196)
      expect((await rect(page.locator('[data-live-state]'))).height).toBe(390 - 196)
      await expect(page.getByText(/^Your assistant says/)).toBeHidden()
      // The zoom the auto-pan chose on the taller area is chosen again for the small one: the cap, on so small a box.
      await expect.poll(async () => Number(await page.getByRole('application').getAttribute('data-zoom'))).toBe(4)
      const a = await rect(page.getByRole('application'))
      const f = await pageAt(page, 0.3, 0.295)
      expect(f.y).toBeGreaterThan(a.y)
      expect(f.y).toBeLessThan(a.y + a.height)
    })
  })

  test.describe('in Safari on an iPhone', () => {
    test.use({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 26_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.2 Mobile/15E148 Safari/604.1' })
    test('the first tap on a field shows «Type» by it, and its tap raises the keyboard', async ({ page }) => {
      await open(page, VIEWER, 'live')
      await expect(page.locator('[data-live-state="live"]')).toBeVisible()
      await expect.poll(() => painted(page)).toBe(true)
      const email = await pageAt(page, 0.3, 0.295)
      await page.touchscreen.tap(email.x, email.y)
      const chip = page.getByRole('button', { name: 'Type' })
      await expect(chip).toBeVisible()
      await expect(field(page)).not.toBeFocused()
      // By the field: just under it.
      const c = await rect(chip)
      expect(c.y).toBeGreaterThan(email.y)
      expect(c.y).toBeLessThan(email.y + 60)
      await chip.tap()
      await expect(field(page)).toBeFocused()
      await expect(field(page)).toHaveAttribute('inputmode', 'email')
      await expect(chip).toHaveCount(0)
    })
  })
})

// The address bar, «Paste», the rings and the notices (LIVE-SPEC), on a phone upright, against the mock module: it
// loads an address (refusing a «casino» host), answers a paste, and its agent clicks while the person watches.
test.describe('a phone: the address bar, «Paste», the rings and the notices', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, permissions: ['clipboard-read', 'clipboard-write'] })

  interface Wire { t: string; url?: string; text?: string; part?: number; parts?: number }
  const wire = (page: Page) => sent(page) as Promise<Wire[]>
  interface Ring { by: string; x: number; y: number; ring: boolean }
  /** watchRings records every ring the viewer draws (they live 400 ms): who, where on screen, and that it is a ring. */
  const watchRings = (page: Page) =>
    page.addInitScript(() => {
      const w = window as unknown as { __rings: Ring[] }
      w.__rings = []
      new MutationObserver((list) => {
        for (const m of list) {
          for (const n of m.addedNodes) {
            if (!(n instanceof HTMLElement)) continue
            for (const el of [n, ...n.querySelectorAll<HTMLElement>('[data-ripple]')]) {
              if (!el.dataset.ripple) continue
              const r = el.getBoundingClientRect()
              const cs = getComputedStyle(el)
              w.__rings.push({ by: el.dataset.ripple, x: r.left + r.width / 2, y: r.top + r.height / 2, ring: cs.borderTopWidth === '2px' && cs.backgroundColor === 'rgba(0, 0, 0, 0)' })
            }
          }
        }
      }).observe(document, { childList: true, subtree: true })
    })
  const rings = (page: Page) => page.evaluate(() => (window as unknown as { __rings: Ring[] }).__rings)
  const pageAt = async (page: Page, x: number, y: number) => {
    const c = await page.locator('canvas').boundingBox()
    if (!c) throw new Error('no layout')
    return { x: c.x + c.width * x, y: c.y + c.height * y }
  }

  test('the address: a tap edits the whole address, «Go» loads it, a refused one says so, ↻ reloads', async ({ page }) => {
    const csp = await guardCSP(page)
    await open(page, VIEWER, 'live')
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    const pill = page.getByRole('button', { name: /^Page address/ })
    await expect(pill).toHaveText(/shop\.example\.net$/)
    // Upright, the pill takes the place of the tile and the title; ✕, «Done» and the moon stay.
    await expect(page.getByText('Sklep Przykład — logowanie')).toBeHidden()
    await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeVisible()
    await pill.tap()
    const field = page.getByRole('textbox', { name: 'Page address' })
    await expect(field).toBeFocused()
    await expect(field).toHaveValue('https://shop.example.net/login?next=/cart')
    expect(await field.evaluate((f: HTMLInputElement) => [f.selectionStart, f.selectionEnd, f.value.length])).toEqual([0, 41, 41])
    await expect(field).toHaveAttribute('inputmode', 'url')
    await expect(field).toHaveAttribute('enterkeyhint', 'go')
    await field.fill('4pda.to')
    await field.press('Enter')
    await expect.poll(async () => (await wire(page)).filter((m) => m.t === 'navigate')).toEqual([{ t: 'navigate', url: '4pda.to' }])
    await expect(field).toHaveCount(0)
    await expect(pill).toHaveText(/4pda\.to$/)

    await pill.tap()
    await field.fill('casino-royal.example')
    await field.press('Enter')
    await expect(page.getByRole('status').filter({ hasText: 'This address is closed to the browser' })).toBeVisible()
    await expect(pill).toHaveText(/4pda\.to$/)
    await pill.tap()
    await field.fill('unreachable.example')
    await field.press('Enter')
    await expect(page.getByRole('status').filter({ hasText: 'The page didn’t open' })).toBeVisible()

    // A deceptive subdomain: the host is cut at its start, so the domain that owns it shows whole.
    await pill.tap()
    await field.fill('paypal.com.secure-login.account-check.evil.example')
    await field.press('Enter')
    const host = page.locator('[data-host]')
    await expect(host).toHaveText('paypal.com.secure-login.account-check.evil.example')
    const shown = await host.evaluate((el) => {
      const box = el.getBoundingClientRect()
      const text = el.querySelector('bdi')?.firstChild as Text
      const at = (i: number) => {
        const r = document.createRange()
        r.setStart(text, i)
        r.setEnd(text, i + 1)
        const b = r.getBoundingClientRect()
        return b.left >= box.left - 0.5 && b.right <= box.right + 0.5
      }
      return { first: at(0), last: at(text.length - 1), cut: el.scrollWidth > el.clientWidth }
    })
    expect(shown).toEqual({ first: false, last: true, cut: true })
    // Upright, the state shows as a dot leading the pill.
    await expect(page.getByRole('img', { name: 'Connected' })).toBeVisible()

    // Esc goes back with nothing sent.
    const n = (await wire(page)).length
    await pill.tap()
    await field.press('Escape')
    await expect(field).toHaveCount(0)
    await page.getByRole('button', { name: 'Reload page' }).tap()
    await expect.poll(async () => (await wire(page)).slice(n)).toEqual([{ t: 'reload' }])
    expect((await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze()).violations.map((v) => v.id)).toEqual([])
    await csp.expectClean()
  })

  test('«Paste» above ⌨ sends the phone’s clipboard as one paste; with no field it says to tap one', async ({ page }) => {
    const csp = await guardCSP(page)
    await open(page, VIEWER, 'live')
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    const text = 'Всем привет! Полгода хожу с Pixel 9.\n'.repeat(80)
    await page.evaluate((t) => navigator.clipboard.writeText(t), text)
    const paste = page.getByRole('button', { name: 'Paste' })
    const kbd = page.getByRole('button', { name: 'Keyboard' })
    const p = await paste.boundingBox()
    const k = await kbd.boundingBox()
    if (!p || !k) throw new Error('no layout')
    // Right above ⌨, the same round button.
    expect(p.y + p.height).toBeLessThan(k.y)
    expect(k.y - (p.y + p.height)).toBeLessThanOrEqual(16)
    expect(Math.abs(p.x - k.x)).toBeLessThan(1)
    expect(p.width).toBe(44)

    // No field focused: the module says so.
    await paste.tap()
    await expect.poll(async () => (await wire(page)).filter((m) => m.t === 'paste')).toEqual([{ t: 'paste', text, part: 1, parts: 1 }])
    await expect(page.getByRole('status').filter({ hasText: 'No field to paste into — tap a field' })).toBeVisible()

    // Into the e-mail field, with the keyboard up: «Paste» on the key row, between «Tab» and «Hide»; it goes in whole.
    const email = await pageAt(page, 0.3, 0.295)
    await page.touchscreen.tap(email.x, email.y)
    await expect(page.getByLabel('Typing into the page')).toBeFocused()
    const row = page.getByRole('button', { name: 'Paste' })
    await expect(row).toHaveCount(1)
    const [tab, mid, hide] = await Promise.all([page.getByRole('button', { name: 'Tab' }).boundingBox(), row.boundingBox(), page.getByRole('button', { name: 'Hide' }).boundingBox()])
    if (!tab || !mid || !hide) throw new Error('no layout')
    expect(tab.x + tab.width).toBeLessThan(mid.x)
    expect(mid.x + mid.width).toBeLessThan(hide.x)
    await page.evaluate(() => navigator.clipboard.writeText('alice@example.net'))
    await row.tap()
    await expect.poll(async () => (await wire(page)).filter((m) => m.t === 'paste').at(-1)).toEqual({ t: 'paste', text: 'alice@example.net', part: 1, parts: 1 })
    // The keyboard stays.
    await expect(page.getByLabel('Typing into the page')).toBeFocused()
    await csp.expectClean()
  })

  test('a ring at the person’s tap where the click lands, and the agent’s rings in watch, orange; watch has no editing and no «Paste»', async ({ page }) => {
    await watchRings(page)
    await open(page, VIEWER, 'live', '&live=watch')
    await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    // Watch: the domain read-only, nothing to edit, no ↻, no «Paste».
    await expect(page.locator('[data-address="read"]')).toHaveText(/shop\.example\.net$/)
    await expect(page.getByRole('button', { name: /^Page address/ })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Reload page' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Paste' })).toHaveCount(0)
    // The agent clicks the captcha: orange rings where its taps say.
    await expect.poll(async () => (await rings(page)).filter((r) => r.by === 'agent').length, { timeout: 5000 }).toBeGreaterThan(0)
    const a = (await rings(page)).find((r) => r.by === 'agent')
    const at = await pageAt(page, 0.682, 0.36)
    expect(a?.ring).toBe(true)
    expect(Math.abs((a?.x ?? 0) - at.x)).toBeLessThan(2)
    expect(Math.abs((a?.y ?? 0) - at.y)).toBeLessThan(2)
    // A tap in watch is no click: no ring of the person's.
    const blank = await pageAt(page, 0.3, 0.6)
    await page.touchscreen.tap(blank.x, blank.y)
    await page.waitForTimeout(500)
    expect((await rings(page)).filter((r) => r.by === 'person')).toEqual([])

    // In control the person's tap draws its ring where the click goes.
    await page.getByRole('button', { name: 'Take control' }).tap()
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect(page.getByRole('button', { name: /^Page address/ })).toBeVisible()
    const n = (await sent(page)).length
    const p = await pageAt(page, 0.3, 0.6)
    await page.touchscreen.tap(p.x, p.y)
    await expect.poll(async () => (await rings(page)).filter((r) => r.by === 'person').length).toBe(1)
    const ring = (await rings(page)).find((r) => r.by === 'person')
    expect(ring?.ring).toBe(true)
    expect(Math.abs((ring?.x ?? 0) - p.x)).toBeLessThan(2)
    expect(Math.abs((ring?.y ?? 0) - p.y)).toBeLessThan(2)
    const up = (await sent(page)).slice(n).find((m) => (m as { phase?: string }).phase === 'up') as unknown as { x: number; y: number }
    expect(up.x).toBeCloseTo(0.3, 2)
    expect(up.y).toBeCloseTo(0.6, 2)
  })
})

test('pictures of the address bar, «Вставить», the rings and a notice on a phone, dark (FH_SHOTS_DIR)', async ({ browser }) => {
  const dir = process.env.FH_SHOTS_DIR
  test.skip(!dir, 'set FH_SHOTS_DIR to save pictures')
  for (const [side, viewport] of [
    ['p', { width: 390, height: 844 }],
    ['l', { width: 844, height: 390 }],
  ] as const) {
    const ctx = await browser.newContext({ viewport, hasTouch: true, deviceScaleFactor: 2, locale: 'ru-RU', timezoneId: 'Europe/Warsaw', colorScheme: 'dark' })
    await ctx.grantPermissions(['clipboard-read', 'clipboard-write'])
    await ctx.addInitScript(() => {
      localStorage.setItem('fh.theme', 'dark')
      localStorage.setItem('fh.lang', 'ru')
      // A ring stays mid-way (150 ms of its 350) for the picture: its 400 ms removal never comes.
      const st = window.setTimeout.bind(window)
      window.setTimeout = ((fn: TimerHandler, ms?: number, ...a: unknown[]) => (ms === 400 ? 0 : st(fn, ms, ...a))) as typeof window.setTimeout
      new MutationObserver(() => {
        for (const el of document.querySelectorAll<HTMLElement>('[data-ripple]')) {
          el.style.animationDelay = '-150ms'
          el.style.animationPlayState = 'paused'
        }
      }).observe(document, { childList: true, subtree: true })
    })
    const page = await ctx.newPage()
    const shot = async (name: string) => {
      await page.waitForTimeout(500)
      await page.screenshot({ path: `${dir}/W-${side}-${name}.png` })
    }
    const at = async (x: number, y: number) => {
      const c = await page.locator('canvas').boundingBox()
      if (!c) throw new Error('no layout')
      return { x: c.x + c.width * x, y: c.y + c.height * y }
    }

    // Control: the pill with ↻, «Вставить» above ⌨, and the person's ring on a captcha tile.
    await open(page, VIEWER, 'live')
    await expect(page.locator('[data-live-state="live"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    const tile = await at(0.682, 0.36)
    await page.touchscreen.tap(tile.x, tile.y)
    await expect(page.locator('[data-ripple="person"]')).toHaveCount(1)
    await shot('1-control')

    // Editing the address (the ring is gone by now: the picture's hold on it ends).
    await page.evaluate(() => document.querySelectorAll<HTMLElement>('[data-ripple]').forEach((el) => (el.style.display = 'none')))
    await page.getByRole('button', { name: /^Адрес страницы/ }).tap()
    await expect(page.getByRole('textbox', { name: 'Адрес страницы' })).toBeFocused()
    await shot('2-edit')

    // A refused address: the notice over the picture.
    await page.getByRole('textbox', { name: 'Адрес страницы' }).fill('casino-royal.example')
    await page.getByRole('textbox', { name: 'Адрес страницы' }).press('Enter')
    await expect(page.getByText('Этот адрес закрыт для браузера')).toBeVisible()
    await shot('6-refused')

    // The keyboard up: «Вставить» on the key row (once the notice has gone).
    await expect(page.getByText('Этот адрес закрыт для браузера')).toBeHidden({ timeout: 6000 })
    const email = await at(0.3, 0.295)
    await page.touchscreen.tap(email.x, email.y)
    await expect(page.getByLabel('Ввод на страницу')).toBeFocused()
    await expect(page.getByRole('button', { name: 'Скрыть' })).toBeVisible()
    await shot('3-keyboard')

    // A hand-off: control with the hub's line, the pill with ↻.
    await open(page, VIEWER, 'live', '&live=handoff')
    await expect(page.getByText('Ассистент просит вас вмешаться')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    await shot('4-handoff')

    // Watch: the domain read-only, and the agent's orange ring.
    await open(page, VIEWER, 'live', '&live=watch')
    await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
    await expect.poll(() => painted(page)).toBe(true)
    await expect(page.locator('[data-ripple="agent"]').first()).toBeAttached({ timeout: 5000 })
    await page.evaluate(() => document.querySelectorAll<HTMLElement>('[data-ripple="agent"]').forEach((el, i, all) => i < all.length - 1 && (el.style.display = 'none')))
    await shot('5-watch-agent')
    await ctx.close()
  }
})
