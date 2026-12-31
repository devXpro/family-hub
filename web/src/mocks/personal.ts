// The mock module with a personal setup (data.ts NOTES) as seen from inside: its sealing key, kept in this page's
// memory as a module keeps its own, and its sign-in in two steps. handlers.ts plays the hub around it: who may write,
// the sealed form of a value, and the answer the web app gets.

import type { ManifestSetupField } from '@/lib/types'
import type { MPersonal } from './data'

interface Key {
  kid: string
  pair: CryptoKeyPair
  spki: string
}

let current: Promise<Key> | undefined

/** sealingKey is the module's key, made on first use as sealed.NewKeyPair makes one: RSA-OAEP 3072, e = 65537. */
export function sealingKey() {
  current ??= makeKey()
  return current
}

/** rotateKey drops the key, as a module replaces its own: a value sealed to the old one gets key_expired. */
export function rotateKey() {
  current = undefined
}

async function makeKey(): Promise<Key> {
  const pair = await crypto.subtle.generateKey(
    { name: 'RSA-OAEP', modulusLength: 3072, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' },
    false,
    ['encrypt', 'decrypt'],
  )
  const der = new Uint8Array(await crypto.subtle.exportKey('spki', pair.publicKey))
  const kid = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => 'abcdefghijklmnopqrstuvwxyz234567'[b % 32]).join('')
  return { kid, pair, spki: btoa(String.fromCharCode(...der)) }
}

const SEALED = /^sealed\.v1\.([A-Za-z0-9_-]{1,64})\.([A-Za-z0-9_-]+)$/

/** parseSealed is sealed.ParseValue: the key id and the 384 bytes of ciphertext of a value of the sealed form. */
function parseSealed(value: string) {
  const m = SEALED.exec(value)
  if (!m || value.length > 4096) return undefined
  try {
    const b64 = m[2].replace(/-/g, '+').replace(/_/g, '/')
    const ciphertext = Uint8Array.from(atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4)), (c) => c.charCodeAt(0))
    return ciphertext.length === 384 ? { kid: m[1], ciphertext } : undefined
  } catch {
    return undefined
  }
}

/** sealedForm is the hub's check of a sealed field (sealed.Valid): "" or a value of the sealed form, never a plaintext. */
export function sealedForm(value: string) {
  return value === '' || parseSealed(value) !== undefined
}

/**
 * open is sealed.Open with the label of CONTRACT.md, built here on its own: a value sealed to another key is
 * key_expired, one that does not open (sealed for another module, account, person or field) is refused.
 */
async function open(value: string, p: MPersonal, field: string): Promise<{ plain: string } | { error: 'key_expired' | 'refused' }> {
  const v = parseSealed(value)
  if (!v) return { error: 'refused' }
  const key = await sealingKey()
  if (v.kid !== key.kid) return { error: 'key_expired' }
  const label = new TextEncoder().encode(['fh-sealed/v1', p.module, p.account, p.person, field, v.kid].join('|'))
  try {
    return { plain: new TextDecoder().decode(await crypto.subtle.decrypt({ name: 'RSA-OAEP', label }, key.pair.privateKey, v.ciphertext)) }
  } catch {
    return { error: 'refused' }
  }
}

/**
 * signOut: values clear every setup key of the manifest but a code field's (a PUT never carries one) and name no other,
 * the disconnect ("forget me"). The hub lets only this through to a personal service switched off or hidden for the
 * family.
 */
export function signOut(setup: ManifestSetupField[], values: Record<string, string>) {
  const keys = setup.filter((f) => f.type !== 'code')
  return keys.length > 0 && Object.keys(values).length === keys.length && keys.every((f) => values[f.key] === '')
}

/** PAIRING_CODE is the code the mock app is linked with (contract.ValidSetupCode). */
export const PAIRING_CODE = 'K7QD-2M9X'

/**
 * pairingPut is the linked phone's setup write for one person (data.ts PAIRING). Every key "" forgets the person; a
 * phone number makes the pairing code and moves to its step; no values at that step ("Check") is a read.
 */
export function pairingPut(p: MPersonal, setup: ManifestSetupField[], values: Record<string, string>) {
  if (signOut(setup, values)) {
    Object.assign(p, { set: {}, step: undefined, error: undefined, configured: false, codes: undefined, reads: undefined })
    return
  }
  if (values.phone) {
    Object.assign(p, { set: { phone: true }, step: 'code', configured: false, codes: { pairing_code: PAIRING_CODE }, reads: 0 })
    return
  }
  if (Object.keys(values).length === 0) pairingRead(p)
}

/** pairingRead: a read of the waiting step; on the third the person has typed the code on the phone, and it is linked. */
export function pairingRead(p: MPersonal) {
  if (p.step !== 'code') return
  p.reads = (p.reads ?? 0) + 1
  if (p.reads >= 3) Object.assign(p, { step: undefined, configured: true, codes: undefined, reads: undefined })
}

/**
 * personalPut is the notebook's setup write for one person. Every key "" forgets the person (disconnect); the login
 * step mails a code; the code step checks the code ("000000" is wrong) and the sealed password, which this notebook
 * always has ("wrong" is wrong). "refused" is a sealed value that does not open: the hub answers it as 400 invalid.
 */
export async function personalPut(p: MPersonal, setup: ManifestSetupField[], values: Record<string, string>): Promise<'refused' | undefined> {
  if (Object.keys(values).length === 0) return
  if (signOut(setup, values)) {
    Object.assign(p, { set: {}, step: undefined, error: undefined, configured: false })
    return
  }
  p.error = undefined
  if ((p.step ?? 'login') === 'login') {
    if (values.login) Object.assign(p, { set: { login: true }, step: 'code', configured: false })
    return
  }
  if (values.code === '000000') {
    p.set.code = false
    p.error = 'invalid_code'
    return
  }
  if (values.code) p.set.code = true
  if (!p.set.code) {
    p.error = 'invalid_code'
    return
  }
  if (!values.password) {
    p.error = 'password_required'
    return
  }
  const opened = await open(values.password, p, 'password')
  if ('error' in opened) {
    if (opened.error === 'refused') return 'refused'
    p.error = 'key_expired'
    return
  }
  if (opened.plain === 'wrong') {
    p.error = 'invalid_password'
    return
  }
  // Signed in: the code is used up, and the password was never kept.
  Object.assign(p, { set: { login: true }, step: undefined, configured: true })
}

/**
 * openForm is sealed.OpenForm: a sealed field of a module form, opened with the module's key under the form label of
 * CONTRACT.md (fh-sealed-form/v1|module|account|person|form|field|kid). A value sealed to another key is key_expired;
 * one that does not open (another module, account, person, form or field, or sealed for setup) is refused.
 */
export async function openForm(
  value: string,
  at: { module: string; account: string; person: string; form: string; field: string },
): Promise<{ plain: string } | { error: 'key_expired' | 'refused' }> {
  const v = parseSealed(value)
  if (!v) return { error: 'refused' }
  const key = await sealingKey()
  if (v.kid !== key.kid) return { error: 'key_expired' }
  const label = new TextEncoder().encode(['fh-sealed-form/v1', at.module, at.account, at.person, at.form, at.field, v.kid].join('|'))
  try {
    return { plain: new TextDecoder().decode(await crypto.subtle.decrypt({ name: 'RSA-OAEP', label }, key.pair.privateKey, v.ciphertext)) }
  } catch {
    return { error: 'refused' }
  }
}
