// Seals a value the way the web app does, with WebCrypto, so that a Go test can open it (TestWebCryptoVector).
//
//   node pkg/contract/sealed/testdata/webcrypto-seal.mjs            # seal again with the committed test key
//   node pkg/contract/sealed/testdata/webcrypto-seal.mjs --new-key  # make a new test key first
//
// It writes test-key.json (a TEST-ONLY RSA 3072 key pair, never used for anything else) and webcrypto-vector.json.
// Node 20 or later: globalThis.crypto.subtle is the same WebCrypto API a browser has.
import { readFileSync, writeFileSync, existsSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const dir = dirname(fileURLToPath(import.meta.url));
const keyFile = join(dir, 'test-key.json');
const vectorFile = join(dir, 'webcrypto-vector.json');
const { subtle } = globalThis.crypto;

const b64 = (buf) => Buffer.from(buf).toString('base64');
const b64url = (buf) => Buffer.from(buf).toString('base64url'); // no padding

if (process.argv.includes('--new-key') || !existsSync(keyFile)) {
  const pair = await subtle.generateKey(
    { name: 'RSA-OAEP', modulusLength: 3072, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' },
    true,
    ['encrypt', 'decrypt'],
  );
  const key = {
    note: 'TEST ONLY: a throwaway key pair for the cross-implementation test of sealed values. Never use it for anything else.',
    kid: 'test-only-key-1',
    spki: b64(await subtle.exportKey('spki', pair.publicKey)),
    pkcs8: b64(await subtle.exportKey('pkcs8', pair.privateKey)),
  };
  writeFileSync(keyFile, JSON.stringify(key, null, 2) + '\n');
}

const key = JSON.parse(readFileSync(keyFile, 'utf8'));
const binding = { module: 'notes', account: 'acc_example', person: 'per_example', field: 'password' };
const plaintext = 'correct horse battery staple, пароль ✓';

// What the web app does: import the published SPKI, encrypt the UTF-8 value with the label, send the sealed form.
const pub = await subtle.importKey('spki', Buffer.from(key.spki, 'base64'), { name: 'RSA-OAEP', hash: 'SHA-256' },
  false, ['encrypt']);
const enc = new TextEncoder();
const label = enc.encode(['fh-sealed/v1', binding.module, binding.account, binding.person, binding.field, key.kid].join('|'));
const ciphertext = await subtle.encrypt({ name: 'RSA-OAEP', label }, pub, enc.encode(plaintext));
const value = `sealed.v1.${key.kid}.${b64url(ciphertext)}`;

writeFileSync(vectorFile, JSON.stringify({ ...binding, kid: key.kid, plaintext, value }, null, 2) + '\n');
console.log(`wrote ${vectorFile}`);
