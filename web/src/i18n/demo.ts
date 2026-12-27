// The one string of the public web demo (`vite build --mode demo`), in the 14 languages (src/i18n/demo/<code>.json). It
// lives apart from the hub's own strings on purpose: only the demo build imports this file, so a production bundle
// carries no word of it.
import type { Lang } from '@devxpro/mcp-gatekeeper-ui'
import { ALL_LANGUAGES } from '@/lib/languages'

export const DEMO_BANNER_KEY = 'demo.banner'

const files = import.meta.glob<Record<string, string>>('./demo/*.json', { eager: true, import: 'default' })

/** demoStrings is the demo's strings of each language. */
export const demoStrings = Object.fromEntries(ALL_LANGUAGES.map((lang) => [lang, files[`./demo/${lang}.json`] ?? {}])) as Record<Lang, Record<string, string>>

/** withDemoStrings adds the demo's strings to the hub's, language by language. */
export function withDemoStrings<S extends Partial<Record<Lang, Record<string, string>>>>(strings: S): S {
  const out: Partial<Record<Lang, Record<string, string>>> = { ...strings }
  for (const lang of ALL_LANGUAGES) out[lang] = { ...out[lang], ...demoStrings[lang] }
  return out as S
}
