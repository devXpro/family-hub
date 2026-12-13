// The data set of the public web demo (`vite build --mode demo`): the scenario "demo" is the owner's view with
// everything switched on (a module with a tab, row pages and forms, a personal setup, open confirmations, the admin
// pages), told with neutral names. The smoke tests never use it, so their data stays as it is.

import { ago, ahead, commitOf, NOTES, type MockState } from './data'

const H = 3_600_000
const D = 24 * H

/**
 * ids and words of the shared seed replaced all over the state: names that point at nobody in particular, and the words
 * of the module with a tab, whose pages are reminders (its nav entry and questions say so too).
 */
const RENAMED: [string, string][] = [
  ['Home chores', 'Reminders'],
  ['Who does what around the house this week.', 'Reminders for the family, with calls.'],
  ['Hand over the chores?', 'Hand over the reminders?'],
  ['Obowiązki', 'Przypomnienia'],
  ['Chores', 'Reminders'],
  ['acc_kowalscy', 'acc_browns'],
  ['acc_nowak', 'acc_greens'],
  ['per_marek', 'per_riley'],
  ['per_ola', 'per_sam'],
  ['per_kuba', 'per_eve'],
  ['per_bob', 'per_bella'],
  ['pk_bob', 'pk_bella'],
  ['grt_bob_school', 'grt_bella_school'],
  ['inv_recovery_bob', 'inv_recovery_bella'],
  ['ntf_bob', 'ntf_bella'],
  ['Bob', 'Bella'],
]

/** applyDemo turns the seed of "tabs-pages" with confirmations into the demo's state. */
export function applyDemo(s: MockState): MockState {
  const fam = 'acc_family'
  // A family of four, the people of the module's own pages.
  s.people = s.people.map((p) => {
    const name: Record<string, string> = { per_bob: 'Bella', per_marek: 'Riley', per_ola: 'Sam', per_kuba: 'Eve' }
    return name[p.id] ? { ...p, name: name[p.id] } : p
  })
  s.people.splice(2, 0, { id: 'per_carlos', account: fam, name: 'Carlos', role: 'member', superadmin: false, joined_at: ago(30 * D) }, { id: 'per_dana', account: fam, name: 'Dana', role: 'member', superadmin: false, joined_at: ago(21 * D) })
  s.invites = s.invites.map((i) => (i.id === 'inv_grandma' ? { ...i, name: 'Grandma' } : i))
  s.passkeys.push({ id: 'pk_dana', person: 'per_dana', name: 'iPhone', created_at: ago(21 * D), last_used_at: ago(2 * H) })

  // A personal service on for the family: Bella has set up her own notebook, Alice not yet.
  s.modules.push({
    id: 'notes',
    repo: 'github.com/example/notes-module',
    path: '',
    commit: commitOf('notes-0.3.0'),
    state: 'running',
    deployed_at: ago(D),
    visibility: { all: false, accounts: [fam] },
    manifest: NOTES,
  })
  s.allowlist.push('github.com/example/notes-module@main')
  s.switches.push({ account: fam, module: 'notes', enabled: true, set: {}, healthy: true })
  s.personal = [{ account: fam, person: 'per_bob', module: 'notes', set: { login: true }, configured: true }]

  // Questions that wait for a visitor who looks around for a while.
  for (const c of s.confirms ?? []) c.expires_at = ahead(6 * H)

  // The seed's ids and names go through one pass, so no page shows a stray name.
  let text = JSON.stringify(s)
  for (const [from, to] of RENAMED) text = text.split(from).join(to)
  return JSON.parse(text) as MockState
}
