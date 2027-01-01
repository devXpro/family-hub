# Testing

How to run every test suite of the hub. All commands run from the repository root. CI (`.github/workflows/ci.yml`) runs
the same commands.

The iPhone app in `ios/` has its own tests, run on a Mac with Xcode and not in CI: see [ios/README.md](../ios/README.md).

## Quick reference

```sh
make lint test                          # Go: golangci-lint, then go test -race ./...
go test -race -tags integration ./...   # Go tests that need Docker or a network (see below)
npm --prefix web ci                     # once; web/ is the React app
npm --prefix web run typecheck
npm --prefix web run lint
npm --prefix web test                   # Vitest
npm --prefix web run e2e                # Playwright smoke test against the mock API
make vuln                               # govulncheck of the root module and of examples/hello
```

`PKGS` narrows `lint` and `test`, e.g. `make test PKGS=./internal/core/...`.

The toolchain is Go 1.27 (`go.mod`'s `toolchain` line; its `go` line stays 1.26 so modules that import the contract need
no newer Go). Lint with golangci-lint v2.16.0, as CI does, built with Go 1.27 or later: one built with an older Go
refuses to run ("the Go language version used to build golangci-lint is lower than the targeted Go version"). Install
it with `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0`.

The hub embeds the web app (`internal/web/dist`), so build it once (`make web`) before the Go packages that serve it can
be tested. `npm run build` writes into `internal/web/dist` and `npm ci` rewrites `web/node_modules`: do not run them
while another task builds the app.

A local `web/node_modules` holds a Go package that `golangci-lint run ./...` lints and flags; CI never sees it. Locally,
lint with `PKGS` set to the Go packages if that gets in the way.

## What each suite needs

| Suite | Command | Docker | Network |
|---|---|---|---|
| Go unit tests and lint | `make lint test` | no | no |
| `examples/hello` (its own Go module) | `make -C examples/hello test lint` | no | no |
| Web: typecheck, lint, Vitest, build | `npm --prefix web run typecheck`, `run lint`, `test`, `run build` | no | `npm ci` once |
| Web: Playwright smoke | `npm --prefix web run e2e` | no | Chromium download once |
| Mongo store (`integration`) | `go test -race -tags integration ./internal/store/...` | yes (`mongo:8.0`) | first pull |
| `hubctl module check` (`integration`) | `go test -race -tags integration -run TestCheckHello ./cmd/hubctl/` | yes | first pull and builds |
| Deployer source and build (`integration`) | `go test -race -tags integration ./internal/deployer/source/... ./internal/deployer/build/...` | yes, and `git` | registries, proxy.golang.org, GitHub for one test |
| Deployer runtime and sandbox (`integration`) | `go test -race -tags integration ./internal/deployer/runtime/... ./internal/deployer/sandbox/... ./cmd/deployer/...` | yes; on Linux root or passwordless `sudo -n` | first pull |
| End to end: `TestEndToEnd`, `TestEndToEndReleases`, `TestEndToEndPersonSetup`, `TestEndToEndSetupCode`, `TestEndToEndAppLinks`, `TestEndToEndAppLinksByDefault`, `TestEndToEndSelfDelete`, `TestEndToEndNativeSession`, `TestEndToEndAppConnect`, `TestEndToEndNotify`, `TestEndToEndTab`, `TestEndToEndForms`, `TestEndToEndDeviceForms`, `TestEndToEndConfirm`, `TestEndToEndAndroid`, `TestEndToEndAndroidPush`, `TestEndToEndAndroidFCMFromRelay`, `TestEndToEndAndroidAppConnect`, `TestEndToEndModuleAccess`, `TestEndToEndBundle`, `TestEndToEndLive` (`integration`) | `go test -race -tags integration ./e2e/...` (after `make web`) | yes | first pull |
| Sealed fields: the WebCrypto vector | `node pkg/contract/sealed/testdata/webcrypto-seal.mjs` (only to make it again) | no | no |
| Sealed fields: the Swift vector | `FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftVector` (only to make it again; a Mac) | no | no |
| End to end: `TestStack`, opt-in | `FH_E2E_STACK=1 go test -tags integration -run TestStack -timeout 25m ./e2e/...` | yes | first pull and builds |
| Snippets (Python, Ruby) | see below | no | pip and gem installs |

Without Docker, the deployer integration tests report so and pass; the store, e2e and hubctl ones need it.

## CI jobs

| Job | What it runs |
|---|---|
| `go` | `golangci-lint run`, then `go test -race ./...` |
| `vuln` | govulncheck for the root module and `examples/hello` |
| `pins` | the check that the web app's gatekeeper UI package and `go.mod`'s mcp-gatekeeper tag name the same commit |
| `nested` | lint and `go test -race ./...` of `examples/hello`, which is a Go module of its own |
| `web` | `npm ci`, `npm audit --omit=dev`, typecheck, lint, Vitest, build |
| `integration` | the web build, then `go test -race -tags integration ./...` (needs Docker) |

Run the workflow file through `actionlint` before changing it.

## Go unit tests

```sh
make lint test
```

Packages worth knowing:

- `pkg/contract`: parsing and validation of the manifest, the Dockerfile rules, the identity-token verifier and signer,
  `schema.json` against the Go types, and `TestHelloVendorIsFresh`, which fails when `examples/hello/vendor` holds an old
  copy of `pkg/contract` or `pkg/conformance` (fix: `make -C examples/hello vendor`).
- `pkg/contract/sealed`: sealed setup fields, and `TestWebCryptoVector` and `TestSwiftVector`, which open values sealed
  by WebCrypto and by the iPhone app's own code (see below); sealed form fields and `TestFormVector`, which checks
  `docs/snippets/sealed-form-vector.json` (the form label's known answer and a value Go sealed to the test key, for the
  web app's and the app's tests; `go test ./pkg/contract/sealed -run TestFormVector -update` makes it again).
- `pkg/contract` also keeps `docs/snippets/autocomplete.json` equal to `contract.AutocompleteTokens`
  (`TestAutocompleteSnippet`), as it does `tab-icons.json` and `people-palette.json` (written with `go test ./pkg/contract -run TestPeoplePaletteSnippet -update-palette`).
- `pkg/contract/confirm`: confirmations (device keys, bundles and their signatures, forged bundles the phone refuses
  (`TestForgedBundle`), request hashes, decisions, receiver keys, envelopes),
  and `TestVector`, which checks `docs/snippets/confirm-vector.json` (write it again after a change of a format with
  `go test ./pkg/contract/confirm -run TestVector -update`), and `TestSwiftVector`, which opens and verifies what the
  iPhone app's HubKit sealed and signed (`pkg/contract/confirm/testdata/swift-vector.json`; written again with
  `FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftConfirmVector`). Trust
  confirmations (`trust_test.go`): `TestCheckTrust` (requires device, no bundle, a receiver's id, name and key),
  `TestTrustVector`, which checks `pkg/contract/confirm/testdata/trust-vector.json` (the item, its request tuple and
  hash in hex, the fingerprint, a signed approval with no envelope; write it again with
  `go test ./pkg/contract/confirm -run TestTrustVector -update`), and `TestSwiftTrustVector`, which checks the request
  hash the iPhone app computed for a trust item (`pkg/contract/confirm/testdata/swift_trust_vector.json`: `hub`,
  `module`, `item`, `request_hash` in hex; skipped while the app's tests have not written it). Mints (`mint_test.go`):
  `TestCheckItemMint` (every rule of `mint`, errors that name fields, never values), `TestCheckMintForms` (a password
  among the given values, a generated field not sealed to the device, a bound field that is not text, an unknown form),
  `TestRequestTupleMint` (the mint part in its order, every part in the hash, an item without a mint unchanged),
  `TestDecisionV2` and `TestVerifyAnswerMint` (an approval with the bundle and the envelope; without the bundle, with a
  v1 signature, a bundle on a denial or on a plain item, a swapped bundle refused). `TestVector`'s `mint` case (the item,
  its hash, the bundle and the envelope the phone made, v2 decisions, refusals) is in `confirm-vector.json`. The
  generator (`generate_test.go`): `TestGenerateVector` checks `docs/snippets/generate-vector.json` (rules, the random
  stream in hex, the value, its length and the bytes used; `go test ./pkg/contract/confirm -run TestGenerateVector
  -update` writes it again), and `TestGenerateLength` and `TestGenerate` the floor, the caps, the alphabets, the pattern
  filter, the 1000 tries, an rng that fails and a rough uniformity.
- `pkg/conformance`: the module conformance suite, run against in-process modules and against broken variants, one per
  rule, including the setup scope, steps, sealing key and setup codes checks, and the forms (their scope, the scope kept off the
  tab, each form opened by the action of the tab that names it, its key), the refusal of an export of an unknown action
  (`TestRunTabExport`) and mints in the outbox against the manifest's forms (`TestRunMintOutbox`).
- `pkg/contract`'s `export_test.go`: the manifest's `exports` and every problem code, export actions and their kind
  rules, `CheckTabExports` and `CheckTabPageExports`, `ValidTabExportRequest`, `ParseTabExportList` and
  `ParseTabExportBundles` (limits, ids, expect values refused rather than cleaned).
- `cmd/hubctl`: the module check with a fake `docker` that starts an in-process module.
- `cmd/hub/app`: the whole Fx graph (`fx.ValidateApp`), the admin commands, the actor-name stamping.
- `internal/httpx`, `internal/config`, `internal/web`, `internal/gateway`, `internal/identity`, `internal/admin`,
  `internal/modules`, `internal/people`, `internal/alerts`: routes, limits, the gateway and its refusals, the identity
  tokens, the admin API, erasure and the alerts. They use fakes for the store and the deployer and capture the logs of
  full flows to prove that no secret reaches them. `internal/modules` also pins the consent rule: a sync that stores a
  version with new write tools (or a read tool turned write) keeps every grant and writes one informational
  `module.tools.added` entry with their names (none for a first install, read-only additions or an unchanged tool set;
  a failed append does not fail the sync) (`TestSyncUpdateKeepsGrants`, `TestSyncToolsAddedAuditFailureKeepsTheSync`), while a removal and a module the deployer forgot revoke theirs (`TestRemove`,
  `TestSync`).
- `internal/resources`: the resources API over a fake deployer and the real module registry: the grouping, the workers'
  people and colours, the sums and the clamped rest of the server, the history only when asked, the disk with the
  families from the usage reports (shared bytes, accounts the hub no longer has, modules not reporting), the reports'
  cache (10 minutes, a failure again after a minute, a slow module not holding the answer), a module's resources, the
  clean (step-up, 202, the audit at its start and with the bytes freed at its end, 409 `busy`), the guards and the 503.
  `internal/alerts`' `resources_test.go`: the memory alert (3 minutes from the watcher's checks or from the history, the
  85 % clear, a container that goes) and the disk alert (10 % and 12 %), one message each way, the retries.
- `internal/tabs`: the tab, its actions (of a row and of the document), the forms (`forms_test.go`: the answer's
  shape, the value checks before the module is asked, the refusals, the CSRF checks, the write limit and the read
  limit shared with the tab, no value in a log; `TestGetFormDropsPinsPrefill`: a module's prefill of a `pins` field is
  dropped and logged once, with no value), the exports (`export_test.go`: a browser's session gets 403, the list and
  the bundles' shapes with the hub's mapping, bundles of another form, of no bundle's shape or of another person's key
  dropped and counted and logged once per rule without the bundle, the request's ids and export checked before the
  module is asked, a module's refusal passed on) and the pins, over a fake caller; `internal/gateway`'s
  `caller_form_test.go` makes the signed `form` calls to a module behind `pkg/contract`'s verifier, and
  `caller_export_test.go` the export calls (the list, the bundles, ids not asked for, every rule of the answers, export
  actions naming undeclared exports).
- `internal/modreq`: the request channel over a fake module client and registry and a settable clock: a request runs
  through its op with the polled module as its module and its result is posted, an unknown op, args that are no object
  or too long, a panic and a bad status, an id that runs once (nothing while it runs, the stored result after, another
  op with it refused), the rate and the requests in flight (429, no poll while full), the result's retries, the polls
  following the registry with backoff, a module the registry cannot read (nothing taken or answered, backoff, the
  warning within the log limit), and no args in a log; `flood_test.go` (`TestFloodIsBounded`,
  `TestFloodOfRepeatsIsBounded`, `TestFloodWithAFailingRegistryIsBounded`, 3 s each, skipped with `-short`): a module
  that answers every poll at once with 16 fresh ids, or the same answered ones, or while the registry cannot read it,
  costs bounded polls, posts, posts at once, remembered ids, goroutines and log lines.
- `pkg/contract/requests`: a module's queue behind the real verifier (refusals, `Do`, a refusal as a result, hand-outs
  again after `ResendAfter`, the timeout, batches of 16).
