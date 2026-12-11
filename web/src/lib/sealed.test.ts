import { beforeAll, describe, expect, it } from 'vitest'
import testKey from '../../../pkg/contract/sealed/testdata/test-key.json'
import vector from '../../../pkg/contract/sealed/testdata/webcrypto-vector.json'
import formVector from '../../../docs/snippets/sealed-form-vector.json'
import {
  importSealKey,
  MAX_SEALED_BYTES,
  seal,
  SEAL_ALG,
  SealError,
  sealedBytes,
  sealForm,
  sealFormLabel,
  sealLabel,
  type FormSealTarget,
  type SealTarget,
} from './sealed'
import type { SealKey } from './types'

// The module's side is played here with a key pair made by WebCrypto: what seal gives must open with the private key
// under the label of docs/CONTRACT.md, written out by hand, and under no other. The last part uses the TEST-ONLY key
// of the Go package's cross-implementation vector, so the browser and Go agree on the same bytes.

const to: SealTarget = { module: 'notes', account: 'acc_1', person: 'per_1', field: 'password' }
const label = (kid: string, t: SealTarget = to) => ['fh-sealed/v1', t.module, t.account, t.person, t.field, kid].join('|')

const b64 = (buf: ArrayBuffer) => btoa(String.fromCharCode(...new Uint8Array(buf)))

async function rsa(bits: number, exponent = [1, 0, 1]) {
  return (await crypto.subtle.generateKey(
    { name: 'RSA-OAEP', modulusLength: bits, publicExponent: new Uint8Array(exponent), hash: 'SHA-256' },
    true,
    ['encrypt', 'decrypt'],
  )) as CryptoKeyPair
}

async function published(pair: CryptoKeyPair, kid = 'k1'): Promise<SealKey> {
  return { kid, alg: SEAL_ALG, spki: b64(await crypto.subtle.exportKey('spki', pair.publicKey)) }
}

let pair: CryptoKeyPair
let key: SealKey

beforeAll(async () => {
  pair = await rsa(3072)
  key = await published(pair)
})

/** ciphertext takes a sealed value apart: sealed.v1.<kid>.<base64url without padding>. */
function ciphertext(value: string) {
  const m = /^sealed\.v1\.([A-Za-z0-9_-]{1,64})\.([A-Za-z0-9_-]+)$/.exec(value)
  if (!m) throw new Error(`not of the sealed form: ${value}`)
  const std = m[2].replace(/-/g, '+').replace(/_/g, '/')
  return { kid: m[1], bytes: Uint8Array.from(atob(std + '='.repeat((4 - (std.length % 4)) % 4)), (c) => c.charCodeAt(0)) }
}

/** open is the module's sealed.Open: RSA-OAEP with SHA-256 under the given label. */
async function open(value: string, withLabel: string, priv = pair.privateKey) {
  const plain = await crypto.subtle.decrypt({ name: 'RSA-OAEP', label: new TextEncoder().encode(withLabel) }, priv, ciphertext(value).bytes)
  return new TextDecoder().decode(plain)
}

describe('seal', () => {
  it('gives sealed.v1.<kid>.<base64url> of 384 bytes that opens under the contract label', async () => {
    const value = await seal(key, 'hunter2', to)
    expect(value).toMatch(/^sealed\.v1\.k1\.[A-Za-z0-9_-]+$/)
    expect(value).not.toContain('=')
    expect(value).not.toContain('hunter2')
    expect(ciphertext(value).bytes).toHaveLength(384)
    expect(await open(value, 'fh-sealed/v1|notes|acc_1|per_1|password|k1')).toBe('hunter2')
  })

  it('binds the value to its module, account, person, field and key: under any other label it does not open', async () => {
    const value = await seal(key, 'hunter2', to)
    const others = [
      label('k1', { ...to, field: 'code' }),
      label('k1', { ...to, person: 'per_2' }),
      label('k1', { ...to, account: 'acc_2' }),
      label('k1', { ...to, module: 'diary' }),
      label('k2'),
      '',
    ]
    for (const other of others) await expect(open(value, other), other).rejects.toThrow()
    expect(await open(value, label('k1'))).toBe('hunter2')
  })

  it('does not open with another key', async () => {
    const other = await rsa(3072)
    await expect(open(await seal(key, 'hunter2', to), label('k1'), other.privateKey)).rejects.toThrow()
  })

  it('is randomised: the same value seals differently every time', async () => {
    const [a, b] = [await seal(key, 'hunter2', to), await seal(key, 'hunter2', to)]
    expect(a).not.toBe(b)
    expect(await open(b, label('k1'))).toBe('hunter2')
  })

  it('keeps any text, counted in UTF-8 bytes up to the RSA-OAEP limit', async () => {
    const text = 'пароль ✓ 🔑 correct horse'
    expect(await open(await seal(key, text, to), label('k1'))).toBe(text)
    expect(MAX_SEALED_BYTES).toBe(318)
    expect(sealedBytes('я')).toBe(2)
    expect(await open(await seal(key, 'a'.repeat(318), to), label('k1'))).toBe('a'.repeat(318))
    for (const long of ['a'.repeat(319), 'я'.repeat(160)]) {
      await expect(seal(key, long, to)).rejects.toMatchObject({ name: 'SealError', reason: 'too_long' })
    }
  })

  it('names the label as pkg/contract/sealed does', () => {
    expect(sealLabel(to, 'k1')).toBe('fh-sealed/v1|notes|acc_1|per_1|password|k1')
  })
})

