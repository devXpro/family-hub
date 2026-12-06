// Starts the mock API in the browser (`npm run dev:mock`, `npm run preview:mock`). Only imported when MODE is "mock",
// so production builds contain none of it.

import { setupWorker } from 'msw/browser'
import { configureFromUrl, handlers, offlineHandler } from './handlers'
import { rotateKey } from './personal'

declare global {
  interface Window {
    /** Hooks for the screenshot and smoke tests (mock builds only). */
    __fhMock?: { setOffline: (v: boolean) => void; rotateKey: () => void }
  }
}

export async function startMocks() {
  configureFromUrl()
  const worker = setupWorker(...handlers)
  await worker.start({ onUnhandledFrame: 'bypass', quiet: true, serviceWorker: { url: '/mockServiceWorker.js' } })
  window.__fhMock = {
    setOffline: (v) => {
      if (v) worker.use(offlineHandler)
      else worker.resetHandlers()
    },
    // The personal module replaces its sealing key, as a real one does now and then: the next sealed value it gets
    // was sealed to the old key (key_expired).
    rotateKey,
  }
}
