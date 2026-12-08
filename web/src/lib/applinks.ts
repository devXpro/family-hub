import type { AppLinks } from '@devxpro/mcp-gatekeeper-ui'

// The hub hands the settings of its iPhone app to the page as two meta tags in index.html (internal/web: fh-app-scheme
// from FH_APP_SCHEME, fh-app-store-url from FH_APP_STORE_URL). The gatekeeper's UI package decides what each part
// offers («Открыть в приложении», «Скачать в App Store») and ignores a scheme or a store address it cannot use.

const content = (doc: Document, name: string): string | undefined =>
  doc.querySelector<HTMLMetaElement>(`meta[name="${name}"]`)?.content.trim() || undefined

/** readAppLinks is the `appLinks` prop of <GatekeeperApp>, from the page's meta tags: each part only when its tag has a value, undefined when neither does (the mock build has no tags: nothing shows). */
export function readAppLinks(doc: Document = document): AppLinks | undefined {
  const scheme = content(doc, 'fh-app-scheme')
  const appStoreUrl = content(doc, 'fh-app-store-url')
  if (!scheme && !appStoreUrl) return undefined
  return { ...(scheme && { scheme }), ...(appStoreUrl && { appStoreUrl }) }
}
