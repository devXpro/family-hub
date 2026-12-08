import { detectLang, LANGUAGES, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import { afterEach, describe, expect, it } from 'vitest'
import themeJs from '../../public/theme.js?raw'
import { enabledLanguages, pickLanguage } from './lang'
import { ALL_LANGUAGES, ENABLED_LANGUAGES, LANGUAGES_OVERRIDE_KEY } from './languages'

const DEFAULT: readonly Lang[] = ['ru', 'en']

describe('the languages on offer', () => {
  it('ALL_LANGUAGES are the package languages, in its order', () => {
    expect([...ALL_LANGUAGES]).toEqual(LANGUAGES.map((l) => l.code))
  })

  it('Release 1 offers Russian and English only', () => {
    expect([...ENABLED_LANGUAGES]).toEqual(['ru', 'en'])
  })
})

describe('enabledLanguages', () => {
  afterEach(() => localStorage.clear())

  it('is the one constant, and the dev override turns on all 14 (outside a production build)', () => {
    expect(enabledLanguages()).toEqual(ENABLED_LANGUAGES)
    localStorage.setItem(LANGUAGES_OVERRIDE_KEY, 'all')
    expect(enabledLanguages()).toEqual(ALL_LANGUAGES)
    localStorage.setItem(LANGUAGES_OVERRIDE_KEY, 'ru')
    expect(enabledLanguages()).toEqual(ENABLED_LANGUAGES)
  })
})

describe('pickLanguage with Russian and English', () => {
  it('keeps a choice made in this browser', () => {
    expect(pickLanguage('en', ['ru-RU'], false, DEFAULT)).toBe('en')
    expect(pickLanguage('ru', ['en-US'], true, DEFAULT)).toBe('ru')
  })

  it('follows the browser: Russian for ru, uk and be, English otherwise', () => {
    expect(pickLanguage(null, ['ru-RU'], false, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['ru'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['en-US', 'uk'], false, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['be-BY'], false, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['en-US'], false, DEFAULT)).toBe('en')
    expect(pickLanguage(null, ['pl-PL'], false, DEFAULT)).toBe('en')
    expect(pickLanguage(null, [], false, DEFAULT)).toBe('en')
  })

  it('ignores a saved language that is not on offer', () => {
    expect(pickLanguage('de', ['pl-PL', 'en'], false, DEFAULT)).toBe('en')
    expect(pickLanguage('ar', ['ru'], false, DEFAULT)).toBe('ru')
  })

  it("does not trust an iPhone home-screen app's English: WebKit reports it whatever the phone speaks", () => {
    expect(pickLanguage(null, ['en-GB'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['en-US', 'en'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['pl-PL'], true, DEFAULT)).toBe('en')
    expect(pickLanguage(null, [], true, DEFAULT)).toBe('en')
  })
})

describe('pickLanguage with all 14 (Release 2, and the dev override)', () => {
  it('takes the first browser language that matches, the way the package does', () => {
    expect(pickLanguage(null, ['de-AT', 'en'], false, ALL_LANGUAGES)).toBe('de')
    expect(pickLanguage(null, ['pt-PT'], false, ALL_LANGUAGES)).toBe('pt-BR')
    expect(pickLanguage(null, ['zh-TW'], false, ALL_LANGUAGES)).toBe('zh-Hant')
    expect(pickLanguage(null, ['xx', 'ar-EG'], false, ALL_LANGUAGES)).toBe('ar')
    expect(pickLanguage(null, ['xx'], false, ALL_LANGUAGES)).toBe('en')
    expect(pickLanguage('ar', ['ru'], false, ALL_LANGUAGES)).toBe('ar')
  })

  it('still reads an iPhone home-screen app that reports only English as Russian', () => {
    expect(pickLanguage(null, ['en-GB'], true, ALL_LANGUAGES)).toBe('ru')
    expect(pickLanguage(null, ['de', 'en-GB'], true, ALL_LANGUAGES)).toBe('de')
  })
})

// public/theme.js sets <html lang> and <html dir> before the first paint from the same rule: it reads the lists from the
// meta tags vite.config.ts writes (`fh-languages`, and in a build that is not the production one `fh-languages-dev` with
// all 14, used when localStorage fh.languages is "all"), so a test gives it the same tags.
describe('public/theme.js', () => {
  /** offered is the fh-languages tag; override turns the dev override on (and the dev tag is there). */
  interface Case { saved?: string; languages: string[]; standalone?: boolean; offered: readonly Lang[]; override?: boolean }
  const cases: Case[] = [
    { languages: ['en-GB'], standalone: true, offered: DEFAULT },
    { languages: ['en-GB'], offered: DEFAULT },
    { languages: ['pl-PL'], standalone: true, offered: DEFAULT },
    { languages: ['uk-UA', 'en'], offered: DEFAULT },
    { saved: 'en', languages: ['ru-RU'], standalone: true, offered: DEFAULT },
    { saved: 'ar', languages: ['ru-RU'], offered: DEFAULT },
    { languages: [], offered: DEFAULT },
    { languages: ['de-AT', 'en'], offered: ALL_LANGUAGES },
    { languages: ['zh-HK'], offered: ALL_LANGUAGES },
    { languages: ['pt-PT'], offered: ALL_LANGUAGES },
    { languages: ['uk'], offered: ALL_LANGUAGES },
    { languages: ['uk'], offered: ['de', 'fr'] },
    { languages: ['be'], offered: ['en', 'ru', 'de'] },
    { languages: ['zz'], offered: ['de', 'fr'] },
    { saved: 'ar', languages: ['ru-RU'], offered: ALL_LANGUAGES },
    { languages: ['ar-EG'], offered: ALL_LANGUAGES },
    { languages: ['en-GB'], standalone: true, offered: ALL_LANGUAGES },
    { saved: 'ar', languages: ['ru'], offered: DEFAULT, override: true },
    { languages: ['tr-TR'], offered: DEFAULT, override: true },
  ]

  const run = (c: Case, devMeta = true) => {
    const attrs: Record<string, string> = {}
    const metas: Record<string, string> = { 'fh-languages': c.offered.join(',') }
    if (devMeta) metas['fh-languages-dev'] = ALL_LANGUAGES.join(',')
    const win = {
      localStorage: { getItem: (k: string) => (k === 'fh.lang' ? (c.saved ?? null) : k === 'fh.languages' && c.override ? 'all' : null) },
      matchMedia: () => ({ matches: false }),
    }
    const nav = { languages: c.languages, language: c.languages[0] ?? '', standalone: c.standalone === true }
    const doc = {
      documentElement: { setAttribute: (k: string, v: string) => (attrs[k] = v) },
      querySelector: (sel: string) => {
        const name = /meta\[name="([^"]+)"\]/.exec(sel)?.[1] ?? ''
        return name in metas ? { getAttribute: () => metas[name], setAttribute: () => undefined } : null
      },
    }
    new Function('window', 'navigator', 'document', themeJs)(win, nav, doc)
    return attrs
  }

  it('applies the same rule as lib/lang.ts, and sets dir with lang', () => {
    for (const c of cases) {
      const enabled = c.override ? ALL_LANGUAGES : c.offered
      const attrs = run(c)
      const want = pickLanguage(c.saved ?? null, c.languages, c.standalone === true, enabled)
      expect([c, attrs.lang]).toEqual([c, want])
      expect([c, attrs.dir]).toEqual([c, want === 'ar' ? 'rtl' : 'ltr'])
      // Without the home-screen rule it is the package's own detectLang.
      if (!c.standalone) expect([c, attrs.lang]).toEqual([c, detectLang(c.saved ?? null, c.languages, enabled)])
    }
  })

  it('has no override in a page without the dev tag (a production build)', () => {
    const attrs = run({ saved: 'ar', languages: ['de'], offered: DEFAULT, override: true }, false)
    expect([attrs.lang, attrs.dir]).toEqual(['en', 'ltr'])
  })

  it('falls back to Russian and English when the page has no tag', () => {
    const attrs: Record<string, string> = {}
    const doc = { documentElement: { setAttribute: (k: string, v: string) => (attrs[k] = v) }, querySelector: () => null }
    const win = { localStorage: { getItem: () => null }, matchMedia: () => ({ matches: false }) }
    new Function('window', 'navigator', 'document', themeJs)(win, { languages: ['ru'], language: 'ru' }, doc)
    expect([attrs.lang, attrs.dir]).toEqual(['ru', 'ltr'])
  })
})
