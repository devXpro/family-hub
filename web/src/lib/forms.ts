// Module forms (docs/CONTRACT.md "Forms", DESIGN.md §8.9): the wire types of the hub's form routes, the client rule for
// what this web app can draw, and the date-time conversions of the `datetime` field. A setup step's fields follow the
// same rule, so it lives here for both.

import type { TabActionResult } from './tabs'
import type { Label, SealKey } from './types'

/** The field types this app draws. A form or setup step with another one (a newer contract) is not drawn at all. */
export const KNOWN_FIELD_TYPES: readonly string[] = ['text', 'secret', 'sealed', 'datetime', 'textarea', 'emoji', 'choice', 'people']

/** The field types of module forms only (never of a setup step), like `datetime`: a hub of v1.13.0 and later validates them. */
export const FORM_ONLY_FIELD_TYPES: readonly string[] = ['datetime', 'textarea', 'emoji', 'choice', 'people']

/** The `seal` values this app understands: absent or "module" (sealed to the module's key). */
const KNOWN_SEALS = ['', 'module']

/**
 * fieldKnown: the client rule of the contract. A field of an unknown `type`, or with a `seal` this app does not know
 * (sealing to the person's own device, say), is never drawn and never sent: the app would otherwise seal a value to the
 * wrong place, or send it in the clear.
 */
export function fieldKnown(f: { type: string; seal?: string }): boolean {
  return KNOWN_FIELD_TYPES.includes(f.type) && KNOWN_SEALS.includes(f.seal ?? '')
}

/**
 * setupFieldKnown: a setup field is a form field of a type the contract allows in setup (not `datetime` and the newer
 * form-only types), or a `code` field (setup only, never sealed).
 */
export const setupFieldKnown = (f: { type: string; seal?: string }): boolean =>
  f.type === 'code' ? !f.seal : !FORM_ONLY_FIELD_TYPES.includes(f.type) && fieldKnown(f)

/** An option of a `choice` or `people` field, as the hub sends it: the label is already a plain string in the request's language. */
export interface FormOption {
  id: string
  label: string
  emoji?: string
  /** people fields: the person's initial */
  initial?: string
  /** people fields: the viewer */
  me?: boolean
  /** people fields: the palette index (0-7) the hub gave the person; absent: the colour comes from the id */
  color?: number
}

/** One field of a form, as GET /api/account/modules/{id}/forms/{form} sends it. */
export interface FormField {
  key: string
  label: Label
  /** one line under the input, per language (the hub sends it as it is); also its description for assistive tech */
  help?: Label
  /** a SetupFieldType, or a newer one (see fieldKnown) */
  type: string
  required?: boolean
  /** an HTML autocomplete token of docs/snippets/autocomplete.json, put on the input as it is */
  autocomplete?: string
  /** see fieldKnown */
  seal?: string
  /** "qr" on a text field: the iPhone app offers its camera; the web draws the plain input */
  scan?: string
  /** "receiver" on a text field: the iPhone app keeps the value it sent to check a pairing; the web ignores it */
  pins?: string
  /** the module's prefill: the text of a text, textarea, emoji and datetime field; the option id of a choice; the ids of a people field joined by "," */
  value?: string
  /** the options of a `choice` or `people` field (the module's per-opening ones replace the manifest's, the hub resolves labels) */
  options?: FormOption[] | null
}

/** GET /api/account/modules/{id}/forms/{form}: the manifest's form (every text per language) with the module's state. */
export interface FormDef {
  id: string
  title: Record<string, string>
  description?: Record<string, string>
  submit?: Record<string, string>
  fields: FormField[] | null
  /** the module's key, while the form has a sealed field */
  key?: SealKey | null
  /** one sentence of the module's, shown above the fields */
  notice?: string
}

/** The ids of the action that opened a form (the module needs them to edit a row); section and row are "" for a document action. */
export interface FormOpener {
  section: string
  row: string
  action: string
}

/** POST /api/account/modules/{id}/forms/{form}: sealed values are sealed, nothing else is changed. */
export interface FormRequest extends FormOpener {
  values: Record<string, string>
}

/** The answer of a successful POST is a tab action's. */
export type FormResult = TabActionResult

/** formsPath is the hub's route of a form of module id (under /api). */
export const formsPath = (id: string, form: string) => `/account/modules/${encodeURIComponent(id)}/forms/${encodeURIComponent(form)}`

/** The `seal` of a field the web can never take: its value is sealed to the person's own iPhone, in the app. */
export const SEAL_DEVICE = 'device'

/** deviceOnly: a field sealed to the person's own device (`seal: device`), which only the iPhone app can fill. */
export const deviceOnly = (f: { seal?: string }): boolean => f.seal === SEAL_DEVICE

/** What the web does with a form: draw it, say "Use the Family Hub app on your iPhone", or say "Update needed". */
export type FormVerdict = 'ready' | 'device' | 'update'

