// Sealed setup fields (contract.FieldSealed, docs/CONTRACT.md): the browser encrypts the value to the public key the
// module publishes in SetupState.key, so the hub, the tunnel and every log only ever carry ciphertext. The checks and
// the bytes are those of pkg/contract/sealed: RSA-OAEP with SHA-256 under a label that binds the value to one module,
// account, person, field and key, sent as sealed.v1.<kid>.<base64url of the ciphertext, without padding>.

import type { SealKey } from './types'

export const SEAL_ALG = 'RSA-OAEP-256'
const BITS = 3072
const PREFIX = 'sealed.v1.'
const KID = /^[A-Za-z0-9_-]{1,64}$/

/** MAX_SEALED_BYTES is the longest value RSA-OAEP with SHA-256 encrypts under a 3072-bit key: 384 − 2·32 − 2 bytes. */
export const MAX_SEALED_BYTES = BITS / 8 - 2 * 32 - 2

/** SealError: the key is not one to encrypt to ("key": send nothing), or the value is too long for it. */
export class SealError extends Error {
  readonly reason: 'key' | 'too_long'

  constructor(reason: 'key' | 'too_long') {
    super(reason === 'key' ? 'sealed: not a usable public key' : 'sealed: the value is too long')
    this.name = 'SealError'
    this.reason = reason
  }
}

/** SealTarget is what a value is sealed for; account and person are the ids of the identity the hub signs (acc, sub). */
export interface SealTarget {
  module: string
  account: string
  person: string
  field: string
}

const utf8 = (s: string) => new TextEncoder().encode(s)

/** sealLabel is pkg/contract/sealed.Label: fh-sealed/v1|<module>|<account>|<person>|<field>|<kid>. */
export function sealLabel(to: SealTarget, kid: string) {
  return `fh-sealed/v1|${to.module}|${to.account}|${to.person}|${to.field}|${kid}`
}

/** FormSealTarget is what a value of a module form is sealed for: a SealTarget of one form. */
export interface FormSealTarget extends SealTarget {
  form: string
}

/**
 * sealFormLabel is pkg/contract/sealed.FormLabel: fh-sealed-form/v1|<module>|<account>|<person>|<form>|<field>|<kid>.
 * A value sealed for setup never opens as a form field, nor for another form: the two tags differ.
 */
export function sealFormLabel(to: FormSealTarget, kid: string) {
  return `fh-sealed-form/v1|${to.module}|${to.account}|${to.person}|${to.form}|${to.field}|${kid}`
}

/** sealedBytes is the length of value in UTF-8, the measure of MAX_SEALED_BYTES. */
export function sealedBytes(value: string) {
  return utf8(value).length
}

/**
 * importSealKey checks a published key as pkg/contract/sealed does (the algorithm, the key id, RSA 3072, e = 65537)
 * and imports it for encryption only. Anything else is a SealError: a browser must not encrypt to it.
 */
export async function importSealKey(key: SealKey | null | undefined): Promise<CryptoKey> {
  if (!key || key.alg !== SEAL_ALG || !KID.test(key.kid)) throw new SealError('key')
  let pub: CryptoKey
  try {
    const der = Uint8Array.from(atob(key.spki), (c) => c.charCodeAt(0))
    pub = await crypto.subtle.importKey('spki', der, { name: 'RSA-OAEP', hash: 'SHA-256' }, false, ['encrypt'])
  } catch {
    throw new SealError('key')
  }
  const alg = pub.algorithm as RsaHashedKeyAlgorithm
  const e = alg.publicExponent.reduce((n, b) => n * 256 + b, 0)
  if (alg.modulusLength !== BITS || e !== 65537) throw new SealError('key')
  return pub
}

/** seal encrypts value to the module's key for `to` and gives the sealed form, the only one the hub passes on. */
export function seal(key: SealKey | null | undefined, value: string, to: SealTarget): Promise<string> {
  return sealUnder(key, value, (kid) => sealLabel(to, kid))
}

/** sealForm is seal for a field of a module form: the value is bound to its form too, under the form label. */
export function sealForm(key: SealKey | null | undefined, value: string, to: FormSealTarget): Promise<string> {
  return sealUnder(key, value, (kid) => sealFormLabel(to, kid))
}

async function sealUnder(key: SealKey | null | undefined, value: string, labelOf: (kid: string) => string): Promise<string> {
  const plain = utf8(value)
  try {
    if (plain.length > MAX_SEALED_BYTES) throw new SealError('too_long')
    const pub = await importSealKey(key)
    const kid = (key as SealKey).kid
    const ciphertext = await crypto.subtle.encrypt({ name: 'RSA-OAEP', label: utf8(labelOf(kid)) }, pub, plain)
    return PREFIX + kid + '.' + base64url(new Uint8Array(ciphertext))
  } finally {
    plain.fill(0)
  }
}

function base64url(bytes: Uint8Array) {
  let s = ''
  for (const b of bytes) s += String.fromCharCode(b)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}
