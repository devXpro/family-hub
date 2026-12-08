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
  return {
    name: 'family-hub-language-meta',
    transformIndexHtml() {
      const tag = (name: string, list: readonly string[]) => ({ tag: 'meta', attrs: { name, content: list.join(',') }, injectTo: 'head-prepend' as const })
      return [tag('fh-languages', ENABLED_LANGUAGES), ...(mode === 'production' ? [] : [tag('fh-languages-dev', ALL_LANGUAGES)])]
    },
  }
}

export default defineConfig(({ mode }) => {
  const mock = mode === 'mock'
  return {
    // The SPA lives at the root of the hub; Vite's SPA fallback serves index.html for its routes.
    base: '/',
    resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
    plugins: [react(), tailwindcss(), languageMeta(mode), mock && msw({ mode: 'worker-only' }), !mock && keepGitkeep()],
    build: {
      outDir: mock ? '.mock-dist' : outDir,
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
