import { describe, expect, it } from 'vitest'
import { declaredKinds, devicesOf, isOn, rings, setRing, setSwitch, showNotifications, switchedModules, testKinds, withoutDevice, type NotifyDevice, type NotifyState } from './notify'

const phone: NotifyDevice = { id: 'dev_phone', platform: 'ios', name: 'iPhone', ring: true, alerts: true, created_at: '2026-12-01T10:00:00Z' }
const watch: NotifyDevice = { id: 'dev_watch', platform: 'watchos', name: 'Apple Watch', ring: true, alerts: false, created_at: '2026-12-01T10:00:00Z' }
const android: NotifyDevice = { id: 'dev_android', platform: 'android', name: 'Android phone', ring: true, alerts: false, created_at: '2026-12-01T10:00:00Z' }
const state = (over: Partial<NotifyState> = {}): NotifyState => ({
  push: true,
  modules: [
    { id: 'chores', name: 'Chores', kinds: ['call', 'alert'], alert: true, call: false },
    { id: 'photos', name: 'Photos', kinds: ['alert'], alert: true },
    { id: 'quiet', name: 'Quiet', kinds: [] },
    { id: 'none', name: 'None', kinds: null },
  ],
  devices: [phone, watch],
  ...over,
})

describe('the switches of a module', () => {
  it('are only the kinds it declared, notifications before calls', () => {
    const [chores, photos, quiet, none] = state().modules ?? []
    expect(declaredKinds(chores)).toEqual(['alert', 'call'])
    expect(declaredKinds(photos)).toEqual(['alert'])
    expect(declaredKinds(quiet)).toEqual([])
    expect(declaredKinds(none)).toEqual([])
  })

  it('leave out a module with nothing to switch', () => {
    expect(switchedModules(state()).map((m) => m.id)).toEqual(['chores', 'photos'])
    expect(switchedModules(undefined)).toEqual([])
    expect(switchedModules(state({ modules: null }))).toEqual([])
  })

  it('read on unless the hub says off', () => {
    const [chores, photos] = state().modules ?? []
    expect(isOn(chores, 'alert')).toBe(true)
    expect(isOn(chores, 'call')).toBe(false)
    expect(isOn({ ...photos, alert: undefined }, 'alert')).toBe(true)
  })

  it('change one kind of one module and nothing else', () => {
    const next = setSwitch(state(), 'chores', 'call', true)
    expect(next.modules?.[0]).toMatchObject({ alert: true, call: true })
    expect(next.modules?.[1]).toEqual(state().modules?.[1])
  })
})

describe('the devices', () => {
  it('every device takes a test call, only one with an alert token a test banner', () => {
    expect(testKinds(phone)).toEqual(['call', 'alert'])
    expect(testKinds(watch)).toEqual(['call'])
    expect(testKinds({ ...watch, alerts: true })).toEqual(['call', 'alert'])
  })

  it('an Android phone takes no test and does not ring without its FCM token, and both with it', () => {
    expect(testKinds(android)).toEqual([])
    expect(rings(android)).toBe(false)
    expect(testKinds({ ...android, alerts: true })).toEqual(['call', 'alert'])
    expect(rings({ ...android, alerts: true })).toBe(true)
    expect(rings(phone)).toBe(true)
    expect(rings(watch)).toBe(true)
  })

  it('change the ring of one and drop one', () => {
    expect(devicesOf(setRing(state(), 'dev_watch', false)).map((d) => [d.id, d.ring])).toEqual([
      ['dev_phone', true],
      ['dev_watch', false],
    ])
    expect(devicesOf(withoutDevice(state(), 'dev_phone')).map((d) => d.id)).toEqual(['dev_watch'])
    expect(devicesOf(undefined)).toEqual([])
  })
})

describe('the row on "Family"', () => {
  it('shows when the hub can send, or when the person already has a device', () => {
    expect(showNotifications(state())).toBe(true)
    expect(showNotifications(state({ devices: null }))).toBe(true)
    expect(showNotifications(state({ push: false }))).toBe(true)
  })

  it('stays away from a hub that cannot send and has no device, and while nothing is loaded', () => {
    expect(showNotifications(state({ push: false, devices: [] }))).toBe(false)
    expect(showNotifications(state({ push: false, devices: null }))).toBe(false)
    expect(showNotifications(undefined)).toBe(false)
  })
})
