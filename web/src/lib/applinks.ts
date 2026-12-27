import type { AppLinks } from '@devxpro/mcp-gatekeeper-ui'

// The hub hands the settings of its app to the page as meta tags in index.html (internal/web: fh-app-scheme from
// FH_APP_SCHEME, fh-app-store-url from FH_APP_STORE_URL, fh-app-name from FH_APP_NAME, and fh-app-android "on" when the
// hub also serves the Android app, FH_APP_ANDROID_CERT_DIGESTS). The gatekeeper's UI package decides what each part
// offers ("Open in the app", "Download on the App Store"; on an Android phone only with `android`) and ignores a scheme,
// a store address, a name or a flag it cannot use. A name alone offers nothing: it only words the hint beside the
// scheme's button.

/** HubAppLinks is the `appLinks` prop with `android`, which a UI package that predates Android offers ignores. */
export type HubAppLinks = AppLinks & { android?: boolean }

const content = (doc: Document, name: string): string | undefined =>
  doc.querySelector<HTMLMetaElement>(`meta[name="${name}"]`)?.content.trim() || undefined

/** readAppLinks is the `appLinks` prop of <GatekeeperApp>, from the page's meta tags: each part only when its tag has a value, undefined when there is neither a scheme nor a store page (the mock build has no tags: nothing shows). `android` comes only with a scheme. */
export function readAppLinks(doc: Document = document): HubAppLinks | undefined {
  const scheme = content(doc, 'fh-app-scheme')
  const appStoreUrl = content(doc, 'fh-app-store-url')
  const name = content(doc, 'fh-app-name')
  const android = !!scheme && content(doc, 'fh-app-android') === 'on'
  if (!scheme && !appStoreUrl) return undefined
  return { ...(scheme && { scheme }), ...(appStoreUrl && { appStoreUrl }), ...(name && { name }), ...(android && { android }) }
}
