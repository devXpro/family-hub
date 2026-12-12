// Pushes and calls on the web (docs/PUSH.md, "Switches" and "Devices"): the wire types of GET /api/me/notify and the
// rules of what the page shows. The web lists and switches devices but registers none: only the apps do.

/** The two kinds a module may declare in its manifest's `notify`: "Notifications" and "Calls". */
export type NotifyKind = 'alert' | 'call'

/** KINDS is the order the switches are drawn in. */
export const KINDS: readonly NotifyKind[] = ['alert', 'call']

/** One module that notifies, with only the kinds it declared; a switch never set reads on. */
export interface NotifyModule {
  id: string
  name: string
  kinds: NotifyKind[] | null
  alert?: boolean
  call?: boolean
}

/**
 * The public keys a phone made for confirmations, as fingerprints (docs/PUSH.md "Device keys"): four groups of four
 * characters each. A device without keys cannot confirm and has none of this.
 */
export interface DeviceKeys {
  /** the key that signs the phone's answers */
  sign: string
  /** the key that opens what is sealed to the phone */
  agree: string
  /** when the keys were set */
  set_at: string
}

/** One install of the app (or of its watch app) of the viewer on this hub. */
export interface NotifyDevice {
  id: string
  platform: 'ios' | 'watchos' | 'android'
  /** the kind of device, never the person's own name for it: iPhone, Apple Watch or Android phone */
  name: 'iPhone' | 'Apple Watch' | 'Android phone'
  /** "Ring this device" */
  ring: boolean
  /** it has an alert token, so it takes notifications */
  alerts: boolean
  /** the fingerprints of its confirmation keys, once it has made them; shown read-only */
  keys?: DeviceKeys
  created_at: string
  last_used_at?: string
}

/** GET /api/me/notify */
export interface NotifyState {
  /** the hub can send; without it the app offers nothing */
  push: boolean
  modules: NotifyModule[] | null
  devices: NotifyDevice[] | null
}

/** declaredKinds are the switches a module has: its declared kinds, once each, in the page's order. */
export function declaredKinds(m: Pick<NotifyModule, 'kinds'>): NotifyKind[] {
  const own = m.kinds ?? []
  return KINDS.filter((k) => own.includes(k))
}

/** isOn: a switch never set is on (the hub leaves the field out then, or sends true). */
export const isOn = (m: NotifyModule, kind: NotifyKind): boolean => m[kind] !== false

/** switchedModules are the modules that have at least one switch to draw. */
export const switchedModules = (n: NotifyState | undefined): NotifyModule[] => (n?.modules ?? []).filter((m) => declaredKinds(m).length > 0)

/** devicesOf is the viewer's devices, in the order the hub gave them. */
export const devicesOf = (n: NotifyState | undefined): NotifyDevice[] => n?.devices ?? []

/** showNotifications: the row on "Family" shows only when the hub can send or the person already has devices. */
export const showNotifications = (n: NotifyState | undefined): boolean => !!n && (n.push || devicesOf(n).length > 0)

/**
 * testKinds are the tests a device can take: every Apple device rings, and only one with an alert token gets a banner.
 * An Android phone takes both through its one FCM token (then `alerts` is true), and neither without one.
 */
export const testKinds = (d: NotifyDevice): NotifyKind[] => {
  if (d.platform === 'android') return d.alerts ? ['call', 'alert'] : []
  return d.alerts ? ['call', 'alert'] : ['call']
}

/** rings: the device can ring, so "Ring this device" means something; an Android phone only with its FCM token. */
export const rings = (d: NotifyDevice): boolean => d.platform !== 'android' || d.alerts

/** setSwitch is the state with one switch changed (the optimistic update; the module and kind must exist). */
export function setSwitch(n: NotifyState, module: string, kind: NotifyKind, on: boolean): NotifyState {
  return { ...n, modules: (n.modules ?? []).map((m) => (m.id === module ? { ...m, [kind]: on } : m)) }
}

/** setRing is the state with one device's ring switch changed. */
export function setRing(n: NotifyState, device: string, ring: boolean): NotifyState {
  return { ...n, devices: devicesOf(n).map((d) => (d.id === device ? { ...d, ring } : d)) }
}

/** withoutDevice is the state after a device was deleted. */
export function withoutDevice(n: NotifyState, device: string): NotifyState {
  return { ...n, devices: devicesOf(n).filter((d) => d.id !== device) }
}
