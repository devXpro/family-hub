// «Screen = one frame» as a browser test on the mock build: every screen of the flicker audit (31.12.2026)
// opens whole. Every animation frame the page records what is drawn: the path, and per the last <main> its
// title, skeletons, controls and text; the nav bar's text; the tab bar's labels. After a tap, the screen it opens must
// be drawn at once:
// - no layout shift at all (also none within 500 ms of the tap, which CLS itself ignores);
// - no skeleton that lives less than 300 ms;
// - no title, nav-bar or tab-bar text that changes after it first showed, and no control that appears after the content;
// - no button dimmed while an action runs; a form's sheet opens with its own title, its fields and its final height;
// - no empty frame between two screens (after the sign-in too), and the tab bar never leaves its place;
// - the icons of a screen's tiles all come in one frame.
// The same runs on the slow mock (`?slow=1`, answers in about 1.2 s), where the skeleton path is taken. The browser is a
// phone's (isMobile): its viewport follows a document that gets wider, which a desktop window does not show.
import { expect, test, type Page } from '@playwright/test'
import { open } from './helpers'

interface Frame {
  t: number
  path: string
  h1: string
  hdr: string
  tabs: string
  sk: number
  ctl: number
  len: number
  /** tiles that wait for their icon, and pictures drawn */
  wait: number
  pics: number
  /** the tab bar's distance from the bottom of the viewport */
  bar: number
  /** the open sheet: its title and its height */
  dlg: string
  /** spinners in the page's header or content */
  spin: number
  struct: string
}

interface Shift {
  t: number
  v: number
}

async function startSampler(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __f: Frame[]; __shift: Shift[] }
    w.__f = []
    w.__shift = []
    new PerformanceObserver((l) => {
      for (const e of l.getEntries() as unknown as Shift[] & { startTime: number; value: number }[]) w.__shift.push({ t: e.startTime, v: e.value })
    }).observe({ type: 'layout-shift', buffered: true })
    const loop = () => {
      const m = [...document.querySelectorAll('main')]
      const last = m[m.length - 1]
      const navs = [...document.querySelectorAll('nav')]
      const bar = navs.map((n) => n.getBoundingClientRect()).find((r) => r.height > 0 && r.width > 0)
      const dialog = [...document.querySelectorAll<HTMLDialogElement>('dialog[open]')].pop()
      const f = {
        t: performance.now(),
        path: location.pathname,
        h1: last?.querySelector('h1')?.textContent?.trim() ?? '',
        hdr: [...document.querySelectorAll('header')].pop()?.textContent?.replace(/\s+/g, ' ').trim() ?? '',
        tabs: navs.map((n) => n.textContent?.trim()).join('|'),
        sk: document.querySelectorAll('.fh-skeleton').length,
        ctl: last ? last.querySelectorAll('button,a[href],input,textarea').length : 0,
        len: last?.textContent?.length ?? 0,
        wait: document.querySelectorAll('main [data-tile="loading"]').length,
        pics: [...document.querySelectorAll<HTMLImageElement>('main img')].filter((i) => i.complete && i.naturalWidth > 0).length,
        bar: bar ? Math.round(bar.bottom - window.innerHeight) : 0,
        dlg: dialog ? `${dialog.querySelector('h1,h2')?.textContent?.trim() ?? ''}|${dialog.offsetHeight}` : '',
        spin: document.querySelectorAll('header .fh-spinner, main .fh-spinner').length,
        struct: '',
      }
      f.struct = [m.length, f.path, f.h1, f.hdr, f.tabs, f.sk, f.ctl, f.len, f.wait, f.pics, f.bar, f.dlg, f.spin].join('|')
      const p = w.__f[w.__f.length - 1]
      if (!p || p.struct !== f.struct) w.__f.push(f)
      requestAnimationFrame(loop)
    }
    requestAnimationFrame(loop)
  })
}

interface Recording {
  frames: Frame[]
  shifts: Shift[]
}

