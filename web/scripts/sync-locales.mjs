// Brings every locale file of src/i18n but en.json and ru.json (written by hand) in line with en.json: every key of
// en.json, with the plural forms of the file's language (what Intl.PluralRules picks for whole numbers up to 1000,
// and `other`; plus `_zero` where en.json has one), sorted. Values already there are kept, a new key gets "" (not
// translated yet: English shows), a key gone from en.json is dropped. Run it after adding keys to en.json and
// ru.json: `npm run i18n:sync`. The gatekeeper's UI package does the same for its own strings.

import { readFileSync, writeFileSync } from 'node:fs'
import { ALL_LANGUAGES } from '../src/lib/languages.ts'

const ORDER = ['zero', 'one', 'two', 'few', 'many', 'other']
const PLURAL = /_(zero|one|two|few|many|other)$/
const dir = new URL('../src/i18n/', import.meta.url)
const read = (code) => JSON.parse(readFileSync(new URL(`${code}.json`, dir), 'utf8'))

/** pluralForms are the categories Intl.PluralRules picks for whole numbers up to 1000, and `other`. */
export function pluralForms(code) {
  const rules = new Intl.PluralRules(code)
  const seen = new Set(['other'])
  for (let n = 0; n <= 1000; n++) seen.add(rules.select(n))
  return ORDER.filter((f) => seen.has(f))
}

const en = read('en')
// The plural bases of en.json and whether each has a `_zero` text.
const bases = new Map()
for (const key of Object.keys(en)) {
  const m = PLURAL.exec(key)
  if (!m) continue
  const base = key.slice(0, m.index)
  bases.set(base, bases.get(base) === true || m[1] === 'zero')
}

for (const code of ALL_LANGUAGES) {
  if (code === 'en' || code === 'ru') continue
  let old = {}
  try {
    old = read(code)
  } catch {
    // a new language: every value starts empty
  }
  const plurals = pluralForms(code)
  const keys = Object.keys(en).filter((k) => !PLURAL.test(k))
  for (const [base, zero] of bases) {
    for (const form of ORDER) if ((form === 'zero' && zero) || plurals.includes(form)) keys.push(`${base}_${form}`)
  }
  const out = {}
  for (const k of [...new Set(keys)].sort()) out[k] = old[k] ?? ''
  writeFileSync(new URL(`${code}.json`, dir), `${JSON.stringify(out, null, 2)}\n`)
}
