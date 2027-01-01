// «Screen = one frame» on EVERY page of the web app (docs/DESIGN.md §4.1), with a hub whose endpoints each take their own
// time (`?uneven=1`, src/mocks/uneven.ts: 80 to 1100 ms), so two parts of one page never arrive together. Where
// flicker.spec.ts follows the module screens and Services in detail, this is the same one check over the list of all
// routes: once anything of a page is drawn, nothing of it is added, taken away or moved. Each page is opened by a tap
// from its parent and cold by its address.
//
// What counts as drawn is what the person can see: every text, picture, field and switch with its place, without what is
// transparent (so an entrance that fades blocks in one by one is pieces too). Numbers are compared as numbers of any
// value: a clock that ticks is no piece, a count that appears is one.
import { expect, test, type Page } from '@playwright/test'
import { open } from './helpers'

interface Drawn {
  t: number
  path: string
  h1: string
  /** still placeholders, and tiles that wait for their icon */
  sk: number
  wait: number
  /** "region|text|y" of everything visible: M the page, H its nav bar, N the tab bar or sidebar, D the top dialog */
  items: string[]
}

/** A page that starts a read it has not named says so (src/App.tsx, the mock build). */
const unnamed: string[] = []

async function film(page: Page) {
  unnamed.length = 0
  page.on('console', (m) => m.text().startsWith('unnamed read') && unnamed.push(m.text()))
  await page.addInitScript(() => {
    const w = window as unknown as { __d: Drawn[] }
    w.__d = []
    let last = ''
    const loop = () => {
      const dialogs = [...document.querySelectorAll('dialog[open]')]
      const top = dialogs[dialogs.length - 1]
      const items: { r: string; s: string; y: number }[] = []
      const put = (el: Element, s: string) => {
        if (!el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return
        const b = el.getBoundingClientRect()
        if (b.width === 0 || b.height === 0) return
        const d = el.closest('dialog[open]')
        const r = d ? (d === top ? 'D' : '') : el.closest('nav,aside') ? 'N' : el.closest('header') ? 'H' : el.closest('main,footer') ? 'M' : ''
        if (r) items.push({ r, s: s.replace(/\d+/g, '#'), y: Math.round(b.top + (r === 'M' ? scrollY : 0)) })
      }
      const words = document.createTreeWalker(document.body ?? document, NodeFilter.SHOW_TEXT)
      for (let n = words.nextNode(); n; n = words.nextNode()) {
        const s = n.textContent?.replace(/\s+/g, ' ').trim()
        if (s && n.parentElement && !n.parentElement.closest('script,style,.sr-only')) put(n.parentElement, s.slice(0, 60))
      }
      for (const el of document.querySelectorAll('img,input,textarea,[role=switch],.fh-spinner')) {
        if (el instanceof HTMLImageElement && !(el.complete && el.naturalWidth)) continue
        // The pressed control spins: that is its own, not a part of the page.
        if (el.matches('button .fh-spinner')) continue
        put(el, `«${el.classList.contains('fh-spinner') ? 'spinner' : (el.getAttribute('role') ?? el.tagName.toLowerCase())}»`)
      }
      // A sheet slides: its parts are measured from its first line.
      const y0 = Math.min(...items.filter((i) => i.r === 'D').map((i) => i.y))
      const f = {
        t: performance.now(),
        path: location.pathname,
        h1: [...document.querySelectorAll('main h1')].pop()?.textContent?.trim() ?? '',
        sk: document.querySelectorAll('.fh-skeleton').length,
        wait: document.querySelectorAll('[data-tile="loading"]').length,
        items: items.map((i) => `${i.r}|${i.s}|${i.s === '«spinner»' ? 0 : i.r === 'D' ? i.y - y0 : i.y}`),
      }
      const key = JSON.stringify([f.path, f.sk, f.wait, f.items])
      if (key !== last) {
        last = key
        w.__d.push(f)
      }
      requestAnimationFrame(loop)
    }
    requestAnimationFrame(loop)
  })
}

const drawn = (page: Page) => page.evaluate(() => (window as unknown as { __d: Drawn[] }).__d)
/** forget drops what was filmed so far, but for the screen as it is now. */
const forget = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { __d: Drawn[] }
    w.__d = w.__d.slice(-1)
  })

