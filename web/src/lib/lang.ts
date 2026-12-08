import { detectLang, isLang, type Lang } from '@devxpro/mcp-gatekeeper-ui'
import { ALL_LANGUAGES, ENABLED_LANGUAGES, LANGUAGES_OVERRIDE_KEY } from './languages'

// The language of the UI before anyone chose one (DESIGN.md §8.6). The gatekeeper's UI package decides from
// navigator.languages among the languages the hub offers (ENABLED_LANGUAGES). An iPhone home-screen web app breaks
// that rule: WebKit reports an English language there (e.g. "en-GB") whatever the phone speaks, so a Russian iPhone got
// the English UI. Family Hub decides once more at start (main.tsx), and public/theme.js applies the same rule to
// <html lang> and <html dir> before the first paint: keep the two in step.

/**
 * enabledLanguages is what the hub offers: ENABLED_LANGUAGES, or every language of the package when the dev override
 * is on. The override works only outside a production build (`vite`, `vite --mode mock`), so a hub in use never
 * offers a language whose texts are not there yet.
 */
export function enabledLanguages(): readonly Lang[] {
  if (import.meta.env.MODE === 'production') return ENABLED_LANGUAGES
  try {
    if (localStorage.getItem(LANGUAGES_OVERRIDE_KEY) === 'all') return ALL_LANGUAGES
  } catch {
    // storage blocked: the normal list
  }
  return ENABLED_LANGUAGES
}

/**
 * pickLanguage is the UI language for a saved choice (localStorage "fh.lang"), the browser's languages, whether the
 * page runs as an iPhone home-screen app (navigator.standalone) and the languages on offer: the saved choice when it
 * is on offer, else Russian for a home-screen app that reports only English, else the package's rule (detectLang).
 */
export function pickLanguage(saved: string | null, languages: readonly string[], standalone: boolean, enabled: readonly Lang[] = enabledLanguages()): Lang {
  if (isLang(saved) && enabled.includes(saved)) return saved
  // An English report from a home-screen app says nothing about the phone; Russian is the hub's own language.
  if (standalone && enabled.includes('ru') && languages.length > 0 && languages.every((l) => /^en\b/i.test(l))) return 'ru'
  return detectLang(null, languages, enabled)
}

/** startLanguage is pickLanguage for this browser. */
export function startLanguage(): Lang {
  let saved: string | null = null
  try {
    saved = localStorage.getItem('fh.lang')
  } catch {
    // storage blocked: detect
  }
  const languages = navigator.languages?.length ? navigator.languages : [navigator.language]
  const standalone = (navigator as Navigator & { standalone?: boolean }).standalone === true
  return pickLanguage(saved, languages.filter(Boolean), standalone)
}
