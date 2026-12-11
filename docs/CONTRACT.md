# Module contract v1

This is the contract between the Family Hub and its modules: what a module repo holds, what it gets at runtime,
what it must serve and how it checks who is calling. The hub's own security design is in [SECURITY.md](SECURITY.md);
this file is for module authors. The Go types are in [`pkg/contract`](../pkg/contract/contract.go).

A module is an MCP server in a container. People connect it to ChatGPT or Claude as its own connector, at
`https://<hub>/mcp/<id>`. The hub does the login, the OAuth and the consent screen. Every request it forwards to
the module carries a short-lived signed identity: who is calling, for which family (account), and for which
request exactly. The module trusts nothing else.

```
assistant ──OAuth token──▶ hub /mcp/<id> ──X-Hub-Identity──▶ module <http.mcp>
hub (setup form, status, delete everything) ──X-Hub-Identity──▶ module /hub/v1/*
native app ──OAuth token──▶ hub /api/<id>/… ──X-Hub-Identity (scp app)──▶ module <http.api>/…   (optional)
anyone ──▶ hub /api/<id>/public/… ──X-Hub-Public──▶ module <http.api>/public/…                   (optional)
hub ──X-Hub-Identity (scp outbox)──▶ module /hub/v1/outbox: pushes and calls the module asks for       (optional)
person in the hub's apps ──session──▶ hub ──X-Hub-Identity (scp tab)──▶ module /hub/v1/tab         (optional)
person in the hub's apps ──session──▶ hub ──X-Hub-Identity (scp form)──▶ module /hub/v1/forms/{form} (optional)
```

