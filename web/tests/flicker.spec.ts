// «Screen = one frame» as a browser test on the mock build: every screen of the flicker audit (31.12.2026)
// opens whole. Every animation frame the page records what is drawn: the path, and per the last <main> its
// title, skeletons, controls and text; the nav bar's text; the tab bar's labels. After a tap, the screen it opens must
// be drawn at once:
// - no layout shift at all (also none within 500 ms of the tap, which CLS itself ignores);
// - no skeleton that lives less than 300 ms;
// - no title, nav-bar or tab-bar text that changes after it first showed, and no control that appears after the content;
// - no button dimmed while an action runs, and no skeleton in a form sheet that opened in time.
// The same runs on the slow mock (`?slow=1`, answers in about 1.2 s), where the skeleton path is taken.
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
      const f = {
        t: performance.now(),
        path: location.pathname,
        h1: last?.querySelector('h1')?.textContent?.trim() ?? '',
        hdr: [...document.querySelectorAll('header')].pop()?.textContent?.replace(/\s+/g, ' ').trim() ?? '',
        tabs: navs.map((n) => n.textContent?.trim()).join('|'),
        sk: document.querySelectorAll('.fh-skeleton').length,
        ctl: last ? last.querySelectorAll('button,a[href],input,textarea').length : 0,
        len: last?.textContent?.length ?? 0,
        struct: '',
      }
      f.struct = `${m.length}|${f.path}|${f.h1}|${f.hdr}|${f.tabs}|${f.sk}|${f.ctl}|${f.len}`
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
  // The tab bar never changes once drawn.
  for (const f of screen.filter((x) => x.tabs)) expect(f.tabs, 'the tab bar changed after it was drawn').toBe(screen.find((x) => x.tabs)?.tabs)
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

const P = 'tabs-polish'
const ROW = '/tab/chores/logins/login-mail'

for (const speed of ['fast', 'slow'] as const) {
  const slow = speed === 'slow' ? '&slow=1' : ''
  // The slow mock answers about 6 times later: the screens take the skeleton path.
  const settle = speed === 'slow' ? 3500 : 1500

  test.describe(`whole screens (${speed})`, () => {
    test.use({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, colorScheme: 'dark' })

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

    test('the form sheet opens with its fields', async ({ page }) => {
      await list(page)
      await visibleClick(page, `a[href="${ROW}"]`)
      const edit = page.getByRole('button', { name: 'Edit', exact: true })
      await expect(edit).toBeVisible()
      await page.waitForTimeout(settle)
      const r = await record(page, () => edit.click(), settle)
      expect(shiftOf(r), 'a layout shift after the tap').toBe(0)
      const withSheet = r.frames.filter((f) => f.sk > 0)
      if (speed === 'fast') expect(withSheet.length, 'the sheet showed a skeleton').toBe(0)
      await expect(page.getByRole('dialog')).toBeVisible()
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
    })
  })
}