/** piecesOf says what of a screen came on its own: a line per change after its first content (none: the screen is whole). */
function piecesOf(frames: Drawn[], region: 'M' | 'D', steps = 0) {
  const out: string[] = []
  const t0 = frames[0]?.t ?? 0
  const parts = (f: Drawn) => f.items.filter((i) => (i.startsWith(`${region}|`) || (region === 'M' && /^[HN]\|/.test(i))) && !LATER.test(i.slice(2, i.lastIndexOf('|'))))
  const titles = new Set(frames.map((f) => `M|${f.h1.replace(/\d+/g, '#').slice(0, 60)}`))
  // A page's title may stand over its placeholder; anything else of it is content.
  const content = (f: Drawn) => f.items.filter((i) => i.startsWith(`${region}|`) && (region === 'D' || !titles.has(i.slice(0, i.lastIndexOf('|')))))
  const first = frames.findIndex((f) => content(f).length > 0)
  if (first < 0) return ['nothing was drawn']
  let since: number | undefined
  for (const f of frames) {
    if (f.sk > 0) since ??= f.t
    else if (since !== undefined) {
      if (f.t - since < 290) out.push(`a placeholder that flashes (${Math.round(f.t - since)} ms)`)
      since = undefined
    }
  }
  if (frames.slice(first).some((f) => f.sk > 0 && content(f).length > 0)) out.push('content beside a placeholder')
  for (let i = first + 1; i < frames.length; i++) {
    const [a, b] = [parts(frames[i - 1]), parts(frames[i])]
    const name = (x: string) => x.slice(2, x.lastIndexOf('|'))
    const where = (l: string[]) => {
      const m = new Map<string, number[]>()
      for (const x of l) {
        const k = x.slice(0, x.lastIndexOf('|'))
        m.set(k, [...(m.get(k) ?? []), +x.slice(x.lastIndexOf('|') + 1)])
      }
      return m
    }
    const [was, is] = [where(a), where(b)]
    const added = [...is].filter(([k, ys]) => ys.length > (was.get(k)?.length ?? 0)).map(([k]) => name(`${k}|`))
    const gone = [...was].filter(([k, ys]) => ys.length > (is.get(k)?.length ?? 0)).map(([k]) => name(`${k}|`))
    const moved = [...is].filter(([k, ys]) => ys.some((y, j) => Math.abs(y - (was.get(k)?.[j] ?? y)) > (region === 'D' ? 3 : 1))).length
    const icons = frames[i - 1].wait - frames[i].wait
    if (added.length || gone.length || moved || icons)
      out.push(`${Math.round(frames[i].t - t0)} ms: ${[added.length && `+ ${added.slice(0, 4).join(' · ')}`, gone.length && `- ${gone.slice(0, 3).join(' · ')}`, moved && `${moved} moved`, icons && `${icons} icons came`].filter(Boolean).join('; ')}`)
  }
  return out.slice(steps)
}

/** SETTLE: every answer of the uneven hub, one after another where a page waits for one to ask the next. */
const SETTLE = 3_000

/** tap records what the screen at `path` draws after `act` (the frames that still show the old screen are left out). */
async function tap(page: Page, path: string, act: () => Promise<unknown>, ms = SETTLE) {
  await page.waitForTimeout(SETTLE)
  await forget(page)
  await act()
  await page.waitForTimeout(ms)
  const frames = await drawn(page)
  const at = frames.findIndex((f) => f.path === path)
  expect(at, `${path} did not open`).toBeGreaterThanOrEqual(0)
  // The address changes a frame before the new screen is drawn: the same words are still the old one (the tap may scroll it).
  const look = (f?: Drawn) => f && JSON.stringify([f.sk, f.items.filter((i) => i.startsWith('M|')).map((i) => i.slice(0, i.lastIndexOf('|')))])
  const old = look(frames[at - 1])
  const from = frames.findIndex((f, i) => i >= at && look(f) !== old)
  return frames.slice(from)
}

interface Screen {
  url: string
  /** the parent a tap opens it from; none: only by its address */
  from?: string
  mock: string
  more?: string
  /** how to tap it, when that is no link to `url` */
  by?: (page: Page) => Promise<unknown>
  /** changes that belong to the page: a screen that connects, a plan that is being made (they come whole as well) */
  steps?: number
}

/** The words of a row that has its place from the first frame and waits for GitHub (UpdateRows). */
// «Check again» comes with the words it belongs to, at the end of the row.
const LATER = /^(Checking for updates…|Update|Update: .* → .*|The latest version.*|Check again)$/

