import { readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { msw } from 'msw/vite'
import type { Plugin } from 'vite'
import { defineConfig } from 'vite'
import { ALL_LANGUAGES, ENABLED_LANGUAGES } from './src/lib/languages.ts'

// The production CSP lives with the Go handler that sends it (internal/web/csp.txt); the mock preview sends the same
// one, so the browser tests run under the real policy. The one difference: production registers no worker
// (worker-src 'none'), while the mock build runs MSW's service worker, so the mock preview allows its own origin.
const csp = readFileSync(fileURLToPath(new URL('../internal/web/csp.txt', import.meta.url)), 'utf8').trim()
const mockCsp = csp.replace("worker-src 'none'", "worker-src 'self'")

const outDir = fileURLToPath(new URL('../internal/web/dist', import.meta.url))

// keepGitkeep restores internal/web/dist/.gitkeep after a build empties the directory, so `go:embed` always has a
// file to embed and git keeps the directory.
function keepGitkeep(): Plugin {
  return {
    name: 'family-hub-keep-gitkeep',
    apply: 'build',
    closeBundle() {
      writeFileSync(`${outDir}/.gitkeep`, '')
    },
  }
}

// languageMeta writes the languages the hub offers into index.html (src/lib/languages.ts), where public/theme.js reads
// them before the first paint, so the bundle and the pre-paint script cannot disagree. Outside a production build the
// list of all of them follows, for the dev override (localStorage fh.languages = all).
function languageMeta(mode: string): Plugin {
  // The demo offers all of them, whatever the production list is.
  const offered = mode === 'demo' ? ALL_LANGUAGES : ENABLED_LANGUAGES
  return {
    name: 'family-hub-language-meta',
    transformIndexHtml() {
      const tag = (name: string, list: readonly string[]) => ({ tag: 'meta', attrs: { name, content: list.join(',') }, injectTo: 'head-prepend' as const })
      return [tag('fh-languages', offered), ...(mode === 'production' ? [] : [tag('fh-languages-dev', ALL_LANGUAGES)])]
    },
  }
}

// demoPage turns the mock page into the public demo's: it asks search engines to stay away, and drops the manifest (the
// demo is not an app to install; its scope would be the whole site).
function demoPage(): Plugin {
  return {
    name: 'family-hub-demo-page',
    transformIndexHtml: (html) => html.replace(/\s*<link rel="manifest"[^>]*>/, ''),
  }
}

// demoRouter gives the demo its place on the site. The gatekeeper's UI package creates its browser router without a
// basename, and the demo lives under /demo/, so the one call is rewritten while the package is compiled into the demo
// build (and only there). The "next" address the shell keeps for a sign-in drops the prefix for the same reason.
function demoRouter(): Plugin {
  // A replacement that finds nothing would build a demo whose router has no basename, without a word: it throws instead.
  const swap = (code: string, id: string, from: string, to: string) => {
    if (!code.includes(from)) throw new Error(`demoRouter: "${from}" is not in ${id}; the gatekeeper UI package changed, update the demo build in vite.config.ts`)
    return code.replace(from, to)
  }
  const done = new Set<string>()
  return {
    name: 'family-hub-demo-router',
    enforce: 'pre',
    // Both files must have been rewritten: a moved file is as silent as a changed string.
    buildEnd() {
      if (done.size !== 2) throw new Error('demoRouter: GatekeeperApp.tsx and AppShell.tsx of the gatekeeper UI package were not both rewritten; update the demo build in vite.config.ts')
    },
    transform(code, id) {
      if (id.endsWith('/app/GatekeeperApp.tsx')) {
        done.add('app')
        return swap(code, id, 'createBrowserRouter(gatekeeperRoutes({ routes, publicRoutes, indexRoute }))', "createBrowserRouter(gatekeeperRoutes({ routes, publicRoutes, indexRoute }), { basename: '/demo' })")
      }
      if (id.endsWith('/features/shell/AppShell.tsx')) {
        done.add('shell')
        return swap(code, id, 'window.location.pathname + window.location.search', "window.location.pathname.replace(/^\\/demo(?=\\/|$)/, '') + window.location.search")
      }
      return undefined
    },
  }
}

export default defineConfig(({ mode }) => {
  // The demo build is the mock build on a path: same mock API in the page, a demo data set (scenario "demo"), a banner,
  // base /demo/. The gatekeeper's UI package fakes the passkey prompt only when MODE is "mock", so the demo says so.
  const demo = mode === 'demo'
  const mock = mode === 'mock' || demo
  return {
    // The SPA lives at the root of the hub; Vite's SPA fallback serves index.html for its routes. The demo lives at /demo/.
    base: demo ? '/demo/' : '/',
    ...(demo && { define: { 'import.meta.env.MODE': '"mock"', 'import.meta.env.VITE_FH_DEMO': '"1"' } }),
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    plugins: [react(), tailwindcss(), languageMeta(mode), mock && msw({ mode: 'worker-only' }), demo && demoPage(), demo && demoRouter(), !mock && keepGitkeep()],
    build: {
      outDir: demo ? '.demo-dist' : mock ? '.mock-dist' : outDir,
      emptyOutDir: true,
      assetsInlineLimit: 0,
      sourcemap: false,
      reportCompressedSize: false,
      // Libraries change less often than the app: separate chunks stay cached across hub updates.
      rolldownOptions: {
        output: {
          codeSplitting: {
            groups: [
              { name: 'react', test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/, priority: 30 },
              { name: 'router', test: /node_modules[\\/]react-router[\\/]/, priority: 30 },
              { name: 'motion', test: /node_modules[\\/](motion|framer-motion|motion-dom|motion-utils)[\\/]/, priority: 30 },
              // qrcode stays in the lazy chunks that show invite links. The gatekeeper's UI package is the app's own
              // screens as sources: it is split like src/, so its lazy parts (the QR code) stay lazy.
              { name: 'vendor', test: /node_modules[\\/](?!qrcode|dijkstrajs|@devxpro[\\/]mcp-gatekeeper-ui[\\/])/, priority: 10 },
            ],
          },
        },
      },
    },
    server: {
      port: 5173,
      // Against a real hub on :8080. changeOrigin keeps the hub's Host check happy; the Origin header stays the dev
      // origin, so mutating calls need a hub that trusts it.
      proxy: mock ? undefined : { '/api': { target: 'http://127.0.0.1:8080', changeOrigin: true } },
    },
    preview: {
      port: 4173,
      headers: { 'Content-Security-Policy': mock ? mockCsp : csp },
    },
  }
})
