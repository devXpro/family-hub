import { detectLang, LANGUAGES, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import { afterEach, describe, expect, it } from 'vitest'
import themeJs from '../../public/theme.js?raw'
import { enabledLanguages, pickLanguage } from './lang'
import { ALL_LANGUAGES, ENABLED_LANGUAGES, LANGUAGES_OVERRIDE_KEY } from './languages'

const DEFAULT: readonly Lang[] = ENABLED_LANGUAGES

describe('the languages on offer', () => {
  it('ALL_LANGUAGES are the package languages, in its order', () => {
    expect([...ALL_LANGUAGES]).toEqual(LANGUAGES.map((l) => l.code))
  })

  it('the hub offers all 14, in the package order', () => {
    expect([...ENABLED_LANGUAGES]).toEqual([...ALL_LANGUAGES])
    expect(ENABLED_LANGUAGES).toHaveLength(14)
  })
})

describe('enabledLanguages', () => {
  afterEach(() => localStorage.clear())

  it('is all 14, with or without the dev override', () => {
    expect(enabledLanguages()).toEqual(ENABLED_LANGUAGES)
    localStorage.setItem(LANGUAGES_OVERRIDE_KEY, 'all')
    expect(enabledLanguages()).toEqual(ALL_LANGUAGES)
    localStorage.setItem(LANGUAGES_OVERRIDE_KEY, 'ru')
    expect(enabledLanguages()).toEqual(ENABLED_LANGUAGES)
  })
})

describe('pickLanguage with all 14', () => {
  it('keeps a choice made in this browser', () => {
    expect(pickLanguage('en', ['ru-RU'], false, DEFAULT)).toBe('en')
    expect(pickLanguage('ru', ['en-US'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage('ar', ['ru'], false, DEFAULT)).toBe('ar')
  })

  it('ignores a saved value that is not a language', () => {
    expect(pickLanguage('xx', ['pl-PL', 'en'], false, DEFAULT)).toBe('pl')
    expect(pickLanguage('', ['uk'], false, DEFAULT)).toBe('uk')
    expect(pickLanguage('klingon', [], false, DEFAULT)).toBe('en')
  })

  it('follows the browser: the first of its languages that matches one of the 14', () => {
    expect(pickLanguage(null, ['pl-PL'], false, DEFAULT)).toBe('pl')
    expect(pickLanguage(null, ['uk-UA'], false, DEFAULT)).toBe('uk')
    expect(pickLanguage(null, ['ru-RU'], false, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['pt-BR'], false, DEFAULT)).toBe('pt-BR')
    expect(pickLanguage(null, ['pt-PT'], false, DEFAULT)).toBe('pt-BR')
    expect(pickLanguage(null, ['de-AT', 'en'], false, DEFAULT)).toBe('de')
    expect(pickLanguage(null, ['zh-TW'], false, DEFAULT)).toBe('zh-Hant')
    expect(pickLanguage(null, ['xx', 'ar-EG'], false, DEFAULT)).toBe('ar')
  })

  it('gives English to a language the hub does not have, and to none', () => {
    expect(pickLanguage(null, ['ja-JP'], false, DEFAULT)).toBe('en')
    expect(pickLanguage(null, ['xx'], false, DEFAULT)).toBe('en')
    expect(pickLanguage(null, [], false, DEFAULT)).toBe('en')
  })

  it("does not trust an iPhone home-screen app's English: WebKit reports it whatever the phone speaks", () => {
    expect(pickLanguage(null, ['en-GB'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['en-US', 'en'], true, DEFAULT)).toBe('ru')
    expect(pickLanguage(null, ['de', 'en-GB'], true, DEFAULT)).toBe('de')
    expect(pickLanguage(null, ['pl-PL'], true, DEFAULT)).toBe('pl')
    expect(pickLanguage(null, [], true, DEFAULT)).toBe('en')
  })
})

// public/theme.js sets <html lang> and <html dir> before the first paint from the same rule: it reads the lists from the
// meta tags vite.config.ts writes (`fh-languages`, and in a build that is not the production one `fh-languages-dev` with
// all 14, used when localStorage fh.languages is "all"), so a test gives it the same tags.
describe('public/theme.js', () => {
  /** offered is the fh-languages tag; override turns the dev override on (and the dev tag is there). */
  // The script works for any list the page names; a short one checks that it does not assume the 14.
  const RU_EN: readonly Lang[] = ['ru', 'en']
  interface Case { saved?: string; languages: string[]; standalone?: boolean; offered: readonly Lang[]; override?: boolean }
  const cases: Case[] = [
    { languages: ['en-GB'], standalone: true, offered: RU_EN },
    { languages: ['en-GB'], offered: RU_EN },
    { languages: ['pl-PL'], standalone: true, offered: RU_EN },
    { languages: ['uk-UA', 'en'], offered: RU_EN },
    { saved: 'en', languages: ['ru-RU'], standalone: true, offered: RU_EN },
    { saved: 'ar', languages: ['ru-RU'], offered: RU_EN },
    { languages: [], offered: RU_EN },
    { languages: ['pl-PL'], offered: ENABLED_LANGUAGES },
    { languages: ['ja-JP'], offered: ENABLED_LANGUAGES },
    { languages: ['en-GB'], standalone: true, offered: ENABLED_LANGUAGES },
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
    { saved: 'ar', languages: ['ru'], offered: RU_EN, override: true },
    { languages: ['tr-TR'], offered: RU_EN, override: true },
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
    const attrs = run({ saved: 'ar', languages: ['de'], offered: RU_EN, override: true }, false)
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
