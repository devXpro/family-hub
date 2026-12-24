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
      // The line and the field take their room: a lower area, and the whole frame fits it again, centred.
      await expect.poll(async () => (await rect(area(page))).height).toBeLessThan(watchArea.height - 20)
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
      await expect.poll(async () => (await rect(area(page))).height).toBeLessThan(watchArea.height - 20)
      await expect.poll(async () => (await centre()).y).toBeCloseTo(p0.y, 2)
      expect((await centre()).x).toBeCloseTo(p0.x, 2)
      await expect(frame(page)).toHaveAttribute('data-zoom', zoom)
      await expectFills(page)
      // A tap at the centre is that point of the page.
      const a1 = await rect(area(page))
      await expectTapAt(page, { x: a1.x + a1.width / 2, y: a1.y + a1.height / 2 }, p0)

      // «Done»: back to watch, the area grows back; the same zoom, the same point under the centre.
      await page.getByRole('button', { name: 'Done', exact: true }).tap()
      await expect(page.locator('[data-live-state="watching"]')).toBeVisible()
      await expect.poll(async () => (await rect(area(page))).height).toBeGreaterThan(a1.height + 20)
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
