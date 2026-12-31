import { LANGUAGES, packageStrings, type Lang, type PluralForm } from '@devxpro/mcp-gatekeeper-ui'
import { describe, expect, it } from 'vitest'
import { ALL_LANGUAGES } from '@/lib/languages'
import enOwn from './en.json'
import { strings } from './index'
import ruOwn from './ru.json'

// configure() lays Family Hub's strings over the package's key by key, so the checks run on the merged copy. Plural
// forms differ by language (RU _one/_few/_many/_other, EN _one/_other; both may have _zero), so keys are compared
// without them.
const ru: Record<string, string> = { ...packageStrings.ru, ...ruOwn }
const en: Record<string, string> = { ...packageStrings.en, ...enOwn }
const base = (keys: string[]) => new Set(keys.map((k) => k.replace(/_(zero|one|two|few|many|other)$/, '')))

describe('translations', () => {
  it('RU and EN have the same keys', () => {
    const r = base(Object.keys(ru))
    const e = base(Object.keys(en))
    expect([...r].filter((k) => !e.has(k))).toEqual([])
    expect([...e].filter((k) => !r.has(k))).toEqual([])
  })

  it('RU plurals have every form, EN plurals one and other', () => {
    for (const p of Object.keys(ru).filter((k) => k.endsWith('_one')).map((k) => k.slice(0, -4))) {
      for (const form of ['one', 'few', 'many', 'other']) expect(ru).toHaveProperty([`${p}_${form}`])
      for (const form of ['one', 'other']) expect(en).toHaveProperty([`${p}_${form}`])
    }
  })

  it('every interpolation in RU exists in EN', () => {
    const vars = (s: string) => [...s.matchAll(/{{(\w+)}}/g)].map((m) => m[1]).sort()
    for (const [k, v] of Object.entries(ru)) {
      const other = en[k] ?? en[k.replace(/_(few|many)$/, '_other')]
      if (other !== undefined) expect([k, vars(other)]).toEqual([k, vars(v)])
    }
  })

  it('the copy follows the house rules: no empty strings, «ёлочки» in RU, no straight double quotes', () => {
    for (const [k, v] of Object.entries({ ...ru, ...en })) {
      expect([k, v.trim().length > 0]).toEqual([k, true])
      expect([k, v.includes('"')]).toEqual([k, false])
    }
  })
})

// ---------------------------------------------------------------- the 14 files

// The hub's own strings have one file per language of the gatekeeper's UI package, like the package's. en.json and
// ru.json are written by hand and complete; the other 12 hold every key of en.json, empty until their texts exist.
// `npm run i18n:sync` adds a new key to them (and drops a gone one) with the plural forms of each language.

/**
 * The 12 languages besides English and Russian are not translated yet: their values are "" (English shows). The
 * translation round removes this flag; from then on an empty value fails here as it does in ru and en.
 */
const ALLOW_EMPTY_TRANSLATIONS = false

const PLURAL = /_(zero|one|two|few|many|other)$/
const ORDER: PluralForm[] = ['zero', 'one', 'two', 'few', 'many', 'other']
const enMap: Record<string, string> = enOwn
const vars = (s: string) => [...s.matchAll(/{{(\w+)}}/g)].map((m) => m[1]).sort()

// The plural bases of en.json, and whether each has a `_zero` text (then every language has one).
const bases = new Map<string, boolean>()
for (const key of Object.keys(enOwn)) {
  const m = PLURAL.exec(key)
  if (m) bases.set(key.slice(0, m.index), bases.get(key.slice(0, m.index)) === true || m[1] === 'zero')
}

function expectedKeys(forms: readonly PluralForm[]): string[] {
  const keys = Object.keys(enOwn).filter((k) => !PLURAL.test(k))
  for (const [base, zero] of bases) {
    for (const form of ORDER) if ((form === 'zero' && zero) || forms.includes(form)) keys.push(`${base}_${form}`)
  }
  return [...new Set(keys)].sort()
}

/** The English text a key of a locale is checked against: the same key, or the plural's `_other`. */
function reference(key: string): string {
  const m = PLURAL.exec(key)
  return enMap[key] ?? (m ? enMap[`${key.slice(0, m.index)}_other`] : undefined) ?? ''
}

const files = import.meta.glob<Record<string, string>>('./*.json', { eager: true, import: 'default' })

describe('the 14 files of the hub’s own strings', () => {
  it('has a file for every language of the package, and registers each', () => {
    expect([...ALL_LANGUAGES].sort()).toEqual(LANGUAGES.map((l) => l.code).sort())
    expect(Object.keys(files).sort()).toEqual(ALL_LANGUAGES.map((c) => `./${c}.json`).sort())
    expect(Object.keys(strings).sort()).toEqual([...ALL_LANGUAGES].sort())
    for (const code of ALL_LANGUAGES) expect([code, strings[code]]).toEqual([code, files[`./${code}.json`]])
  })

  describe.each(LANGUAGES.map((l) => [l.code, l] as const))('locale %s', (code: Lang, lang) => {
    const own = () => Object.entries(files[`./${code}.json`] ?? {})

    it('has exactly the keys of en.json, with its plural forms', () => {
      expect(own().map(([k]) => k).sort()).toEqual(expectedKeys(lang.plurals))
    })

    it('keeps the placeholders of en.json ({{count}} may go in a plural form)', () => {
      for (const [key, value] of own()) {
        if (value === '') continue
        const plural = PLURAL.test(key)
        const drop = (v: string[]) => (plural ? v.filter((x) => x !== 'count') : v)
        expect([key, drop(vars(value))]).toEqual([key, drop(vars(reference(key)))])
      }
    })

    it('is complete, or empty only where translations are still allowed to be missing', () => {
      const empty = own().filter(([, v]) => v.trim() === '').map(([k]) => k)
      if (code === 'en' || code === 'ru' || !ALLOW_EMPTY_TRANSLATIONS) expect(empty).toEqual([])
      for (const [key, value] of own()) expect([key, value.includes('"')]).toEqual([key, false])
    })

    it('words “needs setup” one way: the card’s badge, its setup row and the bundle’s row', () => {
      const f = files[`./${code}.json`] ?? {}
      expect([f['connect.setup.needed'], f['bundle.setup']]).toEqual([f['service.setup'], f['service.setup']])
    })
  })
})
