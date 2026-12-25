// People on rows and pages (docs/CONTRACT.md "Tabs", the people palette): a person's colour is the palette index the
// hub gave them (`color`, the same on every screen of the web app and of the iPhone app); a person it gave none
// (a payload of an older hub) gets the index from their id, as before.

import type { TabPerson } from './tabs'

/** One palette entry: the person's colour in light and in dark mode, and the muted solid of a circle in dark mode. */
export interface PeopleColor {
  light: string
  dark: string
  /** the circle's fill in dark mode (`dark_solid`); the tinted monogram keeps `dark` */
  darkSolid: string
}

/** PEOPLE_PALETTE is the contract's palette, in its order (docs/snippets/people-palette.json). */
export const PEOPLE_PALETTE: readonly PeopleColor[] = [
  { light: '#007AFF', dark: '#0A84FF', darkSolid: '#2F6FC4' }, // blue
  { light: '#AF52DE', dark: '#BF5AF2', darkSolid: '#7F57AD' }, // purple
  { light: '#FF9500', dark: '#FF9F0A', darkSolid: '#C7862E' }, // orange
  { light: '#FF2D55', dark: '#FF375F', darkSolid: '#C24E68' }, // pink
  { light: '#30B0C7', dark: '#40C8E0', darkSolid: '#2A8698' }, // teal
  { light: '#34C759', dark: '#30D158', darkSolid: '#3E9E5C' }, // green
  { light: '#5856D6', dark: '#5E5CE6', darkSolid: '#5B5AB8' }, // indigo
  { light: '#A2845E', dark: '#AC8E68', darkSolid: '#8C7458' }, // brown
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

/** personColorIndex is the palette index of a person id (the fallback when the hub sent no `color`). */
export const personColorIndex = (id: string): number => fnv1a32(id) % PEOPLE_PALETTE.length

/** paletteIndex is the hub's `color` when it is a palette index, else the one of `fallbackKey` (a person's id, a monogram's key). */
export function paletteIndex(color: number | undefined, fallbackKey: string): number {
  return Number.isInteger(color) && color !== undefined && color >= 0 && color < PEOPLE_PALETTE.length ? color : personColorIndex(fallbackKey)
}

/**
 * personColorVars are the CSS custom properties a circle or a monogram reads, so one class draws both themes:
 * `--person-light` / `--person-dark` (the tinted monogram and the light circle) and `--person-dark-solid` (the circle in dark mode).
 */
export function personColorVars(person: { id: string; color?: number }): Record<string, string> {
  return colorVars(paletteIndex(person.color, person.id))
}

/** monogramColorVars are the same for a lead's monogram: its `key`, else the row's id, hashed. */
export function monogramColorVars(key: string): Record<string, string> {
  return colorVars(personColorIndex(key))
}

function colorVars(index: number): Record<string, string> {
  const c = PEOPLE_PALETTE[index]
  return { '--person-light': c.light, '--person-dark': c.dark, '--person-dark-solid': c.darkSolid }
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

/**
 * personColorOf is a person's avatar colour for the gatekeeper's screens (the sidebar, «Family», a member's sheet): the
 * hub's family order (`people_colors` of GET /api/account), so a person has one colour on every screen and in the
 * iPhone app; someone the account does not colour gets the palette colour of their id, as on a tab. Dark mode takes the
 * circle's muted solid (`dark_solid`), as PersonCircle does.
 */
export function personColorOf(colors: Record<string, number> | undefined, id: string): { light: string; dark: string } {
  const c = PEOPLE_PALETTE[paletteIndex(colors?.[id], id)]
  return { light: c.light, dark: c.darkSolid }
}