const TUNNEL = '&tunnel=up'
const HUB_TUNNEL = '&hubtunnel=up'
const screens: Record<string, Screen> = {
  // Services
  'Services, all in one': { url: '/connect', from: '/account', mock: 'bundle' },
  'Services, unwell': { url: '/connect', from: '/account', mock: 'trouble' },
  'Services, a personal one': { url: '/connect', from: '/account', mock: 'personal' },
  'Services, empty': { url: '/connect', from: '/account', mock: 'fresh' },
  // Modules
  'A module’s tab': { url: '/tab/chores', from: '/connect', mock: 'tabs-polish' },
  'A module’s section': { url: '/tab/chores/section/logins', from: '/tab/chores', mock: 'tabs-polish' },
  'A row’s page': { url: '/tab/chores/logins/login-mail', from: '/tab/chores', mock: 'tabs-polish' },
  'The live viewer': { url: '/live/browser/l-0123456789abcdef', mock: 'live', steps: 2 },
  'A module’s screen without a tab': { url: '/module/chores', mock: 'tabs-unpinned' },
  'A module’s section without a tab': { url: '/module/chores/section/logins', mock: 'tabs-polish' },
  'A row’s page without a tab': { url: '/module/chores/logins/login-mail', mock: 'tabs-polish' },
  // Family
  Family: { url: '/account', from: '/connect', mock: 'confirms', more: TUNNEL },
  'Family, a member': { url: '/account', from: '/connect', mock: 'tabs-member' },
  'Family, back from a page opened cold': { url: '/account', from: '/account/language', mock: 'confirms', more: TUNNEL, by: (p) => p.locator('header button[aria-label^="Back"]').click() },
  Passkeys: { url: '/account/passkeys', from: '/account', mock: 'default' },
  Sessions: { url: '/account/sessions', from: '/account', mock: 'default' },
  Language: { url: '/account/language', from: '/account', mock: 'default' },
  Appearance: { url: '/account/appearance', from: '/account', mock: 'default' },
  'Family log': { url: '/account/audit', from: '/account', mock: 'default' },
  'Delete everything': { url: '/account/delete', from: '/account', mock: 'default' },
  Notifications: { url: '/account/notifications', from: '/account', mock: 'confirms' },
  Confirmations: { url: '/account/confirmations', from: '/account', mock: 'confirms' },
  'Family internet': { url: '/account/internet', from: '/account', mock: 'default', more: TUNNEL },
  // Admin
  Admin: { url: '/admin', from: '/connect', mock: 'resources-alert', more: HUB_TUNNEL },
  'Admin, kept data': { url: '/admin', from: '/connect', mock: 'delete-kept', more: HUB_TUNNEL },
  'Admin, a module': { url: '/admin/modules/school', from: '/admin', mock: 'trouble' },
  'Admin, a module with sessions': { url: '/admin/modules/browser', from: '/admin', mock: 'generic' },
  'Admin, install': { url: '/admin/deploy', from: '/admin', mock: 'default' },
  'Admin, update': { url: '/admin/deploy?module=school', from: '/admin/modules/school', mock: 'default', steps: 1 },
  'Admin, alerts': { url: '/admin/alerts', from: '/admin', mock: 'resources-alert' },
  'Admin, allowlist': { url: '/admin/allowlist', from: '/admin', mock: 'default' },
  'Admin, log': { url: '/admin/audit', from: '/admin', mock: 'default' },
  'Admin, resources': { url: '/admin/resources', from: '/admin', mock: 'resources' },
  'Admin, resources: modules': { url: '/admin/resources?tab=modules', mock: 'resources' },
  'Admin, resources: disk': { url: '/admin/resources?tab=disk', mock: 'resources' },
  'Admin, resources: families': { url: '/admin/resources?tab=families', mock: 'resources' },
  'Admin, hub tunnel': { url: '/admin/tunnel', from: '/admin', mock: 'default', more: HUB_TUNNEL },
  'Not found': { url: '/nowhere', mock: 'default' },
  // Outside the shell
  'Sign in': { url: '/login', mock: 'signed-out' },
  'First run': { url: '/setup#t=setup-ok', mock: 'not-set-up' },
  Join: { url: '/join#t=member-ok', mock: 'signed-out' },
  'Join, a dead link': { url: '/join#t=expired', mock: 'signed-out' },
  Consent: { url: '/consent?txn=txn_school', mock: 'default' },
  'Consent, a service that is off': { url: '/consent?txn=txn_hello', mock: 'default' },
  'Consent, signed out': { url: '/consent?txn=txn_photos', mock: 'signed-out' },
  Farewell: { url: '/account/deleted', mock: 'signed-out' },
}

