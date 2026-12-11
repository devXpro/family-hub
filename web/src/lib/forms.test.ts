import { afterEach, describe, expect, it } from 'vitest'
import { deviceOnly, fieldKnown, formReady, formsPath, formVerdict, KNOWN_FIELD_TYPES, setupFieldKnown, toLocalInput, toRfc3339 } from './forms'

// The client rule of the contract (a field this app does not know is never drawn) and the date-time conversions of
// the `datetime` field. The zone is the one of the machine in production, so these tests set it themselves.

const zone = process.env.TZ
afterEach(() => {
  if (zone === undefined) delete process.env.TZ
  else process.env.TZ = zone
})

describe('fieldKnown, formReady', () => {
  it('knows the four types, with the seal absent or "module"', () => {
    expect(KNOWN_FIELD_TYPES).toEqual(['text', 'secret', 'sealed', 'datetime'])
    for (const type of KNOWN_FIELD_TYPES) {
      expect(fieldKnown({ type }), type).toBe(true)
      expect(fieldKnown({ type, seal: 'module' }), type).toBe(true)
      expect(fieldKnown({ type, seal: '' }), type).toBe(true)
    }
  })

  it('does not know another type, nor a seal other than "module"', () => {
    for (const type of ['color', 'select', 'multiline', '', 'TEXT']) expect(fieldKnown({ type }), type).toBe(false)
    for (const seal of ['device', 'Module', 'hpke']) expect(fieldKnown({ type: 'sealed', seal }), seal).toBe(false)
  })

  it('a setup field is never a datetime', () => {
    expect(setupFieldKnown({ type: 'text' })).toBe(true)
    expect(setupFieldKnown({ type: 'sealed', seal: 'module' })).toBe(true)
    expect(setupFieldKnown({ type: 'datetime' })).toBe(false)
    expect(setupFieldKnown({ type: 'color' })).toBe(false)
  })

  it('a form is ready only when every one of its fields is known', () => {
    expect(formReady([{ type: 'text' }, { type: 'sealed', seal: 'module' }])).toBe(true)
    expect(formReady([{ type: 'text' }, { type: 'color' }])).toBe(false)
    expect(formReady([{ type: 'text' }, { type: 'sealed', seal: 'device' }])).toBe(false)
    expect(formReady(null)).toBe(true)
    expect(formReady([])).toBe(true)
  })

  it('the verdict: draw it, say it is the iPhone app’s, or say an update is needed', () => {
    expect(formVerdict(null)).toBe('ready')
    expect(formVerdict([{ type: 'text' }, { type: 'sealed', seal: 'module' }])).toBe('ready')
    expect(formVerdict([{ type: 'text' }, { type: 'sealed', seal: 'device' }])).toBe('device')
    expect(formVerdict([{ type: 'sealed', seal: 'device' }, { type: 'sealed', seal: 'module' }, { type: 'datetime' }])).toBe('device')
    // an unknown type or seal anywhere wins: the web cannot tell what else the form needs
    expect(formVerdict([{ type: 'sealed', seal: 'device' }, { type: 'color' }])).toBe('update')
    expect(formVerdict([{ type: 'color', seal: 'device' }])).toBe('update')
    expect(formVerdict([{ type: 'text' }, { type: 'sealed', seal: 'hpke' }])).toBe('update')
  })

  it('only "device" is sealed to the iPhone', () => {
    expect(deviceOnly({ seal: 'device' })).toBe(true)
    for (const seal of [undefined, '', 'module', 'Device', 'hpke']) expect(deviceOnly({ seal }), String(seal)).toBe(false)
  })
})

describe('formsPath', () => {
  it('encodes both ids', () => {
    expect(formsPath('notes', 'site_login')).toBe('/account/modules/notes/forms/site_login')
    expect(formsPath('a/b', 'c d')).toBe('/account/modules/a%2Fb/forms/c%20d')
  })
})

describe('datetime', () => {
  it('shows an RFC 3339 prefill in the browser’s time zone, to the minute', () => {
    process.env.TZ = 'Europe/Warsaw'
    expect(toLocalInput('2026-12-12T09:00:00+01:00')).toBe('2026-12-12T09:00')
    expect(toLocalInput('2026-12-12T09:00+01:00')).toBe('2026-12-12T09:00') // seconds are optional, as the hub's modules send it
    expect(toLocalInput('2026-12-12T08:00:00Z')).toBe('2026-12-12T09:00')
    expect(toLocalInput('2026-12-12T03:00:00-05:00')).toBe('2026-12-12T09:00')
    // Summer time: the same instant is two hours after UTC.
    expect(toLocalInput('2026-07-01T07:30:00Z')).toBe('2026-07-01T09:30')
    process.env.TZ = 'America/New_York'
    expect(toLocalInput('2026-12-12T08:00:00Z')).toBe('2026-12-12T03:00')
  })

  it('shows nothing for no prefill or for what is not a date-time', () => {
    expect(toLocalInput(undefined)).toBe('')
    expect(toLocalInput('')).toBe('')
    expect(toLocalInput('tomorrow')).toBe('')
  })

  it('sends the local value as RFC 3339 with the zone’s offset at that moment', () => {
    process.env.TZ = 'Europe/Warsaw'
    expect(toRfc3339('2026-12-12T09:00')).toBe('2026-12-12T09:00:00+01:00')
    expect(toRfc3339('2026-07-01T09:30')).toBe('2026-07-01T09:30:00+02:00')
    expect(toRfc3339('2026-12-12T09:00:30')).toBe('2026-12-12T09:00:30+01:00')
    process.env.TZ = 'America/New_York'
    expect(toRfc3339('2026-12-12T09:00')).toBe('2026-12-12T09:00:00-05:00')
    process.env.TZ = 'Asia/Kolkata'
    expect(toRfc3339('2026-12-12T09:00')).toBe('2026-12-12T09:00:00+05:30')
    process.env.TZ = 'UTC'
    expect(toRfc3339('2026-12-12T09:00')).toBe('2026-12-12T09:00:00+00:00')
  })

  it('is the same instant both ways', () => {
    process.env.TZ = 'Europe/Warsaw'
    const sent = toRfc3339('2026-12-12T09:00')
    expect(sent).toBeDefined()
    expect(new Date(sent ?? '').toISOString()).toBe('2026-12-12T08:00:00.000Z')
    expect(toLocalInput(sent)).toBe('2026-12-12T09:00')
  })

  it('refuses what is not a local date-time (an empty or half-typed picker)', () => {
    for (const v of ['', '2026-12-12', '2026-12-12T09', '2026-13-40T09:00', 'soon', '2026-12-12T09:00+01:00']) expect(toRfc3339(v), v).toBeUndefined()
  })
})
