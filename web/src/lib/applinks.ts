import type { AppLinks } from '@devxpro/mcp-gatekeeper-ui'

// The hub hands the settings of its iPhone app to the page as meta tags in index.html (internal/web: fh-app-scheme from
// FH_APP_SCHEME, fh-app-store-url from FH_APP_STORE_URL, fh-app-name from FH_APP_NAME). The gatekeeper's UI package
// decides what each part offers («Открыть в приложении», «Копировать ссылку», «Скачать в App Store») and ignores a scheme,
// a store address or a name it cannot use. A name alone offers nothing: it only words the hint beside the scheme's button.

const content = (doc: Document, name: string): string | undefined =>
  doc.querySelector<HTMLMetaElement>(`meta[name="${name}"]`)?.content.trim() || undefined

/** readAppLinks is the `appLinks` prop of <GatekeeperApp>, from the page's meta tags: each part only when its tag has a value, undefined when there is neither a scheme nor a store page (the mock build has no tags: nothing shows). */
export function readAppLinks(doc: Document = document): AppLinks | undefined {
  const scheme = content(doc, 'fh-app-scheme')
  const appStoreUrl = content(doc, 'fh-app-store-url')
  const name = content(doc, 'fh-app-name')
  if (!scheme && !appStoreUrl) return undefined
  return { ...(scheme && { scheme }), ...(appStoreUrl && { appStoreUrl }), ...(name && { name }) }
}
