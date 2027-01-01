// Starts the mock API in the browser (`npm run dev:mock`, `npm run preview:mock`). Only imported when MODE is "mock",
// so production builds contain none of it.

import { setupWorker } from 'msw/browser'
import { changeAll, configureFromUrl, failHandler, handlers, offlineHandler } from './handlers'
import { rotateKey } from './personal'

declare global {
  interface Window {
    /** Hooks for the screenshot and smoke tests (mock builds only). */
    __fhMock?: { setOffline: (v: boolean) => void; rotateKey: () => void; change: () => void; setFailing: (v: boolean) => void }
  }
}

export async function startMocks() {
  // The demo build lives under /demo/: its worker is served from there and controls only that path.
  const base = import.meta.env.BASE_URL
  configureFromUrl()
  const worker = setupWorker(...handlers)
  await worker.start({ onUnhandledFrame: 'bypass', quiet: true, serviceWorker: { url: `${base}mockServiceWorker.js`, options: { scope: base } } })
  // `?offline=1`: the app starts without the hub, until a test brings it back.
  if (new URLSearchParams(location.search).has('offline')) worker.use(offlineHandler)
  window.__fhMock = {
    setOffline: (v) => {
      if (v) worker.use(offlineHandler)
      else worker.resetHandlers()
    },
    // The personal module replaces its sealing key, as a real one does now and then: the next sealed value it gets
    // was sealed to the old key (key_expired).
    rotateKey,
    change: changeAll,
    setFailing: (v) => {
      if (v) worker.use(failHandler)
      else worker.resetHandlers()
    },
  }
}
