import { describe, expect, it } from 'vitest'
import themeJs from '../../public/theme.js?raw'
import { pickLanguage } from './lang'

describe('pickLanguage', () => {
  it('keeps a choice made in this browser', () => {
    expect(pickLanguage('en', ['ru-RU'], false)).toBe('en')
    expect(pickLanguage('ru', ['en-US'], true)).toBe('ru')
  })

  it('follows the browser: Russian for ru, uk and be, English otherwise', () => {
    expect(pickLanguage(null, ['ru-RU'], false)).toBe('ru')
    expect(pickLanguage(null, ['ru'], true)).toBe('ru')
    expect(pickLanguage(null, ['en-US', 'uk'], false)).toBe('ru')
    expect(pickLanguage(null, ['be-BY'], false)).toBe('ru')
    expect(pickLanguage(null, ['en-US'], false)).toBe('en')
    expect(pickLanguage(null, ['pl-PL'], false)).toBe('en')
    expect(pickLanguage('de', ['pl-PL', 'en'], false)).toBe('en')
    expect(pickLanguage(null, [], false)).toBe('en')
  })

  it("does not trust an iPhone home-screen app's English: WebKit reports it whatever the phone speaks", () => {
    expect(pickLanguage(null, ['en-GB'], true)).toBe('ru')
    expect(pickLanguage(null, ['en-US', 'en'], true)).toBe('ru')
    expect(pickLanguage(null, ['pl-PL'], true)).toBe('en')
    expect(pickLanguage(null, [], true)).toBe('en')
  })
})

describe('public/theme.js', () => {
  it('applies the same rule before the first paint', () => {
    for (const [saved, languages, standalone] of [
      [null, ['en-GB'], true],
      [null, ['en-GB'], false],
      [null, ['pl-PL'], true],
      [null, ['uk-UA', 'en'], false],
      ['en', ['ru-RU'], true],
      [null, [], false],
    ] as [string | null, string[], boolean][]) {
      const root = { attrs: {} as Record<string, string>, setAttribute(k: string, v: string) { this.attrs[k] = v } }
      const win = {
        localStorage: { getItem: (k: string) => (k === 'fh.lang' ? saved : null) },
        matchMedia: () => ({ matches: false }),
      }
      const nav = { languages, language: languages[0] ?? '', standalone }
      const doc = { documentElement: root, querySelector: () => null }
      new Function('window', 'navigator', 'document', themeJs)(win, nav, doc)
      expect([languages, standalone, root.attrs.lang]).toEqual([languages, standalone, pickLanguage(saved, languages, standalone)])
    }
  })
})