/** record runs `act`, waits until the screen settles, and returns the frames drawn and the shifts since. */
async function record(page: Page, act: () => Promise<unknown>, settleMs: number): Promise<Recording> {
  const t0 = await page.evaluate(() => {
    const w = window as unknown as { __f?: Frame[]; __shift?: Shift[] }
    w.__f = []
    w.__shift = []
    return performance.now()
  }).catch(() => 0)
  await act()
  await page.waitForTimeout(settleMs)
  return page.evaluate((t) => {
    const w = window as unknown as { __f: Frame[]; __shift: Shift[] }
    return { frames: w.__f.filter((f) => f.t >= t), shifts: w.__shift.filter((s) => s.t >= t) }
  }, t0)
}

const shiftOf = (r: Recording) => r.shifts.reduce((a, s) => a + s.v, 0)

/** empty is a frame with nothing of a screen on it: no content and no placeholder. */
const empty = (f: Frame) => f.len === 0 && f.sk === 0

/** expectWhole checks the screen at `path` (the frames once the URL is there): drawn once, whole. */
function expectWhole(r: Recording, path: string, { stable = true }: { stable?: boolean } = {}) {
  expect(shiftOf(r), 'a layout shift after the tap').toBe(0)
  // The new screen: the frames at its path, less those that still show the old screen (the URL changes a frame
  // before React commits the new screen).
  const first = r.frames.findIndex((f) => f.path === path)
  expect(first, `no frame of ${path}`).toBeGreaterThanOrEqual(0)
  const before = r.frames[first - 1]
  const same = (f: Frame) => !!before && f.h1 === before.h1 && f.hdr === before.hdr && f.sk === before.sk && f.ctl === before.ctl && f.len === before.len
  let from = first
  while (from < r.frames.length && same(r.frames[from])) from++
  const screen = r.frames.slice(from).filter((f) => f.path === path)
  expect(screen.length, `no frame of ${path}`).toBeGreaterThan(0)
  // A skeleton may stand in, but then for 300 ms at least, and only before the content.
  for (let i = 0; i < screen.length; i++) {
    if (screen[i].sk === 0 || (i > 0 && screen[i - 1].sk > 0)) continue
    const end = screen.findIndex((f, j) => j > i && f.sk === 0)
    if (end > 0) expect(screen[end].t - screen[i].t, 'a skeleton that flashes').toBeGreaterThanOrEqual(290)
  }
  const content = screen.filter((f) => f.sk === 0 && f.len > 0)
  expect(content.length, `no content on ${path}`).toBeGreaterThan(0)
  // The tab bar never changes once drawn, and never leaves the bottom of the screen.
  for (const f of screen.filter((x) => x.tabs)) {
    expect(f.tabs, 'the tab bar changed after it was drawn').toBe(screen.find((x) => x.tabs)?.tabs)
    expect(f.bar, 'the tab bar left its place').toBe(0)
  }
  // Nothing empty once something of the screen was drawn.
  const drawn = screen.findIndex((f) => !empty(f))
  expect(screen.slice(drawn).some(empty), 'an empty frame after the screen was drawn').toBe(false)
  // The tiles' icons: there from the start, or all of them in one frame.
  const icons = [...new Set(content.map((f) => `${f.wait} waiting, ${f.pics} drawn`))]
  expect(icons.length, `icons one by one: ${icons.join(' → ')}`).toBeLessThanOrEqual(content[0].wait > 0 ? 2 : 1)
  if (!stable) return
  // Once the content is there, its title, its nav bar and its controls never change again.
  for (const f of content) {
    expect(f.h1, 'the title changed after it was drawn').toBe(content[0].h1)
    expect(f.hdr, 'the nav bar changed after it was drawn').toBe(content[0].hdr)
    expect(f.ctl, 'a control appeared after the content').toBe(content[0].ctl)
  }
}

/** visibleClick clicks the first visible match (the tab bar and the sidebar both hold a tab's link). */
const visibleClick = (page: Page, sel: string) => page.locator(sel).locator('visible=true').first().click()

/** minOpacity samples the lowest opacity of the page's buttons for `ms`, every frame. */
const minOpacity = (page: Page, ms: number) =>
  page.evaluate(
    (ms) =>
      new Promise<number>((resolve) => {
        let min = 1
        const end = performance.now() + ms
        const loop = () => {
          for (const b of document.querySelectorAll('main button')) min = Math.min(min, +getComputedStyle(b).opacity)
          if (performance.now() < end) requestAnimationFrame(loop)
          else resolve(min)
        }
        requestAnimationFrame(loop)
      }),
    ms,
  )

