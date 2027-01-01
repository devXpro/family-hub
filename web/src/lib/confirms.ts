// Pending confirmations on the web (docs/PUSH.md "Confirmations", session routes): the wire types of
// GET /api/me/confirms and the rules of what the page offers. A confirmation is a module's question that a person
// answers with a decision. The web may deny any of them, and approve only one the hub marks `web`; anything else is
// approved on the iPhone (the signed answer needs the phone's key).

/** The receiver a confirmation hands a login or a value to, when its bundle names one. */
export interface ConfirmReceiver {
  name: string
  /** the receiver's key fingerprint, four groups of four characters */
  fingerprint: string
}

/** One open confirmation of the viewer, as GET /api/me/confirms sends it (newest first). */
export interface Confirm {
  id: string
  /** the module's id and its name, as the hub knows it */
  module: string
  module_name: string
  title: string
  lines?: string[] | null
  /** the short code the requesting side shows too: the person compares the two */
  code?: string
  requires: 'device' | 'any'
  created_at: string
  expires_at: string
  /** the web app may approve it: `requires: any` and no bundle */
  web: boolean
  receiver?: ConfirmReceiver | null
}

/** GET /api/me/confirms (Go encodes an empty list as null) */
export interface ConfirmList {
  confirms: Confirm[] | null
}

export type Decision = 'approved' | 'denied'

/** openConfirms is the confirmations that have not run out by `now` (ms): the hub drops them a little later than the clock. */
export function openConfirms(list: ConfirmList | null | undefined, now: number): Confirm[] {
  return (list?.confirms ?? []).filter((c) => new Date(c.expires_at).getTime() > now)
}

/** canApproveHere: the web approves only what the hub says it may (the hub checks it again and answers 403 device_required). */
export const canApproveHere = (c: Confirm): boolean => c.web && c.requires === 'any'