- `internal/live`: the live relay behind the hub's real HTTP engine (`httpx.NewEngine`, every middleware) with a fake
  module, registry, people and sign-ins: `live.create` and its refusals and limits, its idempotency by the request id
  (the same session again, past its end and at the limit too; another request or module gets its own; an id reused
  for another person is 400), the relay both ways unchanged, the
  refusals before the upgrade (no sign-in, another origin, a cross-site page, a plain GET, the connect limit), every
  close code after it, the replacement, `live.delete`, the module's own closes, the expiry and the idle close, access
  ending mid-stream (switch, sign-out, the owner's change, the erase), the message caps, the rate caps (frames, texts,
  bytes, input) and floods (of frames, of tiny texts, of input), creates of two modules that never wait for each
  other, the pings, the shutdown and a session that outlives its service. `internal/live/livetest`: the
  test client against a stand-in of the route. `internal/httpx`'s `TestServerUpgrades`: a WebSocket through the real
  server and every middleware, the 101 in the request log, an event stream next to it still flushing.
- `internal/bundle`: the bundle choices of a person (the default and its one-time storage, new, needs setup, a service ticked
  but excluded or stopped, a refused id, what a save adds, the stable order, a default racing a save), over the fake store
  of `internal/admin/admintest`; the Mongo store and its cascades are `internal/store`'s integration tests.
  `Selection.Update` has its own tests there too (what a save adds and removes, the refusal of an add, the card's probe
  timeout for a module that hangs; `TestUpdateDecidesOnTheStateItReplaces`: a save decides on the choice it replaces,
  read again in its transaction), and so has the status cache (kept 30 s, a failure at most 5 s and never as set up,
  per person, shared with the default, bypassed and dropped by a save, bounded in size: `cache_test.go`).
- The bundle's account API (`internal/admin/bundle_test.go`), over the harness of the account API with the real
  `Selection`: `GET /api/account/bundle` before a save, after a save (new, needs_setup, a service not set up), empty
  and with icons, that `GET /api/account` carries no `bundle` and calls no module, and that the card keeps status answers; `PUT /api/account/bundle` that removes with no step-up, that adds without one (403 `step_up_required`,
  nothing saved or audited, a stale step-up too) and with one, refused ids and bodies, a member who may not use a service,
  per-person ticks, the `bundle.update` audit entry, the guards, and the connections list and revoke of a grant of `all`
  (and that a view of the modules does not break on one).
