import { api, configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { HouseHeart } from 'lucide-react'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './styles/index.css'
import { App } from './App'
import { strings } from './i18n'
import { nameBundleConnections } from './lib/bundle'
import { enabledLanguages, startLanguage } from './lib/lang'

// The brand: core.Brand.CSRFHeader of the Go side, the localStorage prefix ("fh.theme", "fh.lang", as public/theme.js
// reads them) and the app icon's glyph; Family Hub's strings go on top of the package's. The languages on offer are
// lib/languages.ts's one list (a dev override turns all 14 on). configure() also applies the saved appearance, and its
// promise resolves once the starting language is loaded, so the first render is already in it.
// The public web demo (`vite build --mode demo`) is the only build where VITE_FH_DEMO is set; elsewhere its branches
// are dropped at build time, with the demo's strings, banner and data.
const demo = import.meta.env.VITE_FH_DEMO === '1'

await configure({
  brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart },
  strings: demo ? (await import('./i18n/demo')).withDemoStrings(strings) : strings,
  languages: enabledLanguages(),
})

// The bundle's connections are named «Family Hub» wherever the package lists them.
nameBundleConnections(api)

// The language before the first render: a choice made in "Family → Language", else the phone's, read as lib/lang.ts says (an
// iPhone home-screen app reports English whatever the phone speaks). Not saved: it is no choice. i18next sets
// <html lang> and <html dir> when the language is there.
const lang = startLanguage()
if (i18n.language !== lang) await i18n.changeLanguage(lang)

// The mock API runs only in `--mode mock` builds; MODE is a build-time constant, so production drops this branch.
if (import.meta.env.MODE === 'mock') {
  const { startMocks } = await import('./mocks/browser')
  await startMocks()
}

const root = document.getElementById('root')
if (root) {
  createRoot(root).render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
  if (demo) {
    const { DemoBanner } = await import('./components/ui/demo-banner')
    const banner = document.createElement('div')
    document.body.append(banner)
    createRoot(banner).render(<DemoBanner />)
  }
}
