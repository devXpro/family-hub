import { describe, expect, it } from 'vitest'
import { ALL_LANGUAGES } from '@/lib/languages'
import enOwn from './en.json'
import { demoStrings, DEMO_BANNER_KEY, withDemoStrings } from './demo'
import { strings } from './index'

describe('the demo banner', () => {
  it('has a text in each of the 14 languages', () => {
    expect(ALL_LANGUAGES).toHaveLength(14)
    for (const lang of ALL_LANGUAGES) expect([lang, demoStrings[lang][DEMO_BANNER_KEY]?.trim().length > 0]).toEqual([lang, true])
  })

  it('is no key of the hub strings, so a production bundle has none', () => {
    expect(DEMO_BANNER_KEY in enOwn).toBe(false)
    for (const lang of ALL_LANGUAGES) expect(strings[lang] ?? {}).not.toHaveProperty(DEMO_BANNER_KEY)
  })

  it('is added on top of the hub strings, which stay', () => {
    const all = withDemoStrings(strings)
    for (const lang of ALL_LANGUAGES) {
      expect(all[lang]).toHaveProperty(DEMO_BANNER_KEY)
      expect(Object.keys(all[lang] ?? {}).length).toBe(Object.keys(strings[lang] ?? {}).length + 1)
    }
  })
})
