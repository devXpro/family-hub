// People on rows and pages (docs/CONTRACT.md "Tabs", the people palette): a person's colour comes from their id alone,
// so the same person has the same colour on every screen, in the web app and in the iPhone app.

import type { TabPerson } from './tabs'

/** One palette entry: the person's circle in light and in dark mode. */
export interface PeopleColor {
  light: string
  dark: string
}

/** PEOPLE_PALETTE is the contract's palette, in its order (docs/snippets/people-palette.json). */
export const PEOPLE_PALETTE: readonly PeopleColor[] = [
  { light: '#007AFF', dark: '#0A84FF' }, // blue
  { light: '#AF52DE', dark: '#BF5AF2' }, // purple
  { light: '#FF9500', dark: '#FF9F0A' }, // orange
  { light: '#FF2D55', dark: '#FF375F' }, // pink
  { light: '#30B0C7', dark: '#40C8E0' }, // teal
  { light: '#34C759', dark: '#30D158' }, // green
  { light: '#5856D6', dark: '#5E5CE6' }, // indigo
  { light: '#A2845E', dark: '#AC8E68' }, // brown
]

/** fnv1a32 is the 32-bit FNV-1a hash of the UTF-8 bytes of s. */
export function fnv1a32(s: string): number {
  let h = 0x811c9dc5
  for (const b of new TextEncoder().encode(s)) {
    h ^= b
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return h >>> 0
}

/** personColorIndex is the palette index of a person id. */
export const personColorIndex = (id: string): number => fnv1a32(id) % PEOPLE_PALETTE.length

/** personColorVars are the two CSS custom properties a circle reads, so one class draws both themes. */
export function personColorVars(id: string): Record<string, string> {
  const c = PEOPLE_PALETTE[personColorIndex(id)]
  return { '--person-light': c.light, '--person-dark': c.dark }
}

const graphemes = (s: string): string[] => Array.from(new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(s), (x) => x.segment)

/** initialOf is the person's letter: their own `initial`, else the first grapheme of the name, upper-cased. */
export function initialOf(p: Pick<TabPerson, 'name' | 'initial'>): string {
  const own = p.initial?.trim()
  const first = own ? graphemes(own)[0] : graphemes(p.name.trim())[0]
  return (first ?? '').toLocaleUpperCase()
}

/** orderedPeople puts the viewer first, the others in the order sent. */
export function orderedPeople<T extends { me?: boolean }>(people: readonly T[]): T[] {
  return [...people.filter((p) => p.me), ...people.filter((p) => !p.me)]
}