A module never calls the hub. What it wants from the hub, it leaves where the hub picks it up: notifications in its
[outbox](#notifications), a [tab](#tabs) as a document the hub asks for, [forms](#forms) the hub draws.

Contents: [repo layout](#repo-layout) · [manifest](#manifest-hub-moduleyaml) · [icon](#icon-iconpng) ·
[releases](#releases) ·
[Dockerfile](#dockerfile) · [runtime](#runtime) · [endpoints](#endpoints) · [identity](#identity) ·
[app API](#app-api-httpapi) · [notifications](#notifications) · [tabs](#tabs) · [forms](#forms) · [tools](#tools) ·
[isolation](#isolation-and-data) ·
[checking a module](#checking-a-module) · [problem codes](#problem-codes).

## Repo layout

At the repository's root:

- `Dockerfile`
- `hub-module.yaml`, the manifest
- `icon.png`, optional: the module's [icon](#icon-iconpng)

One repository is one module. The deployer builds the root as the Docker build context, at an exact commit, without
build secrets, submodules or LFS. Everything the build needs must be in the repository or fetched publicly during the
build. [`examples/hello`](../examples/hello) is a complete module in Go (it sits in a directory of the hub's own
repository; `hubctl module check` takes any directory, the deployer only a repository's root).

A plan or a deploy that names a directory (`path` in the deployer API) is refused with `400 invalid` ("path must be
empty"). **Modules that an earlier hub deployed from a directory** keep it for the versions the deployer recorded: they
run, restart, are rebuilt from their recorded commit and directory on a fresh server, and roll back to their recorded
previous version. Their next deploy comes from the root of the same repository (the id is bound to the
repository, not to a directory), so move `hub-module.yaml`, the `Dockerfile` and the build context to the root
first.

## Manifest (`hub-module.yaml`)

```yaml
# yaml-language-server: $schema=<path to a family-hub checkout>/pkg/contract/schema.json
contract: 1
id: hello                      # the URL is https://<hub>/mcp/hello
name: Hello notes
description: A sample module that keeps short notes per family, in memory.
version: "1.0.0"
http:
  port: 8080                   # the main process listens here
  health: /healthz             # GET, no identity
  mcp: /mcp                    # MCP Streamable HTTP
  api: /api                    # optional: the app API for native apps, at https://<hub>/api/hello/...
tools:                         # exactly the tools of tools/list, as the consent screen shows them
  - name: note_add
    title: Add a note
    description: Saves a short note for your family.
    access: write
  - name: note_list
    title: List notes
    access: read
processes:                     # optional extra processes from the same image, without a port
  worker:
    command: ["/hello", "worker"]
storage:
  volume: true                 # a writable /data
  database: mongo              # "", mongo or postgres: the deployer runs it for you
egress: [portal.example.org, "*.example.org"]
setup:                         # the per-family form the hub renders, e.g. a portal login
  - key: login
    label: {en: Login, ru: Логин}
    type: text
    required: true
    autocomplete: username     # optional: an autofill hint, see Forms
  - key: password
    label: {en: Password, ru: Пароль}
    type: secret
    autocomplete: current-password
secrets: [CAPTCHA_KEY]         # module-wide secrets the superadmin sets at deploy
limits: {memory: 512m, cpus: 1, pids: 256}
person_delete: true            # optional: serves DELETE /hub/v1/person/{person}
notify: [alert, call]          # optional: pushes and calls to people's phones, see Notifications
tab:                           # optional: a tab of its own in the hub's apps, see Tabs
  title: {en: Notes, ru: Заметки}
  icon: list
forms:                         # optional: forms an action of the tab opens, see Forms
  new_note:
    title: {en: New note}
    submit: {en: Add}
    fields:
      - {key: text, label: {en: Text}, type: text, required: true}
```

The setup of a module whose login is each person's own and needs a one-time code (all optional, see
[personal setup](#personal-setup), [setup steps](#setup-steps) and [sealed fields](#sealed-fields)):

```yaml
person_delete: true            # required with setup_scope: person
setup_scope: person            # each person of the family sets up their own
setup_steps:
  - id: login
    note: {en: Sign in with your account of the service.}
  - id: code
    note: {en: Enter the code the service just sent you.}
setup:
  - {key: login, label: {en: Login}, type: text, required: true, step: login}
  - {key: password, label: {en: Password}, type: sealed, required: true, step: login}
  - {key: code, label: {en: Code}, type: text, required: true, step: code}
setup_errors:
  invalid_credentials: {en: The login or the password is wrong.}
  invalid_code: {en: The code is wrong or too old.}
  key_expired: {en: The form expired. Send it again.}
```

[`pkg/contract/schema.json`](../pkg/contract/schema.json) is a JSON Schema for editors. The authority is
`contract.Parse` and `contract.Validate`, which the deployer and `hubctl` run.

| Field | Rule |
|---|---|
| `contract` | `1`. |
| `id` | `^[a-z][a-z0-9-]{1,30}$`. It names the URL, the containers and the networks, and is the `aud` of the identity. It must not end in `-db`: that suffix names the database network of the module with the shorter id. |
| `name` | 1–40 characters. |
| `description` | Up to 200 characters. |
| `version` | Free text, shown to the superadmin. A [release](#releases) needs `MAJOR.MINOR.PATCH`, equal to its tag without the `v`. |
| `http.port` | 1024–65535. The image must `EXPOSE` it. |
| `http.health`, `http.mcp` | Absolute paths without query, fragment, `.`/`..` or empty segments; not `/hub` or under `/hub/`; not equal. |
| `http.api` | Optional ([app API](#app-api-httpapi)). The same path rules, plus: not `/`, no trailing slash; not `http.mcp`, above or below it; not `http.health` or above it. A module with `http.api` must not have the id `account`, `admin`, `auth`, `me`, `notify` or `oauth`: the hub's own `/api/<name>` routes come first. |
| `tools` | 1–200 entries. `name` is `^[a-z][a-z0-9_]{0,63}$` and unique; `access` is `read` or `write`; `title` and `description` are for the consent screen. |
| `processes` | Names `^[a-z][a-z0-9-]{0,20}$`; `command` is a non-empty argv. |
| `storage.volume` | `true` gives a writable `/data`. |
| `storage.database` | Empty, `mongo` (`mongo:8.0`) or `postgres` (`postgres:17-alpine`). |
| `egress` | Host names the module talks to, optionally `*.`-prefixed; no IP addresses, no URLs. It documents intent and is **not enforced**: a module can reach the whole public internet (see Runtime). |
| `setup` | Keys `^[a-z][a-z0-9_]{0,31}$`, unique; `type` is `text`, `secret` or `sealed` ([sealed fields](#sealed-fields)), never `datetime` (form fields only, see [field types](#field-types)); `label` needs an `en` entry (`ru` is shown when present); `step` names one of `setup_steps` when they are declared and is absent otherwise; `autocomplete` is optional, one [autofill hint](#autofill-hints) (`current-password` and `new-password` only on `secret` or `sealed`). |
| `setup_scope` | Optional: `account` (the default, also when absent) or `person` ([personal setup](#personal-setup)); `person` needs `person_delete: true`. |
| `setup_steps` | Optional: the steps of a [stepped setup form](#setup-steps), in order. `id` is `^[a-z][a-z0-9_]{0,31}$` and unique; `note` is an optional static text per language shown above the step's fields (an `en` entry, at most 300 characters each). |
| `setup_errors` | Optional: the texts the hub shows for the module's setup error codes: `code` (`^[a-z][a-z0-9_]{0,63}$`) → language → text (an `en` entry, at most 300 characters each). A code without a text gets the hub's generic one. |
| `secrets` | `^[A-Z][A-Z0-9_]{0,63}$`, unique; `HUB_KEK` and `HUB_DB_URL` are reserved. |
| `limits` | `memory` like `512m`/`1g`/bytes, above 0 and at most `2g` (default `512m`); `cpus` 0–2 (0 = default 1); `pids` 0–1024 (0 = default 256). |
| `legacy_rest` | **Obsolete.** Accepted (`true` or `false`) so that manifests of earlier versions still parse; the hub ignores it, serves nothing for it and logs a warning once per module. Leave it out. |
| `person_delete` | `true` declares [`DELETE /hub/v1/person/{person}`](#person-delete): the hub calls it when a person leaves the family, and conformance checks it. Optional; without it a module keeps a removed person's data until the whole account is deleted. |
| `notify` | Optional: a non-empty list of unique kinds, `alert` and/or `call` ([notifications](#notifications)). The people get a switch per declared kind, and only for these. |
| `tab` | Optional ([tabs](#tabs)): `title`, language code → label of 1–20 characters, with an `en` entry; `icon`, one of the names of `contract.TabIcons`. |
| `forms` | Optional ([forms](#forms)), needs `tab`: 1–20 forms, id (`^[a-z][a-z0-9_]{0,31}$`) → form. `title` 1–40 characters per language, with an `en` entry; optional `description` (at most 300) and `submit` (1–24), each with an `en` entry when present; `fields`, 1–20 fields of the `setup` kind (the same keys, types, labels and `autocomplete`; labels at most 60 characters; no `step`), and of type `datetime` too, which takes no `autocomplete` ([field types](#field-types)). Language keys are codes like `en`, `ru`, `pt-BR`. |

Unknown fields, duplicate keys, wrong types and more than one YAML document are errors.

## Icon (`icon.png`)

A module may ship its own icon: an `icon.png` next to `hub-module.yaml` (the repository's root; a module an earlier
hub deployed from a directory keeps it in that directory, next to its manifest). The hub shows it as the module's
tile on every page: the services of `/connect`, the consent screen and the superadmin's pages. Without one the tile is
the hub's own, a white glyph on a colour picked from the module's id. The manifest does not mention the file.

| Rule | |
|---|---|
| Format | PNG (`contract.IconFile`) that Go's `image/png` decodes in full; RGB or RGBA, any bit depth it reads |
| Size | square, 64 to 512 px per side (`contract.MinIconSide`, `contract.MaxIconSide`) |
| File | at most 128 KiB (`contract.MaxIconBytes`), a regular file (no symlink) |

Recommended: 256 × 256, opaque, full-bleed, with the artwork reaching the edges. The hub rounds the corners itself
(30, 44 and 64 px tiles with the radii of the design) and draws a hairline edge, so do not round or frame the picture;
transparency is allowed but shows the card behind it. `contract.ValidateIcon` is the check.

What happens to it:

- The deployer reads the file at the commit it deploys, with the manifest. A valid icon travels with that version: a
  rollback shows the previous version's icon, and a version without the file shows the hub's tile.
- An invalid icon (not a PNG, not square, out of size, too large, a symlink) is a **warning**, `icon.invalid`, in the
  plan and in the deploy's log: the module is deployed without it and shows the hub's tile. A bad icon never stops a
  deploy. `hubctl module check` fails on it, so that a module's CI catches it.
- A new icon is no consent matter: the people's connections stay (only a version that gains a write tool revokes
  them, see [tools](#tools)).
- The hub serves the icon to the signed-in people whose family sees the module, and to the superadmin, at
  `/api/account/icons/<id>` (SECURITY.md §4), and checks the bytes again before it does.
- A module deployed before the hub knew icons gets its icon with its next deploy.

## Releases

A release of a module is an **annotated tag `vMAJOR.MINOR.PATCH` on the branch it is deployed from** (`main`),
equal to `version` in `hub-module.yaml` at that commit: tag `v1.1.0` on a commit whose manifest says
`version: "1.1.0"`. Release a version like this:

```sh
# hub-module.yaml says version: "1.1.0", committed and pushed to main
git tag -a v1.1.0 -m "v1.1.0: what changed"
git push origin v1.1.0
```

What the hub does with it:

- **It offers the latest release.** The module's page says "Update: v1.0.0 → v1.1.0" with a "What's new" link to
  `https://github.com/<owner>/<repo>/releases/tag/<tag>` (publish a GitHub release for the tag to put notes there),
  or "The latest version, v1.1.0, is installed" when there is nothing newer. The latest release is the
  highest version among the repo's tags of exactly the form `vX.Y.Z` (no prerelease or build suffix, no leading zeros:
  `v1.2`, `v1.2.3-rc1`, `1.2.3` are ignored) whose commit a branch of the [allowlist](INSTALL.md#which-repos-the-deployer-may-build)
  reaches. An update needs another commit and, when the installed `version` is `MAJOR.MINOR.PATCH`, a higher one; a
  lower release is never offered. Lightweight tags count too, but annotated ones carry the release's message.
- **An update deploys the tag.** The plan of a tag refuses a manifest of another version (`release.version`: "tag
  v1.1.0 does not match the manifest version 1.0.0"), the deploy checks the tag again at its commit, and the hub
  records which tag runs. The commit that runs is never deployed again: a plan of it offers no deploy, and the
  deployer answers 409.
- **Without release tags** the hub compares the head of the repo's first allowed branch with the commit that runs and
  names commits: "Update: 0655544 → 5a664dc".
- A tag is a name for a commit: it needs no allowlist entry of its own, and a tag whose commit no allowed branch
  reaches is never deployed (and never offered). Protect the `v*` tags with a ruleset so that only you can create,
  move or delete them ([SECURITY.md](SECURITY.md)).

The hub reads the tags about once a minute per module, through the deployer's GitHub token; the "Check again" button reads
them at once.

## Dockerfile

- The final stage sets `USER` to a numeric, non-zero uid (`USER 65532` or `USER 65532:65532`). The deployer checks
  the built image again.
- A `# syntax=` directive may only be `# syntax=docker/dockerfile:1`; the deployer pins it to a digest.
- The final stage `EXPOSE`s `http.port`.
- No `RUN --mount=type=secret`, `--mount=type=ssh`, `--network=host` or `--security=insecure`: the build gets no
  secrets, SSH agent or entitlements.
- No `ADD` of a remote source (`http://`, `https://`, `git://`, `ssh://`, `git@host:path`, a `*.git` URL) and no
  `ADD --keep-git-dir`: `COPY` files from the repo, or download in a `RUN` step. An `ADD` source (every word but the
  destination, in shell or JSON form, across continuation lines) that holds a `$`, a quote (`"` or `'`) or a backslash
  is refused too, because a variable (`ARG U=...` then `ADD $U`), quotes or an escape hide the real source from a
  static check: write the source as a plain path and `COPY` it from the repo. The destination is not restricted.
- Base images (`FROM`) should be pinned by digest (`image:tag@sha256:...`) so a rebuild gets the same bytes. A base
  image that carries `ONBUILD` triggers is refused by the deployer (it reads the image config before the build).
- The image is at most 4 GB.

Distroless or scratch images with a static binary are the easy way to pass. `examples/hello` uses
`gcr.io/distroless/static-debian12:nonroot`.

## Runtime

The deployer runs the module with a fixed profile:

- a read-only root file system and a writable `/tmp` (tmpfs, 256 MB, `noexec`);
- `/data` when `storage.volume` is set, kept across deploys;
- all capabilities dropped, `no-new-privileges`, Docker's default seccomp and AppArmor;
- the `limits` of the manifest; no published ports, host namespaces, devices or Docker socket;
- `restart: no`: the deployer supervises the module; SIGTERM gives it 30 s to stop;
- egress to the public internet only: private ranges, the host and the other modules are blocked. Within the public
  internet nothing is filtered: the manifest's `egress` list is not enforced.

Environment (names of files and directories, never secrets):

| Variable | Value |
|---|---|
| `HUB_MODULE_ID` | the manifest `id` |
| `HUB_ISSUER` | the hub's public URL, e.g. `https://hub.example.com` |
| `HUB_JWKS_FILE` | `/run/hub/identity.jwks`: the hub's public keys |
| `HUB_SECRETS_DIR` | `/run/secrets`: one file per manifest secret, read-only |
| `HUB_KEK_FILE` | `/run/secrets/HUB_KEK`: 32 random bytes in base64, the key-encryption key |
| `HUB_DATA_DIR` | `/data`, when `storage.volume` is set |
| `HUB_DB_URL_FILE` | `/run/secrets/HUB_DB_URL`, when `storage.database` is set: a connection URL with credentials |

Extra `processes` run from the same image with the same profile, environment and mounts, without a port.

## Endpoints

| Endpoint | Scope | Answer |
|---|---|---|
| `GET <http.health>` | none | 200 once ready. No identity, no data in the answer. |
| `<http.mcp>` | `mcp` | MCP Streamable HTTP, revision 2025-06-18 or later, answering JSON or SSE. |
| `GET /hub/v1/status` | `status` | `contract.Status`: `{"configured":bool,"healthy":bool,"detail":"…"}`. |
| `GET /hub/v1/setup` | `setup` | `contract.SetupState`: `{"fields":{"<key>":set?},"configured":bool,"error":"…","step":"…","key":{…}}` (`step` and `key` only with [steps](#setup-steps) and [sealed fields](#sealed-fields)). |
| `PUT /hub/v1/setup` | `setup` | Body `contract.SetupRequest` `{"values":{"<key>":"<value>"}}` → `SetupState`. |
| `DELETE /hub/v1/account` | `delete` | 204 once everything of the account is gone. |
| `DELETE /hub/v1/person/{person}` | `delete` | Only with `person_delete`: 204 once everything of that person in the account is gone, see [person delete](#person-delete). |
| `<http.api>/*` | `app` | Only with `http.api`: native apps, see [app API](#app-api-httpapi). |
| `<http.api>/public/*` | `X-Hub-Public` | Only with `http.api`, if the module has a public sub-path. |
| `GET /hub/v1/outbox?wait=<s>` | `outbox` | Only with `notify`: `contract.Outbox`, the items not yet acknowledged, see [notifications](#notifications). |
| `POST /hub/v1/outbox/ack` | `outbox` | Only with `notify`: body `contract.OutboxAck` → 204. |
| `POST /hub/v1/notify/result` | `notify` | Only with `notify`: body `contract.NotifyResult` → 2xx. |
| `GET /hub/v1/tab` | `tab` | Only with `tab`: `contract.TabDocument` for the person, see [tabs](#tabs). |
| `POST /hub/v1/tab/action` | `tab` | Only with `tab`: body `contract.TabActionRequest` → `contract.TabActionResult`. |
| `GET /hub/v1/forms/{form}` | `form` | Only with `forms`, for each declared form: `contract.FormState`, what the form needs now, see [forms](#forms). |
| `POST /hub/v1/forms/{form}` | `form` | Only with `forms`: body `contract.FormRequest` → `contract.TabActionResult`, or a refusal `contract.FormRefusal`. |

Rules:

- **Timing.** The first byte of an MCP answer comes within 90 s; longer work streams over SSE. Status and setup
  answer quickly. Delete finishes within 120 s. The hub checks the caller of every open answer (an event stream, a
  download, chunked lines) again every minute and ends it, cancelling your request, once the caller's access has ended
  (revoked, removed, switched off); stop the work of a cancelled request.
- **Status** is per account: `configured` means the setup is complete, `healthy` that the module can serve this
  account now (e.g. the portal login works). `detail` is short and holds no personal data.
  The hub may call status in the background, about once a minute per account (the admin alerts, for the modules the
  superadmin watches; `clt` `hub`, `sub` an active owner of the account with `name` and `role` empty). Status must
  stay cheap: answer from what the module already knows, never by reaching the module's external service (the
  portal) for it.
- **Setup.** `fields` lists every manifest setup key with `true` when it has a value. Values are never echoed back
  and never logged. A PUT carries the keys to change: a value replaces, `""` clears, an absent key stays. A PUT with
  no values changes nothing and answers the current state. Unknown keys are a 400. A module may check the values
  (e.g. log in once) and report a failure in `error`, e.g. `invalid_credentials`. `error` is a short code
  (`^[a-z][a-z0-9_]{0,63}$`); the hub passes anything else as `error`, and the text a person reads comes from the
  manifest's `setup_errors`, never from your answer.
- <a id="personal-setup"></a>**Personal setup** (`setup_scope: person`, `contract.SetupScopePerson`). Every active
  person of the account has a setup of their own, e.g. a login to a service that is theirs alone. The hub lets any
  person of the account (owner or member) `GET` and `PUT` the setup while the module is switched on for the family
  (the owner too may not log in to one that is off: 403 `module_off`), and the identity of those
  calls carries `sub` = that person: key your setup state by (`acc`, `sub`). Nobody reaches another person's setup through the hub: it has
  no parameter that names a person. Status is per person too (`sub` is the viewer). The hub keeps one `configured`
  flag per account and does not write it from a person-scoped setup or status call, and the admin alerts do not
  watch a person-scoped module. `person_delete` is required: a person who leaves is wiped. With `account` (the
  default) nothing changes: one setup per account, written by its owner.
- <a id="setup-steps"></a>**Setup steps** (`setup_steps`, `contract.SetupStep`). A setup that needs more than one
  round, e.g. a login followed by a one-time code, declares its steps; every setup field names its `step`. Your
  `SetupState.step` names the step to show now (none: the first); the hub refuses (502 `upstream`, as for any bad
  answer) a step the manifest does not declare. The web app shows only that step's fields and its `note`. A PUT
  carries only the current step's keys; enforce that yourself (the hub does not), and answer with the next step,
  or with the same step and an `error` code. Every text the browser shows comes from the manifest.
- <a id="sealed-fields"></a>**Sealed fields** (`type: sealed`, `contract.FieldSealed`, package
  [`sealed`](../pkg/contract/sealed/sealed.go)). The value is encrypted in the person's browser to a public key you
  publish, so the hub, the tunnel, the hub's logs and its database only ever see ciphertext:
  - keep a `sealed.KeyPair` (`sealed.NewKeyPair`: RSA 3072, e = 65537) in memory only, and replace it regularly;
  - while the current step has a sealed field, put `KeyPair.Public()` in `SetupState.key`
    (`{"kid","alg":"RSA-OAEP-256","spki"}`, the SPKI as standard base64). The hub refuses (502) a key no browser may
    seal to (`sealed.CheckKey`) and drops a `key` or `step` of a manifest without sealed fields or steps;
  - the browser encrypts the UTF-8 value with RSA-OAEP (SHA-256) and the label
    `fh-sealed/v1|<module>|<account>|<person>|<field>|<kid>` and sends `sealed.v1.<kid>.<ciphertext>` (base64url
    without padding). The hub refuses with 400 `invalid` any value of a sealed field that is neither `""` nor of that
    form (`sealed.Valid`) before anything reaches you, so a plaintext never passes;
  - open it with `sealed.Open(key, value, module, acc, sub, field)`: a value replayed for another module, account,
    person, field or key does not open. A value sealed to a key you no longer hold gives `sealed.ErrUnknownKey`:
    answer `error` `key_expired` with a fresh key, and the web app asks the person to send the form again;
  - overwrite the plaintext as soon as it is used, and never log, store or echo it, like any setup value.
  A sealed field of a [form](#forms) uses the same key, the same sealed form and the same checks under a label of its
  own (`sealed.FormLabel`), so a value sealed for a setup field never opens as a form field, nor the reverse.
  The hub never stores, logs, audits (field names only) or echoes a sealed value. See SECURITY.md §4 for what sealing
  protects against and what it does not.
- <a id="disconnect"></a>**Disconnect.** A PUT with every setup key `""` clears the whole setup; for a person-scoped
  module it means "forget me": erase what you keep of that person in the account, as for person delete.
  **Disconnect is always possible** for a person-scoped module: the hub remembers, per (account, module, person) and
  by ids only, whether your last setup answer for that person said `configured`, and while the module is switched off
  for the family, or hidden from it, it still relays that person's setup reads and disconnect to you (any other write
  is refused with 403 `module_off` before you are called). So expect a setup read and a disconnect for an account
  that has you off or does not see you, and answer them as usual: `configured: false` is what lets the hub forget
  the person. A hidden module stays 404 for anyone the hub does not remember as connected.
- **Delete** is idempotent: a second call for the same account answers 204 too. Crypto-shredding (dropping the
  account's data key) counts as deleting.
- <a id="person-delete"></a>**Person delete** (`person_delete: true`; `contract.PathPerson`, `contract.PersonPath`).
  The hub sends `DELETE /hub/v1/person/{person}` when a person of an account is removed from it, disabled, or
  reaches the end of their access term (`access_until`); their OAuth grants are gone or refused by then. The
  identity has `clt` `hub`, `scp` `delete`, `acc` the account and `sub` the person being erased (the same id as
  `{person}`), with `name` and `role` empty. The module:
  - erases everything it keeps of person `{person}` in account `acc`, and nothing of anyone else: their data,
    devices and push tokens, and any work in flight, such as a running job;
  - answers 204 when that is done, also for a person it never knew and for a second call (the hub retries until it
    gets a 2xx: after a timeout, a 5xx or while the module is stopped);
  - answers 400 when `{person}` is not `sub`;
  - finishes within 120 s, like delete.
  The person's id is not reused. A person whose access is given back later (a new term) starts with no data in the
  module. The hub calls only modules that declare `person_delete`, for every module the account has a switch for
  (on or off).
- **Requests from the hub** carry only `Content-Type`, `Accept`, `Mcp-Session-Id`, `Mcp-Protocol-Version`,
  `Last-Event-ID`, `Mcp-Method`, `Mcp-Name`, `Mcp-Param-*` (the app API passes `Content-Type` and `Accept` only; the
  tab's and the forms' calls add `Accept-Language`), `X-Hub-Identity` (or, on the public sub-path of the app API, `X-Hub-Public`)
  and `X-Request-Id`; never cookies or `Authorization`. Bodies are at most 1 MiB (`contract.MaxBodyBytes`). The hub passes back only `Content-Type` and
  `Mcp-Session-Id`.
  - `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` are MCP's routing headers. The caller sets them and the hub passes
    them as they came; the identity's `bh` covers the body, not them. Never authorize on them: act on the body (an
    SDK that refuses headers which disagree with the body is fine).
  - `Mcp-Session-Id` reaches the assistant wrapped and bound to its grant; your module always sees its own id.
    The id must be 1 to 512 bytes of visible ASCII (0x21–0x7E, as MCP requires); the hub drops any other.
  - The header of your answer is at most 64 KiB; above that the caller gets 502.
  - Your `Cache-Control` never passes. The hub sends `no-store` on every answer, so a cache in front of it can never
    serve one family's answer to another.
  - Your answers are served from the hub's origin, so the hub never lets a browser render or run them. An answer
    whose `Content-Type` is HTML, XML (`text/xml`, `application/xml`, any `+xml` such as SVG or XHTML), XSLT, CSS
    or JavaScript, one with more than one or an unparsable `Content-Type`, or one with a body and no `Content-Type`
    goes out as `application/octet-stream` with `Content-Disposition: attachment`: the same bytes, as a download.
    JSON, event streams, text, CSV, PDF, images, office documents and octet-stream pass as they are. Send a file's
    real type; never rely on a browser showing a page of yours.

## Identity

Every request except health carries `X-Hub-Identity`: a compact JWS signed with Ed25519.

Header: `{"alg":"EdDSA","typ":"JWT","kid":"<kid>"}`. Claims (`contract.IdentityClaims`):

| Claim | Meaning |
|---|---|
| `iss` | the hub's public URL (`$HUB_ISSUER`) |
| `aud` | the module id (`$HUB_MODULE_ID`) |
| `sub`, `acc`, `name`, `role` | the person id, the account (family) id, the display name, `owner` or `member` |
| `clt` | `chatgpt`, `claude`, `app` (a native app) or `hub` (status, setup, delete, person delete, outbox, notify, tab, form, and the public sub-path's `X-Hub-Public`) |
| `scp` | `mcp`, `status`, `setup`, `delete`, `app`, `outbox`, `notify`, `tab` or `form`, and `public` only in `X-Hub-Public` |
| `app` | only with `clt` `app` (and then always): the native app's id, e.g. `memoapp` |
| `iat`, `exp` | issued now, expires 60 s later |
| `jti` | a unique id, 16 random bytes in base64url |
| `htm`, `htu` | the method, and the path and raw query exactly as on the request line (e.g. `/mcp?x=1`) |
| `bh` | base64url without padding of sha256 of the body (of the empty string when there is none) |

A module accepts a request only when all of these hold, and otherwise answers **401 with an empty body**:

1. `alg` is `EdDSA`, `kid` is in the JWKS, the signature is valid.
2. `iss` = `$HUB_ISSUER`, `aud` = `$HUB_MODULE_ID`.
3. `iat − 5 s ≤ now ≤ exp + 5 s`, and `0 ≤ exp − iat ≤ 60 s`.
4. `jti` was not seen in the last 120 s.
5. `htm` and `htu` match the request, `bh` matches the body, `scp` is the scope of the endpoint.
6. `scp` `app` comes with `clt` `app` and an `app` claim, and no other scope does; `scp` `public` never comes in
   `X-Hub-Identity`.
7. `acc` and `sub` are set, except for `scp` `outbox`, which names neither (nor `name`, `role` or `app`) and comes
   with `clt` `hub` only: an outbox call is about the module as a whole.

Bodies above 1 MiB get 413. The account is **only** ever `acc` of a verified identity, never a parameter, a header,
a session or a cookie.

**JWKS.** `$HUB_JWKS_FILE` is an RFC 7517 document with up to 2 keys (`kty` OKP, `crv` Ed25519, `kid`, `x`,
`use` sig, `alg` EdDSA); `kid` is base64url of the first 8 bytes of sha256 of the public key. The hub rotates keys
by publishing the new and the old key for a while. The file may be replaced by a rename, so re-read it by its path
when it changes, and keep the last good keys if a read fails halfway.

**Replays.** The replay cache is per process. A module that runs several replicas of its main process behind one
address shares the cache (e.g. in its database); the deployer runs one.

### In Go

```go
v, err := contract.NewVerifierFromEnv() // HUB_JWKS_FILE, HUB_ISSUER, HUB_MODULE_ID
mux.Handle("/mcp", v.Middleware(contract.ScopeMCP)(mcpHandler))
mux.Handle("GET /hub/v1/status", v.Middleware(contract.ScopeStatus)(statusHandler))
// in a handler:
claims, _ := contract.ClaimsFromContext(r.Context()) // claims.Account is the family
```

For the [outbox](#notifications), `pkg/contract/outbox` serves both endpoints over a `Store` of yours:

```go
mux := http.NewServeMux()
(&outbox.Handler{Store: store}).Register(mux, v) // GET /hub/v1/outbox?wait=, POST /hub/v1/outbox/ack
```

`outbox.Store` is `Pending(ctx, limit)` (the items not acknowledged yet, oldest first) and `Ack(ctx, ids)`; keep the
items in the module's own database, in the same write as the state that causes them. The handler checks the `outbox`
scope, holds a request with `wait` open (looking at the store twice a second, and stopping when the hub hangs up) and
answers `{"items":[]}` when the time is up. `outbox.Memory` is a store in memory for examples and tests, which
`examples/hello` uses. The module still serves `POST /hub/v1/notify/result` itself.

With Gin: `ginverify.Middleware(v, contract.ScopeSetup)` and `ginverify.Claims(c)` from
`pkg/contract/ginverify`. For frameworks that read the body themselves, `v.Verify(r, body, scope)`.

With the official go-sdk, run the handler **stateless**:
`mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{Stateless: true})`. Then a tool handler's
`ctx` is the context of its own HTTP request and `contract.ClaimsFromContext(ctx)` gives the caller. In stateful
mode the go-sdk runs tools with the context of the request that created the session, which is the wrong identity
for any later request on that session.

Outside this repository, `go get github.com/devXpro/family-hub@<release tag>` for `pkg/contract`, and remove the
`replace` and the `vendor/` directory of `examples/hello`.

### In other languages

[`docs/snippets/verify.py`](snippets/verify.py) (PyJWT + cryptography) and
[`docs/snippets/verify.rb`](snippets/verify.rb) (jwt 3 + jwt-eddsa, on the ed25519 gem) implement the same
checks: `verify` for `X-Hub-Identity` with the endpoint's scope (`app` included, with its `clt` and `app` rules), and
`verify_public` for the public sub-path's `X-Hub-Public`. Each has its run instructions at the top and a self-test
against [`docs/snippets/vector.json`](snippets/vector.json): tokens signed by the Go signer for an MCP call, an app
call, an outbox call (`outbox` scope: `clt` hub, naming nobody) and a public call, and nineteen that break one rule
each (`verify` takes an `outbox` token only when it names no account, person, name, role or app). A test of `pkg/contract` makes the file and checks it
against the Go verifier.

## App API (`http.api`)

A module may serve a REST API of its own for **native apps**: programs on a person's computer or phone, declared by
the hub's operator (`FH_NATIVE_APPS`, docs/INSTALL.md), that connect to the hub with OAuth through a loopback or
private-use scheme redirect, as a ChatGPT or Claude connector does, and then call the module directly instead of
through an assistant. The token is the same kind: issued for the module's MCP resource (`https://<hub>/mcp/<id>`),
for one person, revocable among the person's connections. Declare the prefix in `http.api`:

```
https://<hub>/api/<id>/<rest>          ──▶ <http.api>/<rest>          X-Hub-Identity, scp app
https://<hub>/api/<id>/public/<rest>   ──▶ <http.api>/public/<rest>   X-Hub-Public, nobody named
```

**Authenticated requests.** The hub lets a request through only with `Authorization: Bearer <access token>` whose
grant is for this module, whose person is still active and in the token's account, whose client is a native app the
hub declares, and with the module switched on for the account; then it sends the module the usual `X-Hub-Identity` with
`clt` `app`, `scp` `app` and `app` = the app's id. Methods GET, POST, PUT, PATCH and DELETE; the body, the timeout
and the headers that pass are those of the MCP door (`Content-Type` and `Accept` in, `Content-Type` out). The
module serves the person `sub` of the account `acc`, as for MCP.

**Public sub-path.** Below `<http.api>/public/` the hub sends **no identity and no `Authorization`**: these are
requests from devices that hold no hub login (e.g. a device answering a notification). Instead it adds `X-Hub-Public`, a
hub-signed token of the same form and keys as the identity, with `clt` `hub`, `scp` `public`, `aud` the module,
the usual `iat`, `exp`, `jti`, `htm`, `htu` and `bh`, and **no `sub`, `acc` or `app`** (`name` and `role` are
empty). It proves only that the request came through the hub and its limits: GET and POST only, bodies at most
8 KiB (`contract.MaxPublicBodyBytes`), per client address 120 GET a minute (burst 30) and 30 POST a minute (burst
10, a bucket of its own), and 6000 a minute per module for every address together; past a limit the hub answers 429
with `Retry-After`.
The module authorizes each such request itself, e.g. by a capability token in it, and answers an unknown one in a
way that tells nothing.

Rules:

- Check before you route. Everything under `<http.api>` but `<http.api>/public/` takes an identity of scope `app`,
  everything below `<http.api>/public/` an `X-Hub-Public` token, and a request without one is 401 even for a path
  the module does not serve (conformance checks it).
- Never take an app's identity on the MCP path or `/hub/v1/*`, nor an MCP identity on the app API: the verifier's
  scope does that. The hub itself refuses a native app's token at `/mcp/<id>` with 403: apps use `/api/<id>` only.
- A module without a public sub-path needs nothing for it: requests there reach `<http.api>/public/…` with only
  `X-Hub-Public`, and the app API's own check refuses them.

In Go:

```go
mux.Handle("/api/", v.Middleware(contract.ScopeApp)(appAPI)) // claims.App is the native app, claims.Subject the person
mux.Handle("/api/public/", v.PublicMiddleware()(publicAPI))  // contract.PublicClaimsFromContext; never ClaimsFromContext
```

With Gin: `ginverify.Middleware(v, contract.ScopeApp)` and `ginverify.Public(v)`, `ginverify.PublicClaims(c)`. For
frameworks that read the body themselves, `v.VerifyPublic(r, body)`.

## Notifications

A module that declares `notify` can make the hub send **alerts** (a banner with a title and a text, optionally a link
that a tap opens) and **calls** (the phone and the watch ring like a phone call; answering reads the text aloud) to
the people it serves, through the hub's official iPhone app. The module never learns about devices, push tokens or
Apple: it names a person and says what to tell them. The hub knows the person's devices and switches, seals the
content for each device and sends it through its push relay (docs/PUSH.md); the relay and Apple never see the text.

```
module ──writes──▶ its outbox ◀──GET /hub/v1/outbox── hub ──relay──▶ Apple ──▶ the person's iPhone / Apple Watch
module ◀──POST /hub/v1/notify/result (answered, declined, missed, delivered, …)── hub
```

**The outbox.** The module keeps every request (`contract.OutboxItem`) until the hub acknowledges it:

- `GET /hub/v1/outbox?wait=<seconds>` (scope `outbox`) answers `contract.Outbox`, the items not acknowledged yet,
  oldest first by `created_at`, at most 100 (`contract.OutboxMaxItems`). When there are none, the module may hold the
  request open for up to `wait` seconds (at most 25, `contract.OutboxMaxWait`; `0` or absent: answer at once) and
  answer as soon as an item appears, or `{"items":[]}` when the time is up. The hub calls it again right after every
  answer, so an item reaches the hub within about a second of being written (a module that writes items from another
  process looks at its store about twice a second while it waits).
- The hub takes at most 100 items of a module at once and then 60 a minute, and does not ask a module that has more
  than 500 items still open in the hub. Items it does not take it does not acknowledge: they stay in the outbox and
  come in a later answer, so answer them oldest first and keep them.
- `POST /hub/v1/outbox/ack` (scope `outbox`, body `contract.OutboxAck`, at most 100 ids) → 204: the hub has stored
  these items and will never ask for them again. Forget them; an unknown id is fine. An acknowledgement may name only
  part of the answer (the items the hub took).
- The identity of both calls has `clt` `hub`, `scp` `outbox` and no `acc`, `sub`, `name`, `role` or `app`.

Write the item **in the same write as the state that causes it**, or give it an id derived from that state (the
reminder, its run, the attempt): an item written twice after a crash has the same id, and the hub drops an id it has
taken before (it remembers ids for 7 days). The hub takes the items of one module one request at a time and stores
each before it acknowledges it, so an item is never lost when the hub or the module restarts, and is taken once.
Delivery to the devices is **at least once**: a push may reach a device twice (a round sent again after a crash, a
connection retried), with the same notification id, which the app uses to show, ring and open it only once.

**An item** (`contract.OutboxItem`):

| Field | Rule |
|---|---|
| `id` | `^[A-Za-z0-9._:-]{1,128}$`, unique per module for at least 7 days |
| `acc`, `person` | the account and the person, as in the identities the module received (`acc`, `sub`) |
| `kind` | `alert` or `call`, one of the manifest's `notify` |
| `title` | required, 1–100 characters (after cleaning, below): the banner's title, or what the ringing screen shows under the module's name |
| `subtitle` | up to 100 characters, e.g. who sent a link |
| `body` | up to 500 characters: an alert's text (the hub may shorten it to fit Apple's push size, ending it with "…") |
| `speech` | calls only, up to 500 characters: what is read aloud on answer; default `title`, then `body` |
| `url` | alerts only: `https://`, up to 1024 bytes, without control or format characters, `"` or `\`; a tap opens it. Without it, a tap opens the module's [tab](#tabs) when it has one |
| `urgent` | alerts only: a time-sensitive alert, which breaks through Focus; at most 10 per person in an hour, then the hub sends them as ordinary alerts |
| `ring_for` | calls only: seconds of ringing, 15–60; `0` or absent: 45 |
| `expires_at` | RFC 3339, optional: after it the item is not delivered. Absent: an alert lives a day, a call 10 minutes after `created_at` |
| `created_at` | RFC 3339, required |

The hub cleans the texts before it checks them: control characters go (a tab becomes a space, and a line break one
in `title` and `subtitle`; `body` and `speech` keep `\n`), and so do invisible format characters (bidi controls,
zero-width spaces, the soft hyphen, tag characters…) but the zero-width joiner and non-joiner, which emoji and some
scripts need.

**What the hub checks** before it sends anything, and the result when a check fails (`refused`, with a reason): the
kind is declared (`kind`); the item is well formed (`invalid`); the module is switched on for the account and visible
to it (`not_enabled`); the person is an active member of the account (`person`); the person's own switch for this
module and kind (`off`, not refused: the person chose it); the limits, 12 calls and 30 alerts per person per module in
10 minutes and 600 items per module in 10 minutes (`rate_limited`); a hub without a push relay refuses everything
(`disabled`). Before every later attempt to send (a retry) the hub checks the module, the person and their switch
again, with the same results.

**The result.** The hub reports what became of every item with `POST /hub/v1/notify/result` (scope `notify`, the
identity of the item's account and person, body `contract.NotifyResult`), and retries until the module answers 2xx
within 5 seconds, for a day (answer 2xx for an id you do not know too). A result is reported **at least once**: a
hub that stops between your 2xx and its own record sends it again, so take a result for an id you already have as a
repeat.

| `state` | Meaning |
|---|---|
| `delivered` | an alert: Apple accepted it for at least one device of the person |
| `answered` | a call: answered on a device (`device`: `iPhone` or `Apple Watch`); the text was read aloud |
| `declined` | a call: declined on a device |
| `missed` | a call: rang `ring_for` seconds on every device and nobody answered |
| `no_devices` | the person has no device that takes this kind (no app, or calls switched off on every device) |
| `off` | the person switched this kind off for the module |
| `expired` | the item expired before it could be delivered |
| `failed` | every attempt to deliver failed |
| `refused` | the hub refused the item; `reason` says why |

What a module does with a result is its own business: a reminder module may ring again after `missed`, or snooze after
`declined`. A call rings at once on every device of the person that takes calls; the first answer or decline ends it
on the others.

**The person's switches.** Under the family's settings each person sees every module that declares `notify`, with a
switch for each declared kind ("Notifications" for `alert`, "Calls" for `call`), on by default, and their own devices,
each with "Ring this device", on by default. The module sees none of it, only the results.

## Tabs

A module that declares `tab` gets a tab of its own in the hub's web app and in the official iPhone app, before the
hub's own tabs, for everyone who sees the module among the family's services (switched on, and visible to the
family). The tab shows a document the module writes for the person who opens it; the hub draws it with its own
components, in the hub's look, on both. The module describes, the hub draws: no HTML, no script, no images but emoji.

- `GET /hub/v1/tab` (scope `tab`, `clt` `hub`, `acc`, `sub`, `name` and `role` of the person who looks) answers a
  `contract.TabDocument`, at most 256 KiB. `Accept-Language` carries one language tag, the language the person reads
  the hub in: write the texts in it, or in English. The hub asks when the person opens the tab, pulls to refresh,
  comes back to it, or `refresh_after` seconds later while it is on screen. A person's reads are limited to 60 a
  minute (burst 20); past that the hub answers its own 429 and does not ask you.
- `POST /hub/v1/tab/action` (scope `tab`, the same identity and `Accept-Language`, body `contract.TabActionRequest`) runs an action of a
  row of that document, as the person chose it, or an action of the whole document: then `section` and `row` are
  both `""` (`contract.ValidTabActionRequest` is the shape the hub lets through). The hub checks only the shape of the three ids and does not bind
  them to the document the person was shown, so **authorize every action yourself**: check that the row and the
  action still exist for that person (`acc`, `sub`) and that the person may do it, as you would for a tool call. Then
  answer 200 `contract.TabActionResult` (the document as it is now, and an optional short `toast`), or a 4xx with
  `{"error":"<code>","message":"<a sentence for the person>"}`, whose `message` the hub shows.
- Answer within 10 s. A module that is down, slow or breaks a rule of the document gets the hub's error state in the
  tab, never a half-drawn one.

**The document** (`contract.TabDocument`, version 1): a large `title` (default: the tab's label), `sections`, each with
an optional `title` and `footer` and its `rows`; `empty`, the empty state; `refresh_after`, 15–3600 seconds or `0`. A
row has a `title`, and optionally a `subtitle` (a second line), a `detail` (short trailing text, e.g. "in 2 h"), one
`emoji` before the title, a `badge` (`text` up to 24 characters, `tone` `neutral`, `accent`, `success`, `warning` or
`danger`), a `url` (`https://` only: a tap shows its host and opens it once the person confirms) and up to 4 `actions`
(`id`, `title` up to 24 characters, `style` `default` or `destructive`, `confirm`, a question asked first, and
`form`, below). The document may carry `actions` of its own, below.

**Document actions.** `actions` of the document itself, at most 2 (`contract.TabMaxDocActions`), are the buttons of
the whole screen, e.g. "Add", drawn in its header; they have the shape of a row's actions. The hub posts one to
`POST /hub/v1/tab/action` with `section` and `row` both `""`. A hub or an app that predates them drops them, so a
module never gets such a request from one, and its screen must still work without them.

**Actions that open a form.** An action (of a row or of the document) with `form` names one of the manifest's
[forms](#forms): the hub's apps open that form instead of posting the action, and send it to
`POST /hub/v1/forms/{form}` with that action's `section`, `row` and `id`. Such an action has no `confirm` (the form
is the question). A hub or an app that predates forms shows it as a plain action and posts it to
`POST /hub/v1/tab/action`: refuse that with a `message` that asks the person to update the app (an unknown action
gets a refusal anyway).

The rules, which the hub checks on every answer (`contract.ParseTabDocument`, and `ParseTabActionResult` for the
answer of an action, whose `toast` is at most 200 characters; then `contract.CheckTabForms` with the manifest's
forms): `version` 1; at most 20 sections, 500 rows in all, 4 actions per row and 2 of the document; ids
`^[A-Za-z0-9._:-]{1,128}$`, unique among the sections, among the rows of a section, among the actions of a row and
among those of the document; an action's `form` names a form of the manifest and comes without `confirm`; the lengths of `contract.Tab*` (`TabMaxText` and the others), in characters; a row's `title`, a
badge's `text`, an action's `title` and the empty state's `title` are required; `url` is `https://` with a host, no
user name or password and no spaces, at most 2048 bytes, and its host is ASCII (an internationalized name comes as
punycode, `xn--...`: the hub refuses a Unicode host); `emoji` is at most 16 bytes and holds no ASCII character and no bidirectional control;
`refresh_after` is `0` or 15–3600; every text is plain text, and the hub never interprets markup or links in it;
control characters other than a line break, and Unicode format characters (zero-width and bidirectional controls,
soft hyphens, tags), are removed. Unknown fields are ignored, so a module may send fields a newer
hub knows. A document that breaks a rule is the hub's error state, never a part of the document, and the hub's log names
the rule, never the content. Keep the document about the person who looks: it is shown to them alone.

A refusal of an action is any 4xx but 401 whose body has a non-empty `message` (a 401 means the hub's identity was
refused, and is the hub's error state); the hub shows the message, cleaned and cut to 200 characters.

The tab's label and icon come from the manifest (`tab.title` in the person's language, else English; `tab.icon` from
the list below), never from the module's answers. Tab bars draw symbols in the system's tint, so the module's colour
`icon.png` stays on its tile and the tab names a symbol:

| `icon` | | `icon` | | `icon` | |
|---|---|---|---|---|---|
| `airplane` | plane | `doc` | document | `message` | speech bubble |
| `alarm` | alarm clock | `dumbbell` | dumbbell | `pawprint` | paw print |
| `banknote` | banknote | `folder` | folder | `people` | two people |
| `bell` | bell | `fork` | fork and knife | `person` | person |
| `bolt` | lightning | `gear` | gear | `phone` | phone |
| `book` | open book | `heart` | heart | `photo` | picture |
| `calendar` | calendar | `house` | house | `pill` | pills |
| `car` | car | `leaf` | leaf | `school` | graduation cap |
| `cart` | shopping cart | `list` | list | `star` | star |
| `chart` | bar chart | `mail` | envelope | `wallet` | wallet |
| `checklist` | checklist | `map` | map | | |
| `clock` | clock | | | | |

`contract.TabIcons` maps each name to its SF Symbol and its lucide icon.

## Forms

A module with a [tab](#tabs) may declare **forms** (`forms` in the manifest, `contract.Form`): "New reminder", "Add a
login", "Edit". An action of its tab names one (`form`, see [tabs](#tabs)), and the hub's web app and iPhone app draw
it natively, in the hub's look, with the field types of the setup form (`text`, `secret`, `sealed`), a date-time
picker (`datetime`) and their [autofill hints](#autofill-hints). The module declares the form and answers two calls;
it never draws anything.

```
tap on an action with form ──▶ hub ──GET /hub/v1/forms/{form}?section=…&row=…&action=…──▶ module   (key, prefill, notice)
"Add" in the form ──▶ hub (checks the values) ──POST /hub/v1/forms/{form}──▶ module   ({document, toast} or a refusal)
```

```yaml
forms:
  site_login:
    title: {en: Add a login}
    description: {en: The password is sealed on this device; the hub never sees it.}
    submit: {en: Add}
    fields:
      - {key: site, label: {en: Site}, type: text, required: true, autocomplete: url}
      - {key: login, label: {en: Login}, type: text, autocomplete: username}
      - {key: password, label: {en: Password}, type: sealed, required: true, autocomplete: current-password}
```

The texts come from the manifest, per language (the person's, else `en`); `submit` defaults to the hub's own "Save".
Fields are setup fields without `step` (the manifest table has the limits), and may also be of type `datetime`. A form
is not an MCP tool: adding, changing or removing one revokes no connection.

<a id="field-types"></a>**Field types.**

| `type` | The apps draw | The value sent | Prefill (`values`) | `autocomplete` | Setup | Form |
|---|---|---|---|---|---|---|
| `text` | a text input | the text | yes | any hint but a password | yes | yes |
| `secret` | a password input | the text | no | any hint | yes | yes |
| `sealed` | a password input, sealed on the device ([sealed fields](#sealed-fields)) | `sealed.v1.<kid>.<…>` | no | any hint | yes | yes |
| `datetime` | a date-time picker in the person's time zone | RFC 3339 with the UTC offset | yes | none | **no** | yes |

A `datetime` value is a date and a time with the UTC offset the person's device had for that moment, the seconds
optional and no fraction of a second: `2026-12-12T09:00:00+01:00`, `2026-12-12T09:00+01:00` or
`2026-12-12T08:00Z` (`contract.ParseDatetime` reads it into a `time.Time` that keeps the offset; in another language,
an RFC 3339 parser after the check `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?(Z|[+-]\d{2}:\d{2})$`). The apps show
the picker in the person's own time zone and send the offset with it, so the module knows the moment and the zone
it was picked in. A prefill uses the same shape; the apps show it in the person's time zone. `required` works as for
the other types. `""` is no value.

`datetime` is for forms only: a setup field of that type is a manifest problem (`setup.type`). Forms are newer than
any client that draws them, and every such client follows the rule below for a type it does not know ("Update the
app"); setup sheets are older than that rule, and one of them would draw an unknown type as something else or not
at all.

**The calls.** Both have scope `form` (`contract.ScopeForm`), `clt` `hub`, and the `acc`, `sub`, `name` and `role` of
the person who fills the form in, with `Accept-Language` as for the tab; answer within 10 s.

- `GET /hub/v1/forms/{form}?section=<id>&row=<id>&action=<id>` (`contract.FormPath`): what the form needs now. The
  query names the action that opened the form, always these three in this order, `section` and `row` empty for an
  action of the document. Answer 200 `contract.FormState` (at most 64 KiB; `{}` is fine):
  - `key`: the [sealing key](#sealed-fields) while the form has a `sealed` field, as `SetupState.key` (the same
    `sealed.KeyPair` may serve the setup and every form: the labels keep them apart). The hub refuses (502) a key no
    client may seal to (`sealed.CheckKey`) and drops the key of a form without a sealed field;
  - `values`: optional prefill, key → value, for `text` and `datetime` fields only (e.g. the row being edited), at
    most 4 KiB each, a `datetime` one in the shape above. A value for a `secret` or `sealed` field, for a key the
    form does not have, or a `datetime` that does not parse is refused: never send a secret back;
  - `notice`: an optional plain text above the fields, at most 300 characters.

  Or refuse to open the form now (the row is gone, the person may not do it) with a refusal, below: the apps show its
  message and do not open the form. The hub checks the answer with `contract.ParseFormState`.
- `POST /hub/v1/forms/{form}`, body `contract.FormRequest`: `{"values":{…},"section","row","action"}`, the values the
  person sent (a field left out was not sent; `""` is an empty value) and the action that opened the form. Before it
  calls you the hub checks that the form is declared, that every key is a field of it, every value at most 4 KiB
  and the value of a `sealed` field `""` or of the sealed form (`sealed.Valid`), so a plaintext never passes, the
  value of a `datetime` field `""` or one `contract.ParseDatetime` takes (`contract.ValidDatetime`), and the
  shape of the three ids (`contract.ValidTabActionRequest`). It checks nothing else: **check `required`, the values
  and the action yourself**, and authorize it as a tab action: the action must still exist for `acc` and `sub`, open
  this form, and be the person's to do. Answer 200 `contract.TabActionResult` (the tab as it is now and a `toast`,
  as for a tab action), or a refusal.
- **A refusal** (`contract.FormRefusal`) is any 4xx but 401 with `{"error":"<code>","message":"<a sentence for the
  person>","field":"<key>"}`: `message` is required and shown (cleaned, cut to 200 characters); `error` is a code
  (`^[a-z][a-z0-9_]{0,63}$`, else dropped); `field`, optional, names the field the apps mark (dropped when the form
  has no such field). `contract.ParseFormRefusal` reads it; a 4xx without a message is the hub's error state.
- **Sealed values.** Open a form's sealed value with `sealed.OpenForm(key, value, module, acc, sub, form, field)`:
  its label is `fh-sealed-form/v1|<module>|<account>|<person>|<form>|<field>|<kid>`, so a value sealed for a setup
  field, another form or another field does not open. A value sealed to a key you no longer hold gives
  `sealed.ErrUnknownKey`: refuse with `error` `key_expired` (`contract.FormErrorKeyExpired`), and the apps read the
  form again for a fresh key, keep the other fields, empty the sealed ones and ask the person to send it again.
  Overwrite the plaintext once used; never log, store or echo it. The hub never stores, logs, audits or echoes a
  form's values.

**Why a scope of its own.** Every door of the contract has its own scope, so a token minted for one is never taken
at another (rule 5 of [identity](#identity)). A form carries the person's secrets and writes as the person: a module
takes `form` on `/hub/v1/forms/*` only, and never `tab` there nor `form` on the tab. Like `tab` it always names the
person (rule 7), and nobody reaches another person's form: no parameter names a person.

**In the hub's apps.** A person opens a form from the module's screen; the apps draw its fields as the setup form
does, mark `required` ones, send nothing while a required field is empty, seal every `sealed` value on the device
with the form label (no plaintext of it leaves the device), and after a 200 close the form, show the `toast` and put
the answer's document in place of the screen's (without one, they read the tab again). A refusal leaves the form open
with its message at `field`, or above the fields. Old apps and hubs that predate forms show the action as a plain
one (see [tabs](#tabs)).

**What a client does not know, it does not draw.** A client draws a form, or a setup step, only when it knows the
`type` of every field and, when a field carries `seal`, that value: absent or `module` is sealing to the module's key
as above. Otherwise it shows "Update the app" and sends nothing (an app built before `datetime` does so for a form
with a date-time). `seal` is reserved for a later contract version
(sealing a value to the person's own device, which the module stores and cannot read), so that a client built now
never seals such a value to the module instead.

### Autofill hints

A setup or form field may carry `autocomplete`, one token from this subset of the WHATWG autofill field names
(`contract.AutocompleteTokens`, written to [`docs/snippets/autocomplete.json`](snippets/autocomplete.json), which
the web app's and the iPhone app's tests check). The web app sets the token as the input's `autocomplete`; the iPhone
app sets the `UITextContentType` of the table, so that iOS AutoFill and password managers offer a saved login,
a one-time code or a contact field. A field without one gets what the apps give it today.

| `autocomplete` | Web `autocomplete` | iPhone `UITextContentType` | Field types |
|---|---|---|---|
| `username` | `username` | `.username` | any |
| `current-password` | `current-password` | `.password` | `secret`, `sealed` |
| `new-password` | `new-password` | `.newPassword` | `secret`, `sealed` |
| `one-time-code` | `one-time-code` | `.oneTimeCode` | any |
| `email` | `email` | `.emailAddress` | any |
| `tel` | `tel` | `.telephoneNumber` | any |
| `url` | `url` | `.URL` | any |
| `name` | `name` | `.name` | any |
| `given-name` | `given-name` | `.givenName` | any |
| `family-name` | `family-name` | `.familyName` | any |
| `organization` | `organization` | `.organizationName` | any |
| `street-address` | `street-address` | `.fullStreetAddress` | any |
| `address-level2` (city) | `address-level2` | `.addressCity` | any |
| `postal-code` | `postal-code` | `.postalCode` | any |
| `country-name` | `country-name` | `.countryName` | any |
| `bday` | `bday` | `.birthdate` | any |

"Any" in the last column means `text`, `secret` and `sealed`: a `datetime` field takes no hint, the apps fill it with
a picker. A password hint on a `text` field is refused: a text field shows what is typed. The hint only says what a field holds;
which saved entries a browser or a password manager offers is theirs to decide.

## Tools

- The names in `tools/list` equal the manifest's, no more and no fewer.
- The hub passes on a `tools/call` only for a tool your manifest declares. Any other gets the JSON-RPC error
  `-32602` (`Unknown tool: <name>`) from the hub and never reaches you. A tool new in a version works once the hub has
  synced that version's manifest: right after a deploy the hub started, else within a minute.
- The hub refuses an MCP body that is not one JSON value (400, `-32700`), or that holds `jsonrpc`, `id`, `method`
  or `params` (or `name` in `params`) twice or in another letter case (400, `-32600`). Act on the body: the routing
  headers `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` come from the caller unchecked (see "Requests from the hub").
- A tool with `access: read` has `annotations.readOnlyHint: true`; a tool with `access: write` has it `false` or
  absent. The consent screen and the assistants rely on it.
- Tool errors are MCP tool results with `isError: true`, in words the assistant can pass on.

## Isolation and data

- Data of account A never reaches account B. Key everything by `acc`.
- Recommended: a separate database or schema per account, and a per-account data key wrapped by the KEK
  (`$HUB_KEK_FILE`). Credentials, sessions, letter texts and attachments are encrypted with it; delete can then
  drop the key.
- No personal data in logs at INFO and above, and never a secret, a setup value or a token.
- `/data` and the managed database survive deploys and are wiped only when the superadmin removes the module with
  `data=wipe`.

## Checking a module

```sh
go -C /path/to/family-hub run ./cmd/hubctl module check /path/to/module
```

`hubctl module check <dir>` (`make build` writes `bin/hubctl`) needs Docker and runs, in order:

1. the static checks: `contract.Parse`, `contract.Validate`, `contract.ValidateDockerfile`, and
   `contract.ValidateIcon` of an `icon.png` next to the manifest (none is fine: a `NOTE` line);
2. `docker build` of the directory, then the image checks (numeric non-zero user, at most 4 GB, the port exposed);
3. a run with an approximation of the runtime profile: read-only, tmpfs `/tmp`, no capabilities, the limits, a
   throwaway JWKS, KEK, placeholder secrets and `/data`, and the managed database when declared. Unlike the
   deployer's sandbox it publishes the port on `127.0.0.1` and does not block egress; `processes` are not started;
4. the conformance suite against it.

It prints `PASS`/`FAIL` lines and `RESULT: PASS` or `RESULT: FAIL`, and exits 0 (pass), 1 (the module breaks the
contract) or 2 (bad arguments, or Docker is not usable). `--keep` leaves the containers for a look; `--timeout`
bounds the whole run (20 min).

The deployer runs the same suite (`pkg/conformance`) in its sandbox before every deploy. Its checks:

| Check | Expects |
|---|---|
| `health` | `GET <http.health>` without identity → 200 |
| `refuse: unsigned status`, `refuse: unsigned mcp` | no identity → 401 |
| `refuse: wrong key` | the right `kid`, another key → 401 |
| `refuse: wrong iss`, `refuse: wrong aud` | → 401 |
| `refuse: expired` | `iat`/`exp` 5 minutes ago → 401 |
| `refuse: wrong htm`, `refuse: wrong htu`, `refuse: wrong bh` | → 401 |
| `refuse: wrong scope on status`, `refuse: wrong scope on mcp` | `mcp` on status, `status` on MCP → 401 |
| `refuse: replayed` | the same token twice → 200, then 401 |
| `refuse: unsigned api`, `refuse: wrong scope on api`, `refuse: app without app claim` | only with `http.api`: `GET <http.api>/` without identity, with `scp` `mcp`, with `scp` `app` but no `app` → 401 |
| `refuse: app scope on mcp` | only with `http.api`: an app's identity on the MCP path → 401 |
| `refuse: unsigned public` | only with `http.api`: `GET <http.api>/public/` without `X-Hub-Public` → 401 |
| `mcp: initialize` | protocol version 2025-06-18 or later |
| `mcp: notifications/initialized` | 2xx |
| `mcp: tools/list` | the manifest's tools and `readOnlyHint` rules |
| `status` | 200 with a JSON `Status` |
| `manifest: setup` | only for a manifest with `setup_scope`, `setup_steps`, `setup_errors` or a sealed field: no `setup.*` problem of `contract.Validate` |
| `setup: get`, `setup: empty put` | when setup is declared: 200 with a JSON `SetupState` naming every key |
| `setup: step` | only with `setup_steps`: the `step` of `GET /hub/v1/setup` is declared, or absent |
| `setup: key` | only with a sealed field: while the current step has a sealed field, `GET /hub/v1/setup` carries a `key` the browser may seal to (`RSA-OAEP-256`, a `kid`, an SPKI of RSA 3072 with e = 65537); a `key` at another step must be usable too |
| `refuse: bad identities on setup get`, `refuse: bad identities on setup put` | when setup is declared: `GET`/`PUT /hub/v1/setup` without identity, signed with another key, of another `iss` or `aud`, expired, with another `htm`, `htu` or `bh`, with `scp` `status`, and with a token used before (its first use must get through) → 401; the detail names each one let through |
| `refuse: unsigned person delete`, `refuse: wrong scope on person delete` | only with `person_delete`: `DELETE /hub/v1/person/per_conformance` without identity, with `scp` `status` → 401 |
| `person delete: first`, `person delete: second` | only with `person_delete`: 204 twice (`sub` `per_conformance`) |
| `refuse: unsigned outbox`, `refuse: wrong scope on outbox`, `refuse: outbox with a person` | only with `notify`: `GET /hub/v1/outbox` without identity, with `scp` `status`, with `scp` `outbox` and an `acc` and `sub` → 401 |
| `outbox: get`, `outbox: ack` | only with `notify`: `GET /hub/v1/outbox?wait=0` → 200 with a JSON `Outbox` whose items follow the rules; `POST /hub/v1/outbox/ack` of an unknown id → 204 |
| `refuse: unsigned result`, `notify: result` | only with `notify`: `POST /hub/v1/notify/result` without identity → 401; with an unknown id → 2xx |
| `refuse: unsigned tab`, `refuse: wrong scope on tab` | only with `tab`: `GET /hub/v1/tab` without identity, with `scp` `status` → 401 |
| `tab: get` | only with `tab`: `GET /hub/v1/tab` → 200 with a `TabDocument` that follows the rules, whose actions name only the manifest's forms |
| `refuse: unsigned form`, `refuse: wrong scope on form`, `refuse: form scope on tab` | only with `forms`: `GET /hub/v1/forms/{form}` of the first form (by id) without identity, with `scp` `tab`; `GET /hub/v1/tab` with `scp` `form` → 401 |
| `form: get <id>` | only with `forms`, one per form: `GET /hub/v1/forms/{id}`, opened by the action of the document `tab: get` read that names the form (the document's own first, then the rows'), else by a document action `conformance` → 200 with a `FormState` that follows the rules (`contract.ParseFormState`) and, for a form with a sealed field, a `key` the apps may seal to; or a refusal (a 4xx but 401 with a `message`). The suite posts no form: that would write as a person |
| `delete: first`, `delete: second` | 204 twice |
| `refuse: bad identities on account delete` | the same bad identities on `DELETE /hub/v1/account` → 401 |

The suite calls as account `acc_conformance` (person `per_conformance`) and deletes that account at the end.

## Problem codes

`contract.Validate` and `contract.ValidateDockerfile` return `[]contract.Problem{Code, Field, Message}`. The codes
are stable (the deployer adds codes of its own, e.g. `icon.invalid`, a warning for an [icon](#icon-iconpng) it drops):

| Code | Field |
|---|---|
| `contract`, `id`, `name`, `description` | the field |
| `http.port`, `http.health`, `http.mcp`, `http.api` | the field (`id` for a module with `http.api` and a hub `/api` name as its id) |
| `tools`, `tool.name`, `tool.duplicate`, `tool.access` | `tools`, `tools[i].name`, `tools[i].access` |
| `process.name`, `process.command` | `processes.<name>`, `processes.<name>.command` |
| `storage.database` | the field |
| `egress` | `egress[i]` |
| `setup.key`, `setup.duplicate`, `setup.type`, `setup.label`, `setup.autocomplete` | `setup[i].key`, `.type`, `.label`, `.autocomplete` |
| `setup.scope` | `setup_scope` |
| `setup.person_delete` | `person_delete` (`setup_scope: person` without `person_delete: true`) |
| `setup.steps` | `setup_steps[i].id`, `setup_steps[i].note`, `setup_steps[i].note.<lang>` |
| `setup.step` | `setup[i].step` |
| `setup.errors` | `setup_errors.<code>`, `setup_errors.<code>.<lang>` |
| `secret.name`, `secret.reserved`, `secret.duplicate` | `secrets[i]` |
| `notify` | `notify`, `notify[i]` |
| `tab.title`, `tab.icon` | `tab.title`, `tab.title.<lang>`, `tab.icon` |
| `forms` | `forms` (empty, more than 20, or without `tab`) |
| `form.id`, `form.title`, `form.description`, `form.submit`, `form.fields` | `forms.<id>`, `forms.<id>.title`, `forms.<id>.title.<lang>` (and so on), `forms.<id>.fields` |
| `form.field.key`, `form.field.duplicate`, `form.field.type`, `form.field.label`, `form.field.step`, `form.field.autocomplete` | `forms.<id>.fields[i].key`, `.type`, `.label`, `.label.<lang>`, `.step`, `.autocomplete` |
| `limits.memory`, `limits.cpus`, `limits.pids` | the field |
| `dockerfile.syntax`, `dockerfile.from`, `dockerfile.user`, `dockerfile.expose`, `dockerfile.run`, `dockerfile.add` | `Dockerfile` or `Dockerfile:<line>` |