// Each test has a browser context of its own, so they can share the workers.
test.describe.configure({ mode: 'parallel' })

const P = 'tabs-polish'
const ROW = '/tab/chores/logins/login-mail'

for (const speed of ['fast', 'slow'] as const) {
  const slow = speed === 'slow' ? '&slow=1' : ''
  // The slow mock answers about 6 times later: the screens take the skeleton path.
  const settle = speed === 'slow' ? 3500 : 1500

  test.describe(`whole screens (${speed})`, () => {
    test.use({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true, colorScheme: 'dark' })

    /** list opens the module tab of the scenario and waits until it is drawn. */
    async function list(page: Page, scenario = P) {
      await open(page, '/tab/chores', scenario, slow)
      await expect(page.getByRole('heading', { level: 1, name: 'Reminders' })).toBeVisible()
      await page.waitForTimeout(settle)
    }

    test.beforeEach(async ({ page }) => {
      await startSampler(page)
    })

    test("a row's page opens whole (the first one)", async ({ page }) => {
      await list(page)
      expectWhole(await record(page, () => visibleClick(page, `a[href="${ROW}"]`), settle), ROW)
    })

    test("a row's page opens whole (another one, the code loaded)", async ({ page }) => {
      await list(page)
      await visibleClick(page, 'a[href="/tab/chores/logins/login-shop"]')
      await expect(page).toHaveURL(/login-shop$/)
      await page.waitForTimeout(settle)
      await page.goBack()
      await page.waitForTimeout(settle)
      expectWhole(await record(page, () => visibleClick(page, `a[href="${ROW}"]`), settle), ROW)
    })

    test("a row's page opens whole (again, from the cache)", async ({ page }) => {
      await list(page)
      await visibleClick(page, `a[href="${ROW}"]`)
      await expect(page).toHaveURL(/login-mail$/)
      await page.waitForTimeout(settle)
      await page.goBack()
      await page.waitForTimeout(settle)
      const r = await record(page, () => visibleClick(page, `a[href="${ROW}"]`), settle)
      expectWhole(r, ROW)
      expect(r.frames.some((f) => f.sk > 0), 'a cached page showed a skeleton').toBe(false)
    })

    test('back to the list is whole', async ({ page }) => {
      await list(page)
      await visibleClick(page, `a[href="${ROW}"]`)
      await expect(page).toHaveURL(/login-mail$/)
      await page.waitForTimeout(settle)
      const r = await record(page, () => visibleClick(page, 'header button[aria-label^="Back"]'), settle)
      expectWhole(r, '/tab/chores')
      expect(r.frames.some((f) => f.sk > 0), 'the cached list showed a skeleton').toBe(false)
    })

    test("a section's page opens whole", async ({ page }) => {
      await list(page)
      expectWhole(await record(page, () => visibleClick(page, 'a[href="/tab/chores/section/logins"]'), settle), '/tab/chores/section/logins')
    })

    test('a module tab opens whole from Services', async ({ page }) => {
      await open(page, '/connect', P, slow)
      await expect(page.getByRole('heading', { level: 1, name: 'Services' })).toBeVisible()
      await page.waitForTimeout(settle)
      expectWhole(await record(page, () => visibleClick(page, 'a[href="/tab/chores"]'), settle), '/tab/chores')
    })

    test('a tab with an attention card opens whole from Services', async ({ page }) => {
      await open(page, '/connect', 'generic', slow)
      await expect(page.getByRole('heading', { level: 1, name: 'Services' })).toBeVisible()
      await page.waitForTimeout(settle)
      const r = await record(page, () => visibleClick(page, 'a[href="/tab/browser"], a[href="/module/browser"]'), settle)
      expectWhole(r, r.frames[r.frames.length - 1].path)
    })

    test('Services opens whole, with no cascade and nothing that moves in later', async ({ page }) => {
      await list(page)
      expectWhole(await record(page, () => visibleClick(page, 'a[href="/connect"]'), settle * 2), '/connect', { stable: false })
    })

    test('Services tapped at once, before anything of it was read, is whole too', async ({ page }) => {
      await open(page, '/tab/chores', P, slow)
      await expect(page.getByRole('heading', { level: 1, name: 'Reminders' })).toBeVisible()
      expectWhole(await record(page, () => visibleClick(page, 'a[href="/connect"]'), settle * 2), '/connect', { stable: false })
    })

    test('a link to a card of Services opens at the card from the first frame, also after an earlier visit', async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 440 })
      await open(page, '/connect', 'trouble', slow)
      await expect(page.getByRole('region', { name: 'School diary' })).toBeVisible()
      await page.waitForTimeout(settle)
      await page.goto('about:blank')
      // A phone's processor: the router's own work then ends long after the page is drawn.
      const cdp = await page.context().newCDPSession(page)
      await cdp.send('Emulation.setCPUThrottlingRate', { rate: 4 })
      // Where the page is in each painted frame: a resize observer runs after every callback of the frame, right before
      // the paint, so the probe's size changes once a frame.
      await page.addInitScript(() => {
        const w = window as unknown as { __y: number[] }
        w.__y = []
        const probe = document.createElement('div')
        probe.style.cssText = 'position:fixed;width:1px;height:1px;visibility:hidden'
        new ResizeObserver(() => {
          if (document.querySelector('main [data-resource]')) w.__y.push(Math.round(window.scrollY))
        }).observe(probe)
        const loop = () => {
          if (!probe.isConnected) document.documentElement?.append(probe)
          probe.style.width = probe.style.width === '1px' ? '2px' : '1px'
          requestAnimationFrame(loop)
        }
        requestAnimationFrame(loop)
      })
      await open(page, '/connect#school', 'trouble', slow)
      await page.waitForTimeout(settle * 3)
      const y = await page.evaluate(() => (window as unknown as { __y: number[] }).__y)
      expect([...new Set(y)], 'the page moved after it was drawn').toHaveLength(1)
      const top = (await page.getByRole('region', { name: 'School diary' }).boundingBox())?.y ?? -1
      expect(top).toBeGreaterThanOrEqual(44)
      expect(top).toBeLessThan(120)
    })

    test('a module that is not in the tab bar opens whole from Services, and the bar stays', async ({ page }) => {
      await open(page, '/connect', 'tabs-unpinned', slow)
      await expect(page.getByRole('heading', { level: 1, name: 'Services' })).toBeVisible()
      await page.waitForTimeout(settle)
      await page.locator('[data-resource="chores"] button[aria-expanded]').first().click()
      await expect(page.locator('a[href="/module/chores"]').first()).toBeVisible()
      await page.waitForTimeout(700)
      expectWhole(await record(page, () => visibleClick(page, 'a[href="/module/chores"]'), settle), '/module/chores')
    })

    test('the form sheet opens with its fields', async ({ page }) => {
      await list(page)
      await visibleClick(page, `a[href="${ROW}"]`)
      const edit = page.getByRole('button', { name: 'Edit', exact: true })
      await expect(edit).toBeVisible()
      await page.waitForTimeout(settle)
      const r = await record(page, () => edit.click(), settle)
      expect(shiftOf(r), 'a layout shift after the tap').toBe(0)
      // The page waits for the form, its button spinning when that takes long; the sheet comes whole.
      expect(r.frames.some((f) => f.sk > 0), 'a skeleton for the form').toBe(false)
      expect([...new Set(r.frames.filter((f) => f.dlg).map((f) => f.dlg))], 'the sheet changed its title or its height').toHaveLength(1)
      if (speed === 'slow') expect(r.frames.some((f) => !f.dlg && f.spin > 0), 'nothing said the form is on its way').toBe(true)
      await expect(page.getByRole('dialog')).toBeVisible()
    })

    test('a form from the list’s own «+» opens whole', async ({ page }) => {
      await list(page)
      const add = page.locator('main button[aria-label]').locator('visible=true').first()
      await expect(add).toBeVisible()
      const r = await record(page, () => add.click(), settle)
      expect(shiftOf(r), 'a layout shift after the tap').toBe(0)
      expect(r.frames.some((f) => f.sk > 0), 'a skeleton for the form').toBe(false)
      expect([...new Set(r.frames.filter((f) => f.dlg).map((f) => f.dlg))], 'the sheet changed its title or its height').toHaveLength(1)
    })

    test('a link to a row that is gone leads to its list, with no page on the way', async ({ page }) => {
      await list(page)
      // A slow processor spreads the way out over several frames.
      await (await page.context().newCDPSession(page)).send('Emulation.setCPUThrottlingRate', { rate: 4 })
      const r = await record(
        page,
        () =>
          page.evaluate(() => {
            history.pushState(null, '', '/tab/chores/logins/nobody')
            dispatchEvent(new PopStateEvent('popstate'))
          }),
        settle,
      )
      expect(r.frames[r.frames.length - 1].path).toBe('/tab/chores')
      expect(r.frames.some(empty), 'an empty frame').toBe(false)
      if (speed === 'fast') expect(r.frames.some((f) => f.sk > 0), 'a skeleton of the page that is gone').toBe(false)
    })

    test("an action keeps the page's buttons as they are", async ({ page }) => {
      await list(page)
      await visibleClick(page, `a[href="${ROW}"]`)
      const rename = page.getByRole('button', { name: 'Rename' })
      await expect(rename).toBeVisible()
      await page.waitForTimeout(settle)
      const dimmed = minOpacity(page, speed === 'slow' ? 2000 : 700)
      const r = await record(page, () => rename.click(), settle)
      expect(await dimmed, 'buttons dimmed while the action ran').toBe(1)
      expect(shiftOf(r), 'a layout shift after the action').toBe(0)
      expect(r.frames.some((f) => f.sk > 0), 'the page showed a skeleton after the action').toBe(false)
    })

    test("an action from a row's «…» changes the list in one step, with no shift", async ({ page }) => {
      await list(page, 'tabs-pages')
      await visibleClick(page, 'button[aria-label="Actions for Buy milk"]')
      await page.waitForTimeout(700)
      const r = await record(page, () => page.locator('dialog[open] button').filter({ hasText: 'Done' }).first().click(), settle)
      expect(shiftOf(r), 'a layout shift after the action').toBe(0)
      expect(r.frames.some((f) => f.sk > 0), 'the list showed a skeleton after the action').toBe(false)
    })

    test('a cold load of a tab draws the shell once, in its final order', async ({ page }) => {
      const r = await record(page, () => open(page, '/tab/chores', P, slow), settle * 2)
      expectWhole(r, '/tab/chores')
    })

    test("a cold deep link to a row's page is whole", async ({ page }) => {
      const r = await record(page, () => open(page, ROW, P, slow), settle * 2)
      expectWhole(r, ROW)
    })

    test('after the sign-in the landing screen is whole', async ({ page }) => {
      await open(page, '/login', 'signed-out', slow)
      const sign = page.getByRole('button', { name: 'Sign in' })
      await expect(sign).toBeVisible()
      await page.waitForTimeout(settle)
      const r = await record(page, () => sign.click(), settle * 3)
      const landed = r.frames[r.frames.length - 1].path
      expect(landed).not.toBe('/login')
      expectWhole(r, landed, { stable: false })
      // The sign-in page stays, its button waiting, until the next screen is there.
      expect(r.frames.some(empty), 'an empty frame after the sign-in').toBe(false)
      expect(r.frames.some((f) => f.sk > 0), 'a skeleton after the sign-in').toBe(false)
    })

    test('after the sign-in a module tab is whole', async ({ page }) => {
      await list(page)
      await page.evaluate(() => fetch('/api/auth/logout', { method: 'POST', headers: { 'X-Family-Hub': '1', 'Content-Type': 'application/json' }, body: '{}' }))
      await page.goto('/login')
      const sign = page.getByRole('button', { name: 'Sign in' })
      await expect(sign).toBeVisible()
      await page.waitForTimeout(settle)
      const r = await record(page, () => sign.click(), settle * 3)
      expectWhole(r, '/tab/chores')
      expect(r.frames.some(empty), 'an empty frame after the sign-in').toBe(false)
      expect(r.frames.some((f) => f.sk > 0), 'a skeleton after the sign-in').toBe(false)
    })
  })
}
