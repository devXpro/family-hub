// Family Hub's own strings, one flat key map per language of the gatekeeper's UI package (14 files). ru.json and en.json
// are written by hand and complete; the other 12 hold every key of en.json with "" (not translated yet: English
// shows), kept in line by `npm run i18n:sync`. src/i18n/i18n.test.ts checks them all.
import type { Strings } from '@devxpro/mcp-gatekeeper-ui'
import ar from './ar.json'
import de from './de.json'
import en from './en.json'
import es from './es.json'
import fr from './fr.json'
import it from './it.json'
import nl from './nl.json'
import pl from './pl.json'
import ptBR from './pt-BR.json'
import ru from './ru.json'
import tr from './tr.json'
import uk from './uk.json'
import zhHans from './zh-Hans.json'
import zhHant from './zh-Hant.json'

export const strings: Strings = { en, ru, uk, de, pl, es, fr, it, 'pt-BR': ptBR, nl, tr, ar, 'zh-Hans': zhHans, 'zh-Hant': zhHant }
