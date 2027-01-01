// `?uneven=1` gives every endpoint of the mock hub its own fixed time, 80 to 1100 ms, so that two parts of one page
// never arrive together: what a page draws from several answers then shows as pieces, if it is not held for all of them.
// A number scales the times (`?uneven=0.2`: a fast network, 16 to 220 ms); `?uneven=0` turns it off. Kept for the tab.
// `?hang=/api/admin/alerts,/api/me` names reads that never answer (until the next address with a `hang`).

const KEY = 'fh.mock.uneven'
const HANG = 'fh.mock.hang'
let scale = 0
let hung: string[] = []

/** configureUneven reads `?uneven=` and `?hang=`, or what this tab was given before. */
export function configureUneven(q: URLSearchParams) {
  if (q.has('uneven')) sessionStorage.setItem(KEY, q.get('uneven') || '1')
  const n = Number(sessionStorage.getItem(KEY) ?? 0)
  scale = Number.isFinite(n) && n > 0 ? n : 0
  if (q.has('hang')) sessionStorage.setItem(HANG, q.get('hang') ?? '')
  hung = (sessionStorage.getItem(HANG) ?? '').split(',').filter(Boolean)
}

export const hangs = (method: string, path: string) => method === 'GET' && hung.includes(path)

export const uneven = () => scale > 0

/** The reads, in the order they match (the first wins); what is missing takes its time from its path. */
const TIMES: readonly (readonly [RegExp, number])[] = [
  [/^\/\.well-known\/family-hub$/, 620],
  [/^\/api\/me$/, 120],
  [/^\/api\/account$/, 300],
  [/^\/api\/account\/icons$/, 520],
  [/^\/api\/account\/icons\/[^/]+$/, 200],
  [/^\/api\/account\/connections$/, 720],
  [/^\/api\/account\/bundle$/, 900],
  [/^\/api\/account\/audit$/, 600],
  [/^\/api\/account\/tunnel$/, 1100],
  [/^\/api\/me\/passkeys$/, 450],
  [/^\/api\/me\/sessions$/, 820],
  [/^\/api\/me\/device-links$/, 1000],
  [/^\/api\/me\/notify$/, 650],
  [/^\/api\/me\/confirms$/, 960],
  [/^\/api\/admin\/modules$/, 360],
  [/^\/api\/admin\/modules\/kept$/, 1000],
  [/^\/api\/admin\/accounts$/, 840],
  [/^\/api\/admin\/allowlist$/, 700],
  [/^\/api\/admin\/alerts$/, 560],
  [/^\/api\/admin\/alerts\/telegram$/, 1060],
  [/^\/api\/admin\/resources$/, 760],
  [/^\/api\/admin\/resources\/disk$/, 1100],
  [/^\/api\/admin\/tunnel$/, 1040],
  [/^\/api\/admin\/audit$/, 600],
  [/^\/api\/admin\/modules\/[^/]+\/release$/, 980],
  [/^\/api\/admin\/modules\/[^/]+\/resources$/, 800],
  [/^\/api\/admin\/modules\/[^/]+\/workers$/, 1100],
  [/^\/api\/admin\/jobs\//, 400],
  [/^\/api\/account\/modules\/[^/]+\/tab$/, 420],
  [/^\/api\/account\/modules\/[^/]+\/tab\/page$/, 700],
  [/^\/api\/account\/modules\/[^/]+\/tab\/pages$/, 940],
  [/^\/api\/account\/modules\/[^/]+\/forms\//, 540],
  [/^\/api\/account\/modules\/[^/]+\/setup$/, 640],
  [/^\/api\/account\/modules\/[^/]+\/status$/, 920],
  [/^\/api\/oauth\/txn\/[^/]+$/, 480],
]
/** A write: the page waits for its one answer. */
const WRITE_MS = 400

/** unevenDelay is how long the answer to a request takes; what is no API call (the page's own files) takes nothing. */
export function unevenDelay(method: string, path: string): number {
  if (!path.startsWith('/api/') && !path.startsWith('/.well-known/')) return 0
  if (method !== 'GET') return WRITE_MS * scale
  const known = TIMES.find(([re]) => re.test(path))
  if (known) return known[1] * scale
  let h = 7
  for (const c of path) h = (h * 31 + c.charCodeAt(0)) % 1021
  return (80 + h) * scale
}