test.describe.configure({ mode: 'parallel' })
test.afterEach(() => expect(unnamed, 'a page reads what it does not name (PageHandle.reads)').toEqual([]))

const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, colorScheme: 'dark' } as const
const desktop = { viewport: { width: 1280, height: 800 }, colorScheme: 'dark' } as const
/** The pages a wide window draws in another way: the sidebar, the sections of «Resources» at its top. */
const WIDE = new Set(['Services, all in one', 'Family', 'Admin', 'Admin, a module', 'Admin, resources', 'Admin, resources: disk'])

for (const [device, use] of [['phone', phone], ['desktop', desktop]] as const) {
  test.describe(`every page in one frame (${device})`, () => {
    test.use(use)
    test.beforeEach(({ page }) => film(page))

    for (const [name, s] of Object.entries(screens)) {
      if (device === 'desktop' && !WIDE.has(name)) continue
      const path = s.url.split(/[?#]/)[0]
      const more = `&uneven=1${s.more ?? ''}`

      test(`${name}: cold`, async ({ page }) => {
        await open(page, s.url, s.mock, more)
        await page.waitForTimeout(SETTLE + 800)
        expect(piecesOf(await drawn(page), 'M', s.steps)).toEqual([])
      })

      if (!s.from) continue
      const from = s.from
      test(`${name}: a tap`, async ({ page }) => {
        await open(page, from, s.mock, more)
        const by = s.by ?? ((p: Page) => p.locator(`a[href="${s.url}"]`).locator('visible=true').first().click())
        expect(piecesOf(await tap(page, path, () => by(page)), 'M', s.steps)).toEqual([])
      })
    }
  })
}

test.describe('every page in one frame (ways in and sheets)', () => {
  test.use(phone)
  test.beforeEach(({ page }) => film(page))

  for (const to of ['/account', '/admin', '/connect']) {
    test(`after the sign-in ${to} is whole`, async ({ page }) => {
      await open(page, `/login?next=${encodeURIComponent(to)}`, 'signed-out', '&uneven=1')
      expect(piecesOf(await tap(page, to, () => page.getByRole('button', { name: 'Sign in' }).click(), 6_000), 'M')).toEqual([])
    })
  }

  /** sheet records the dialog that `act` opens. */
  async function sheet(page: Page, act: () => Promise<unknown>) {
    await page.waitForTimeout(SETTLE)
    await forget(page)
    await act()
    await page.waitForTimeout(1_500)
    const frames = await drawn(page)
    const from = frames.findIndex((f) => f.items.some((i) => i.startsWith('D|')))
    expect(from, 'no sheet opened').toBeGreaterThanOrEqual(0)
    return piecesOf(frames.slice(from), 'D')
  }

  const mock = async (page: Page, what: 'change' | 'fail' | 'works' | 'offline') => {
    await page.waitForFunction(() => '__fhMock' in window)
    await page.evaluate((what) => {
      const hub = (window as unknown as { __fhMock?: { change: () => void; setOffline: (v: boolean) => void; setFailing: (v: boolean) => void } }).__fhMock
      if (what === 'change') hub?.change()
      else if (what === 'offline') hub?.setOffline(true)
      else hub?.setFailing(what === 'fail')
    }, what)
  }
  /** refreshed is every change of the page after the window is back in front, its answers old by then. */
  async function refreshed(page: Page) {
    await forget(page)
    // In one go: a read on its own beat must not come first.
    await page.evaluate(() => {
      const now = Date.now.bind(Date)
      Date.now = () => now() + 60_000
      window.dispatchEvent(new Event('visibilitychange'))
    })
    await page.waitForTimeout(SETTLE)
    return piecesOf(await drawn(page), 'M')
  }

  for (const [name, path, words] of [
    ['Family', '/account', 'Frank'],
    ['Services', '/connect', 'Not responding'],
    ['Passkeys', '/account/passkeys', 'iPad'],
    ['Admin', '/admin', 'The Whites'],
    ['Admin, a module', '/admin/modules/school', 'Failed'],
    ['Admin, alerts', '/admin/alerts', 'acc_family'],
  ] as const) {
    test(`newer data changes ${name} once; the same data changes nothing`, async ({ page }) => {
      await open(page, path, 'default', `&uneven=1${TUNNEL}${HUB_TUNNEL}`)
      await page.waitForTimeout(SETTLE)
      expect(await refreshed(page)).toEqual([])
      await mock(page, 'change')
      const changes = await refreshed(page)
      expect(changes, changes.join('\n')).toHaveLength(1)
      await expect(page.locator('main').getByText(words).first()).toBeVisible()
    })
  }

  test('newer data fades in as one picture, and what the person does changes the page at once', async ({ page }) => {
    await page.addInitScript(() => {
      const w = window as unknown as { __fades: number }
      w.__fades = 0
      const start = document.startViewTransition.bind(document)
      document.startViewTransition = (f) => {
        w.__fades++
        return start(f)
      }
    })
    const fades = () => page.evaluate(() => (window as unknown as { __fades: number }).__fades)
    await open(page, '/account', 'default', '&uneven=1')
    await page.waitForTimeout(SETTLE)
    await mock(page, 'change')
    await refreshed(page)
    expect(await fades()).toBe(1)
    await page.getByRole('button', { name: 'Revoke the recovery link: Bob' }).click()
    await expect(page.getByRole('button', { name: 'Revoke the recovery link: Bob' })).toHaveCount(0)
    expect(await fades()).toBe(1)
  })

  test('the errors of a page come whole, and so does the page after «Retry»', async ({ page }) => {
    await open(page, '/account/language', 'default', '&uneven=1')
    await mock(page, 'fail')
    const frames = await tap(page, '/account/audit', () =>
      page.evaluate(() => {
        history.pushState(null, '', '/account/audit')
        dispatchEvent(new PopStateEvent('popstate'))
      }),
    )
    expect(piecesOf(frames, 'M')).toEqual([])
    await mock(page, 'works')
    await forget(page)
    await page.getByRole('button', { name: 'Try again' }).click()
    await page.waitForTimeout(SETTLE)
    // The error stays, its button waiting, until the page is there.
    const pieces = piecesOf(await drawn(page), 'M').filter((p) => !p.includes('«spinner»'))
    expect(pieces.length, pieces.join('\n')).toBeLessThanOrEqual(1)
    await expect(page.getByRole('heading', { name: 'Today' })).toBeVisible()
  })

  for (const hung of ['/api/admin/alerts', '/api/admin/modules', '/api/account/icons']) {
    test(`${hung} that hangs does not hold the app back`, async ({ page }) => {
      await open(page, '/account', 'default', `&hang=${hung}`)
      await expect(page.getByRole('heading', { level: 1, name: 'Family' })).toBeVisible({ timeout: 2_500 })
      await page.waitForTimeout(500)
      expect(piecesOf(await drawn(page), 'M')).toEqual([])
      // Nor a refresh: the page's own newer data comes all the same.
      await mock(page, 'change')
      expect(await refreshed(page)).toHaveLength(1)
    })
  }

  test('a slow list of confirmations is never «nothing to confirm»', async ({ page }) => {
    await open(page, '/account/confirmations', 'confirms', '&hang=/api/me/confirms')
    await page.waitForTimeout(5_000)
    await expect(page.locator('main .fh-skeleton').first()).toBeVisible()
    await expect(page.getByText('Nothing to confirm')).toHaveCount(0)
  })

  for (const hung of ['/api/me', '/api/account']) {
    test(`without ${hung} the page’s placeholder stands in the frame after a second`, async ({ page }) => {
      await open(page, '/account', 'default', `&hang=${hung}`)
      await expect(page.getByRole('navigation', { name: 'Sections' })).toBeAttached({ timeout: 2_500 })
      await expect(page.locator('main .fh-skeleton').first()).toBeVisible()
    })
  }

  test('a start without the network: «Retry» brings the whole app', async ({ page }) => {
    await open(page, '/connect', 'tabs-polish', '&offline=1')
    const retry = page.getByRole('button', { name: 'Retry' })
    await expect(retry).toBeVisible()
    await mock(page, 'works')
    await forget(page)
    await retry.click()
    await expect(page.getByRole('link', { name: 'Chores' }).first()).toBeVisible()
    await expect(page.getByRole('heading', { level: 1, name: 'Services' })).toBeVisible()
  })

  test('a page whose code is gone after an update of the hub is loaded from the hub, once; then our page says so', async ({ page, context }) => {
    await open(page, '/account', 'tabs')
    await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible()
    await page.waitForTimeout(1_000)
    const mark = () => page.evaluate(() => Object.assign(window, { __old: true }))
    const old = () => page.evaluate(() => '__old' in window)
    const row = page.locator('a[href="/account/notifications"]').first()
    let gone = 1
    let asked = 0
    await context.route(/\/assets\/NotifyPage-.*\.js/, (r) => (asked++, gone-- > 0 ? r.fulfill({ status: 404, body: '' }) : r.continue()))
    await mark()
    await row.click()
    await expect(page.getByRole('heading', { level: 1, name: 'Notifications and calls' })).toBeVisible()
    expect(asked).toBeGreaterThan(1)
    expect(await old()).toBe(false)
    expect(page.url()).toContain('/account/notifications')

    // Another page, whose file never comes back.
    await page.goto('/account')
    await context.route(/\/assets\/ConfirmsPage-.*\.js|\/assets\/NotifyPage-.*\.js/, (r) => r.fulfill({ status: 404, body: '' }))
    await page.evaluate(() => sessionStorage.removeItem('fh.reloaded'))
    await expect(row).toBeVisible()
    await mark()
    await row.click()
    await expect(page.getByRole('button', { name: 'Reload' })).toBeVisible()
    expect(await old()).toBe(false)
    await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Services' })).toBeVisible()
  })

  test('offline keeps the page as it is, under the banner', async ({ page }) => {
    await open(page, '/account', 'default', '&uneven=1')
    await page.waitForTimeout(SETTLE)
    await mock(page, 'offline')
    expect(await refreshed(page)).toEqual([])
    await expect(page.getByRole('status').filter({ hasText: 'The hub is offline' })).toBeVisible()
  })

  test('joining: every step is one change', async ({ page }) => {
    await open(page, '/join#t=member-ok', 'signed-out', '&uneven=1')
    await page.waitForTimeout(SETTLE)
    for (const button of ['Get started', 'Next']) {
      await forget(page)
      await page.getByRole('button', { name: button }).click()
      await page.waitForTimeout(800)
      const steps = piecesOf(await drawn(page), 'M')
      expect(steps, steps.join('\n')).toHaveLength(1)
    }
    await page.getByRole('button', { name: /Face ID|Touch ID|passkey/i }).click()
    const done = page.getByRole('button', { name: /services|Continue|Connect/i }).last()
    await expect(done).toBeVisible()
    await page.waitForTimeout(800)
    expect(piecesOf(await tap(page, '/connect', () => done.click(), 5_000), 'M')).toEqual([])
  })

  test('an install to its end: the plan whole, then the job, then its outcome', async ({ page }) => {
    await open(page, '/admin/deploy', 'fresh', '&uneven=1')
    await page.getByRole('textbox', { name: 'Repository' }).fill('example/hello')
    await page.waitForTimeout(SETTLE)
    await forget(page)
    await page.getByRole('button', { name: 'Check' }).click()
    const install = page.getByRole('button', { name: 'Install “Notes”' })
    await expect(install).toBeVisible()
    await page.waitForTimeout(1_000)
    // The form, what is being asked, the plan.
    const steps = piecesOf(await drawn(page), 'M')
    expect(steps, steps.join('\n')).toHaveLength(2)
    await install.click()
    await page.getByRole('button', { name: 'Confirm' }).click()
    const done = page.getByRole('button', { name: 'Open the module' })
    await expect(done).toBeVisible({ timeout: 20_000 })
    expect(piecesOf(await tap(page, '/admin/modules/hello', () => done.click()), 'M')).toEqual([])
  })

  test('the setup of a service opens with its fields', async ({ page }) => {
    await open(page, '/connect', 'trouble', '&uneven=1')
    const card = page.locator('[data-resource="school"]')
    await card.locator('button[aria-expanded]').first().click()
    expect(await sheet(page, () => card.getByRole('button', { name: /^Setup/ }).click())).toEqual([])
  })

  test('«Connect a device» asks for the passkey first, then opens with its link', async ({ page }) => {
    await open(page, '/account/passkeys', 'default', '&uneven=1')
    const press = () => page.getByRole('button', { name: 'Connect a device' }).click()
    expect(await sheet(page, press)).toEqual([])
    expect(await sheet(page, () => page.getByRole('button', { name: 'Confirm' }).click())).toEqual([])
    await expect(page.getByRole('img', { name: /QR/ })).toBeVisible()
  })

  test('a person’s sheet opens whole', async ({ page }) => {
    await open(page, '/account', 'default', '&uneven=1')
    expect(await sheet(page, () => page.getByRole('button', { name: /^Bob/ }).click())).toEqual([])
  })
})
