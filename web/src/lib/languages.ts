// The UI languages of Family Hub: plain data with no imports at all, because vite.config.ts and scripts/sync-locales.mjs
// read it as well (the first writes the lists into index.html for public/theme.js, which runs before the bundle).
// languages.test.ts checks ALL_LANGUAGES against the gatekeeper package's LANGUAGES.

/** ALL_LANGUAGES is every language the gatekeeper's UI package knows, in its order; the dev override turns them all on. */
export const ALL_LANGUAGES = ['en', 'ru', 'uk', 'de', 'pl', 'es', 'fr', 'it', 'pt-BR', 'nl', 'tr', 'ar', 'zh-Hans', 'zh-Hant'] as const

/**
 * ENABLED_LANGUAGES is the one place that decides which languages the hub offers, in the language page's order.
 * Release 1 keeps Russian and English; Release 2 switches it to ALL_LANGUAGES once the 12 other texts exist
 * (src/i18n/<code>.json, and the gatekeeper package's own).
 */
export const ENABLED_LANGUAGES = ['ru', 'en'] as const satisfies readonly (typeof ALL_LANGUAGES)[number][]

/** The dev override: in a build that is not the production one (`vite`, the mock build), localStorage `fh.languages` = `all`. */
export const LANGUAGES_OVERRIDE_KEY = 'fh.languages'
