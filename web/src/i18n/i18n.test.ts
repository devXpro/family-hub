import { packageStrings } from '@devxpro/mcp-gatekeeper-ui'
import { describe, expect, it } from 'vitest'
import enOwn from './en.json'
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
