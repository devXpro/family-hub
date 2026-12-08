# HubKit

The core of the Family Hub iPhone app, as a Swift package with no UI and no third-party dependencies: the hub's API
client, its models, sign-in and the fakes that tests and previews use. Today it holds the sealed fields (below); the
other parts arrive with their own work packages.

It builds for iOS 26 and macOS 26, so its tests run on the Mac without a simulator:

```sh
swift test --package-path ios/HubKit
```

## Sealed fields

`Sources/HubKit/Sealed` seals the values of a module's sealed setup fields as the web app does
(`web/src/lib/sealed.ts`; [docs/CONTRACT.md](../../docs/CONTRACT.md#sealed-fields)).
`Sealed.seal(value, to: key, for: target)` takes the module's `SealKey` from its setup state and a `SealTarget` (module,
account, person, field) and gives `sealed.v1.<kid>.<base64url>`, the only form the hub passes on. It throws
`SealError.key` (no key, or one the app must not encrypt to: send nothing) or `.tooLong` (over `Sealed.maxSealedBytes`,
318 bytes of UTF-8).

- A key passes the hub's checks (`sealed.CheckKey`) or none: `RSA-OAEP-256`, a kid of 1-64 `[A-Za-z0-9_-]`, and an
  SPKI of RSA 3072 with e = 65537, whose DER is read strictly.
- Apple's frameworks have no RSA-OAEP that takes a label, so `OAEP.swift` writes out the EME-OAEP encoding (RFC 8017
  §7.1.1, SHA-256 and MGF1-SHA-256) with CryptoKit's SHA-256 and a seed from `SecRandomCopyBytes`; only raw RSA comes
  from Security.framework. The buffers that hold the plaintext are wiped after use. HubKit never decrypts.
- The tests decrypt with the TEST-ONLY key of `pkg/contract/sealed/testdata` (raw RSA and an OAEP decoder of their
  own) and check round trips, the refused keys, the WebCrypto vector, Security.framework's own OAEP (with an empty
  label) and known answers from Go's `rsa.EncryptOAEP` (`Tests/HubKitTests/Sealed/Fixtures`; `OAEPTests.swift` says
  how they were made).
- `pkg/contract/sealed/testdata/swift-vector.json` is sealed by HubKit and opened by Go's `TestSwiftVector`. To make it
  again: `FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftVector`
  ([docs/TESTING.md](../../docs/TESTING.md)).
