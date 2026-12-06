import { configure, i18n } from '@devxpro/mcp-gatekeeper-ui'
import { HouseHeart } from 'lucide-react'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './styles/index.css'
import { App } from './App'
import en from './i18n/en.json'
import ru from './i18n/ru.json'
import { startLanguage } from './lib/lang'

// The brand: core.Brand.CSRFHeader of the Go side, the localStorage prefix ("fh.theme", "fh.lang", as public/theme.js
// reads them) and the app icon's glyph; Family Hub's strings go on top of the package's. configure() also applies
// the saved appearance.
configure({ brand: { csrfHeader: 'X-Family-Hub', storagePrefix: 'fh', icon: HouseHeart }, strings: { ru, en } })

// The language before the first render: a choice made in Семья → Язык, else the phone's, read as lib/lang.ts says (an
// iPhone home-screen app reports English whatever the phone speaks). Not saved: it is no choice.
const lang = startLanguage()
if (i18n.language !== lang) void i18n.changeLanguage(lang)
document.documentElement.lang = lang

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
}