describe('importSealKey', () => {
  it('imports the module key for encryption only', async () => {
    const pub = await importSealKey(key)
    expect(pub.type).toBe('public')
    expect(pub.usages).toEqual(['encrypt'])
    expect(pub.extractable).toBe(false)
  })

  it('refuses every key a browser must not encrypt to, and seal sends nothing to it', async () => {
    const ec = (await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits'])) as CryptoKeyPair
    const bad: [string, SealKey | null | undefined][] = [
      ['no key', null],
      ['undefined', undefined],
      ['another algorithm', { ...key, alg: 'RSA-OAEP' }],
      ['an empty kid', { ...key, kid: '' }],
      ['a kid outside the alphabet', { ...key, kid: 'k 1' }],
      ['a kid over 64', { ...key, kid: 'k'.repeat(65) }],
      ['not base64', { ...key, spki: 'not base64!' }],
      ['not a key', { ...key, spki: btoa('just text') }],
      ['RSA 2048', await published(await rsa(2048))],
      ['e = 3', await published(await rsa(3072, [3]))],
      ['an EC key', { ...key, spki: b64(await crypto.subtle.exportKey('spki', ec.publicKey)) }],
    ]
    for (const [why, k] of bad) {
      await expect(importSealKey(k), why).rejects.toBeInstanceOf(SealError)
      await expect(seal(k, 'hunter2', to), why).rejects.toMatchObject({ reason: 'key' })
    }
  })
})

describe('the Go package’s vector (pkg/contract/sealed/testdata)', () => {
  const binding: SealTarget = { module: vector.module, account: vector.account, person: vector.person, field: vector.field }
  let priv: CryptoKey

  beforeAll(async () => {
    const der = Uint8Array.from(atob(testKey.pkcs8), (c) => c.charCodeAt(0))
    priv = await crypto.subtle.importKey('pkcs8', der, { name: 'RSA-OAEP', hash: 'SHA-256' }, false, ['decrypt'])
  })

  it('the real seal, to the test key and the vector’s binding, opens with its private key under the expected label', async () => {
    const value = await seal({ kid: testKey.kid, alg: SEAL_ALG, spki: testKey.spki }, vector.plaintext, binding)
    expect(value.startsWith(`sealed.v1.${testKey.kid}.`)).toBe(true)
    expect(await open(value, label(testKey.kid, binding), priv)).toBe(vector.plaintext)
    await expect(open(value, label(testKey.kid, { ...binding, field: 'code' }), priv), 'another field').rejects.toThrow()
    await expect(open(value, label(testKey.kid, { ...binding, person: 'per_other' }), priv), 'another person').rejects.toThrow()
  })

  it('the committed vector, sealed by the Node script Go checks, opens the same way', async () => {
    expect(vector.kid).toBe(testKey.kid)
    expect(await open(vector.value, label(vector.kid, binding), priv)).toBe(vector.plaintext)
  })
})

describe('sealForm: a sealed field of a module form (docs/snippets/sealed-form-vector.json)', () => {
  const at: FormSealTarget = { module: formVector.module, account: formVector.account, person: formVector.person, form: formVector.form, field: formVector.field }
  const labelOf = (t: FormSealTarget, kid = formVector.kid) => sealFormLabel(t, kid)
  let priv: CryptoKey

  beforeAll(async () => {
    const der = Uint8Array.from(atob(testKey.pkcs8), (c) => c.charCodeAt(0))
    priv = await crypto.subtle.importKey('pkcs8', der, { name: 'RSA-OAEP', hash: 'SHA-256' }, false, ['decrypt'])
  })

  it('names the label as the vector says, apart from the setup label', () => {
    expect(formVector.kid).toBe(testKey.kid)
    expect(labelOf(at)).toBe(formVector.form_label)
    expect(sealLabel(at, formVector.kid)).toBe(formVector.setup_label)
    expect(formVector.form_label).not.toBe(formVector.setup_label)
  })

  it('opens the value Go sealed under the form label only', async () => {
    expect(await open(formVector.value, formVector.form_label, priv)).toBe(formVector.plaintext)
    await expect(open(formVector.value, formVector.setup_label, priv), 'the setup label').rejects.toThrow()
    for (const other of formVector.must_not_open_as) {
      await expect(open(formVector.value, labelOf(other), priv), JSON.stringify(other)).rejects.toThrow()
    }
  })

  it('the value Go sealed for setup does not open as the form field', async () => {
    expect(await open(formVector.setup_value, formVector.setup_label, priv)).toBe(formVector.plaintext)
    await expect(open(formVector.setup_value, formVector.form_label, priv)).rejects.toThrow()
  })

  it('the real sealForm, to the test key and the vector’s binding, opens with its private key under the form label only', async () => {
    const value = await sealForm({ kid: testKey.kid, alg: SEAL_ALG, spki: testKey.spki }, formVector.plaintext, at)
    expect(value.startsWith(`sealed.v1.${testKey.kid}.`)).toBe(true)
    expect(await open(value, formVector.form_label, priv)).toBe(formVector.plaintext)
    await expect(open(value, formVector.setup_label, priv), 'the setup label').rejects.toThrow()
    for (const other of formVector.must_not_open_as) {
      await expect(open(value, labelOf(other), priv), JSON.stringify(other)).rejects.toThrow()
    }
  })

  it('binds a value to its form and keeps the key checks and the length limit of seal', async () => {
    const value = await sealForm(key, 'hunter2', at)
    expect(await open(value, sealFormLabel(at, 'k1'))).toBe('hunter2')
    await expect(open(value, sealFormLabel({ ...at, form: 'other_form' }, 'k1'))).rejects.toThrow()
    await expect(open(value, sealLabel(at, 'k1'))).rejects.toThrow()
    await expect(sealForm(null, 'hunter2', at)).rejects.toMatchObject({ name: 'SealError', reason: 'key' })
    await expect(sealForm(key, 'a'.repeat(319), at)).rejects.toMatchObject({ reason: 'too_long' })
  })
})
