// Module forms (docs/CONTRACT.md "Forms", DESIGN.md §8.9): the wire types of the hub's form routes, the client rule for
// what this web app can draw, and the date-time conversions of the `datetime` field. A setup step's fields follow the
// same rule, so it lives here for both.

import type { TabActionResult } from './tabs'
import type { Label, SealKey } from './types'

/** The field types this app draws. A form or setup step with another one (a newer contract) is not drawn at all. */
export const KNOWN_FIELD_TYPES: readonly string[] = ['text', 'secret', 'sealed', 'datetime']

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

/** setupFieldKnown: a setup field is a form field that is not a `datetime`, which the contract allows in forms only. */
export const setupFieldKnown = (f: { type: string; seal?: string }): boolean => f.type !== 'datetime' && fieldKnown(f)

/** One field of a form, as GET /api/account/modules/{id}/forms/{form} sends it. */
export interface FormField {
  key: string
  label: Label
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
  /** the module's prefill; text and datetime fields only */
  value?: string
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