- The bundle door, `/mcp/all` (`internal/gateway`'s `bundle_*_test.go`), over two fake modules behind the identity
  checks, one on the MCP Go SDK (stateless, event streams) and one answering JSON as fastmcp does:
  `TestBundleCurrentEra` (the SDK's client, 2026-07-28 `server/discover`: server info, tools without `listChanged`,
  the merged instructions, the calls and each one's identity, `Mcp-Name`, `Mcp-Param-*` and log line),
  `TestBundleLegacyEra` (raw `initialize`, `tools/list`, `tools/call`: only the id and the name rewritten), `TestBundleCacheHints`
  (`cacheScope` private, `ttlMs` 60000), `TestBundleEveryContentTypePasses` (the module's result, its `_meta`
  included), `TestBundleModuleFailures` (a JSON-RPC error from JSON and from an event stream, `input_required` passed,
  a 5xx the hub's tool error, no answer in the door's time, a module that is down),
  `TestBundleLeavesOutAModuleThatCannotList` (and the failure kept 30 s), `TestBundleUnknownTools` (unticked, off,
  the person left out, also for a client that kept the list), `TestBundleTokens` (a module's token on `/mcp/all` and
  the bundle's on a module door are 401, a native app's 403, `/mcp/all/<x>` 404, GET and DELETE 405),
  `TestBundleOffWithoutASelector`, `TestBundleInFlight` (the bundle's places and the module's, shared with its own
  door), `TestBundleLongCallStaysAlive` (the hub's stream pinged at the interval until the result),
  `TestBundleClientGoneCancelsTheModule`,
  `TestBundleRecheckCutsACall`, `TestBundleSubscriptionsListen` (acknowledged with nothing and closed),
  `TestBundlePromptsAndResources` (-32601), `TestBundleDefinitionsArePerPerson` (no definitions shared between people
  or families), `TestBundleNewVersionReplacesTheDefinitions`, `TestBundleSpeaksTheLegacyEraToALegacyModule`,
  `TestBundleSelectorFailure`, `TestBundleBuildsItsServerOnce` (one server per person and what it is made of),
  `TestBundleWarnsOncePerModule` (a module that cannot be listed, logged once), `TestViewCacheForgetsABuildThatPanicked`;
  `bundle_text_test.go`: the rename of tool mentions (whole words, names with `_` only),
  the schema descriptions (cleaned, `TestBundleCleansSchemaDescriptions`), the tool mapping (a tool listed twice, a
  member that could not list), `TestBundleLabelsNamesThatReadTheSame` (invisible characters and look-alikes: ids
  shown), `TestBundleCapsTheInstructionsAsShown` (the cap after quoting), `TestBundleConsentCleansToolTitles`, names
  over 64 characters and the merged instructions.
  `internal/modules`' `bundle_test.go`: the bundle's members (running, allowed, each once, in deploy order), its
  consent tools, `TestMakeBundleLeavesOutWhatTwoClaim` (one bundle name in two modules or one, in either order, a
  module only known to the hub, names over 64 characters, two members with one name) and the catalog's resource
  `all`, `TestBundleReadsALightSnapshotOfTheRegistry` (the records read once, without icons, again after a write),
  `TestARecordedNamespaceIsIgnored` (a record stored with the retired `namespace` reads, bundles by the id and syncs
  with every tick, grant and consent kept);
  `bundle_removal_test.go`: a removal (data kept) and a module the
  deployer forgot pull it from every bundle choice. `pkg/contract`'s `bundle_test.go`: the name rule and its checks,
  and `TestParseRefusesTheRetiredNamespace` (refused by `Parse` with what to do, dropped by `ParseRecorded`). The
  deployer's side of the retired field: `internal/deployer/check`'s `TestInspectRetiredNamespace` and
  `internal/deployer/jobs`' `retired_test.go` (a `state.json` with it loads, a recorded version is rebuilt at boot
  and rolled back to, the next save drops it, a new version with it is refused).
- The bundle's defences (`internal/gateway`'s `bundle_security_test.go`, the findings of the security review):
  `TestBundleRefusesBatches` (a JSON-RPC batch is 400 -32600 and reaches no module),
  `TestBundleDoorAndSDKReadOneMessage` (case variants, duplicates, a second message, a response: refused before the
  SDK), `TestBundleSDKNeverRunsACall` (the SDK's server refuses a `tools/call`),
  `TestBundleNamesNeverPassBetweenModules` (a module whose tool claims another's bundle name: both tools left out,
  whatever the deploy order or the ticks, one warning each), `TestBundleConsentAndDoorShareTheNames` (the consent's names and
  groups are the door's), `TestBundleModuleTextsCannotForgeTheInstructions` (names and descriptions on one line,
  structure-like lines of a module's instructions escaped, the rule repeated),
  `TestBundleModuleTextsCannotHideWhatTheyForge` (invisible characters, odd spaces, look-alike letters and markup:
  normalised, quoted, escaped; names that read the same get their ids), `TestBundleRelaysAnAnswerAsIs` (any size and
  shape, byte for byte but for the id and the hub's framing), `TestBundleStalledAnswersHoldNothingOfOthers` (a module
  that announces 4 MiB and goes
  silent: other calls pass, a write's answer is the module's), `TestBundleDefinitionsAreBounded` (only declared tools
  are kept; 512 KiB, 10 pages and 32 KiB of instructions, a module over them left out),
  `TestBundleCapsWhatItMakesOfTheDefinitions` (the caps after the rename), `TestBundleDefinitionsExpire` (10 minutes,
  served old while asked again in the background, also while that fails), `TestBundleHangingModuleCostsOneShortWait`,
  `TestBundleDefinitionsArePerAssistant`, `TestBundleRefusesAnMCPPathInTheHubTree`,
  `TestBundleAnswersNonPOSTBeforeTheBuild`, `TestBundleRecheckCutIsLoggedOnTheSubCall`, `TestBundleLogsNoModuleData`
  (a module's data planted in unreadable definitions and answers, and a client's arguments, reach no log line),
  `TestBundleTellsTheAdminWhatItLeavesOut` (the `bundle.left_out` audit entries, once each). The bundle's memory
  under big answers and bursts is a measurement (`bundle_memory_test.go`: the scenarios of both security reviews, the
  heap's peak printed; the answer shapes, JSON and event streams, fail past a bound): run it alone and without
  `-race`, `FH_BUNDLE_MEMORY=1 go test -count=1 -run TestBundleMemory -v ./internal/gateway/`.
- The bundle's framing of module answers (`internal/gateway`'s `bundle_relay_test.go`, the third review's findings,
  on the MCP Go SDK's client where a connection is at stake): `TestBundleOneModuleCannotAnswerAnothersCall` (a module
  that sprays responses for other ids, in an event stream or as its JSON answer, answers only its own call; the
  other module's real answer reaches its call), `TestBundleModuleAnswersCannotBreakTheConnection` (a 4xx or 5xx
  without a JSON-RPC error for the call, a refused protocol version, requests of the module, non-JSON events, event
  ids and an early end, an empty, 202, HTML or batch answer: each the call's tool error or its answer with the rest
  dropped, and the next call of another module works, with no GET), `TestBundlePassesOnlyTheCallsOwnProgress`,
  `TestBundleTakesAResponseByItsID` (the id after the result), `TestBundleClosesAResponseBrokenOff`,
  `TestBundleCallCaps` (the idle and total caps, the places free again), `TestBundleFramesItsOwnEventStream`,
  `TestBundleChecksTheRoutingHeaders` (`Mcp-Method`/`Mcp-Name` against the body: -32020), `TestBundleRefusesInvalidUTF8`,
  `TestBundleRelaysAPayloadThatEndsInANumber`, `TestBundleKeepsMessagesWithinTheClientsNesting`,
  `TestBundleRelaysOnlyUTF8`, and in the connection table the JSON-RPC errors the go-sdk client cannot decode;
  `TestBundleRewritesRenamedToolsInAnswers` (the module's own names of its renamed tools reach the assistant as the
  bundle names, in JSON and event streams, the id before or after the result, past the hold, split across reads and
  in an error; never another module's, an image's data, a member called data or `_meta`; `renamed` on the log line;
  the module's own door passes the answer as it is), `TestBundleOutputSchemaFitsTheRewrittenResult` (a plain output
  schema's pinned values and the structured result rewritten alike; for one that is not plain, or without the
  module's definitions, the structured result as it came and the text rewritten),
  `TestBundleKeepsTheCallAliveBeforeTheModuleAnswers` (an answer that starts within `BundleStreamAfter` framed as the
  module framed it; later, to a client that takes an event stream, the hub's own stream with pings before the
  module's headers, also for a module of the MCP Go SDK; a client that takes only JSON gets JSON),
  `TestBundleAnswersAFailureBeforeTheResponse` (a module down, a refused identity, no headers in time, the total cap:
  the tool error as JSON or as an event of the open stream, "try again" only when the call never reached the module),
  `TestBundleSurvivesATransportPanic`, `TestBundleCallNeverWaitsForDefinitions` (a call asks the module for nothing
  but the call: definitions from the cache only, none for a module with nothing renamed); `bundle_rewrite_test.go`:
  the rewrite of names in an answer against an independent reading (`TestNameRewrite*`: boundaries and escapes on
  either side, a split at every byte, the skipped
  members, protocol values and identifiers, a structured result kept, nested structures, JSON inside a text, an
  error, an answer broken off mid-word, nothing renamed, no allocation per member), `TestBundleRenamesAreTheModulesOwn`,
  `TestRewriteOutputSchema`, `TestPlainSchema` (what the Python and Go SDKs list is plain), and `BenchmarkNameRewrite`;
  `bundle_scan_test.go`: the streaming JSON scanner against RFC 8259, and every prefix of a text closed into valid
  JSON. Three fuzz targets (`bundle_fuzz_test.go`, `bundle_rewrite_test.go`; their seeds run with every `go test`)
  check the relay, the rewrite of names and the scanner against encoding/json and the go-sdk's own message decoder.
  Fuzz one at a time, bounded, on a quiet machine:
  `go test -run '^$' -fuzz '^FuzzBundleRelay$' -fuzztime 2m -parallel 4 ./internal/gateway/` (and
  `^FuzzBundleRewrite$`, `^FuzzJSONScan$`).
  A failing input lands in `internal/gateway/testdata/fuzz/`: keep it there as a seed with the fix.
  `internal/store`'s `TestBundleUpdateDecidesInsideItsTransaction` (`integration`): a change that commits
  inside another `Update`'s transaction makes it decide again on what it replaces.
- `internal/notify`: the hub's notification service over an in-memory store, a fake registry, module and relay and a
  settable clock: the sealer against `docs/snippets/push-vector.json` (every case sealed and opened, every refusal
  failing), the payloads and their size budget, every check and its result, the limits, Apple's and the relay's
  answers, the call state machine and its capabilities, the results' retries, the device and switch API, the public
  call API and its limits, the outbox loops, a person's erase and logs without content; and confirmations
  (`confirm_test.go`): device keys (proof, rotation, audit, never by the device's secret), intake as written, delivery
  only to the phones that can confirm, `no_devices`, the limits, signed answers and every refusal, the envelope kept
  only until the module takes it, the grace after `expires_at`, keys replaced and devices removed while open, the
  person's list and web decisions with the step-up, and logs without content; `trust_test.go`: the device's
  `confirm_features` (only known ones, kept, cleared, never by the device's secret), a trust confirmation delivered
  only to the phones that list `trust` or `no_devices` at once, and its approval with no envelope; `mint_test.go`: a
  mint checked against the module's forms at intake, delivered only to the phones that list `mint` (`no_devices`/
  `no_keys` otherwise), approved with the bundle the phone made and the envelope (the module's own check passes, the
  bundle opens with the phone's keys, both are forgotten once the module took the result, never logged or audited),
  and every refused answer (no bundle, another phone's bundle, too small for the bound texts, a v1 signature, a bundle
  on a denial or on a plain confirmation);
  `android_test.go`: Android phones: `android:` in `FH_APP_BUNDLES` or a refusal without it, a registration with no
  push token, device keys, a `requires: device` confirmation taken quietly and answered from the person's list, a trust
  confirmation only with `trust` in `confirm_features`, and their agree keys for forms;
  their FCM pushes (`fcm_test.go`): the token by session and by the device's secret, calls, alerts and confirmations as
  FCM pushes, test pushes (a test call with `exp` and `cap`, a test alert without), a quiet hub alert and an alert of a
  group with `quiet` and `collapse` sealed (never in an iPhone's sealed JSON), a hub alert in the Android phone's
  `lang`, the largest call and confirmation within FCM's 4096 bytes, FCM's answers that drop a device and those that
  do not, an FCM token never matched against an APNs token, `FH_PUSH_RELAY_ANDROID`'s own relay and pause, its `Retry-After` and pause never postponing an iPhone of the
  same item, a hanging Android relay holding at most half the delivery workers while another person's iPhone call and
  alert go out at once (`TestFCMSlowRelayHoldsNoIPhone`), and a push through the real relay to the fake FCM;
  discovery's `fcm` following the `fcm` list of the Android relay's `GET /v1/info` (`fcminfo_test.go`: `FH_PUSH_RELAY`'s
  answer, or `FH_PUSH_RELAY_ANDROID`'s own, read only with an Android app); a test call to a phone without its token,
  Android or iPhone, taken and ended `no_devices` (`testcall_test.go`). `internal/wellknown`'s `fcm_test.go`: the
  document without `fcm` while the relay does not list the app, and as before otherwise.
- `internal/pushrelay`, `cmd/pushrelay`: the relay's wire, signature, replays, limits and payload shapes against fakes of
  Apple (`apns/apnstest`) and of Google's token endpoint and FCM (`fcm/fcmtest`, which checks the RS256 assertion):
  FCM's request, its rules and refusals, a relay with FCM alone or APNs alone, the service account file's checks; a
  refused service account remembered with its backoff and a backdated assertion (`fcm/refusal_test.go`); a relay with
  FCM and APNs settings but no APNs key refusing to start (`cmd/pushrelay/apnssettings_test.go`).
- `internal/deployer/*`, `cmd/deployer`: the allowlist, source fetch, Dockerfile checks, plans, jobs, the runtime
  profile and the firewall over an in-memory Docker daemon, with the DNS probe of Docker's default bridge (its
  container, the resolvers opened for the default bridge alone, a probe that fails and is tried again) and the wait
  for a module's database (`dbready_test.go`: no module container before the database accepts connections, at a
  start, an update, in the sandbox and in the supervisor; each kind's port; a database that never accepts, or exits
  first).
- The resources (docs/SECURITY.md §5, "Resources and freeing disk space"): `internal/deployer/runtime`'s
  `resources_test.go` (the hub's containers, honest memory with shared memory counted and CPU from deltas, the hour's
  history and peaks, the fast pace only after a `watch` read, `TestSamplerIsFastWhileWatched`) and `disk_test.go`
  (the attribution, the reclaimable split, the measure only in the background and at most once a minute,
  `TestDiskMeasuresInTheBackground`; `TestCleanKeepsEveryRollback`: the clean never removes a rollback image or the
  deployer's own; `TestCleanNeverTouchesWhatIsNotTheHubs`: nor anything without the hub's labels),
  `internal/deployer/jobs`' `clean_test.go` (the clean as a job, `busy` both ways) and `internal/deployer/api`'s
  `resources_test.go` (the routes, the `history` and `watch` flags, 503 before the first disk measure).
- The tunnels (docs/SECURITY.md §5, "Tunnels"): `internal/deployer/tunnel` holds the pure parts: the wire types (a
  source of an unknown kind decodes and fails alone), the validation and its refusals (no key in a message), the
  rules a config turns into (`TestBuildPlan`: the exclusions, a worker's /32 before its module's /24, the kill
  switch's pin and backstop, LAN only out of the tunnel's own interface, the peer's own address dropped without it,
  as resolved and as roamed, each interface taking replies to its own address only), the addresses and peers a host may not take (`TestAddressProblem`, `TestEndpointProblem`), a
  tunnel's health and the fallback (`TestHealth`, `TestNextVia`) and the trace's parser. `internal/deployer/tunneld`
  runs the daemon over a fake kernel: the order (the inbound drop before the interface, the rules last), no change and
  no session reset when nothing changed, also with a private key that is not clamped, which the kernel keeps clamped
  (`TestDownPeerReachesDown`: a peer that never answers, at an address or with a name that gives none, is down after
  the grace with the kill switch on pinned; `TestPeerAwayAndBack`: down 180 s after the last handshake and up again at
  a fresh one; `TestAppliedAtMovesOnlyOnARealApply`), the fallback to direct and back (a route's switch said at info
  in its own words, never as a repair), a new endpoint without a new grace, repairs logged as warnings, a host
  without WireGuard left alone, the tunnels it refuses each alone (an address the host has
  or reaches, another tunnel's, one not private, a family's private peer, a family's peer at the host's own address;
  `TestRefusedTunnels`), a host network that comes to hold a tunnel's address, the host's networks unreadable, a
  family's peer never roaming to a private address (put back as a repair, not a new peer, so one that reaches the
  server only from such an address is down after the grace: `TestFamilyPeerStaysPublic`,
  `TestRoamingPeerReachesDown`), the egress guard (`TestFamilyEgressGuard`: a family's device marked and the hub's
  not, the raw chain in place before any interface, following the host's addresses, a mark or jump taken away put
  back without a new grace, nothing left without tunnels; `TestFamilyEgressGuard6`: the same in ip6tables on a host
  with IPv6, no interface when that chain cannot be written, nothing of ip6tables and one log line on a host without
  IPv6; `TestEgressGuard` and `TestEgressGuard6` in `internal/deployer/tunnel`: every address a family's peer may not
  have and the host's own, never a public peer), the drop of the peer's address
  following its roaming, the
  connections of a route that moved, changed tunnel or owner, or went forgotten, all of a round in one pass
  (`TestRouteChangeForgetsTheConnections`, `TestConntrackFlushedOncePerRound`), also of a route that moved while no
  daemon ran (`TestRestoreKeepsTheRoutesTunnelAndOwner`), the rules it could not delete reported as leftovers
  (`TestLeftoverRules`), a failed filter chain as every route's error (`TestChainFailureLeavesNoPin`), a
  route's first rule naming another table as its error (`TestRuleVia`, `TestStrayRuleIsAnError`), the cleanup and the
  exit checks. `internal/deployer/runtime/tunnels_test.go` drives the
  deployer's side with the test acting as the daemon: the strict no-op without tunnels (`runtime.json` untouched), the
  keys' files and `tunnels.json`, conflicts, a damaged `tunnels.json` failing closed, a PUT and a round never writing
  over each other, the compiled config and the daemon's container, the gate and the guard of the kill switch (a report
  of a config before the route's own last change, or with an error of the route's, pins nothing; one of another
  config's write never pauses a pinned module: `TestTunnelGuardLag`), the per-route seqs (`TestRouteSeqs`), a status
  of another daemon process, the status, the endpoints resolved again, at most once a round interval, a name that
  answers something new each time stalling no other tunnel's start (`TestTunnelEndpointSpin`,
  `TestTunnelEndpointSpinSparesOthers`), a resolver that does not answer delaying no round (`TestTunnelSlowResolver`),
  errors that go once the tunnel is up (`TestTunnelErrorsClearOnceUp`: the daemon's silence on the runtime's own
  clock, so a wall clock that stepped by minutes is no silence, and a failed lookup of the peer's name), no error
  while the daemon's first report is awaited after the tunnels' or the deployer's start, only once a silence would
  be one (`TestTunnelStartWithoutError`), a tunnel that has just appeared or whose spec has just changed applying,
  without an error, until the daemon's first report of a config with it, also when read right after the PUT of a
  deployer up longer than a silence may last, whose silence counts only from the moment tunnels exist
  (`TestTunnelAppliesAfterAPut`), the deployer's own refusals of a tunnel (the
  module pool, a Docker network, a resolver, another tunnel's address, a family's peer whose literal or name is not
  public, checked again on every resolution), the cleanup and the check.
  `deploy/firewall_test.go` checks `fh-firewall --tun` (one jump, the chain's life) with a stub iptables,
  `deploy/firewall_both_test.go` both chains together (the replies, then the workers' jump, then the tunnels', then
  the sources; neither option changes the other's rules; the tunnels' chain made before the one transaction, never
  declared in it), and `deploy/get_flow_test.go` the installer's `load_wireguard` and `networkd_keep_foreign` (the
  networkd drop-in, by systemd version).
- The codes of the tunnels' errors, pinned on both sides: the daemon's refusals (`TestRefusedTunnels`), the
  deployer's (`TestTunnelRefusals`, `TestTunnelStatus`: each refusal's code in the config and the status, a daemon
  that says none, a name that does not resolve, a route refused), the JSON of `GET /v1/tunnels`
  (`TestTunnelEndpoints`), and the hub (`TestTunnelErrorCode`: the deployer's code decides, an unknown one is
  `tunnel_error`, the words only without a code; `TestTunnelErrorCodeOf`: the words of an older deployer;
  `TestFamilyTextsAreFixed`: the family's fixed text follows the code).
- Workers through the tunnels: `internal/deployer/runtime/tunnels_workers_test.go` (`TestWorkersThroughTunnels`, the
  test acting as the daemon): a worker's /32 in the daemon's config before its container exists, with the kill switch
  on the container only once the daemon reports it pinned, a refusal when it never is and when the hub's inline route
  is not in the state, its /32 gone with it, and a new worker on its address waiting until the daemon has dropped the
  old route there; `TestRestartRemovesLeftoverWorkers`: a deployer after a crash removes a paused kill-switch worker
  before its first firewall apply and its first tunnels' config, and never unpauses it;
  `TestReusedAddressWaitsForItsOwnRuleOnly`: a direct worker on a reused address waits for a leftover rule of it only,
  not for the daemon's other errors; `TestResumeRewritesTheTunnelsConfig`: the firewall's resume writes the tunnels'
  config again for the daemon. `internal/tunnels` (`TestRouteForWorker`: the family's tunnel beats the hub's for a module with
  workers, with the family's switches, never for another family or a module without workers; `TestFamilyTunnel`: a
  family ticks such a module) and `cmd/hub/app` (`TestWorkersWiring`: the request channel serves the workers' ops,
  the tunnels take the workers' routes and reach the workers on a change).
- The blackhole: `internal/deployer/tunnel` (`TestRouteProblem`: `MissingTunnel`, a good source whose tunnel the
  state does not hold) and `internal/deployer/runtime` (`TestTunnelBlackhole`: a module's and a worker's kill-switch
  routes to a tunnel left out go into the blackhole, one without the kill switch is dropped; a worker stays held once
  the hub no longer sends its route, also in a state without tunnels, which then keeps the daemon; the worker gone,
  the config is empty).
- A worker's way out fixed for its life: `internal/workers`' `reroute_test.go` (`TestReroute`: a change that gives a
  worker another route releases it once, reason `route`, its route kept in the desired state until it goes, and the
  reconcile does the same; `TestLANChangeIsLive`: a new LAN switch alone releases nothing, the record and the desired
  state take it at once, also for a released worker, and from the reconcile; `TestDrainTunnel`: the workers through one
  tunnel released and waited for, another tunnel's left alone, no new worker through it meanwhile, the forced removal
  for a module that ignores the release; `TestCreateFollowsAChange`, `TestCreateSeesADrainThatBeganMeanwhile`: a create
  that races a change or a drain with no lock across them takes the route as it is now, or is refused) and
  `internal/tunnels`' `workers_api_test.go` (`TestModuleRowAtTheRouteCap`: a new row of the hub's tunnel at 4096 routes
  refused; `TestWorkersFollowTheTunnels`: a new or removed profile drains its workers while the old one still runs, the
  same profile again and a refused one drain nothing, every change reroutes, a tunnel the compile leaves out has its
  workers released; `TestRouteErrorCodeInTheAnswer` and `TestRouteErrorCode`: each route's `error_code`).
- Workers: `pkg/contract` (`validate_workers_test.go`: every rule of the manifest's `workers` and the sizes with their
  defaults, and `requests: true` with them), `pkg/conformance` (`TestRunWithWorkers`: the release's refusals and its
  answer to an unknown worker, and `manifest: workers`),
  `deploy` (`firewall_workers_test.go`: the `FAMILY-HUB-WRK` rules, the one jump, the `--worker` arguments refused,
  the bridged report), `internal/deployer/runtime` (`workers_test.go` over the in-memory daemon: the worker box, the
  order address → rules → route → container, the addresses from `.128` past those in use, every refusal and its
  undo, delete, a delete while the start runs (before its container and once it started), the reaper, a swap, the
  leftovers at start, no firewall before the reconcile, the pause with the firewall and the resume of only the
  workers in the record),
  `internal/deployer/api` (the
  routes over the real socket with the hub's client), `internal/workers` (the ops with the access checks, the cap
  under concurrent creates, the route, the release and the forced removal at 30 s on a settable clock, the drain, the
  reconcile, the requests-channel adapter, the superadmin routes with step-up), `internal/modules`
  (`TestJobsDrainTheWorkers`) and `internal/gateway` (`TestCallerReleaseWorker`: the release's identity through both
  verifiers).
- `internal/web` also checks that `/connect-app` is served only to `Sec-Fetch-Site` none, same-origin or absent, and
  on a hub with the Android app also to that app's Custom Tab (cross-site, `Referer: android-app://<applicationId>/`
  or without the slash, `Sec-Fetch-Mode: navigate`, `Sec-Fetch-Dest: document`): another app, a longer or shorter id,
  a path, a port, an `https` referrer, no referrer, two of them, same-site or a fetch still get the static page, and a
  hub without the app (or with an applicationId but no digests) answers it exactly as before.
  `TestEndToEndAndroidAppConnect` sends the Custom Tab's request through the real graph.
- `internal/wellknown`, `internal/core` (`applinks.go`): the iPhone app's public documents (the apple-app-site-association
  and the discovery document: their bodies, headers, `404` when not configured, no redirect) and the checks of
  `FH_APPLE_APP_IDS`, `FH_APP_SCHEME`, `FH_APP_STORE_URL` and `FH_APP_NAME`; `internal/web` also checks their meta tags in the page.
  The Android app's (`android.go`): `/.well-known/assetlinks.json` only with an applicationId and digests, by the
  AASA's rules, the iPhone's documents byte for byte with and without it (`TestDocumentsWithoutAndroid`), the checks of
  `FH_APP_ANDROID_CERT_DIGESTS` (`internal/config` too: it needs `android:` in `FH_APP_BUNDLES`) and the page's
  `fh-app-android` tag, only with a scheme.
- `internal/gatekeeper` (`androidstatus_test.go`, `native_test.go`): Android Key Attestation is wired only with the
  Android app and app connect on (discovery says `android_key_attestation`; otherwise the iPhone's part, and nothing
  fetched), `FH_APP_ATTEST_APP_IDS=none` with it stops the start, and Google's status list against a fake server, never
  Google: every serial refused until a list loads (logged once a minute), then only the listed ones; a failed or
  malformed refresh keeps the last list, and so does an empty one (logged as an error), the retry doubles from 30
  seconds to 15 minutes and follows `Retry-After` up to an hour, a list past 48 hours is logged as an error; `ETag`,
  `Last-Modified` and `304`; redirects only to https on the same host, at most 3 (`TestAndroidStatusRedirects`); the
  size cap; `Cache-Control` max-age less `Age` between 1 and 24 hours (`TestFreshness`); `Revoked` under `-race` while
  the loop swaps lists.
- `internal/tunnels`: the WireGuard tunnels' hub side over an in-memory store, a fake registry, deployer, notifier and
  Telegram: the profile parser (`profile_test.go`: a router's profile, every refusal with its code and line, the
  warnings, no key in a message or a print, refusals past the 20 listed after a flood of warnings, `Profile.Check`, the
  address rules), the precedence table of the kill switch, LAN only by a module's own switch (`lan_test.go`), the
  desired state the deployer gets (a tunnel that cannot go left out alone, its routes kept, past 64 the last family's),
  `RouteForWorker`, the generations (sent on start and on change, never twice for nothing, again when the deployer is
  behind, above it when it is ahead, a tunnel the deployer refuses left out and offered again), the incidents (one
  alert, a quiet end only after 10 minutes back, a flapping line as one incident, none twice across a restart, the 6
  alerts a day of Europe/Warsaw and the day's last saying so, a family's owners only, sent without the write lock), and
  the routes (`api_test.go`: the gatekeeper's real sessions, CSRF and step-up, LAN opened only per module and with
  step-up, both scopes, the superadmin kept out of a family's tunnel but the removal of a broken one, unique private
  addresses, fixed texts for a family, no key in an answer, a log or the audit).
  `internal/notify`'s `hub_test.go` covers the hub alerts (to owners only, checked again when they go out),
  `internal/deployclient`'s `tunnels_test.go` the three calls, and the Mongo store's `tunnels_integration_test.go` the
  sealing (no key in the document, a profile of another tunnel or key does not open, a profile that fails the check not
  kept), the targeted writes, the cascade and the generation counter, and a row's `lan` kept only when
  true. Past 4096 routes the newest workers' are left out (`TestDesiredCapsRoutes`).

## Integration tests

Integration tests carry the build tag `integration`:

```sh
go test -race -tags integration ./...
golangci-lint run --build-tags integration ./...     # lints them too
```

They start Docker containers and networks with fixed test names or labels (`fh-t11-mongo`, `family-hub.t42`,
`fh-mod-t41-*`, `fh-e2e-*`), so **do not run two integration runs at once on the same Docker daemon**, and never run
them on a host that runs a real stack: the runtime tests apply the firewall to Docker's default bridge, so other
containers there lose private addresses for the duration, and the stack test uses the stack's own names. Every test
removes what it made; after a killed run look with `docker ps -a`, `docker network ls`, `docker volume ls` and
`docker images 'fh-*'`.

### Mongo store

`internal/store` runs against a throwaway `mongo:8.0 --replSet rs0` container. The tests of the gatekeeper's own store
(accounts, passkeys, sessions, OAuth, the audit) live in the MCP Gatekeeper repository; here are the hub's collections
(`modules`, `account_modules`, `person_setups`, `tab_pins`, `bundle_choices`, `person_erases`, `module_alerts`, `hub_settings`, the notification
service's `notify_devices`, `notify_switches`, `notify_items`, and the live relay's `live_sessions`: open counts, the
TTL index, one session per module's request id, a session another store reads after a restart) and their cascades.
`TestWorkers` covers the workers' `workers` and `worker_limits`: the states a record may move between, its cascade
with its person and account, and the limits of a wiped module going; `TestTunnels` also checks that a deleted person
is named in no tunnel's `updated_by`.

### Deployer runtime and sandbox

The runtime runs in the test process, with containers standing in for the stack: a "deployer" container, a "hub"
container on a "core" network, a probe module and privileged host-network helpers. The tests prove the owners and modes
on disk, the sandbox profile seen from inside a module, isolation with positive controls (a module cannot reach another
module, the hub's database, the host, the cloud metadata address or the LAN; it reaches the hub's front door, DNS and
public HTTPS), the firewall's idempotence, fail-closed behaviour and IPv6 rules, swap with rollback, the managed
databases, reconcile and the supervisor's backoff. `workers_integration_test.go` proves a worker's box from inside a
real one: none of the module's secrets, KEK, hub keys, `/data` or database; of its module's /24 only the main process
on `http.port` (not the hub, a process, another worker, another port of main; each target reached first from the
module, and the worker's own blocks shown to be the firewall's by removing it); DNS and the internet open; the fixed
address and its rules in place before the container existed; the sizes of `/work`, `/tmp` and `/dev/shm`; and the
reaping of a deleted, a stopped, an ended worker and of every worker at a deployer's restart. It needs a daemon that
passes bridged traffic through iptables (Docker Desktop does).

On Linux the suite must run as root, as the deployer does in the stack: a test binary started by another user builds the
probe as that user and re-runs itself with `sudo -n` and a minimal environment (`PATH`, `DOCKER_HOST`, `FH_T42_KEEP`, a
home of its own). Without passwordless sudo it fails and says so. `FH_T42_KEEP=1` keeps a failed test's resources
(remove them by label afterwards). The first run pulls `mongo:8.0`, `postgres:17-alpine`, the pinned Dockerfile frontend
and the base images of `examples/hello`.

To exercise a real Linux daemon from a Mac, run the suite inside a privileged Docker-in-Docker container (with `--ipv6`
so the IPv6 tests run). Copy the working tree into the container rather than bind-mounting it.

`TestIntegrationTunnels` (`tunnels_integration_test.go`, about five minutes) runs the real tunnel daemon against fake
home routers: privileged containers with WireGuard on a "wan" network, and behind each, in namespaces of their own, a
target (whose link drops ICMP "fragmentation needed": a path MTU black hole) and a home LAN server; besides, a target
only the direct way reaches, behind a veth of the VM. It needs WireGuard in the daemon's kernel (Docker Desktop's
has it built in) and `apk` to reach Alpine's mirrors once (`wireguard-tools-wg`). It proves the target sees the home's
address, the hub's and the deployer's traffic going direct, LAN denied and allowed per route (only through the
tunnel, never to the VM's own networks, with positive controls), the MSS clamp (a 4 MB download over the black hole
works, and stalls with the clamp removed while the daemon is paused), the exit check, the kill switch on a tunnel
whose home is away (blocked, and never direct) and off (direct, and back after a fresh handshake; that family
tunnel's private key is not clamped, as a profile's may be, and its device is never configured again), tunnels the host
may not take each in error while the others work (an address in a network of the VM's, another tunnel's address, a
family's peer whose name gives a private address, a public address), one home's reply into the other tunnel's
connection dropped (and let in with the chain's last rule removed while the daemon is paused), the egress guard, IPv4
and IPv6 (the wan is dual-stack: the second home's packets SNAT'd to 10.77.0.9, then sent to the VM's IPv6 address
SNAT'd to fd77::9, each routed by the VM to the home: after the daemon's repair one authenticated packet roams the
family's device there again, and with the daemon paused a capture in the VM, the probe's `sniff`, sees nothing leave
for that address while a module sends through the tunnel; with the guard's jump removed, from iptables' or
ip6tables' raw OUTPUT, it sees the device's UDP go there: the positive control), the endpoint
resolved again after the home's address changed (180 s until the tunnel counts as down), a restart after a wiped
host (a kill-switch module does not start without its rules), and no trace once the tunnels are gone. The harness
builds `cmd/fh-tunnel` next to the probe (`FH_T42_TUNNEL` for the run as root). CI skips this one test
(`GITHUB_ACTIONS`, passed on to the run as root) to stay light: most of its time is spent waiting for WireGuard's
timers. It runs on the Mac before every release:

```sh
go test -race -tags integration -run TestIntegrationTunnels -timeout 30m ./internal/deployer/runtime/
```

It skips itself, saying so, when the daemon's kernel has no WireGuard.

The tool and home images install `iproute2` and `wireguard-tools-wg` on top of a freshly built firewall image, so
those steps download their packages on every run. On a metered line, `FH_T42_TOOL_BASE=<image>` names a local image
that has bash, iptables (and -legacy), iproute2 and wireguard-tools already (an earlier run's home image, tagged): the
tool image is then that image with this checkout's firewall script, the home image the tool image, and no package is
downloaded.

`TestIntegrationWorkerTunnels` (`workers_tunnels_integration_test.go`, under a minute, on the same fake homes and the
workers' probe image, skipped on CI as well) puts workers of one module through a family's tunnel and its module
through the hub's: the worker exits through the family's home (the family's tunnel beats the hub's), never the
direct line nor, with LAN off, the home router's own public address (on its loopback, routed by the VM: the wan is a
network of Docker's, which the tunnels exclude; with LAN on another worker reaches it and the home's LAN), and still
reaches its main process and nothing else of its /24; with the kill switch on its /32 is routed
and pinned before its container exists, and a worker whose very first request tries the direct line never gets
through (the same command direct does: the positive control); its route's LAN switched on and off while it runs
opens and closes its home's router and LAN within the daemon's round, the same container, never restarted, the same
way out; a worker without a route of its own goes as its module
does, through the hub's tunnel; a module the family did not put there has its workers go direct; and a worker that
goes takes its /32 rule and its rules in `FAMILY-HUB-TUN` and `FAMILY-HUB-WRK` with it. With the daemon paused and
the worker's ip rule deleted, its backstop still drops everything it sends (deleted too, the worker would leave by its
module's way: the positive control), and the daemon, back, puts both again. A tunnel that drops out of the state (left
out at the hub, then removed) holds the kill-switch worker in the blackhole: it reaches neither a tunnel nor the
direct line, only its own main process, until it is gone, while a worker without the kill switch goes its module's
way (the positive control). It needs bridged traffic through iptables, as the workers' tests do.

### Deployer source: the GitHub test

`internal/deployer/source/github_integration_test.go` asks GitHub itself (anonymous HTTPS, read-only) for a commit that
exists only in a fork and checks that the deployer refuses it when asked through the upstream's URL. If the fork is
gone, set `T4R_FORK_SHA` and `T4R_UPSTREAM` to a fresh pair.

### End to end

`TestEndToEnd` builds `examples/hello`, starts a throwaway Mongo replica set and the real Fx graph of `cmd/hub/app`
behind a TLS `httptest` server at `https://hub.example.com:<port>`. A fake deployer reports hello as running. The walk:
the admin commands over the real admin socket; a virtual passkey registers the first person and account; the owner
switches the module on; ChatGPT's 401 with `resource_metadata`, dynamic client registration, authorize, consent,
approval and the token exchange with PKCE; hello's `icon.png`, read by the deployer's `check.Inspect`, served by
`/api/account/icons`; MCP `tools/list` and tool calls; a second account with its own connector
sees none of the first's data; a second connector of the same person is one click; no secret reaches any log line. The
data directory is under `/tmp` on a Mac, because the admin socket path must fit in 103 bytes.

`TestEndToEndPersonSetup` drives a fixture module with a personal setup in two steps and a sealed field, served in the
test process on the hub's identity keys, through the same real hub: two people of one account each get their own
state, a member writes theirs, a plaintext for a sealed field gets 400, a sealed value replayed for another person
does not open, "forget me" clears one person only, and a unique marker sealed and submitted reaches the module but
appears in no log line, no document of the hub's database (the audit included) and no answer.

`TestEndToEndSetupCode` drives a fixture module whose setup asks for a phone number and then shows a pairing code (a
step of only a `code` field): `GET /api/account` says `has_setup`, the code reaches the sheet on the answer to the
phone number, on a re-read (a GET) and on a PUT with no values, a write that carries the code field's key gets 400 and never reaches the
module, the module's "the other device took it" ends the setup, the disconnect (the phone number `""`) goes through
while the module is switched off, and the code appears in no log line and no document of the hub's database (the
audit names `phone` only).

`TestEndToEndReleases` walks a module's update by release tags with the hub's real deployer client against local
fixture repos with annotated tags.

`TestEndToEndAppLinks` starts the hub with the iPhone app's settings and checks, over TLS, the
apple-app-site-association (`200`, JSON, no redirect), the app-link meta tags in the built page, and the whole discovery
document with the gatekeeper's part. `TestEndToEndAppLinksByDefault` starts one with no app settings (the official app's
scheme and name in the page and the scheme in the discovery document, no association file, no App Store banner) and one
with `FH_APP_SCHEME=off` and `FH_APP_NAME=off` (no app meta tags, `"app": null`).

`TestEndToEndNativeSession` is the iPhone app against the real hub: it registers the first passkey with
`"session_transport": "header"`, then uses only `Authorization: Session <token>` (no cookies) on the gatekeeper's routes
and the hub's own (modules, visibility, a switch, icons), lists its session as "Family Hub AI on iPhone", makes and
withdraws a device link, and checks that writes still need the CSRF header, that the token is no cookie and no MCP
bearer, that logout ends it, and that no token reaches a log line.

`TestEndToEndAppConnect` is app connect against the real hub: a browser session approves a PKCE challenge
(`POST /api/me/app-connect`, `400` for a short one), the app client exchanges the code with the verifier for a device
link token (`POST /api/auth/app-connect/token`: a wrong verifier is `404` and leaves the code alive, a second exchange
is `404`, a browser's headers are `400`), `POST /api/auth/token` knows the token as a device link, and neither the code
nor the token reaches a log line.

`TestEndToEndAndroidAppConnect` is a hub with the Android app (`android:` in `FH_APP_BUNDLES` and
`FH_APP_ANDROID_CERT_DIGESTS`) whose revocation list comes from a fake Google: discovery adds
`android_key_attestation` to the iPhone's keys, the hub fetches and loads the list at start, serves
`/.well-known/assetlinks.json` (and still no AASA) and the page's `fh-app-android` tag; at the exchange an Android body
that proves nothing (no chain, a garbage chain, an unknown format, Apple's fields mixed in) and the iPhone's without a
real attestation are each `400 attestation_invalid`, and the code reaches no log line. A real chain needs a real phone:
its verification is the gatekeeper's own tests'.

`TestEndToEndNotify` is a module's call through the real hub: a fixture module with `notify: [alert, call, confirm]`
served in the test process, a fake push relay that checks the hub's signature, and the app's own session. The app registers its
iPhone with a seal key; the module writes an outbox item; the relay gets a VoIP push whose payload opens with the
device's key and only for its bundle and device; the phone answers through the public call API with the capability
inside; the module gets `answered` with the item's account and person; the device updates and deletes itself with
its secret; and no text, key, token, secret or capability reaches a log line.

`TestEndToEndTab` opens hello's tab through the real hub (switched off, then on; the pins; two notes in the viewer's
language; a row's action and its refusal). `TestEndToEndPinsPrefill` (a fixture module that prefills its `pins`
field) shows the real hub dropping the value and logging the module, form and field once, never the value.
`TestEndToEndForms` sends hello's form through it: the tab's own "Add" (a
document action) opens the form, whose fields carry their types (`text`, `datetime`, `sealed`), the text's `scan`
and the sealed one's autofill hint, and whose state carries hello's key; a marker sealed with the form label is sent, opens in hello (the
row's badge says so) and is found in no log line, no document of the hub's database and no answer; "Edit" on the row
opens the form prefilled (a `text` and a `datetime`, never the sealed field); hello's refusal reaches the browser at
its field with its code, and a value sealed to another key is `key_expired`; the hub itself refuses a plaintext for
the sealed field, a date-time without its offset, an unknown key and ids of no action; a document action posted as a
plain one reaches hello; and the form is 403 while the module is switched off, 404 once it is hidden, 404 for a form
hello does not declare.

`TestEndToEndConfirm` is a module's confirmation through the same real hub: the app registers its iPhone with device
keys made in software, the module asks to hand a bundle sealed to that phone to its receiver, the relay gets a
time-sensitive alert, the phone fetches the item with its capability, opens the bundle, seals an envelope to the
receiver's key and answers with a signed approval; the module's own `confirm.VerifyAnswer` passes and the receiver opens
the envelope; the hub's database then holds neither the envelope nor the bundle. A `requires: any` confirmation is
approved by the app's session within its sign-in's step-up (`via: passkey`). A trust confirmation (pairing a
receiver) ends `no_devices`/`no_keys` while the phone's registration lacks `confirm_features: ["trust"]`; once the app
lists it, the next one reaches the phone, which approves it with a signed decision and no envelope that the module's
own check accepts. No secret reaches a log line.

`TestEndToEndAndroid` is an Android phone through the same real hub, with `android:` in `FH_APP_BUNDLES`: the app
registers it with device keys made in software and no push token; the device-sealed form of a second fixture names
its key id and takes a bundle sealed to it; a `requires: device` confirmation that shows a bundle sealed to it reaches
no relay, waits in the person's list, and the app's own session hands it its capability; the phone opens the bundle
and answers with a signed approval, which reaches the module from `Android phone` and passes its own check. No secret
reaches a log line. `TestEndToEndAndroidPush` sets `FH_PUSH_RELAY_ANDROID` to a second fake relay: discovery says
`fcm`, the phone registers its FCM token, and a module's call reaches that relay as an FCM push whose payload opens for
the app and the device, within FCM's size, and so do the phone's test call and test alert (`kind` `test`), while
`FH_PUSH_RELAY`'s relay gets nothing. `TestEndToEndAndroidFCMFromRelay` names an Android app on a hub whose only relay
lists no FCM app: once the hub has read its `GET /v1/info`, discovery leaves `fcm` out.

`TestEndToEndModuleAccess` walks the per-person module access through every door of the real hub. Alice (the owner), Bob
and Carol sign up with virtual passkeys, each connects an assistant to hello (DCR, PKCE, consent) and pins its tab; Dana
is a fourth member. ring, a fixture served in the test process with a fake push relay, is the module of the
notifications. The default (the whole family) lets all three in; the owner without a fresh passkey gets `403
step_up_required` and a member `403 forbidden`; after a step-up, picking Bob alone answers the stored list (the owner's id
dropped, duplicates gone) and the family log holds `module.access` with counts only. Then Carol is out: her access token
is `401` (revoked with her connection), her refresh token is `invalid_grant`, a new connector stops at the consent (`403`),
and her account, icons, pins, tab, action, form, status, setup and notification switches answer as for a module that does
not exist (`404 not_found`), while Bob and Alice keep their tokens and pins. A call that rang Carol's phone reads as
`missed`, cannot be answered and ends `refused`/`no_access` (the module hears it); an item the module leaves for her
afterwards ends the same and sends nothing, while Bob's passes the check. Putting her back shows the module again (her
pin gone, her old tokens still dead), a new consent connects a new assistant, and the module was never asked to forget
her; removing Dana takes her id off the list and the hub asks the module to forget her alone. A call that rings once the
owner has reopened the module to the whole family stays ringing and answerable after a family-wide switch-off, as it did
before access existed. No token, code, capability
or secret reaches a log line. A confirmation of a person left out (404, `refused`/`no_access`) is covered by the notify
package's tests, not here.

`TestEndToEndLive` is a live session through the real hub: a fixture module served in the test process (the request
channel of `pkg/contract/requests`, an outbox, and a WebSocket that streams a frame every 50 ms and echoes each input),
and a fake push relay. Alice signs up and Bob joins with passkeys of the test client (`internal/live/livetest`, as the
app does), the module asks for a session over the request channel (an unknown op and bad args refused), an alert names
it and the push's sealed payload carries it, Alice's viewer gets the meta, the state and the frames (one saved as PNG)
and her click, key, text and done reach the module, which echoes them; the module's WebSocket carries her identity of
scope `live`. Bob's viewer of her session gets 4004, a page of another origin 403, no sign-in 401, a plain GET 426; a
second viewer replaces the first (4002); `live.delete` closes the viewer (4000) and the session is gone; a session of
2 s closes its viewer (4001); the owner switching the module off closes Bob's viewer (4003) and refuses new sessions;
a fifth open session of a person is 429 `too_many` with its limit. No token, passkey, input or module text reaches a
log line.

`TestEndToEndBundle` walks the bundle, the one connector at `/mcp/all`, through the real hub with two modules running:
examples/hello (a container, answering in event streams) and photos, a fixture served in the test process on the Go SDK
that answers JSON, as fastmcp does, and records the identity and the tool name of every `tools/call`. Alice (the owner)
and Bob (a member) are in one family, Carol in another. Bob's card (`GET /api/account/bundle`) shows both modules,
ticked, nothing saved. He connects an assistant to `/mcp/all`: the 401 with `resource_metadata`, the metadata,
registration, authorize, the consent screen whose tools are grouped by service (`group`) and whose approval answers
`403 step_up_required` until his passkey step-up, then the token with PKCE. The SDK's client (2026-07-28:
`server/discover`, `tools/list`) finds both modules' tools under their bundle names, with titles «Name · ...»,
descriptions «[Name] ...» and the merged instructions; a call to each module reaches it with Bob's identity, the
assistant (`clt`) and the module's own tool name (body and `Mcp-Name`). A raw-HTTP client of the handshake era does
`initialize`, `tools/list` and `tools/call` the same way. Bob unticks photos (no step-up): the next list lacks its
tools and a call is "unknown tool", also with a list the client kept; ticking it again is `403 step_up_required` until
a step-up. Alice leaves Bob out of photos: its tools go from his bundle at once, his card stops showing it, his tick
and his bundle grant stay, and restoring the access brings the tools back. A new version of photos that adds a write
tool revokes no grant (the bundle's two, nor Bob's own connector of photos) and the tool shows in both eras' lists and
in the consent of a new connector. Carol's bundle token reaches her family's modules only, a module's token on
`/mcp/all` and the bundle's on a module door are `401`, removing photos (with its data) pulls it from every person's
choice in the database, removing Bob deletes his choice and kills his token, and no secret reaches a log line. A client of
the 2026-07-28 era keeps a `tools/list` for the hub's `ttlMs` (60 s), so the test opens a new session where an
assistant would refresh.

`TestEndToEndSelfDelete` is "Delete my account" through the real hub on MongoDB. Bob, a member, holds everything a
person can leave behind: a browser session and the app's, an iPhone and an Apple Watch registered with ring (the fixture
of the notifications, with `person_delete`) and a switch of his own, a call of ring ringing on them, hello's tab pinned,
his place in hello's list of selected people, an assistant connected to hello, a device link and a recovery link. The
superadmin is refused (`409 superadmin`), Bob without a fresh passkey gets `403 step_up_required` and with a wrong name
`400`; then the app deletes his account (`204`, no cookie). Every session, token and link of his is dead, he is off the
list, the family's data in hello stays, ring is asked to forget him, his call ends `refused`/`person`, the family's log
holds `account.member.leave` (role `member`) and `person.erase` (reason `removed`), and a scan of every collection finds
his id only in the audit and the ended notification (its TTL): no `invites` document, his links went with him. A co-owner (made one in the
database: the hub offers no co-owners) leaves from the browser, whose cookie is cleared; the last owner of another
family is refused (`409 last_owner`) with and without a fresh passkey. No secret reaches a log line.

`TestEndToEndDeviceForms` sends a form whose password is sealed to the device through the real hub, to a fixture
module served in the test process. Bob signs up in the app (Alice, in the browser, invited him) and registers his
iPhone with device keys made in software; the form he reads names the id of his agree key (an empty list before) and
carries no module key; the bundle the app seals to that key, with the text fields bound in, reaches the module exactly
as sent and with no password in `values`. A bundle sealed to another key, one with no room for the text it binds, one
over the size limit, a malformed one, an unsigned one, the password in `values` and Alice's browser (403
`device_required`) are refused before the module is asked. A bundle whose bound site is not the one sent passes the
hub (it cannot open one) and fails the phone's `expect` check. A forged bundle (sealed to his agree key with his
binding, signed by a key of the attacker's) passes the hub, which checks the signature's shape only, and is refused
by his phone's bundle key (`confirm.ErrSignature`) before anything opens. No bundle reaches a log line or the hub's
database.

`TestStack` (opt-in with `FH_E2E_STACK=1`) runs `deploy/install.sh --src <repo> --no-up` into a temporary folder, brings
up `mongo` and `hub` with `docker compose` and asks the running hub for `hub admin status` and `setup-link`. It uses the
stack's fixed names (`fh-hub`, `fh-mongo`, `fh-edge`, `fh-core`).

### A module on the real stack (`e2e/localstack`)

`e2e/localstack` (build tag `integration`, a command, no tests) runs the whole stack on a local Docker for a module's
own end-to-end runs: what only the real stack does, the deployer's build from source, its sandbox, firewall and worker
boxes, the tunnels and their daemon, the live relay, the MCP door. It is test tooling and never ships. Every command
that touches Docker refuses a Docker host that is not Docker Desktop's VM (on Linux the Docker host is the machine
itself; set `FHI3_FORCE=1` on a machine made for tests) and refuses to run next to another stack on the same Docker
(the stack's names are fixed), and its runs create networks and firewall rules, so on a shared Docker take whatever
lock the team uses. Everything is in one state directory
(`-dir`, default `/tmp/fhi3` or `$FHI3_DIR`); its secrets (passkeys, sessions, tokens, device keys, WireGuard keys) stay
in 0600 files there, and no command prints one.

```sh
go build -tags integration -o /tmp/localstack ./e2e/localstack
/tmp/localstack up -src .                     # install.sh --proxy, the images, the test override, the stack
/tmp/localstack repo -name example/notes -from ../notes -ref main
/tmp/localstack allow 'git.example.test/example/notes@main'
/tmp/localstack install git.example.test/example/notes@main
/tmp/localstack person -name Alice            # the superadmin and owner, by the setup link
/tmp/localstack person -name Bob -by Alice    # a member, by Alice's invite
/tmp/localstack api -as Alice -stepup PUT /api/admin/modules/notes/visibility '{"all":true,"accounts":[]}'
/tmp/localstack api -as Alice POST /api/account/modules/notes/enable
/tmp/localstack connect -as Bob -module notes  # DCR, PKCE, the consent: tokens/bob-notes.json
/tmp/localstack phone register -as Bob        # a simulated iPhone: pushes, confirmations, sealed forms
/tmp/localstack down                          # everything above, its images, the VM's rules, the directory
```

- **The stack** is install.sh's own in proxy mode with a test override (`stack/i3.yml`): the deployer's socket on a
  volume and the admin socket on the hub's tmpfs (Docker Desktop cannot chmod a unix socket on a host bind mount), the
  hub at a fixed address on `fh-edge`, a push relay of its own and the test CA trusted by the hub (the relay) and the
  deployer (the git server). An aux container (`fhi3-aux`, the tool image) serves the front door
  `https://hub.example.test:18443` (TLS with a test CA, a reverse proxy to the hub as proxy mode wants it, published
  on the Mac's loopback), a read-only git server `https://git.example.test/<owner>/<name>.git` (git http-backend over
  the bare repos `repo` fills, so a module is installed from a local checkout and no remote repo is made) and the
  relay, which keeps every push the hub signs. A module that calls the hub's public URL (a Vault receiver) needs the
  front door on its network (`docker network connect --alias hub.example.test fh-mod-<id> fhi3-aux`) and the test CA
  in its image.
- **People** sign up with virtual passkeys as the app does (the session in the header); `api` makes one call in a
  person's session, signing them in again when it has ended, with `-stepup` for a fresh assertion first.
- **The phone** registers with a seal key and device keys (`confirm_features: trust`), opens its pushes from the
  relay (`phone pushes`: kind, id, module, title, live session, code; never the capability), answers a confirmation
  as Face ID does (`phone confirm`: a trust checked against the code the person typed, or a login whose bundle it
  opens and seals to the receiver), and sends a module's form, sealed to the device where the form says so
  (`phone add-login`, `phone form`).
- **The VM** (`vm`): `vm fixture up` runs a Linux binary in a namespace of the Docker VM behind a veth at a
  documentation address (`192.0.2.80`, which the workers reach the direct way; its certificate is in the state
  directory's `ca/`); `vm home up` starts a home WireGuard router on a "wan" network (`198.51.100.2:51820`) that
  masquerades the tunnel to the internet (the Mac's line) and, behind it, serves the binary at `203.0.113.80` (only
  the tunnel reaches it) and `192.168.77.10` (its LAN); `home/family.conf` is the profile a family uploads;
  `vm home peer-down` and `peer-up` take its WireGuard away and back.

### Compose and install script

```sh
export FH_MONGO_ROOT_PASSWORD=root-example FH_MONGO_HUB_PASSWORD=hub-example   # the example file leaves them empty
docker compose -f deploy/compose.yml --env-file deploy/.env.example config --quiet
docker compose -f deploy/compose.yml --env-file deploy/.env.example -f deploy/compose.proxy.yml config --services
docker compose -f deploy/compose.yml --env-file deploy/.env.example -f deploy/compose.proxy.yml \
  -f deploy/compose.caddy.yml config --services
docker compose -f deploy/compose.yml --env-file deploy/.env.example build hub deployer
shellcheck deploy/get.sh deploy/install.sh deploy/firewall/fh-firewall.sh
```

Without the two passwords `config` stops on purpose (they are required; a `.env` copied from the example does not
start). The proxy variant lists `deployer mongo hub`, the Caddy variant `caddy deployer mongo hub`. An install dry
run (add `--caddy` for Caddy mode: the include then names both override files):

```sh
d=$(mktemp -d)
deploy/install.sh --dir "$d/stack" --src . --public-url https://hub.example.com --no-up --no-chown
docker compose --project-directory "$d/stack" -f "$d/stack/compose.yml" config | grep source:   # all under $d/stack
```

The Caddyfile, in the image `compose.caddy.yml` pins, for each way of getting the certificate (`acme`, `acme-email`,
`staging`, `internal`); each prints `Valid configuration`:

```sh
image=$(sed -n 's/^ *image: \(caddy:.*\)$/\1/p' deploy/compose.caddy.yml)
for tls in acme acme-email staging internal; do
  docker run --rm --network none -v "$PWD/deploy/caddy/Caddyfile:/etc/caddy/Caddyfile:ro" \
    -e FH_PUBLIC_URL=https://hub.example.com -e FH_CADDY_TLS=$tls -e FH_ACME_EMAIL=ops@example.com \
    "$image" caddy validate --config /etc/caddy/Caddyfile 2>&1 | grep -c 'Valid configuration'
done
```

### The installer (`deploy/get.sh`)

`go test ./deploy/` (part of `make test`) sources the script in bash, which then runs no `main`, and checks its pure
functions: the public URL check, the mode answers and the mode of an existing stack, yes/no answers, the
official-modules list parser (comments, CRLF, names cut to printable ASCII, refused entries, the 50-entry cap) and its
entry check (the deployer's rules: no ref starting with `-`, no `..`, `//`, trailing `/`, `.` or `.lock`, no owner, repo
or host starting with a dash or a dot), what a module's `hub-module.yaml` declares (block and flow lists, quotes,
comments, CRLF, nested keys ignored), the control characters dropped from the hub's words, the DNS comparison, the
Docker version check, the CPU check (AVX on amd64, atomics on arm64), the command that finishes an install, `--proxy-ca`
(a readable PEM, proxy mode only), and the reverse proxy's diagnosis for each way `curl` fails. `get_flow_test.go` runs
the flows that talk to the stack with `docker compose`, `curl` and the terminal replaced by shell functions: the
tunnel's authorization (an expired link with someone at the terminal and with `--yes`, a DNS record replaced or not,
another failure, the end of the input), cloudflared's registration, whether a tunnel is set up (read from `data/tunnel`,
never from the hub's status), its end-to-end check through Cloudflare (a re-run whose cloudflared runs but never
registers, or registers while Cloudflare still answers 530, ends unreachable; a new name this server cannot resolve yet,
then Cloudflare's DNS over HTTPS), Caddy's certificate (in time, never, checked again at the terminal), the reverse
proxy's check (the configurations, "press Enter to check again", `--yes`, a re-run, a public URL with a port; the probe
asks 127.0.0.1 and the server's own addresses but Docker's bridges, IPv6 in brackets, never the public DNS, and adds
`--proxy-ca`'s CA), the official modules (what each manifest declares before the question, yes, no, `--yes`; each
install named and counted, a failure collected while the next goes on, the deployer unreachable, a repo allowed already
with other refs, a hub older than `hub admin module install`; `data/official-modules`: a re-run asks only about new
modules, installs the pending ones without asking and never one that was installed or declined), the setup link's state
and the next steps of a first run and of a re-run, the tunnel's DNS note on a re-run, Ctrl-C at an edge prompt, and
Ctrl-C outside the prompts (Caddy's first wait, cloudflared's registration, a module's install, the rest of the run): a
real SIGINT to the process group, as a terminal sends it, and each ends with 1 and the command that finishes it. It
needs bash (3.2 or later) and nothing else. `firewall_test.go` sources `deploy/firewall/fh-firewall.sh` the same way and
checks the rules of `--dns-from` (DNS for its source alone, never twice, before that source's drops) and the check of
its argument; it needs bash 4.3 or later and is skipped with macOS's bash 3.2.

`cmd/hub/app`'s tests cover the hub's side of the installer: `module install` against a fake deployer that walks a job
through its steps (the plan and what the manifest declares, the allowlist and fatal findings, `--if-missing`, a commit
that runs already, a failed build with the end of its log, the timeout, a second install that waits for the job of
the first, a job that succeeds while the hub never shows the module running, a first install that waits for its
secrets, control characters in the manifest's name, a check's message, a step's detail and the build log),
`cloudflare connect` and `disconnect` over a fake cloudflared and a fake Cloudflare API (the error words the installer
reads, a connect left waiting for its authorization that the next one stops, one past its authorization that the next
one waits for, a disconnect audited with what it deleted, also in part), and the status's tunnel row in each mode's
words.

The whole installer runs only on a disposable machine, never on a real server: see "The installer in a VM" below.

### The installer in a VM

`deploy/get.sh` end to end runs only on a disposable machine. With [Lima](https://lima-vm.io) on a Mac: an Ubuntu
24.04 VM with 2 CPUs and 4 GiB, no mount but one read-only folder, no ports forwarded to the Mac, and Caddy mode with
Caddy's internal CA (a VM has no public domain). The branch goes in as a Git bundle, so nothing is pushed:

```sh
mkdir -p /tmp/fh-vm && git bundle create /tmp/fh-vm/hub.bundle "$(git branch --show-current)" && cp deploy/get.sh /tmp/fh-vm/
limactl create --name=fh-vm --cpus=2 --memory=4 --disk=30 --mount-none --tty=false \
  --set '.mounts=[{"location":"/tmp/fh-vm","writable":false}]' \
  --set '.portForwards=[{"guestPortRange":[1,65535],"guestIP":"0.0.0.0","ignore":true},{"guestPortRange":[1,65535],"guestIP":"127.0.0.1","ignore":true},{"guestPortRange":[1,65535],"guestIPMustBeZero":false,"ignore":true}]' \
  template://ubuntu-24.04
limactl start fh-vm --tty=false
limactl shell --workdir / fh-vm -- sudo bash -c '
  git clone --quiet --bare /tmp/fh-vm/hub.bundle /root/hub.git
  echo "$(hostname -I | cut -d" " -f1) hub.example.test" >>/etc/hosts      # stands in for the A record
  cat /tmp/fh-vm/get.sh | bash -s -- --public-url https://hub.example.test --tls internal \
    --repo file:///root/hub.git --ref <the branch> --yes'
```

It installs Docker from Docker's repository, clones the branch from the bundle (the download and commit check of a
real install, over `file://`), runs install.sh, builds and starts the stack (a few minutes on an arm64 VM, much longer
on an emulated amd64 one), checks `https://hub.example.test/healthz` through Caddy with Caddy's root certificate,
shows what each published official module declares, installs them one at a time (each must end "is installed and
running", or "is built and started, and waits for its secrets" for one that declares secrets, and `hub admin status`
lists each `running`; `data/official-modules` lists each `installed`) and prints the setup link and its QR code; the
exit status is 0. Then:

- **The same command again** must exit 0, find the stack, keep `.env`, keys and data, leave every container as it was
  (compare `docker ps` before and after), offer and install no official module (each is in `data/official-modules`;
  remove one in Admin first: it must not come back), and print "The hub has its superadmin already" only once a
  passkey exists (otherwise a new setup link, and the next steps point at it only then).
- **A failed module:** serve a list with a broken entry over https inside the VM (`openssl s_server -WWW` with a
  self-signed certificate for a name in `/etc/hosts`; the system's CAs plus that certificate in `CURL_CA_BUNDLE` for
  get.sh) and pass `--modules-url`, e.g. a list whose first line is `github.com/devXpro/family-hub@no-such-ref`. The run
  must name that module with the deployer's words, install or keep the others, still print the setup link, end with
  "Not every official module was installed" and the command to try again, and exit 1, the hub up.
- **A reboot** (`systemctl reboot`): the hub must not restart (`docker inspect -f '{{.RestartCount}}' fh-hub` stays 0;
  its log may say "waiting for Mongo"), and every module runs again.
- **Ctrl-C** during the build, Caddy's wait or a module's install must end with 1 and the command that finishes the
  install; the same command then goes on (a module's install that was under way finishes in the hub meanwhile).
- **A rebuild with the firewall loaded:** Lima's resolver is systemd-resolved's stub with a private upstream
  (192.168.5.2), the case that hung. With the deployer running, `docker compose build --no-cache hub deployer` (or an
  upgrade per INSTALL.md to a newer commit) must finish; the deployer's log says "read the resolvers of Docker's
  default bridge", and `sudo iptables -S FAMILY-HUB` opens port 53 to 192.168.5.2 for `172.17.0.0/16` and not for
  the module pool. From v1.14.0 the upgrade takes the one-time step in INSTALL.md's "Upgrades".

`limactl delete --force fh-vm` when done.

What a VM cannot show: a certificate from Let's Encrypt (that needs a public DNS name and ports 80 and 443 reachable
from the internet; `--tls staging` on a real VPS with a throwaway domain is the next step), and the Cloudflare Tunnel
flow (a Cloudflare account: the expired link and its fresh one, a DNS record replaced, `cloudflare disconnect`).
Proxy mode needs a proxy on the VM, e.g. nginx with a self-signed certificate: then the installer's check fails on the
certificate (exit 1 with `--yes`) unless `CURL_CA_BUNDLE` holds it too.

## Module kit

```sh
make -C examples/hello test lint                  # the conformance suite in-process, plus an isolation test
go run ./cmd/hubctl module check examples/hello   # the full check with Docker
```

`hubctl module check` needs a running Docker; the first run pulls `golang:1.26-alpine` and
`gcr.io/distroless/static-debian12:nonroot`. It leaves no containers or networks (label `family-hub.hubctl=1`) and
keeps the image `fh-hubctl-hello:check`.

### Snippets (Python and Ruby)

In throwaway environments only:

```sh
python3 -m venv /tmp/fh-verify-venv
/tmp/fh-verify-venv/bin/pip install 'pyjwt>=2.8' 'cryptography>=42'
/tmp/fh-verify-venv/bin/python -I docs/snippets/verify.py

gem install --no-document --install-dir /tmp/fh-verify-gems jwt jwt-eddsa
GEM_HOME=/tmp/fh-verify-gems GEM_PATH=/tmp/fh-verify-gems ruby docs/snippets/verify.rb
```

Each prints `ok: verified {…}` after checking the Go-signed `docs/snippets/vector.json` and refusing a replay, another
body, target, scope, audience, an expired token and a forged signature. The vector's `requests` and `live` tokens (the
request channel names nobody; a live session's WebSocket names its viewer) and their refusals are checked too.

The request channel's queues need nothing but the standard library:

```sh
python3 -m venv /tmp/fh-requests-venv
/tmp/fh-requests-venv/bin/python -I docs/snippets/requests.py
ruby docs/snippets/requests.rb
```

Each prints `ok: the request channel behaves as the contract says` after running its queue through
`docs/snippets/requests-vector.json` (ids of the contract's form and not, a request, results): a request handed out once
and again after its resend time, a result that ends `do`, an unknown id that changes nothing, a batch of 16 at most, and
a timeout. `pkg/contract`'s `TestRequestsVector` keeps the vector equal to the Go types
(`go test ./pkg/contract -run TestRequestsVector -update-requests` writes it again).

## The web app

Everything runs against the mock API in `web/src/mocks` (MSW): every endpoint the app uses, with sessions, the CSRF
header, owner and superadmin marks, step-up, one-time invites, consent transactions and deployer jobs that move step by
step. Scenarios are picked with `?mock=<name>`: `default`, `member`, `last-owner` (Carlos, the only owner of another family), `signed-out`, `not-set-up`, `fresh`, `trouble`,
`delete-fails`, `delete-kept`, and `personal` / `personal-member` (the owner or a member, with a module whose setup is
personal: two steps and a sealed field, sealed to a real RSA-OAEP key the mock module keeps in the page; one member has
set it up, the owner not yet); then the same module switched off or hidden while people are still signed in to it, who
may only sign out: `personal-off` (a member), `personal-off-owner` (the owner, on her switched-off card) and
`personal-hidden` (hidden from the family by the superadmin, the owner signed in); then `bundle` and `bundle-member` (the owner with a saved choice that has a service that needs setting up and a new one, with her Claude connected to the bundle; a member who never saved) and `bundle-clean` and `bundle-empty` (the owner with nothing connected on its own: the first with two services ticked, the second with none), `bundle-old-hub` (a hub that has no bundle: both routes are 404), `bundle-recovery` (a member's open recovery link, with their Claude on the bundle as well as on a service); the consent transaction `txn_all` is the bundle's (its tools grouped by service, none when nothing is ticked); then `tabs` and `tabs-member` (the owner or a member, with the module "chores" that has a tab and pushes, the photo album that only banners, a hub that can send pushes and the viewer's iPhone and Apple Watch); then `resources` and `resources-alert` («Ресурсы» with the production server's modules and numbers, in Russian; the second with the browser's session at 94 % of its limit and its memory alert); then `setup-code` (the owner, with the linked phone, a personal setup whose second step only shows a pairing code and waits, linked on the third read of that step, and the notes, which have no setup fields: `has_setup: false`). The mock also holds the one-time links
of the iPhone app's release: a device link of the owner waiting to be opened (`/join#t=device-ok`, listed on the
passkeys page) and a recovery link that the owner made for Bob (`/join#t=recovery-ok`, on his row on /account), and the
routes behind them. The mock page has no app meta tags, so nothing about an app shows there. No hub and no network are
needed after `npm ci`. Node 22 or later. Once:

```sh
npm --prefix web ci
npx --prefix web playwright install chromium
```

- **Vitest** (jsdom, `src/**/*.test.ts(x)`): the mock's bundle routes (`src/mocks/bundle.test.ts`: the card before and after a save, new and needs-setup, the step-up for adding a service and none for removing, refused ids, one person's ticks apart from another's, a hub without a bundle), the tab icon map against `docs/snippets/tab-icons.json`, the shell's tab definitions and labels, the document renderer (plain text, tones, links, actions, empty states), the tab page against a fake hub (actions, refusals, the link sheet, error states), the notification switches by declared kind, the optimistic switches, tests, the limit and deleting a device; job step states and service looks, repo parsing, alerts, release looks, the
  admin pages, the 14 files of the hub's own strings (keys, plural forms, placeholders; every one complete), the language rule and the page script that applies it (`src/lib/lang.test.ts`), the app links read from the
  hub's meta tags, sealing (`src/lib/sealed.test.ts`: a value sealed with
  WebCrypto opens with the private key under the contract's label and under no other, the key checks, the length
  limit, and the Go package's TEST-ONLY vector below; `sealForm` against `docs/snippets/sealed-form-vector.json`:
  the form label opens the Go-sealed value, the setup label and the `must_not_open_as` bindings do not), module forms
  (`src/features/tabs/FormSheet.test.tsx`: every field type, the prefill, the autocomplete tokens of
  `docs/snippets/autocomplete.json` in `field-input.test.tsx`, a datetime sent as RFC 3339 with the offset, the form label,
  a refusal at a field, `key_expired` answered once, a bad key, `Update needed` for an unknown type or seal, a field
  with `scan` and `pins` drawn and sent as a plain text input;
  `lib/forms.test.ts` for the date-time conversions in two zones; document actions and form actions in
  `ModuleTab.test.tsx`; the gatekeeper option in `src/App.test.tsx`), the setup sheet against a fake hub (steps, the sealed value in
  the request, its plaintext leaving the form, `key_expired`, a bad key sending nothing, error texts, the done view,
  "start over", "sign out" and "reset setup"; setup codes: the code read-only in mono with «Copy», spelled out for a
  screen reader, its absence, not selectable, a code the hub would not pass or an inherited key read as none, "Check" as
  one more GET (never a PUT) whose done answer shows the done line with no toast, the read every 3 s of a waiting step
  while the sheet is open and the page in view, a 429 that waits for `Retry-After` (at most 60 s) and never counts as a
  failure, 5 failed reads in a row that stop the reads with "Couldn't refresh" and "Try again", a mixed step, the code
  key never sent; a field keyed `constructor`; the dial pad for `autocomplete: tel`; the footer of a step before the
  last), the card's own
  setup row (none, and never "Needs setup", for a module with `has_setup: false`; `lib/status.test.ts` `needsAttention`) and status of a personal setup, and
  (`src/features/connect/leaving.test.tsx`, the gatekeeper's /connect with the app's cards) "Sign out" of a personal
  service switched off or hidden: the owner's card of it, the bare card, nobody's "My …" row while it is off, the
  setup's keys read and every one sent empty, the card gone after, and the words of `module_off`.
- **Playwright forms** (`web/tests/forms.spec.ts`, scenario `tabs-forms`, the same project and CSP): the document's buttons
  under the title, "Add" opening a form whose due time arrives with the offset and whose sealed door code the mock
  module opens under the form label, a refusal at its field, a replaced key answered with one more POST, a row's "Edit"
  with the module's prefill and notice, a document action posted with an empty section and row, a form of an unknown
  field type (nothing sent), axe on an open form in both themes (the gatekeeper's "optional" badge is excluded in light).
- **Playwright setup codes** (`web/tests/setup-code.spec.ts`, scenario `setup-code`, the same project and CSP): the linked
  phone's phone number through the passkey step-up, the pairing code with «Copy» (read back from the clipboard) and
  "Check" (a GET, never a PUT; the done line in place, no toast), the phone field's `type=tel` and `inputmode=tel` and
  the footer of step 1, the code not selectable, the done line once the mock app is linked by the sheet's own reads,
  reads that fail (the mock hook `fh.mock.setup-down` in localStorage) stopping after 5 with "Try again", a toast on a
  phone over the tab bar and clear of the large title, "Sign out" with
  the phone's key only; the notes' card with no Setup row and "Working"; axe on the code step in both themes. With
  `FH_SHOTS_DIR=<dir>` it saves dark pictures of the code step and of the notes' card on a phone and a desktop.
- **Playwright access** (`web/tests/access.spec.ts`, the same project and CSP): the owner of the default scenario opens "Who can use it"
  on the school diary (open to the family) and the photo album (kept to Alice and Bob: "You, Bob"), picks "Selected people", sees the
  owner locked, ticks Bob, saves through the passkey step-up and reads "You, Bob" (the mock holds it), then back to "Whole family"; a
  cancelled step-up sends nothing and keeps the sheet; a member has no row; axe on the sheet in both themes; Arabic mirrors the row and the
  sheet. The vitest side (`src/features/connect/AccessSheet.test.tsx`) holds the row's values, the body of each mode, the step-up
  words, the error toasts, a module without `access` and no physical left/right utilities in the two files.
- **Playwright bundle** (`web/tests/bundle.spec.ts`, scenarios `bundle*`, the same project and CSP): the card "All in one" at the end of Services under its heading (none from fewer than two services or on a hub without the bundle), a switch that waits for the hub (removing saves at once, adding asks for Face ID first, cancel changes nothing), nothing ticked (the assistant buttons off and the reason), the one callout about services also connected on their own, the ChatGPT sheet that asks for the name, the bundle's connection named "Family Hub" in the notice a recovered person sees (`connect.resourceName`), and the consent of the bundle (the hub's own sentence under the title, services collapsed with counts, the write warning, Allow after Face ID; empty: no Allow, a link to Services, cancel denies). Vitest (the card through `connect.useExtra`, the consent's `consent.Description` in two languages): `web/src/features/connect/bundle.test.tsx`.
- **Playwright resources** (`web/tests/resources.spec.ts`, scenarios `resources` and `resources-alert`, the same project and CSP): on a phone the sub-tab bar right above the tab bar and `?tab=` kept across a reload, «Free up space» through the sheet, the passkey step-up, the job and what it freed (the hub log's `resources.clean` with the bytes only), the red dot with the count on «Resources», axe on the four sections in dark; on a desktop the segmented control. With `FH_SHOTS_DIR=<dir>` it saves dark phone pictures in Russian. Vitest: `src/lib/resources.test.ts` (the display rule, levels, the bars' parts) and `src/features/admin/ResourcesPage.test.tsx` (the sections, the clean flow with step-up, the admin row, resource alerts, the module page block).
- **Playwright confirmations** (`web/tests/confirms.spec.ts`, scenario `confirms`, the same project and CSP): the dot on "Family"
  and the row with the number of open questions (and neither on a hub without them), each question's service, title,
  lines, code, expiry and receiver, Bob's question never shown to Alice, a phone-only question with no Approve and its
  sentence, Deny with the session only, Approve through the passkey step-up (and a cancelled one leaving the question
  open), the empty list and the dot going, the key fingerprints on the devices page, axe on all three pages in both
  themes. `web/tests/forms.spec.ts` also opens a form with a field sealed to the iPhone: the sentence, no input, no POST.
- **Playwright tabs** (`web/tests/tabs.spec.ts`, the same project and CSP): a module's tab first in the sidebar and where `/` lands, in the language of the person (its label and its document), every string as plain text, an action that runs at once, one that reads the tab again, one that asks first, a refused one, the link sheet (the host first, a new tab without an opener), a module without a tab, one switched off and one that does not answer; "Notifications and calls" (the row only when the hub can send, the switches of the declared kinds, a device's ring, tests and the limit of five, deleting a device); axe on the tab, the settings and "Family" in both themes. With `FH_SHOTS_DIR=<dir>` it also saves pictures of both pages on a phone and a desktop.
- **Playwright smoke** (`web/tests/smoke.spec.ts`, Chromium with Chrome's virtual authenticator, so every passkey
  ceremony is real WebAuthn; the production CSP from `internal/web/csp.txt`, and any violation fails): setup, connect (on an iPhone "Connect in ChatGPT" opens the sheet of steps with the address and navigates nowhere),
  consent with and without a session, expired and disabled requests, invites, a module's setup form, a personal setup
  in steps (start over, a sealed password checked in the request, a replaced key, sign out, a member's own setup),
  signing out of one switched off or hidden (a login refused with `module_off`, the card gone for good, the member's
  bare card through the gatekeeper UI's `Resource.listed`),
  resetting a family's setup, "delete everything", "Delete my account" (a member types their name and confirms with the
  passkey and is gone while the family stays; the last owner is told why not and pointed to "Delete everything"), where you are signed in (this browser, the app's session signed out
  after a step-up, "Sign out other devices"), device links (step-up, QR code, withdrawing, the limit of five),
  recovery links (a live link on the row, a new one after a step-up, withdrawing, the person's join page and the notice
  shown once, listing the person's connections with "Disconnect all"; the read-only banner of a pending link), app connect (`/connect-app#c=…&s=…` with a fixed PKCE pair: the consent, the passkey, the navigation to
  `<scheme>://connect?code=…&state=…` read from the browser, the exchange with the right verifier `200` and a wrong one
  `404`, "Cancel", and a hub without an app), a passkey
  that only claims the app (the generic key icon), the join pages for device and recovery links, the app links from the
  hub's meta tags (the test adds the tags to the page it is served, in a fresh browser context when the page was loaded
  before: the mock API's service worker takes over later loads; an iPhone user agent sees "Open in the app" and
  the App Store link only on a join page's done screen, and "Connect the app" on the passkeys page, a desktop
  a QR code there; the first join screen, the device-link sheet and recovery links show nothing), admin stop and visibility, the allowlist, a member kept out of the
  admin, the language switch, the 14 languages on offer, a Polish browser opening in Polish, and Arabic (`dir="rtl"`, the
  sidebar on the right), module icons (a module's own `icon.png` loaded on /connect and the admin pages, the
  hub's tile for a module without one, in dark and light), and axe (WCAG 2.1 AA) on the main screens in dark and
  light. It serves the mock build on port 4175, one run at a time. With `FH_SHOTS_DIR=<dir>` the icon test also saves
  full-page pictures of /connect (`e2e-connect-dark.png`, `e2e-connect-light.png`) there for a look by eye.
- By hand: `npm --prefix web run dev:mock`, then e.g. `http://localhost:5173/consent?txn=txn_school&mock=default`. The
  passkey prompt is faked unless `localStorage['fh.mock.webauthn'] = 'real'`. Set `localStorage['fh.lang']`
  to `ar` for right to left.

### The public web demo

`npm --prefix web run build:demo` (`vite build --mode demo`) builds the mock app as a static site for `/demo/` into
`web/.demo-dist` (gitignored): base path `/demo/`, the MSW service worker served from and scoped to `/demo/`, the
scenario `demo` (Alice signed in as the owner; a module tab with row pages and forms, a personal setup, open
confirmations, every admin page; neutral names), the passkey prompt and step-up faked, `noindex`, no manifest, no
request to another origin, and a banner on every page ("Demo: nothing here is real, and nothing is saved") in all 14
languages (`web/src/i18n/demo/<code>.json`, kept out of the hub's own strings). `npm --prefix web run preview:demo`
serves it at `http://localhost:4173/demo/`. The default build (`vite build`) and the mock build are unchanged: the demo's
code, strings and data are behind `import.meta.env.VITE_FH_DEMO`, which only the demo mode sets, so they are not in the
hub's bundle (check: `grep -rl 'demo.banner\|Our family' internal/web/dist` finds nothing). Host it with a fallback to
`/demo/index.html` for unknown paths below `/demo/`, so a reload on a deep link works.

`internal/web` (Go, offline) answers the app's client routes with `index.html`, serves hashed assets as immutable and
sets the CSP, `nosniff`, `Referrer-Policy`, `X-Frame-Options` and HSTS; its tests pass with and without a built app.

### Sealed fields: the WebCrypto vector

`pkg/contract/sealed/testdata` holds a TEST-ONLY RSA 3072 key pair (`test-key.json`), a Node script that seals a value
with WebCrypto exactly as the web app does (`importKey('spki', …, {name: 'RSA-OAEP', hash: 'SHA-256'})`, `encrypt`
with the label) and its output (`webcrypto-vector.json`). `go test ./pkg/contract/sealed/` opens that output with
`sealed.Open`, so Go and the browser agree byte for byte. To tie the app's own code to it, the web app's Vitest
(`web/src/lib/sealed.test.ts`) seals with the app's `seal()` to the same test key and the vector's binding, opens it
with the key's PKCS #8 half and the expected label, checks that another field or person does not open it, and opens
the committed vector the same way. The vector is committed; Node (20 or later) is only needed to make it again:

```sh
node pkg/contract/sealed/testdata/webcrypto-seal.mjs            # seal again with the committed test key
node pkg/contract/sealed/testdata/webcrypto-seal.mjs --new-key  # a new test key first
```

A new test key also needs the Swift vector and HubKit's known answers made again (below).

### Sealed fields: the Swift vector

The iPhone app seals with code of its own: Apple's frameworks have no RSA-OAEP that takes a label, so HubKit
(`ios/HubKit/Sources/HubKit/Sealed`) writes out the EME-OAEP encoding itself and takes only raw RSA from
Security.framework. `swift-vector.json`, next to the WebCrypto vector, is a value sealed by HubKit's `Sealed.seal` to
the same test key, and `TestSwiftVector` opens it with `sealed.Open`, so Go and the app agree byte for byte. HubKit's
own tests (`swift test --package-path ios/HubKit`, see [ios/README.md](../ios/README.md)) open the WebCrypto vector and
the Swift one with the test key's private half, and compare their OAEP encoding and ciphertexts with known answers that
Go's `rsa.EncryptOAEP` gave for fixed seeds (`ios/HubKit/Tests/HubKitTests/Sealed/Fixtures`; `OAEPTests.swift` there
says how they were made). The vector is committed; a Mac with Xcode is only needed to make it again:

```sh
FH_WRITE_SWIFT_VECTOR=1 swift test --package-path ios/HubKit --filter writeTheSwiftVector
```

## Checks only a real iPhone can do

No suite covers these; do them by hand before a release that touches forms sealed to the device:

- After "Add a login" (a form with `seal: device` fields that use the `username` and `password` autofill hints), iOS
  must not offer "Save Password?" for the third-party login under the hub's domain. If it does, the fields' content
  types need another hint (`CONTRACT.md`, "Autofill hints").

## Fixtures

Test data is neutral: people are Alice, Bob and Carol (plus a few more first names in the web mocks), domains are `example.com` and `hub.example.com`, addresses come
from the documentation ranges (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`), modules are `hello`, `notes`,
`photos` and `school`. Keep it that way in new tests.
