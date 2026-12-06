import type { Lang } from '@devxpro/mcp-gatekeeper-ui'

// The language of the UI before anyone chose one (DESIGN.md §8.6). The gatekeeper's UI package decides from
// navigator.languages alone: Russian for ru/uk/be, English otherwise. An iPhone home-screen web app breaks that rule:
// WebKit reports an English language there (e.g. "en-GB") whatever the phone speaks, so a Russian iPhone got the
// English UI. Family Hub decides once more at start (main.tsx), and public/theme.js applies the same rule to
// <html lang> before the first paint: keep the two in step.

/** pickLanguage is the UI language for a saved choice (localStorage "fh.lang"), the browser's languages and whether
 * the page runs as an iPhone home-screen app (navigator.standalone). */
export function pickLanguage(saved: string | null, languages: readonly string[], standalone: boolean): Lang {
  if (saved === 'ru' || saved === 'en') return saved
  if (languages.some((l) => /^(ru|uk|be)\b/i.test(l))) return 'ru'
  // An English report from a home-screen app says nothing about the phone; Russian is the hub's own language.
  if (standalone && languages.length > 0 && languages.every((l) => /^en\b/i.test(l))) return 'ru'
  return 'en'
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