/**
 * formVerdict applies the client rule to a whole form. One field sealed to the device makes the form the app's, and
 * the web sends nothing, not even the other fields (the module would take a submission that lost its sealed values);
 * a field of an unknown type or seal (a newer contract) is "update needed" first, as the web may not know what else
 * the form needs.
 */
export function formVerdict(fields: readonly { type: string; seal?: string }[] | null | undefined): FormVerdict {
  const all = fields ?? []
  if (!all.every((f) => (deviceOnly(f) && KNOWN_FIELD_TYPES.includes(f.type)) || fieldKnown(f))) return 'update'
  return all.some(deviceOnly) ? 'device' : 'ready'
}

/** formReady: every field of the form is one this app draws; false = say why in the sheet and send nothing. */
export const formReady = (fields: readonly { type: string; seal?: string }[] | null | undefined): boolean => formVerdict(fields) === 'ready'

/**
 * inputAttrs are the attributes of the input of a module field, for the setup sheet and for a form's rows alike: its
 * type, whether it hides what is typed, and what the browser and password managers are told.
 */
export function inputAttrs(field: { type: string; autocomplete?: string }) {
  const sealed = field.type === 'sealed'
  const token = field.autocomplete
  // A phone number gets the phone's dial pad.
  const tel = token === 'tel'
  return {
    type: field.type === 'datetime' ? 'datetime-local' : tel ? 'tel' : undefined,
    inputMode: tel ? 'tel' : undefined,
    secret: field.type === 'secret' || sealed,
    // Without a token the browser is told to keep out; a secret asks for a new password, never the hub's own.
    autoComplete: token ?? (field.type === 'secret' ? 'new-password' : 'off'),
    // Password managers keep away from a sealed field that names no token: they would fill in the hub's own sign-in,
    // or save the value under the hub's address. A module that names one asked for the help.
    'data-1p-ignore': (sealed && !token) || undefined,
    'data-lpignore': sealed && !token ? 'true' : undefined,
    'data-bwignore': (sealed && !token) || undefined,
    autoCapitalize: 'none',
    autoCorrect: 'off',
    spellCheck: false,
  } as const
}

// ---------------------------------------------------------------- datetime

const pad = (n: number, width = 2) => String(n).padStart(width, '0')

/**
 * toLocalInput is an RFC 3339 date-time (any offset) as the value of an <input type="datetime-local"> in the browser's
 * time zone: "2026-12-12T09:00". "" for anything that is not a date-time.
 */
export function toLocalInput(rfc: string | undefined): string {
  if (!rfc) return ''
  const d = new Date(rfc)
  if (Number.isNaN(d.getTime())) return ''
  return `${pad(d.getFullYear(), 4)}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/**
 * toRfc3339 is the value of a datetime-local input (the browser's time zone) as an RFC 3339 date-time with that zone's
 * UTC offset at that moment: "2026-12-12T09:00:00+01:00". undefined for anything that is not a local date-time.
 */
export function toRfc3339(local: string): string | undefined {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?$/.test(local)) return undefined
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return undefined
  const off = -d.getTimezoneOffset()
  const sign = off < 0 ? '-' : '+'
  const abs = Math.abs(off)
  return (
    `${pad(d.getFullYear(), 4)}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}` +
    `${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`
  )
}

// ---------------------------------------------------------------- the newer field types

/** What a `choice` or `people` field offers. */
export type ChoiceOption = FormOption

/** fieldOptions are the options of a field, as the hub sent them. */
export const fieldOptions = (field: Pick<FormField, 'options'>): ChoiceOption[] => field.options ?? []

/** idsOf splits the value of a people field. */
export const idsOf = (value: string): string[] => value.split(',').filter(Boolean)

/** toggledIds is the value of a people field after one option is switched: ids joined by "," in the options' order, no repeats. */
export function toggledIds(value: string, options: readonly { id: string }[], id: string): string {
  const on = new Set(idsOf(value))
  if (on.has(id)) on.delete(id)
  else on.add(id)
  return options.filter((o) => on.has(o.id)).map((o) => o.id).join(',')
}

const EMOJI = /\p{Extended_Pictographic}|\p{Regional_Indicator}|[#*0-9]\uFE0F?\u20E3/u

const segmentsOf = (s: string): string[] => Array.from(new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(s), (x) => x.segment)

/** isOneEmoji: the text is exactly one grapheme that is an emoji. */
export function isOneEmoji(s: string): boolean {
  const g = segmentsOf(s)
  return g.length === 1 && EMOJI.test(g[0])
}

/** lastEmoji is what an emoji field keeps of what was typed: its last emoji, "" when there is none (letters never stay). */
export function lastEmoji(typed: string): string {
  const found = segmentsOf(typed).filter((g) => EMOJI.test(g))
  return found[found.length - 1] ?? ''
}

/** emojiTitleHeader: the form starts with an emoji field and a text field, which are drawn side by side at the top. */
export const emojiTitleHeader = (fields: readonly { type: string }[]): boolean => fields[0]?.type === 'emoji' && fields[1]?.type === 'text'
