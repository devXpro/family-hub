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
hub ──X-Hub-Identity (scp requests)──▶ module /hub/v1/requests: operations the module asks for       (optional)
person's viewer ══WebSocket, session══▶ hub ══X-Hub-Identity (scp live), WebSocket══▶ module /hub/v1/live/{session} (optional)
hub ──X-Hub-Identity (scp workers)──▶ module /hub/v1/workers/{id}/release: a worker must go             (optional)
```

A module never calls the hub. What it wants from the hub, it leaves where the hub picks it up: notifications in its
[outbox](#notifications), a [tab](#tabs) as a document the hub asks for, [forms](#forms) the hub draws, and
operations such as a [live session](#live-sessions) as [requests](#module-requests) the hub polls for and answers with
a call of its own.

Contents: [repo layout](#repo-layout) · [manifest](#manifest-hub-moduleyaml) · [icon](#icon-iconpng) ·
[releases](#releases) ·
[Dockerfile](#dockerfile) · [runtime](#runtime) · [endpoints](#endpoints) · [identity](#identity) ·
[app API](#app-api-httpapi) · [notifications](#notifications) · [confirmations](#confirmations) ·
[module requests](#module-requests) · [live sessions](#live-sessions) · [tabs](#tabs) ·
[forms](#forms) · [workers](#workers) · [tools](#tools) ·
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
tunnel: {kill_switch: true}    # optional: the default when an admin puts the module in a tunnel, see Tunnel
person_delete: true            # optional: serves DELETE /hub/v1/person/{person}
notify: [alert, call]          # optional: pushes, calls and confirmations (confirm), see Notifications
requests: true                 # optional: ask the hub for operations (live sessions), see Module requests
usage: true                    # optional: report the bytes kept per family, see Usage
tab:                           # optional: a tab of its own in the hub's apps, see Tabs
  title: {en: Notes, ru: Заметки}
  icon: list
forms:                         # optional: forms an action of the tab opens, see Forms
  new_note:
    title: {en: New note}
    submit: {en: Add}
    fields:
      - {key: text, label: {en: Text}, type: text, required: true}
exports:                       # optional: credentials the iPhone app moves to another app, see Exports
  login: {kind: password, forms: [add], url: site, username: login, password: password}  # a form add of these fields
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

A setup that shows a code the person types on another device ([setup codes](#setup-codes)): the second step only
waits.

```yaml
setup_steps:
  - id: phone
    note: {en: Your phone number.}
  - id: link
    note: {en: Type this code on your other device.}
setup:
  - {key: phone, label: {en: Phone number}, type: text, required: true, step: phone}
  - {key: pairing, label: {en: Pairing code}, type: code, step: link, help: {en: The code works for a few minutes.}}
```

[`pkg/contract/schema.json`](../pkg/contract/schema.json) is a JSON Schema for editors. The authority is
`contract.Parse` and `contract.Validate`, which the deployer and `hubctl` run.

| Field | Rule |
|---|---|
| `contract` | `1`. |
| `id` | `^[a-z][a-z0-9-]{1,30}$`. It names the URL, the containers and the networks, and is the `aud` of the identity. It must not end in `-db`: that suffix names the database network of the module with the shorter id. It must not be `all`: that is the hub's [bundle](#the-bundle). |
| `name` | 1–40 characters. |
| `description` | Up to 200 characters. |
| `version` | Free text, shown to the superadmin. A [release](#releases) needs `MAJOR.MINOR.PATCH`, equal to its tag without the `v`. |
| `http.port` | 1024–65535. The image must `EXPOSE` it. |
| `http.health`, `http.mcp` | Absolute paths without query, fragment, `.`/`..` or empty segments; not `/hub` or under `/hub/`; not equal. |
| `http.api` | Optional ([app API](#app-api-httpapi)). The same path rules, plus: not `/`, no trailing slash; not `http.mcp`, above or below it; not `http.health` or above it. A module with `http.api` must not have the id `account`, `admin`, `auth`, `me`, `notify` or `oauth`: the hub's own `/api/<name>` routes come first. |
| `tools` | 1–200 entries. `name` is `^[a-z][a-z0-9_]{0,63}$` and unique, and its name in the [bundle](#the-bundle) is at most 64 characters too; `access` is `read` or `write`; `title` and `description` are for the consent screen. |
| `processes` | Names `^[a-z][a-z0-9-]{0,20}$`; `command` is a non-empty argv. |
| `storage.volume` | `true` gives a writable `/data`. |
| `storage.database` | Empty, `mongo` (`mongo:8.0`) or `postgres` (`postgres:17-alpine`). |
| `egress` | Host names the module talks to, optionally `*.`-prefixed; no IP addresses, no URLs. It documents intent and is **not enforced**: a module can reach the whole public internet (see Runtime). |
| `setup` | Keys `^[a-z][a-z0-9_]{0,31}$`, unique; `type` is `text`, `secret` or `sealed` ([sealed fields](#sealed-fields)), or `code` in a stepped setup only, never `required` and without `autocomplete`, next to at least one field of another type ([setup codes](#setup-codes)); never `datetime` (form fields only, see [field types](#field-types)); `label` needs an `en` entry (`ru` is shown when present); `step` names one of `setup_steps` when they are declared and is absent otherwise; `seal`, only on a `sealed` field, may say `module` (the default); `device` is for the fields of a module form only ([sealed to the device](#sealed-to-the-device)); `autocomplete` is optional, one [autofill hint](#autofill-hints) (`current-password` and `new-password` only on `secret` or `sealed`). |
| `setup_scope` | Optional: `account` (the default, also when absent) or `person` ([personal setup](#personal-setup)); `person` needs `person_delete: true`. |
| `setup_steps` | Optional: the steps of a [stepped setup form](#setup-steps), in order. `id` is `^[a-z][a-z0-9_]{0,31}$` and unique; `note` is an optional static text per language shown above the step's fields (an `en` entry, at most 300 characters each). |
| `setup_errors` | Optional: the texts the hub shows for the module's setup error codes: `code` (`^[a-z][a-z0-9_]{0,63}$`) → language → text (an `en` entry, at most 300 characters each). A code without a text gets the hub's generic one. |
| `secrets` | `^[A-Z][A-Z0-9_]{0,63}$`, unique; `HUB_KEK` and `HUB_DB_URL` are reserved. |
| `limits` | `memory` like `512m`/`1g`/bytes, above 0 and at most `2g` (default `512m`); `cpus` 0–2 (0 = default 1); `pids` 0–1024 (0 = default 256). |
| `tunnel` | Optional ([tunnel](#tunnel)): `kill_switch`, `true` or `false`, required once `tunnel` is there. It is the module's default for when an admin of the hub routes its traffic through a WireGuard tunnel; nothing else. |
| `legacy_rest` | **Obsolete.** Accepted (`true` or `false`) so that manifests of earlier versions still parse; the hub ignores it, serves nothing for it and logs a warning once per module. Leave it out. |
| `person_delete` | `true` declares [`DELETE /hub/v1/person/{person}`](#person-delete): the hub calls it when a person leaves the family, and conformance checks it. Optional; without it a module keeps a removed person's data until the whole account is deleted. |
| `notify` | Optional: a non-empty list of unique kinds, `alert`, `call` and/or `confirm` ([notifications](#notifications), [confirmations](#confirmations)). The people get a switch per declared kind, and only for these; the `confirm` switch only mutes the push of the module's confirmations, it never refuses one. |
| `requests` | Optional: `true` makes the hub keep a long poll open to the module's [`GET /hub/v1/requests`](#module-requests), so the module can ask for operations such as a [live session](#live-sessions). Without it the hub never polls the module. |
| `usage` | Optional: `true` makes the hub ask [`GET /hub/v1/usage`](#usage), at most every 10 minutes, for the bytes the module keeps per family. A hub before v1.20.0 refuses the field. |
| `tab` | Optional ([tabs](#tabs)): `title`, language code → label of 1–20 characters, with an `en` entry; `icon`, one of the names of `contract.TabIcons`. |
| `forms` | Optional ([forms](#forms)), needs `tab`: 1–20 forms, id (`^[a-z][a-z0-9_]{0,31}$`) → form. `title` 1–40 characters per language, with an `en` entry; optional `description` (at most 300) and `submit` (1–24), each with an `en` entry when present; `fields`, 1–20 fields of the `setup` kind (the same keys, types, labels and `autocomplete`; labels at most 60 characters; no `step`), and of type `datetime`, `textarea`, `emoji`, `choice` and `people` too, which a setup field may not be ([field types](#field-types)); `datetime`, `emoji`, `choice` and `people` take no `autocomplete`; a `choice` or `people` field may carry `options` (1–20, `id`, `label` per language with an `en` entry, optional `emoji`); a `text` field may say `scan: qr` and `pins: receiver`, at most one `pins` field per form ([scan and pins](#scan-and-pins)), which a setup field may not. Language keys are codes like `en`, `ru`, `pt-BR`. |
| `exports` | Optional ([exports](#exports)), needs `tab` and `forms`: 1–4 exports, id (`^[a-z][a-z0-9_]{0,31}$`) → export. `kind` is `password`; `forms` 1–4 distinct forms of the manifest; in each of them `url` is a `text` field, `username` (optional) a `text` field or one sealed to the device, `password` a field sealed to the device; `url`, `username` and `password` name three different fields (the app refuses any other mapping too). A hub that predates exports (before 1.21.0) refuses the manifest. |
| `workers` | Optional ([workers](#workers)): at most 4 kinds, name (`^[a-z][a-z0-9-]{0,20}$`) → worker. `command` is a non-empty argv; `max` 1–16; `limits` per worker, `memory` above 0 and at most `4g` (default `512m`), `cpus` 0–2 (0 = 1), `pids` 0–2048 (0 = 256); `shm` (`/dev/shm`) `64m`–`2g`, default `64m`; `tmpfs` (`/work`) `64m`–`8g`, default `256m`. Needs `requests: true`: the module asks for workers over the requests channel. |

Unknown fields, duplicate keys, wrong types and more than one YAML document are errors.

`namespace` is **retired**: it was the [bundle](#the-bundle)'s service word for a module, and the bundle now names
every module's tools by its `id`. A new version that still has it is refused (`hubctl module check` and the
deployer's check say `namespace is no longer a field of the contract; remove it`). A version deployed with it before
keeps running, restarting and rolling back as it is: the deployer and the hub read its recorded manifest without the
field, and its tools are named by the `id` in the bundle.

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
- A new icon is no consent matter: the people's connections stay (so does a version that gains tools, see
  [tools](#tools)).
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
- Every `FROM` names its image or an earlier stage literally: a `FROM` through a variable (`ARG ENGINE=a` then
  `FROM engine-${ENGINE}`) is refused, because the deployer cannot read that base image before the build (and passes
  no build arguments anyway). A variable in a flag (`FROM --platform=$BUILDPLATFORM golang:1.26`) is fine. To build
  variants, give each its own literal `FROM` (a branch, or a Dockerfile of its own).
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

Extra `processes` run from the same image with the same profile, environment and mounts, without a port. With
`storage.database` the deployer starts them and the main container only once the database accepts connections (in
the sandbox too), so a module may ask its database once at start; reconnecting after a restart of the database is
still the module's job.

## Tunnel

The hub's superadmin may route a module's traffic to the internet through a WireGuard tunnel instead of the server's
own line, e.g. so that a site sees an address of the family's country (docs/SECURITY.md, "Tunnels"); a family's own
tunnel takes only work that serves that family alone, the [workers](#workers) of a module the family ticked, never a
module's shared processes. The module does
nothing for it and sees no difference but the address its requests come from: it keeps the server's resolvers (a
query to a public one goes through the tunnel too, one to a resolver on the server's own network directly), its own
network and its database stay as they are, and the hub's calls to it are untouched. It cannot tell, or choose, whether it is in a tunnel.

What it may declare is what should happen while such a tunnel is down:

```yaml
tunnel:
  kill_switch: true   # true: while the tunnel is down the module's traffic fails, never leaving any other way
                      # false: after 3 minutes without a handshake it goes over the server's own line, and back later
```

- Declare `true` when a request from another country or the datacenter would do harm (a login a bank flags, an account
  the site locks); `false`, or nothing, when the module just needs the internet.
- It is a default only: the tunnel's own setting for the module wins over it, and a module that declares nothing takes
  the tunnel's general switch (off unless the admin turned it on). It is your workers' default too, in the hub's
  tunnel and in a family's.
- Requests to the home network behind a tunnel (private addresses) are dropped unless the tunnel's owner allows them
  for your module alone; there is no default and no switch for all modules. A module never reaches the server's own
  private networks either way.

## Endpoints

| Endpoint | Scope | Answer |
|---|---|---|
| `GET <http.health>` | none | 200 once ready. No identity, no data in the answer. |
| `<http.mcp>` | `mcp` | MCP Streamable HTTP, revision 2025-06-18 or later, answering JSON or SSE. |
| `GET /hub/v1/status` | `status` | `contract.Status`: `{"configured":bool,"healthy":bool,"detail":"…"}`. |
| `GET /hub/v1/setup` | `setup` | `contract.SetupState`: `{"fields":{"<key>":set?},"configured":bool,"error":"…","step":"…","key":{…},"codes":{"<key>":"<code>"}}` (`step`, `key` and `codes` only with [steps](#setup-steps), [sealed fields](#sealed-fields) and [setup codes](#setup-codes)). |
| `PUT /hub/v1/setup` | `setup` | Body `contract.SetupRequest` `{"values":{"<key>":"<value>"}}` → `SetupState`. |
| `DELETE /hub/v1/account` | `delete` | 204 once everything of the account is gone. |
| `DELETE /hub/v1/person/{person}` | `delete` | Only with `person_delete`: 204 once everything of that person in the account is gone, see [person delete](#person-delete). |
| `<http.api>/*` | `app` | Only with `http.api`: native apps, see [app API](#app-api-httpapi). |
| `<http.api>/public/*` | `X-Hub-Public` | Only with `http.api`, if the module has a public sub-path. |
| `GET /hub/v1/outbox?wait=<s>` | `outbox` | Only with `notify`: `contract.Outbox`, the items not yet acknowledged, see [notifications](#notifications). |
| `POST /hub/v1/outbox/ack` | `outbox` | Only with `notify`: body `contract.OutboxAck` → 204. |
| `POST /hub/v1/notify/result` | `notify` | Only with `notify`: body `contract.NotifyResult` (with `confirm` for a [confirmation](#confirmations)) → 2xx. |
| `GET /hub/v1/requests?wait_s=<s>` | `requests` | Only with `requests`: `contract.Requests`, what the module asks the hub to do, see [module requests](#module-requests). |
| `POST /hub/v1/requests/{id}/result` | `requests` | Only with `requests`: body `contract.RequestResult` → 2xx, also for an id the module no longer knows. |
| `GET /hub/v1/usage` | `usage` | Only with `usage`: `contract.Usage`, the bytes kept per account and the bytes no one owns, see [usage](#usage). |
| `GET /hub/v1/live/{session}` | `live` | Only for a module with [live sessions](#live-sessions): a WebSocket upgrade for the session's viewer; 404 for a session the module did not make for `acc` and `sub`. |
| `GET /hub/v1/tab` | `tab` | Only with `tab`: `contract.TabDocument` for the person, see [tabs](#tabs). |
| `GET /hub/v1/tab/page?section=&row=` | `tab` | Only with `tab`, when a row says `page: true`: `contract.TabPage`, or 404 `gone`, see [row pages](#row-pages). |
| `POST /hub/v1/tab/action` | `tab` | Only with `tab`: body `contract.TabActionRequest` → `contract.TabActionResult`. |
| `POST /hub/v1/tab/export` | `tab` | Only with `exports`: body `contract.TabExportRequest` → `contract.TabExportList` or `contract.TabExportBundles`, see [exports](#exports). |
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
  portal) for it. So must a setup read (the apps repeat it every 3 s on a waiting step): it never makes a new
  external code ([setup codes](#setup-codes)).
- **Setup.** `fields` lists every manifest setup key with `true` when it has a value. Values are never echoed back
  and never logged. A PUT carries the keys to change: a value replaces, `""` clears, an absent key stays. A PUT with
  no values changes nothing and answers the current state, the same a GET answers at that moment (errors such as
  `code_expired` included). Unknown keys are a 400. A module may check the values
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
  protects against and what it does not. A sealed field of a module form with `seal: device` is sealed to the
  person's own phone instead, and the module never opens it: see [sealed to the device](#sealed-to-the-device).
- <a id="setup-codes"></a>**Setup codes** (`type: code`, `contract.FieldCode`). Some logins end with a code that the
  person does not type into the hub but reads from it: a pairing code the person types on another device, say. A
  setup field of type `code` shows such a code, which you make at runtime:
  - declare it in a stepped setup only (`setup_steps`), with a `label` and an optional `help` like any field, never
    `required`, and without `autocomplete`, `seal`, `scan`, `pins` or `options`; a form field is never a `code`, and a
    setup needs at least one field of another type next to it (that is what the [disconnect](#disconnect) clears).
    `contract.Validate` refuses anything else (`setup.code`, `form.field.type`). Only clients that know the rule for
    a type they do not know ("Update the app", see [forms](#forms)) draw a stepped setup, so an older app never
    shows a code field as something else;
  - put the codes of the CURRENT step in `SetupState.codes`, field key → code. A code is 1–32 characters
    (`contract.SetupCodeMax`) of `A-Z`, `0-9` and `-`, starting and ending with a letter or digit
    (`contract.ValidSetupCode`): group it with `-` for reading, e.g. `QX7R-K2M9`. The hub refuses (502 `upstream`, as
    for any bad answer) a code for a key that is not a `code` field of the step your answer names (none: the first),
    and a code that is not valid. `fields` need not list a code field; it is never "set";
  - the apps show the code read-only, monospaced, with a Copy button; the step's `note` says what to do with it;
  - a step whose fields are all `code` fields waits for something outside the hub (the other device taking the
    code). While it is open the apps read `GET /hub/v1/setup` again every `contract.SetupWaitSeconds` (3 s) and offer
    "Check", which is the same GET at once (a PUT, one with no values included, is a setup write: step-up and the
    write limits). Answer the next step, or `configured: true`, once the code was taken, or the step before with an
    `error` code when it expired (e.g. `code_expired`) or failed. A step with a `code` field and fields the person
    types is sent as usual;
  - a read never starts anything outside your module: a GET of the setup, like status, answers from the state you
    already hold, and never asks your external service for a new code (a sheet left open would ask every 3 s, for
    as long as it stays open). A new code comes only from a PUT with values, such as the step before sent again;
  - a PUT never carries a `code` field's key: the hub refuses one with 400 `invalid` before you are called, so
    nothing a person types is ever sent under it;
  - the hub passes `codes` only to the person who may do the setup now: for an account-scoped setup the owner (a
    member's read gets the flags and the step without them); for a person-scoped one the person themself, and not
    while the module is switched off or hidden for the family or the owner left them out (a login there is 403
    `module_off`). An answer with `codes` counts as connected for the [disconnect](#disconnect), so a person whose
    other device finishes the login after that can still sign out;
  - the hub never logs, audits, caches or stores a code: it passes it from your answer to the person's screen only.
    Make codes short-lived and single-use; a code is meant for the person's eyes, so it is no secret from them, but
    never put a password or a token in one.
- <a id="disconnect"></a>**Disconnect.** A PUT with every setup key `""` but the `code` fields' (which a PUT never
  carries) clears the whole setup; for a person-scoped
  module it means "forget me": erase what you keep of that person in the account, as for person delete.
  **Disconnect is always possible** for a person-scoped module: the hub remembers, per (account, module, person) and
  by ids only, whether your last setup answer for that person said `configured` or carried `codes`, and while the module is switched off
  for the family, or hidden from it, it still relays that person's setup reads and disconnect to you (any other write
  is refused with 403 `module_off` before you are called). So expect a setup read and a disconnect for an account
  that has you off or does not see you, and answer them as usual: `configured: false` is what lets the hub forget
  the person. A hidden module stays 404 for anyone the hub does not remember as connected. A person the family's
  owner left out of your module, on or off, keeps exactly that too: their setup read and their disconnect, as for a
  hidden module.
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
  tab's and the forms' calls add `Accept-Language`; a [live session](#live-sessions)'s WebSocket handshake has its own
  `Connection`, `Upgrade` and `Sec-WebSocket-*`), `X-Hub-Identity` (or, on the public sub-path of the app API, `X-Hub-Public`)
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
| `clt` | `chatgpt`, `claude`, `app` (a native app) or `hub` (status, setup, delete, person delete, outbox, notify, tab, form, requests, live, and the public sub-path's `X-Hub-Public`) |
| `scp` | `mcp`, `status`, `setup`, `delete`, `app`, `outbox`, `notify`, `tab`, `form`, `requests` or `live`, and `public` only in `X-Hub-Public` |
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
7. `acc` and `sub` are set, except for `scp` `outbox` and `scp` `requests`, which name neither (nor `name`, `role` or
   `app`) and come with `clt` `hub` only: an outbox call, or one of the request channel, is about the module as a
   whole.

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
call, an outbox call (`outbox` scope: `clt` hub, naming nobody), a call of the request channel (`requests` scope,
naming nobody too), a live session's WebSocket (`live` scope, naming its viewer) and a public call, and twenty-four
that break one rule each (`verify` takes an `outbox` or `requests` token only when it names no account, person, name,
role or app). A test of `pkg/contract` makes the file and checks it against the Go verifier.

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
- The hub checks who may use the module (the owner may leave a person out at any time) on authenticated requests
  only: the public sub-path names nobody, so a capability you handed a person keeps working there until you drop it.
  Drop a person's capabilities when a result for them comes back `refused`/`no_access`
  ([Notifications](#notifications)), and re-check long-lived ones through a door the hub checks (an authenticated
  request or an MCP call in that person's name).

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
| `kind` | `alert` or `call`, one of the manifest's `notify` (`confirm` is a [confirmation](#confirmations), with rules of its own) |
| `title` | required, 1–100 characters (after cleaning, below): the banner's title, or what the ringing screen shows under the module's name |
| `subtitle` | up to 100 characters, e.g. who sent a link |
| `body` | up to 500 characters: an alert's text (the hub may shorten it to fit Apple's push size, ending it with "…") |
| `speech` | calls only, up to 500 characters: what is read aloud on answer; default `title`, then `body` |
| `url` | alerts only: `https://`, up to 1024 bytes, without control or format characters, `"` or `\`; a tap opens it. Without it, a tap opens the module's [tab](#tabs) when it has one |
| `live` | alerts only, never with `url`: `{"session": "l-<16 hex>"}`, a [live session](#live-sessions) of the module for the same person; a tap opens its viewer. The hub checks the id's form; the viewer checks the session when it opens |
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
to it (`not_enabled`); the person is an active member of the account (`person`); the person may use the module, i.e.
the account's owner has not left them out of it (`no_access`); the person's own switch for this module and kind
(`off`, not refused: the person chose it); the limits, 12 calls and 30 alerts per person per module in 10 minutes and
600 items per module in 10 minutes (`rate_limited`); a hub without a push relay refuses everything (`disabled`).
Before every later attempt to send (a retry) the hub checks the module, the person, their access and their switch
again, with the same results; a ringing call and an alert that is not sent again are checked for the person's access
too (a person left out ends them `no_access`; a module switched off for the family lets them end as before).

**A person may be left out of a module the family has on.** The account's owner picks, per module, who may use it:
the whole family (the default) or selected people (docs/SECURITY.md, "Module access per person"). A person left out
gets nothing of the module: an item for them ends `refused`/`no_access` at its first round, and an item still open
when the owner leaves them out (a retry of an alert, a ringing call, an open confirmation) ends the same way at once.
Nothing is sent to them, and the module gets that result like any other. The module's data about them stays; the
owner may pick them again, and their items are then taken as before.

The owner may leave a person out **at any time**, and the hub does not tell the module: a `refused` result with the
reason `no_access` is the only sign, and only if the module sends that person something. Treat it as a signal to drop
the capabilities you gave that person (a token or link of your public sub-path, a device you paired with them, a
capability link in a tab row): the hub stops the person at every door it checks, but not at a capability you issued
yourself. A capability that lives long should be re-checked through a door the hub checks (an MCP, app API or tab
call in that person's name) rather than trusted until it expires.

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

**The person's switches.** Under the family's settings each person sees every module they may use that declares
`notify`, with a switch for each declared kind ("Notifications" for `alert`, "Calls" for `call`), on by default, and
their own devices, each with "Ring this device", on by default. The module sees none of it, only the results.

## Confirmations

A module that declares `confirm` in `notify` can ask a person to approve something on their iPhone: send this
message, log in to that site, delete those files. The module leaves a confirmation in its outbox; the hub pushes it to
the person's phone as a time-sensitive notification; a tap opens a confirmation sheet that the app draws (the
module's name as the hub knows it, then the module's title, lines and code); the person approves or denies with Face
ID, and the phone signs the decision with a key that never leaves its Secure Enclave. The hub checks the signature
against the key the phone registered (docs/PUSH.md, "Device keys") and reports the decision with
`POST /hub/v1/notify/result`. The module learns no device, no token and no key but the signing key's public part.

```
module ──confirm item──▶ outbox ◀── hub ──time-sensitive push──▶ iPhone: sheet, Face ID, signed decision ─┐
module ◀──notify/result: approved | denied | failed | expired | no_devices | refused, + signature, envelope── hub ◀┘
```

A confirmation may name a **bundle**: the values of one submission of a module form whose fields are [sealed to the
person's own phone](#sealed-to-the-device). After the approval the phone opens it and either seals its values again,
with a context of the module's, to a [receiver](#receivers-and-the-envelope) (a component of the module's own that
runs somewhere else, e.g. a daemon on the person's computer; only the receiver opens that envelope, the hub and the
module carry it), or **shows** them on its own screen for a few seconds and returns nothing. Nothing here is about
passwords: a module may hand a door code to a lock controller, a card number to a booking agent, a document number to
a form filler, or let the person look at any of them.

A confirmation may instead ask the phone to **mint** a bundle ([minting a bundle](#minting-a-bundle)): after the
approval the phone makes some values itself (a new password), seals them with given values and bound texts as a new
bundle of a module form, exactly as if the person had submitted that form, returns the bundle in the result and, with a
receiver, seals the same values into an envelope.

The formats, the checks and Go helpers for every side are in package
[`confirm`](../pkg/contract/confirm/confirm.go); [`docs/snippets/confirm-vector.json`](snippets/confirm-vector.json)
has vectors that the package writes and checks (`TestVector`), for other languages and the iPhone app.

A tab action or a form submission may also name the confirmation it just wrote, and the iPhone app then opens it
right away instead of waiting for the push: the phone's rules for that, R1–R9 with the conditions under which Face ID
starts by itself, are in [a confirmation in place](#a-confirmation-in-place).

### The item

`kind: confirm` (`contract.NotifyConfirm`), with the rules of every item (`id`, `acc`, `person`, `created_at`) and:

| Field | Rule |
|---|---|
| `title` | required, 1–100 characters: what to approve, e.g. "Log in to example.com?" |
| `lines` | 0–6 lines (`contract.ConfirmMaxLines`) of 1–120 characters: the details under the title |
| `code` | required, `^[A-Z0-9]{4,8}$`, e.g. 4 digits: a short code the module also shows where the request was made (the assistant's answer), so that the person can tell this request from another, and see that it is the one they made |
| `requires` | required: `device` (only a phone with device keys, with Face ID) or `any` (such a phone, or the hub's web app with a fresh passkey) |
| `expires_at` | required, 30 s to 15 min after `created_at` (`ConfirmLifeMin`, `ConfirmLifeMax`): no answer is taken after it. The hub's own clock bounds the life too: `created_at` at most 60 s ahead of it and `expires_at` at most 15 min and 60 s ahead (`ConfirmClockSkew`), else the item is `refused`/`invalid` (`confirm.CheckClock`) |
| `bundle` | optional, only with `requires: device`: the bundle to open (`contract.ConfirmBundle`), below |
| `trust` | optional, only with `requires: device` and without `bundle`: a receiver for the phone to pin, with nothing to open (`contract.ConfirmTrust`), see [pairing a receiver](#pairing-a-receiver) |
| `mint` | optional, only with `requires: device`, without `bundle` and `trust`: values for the phone to make and seal as a new bundle (`contract.ConfirmMint`), see [minting a bundle](#minting-a-bundle) |
| `subtitle`, `body`, `speech`, `url`, `urgent`, `ring_for` | absent |

The texts are **not cleaned**: the phone signs a hash of exactly what the module wrote, so a `title`, line, expected
value or receiver name that holds a control character, a line break, a line or paragraph separator or a format
character (bidi controls, zero-width spaces, the soft hyphen; the zero-width joiner and non-joiner are fine) makes the
item `refused`/`invalid`. `confirm.CheckItem` is the check; `hubctl module check` runs it on every confirmation in the
outbox.

The bundle (`bundle`):

| Field | Rule |
|---|---|
| `form` | the id of the module form whose submission the bundle is |
| `value` | the bundle exactly as the module got it, byte for byte: `dsealed.v2.<kid>.<ciphertext>.<signature>` |
| `expect` | optional, at most 8 entries (`ConfirmMaxExpect`): text field key → value, at most 512 bytes each. The bundle must carry exactly these bound values; otherwise the phone opens nothing further and the result is `failed`/`mismatch`. The sheet shows them as checked facts ("Site: https://login.example.com ✓"), so a module that stores the bundle with the wrong row cannot make the phone hand it out for the row it names |
| `receiver` | the receiver that gets the values (`contract.ConfirmReceiver`): `id` (`^[A-Za-z0-9._:-]{1,64}$`, the module's own id of it), `name` (1–40 characters, shown on the phone), `identity` (its long-term ECDSA P-256 key), `key` (its short-lived P-256 key agreement key for this use), `key_exp` (when that key expires, Unix seconds), `key_nonce` (optional, `^[A-Za-z0-9._:-]{0,64}$`, the module's own, e.g. its request id) and `key_sig` (the identity key's signature over the short-lived key, see [formats](#formats)) |
| `context` | with `receiver` only: at most 1024 bytes of printable ASCII (`ConfirmMaxContext`), the module's own, e.g. its request id, a target and an expiry. The phone copies it into the envelope unchanged, and it is part of what the phone signs |
| `show` | instead of `receiver`: 1–30 seconds (`ConfirmMaxShow`). The phone shows the opened values on its own screen for that long and returns nothing but the decision |

Exactly one of `receiver` and `show`.

```json
{
  "id": "vault:lr_7",
  "acc": "acc_abcdefgh234567ab",
  "person": "per_bcdefgh234567abc",
  "kind": "confirm",
  "title": "Log in to example.com?",
  "lines": ["Site: https://login.example.com", "Receiver: Mac (Paseo)", "Zoë's agent asked"],
  "code": "4821",
  "requires": "device",
  "created_at": "2027-01-15T08:00:00Z",
  "expires_at": "2027-01-15T08:02:00Z",
  "bundle": {
    "form": "add",
    "value": "dsealed.v2.PsWcoui4YFCrX_mcxl4OMw.BCkqSUjjl_f1HKj8O9WG….ub8qEOttiIBK…",
    "expect": {"site": "https://login.example.com"},
    "receiver": {
      "id": "rcv_mac_1",
      "name": "Mac (Paseo)",
      "identity": "BC_fj_Vw26lRt2GoZc42Gx-uy9jDsvO5vmw_naRLPcz8xFHuIWz1u31aXSkd140KBAmgJ5vkG8TQKW8QoVDuFq0",
      "key": "BGttYucaS2pvHW49G7HFemnxRXI6yv-Mw0vgNMV_OvX8o6zAac-d-63chaC6qMS0sFUGnBmGufnKgfQMbtK5SH4",
      "key_exp": 1800000300,
      "key_nonce": "lr_7",
      "key_sig": "3dzWcqbUaCcVx81EHOn5L6zUfFzo4k25YFg5O-G_wmZQfRcuvw0bw_eUo08akDW4ZccqobEjN09V0I7gJWfAbA"
    },
    "context": "{\"v\":1,\"req\":\"lr_7\",\"rcv\":\"rcv_mac_1\",\"exp\":1800000180}"
  }
}
```

A confirmation to show a bundle: `"bundle": {"form": "add", "value": "dsealed.v2.…", "show": 30}`. A confirmation
without a bundle (approve or deny, nothing opened) leaves `bundle` out.

### What the hub does with it

- **The checks of every item** (the kind is declared, the module is on and visible, the person is active and may use
  the module; `refused` with the same reasons, `no_access` for a person the owner left out), then its own limits: at
  most 5 confirmations open at once per person and module (`ConfirmMaxPending`) and 6 in 10 minutes
  (`ConfirmMaxPer10Min`); past either, `refused`/`rate_limited`. They count against the module's 600 items in 10
  minutes too. The checks run again every minute while it is open, and at once when the owner leaves the person out
  of the module: an open confirmation then ends `refused`/`no_access`.
- **A switch that mutes, never refuses.** The person has a `confirm` switch per module (`GET`/`PUT /api/me/notify`,
  [PUSH.md](PUSH.md#switches)). Off, the module's confirmations are still taken and wait in the app's list and on the
  web until they expire, but no phone is pushed. Nothing is denied or refused for it, so the module sees no difference:
  a confirmation is always something the person or their assistant just asked for, and the module's action waits for
  it.
- **The devices.** The hub sends a confirmation to the person's phones that registered device keys (iPhones, and
  Android phones on a hub that serves the Android app, pushed through FCM or confirming from the app's list); with a
  bundle, only to the one whose key agreement key the bundle is sealed to (`confirm.BundleKID`); with `trust`, only to
  those whose registration lists the feature `trust` (PUSH.md, `confirm_features`): an older app would not pin
  anything; with `mint`, only to those whose registration lists `mint`: an older app would make nothing.
  One push per device, never sent again (a phone that takes no notifications, or a muted module, gets none, and
  confirms from the app's list). The push is time-sensitive for the first 3 confirmations of an hour per person and
  module (`ConfirmUrgentPerHour`), ordinary after that; the `urgent` budget of alerts is separate. A device that answers
  settles it for all. A device removed, or whose keys are replaced, while a confirmation is open is dropped from it; one
  left with none ends as below.
- **When no device can confirm**, a `requires: device` confirmation ends at once with `no_devices`: reason `no_keys`
  when no phone of the person has device keys (no app, or an app too old to make them), or, for `trust` and `mint`, no
  phone with keys says it can pair or mint (an app too old for it: ask the person to update the app), `key_gone` when
  no phone holds
  the key the bundle is sealed to any more (removed, reset, or Face ID enrolled again: the bundle can never be opened
  again; ask the person to fill the form again). A `requires: any` confirmation without such a phone stays open for
  the web app until it expires.
- **The web app** lists the person's open confirmations. It approves only a `requires: any` one, after a fresh passkey
  assertion; any signed-in session of the person may deny any of them.
- **The answer.** The hub takes the first valid answer: from a device of that person that holds the signing key it
  names, signed over the request the hub sent, decided before `expires_at` and received at most 15 s after it
  (`ConfirmAnswerGrace`), with an envelope exactly when it approves a bundle or a mint for a receiver, sealed to the
  receiver's key, with the minted bundle exactly when it approves a mint (sealed to that phone's own key agreement
  key), and only while the owner has not left the person out of the module (an answer of a person left out decides
  nothing, and the confirmation ends `refused`/`no_access`). A later answer changes nothing.
- **The module's name.** Wherever the hub names the module on a confirmation (`module_name`: the sheet, the list, the
  push), it is the module's display name, cleaned of control, format and line-break characters, then ` · ` and the
  module's id: `Vault · vault`. A module chooses its name, even another module's, but not its id, and the id comes
  last. Never add the module's id to your own text to look like another.

### The result

| `state` | Meaning | `reason` | `confirm` |
|---|---|---|---|
| `approved` | the person approved it (and, with `show`, the phone showed the values; with `mint`, the phone made the bundle) | | always: `via` `device` (signed) or `passkey` (the web app); `envelope` with a receiver; `bundle` with a mint |
| `denied` | the person denied it | `untrusted`: the person declined to trust a receiver the phone did not know | `via` `device` (signed or not) or `session` |
| `failed` | the phone could not do what was asked | `mismatch` (`expect` does not hold), `receiver_changed` (the phone pinned another identity key for this receiver id), `receiver_key` (the short-lived key is expired, too long-lived or not signed by the identity), `open` (the bundle did not open: not signed by the phone's own bundle key, i.e. not made by this phone, or sealed for another module, account, person, form or key), `too_large` (the envelope would pass 4 KiB, or a minted bundle 2 KiB), `rules` (a mint: the phone cannot make a value under its rules, or the mint breaks the phone's own checks; nothing was made) | `via` `device` |
| `expired` | no answer before `expires_at` (reported 15 s after it, `ConfirmAnswerGrace`) | | absent |
| `no_devices` | no device can confirm it | `no_keys` (also: no phone can pair, for `trust`, or mint, for `mint`), `key_gone` | absent |
| `refused` | as for every item | as for every item | absent |

A decision a phone took (`via` `device`) also names the kind of phone in the result's `device`: `iPhone`, or
`Android phone` on a hub that serves the Android app.

`confirm` (`contract.ConfirmAnswer`):

| Field | |
|---|---|
| `via` | `device`, `passkey` or `session` |
| `decided_at` | Unix milliseconds: the phone's clock for `device`, the hub's otherwise |
| `device_key`, `device_pub` | `device` only: the signing key's id and the key (base64url of the 65-byte point) |
| `request` | `device` only: the request hash the phone signed |
| `sig` | `device` only, always on an approval: the signature over the decision |
| `envelope` | the envelope, only on an approval of a bundle or a mint for a receiver |
| `bundle` | the bundle the phone made, only on an approval of a mint ([minting a bundle](#minting-a-bundle)) |

```json
{
  "id": "vault:lr_7",
  "state": "approved",
  "device": "iPhone",
  "at": "2027-01-15T08:00:42Z",
  "confirm": {
    "via": "device",
    "decided_at": 1800000042123,
    "device_key": "DsZfSBcO76c880Ox1H834Q",
    "device_pub": "BAh25CH2-Vuv9y2_oJ4fPVXRT1h8cEoHF4DZhgtu4bHphZqvRGdfXMkZIDJsoQlW2pX3IoFc57UU1lU4lJ5d-x0",
    "request": "HoRxap7MV31ya5OVN6HkY2EnIG66J89SeYUEqpznUNY",
    "sig": "0eaeH0lqv-i8QiwPsLqN6eLFb1AkJc2IOJD_jVYEAlI0RY7lwkGzc0S0AgjCo4Uty9uLqv-3JcVAF3joEvRf_w",
    "envelope": "fhenv.v1.rfbeRaigA9crVPTIXdxObQ.BP2VwZwYxn-rGJK_PP0yiMBAUO97…"
  }
}
```

What a module does with it:

- **Act on an approval once**: results come at least once. A denial, a failure, an expiry are final whatever they
  carry; act on them without checking anything.
- **An unsigned `via: device` answer is a hint, never evidence.** A denial or a failure needs no signature, so its
  `reason` (`mismatch`, `receiver_changed`, `open`…) says what the phone's app reported, not what happened: anyone who
  holds that phone's capability for the confirmation can send it. The hub hands that capability only to the phone's own
  push and to the phone's own app session, but treat the reason as a hint for the person ("ask again"), never as proof
  that something was tampered with. Only a signed approval is evidence.
- **Check an approval yourself** when it matters: `confirm.VerifyAnswer($HUB_ISSUER, $HUB_MODULE_ID, item, result)`
  recomputes the request hash from your own item, and checks the key id, the signature and that an envelope is sealed
  to your receiver's key. The hub has checked it against the device it registered; your check also holds against a hub
  that lies about the decision, once you pin `device_pub` per person the first time you see it (a new phone then shows
  up as a new key, which you may ask the person to confirm another way). It proves that the person's phone approved
  this request; together with the phone's check of the bundle's signature (below) it also proves that the values it
  re-sealed are ones that phone saved itself. It does not prove which of the person's saved bundles of the same form
  it was: a lying hub can hand you, and the phone, another authentic bundle of that person and form, so bind what
  tells records apart (for example the alias as well as the site) into `expect`. An approval `via: passkey` carries no
  signature: it is the hub's word, which is what `requires: any` accepts.
- **Hand the envelope to the receiver** unopened, e.g. through your public sub-path; it opens only there. The hub
  keeps it only until you answer 2xx to the result (or the result is dropped after a day): keep it yourself until the
  receiver has fetched it. The same holds for a minted `bundle`: store it before you answer 2xx.

### Sealed to the device

A `type: sealed` field of a **module form** with `seal: device` (`contract.SealDevice`) is sealed to the person's own
iPhone rather than to the module. A setup field cannot be: the web app fills the setup, and only the app can seal to
a device (`contract.Validate` refuses it, `setup.seal`).

- **Only the app fills such a form**: the iPhone app, or an Android app on a hub that serves one (PUSH.md,
  "Android"). The web app shows it as "use the Family Hub app on your iPhone" and sends nothing.
- **One bundle per submission.** The app seals every field of the submission that is sealed to the device and has a
  value, together with every text field of the submission (bound in, `bound`), as one bundle (`confirm.Bundle`) to its
  own Secure Enclave key agreement key, never to a key it was sent, and **signs** it with its own bundle key; the
  request carries the bundle as `bundle` (`contract.FormRequest.Bundle`) and the device-sealed fields' keys not at
  all, the text fields in `values` as usual. When every device-sealed field is empty there is no bundle (e.g. an edit
  that only renames).
- **The bundle key** is a third P-256 key of the phone's (PUSH.md, "Device keys"): in its Secure Enclave without
  biometry, so saving a form needs no Face ID; made with the device keys and replaced with them; never registered with
  the hub and never leaving the phone. Its signature (`sig`, ECDSA P-256, `r ‖ s`) covers the bundle's binding and the
  SHA-256 of its ciphertext (`confirm.BundleStatement`), never a plaintext value, so nobody who holds a bundle can test
  guesses of its values against the signature.
- **The hub** takes such a form only from the app's session (a browser's gets 403 `device_required`, its text fields
  too), and for it only a bundle of the right form (`confirm.ValidBundle`, a 64-byte signature included: an unsigned
  bundle is refused) whose key id is the key agreement key of one of that person's phones and that has room for the
  submission's text fields it binds (`confirm.BundleHolds`; 400 `invalid` otherwise, before anything reaches the
  module). It cannot verify the signature (only the phone holds the bundle key) and cannot open a bundle, so it cannot
  compare the bound values with `values` exactly: the phone does, with the confirmation's `expect`. It passes the
  bundle to you as it came, and never stores, logs or echoes it. The app reads, with the form, the ids of the keys the
  hub takes (the hub's `device.agree`), to tell the person to set the phone up before typing.
- **The module** needs no key for such fields (no `key` in `FormState` for them), stores the bundle as it came, and
  cannot open it. **Keep the bundle string byte for byte**: store and forward it as the raw string you got, never
  through an older struct or parser that re-encodes or drops a part of it (its signature is its last part; a bundle
  that lost it, or any byte of it, is refused by the phone). `confirm.BundleKID(bundle)` names the phone's key, e.g. to
  show which phone holds a record. It names the bundle, with its form, in a confirmation.
- **The phone accepts only its own bundles.** Before it opens a bundle for a confirmation it verifies the signature
  with its own bundle key (`confirm.VerifyBundle`; `confirm.OpenBundle` does both). A bundle it did not sign (sealed
  by anyone else from the public agree key, which the hub holds, then unsigned or signed by another key) is refused,
  `failed`/`open`, before Face ID and before any trust step, and the person is warned. So nobody but the phone, not the
  hub and not a module, can make it re-seal or show values they chose (for example a login to an account of theirs).
- **A bundle is bound** to the hub, the module, the account, the person, the form and the device key, by the HPKE info
  and by the signature: values of two submissions, two forms, two people or two modules cannot be mixed, and the phone
  opens it only for that module, account and person, after Face ID: for a confirmation, or to prefill a form of that
  module that the person opened ([sealed prefill](#sealed-prefill)). What it does not bind is which record of that
  form a module stores it under, nor how fresh it is: two authentic bundles of the same person and form can be swapped
  by whoever stores them, so put what tells them apart into `expect` (a confirmation) and into the bound text (a
  prefill, which the phone compares in full).

A bundle lives as long as the phone's key: a new phone, an erased one, the device removed on the hub, or Face ID
enrolled again (the keys need the current set of enrolled faces) make it unopenable for good, and a confirmation that
names it ends `no_devices`/`key_gone`; ask the person to fill the form again. A person with two iPhones has each bundle
on the phone that sealed it.

### Sealed prefill

A module may offer, with the state of a form (`GET /hub/v1/forms/{form}`), the bundle it stores for the row being
edited, so that the person's iPhone opens it after one Face ID and shows the form with its fields sealed to the device
already filled: `contract.FormState.bundle`, `{"form": "<the form the bundle was sealed for>", "value": "<the bundle
string, byte for byte>"}`. No plaintext leaves the phone, and no new key, format or label is involved.

**What you promise by offering it.**
- The opened form has a field with `seal: device` and **no** `pins` field.
- The bundle is the one you store for the row the opener (`section`, `row`) names, and `form` is the form it was
  sealed for (e.g. an `add` form's bundle offered in an `edit` form).
- Your `values` for **every** `type: text` field of the opened form are **exactly** the text bound in that bundle (an
  absent or `""` value means "not bound"). Other field types are prefilled as before and are not part of the check.
- **Keep-when-empty:** a submission of that form without a `bundle` keeps the stored one. A submission with a bundle
  replaces it whole: you cannot merge into a bundle you cannot open. So a **partial** fill (only a new password, say)
  replaces the stored values whole, and the ones left empty are gone. Current apps send the device-sealed fields of an
  edit form all or none; older apps do not, so put a `help` line on the edit form that says it ("leave both empty to
  keep them; to replace them, fill in both"). Only apps that know `help` show it: the first released app predates it
  and shows no such line.
- Offer none when two of your rows could carry bundles with the same bound text (the phone could not tell them apart),
  and none for a row whose text was changed since its bundle was sealed (the phone would refuse it after a wasted Face
  ID).

**The hub** checks its shape only (`confirm.PrefillProblem`): the opened form takes a prefill, `form` is a form of your
manifest with a field sealed to the device, `value` is a bundle string (`confirm.ValidBundle`) with room for the text
your state prefills (`confirm.BundleHolds`). It passes it to the **app's session only**, next to `device`, as
`"bundle": {…}`; a browser's session never gets it. A bundle that breaks a rule is dropped, and the hub logs the rule
once per module and form, never the bundle. `hubctl module check` fails a module whose state offers such a bundle. The
hub never stores, logs, audits or echoes a bundle.

**The phone** (normative for any client; `confirm.Prefill` is the Go reference, and
[`docs/snippets/prefill-vector.json`](snippets/prefill-vector.json) its vectors) takes every input of the binding
from its own state: the hub of its session, the module whose form it called, the account and person of its session,
its own keys. Only `bundle.form` and `bundle.value` come from the answer.

- **Before Face ID** (no plaintext needed):
  - **A1.** Only the first read of a form sheet the person opened by a tap; never a re-read (after a refusal, a
    `key_expired`, a set-up step).
  - **A2.** The form is drawable and not weakened; **every field key is unique and of the key form**
    `^[a-z][a-z0-9_]{0,31}$` (ASCII, so byte equality and canonical equivalence agree); it has a field of `type: sealed`
    with `seal: device`, no field of another type names `seal: device`, and it has no `pins` field. Otherwise the bundle
    is ignored and the form is drawn as before (`none`). A form whose keys break the rule is not drawn at all ("Update
    the app"): with a key two fields share, a secret typed or opened into one would be sent under the other in the
    clear.
  - **A3.** `bundle.form` is a form id and `bundle.value` parses as a bundle, its 64-byte signature included
    (else `fail`).
  - **A4.** The key id is this phone's agree key. Another of the person's iPhones (an id in `device.agree`) is
    `other`; any other id is `gone`. Neither asks for Face ID.
  - **A5.** The signature verifies with this phone's **own** bundle key over the full binding (hub, module, account,
    person, `bundle.form`, key id, ciphertext): a bundle forged from the public agree key, or made for anything else,
    including a lying `bundle.form`, is `fail`.
- **Face ID**, once, with the app's own reason that names the hub's label of the module, never module text. It
  unlocks the agree key only, for exactly one opening (no signing key, nothing kept for later), and the context is
  invalidated after. A cancel is a fallback; a key that is gone is `gone`, and a form opening never deletes the device
  keys (that is left to a confirmation or to Settings).
- **After Face ID:**
  - **C1.** It opens with the same binding (else `fail`).
  - **C2.** Every sealed value is for a `type: sealed`, `seal: device` field of the opened form; a secret never lands in
    a field sealed elsewhere or sent in the clear (else `fail`). On save, no other field's value is sent under a key a
    device-sealed field uses, and no such key is bound as text.
  - **C3.** Every bound key is a `type: text` field of the opened form (else `mismatch`).
  - **C4.** For every `type: text` field of the opened form, the state's value equals the bound text **as bytes**
    (absent = `""`), never as canonically equivalent text (else `mismatch`).
  - **C5.** It fills the device-sealed fields and enters the prefilled mode; on save it seals a **fresh** bundle from
    the fields as they are, exactly as for an add. Every text shown next to an opened secret is then exactly the text
    that secret was sealed with, and a secret is only re-sealed next to text the person saw.
- **Fallbacks** are visible: the device-sealed fields are empty with an "unchanged" placeholder and one reason line
  (another iPhone, a key that is gone, a mismatch, a failure, a cancel). Leaving them all empty sends no bundle (keep).
  As soon as one of them has a value, all of them are required, because the new bundle replaces the old one whole. The
  same all-or-none holds in **every** mode of an edit form with two or more device-sealed fields, including one offered
  no bundle (the person cannot see what is stored).
- **In the prefilled mode** the opened form's schema is frozen (keys, types, `seal`, `autocomplete`, `pins`, the set of
  text fields): a re-read that differs wipes the opened values and falls back. Opened values are put back only after
  your refusal (422 `form_refused` that is not `key_expired`) with no re-read, never after a 400 or `device_required`.
  The submit is disabled while every device-sealed field is empty (an emptied sheet must not silently keep the old
  values; delete the row instead), and while an opened value is emptied while another has one (it would be dropped); a
  field the bundle held empty may stay empty.

**Masking: the phone decides, never the form.** Whether an opened value is drawn in the clear is the phone's call: it
keeps, per hub, module and field key, a record of every field it ever drew masked, which only grows. An opened value
is drawn in the clear only when the current form draws it in the clear **and** no read on this phone ever drew that key
masked; with no record it is masked. The record learns "masked" before "seen", and a key whose "masked" could not be
written is not "seen". A masked field shows no value to accessibility, offers no writing tools, and hides again
whenever the sealed card is covered. So once this phone has drawn a password masked, a form that a lying hub or module
serves with that field turned into a plain one cannot unmask it. This is trust on first use: the first reads after an
install or a sign-in trust the form, so a hub that lies from the very first read can keep a field "seen, never
masked".

**Lifetime: the background rule.** The opened values live in the sheet only, best effort (the platform's strings and
an input's undo history cannot be wiped exactly; a wipe re-creates the field). The sealed card is covered at once when
the app goes inactive or to the background, and while the screen is captured, a capture already running when the sheet
or the values appear included. Back from the background (or when the values landed while the app was there), a gate
holds the cover until a biometrics-only check passes (never the passcode); nothing else uncovers it meanwhile, neither
the scene's own return during the check nor the end of a capture, and a cancel or failure wipes the opened values and
leaves the card locked with an "open with Face ID" row (using only the first read's bundle, never by itself). The
values are wiped when the app sees the device lock, after 60 s in the background while the app still runs, and on the
return when 60 s or more passed, or when the device was locked and unlocked and the system told the app so
(`protectedDataDidBecomeAvailable`); a quick lock and unlock the app is not told about falls to the biometric gate
above, which still holds the cover. A suspended app runs nothing, so until
then the plaintext stays in its memory (never on screen: the cover stays). Every dismissal of the sheet wipes them (the
form's own copy of its first values too), before the sheet goes for ✕ and an answer, after its animation when the app
closes it by itself; a Face ID that ends after the sheet closed fills nothing. Text edits survive, and the submit waits
while the card is locked. When a text field with `autocomplete: url` differs from its opened value, a line under it
says the stored login and password will be used on that site.

**Compatibility.** Apps that predate it ignore `bundle` and show the form as before, and hubs that predate it drop it.
Keep-when-empty keeps the stored values while every device-sealed field stays empty, but a **partial fill replaces the
stored values whole**: an older app has no all-or-none, so on it a password typed alone replaces a stored login with a
password-only one. Your `help` line warns the users of apps that show it; the first released app predates `help`
and shows none, so nothing warns its users. What it cannot detect: a rollback to an older
authentic bundle of the same row, and a swap of two rows whose bound text is equal.

### Receivers and the envelope

A receiver is the module's own business: it holds a long-term **identity key** (ECDSA P-256) and makes a
**short-lived key** (P-256 key agreement) for each use, keeping its private part in memory only. The module gets the
identity key, the current short-lived key, its expiry, the nonce and the identity key's signature from the receiver
however it likes (e.g. its public sub-path) and puts them in `bundle.receiver`. After the person approves, the phone:

1. checks the short-lived key: a P-256 point, not expired, expiring at most an hour from now
   (`confirm.MaxReceiverKeyLife`), signed by `identity` over `ReceiverKeyStatement` for this hub, module, receiver id
   and nonce (`confirm.CheckReceiverKey`); otherwise `failed`/`receiver_key`;
2. **pins** the identity per (hub, module, receiver id), trust on first use. A receiver id it has not seen asks the
   person first, in a step of its own with Face ID: "Trust *name*? Fingerprint `YWKM KTLR HZN7 PWC2`"
   (`confirm.Fingerprint` of the identity key), which the person compares with what the receiver itself shows;
   declined, the result is `denied`/`untrusted`. A receiver id pinned with another identity key is refused,
   `failed`/`receiver_changed`, and the phone tells the person. A module that pairs a receiver again with a new
   identity key gives it a **new id**, so the person is asked again. The app lists the pinned receivers per module,
   with "Forget";
3. verifies the bundle's signature with its own bundle key and opens the bundle with the item's `acc`, `person` and
   `bundle.form` (`failed`/`open`; a bundle it did not sign is refused already before step 1), checks `expect`
   (`failed`/`mismatch`), builds the envelope, **signs it** with its device signing key and seals it to the
   short-lived key, signs its decision, and overwrites the plaintexts.

For `show`, steps 1 and 2 are skipped: the phone opens the bundle, checks `expect`, shows the values (under their
field keys, e.g. `password`: a confirmation carries no form labels, and the bundle holds only keys and values) for
`show` seconds behind a privacy screen, forgets them, and answers `approved` with no envelope.

The envelope's plaintext (`confirm.Envelope`), JSON padded with zero bytes to a multiple of 256, at most 4 KiB before
padding (`EnvelopeMaxPlain`; the envelope string is at most 6 KiB):

```json
{"v": 1, "confirm": "vault:lr_7", "request": "HoRxap7MV31ya5OVN6HkY2EnIG66J89SeYUEqpznUNY",
 "context": "{\"v\":1,\"req\":\"lr_7\",\"rcv\":\"rcv_mac_1\",\"exp\":1800000180}",
 "values": {"login": "alice@example.com", "password": "…"},
 "bound": {"alias": "example.com", "site": "https://login.example.com"},
 "approved_at": 1800000042123,
 "device_pub": "BAh25CH2-Vuv9y2_oJ4fPVXRT1h8cEoHF4DZhgtu4bHphZqvRGdfXMkZIDJsoQlW2pX3IoFc57UU1lU4lJ5d-x0",
 "sig": "PFlO6VU5icN2M3oNC8D5VoOvj0gOjEKC9fGcpzZE0vsiFXGbhC_irY432qZL6qRl-42cS_sfSgRJfcNpXhDVwg"}
```

`sig` is the phone's device signing key over `Envelope.Statement`: whoever knows the receiver's public short-lived key
(the module, the hub) can seal an envelope to it, but cannot sign one. The receiver opens it with
`confirm.OpenEnvelope(priv, envelope, hub, module, receiver, confirmID)`, which also verifies `sig` with `device_pub`;
it then checks `device_pub` against the device keys it pinned (the first one on first use, a later phone with the
person's explicit say), checks that `context` is what it asked for (not used before, not expired), uses the values
once, overwrites them and destroys the short-lived private key.

**A mint's envelope is marked.** The phone sets `"mint": true` on the envelope of a [mint](#minting-a-bundle), and
only there; it is part of what the phone signs, so neither the module nor the hub can add or remove it, while
`context` is the module's own text. An envelope opened from a stored bundle has no `mint` field (its statement is
exactly the one it had before the mark existed). A receiver that fills values differently depending on what the module
asked (e.g. a fresh password into a sign-up form, a stored one into a login form) **MUST** refuse an envelope whose
`context` asks for the mint's use (a sign-up) unless it carries `mint`, and an envelope with `mint` whose `context`
asks for the stored values' use (a login): the module's `context` alone never decides that stored values go where only
fresh ones may.

### Pairing a receiver

A module that pairs a receiver of its own (a daemon on the person's computer, say) can let the person's phone pin the
receiver's identity key **at the pairing**, so that no later confirmation asks "Trust *name*?". The receiver shows a
code: its identity key's fingerprint (`confirm.Fingerprint`, 16 characters of base32), as text and as a QR code; the
person scans or types it into a module form on the phone; the module writes a **trust confirmation**; the phone checks
the key against what the person entered, and one Face ID pins it.

**The form.** A `text` field of a module form may say (never a setup field; `contract.Validate`):

- `scan: qr` (`contract.ScanQR`): the iPhone app offers its camera next to the field and puts a scanned QR code's text
  into the field unchanged; the web app draws the plain field. Any form may use it.
- `pins: receiver` (`contract.PinsReceiver`), at most one field per form: the value is the fingerprint of a receiver
  being paired. When a POST of the form succeeds, the phone that sent it keeps the value, with spaces, dashes and line
  breaks dropped, in upper case, and a typed `0` read as `O` and `1` as `I` (the code is base32, A–Z and 2–7, so
  nothing is lost; Vault reads them the same way), for this hub and module for 10 minutes (`contract.PinsKeepSeconds`), also across
  the app's suspension (it is a public fingerprint, not a secret). The web app ignores `pins`.
  **A module never prefills a `pins` field.** The phone keeps only what the person scanned or typed on it, so a code
  the module (or anything between it and the phone) put there would make the check a rubber stamp. The hub drops a
  `values` entry for such a field from the form it serves and logs it once per module, form and field; the
  conformance suite (`hubctl module check`) fails a module whose form GET carries one.

```yaml
forms:
  pair:
    title: {en: Pair}
    fields:
      - {key: code, label: {en: Code from the computer}, type: text, required: true, scan: qr, pins: receiver}
```

**The item.** A confirmation with `trust` (`contract.ConfirmTrust`) and no `bundle`, `requires: device`:

| Field of `trust` | Rule |
|---|---|
| `id` | `^[A-Za-z0-9._:-]{1,64}$`: the module's own id of the receiver, as `bundle.receiver.id` |
| `name` | 1–40 characters, shown on the phone, as `bundle.receiver.name` |
| `identity` | the receiver's long-term ECDSA P-256 key, as `bundle.receiver.identity` |

```json
{
  "id": "vault:pair:rcv_2",
  "acc": "acc_abcdefgh234567ab",
  "person": "per_bcdefgh234567abc",
  "kind": "confirm",
  "title": "Pair macbook-pro?",
  "lines": ["Code: YWKM KTLR HZN7 PWC2", "For: Paseo"],
  "code": "YWKM",
  "requires": "device",
  "created_at": "2027-01-15T08:00:00Z",
  "expires_at": "2027-01-15T08:05:00Z",
  "trust": {"id": "rcv_2", "name": "macbook-pro",
            "identity": "BC_fj_Vw26lRt2GoZc42Gx-uy9jDsvO5vmw_naRLPcz8xFHuIWz1u31aXSkd140KBAmgJ5vkG8TQKW8QoVDuFq0"}
}
```

The hub delivers it only to the person's phones whose registration lists `trust` (PUSH.md, `confirm_features`); when
none does, it ends `no_devices`/`no_keys` at once. The web app lists it as one to approve on the iPhone, with the
receiver's name and fingerprint, and may only deny it. Its request hash covers the trust ([formats](#formats));
`pkg/contract/confirm/testdata/trust-vector.json` is its vector.

**On the phone.** The phone approves a trust confirmation only when a code the person entered itself matches the
receiver's key; nothing in the item or the form can switch that check off. With `fp` the fingerprint of `identity`,
normalized as the kept value is:

- a value kept for this hub and module **equals** `fp`: the sheet shows the title and lines with "Matches the code you
  entered"; Approve (Face ID) pins the receiver and uses the kept value up;
- values are kept for this module and **none equals** `fp`: the sheet warns "This is not the code you entered" and
  offers only Deny;
- **nothing is kept** (the form was sent from the web or another phone, the ten minutes ran out, or the form lost its
  `pins` field): the sheet asks for the code itself, to scan the QR code on the receiver's screen or type it, and
  enables Approve only when what was scanned or typed equals `fp`. There is no comparing by eye, and the sheet
  shows no fingerprint to compare.

The phone also remembers per hub, module and form that the form had a `pins` field, and treats a later read of that
form without it as an error, so a form that loses `pins` is not drawn.

**What a hostile hub can and cannot do.** The check runs on the phone, against a code the person scanned or typed on
it, so the party that serves the form and the confirmation (the hub, a module or an edge in front of them) can no
longer make the phone pin a key the person did not scan: it cannot drop `pins` to force a weaker sheet, prefill the
code field with a code of its own, fail the form's POST, or send a confirmation at another moment to find nothing
kept; each of these ends in a sheet that approves only on a match with a code the person enters. It cannot put its own
key where the receiver's is. What it still can do is hand the receiver **its own device key**: the module passes the
`device_pub` of `approved` to its receiver, which pins it, and a hub can sign the decision with a device key it
registered for the person. The phone's check binds the **receiver's** key to the pairing, not the phone's. A hub that
lies in this way can then fill accounts it controls through that receiver without a phone prompt, and the real phone's
later envelopes are refused by the receiver; no value of the person's is exposed, since the phone seals them only to
the key it pinned. A receiver that shows the fingerprint of the phone key it pinned lets the person compare it once
with the app's device list ([SECURITY.md](SECURITY.md)).

On approval the phone pins `identity` per (hub, module, `id`) in the same store as the receivers it trusted on first
use ([receivers](#receivers-and-the-envelope)): a later confirmation with a bundle for that receiver id and that
identity asks no trust step, one with another identity is `failed`/`receiver_changed` (so is a trust confirmation for
an id the phone pinned with another identity: pair again under a new id). It answers a signed decision with **no
envelope**; `confirm.VerifyAnswer` needs nothing new. `approved` carries `device_pub`, the phone's signing key: the
module may hand it to its receiver, which then pins the phone's key from the start (a later envelope signed by another
key is refused). `denied`, `failed`, `expired` and `no_devices` mean no pairing: drop the receiver.

### Minting a bundle

A confirmation with `mint` (`contract.ConfirmMint`) asks the phone to **create** sealed values instead of opening a
bundle: after Face ID the phone makes the `generate` values itself, seals them with the given `values` and the
`bound` texts as a new bundle of the module form `form` (exactly as if the person had submitted that form on the
phone: the same format, its own bundle key, its own key agreement key), returns that bundle in the result
(`confirm.bundle`) and, with a `receiver`, seals the same values and bound texts into an envelope as for a login,
**marked** `mint` ([receivers](#receivers-and-the-envelope)). Nothing in it is specific to one module: an assistant registers an account and the phone makes its password, a module
asks for a new door code, a fresh API secret.

| Field of `mint` | Rule (`confirm.CheckItem`; the error names the field, never a value) |
|---|---|
| (the item) | `requires: device`; no `bundle`, no `trust` |
| `form` | `^[a-z][a-z0-9_]{0,31}$`: a form of the manifest with a field sealed to the device |
| `values` | 0–8 entries (`ConfirmMaxMintValues`); keys `^[a-z][a-z0-9_]{0,31}$`; each 1–512 bytes of clean text (no control, format or line-separator character), not blank. Given values of fields sealed to the device; the phone shows each **in full** |
| `generate` | 1–2 entries (`ConfirmMaxGenerate`): field key → rule (`contract.GenerateRule`): `length` 8–64; `symbols` `none`, `basic` or `extended`; `min` 0–64; `max` 0 (none) or 8–64, at least `min`; `max_consecutive` 0 (none) to 9; `pattern` "" or at most 512 bytes of printable ASCII (the site's HTML `pattern`) |
| `bound` | 0–8 entries (`ConfirmMaxMintBound`): text field key → 1–512 bytes of clean text, bound into the bundle |
| keys | the keys of `values`, `generate` and `bound` are pairwise disjoint |
| `receiver` | optional: the rules of a bundle's `receiver` |
| `context` | with `receiver` only: at most 1024 bytes of printable ASCII, copied into the envelope |

When the hub takes the item it also checks it against the module's own forms (`confirm.CheckMintForms`; a failure is
`refused`/`invalid`): `form` is a form of the manifest with a field sealed to the device; every key of `values` and
`generate` is a field of that form with `type: sealed`, `seal: device`; no key of `values` is a field whose
`autocomplete` is `current-password` or `new-password` (a field the manifest marks as a password is only ever
generated, never given; the phone shows every given value in clear whatever the item says); every key of
`bound` is a `type: text` field of that form.

```json
{
  "id": "vault:lr_9", "acc": "acc_…", "person": "per_…", "kind": "confirm",
  "title": "Create a login on example.com?",
  "lines": ["Through: macbook-pro", "Agent: Shop helper"],
  "code": "5927", "requires": "device",
  "created_at": "2027-01-15T08:00:00Z", "expires_at": "2027-01-15T08:02:00Z",
  "mint": {
    "form": "add",
    "values": {"login": "alice@example.com"},
    "generate": {"password": {"length": 20, "symbols": "basic", "max": 32}},
    "bound": {"site": "https://example.com", "alias": "example.com"},
    "receiver": {"id": "rcv_mac_1", "name": "macbook-pro", "identity": "B…", "key": "B…", "key_exp": 1800000300,
                 "key_nonce": "lr_9", "key_sig": "…"},
    "context": "{\"v\":1,\"req\":\"lr_9\",\"mode\":\"signup\"}"
  }
}
```

**The generator** (`confirm.GenerateLength`, `confirm.Generate`; the phone and every Go client make values the same
way, [`docs/snippets/generate-vector.json`](snippets/generate-vector.json) has the vectors, `TestGenerateVector`):

- Alphabets, in this order: lower `a–z`, upper `A–Z`, digits `0–9`, and for `extended` the symbols `!#$%&*+-=?@^_`.
  `none` and `basic` draw from the 62 letters and digits, `extended` from all 75; `basic` puts a dash `-` at every
  seventh position but the last (`abcdef-GHijkl-mn0pqr`).
- Length: the floor is 12 characters (`GenerateFloor`), or the site's `max` when it is lower, never under 8:
  `max(8, min(12, max))`; `n` is `length` raised to `max(floor, min)` and cut to `max` (64 without one); `min` above
  `max` is `rules`. So a `length` under 12 becomes 12, or the site's maximum when that is lower (`length` 8 with `max`
  10 gives 10), and a module can shorten a value down to the floor, never choose it.
- Each character is a uniformly random byte below the largest multiple of the alphabet's size, modulo that size (no
  modulo bias). A candidate is kept when it has a lower case letter, an upper case letter and a digit (and a symbol for
  `extended`), no run of one character longer than `max_consecutive` (when set) and, when `pattern` is set, matches it
  whole (the phone: `NSRegularExpression` of `^(?:pattern)$`; a pattern it cannot compile is ignored, a Go client
  passes no check); after 1000 candidates (`GenerateMaxTries`) the phone gives up: `failed`/`rules`. The checks only
  reject uniform candidates, so an accepted value keeps all but a few bits of its entropy.

**The phone.** Before Face ID, with nothing made yet (each failure an unsigned answer): the item passes its own copy
of the rules above, else `failed`/`rules`; every rule has a length, else `failed`/`rules` ("This iPhone cannot make a
password that fits this site's rules."); a receiver's key and pin are checked as for a login (`receiver_key`,
`receiver_changed`, the trust step for a new one); the phone holds device keys for the hub. The sheet leads with the
phone's own facts "To save, sealed to this iPhone", above the module's title, lines and code: a `bound` web address
first (the site), then the other `bound` and the `values` entries in full (a zero-width joiner or non-joiner written
out), and each `generate` key as "N characters, made on this iPhone". A field is named by the form's label the phone
kept from reading the form, else plainly ("Website" for the site, else the key as a word). After one Face ID it
makes the values, seals the bundle of `form` to its own key agreement key for the item's `acc` and `person` (bound
texts without empty ones; over 2048 bytes is `failed`/`too_large`), with a receiver seals the envelope (with
`"mint": true`), signs the **v2 decision** (it covers the bundle, [formats](#formats)) and sends `{decision: approved, decided_at, device_key,
envelope?, bundle, sig}`. It keeps nothing, never shows a generated value, and a retry sends the same answer: one item
never makes a second password.

**The hub** routes a mint only to phones that registered `mint`, and takes an approval only with a `bundle` that has a
bundle's shape (`confirm.ValidBundle`), is sealed to the approving phone's own key agreement key and has room for the
`bound` texts (`confirm.BundleHolds`); no other answer may carry a `bundle` (400 `invalid`). It cannot open the
bundle nor verify its bundle-key signature; it keeps it with the result, never logs, audits or echoes it, and forgets it
with the envelope once you took the result.

**What a module does with it.** `confirm.VerifyAnswer` checks a mint's answer as any other (it knows the v2 decision,
and that a bundle belongs exactly to the approval of a mint). The signed decision covers the SHA-256 of the bundle
string and the request hash covers the hub, the module, `acc`, `person` and `form`, so a hub that swaps the bundle
breaks the signature; the phone binds the same values into the bundle itself and refuses it later if anything differs.
Store the bundle as you store a submission's bundle of `form`, byte for byte; `confirm.BundleKID(bundle)` names the
phone that holds it. A denial or failure of a mint is signed with the v2 decision too, when it is signed at all.

A Go client (a test stand, a fake phone) mints with `confirm.Generate`, `confirm.SealBundle`, `confirm.SealEnvelope`
of a `confirm.Envelope{…, Mint: true}` and `confirm.Sign` over
`confirm.Decision{…, Mint: true, Bundle: bundle}.Statement()`; `docs/snippets/confirm-vector.json` has a mint case (the
item, its request hash, the bundle, the envelope marked `mint`, the same envelope with the mark removed and the
phone's signature kept, which must not verify, and v2 decisions).

### Formats

| | |
|---|---|
| Public keys | P-256, base64url without padding of the uncompressed point (X9.63, 65 bytes; CryptoKit's `x963Representation`) |
| Signatures | ECDSA P-256 with SHA-256 of the message, `r ‖ s` (64 bytes; CryptoKit's `rawRepresentation`), base64url without padding |
| Encryption | HPKE (RFC 9180), mode base, DHKEM(P-256, HKDF-SHA256), HKDF-SHA256, AES-256-GCM (ids `0x0010`, `0x0001`, `0x0002`; CryptoKit's `HPKE.Ciphersuite.P256_SHA256_AES_GCM_256`, Go's `crypto/hpke`), single-shot, empty aad; the ciphertext is the encapsulated key (65 bytes) and the AEAD output |
| Key id (`kid`) | base64url of the first 16 bytes of SHA-256 of the key's 65 bytes (22 characters) |
| Fingerprint | the first 10 bytes of the same SHA-256 in base32 (RFC 4648, A–Z and 2–7, no padding), four groups of four with a space: `YWKM KTLR HZN7 PWC2` (`confirm.Fingerprint`) |
| Tuple | what is signed or bound: each field as a 4-byte big-endian length and its bytes; the first field names the format |
| Bundle | `dsealed.v2.<kid of the agree key>.<base64url ciphertext>.<base64url sig>`, at most 3072 characters; plaintext `{"v": 1, "values": {…}, "bound": {…}}` (at most 2048 bytes) padded with zero bytes to a multiple of 256; info `Tuple("fh-dsealed/v1", hub, module, acc, person, form, kid)`; `sig` (64 bytes, the phone's bundle key) over `Tuple("fh-dsealed-sig/v1", hub, module, acc, person, form, kid, SHA-256 of the ciphertext (32 bytes))` (`confirm.BundleStatement`) |
| Receiver key | `key_sig` over `Tuple("fh-receiver-key/v1", hub, module, receiver id, key (65 bytes), key_exp in decimal, key_nonce)` |
| Request hash | SHA-256 of `confirm.RequestTuple`: `Tuple("fh-confirm/v1", hub, module, acc, person, id, title, number of lines, each line, code, requires, created_at, expires_at, …)`, then `"0"` without a bundle, or `"1"`, form, value, number of expect entries, each key and value in byte order of the keys, context, show, then `"0"` without a receiver or `"1"`, its id, name, identity, key, key_exp, key_nonce, key_sig; an item with `trust` (never with a bundle) adds after the bundle's `"0"` the field `"trust"` and the trust's id, name and identity, an item without it adds nothing; an item with `mint` (never with a bundle or trust) adds after the bundle's `"0"` the field `"mint"`, form, the number of values and each key and value, the number of generate rules and each key, length, symbols, min, max, max_consecutive and pattern, the number of bound texts and each key and value (keys in byte order each time), context, then `"0"` without a receiver or `"1"` and its seven fields as above, an item without it adds nothing; strings exactly as the item carries them, numbers in decimal |
| Decision | `sig` over `Tuple("fh-confirm-decision/v1", request hash (32 bytes), state, reason, device_key, decided_at in decimal, SHA-256 of the envelope string or an empty field)`; for **every** decision of an item with `mint`: `Tuple("fh-confirm-decision/v2", the same six fields, SHA-256 of the bundle string or an empty field)` (`confirm.LabelDecisionV2`) |
| Envelope | `fhenv.v1.<kid of the receiver's short-lived key>.<base64url ciphertext>`, at most 6144 characters; info `Tuple("fh-envelope/v1", hub, module, receiver id, kid, confirmation id)`; its `sig` over `Tuple("fh-envelope-sig/v1", hub, module, receiver id, kid, confirmation id, request, context, number of values, each key and value in byte order of the keys, the same for bound, approved_at in decimal)`, and for a mint's envelope (`"mint": true`) one more field, `mint` |

`hub` is always the hub's public URL, the identity's `iss` (`$HUB_ISSUER`), and `module` its id.

## Module requests

A module that declares `requests: true` can ask the hub for an operation, such as a [live session](#live-sessions) or
a [worker](#workers), and get its result, without ever calling the hub. Every connection stays the hub's: it keeps one
long poll open to the module and posts each result back.

```
hub ──GET /hub/v1/requests?wait_s=25──▶ module    {"requests":[{"id":"r-…","op":"live.create","args":{…}}]}
hub ──POST /hub/v1/requests/{id}/result──▶ module {"status":201,"result":{…}}
```

- **The poll**, `GET /hub/v1/requests?wait_s=<s>` (scope `requests`), answers `contract.Requests`: at most 16
  requests (`contract.RequestsMaxBatch`), oldest first. With nothing to ask, the module holds the request open for up
  to `wait_s` seconds (at most 25, `contract.RequestsMaxWait`; `0` or absent: answer at once) and answers as soon as it
  has a request, or `{"requests":[]}` when the time is up. The hub asks again at once after every answer, keeps exactly
  one poll open per running module that declares `requests` (it starts within seconds of the module's start or swap),
  and backs off from 1 s to 30 s while the module does not answer.
- **A request** (`contract.Request`): `id`, `^r-[0-9a-f]{16}$`, random, made by the module and unique per module;
  `op`, the operation (e.g. `live.create`); `args`, an optional JSON object of at most 64 KiB
  (`contract.RequestMaxArgs`). The hub drops a request whose id is not of that form: it could not answer it.
- **The result**, `POST /hub/v1/requests/{id}/result` (scope `requests`, body `contract.RequestResult`): `status`,
  and apart from it `error` and `result`, exactly the HTTP status, error code and body the op's definition gives.
  Answer 2xx, also for an id you no longer know. The hub posts a result again 3 times with backoff after a failed post,
  then drops it.
- **The identity** of both calls has `clt` `hub`, `scp` `requests` and no `acc`, `sub`, `name`, `role` or `app`. The
  module that asks is always the module the hub polled, never a value of the request: an account and a person named in
  `args` pass the op's own checks.
- **An op runs once per id.** The hub remembers a request id for 10 minutes (`contract.RequestRememberSeconds`): the
  same id again gets the stored result again, or nothing while the first run is still going. So hand out a request
  that got no result again after a while (15 s, `requests.DefaultResendAfter`): a poll answer the hub never read loses
  nothing. The hub keeps these ids in memory only, so **every op is idempotent by the request id** besides: the same
  id after a restart of the hub gets the effect of the first run, never a second one (`live.create` answers the
  session it made for the id; `workers.create` removes the worker the id made before and starts a new one, whose
  token it can answer). Keep the id and the args of a request together, and make a new id for a new request: an id
  that comes again with another op gets nothing (your timeout ends that call), and keeps its first op's result.
- **Your timeout.** Keep an unanswered request until its result comes or 60 s pass (`contract.RequestTimeoutSeconds`),
  then fail the call yourself as `unavailable`.
- **Limits** per module: 32 requests run at once (`contract.RequestsMaxInFlight`; the hub does not poll a module that
  has 32 running) and 20 are taken a second (`contract.RequestsPerSecond`). Every request of an answer counts against
  the 20, a repeat, a malformed one and a refused one too; past either limit a new request is answered
  429 `rate_limited`, and the hub polls the module again only once its bucket has refilled (about a second), so keep
  your queue and hand the rest out then. A result the hub has posted goes out again, for the same id handed out
  again, at most once per 15 s (`contract.RequestResendSeconds`); at most 32 of your results are being posted at
  once (past that a result waits until you hand its request out again).

Errors of the channel itself (`error`), besides each op's own:

| `status` | `error` | When |
|---|---|---|
| 400 | `unknown_op` | the hub has no such op |
| 400 | `invalid` | `args` that are not one JSON object, or longer than 64 KiB |
| 429 | `rate_limited` | past the module's rate, or its requests in flight |
| 500 | `internal` | the hub failed while it ran the op |
| 503 | `unavailable` | the hub cannot run it now (it could not read the module's manifest) |

The ops of the hub: `live.create` and `live.delete` ([live sessions](#live-sessions)), `workers.create`,
`workers.list` and `workers.delete` ([workers](#workers)).

In Go, [`pkg/contract/requests`](../pkg/contract/requests/requests.go) serves both endpoints and gives `Do`:

```go
rq := requests.New()
rq.Register(mux, v) // GET /hub/v1/requests and POST /hub/v1/requests/{id}/result, scope requests
res, err := rq.Do(ctx, contract.OpLiveCreate, contract.LiveCreate{Account: claims.Account, Person: claims.Subject,
	TTL: 900, Title: "Shop: captcha"})
// err: requests.ErrUnavailable after 60 s without a result. A refusal is a result: res.OK(), res.Error.
var created contract.LiveCreated
_ = requests.Decode(res, &created)
```

[`docs/snippets/requests.py`](snippets/requests.py) and [`docs/snippets/requests.rb`](snippets/requests.rb) are the
same queue in Python and Ruby (standard library only), each with a self-test against
[`docs/snippets/requests-vector.json`](snippets/requests-vector.json), which a test of `pkg/contract` keeps equal to the
Go types.

## Usage

A module that declares `usage: true` tells the hub how much of its storage each family takes, for the superadmin's
«Ресурсы» page (the disk by family). Without it the page lists the module as not reporting, and the hub never asks.

```
hub ──GET /hub/v1/usage──▶ module    {"accounts":[{"account":"acc_…","bytes":1200000}],"shared":4096}
```

- **The answer**, `contract.Usage`: `accounts`, a list (never `null`; `[]` when you keep nothing for anyone) of each
  account you keep data for, once, with the bytes you keep for it: its share of your database (e.g. MongoDB's
  `$bsonSize` of its documents summed by the account field, or the engine's own size of a per-account table or
  database) plus its files under `/data`; `shared`, the bytes that belong to no account (indexes, caches, the
  database's own files). Sizes only, never names, counts of items or content. Bytes are whole numbers, never negative.
- **The identity** has `clt` `hub`, `scp` `usage` and no `acc`, `sub`, `name`, `role` or `app`: like the outbox and
  the request channel, the call is about the module as a whole. In Go, `v.Middleware(contract.ScopeUsage)` guards it.
- **Cheap and bounded.** The hub asks at most every 10 minutes, and only while the superadmin looks at the disk; it
  waits 10 s for the answer and reads at most 1 MiB of it. Count from what you have (sizes your database already
  keeps) and cache your answer for a few minutes, so one request never scans everything.
- **How the hub uses it.** A family's figure is the sum of its accounts' bytes over the reporting modules. Your
  database's and files' bytes on disk that no account claims (as the deployer measures them) count as shared, and so
  do the bytes of an account the hub no longer has. An answer whose total is more than your database and files take
  on disk is scaled down to that, and negative bytes count as none. A module whose last answer failed is listed as
  not reporting until it answers again (the hub tries again after a minute).

## Live sessions

A live session streams a module's screen, one JPEG frame after another, to **one person's** viewer (the hub's web
page or the iPhone app), and sends that person's pointer, keys and text back: a person solves a captcha or types a code
in a browser the module drives. The hub authenticates the viewer, relays the messages unchanged (it sends one of its
own first, below) and enforces the limits below; it never reads a frame or an input. The wire types are
`pkg/contract`'s `Live…` (`live.go`).

```
module ──request live.create──▶ hub      {"session":"l-…","expires_at":"…","path":"/live/<module>/<session>"}
module ──outbox: an alert with "live"──▶ hub ──push──▶ the person's phone
viewer ══WebSocket, signed in══▶ hub /api/account/modules/<module>/live/<session>
hub ══WebSocket, X-Hub-Identity (scp live)══▶ module /hub/v1/live/<session>
```

**Start and end**, over the [request channel](#module-requests) (`requests: true`):

- `live.create`, args `contract.LiveCreate`
  `{"account":"acc_…","person":"per_…","ttl_s":900,"title":"Shop: captcha"}` → 201 `contract.LiveCreated`
  `{"session":"l-<16 hex>","expires_at":"<RFC 3339>","path":"/live/<module>/<session>"}`. `ttl_s` is 1–3600 (`0` or
  absent: 900); `title` at most 100 characters, control characters cleaned out. The session is bound to that person of
  that account: only they can open it. It is idempotent by the request's id: the same request again (after a restart
  of the hub, whose memory of ids is gone) answers the session it made, as it was (its `expires_at` past too), never a
  second one. Errors:
  - 400 `invalid`: args that break these rules, or a request id that made a session for another account or person;
  - 403 `no_access`: the person is no active member of the account, the module is off for it, or the owner left the
    person out of the module;
  - 429 `too_many` with `{"limit":4}` (4 open sessions of the module for the person) or `{"limit":64}` (64 of the
    module);
  - 503 `unavailable`.
- `live.delete`, args `contract.LiveDelete` `{"session":"l-…"}` → 204, also for a session that is unknown, over, or
  another module's (which stays as it is). The session ends, and its viewer is closed with 4000.
- A session ends by itself at its `expires_at`; its viewer is closed with 4001. The hub keeps sessions in its
  database: a restart of the hub loses none (their viewers connect again).

**Tell the person**: an [alert](#notifications) item may carry `"live": {"session": "l-…"}`, a session of the same
module for the same person (and then no `url`). A tap on the push opens the session's viewer. In your
[tab](#actions-the-apps-run), an action with `"live": "l-…"` opens it too, and so does an action's answer that names
one (`live`), e.g. for a screen the person asks for. The viewer is the hub's web page `/live/<module>/<session>`,
outside the tab's shell, or the iPhone app's own; discovery says `"live": true` on a hub that serves them.

**The viewer** opens `GET /api/account/modules/{id}/live/{session}` with a WebSocket upgrade, signed in as for every
account route: the browser's session cookie, from the hub's own pages (an `Origin` must be the hub's public URL and a
`Sec-Fetch-Site` `same-origin`), or the app's `Authorization: Session <token>`. Refused before the upgrade: 401
`no_session`, 403 `forbidden` (another origin), 426 `upgrade_required` (a plain GET), 429 `rate_limited` (30 connects a
minute per person, burst 10). After the upgrade a refusal is a close code, so a viewer can tell them apart: 4004 for a
session that is not this person's (unknown, another person's, another family's, another module's), 4001 when it is
over, 4003 when the module is off or hidden for the family or the person is left out, 4009 when the module does not run
or cannot be reached. **One viewer per session**: a new one closes the old one with 4002. The viewer's sign-in and access
are checked again every minute, and at once when the owner leaves people out of the module or the person is erased:
once they no longer hold (signed out, disabled, removed, the module off, the person left out), the viewer is closed
with 4003. The hub pings the viewer every 25 s.

**Your WebSocket.** For each viewer the hub opens `GET /hub/v1/live/{session}` to your HTTP port, a WebSocket upgrade
with the usual identity: `clt` `hub`, `scp` `live`, `acc`, `sub`, `name` and `role` of the viewer (the session's person),
`htm` `GET`, `htu` `/hub/v1/live/<session>`, `bh` of the empty body (`v.Middleware(contract.ScopeLive)`). Check that you
made `{session}` for that `acc` and `sub`, else answer 404 before the upgrade (the hub closes the viewer with 4004).
Then send a `meta` and a `state`, and frames. The hub closes your WebSocket when the viewer leaves (1000), is replaced,
the session ends or a limit is broken. Your normal close (1000, or 4000) ends the viewer with 4000; any other end of the
connection with 4009. End a session with `live.delete` (or let it expire), not by closing the WebSocket: the viewer
could connect again.

**Messages.** Hub → viewer, first (since v1.18.0): `{"t":"session","title":"…"}` (`contract.LiveSessionInfo`), the
`title` you gave `live.create` as the hub stored it, cleaned (`""` without one), before anything of yours. The viewers
draw it as plain text in their words card, with no words of their own around it: write whose words they are into
the title yourself, as for the [attention card](#the-attention-card) ("Your assistant says: “…”" for a hand-off;
"You opened the screen: your assistant waits until you close it." for a screen the person opened). A session meant to
start in watch (below) has an empty title: the viewers' own watch strip says what is happening, and the words card
stays empty (it keeps its place).

Module → viewer:

- binary: byte 0 is the type, `0x01` (`contract.LiveFrame`): one full JPEG frame in bytes 1…, at most 4096 pixels a
  side (`contract.LiveMaxFrameSide`) by its frame header (SOF). The hub drops a frame past that, or one that is no
  JPEG with a frame header before its scan, before any viewer decodes it;
- text JSON: `{"t":"meta","w":1280,"h":800,"title":"…","url":"…"}` on connect and on every change, and
  `{"t":"state","state":"live|waiting|watching|done|ended","reason":"…"}`. `watching` is the view-only state of
  watch (below).
- `{"t":"focus","editable":true,"kind":"email","mode":"email","enter":"next","otp":false,"x":0.19,"y":0.27,"w":0.28,"h":0.05}`
  and `{"t":"focus","editable":false}` (`contract.LiveFocus`, optional, since v1.19.0): the page's focused field, so a
  phone's viewer raises its keyboard with matching traits and keeps the field above it, and lowers it on the blur.
  Send it on a change only (after the person's pointer up, key or text, and on your own check every ~500 ms while the
  person controls: a page may move the focus itself), and never in watch. `kind` is `text`, `email`, `password`,
  `number`, `tel`, `url`, `search`, `textarea` or `other` (contenteditable, a custom widget; a viewer reads an unknown
  kind as `other`); `mode` the field's `inputmode`, `enter` its `enterkeyhint`, `otp` an
  `autocomplete="one-time-code"`; `x`, `y`, `w`, `h` its rectangle normalised 0..1 over the frame. **Never the field's
  value, nor its length.** The viewer then types live: each character as `text`, Backspace, Enter and Tab as `key`
  (down, then up), a paste or an SMS code as one `text`. Viewers that predate it ignore it.
- The `reason` of a `state` is a token, not text. The viewers know these and show their own words for them:

  | `state` | `reason` | Meaning |
  |---|---|---|
  | `ended` | `idle` | you ended the screen because nobody used it (no input of the person's for a while) |
  | `live` | `handoff` | you switched a screen in watch to control because you need the person (a hand-off) |
  | `live`, `waiting`, `watching` | `memory` | what is behind the screen restarted because a page used too much memory; the screen goes on |
  | `live`, `waiting`, `watching` | `crash` | what is behind the screen restarted after a crash; the screen goes on |

  Send `memory` or `crash` once, with the screen's current state, to the viewer that is open when it happens or to the
  next one: the viewers show a line until the person acts or the next `state` comes. Any other reason, or none, gets
  the viewers' usual text: for `ended`, the text for a screen the module closed; for the others, none. Viewers older
  than a token show nothing for it. The viewers never show the string you send: a new reason needs a contract change and new viewers. This
  `idle` is not the hub's own 4008 `idle` close (two minutes without a frame or input; the session lives on).
- `{"t":"tap","x":0.42,"y":0.31,"by":"agent"}` (`contract.LiveTap`, optional): where **your agent** clicked, as
  fractions of the frame (0..1), sent at the click. The viewers draw a ripple of their own colour for the agent there.
  The person's own taps are drawn by the viewer and never echoed: send none for them.
- `{"t":"notice","code":"…","n":150,"of":3000}` (`contract.LiveNotice`, optional): a calm result line of the person's
  `paste` or `navigate` (below). The codes the viewers know, each shown in their own words:

  | `code` | When |
  |---|---|
  | `address_refused` | a `navigate` your rules refused; the page stays as it was |
  | `navigate_failed` | a `navigate` that failed for another reason: the page did not open (a network error, a timeout) |
  | `nothing_focused` | a `paste` with no editable field focused |
  | `paste_partial` | only `n` of the `of` characters of a `paste` went in |
  | `paste_done` | all `n` characters went in (viewers may stay silent) |

  Viewers ignore an unknown code.
- A text message must be exactly one JSON object in valid UTF-8, with nothing around it but JSON's own white space:
  the hub drops one with a byte-order mark, a comment, trailing data, another JSON value or no JSON at all, so every
  viewer reads what the hub checked or nothing.
- The type `session` is the hub's: a text message of yours whose top-level `t` is `session` (as JSON reads it, escapes
  resolved), or that carries `t` more than once, is dropped. The hub reads nothing else of your messages.

Viewer → module, text JSON only:

- `{"t":"pointer","phase":"down|move|up","x":0.53,"y":0.21,"button":"left|right"}`: x and y normalised 0..1 over the
  frame;
- `{"t":"wheel","x":0.5,"y":0.5,"dx":0,"dy":120}`: a delta of 100 (`contract.LiveWheelNotch`) is one notch of a real
  wheel. A viewer's scroll control sends one notch per message at a human cadence (2 to 24 a second, each interval
  jittered), never a burst; scroll the page by as many notches as the delta holds, carrying the remainder, with your
  own notches tens of milliseconds apart;
- `{"t":"key","phase":"down|up","key":"Enter","code":"Enter","mods":["shift","ctrl","alt","meta"]}`;
- `{"t":"text","text":"…"}`: at most 4 KiB (`contract.LiveMaxTextInput`, yours to enforce), typed as it is;
- `{"t":"done"}`: the person is finished (the captcha solved, the code typed, paid);
- `{"t":"take"}`: the person wants control of a screen in watch (below);
- `{"t":"hello","w":390,"h":844,"scale":3}`: the viewer's size, so you may adapt the quality; optional;
- `{"t":"paste","text":"…","part":1,"parts":1}` (`contract.LivePaste`, optional): the person's clipboard text, at
  most 20 000 characters in all (`contract.LivePasteMax`, yours to enforce). A long one comes in **parts**, split on
  character boundaries, each at most 6000 bytes of UTF-8 (`contract.LivePastePartBytes`; text that JSON escapes goes
  in smaller parts, so every message stays within the hub's 8 KiB), sent in order as `part` 1…`parts`; a short paste
  is `part` 1 of 1 (both absent count as 1 of 1). Insert each part **at once** at the caret of the page's focused field
  as it arrives, one atomic insert per part (never typed key by key), and after the last part answer `notice`
  `paste_done` or `paste_partial` with `n` (characters inserted) and `of` (characters of all the parts); with no
  editable field focused, `nothing_focused`, once per paste;
- `{"t":"navigate","url":"…"}` (`contract.LiveNavigate`, optional): load the address in the active tab through exactly
  the rules of your agent's own navigation (scheme, refused hosts, routing); a bare host such as `4pda.to` gets
  `https://`. A refusal answers `notice` `address_refused`;
- `{"t":"reload"}` (`contract.LiveReload`, optional): reload the active tab.

`paste`, `navigate` and `reload` come only while the person controls the screen (`live`, never `watching`): ignore
them otherwise. Like `tap` and `notice` they are optional and additive: a viewer or a module that predates them
ignores a type it does not know, and the hub relays them as every other message (only `session` is the hub's), so
they need no hub of their own.

Take an input as the person's own and nothing more: check it, and never let it name another session, page or person.
The hub relays `take` like every other message of the viewer: the same size and rate limits, no filtering of its own.

**Watch.** A screen has two modes. In **control** (a hand-off, or a screen the person took over) the person's input
goes to the page and `done` hands it back. In **watch** the person only looks: your own work on the page goes on, and
they see every step live. Watch is optional; a module that never sends `watching` keeps today's behaviour.

- **`watching`.** `{"t":"state","state":"watching"}` makes the screen view-only. The viewers then draw a strip of the
  hub's own words with a «take control» button, keep drawing your frames, put no focus ring on the frame and send no
  `pointer`, `wheel`, `key` or `text`. Drop any such input that reaches you while watching all the same.
- **`take`.** The viewer's `{"t":"take"}` asks for control. If you support it, pause your own work on the page as for a
  screen the person opened, then send `state` `live`; the viewers switch to control when `live` arrives. If you don't,
  ignore it.
- **`done` on a screen that started in watch** hands the page back to your work: send `watching` again, and the
  viewer stays open in watch. On a screen that started in control (a hand-off), `done` works as above.
- **A hand-off while watching.** Switch the same session into control and send
  `{"t":"state","state":"live","reason":"handoff"}`. The viewers show control with a line of the hub's own that the
  assistant needs the person; your own words reach them as for any hand-off, through the push and the
  [attention card](#the-attention-card).
- **Keep-alive.** While `watching`, send your latest frame again at least every 60 s, even when the page does not
  change: the hub closes a viewer after 120 s without a frame and without input (`LiveIdleSeconds`), and a person who
  only watches sends no input.
- **The title** of a session that starts in watch is empty (`live.create` without `title`), see the hub's first
  message above; screens that start in control keep their titles.

Unknown states and reasons keep the viewers' behaviour of before.

**Limits**, enforced by the hub (constants of `pkg/contract`):

| Limit | Value | Past it |
|---|---|---|
| a binary message, module → viewer | 512 KiB with its type byte (`LiveMaxBinary`) | both closed with 4008 |
| a text message, module → viewer | 8 KiB (`LiveMaxText`) | both closed with 4008 |
| a text message, viewer → module | 8 KiB (`LiveMaxText`) | the viewer closed with 4008; your WebSocket closed with 1000 |
| a binary message, viewer → module | none is allowed | the viewer closed with 4008; your WebSocket closed with 1000 |
| frames, module → viewer | 20 a second, burst 20 (`LiveMaxFPS`) | the frame is dropped |
| text messages, module → viewer | 50 a second averaged over 5 s (`LiveMaxTextPerSecond`) | the message is dropped |
| bytes, module → viewer | 2 MiB a second averaged over 5 s (`LiveMaxBytesPerSecond`) | the message is dropped |
| input, viewer → module | 60 messages a second, burst 60 (`LiveMaxInputPerSecond`) | the message is dropped |
| a flood | more than twice a rate's allowance refused within 5 s | closed with 4008 |
| idle | 120 s without a frame and without input (`LiveIdleSeconds`) | the viewer closed with 4008 `idle`; the session lives on |
| a session's life | its `expires_at`, at most 1 h | the viewer closed with 4001 |
| viewers | 1 per session | the old one closed with 4002 |
| open sessions | 4 of a module per person, 64 per module | `live.create` 429 `too_many` |

Pace your frames (15 a second is plenty) and adapt the JPEG quality to the byte rate: a frame past a rate is dropped,
not queued.

**Close codes** of the viewer's WebSocket:

| Code | Meaning |
|---|---|
| 4000 | ended by the module (`live.delete`, or its WebSocket closed normally); also a viewer of the person's own session that comes after its `live.delete` (the hub remembers it in memory until its `expires_at`) |
| 4001 | expired |
| 4002 | replaced by another viewer |
| 4003 | access ended |
| 4004 | unknown session (none, another person's, another module's, or ended before the hub last started): a viewer never says it is someone else's |
| 4008 | limits exceeded (reason `idle` after 120 s without a frame or input; the session lives on) |
| 4009 | module unavailable |
| 1001 | the hub stops |

A test viewer, for checks by hand and the e2e tests, is in `internal/live/livetest` (`go run
./internal/live/livetest/cmd/livetest`): it signs a test person in with a passkey of its own, connects to a session,
saves frames and sends input. It is no part of the hub.

## Tabs

A module that declares `tab` gets a tab of its own in the hub's web app and in the official iPhone app, before the
hub's own tabs, for everyone who sees the module among the family's services (switched on, and visible to the
family). The tab shows a document the module writes for the person who opens it; the hub draws it with its own
components, in the hub's look, on both. The module describes, the hub draws: no HTML, no script, no images but emoji.

- `GET /hub/v1/tab` (scope `tab`, `clt` `hub`, `acc`, `sub`, `name` and `role` of the person who looks) answers a
  `contract.TabDocument`, at most 256 KiB. `Accept-Language` carries one language tag, the language the person reads
  the hub in: write the texts in it, or in English. The hub asks when the person opens the tab, pulls to refresh,
  comes back to it, or `refresh_after` seconds later while it is on screen, and ahead of that: when an app starts or comes
  back to the front it reads the tabs the person has, so that each is whole when it is opened. So a read does not mean that
  the person looked: it has no side effect (marks nothing as seen). A person's reads are limited to 60 a minute (burst
  20); past that the hub answers its own 429 and does not ask you.
- `POST /hub/v1/tab/action` (scope `tab`, the same identity and `Accept-Language`, body `contract.TabActionRequest`) runs an action of a
  row of that document, as the person chose it, or an action of the whole document: then `section` and `row` are
  both `""` (`contract.ValidTabActionRequest` is the shape the hub lets through). The hub checks only the shape of the three ids and does not bind
  them to the document the person was shown, so **authorize every action yourself**: check that the row and the
  action still exist for that person (`acc`, `sub`) and that the person may do it, as you would for a tool call. Then
  answer 200 `contract.TabActionResult` (the document as it is now, an optional short `toast`, and an optional
  [`confirm`](#a-confirmation-in-place)), or a 4xx with
  `{"error":"<code>","message":"<a sentence for the person>"}`, whose `message` the hub shows.
- `GET /hub/v1/tab/page?section=<id>&row=<id>` (scope `tab`, the same identity and `Accept-Language`) answers the
  [page of a row](#row-pages) that says `page: true`.
- Answer within 10 s. A module that is down, slow or breaks a rule of the document gets the hub's error state in the
  tab, never a half-drawn one. A tab that is on show already stays as it was: the next good answer replaces it, or the
  hub's word that this person may not see it any more.

**The document** (`contract.TabDocument`, version 1): a large `title` (default: the tab's label, and [nothing
else](#what-stays-still)), `sections`, each with
an optional `title` and `footer` and its `rows`; `empty`, the empty state; `refresh_after`, 15–3600 seconds or `0`. A
row has a `title`, and optionally a `subtitle` (a second line), a `detail` (short trailing text, e.g. "in 2 h"), one
`emoji` before the title, a `badge` (`text` up to 24 characters, `tone` `neutral`, `accent`, `success`, `warning` or
`danger`), `people` and `page` ([people on a row](#people-on-a-row), [row pages](#row-pages)), a `url` (`https://` only: a tap shows its host and opens it once the person confirms) and up to 4 `actions`
(`id`, `title` up to 24 characters, `style` `default` or `destructive`, `confirm`, a question asked first, `form`,
below, and `icon`, one of `contract.TabIcons`, which the apps draw in menus, swipes and page buttons). A row may also
carry a [`lead`](#leads) and a [`tap`](#a-rows-tap), and a section a [`preview`](#previews-and-section-pages). The
document may carry `actions` of its own, below.

In the list a row draws its `emoji` or its `lead` in a column of its own (when any row of the section has one, so the
texts align), its `title` over at most two lines, and under it a meta line: the `detail` first, then the `subtitle`
(grey), then the `badge`, and the row's `people` at the trailing edge. There is no visible "⋯" on a row: its actions
are a swipe (iPhone), a context menu or a long press, and the buttons of its page; a row with actions and no page, no
`url` and no `tap` that is its only action keeps a quiet grey "⋯" at the trailing edge so that its actions stay
findable. A row with a page shows no chevron, the whole row is tappable; a row with a `url` and no page behaves as
before.

### Leads

A row and a page may carry a `lead` (`contract.TabLead`), drawn in the leading slot instead of the `emoji`: exactly one
of

- `symbol`, a name of `contract.TabIcons`, drawn in its `tone` (one of the badge's tones; empty: neutral). A name
  marked `status: true` in [`docs/snippets/tab-icons.json`](snippets/tab-icons.json) (`done`, `failed`, `skipped`,
  `attention`, `waiting`) is drawn bare and filled; any other on a neutral tile;
- `monogram`, 1–2 letters or digits (each with its combining marks; no space, punctuation or emoji), which the apps
  upper-case and draw on a tile tinted in `contract.PeoplePalette[PersonColorIndex(key)]` (the palette's `light` /
  `dark`), where `key` (at most 128 characters) defaults to the row's id.

`tone` `accent` on the lead of a row with a `tap` makes an *action row*: its title is drawn in the accent colour, like
the "Add…" rows of the system's settings. A row may carry both `emoji` and `lead`: an app that predates leads draws the
emoji, one that knows them draws the lead and ignores the emoji. A hub that predates leads ignores them too; one that
knows them refuses a lead with neither or both of `symbol` and `monogram` (`contract.TabRuleLead`), an unknown symbol
(`TabRuleIcon`), a bad tone (`TabRuleTone`) or a long key (`TabRuleLength`).

### Previews and section pages

A section's `preview`, 0–500 (`contract.TabRulePreview` otherwise), asks the apps to draw only its first `preview`
rows and then a row "Show all (N)", N being all its rows, when the section has more than `preview + 1` rows; `0`, or a
section that short, draws every row. "Show all" opens the **section page**: the section's title, a search field that
filters the rows on the device by title, subtitle and detail, every row with its actions and pages, and the footer.
It reads the same document, so refreshes and actions apply. On the web it is the route
`/tab/{module}/section/{section}`. Apps that predate previews draw every row.

### A row's tap

A row's `tap` names one of its own `actions` (`contract.TabRuleTap` otherwise): a tap on the row runs it, its form
opening or its `confirm` asked first, as from the menu. A row with `tap` has neither `page` nor `url`
(`TabRuleTap`). The swipe and the context menu stay; a row whose only action is its `tap` shows no "⋯". Apps that
predate taps keep the action in the row's menu.

### The attention card

A document may carry one `attention` (`contract.TabAttention`): something that waits for the person. The apps draw it
above the sections, under a header of the hub's own ("Waiting for you"), as one card: the tone's status glyph, the
`title` (up to 3 lines), the `subtitle` (wrapped, never cut) and a full-width tinted button, the `action`.

```json
"attention": {"title": "Solve the captcha on shop.example.net and tap “Done”", "subtitle": "Your assistant's request · since 12:18",
  "tone": "warning", "action": {"id": "screen", "title": "Open browser screen", "icon": "screen", "live": "l-0123456789abcdef"}}
```

- `title`: required, at most 200 characters; `subtitle`: at most 300; `tone`: `warning` (also when empty) or `danger`
  (`TabRuleTone` otherwise).
- `action`: required, an action of any kind (posted, a `form`, or one of the [kinds the apps run](#actions-the-apps-run)),
  its `title` the button's label (at most 24 characters), without a `style` (`TabRuleStyle`). A posted one goes to
  `POST /hub/v1/tab/action` as a document action, with `section` and `row` `""`: its `id` must differ from those of
  the document's `actions` (`TabRuleDuplicate`).
- **Whose words.** When the title quotes words that are not yours (an assistant's request), the subtitle MUST say
  whose they are ("Your assistant's request · since 12:18"): the hub draws them as your document's, never as its own,
  and cannot tell them apart. Conformance warns of an attention card without a subtitle.
- Hubs and apps that predate it show none: keep its action reachable another way too (e.g. in a row's menu).

### Actions the apps run

Besides being posted or opening a `form`, an action (of a row, of the document, of a page, or the attention's) may be
one the hub's apps run themselves, with no request to you:

| Field | Rule | A tap |
|---|---|---|
| `copy` | 1–2048 characters | copies the text and says "Copied" |
| `url` | the rules of a row's `url` | opens the link, as a row's `url` |
| `live` | a [live session](#live-sessions) id of your module, `^l-[0-9a-f]{16}$` | opens the session's viewer |
| `export` | an [export](#exports) of your manifest (row, page and document actions) | the iPhone app moves the credentials to another app on the phone |

An action has at most one of `form`, `copy`, `url`, `live` and `export`, and with `copy`, `url`, `live` or `export`
no `confirm` (`contract.TabRuleKind`; a bad `url` is `TabRuleURL`, a long or empty `copy` `TabRuleLength`, an
`export` that is no id or not declared `TabRuleExport`). A link to your own
[public sub-path](#app-api-httpapi) on the hub (`https://<hub>/api/<id>/public/…`) opens at once; any other shows its host
first. An app that predates these kinds shows a plain action and posts it: refuse that with a `message` that asks the
person to update the app, as for forms.

The answer of a posted action or a form may name a live session the action just made, `live` (the same pattern,
`TabRuleKind` otherwise): the apps open its viewer instead of showing the `toast`, which you keep for apps that predate
it. The hub checks only the id's shape; the viewer's connection checks the session.

### Section search and phone variants

A section's `search` puts a magnifier in its header that opens the [section page](#previews-and-section-pages) with
its search focused: `true` (the hub's placeholder) or a placeholder of at most 40 characters (`TabRuleLength`); `false`,
`""` or none: no magnifier. Any other JSON type is `TabRuleJSON`. While a filter is on, the page says how many rows
match in place of the footer.

Some texts read differently on a phone, where a person cannot scan their own screen. A section's `phone` holds a
`footer` (at most 500 characters) and a `steps` block's `phone` its `steps`, which replace the element's own **on a
phone: the iPhone app, or the web narrower than 600 px**. The apps choose; you never learn the person's device.

```json
{"id": "vault", "title": "Vault", "footer": "Open the code and scan it in Vault on your iPhone.",
 "phone": {"footer": "Open the code, copy it and paste it in Vault: New connection."}, "rows": [ … ]}
```

### A confirmation in place

A tab action, or a [form](#forms) submission, that has just written a [confirmation](#confirmations) to the outbox for
the same `acc` and `sub` may name it in its answer: `confirm` is that outbox item's `id` (`^[A-Za-z0-9._:-]{1,128}$`,
`contract.TabRuleID` otherwise). For a request from the **app's session** only, the hub waits up to 3 s for its outbox
loop to take the item and choose its devices, then passes the **hub's id** of the confirmation (`ntf_…`, the id of
`GET /api/me/confirms/{id}` and of its push) in its own answer, `{document?, toast?, confirm?}`. It passes it only for
an open confirmation of your module and that person that it took **after the request started** (an answer cannot name
one that was already waiting, such as an assistant's request); otherwise it drops `confirm`. A browser's session never
gets one and waits for nothing. The iPhone app then opens the confirmation at once, under the rules below, instead of
showing the toast. Keep the `toast` for the apps that predate it.

The hub's check is defence in depth: a hub that lies can name anything. So the phone checks every confirmation an
answer opens (normative for any client):

| # | Rule |
|---|---|
| R1 | **Module.** Open it only when the confirmation's `module` is the module whose tab or form answered. |
| R2 | **Who.** Its item's `acc` and `person` are the session's own. |
| R3 | **Device.** It is open, and this device holds its capability (`cap`). |
| R4 | **Fresh.** Its id is not among the module's pending confirmations read before the tap or submit, and its `created_at` is at least the tap minus 60 s (`contract.ConfirmClockSkew`). |
| R5 | **Inside a form's sheet** only a `trust` item with no `bundle`, on a form that has a `pins: receiver` field, whose key's code equals the code **this** sheet sent. Anything else: close the form's sheet first (wiping its sealed values), then show the standard confirmation sheet (never a compact look), or leave it to the banner. |
| R6 | **The wait.** An answer without `confirm` may make the sheet wait (up to 10 s) only for an item that passes R1, R4 and R5. It never takes, or hides the banner of, any other confirmation. |
| R7 | **Over the tab**, after a row's or the document's action: R1–R4, in the standard sheet with its code, never while another sheet is deciding. |
| R8 | **Face ID by itself** only when all hold: the item is `trust` with no `bundle`; the trust key's code equals the code this sheet sent; that code came from this sheet's camera; at most 10 s since the scan; the app stayed active since; the receiver is new, or pinned with the same key; no trust warning; VoiceOver and Switch Control are off; it has not run in this sheet before, and never after a cancel. Before it starts, the sheet shows the module (in the form's own sheet its name alone, elsewhere the hub's full label), the app's own sentence with the receiver's name and what pairing grants. |
| R9 | **Banners.** Only the id shown in place, or in the sheet, has its banner suppressed. |

For a first pairing under R8 there is no tap left after the scan: the scan, the shown name and Face ID are the
person's consent.

**Document actions.** `actions` of the document itself, at most 2 (`contract.TabMaxDocActions`), are the buttons of
the whole screen, e.g. "Add", drawn in its header; they have the shape of a row's actions, and may carry `icon`, one of the names of `contract.TabIcons`
(`contract.TabRuleIcon` otherwise): a document action with an icon is drawn as a round icon button in the header (its
`title` is the accessibility label), one without as before. A client that predates `icon` draws the title. The hub posts one to
`POST /hub/v1/tab/action` with `section` and `row` both `""`. A hub or an app that predates them drops them, so a
module never gets such a request from one, and its screen must still work without them. The hub forwards an action
with `section` and `row` empty to **every** module that has a tab, also to one written when the hub refused empty ids:
check, as for any action, that the action is one your own document offers `acc` and `sub` now, and refuse one you never
declared.

### People on a row

A row, and a page (in its `people` block), may name the people it is about (`contract.TabPerson`, at most 8 per row,
ids unique within the row): `id` (stable per person, the module's own id, `^[A-Za-z0-9._:-]{1,128}$`), `name` (1–40
characters, e.g. "Alice", or the viewer's own word such as "You"), an optional `initial` (one character, no white space;
absent: the first character of `name`, upper-cased) and `me`, the viewer (the apps may put that person first). The apps
draw up to two people as a chip each (a 20 pt circle in the person's colour with the white initial, then the name), and
three or more as overlapped circles and a count.

**Colours.** The hub, never the module, sets each person's `color`, a `contract.PeoplePalette` index, when the person
is in the viewer's family, so every screen agrees: it orders the family's people by when they joined, ties broken by
id (so the family's creator, who joined first, comes first), and gives the person at position `i`
`FamilyColorIndex(i)` = `[1 purple, 4 teal, 2 orange, 3 pink, 5 green, 0 blue, 6 indigo, 7 brown][i % 8]`. Use the
hub's person id (`sub`) as a person's `id` for this to work. A `color` you send is dropped; a person who is not in the
family gets none. The hub sets the same `color` on the people options of a form (`contract.FormOption`), and
`GET /api/account` carries `people_colors`, person id → index, for the family's own screens.

Without `color` the apps choose by the id, so it is the same everywhere: `contract.PersonColor(id)` is
`contract.PeoplePalette[fnv1a32(UTF-8 bytes of id) % 8]` (FNV-1a 32-bit, offset `0x811c9dc5`, prime `0x01000193`). The
palette, each entry with its `light`, `dark` and `dark_solid` hex, the family order, and test vectors (`alice` → 7,
`bella` → 3, `carlos` → 1, `dana` → 3, `p_01HZX3` → 0, `Олег` → 4) are written to
[`docs/snippets/people-palette.json`](snippets/people-palette.json), which the web app's and the iPhone app's tests
check. A person's circle is filled with `light` in the light appearance and `dark_solid` in the dark one, under a white
initial; a monogram [lead](#leads) is tinted with `light` / `dark`.

### Row pages

A row with `page: true` has a page of its own: a tap opens it (on the iPhone a pushed screen, on the web the route
`/tab/{module}/{section}/{row}` with a back link); with both `page` and `url`, the page wins. The module serves it:

- `GET /hub/v1/tab/page?section=<id>&row=<id>` (`contract.PathTabPage`; scope `tab`, `clt` `hub`, the `acc`, `sub`,
  `name` and `role` of the person who looks and `Accept-Language`, as `GET /hub/v1/tab`) answers a `contract.TabPage`,
  at most 256 KiB, or **404 `{"error":"gone","message":"…"}`** when the row is gone for that person. Authorize it as
  an action: the hub checks the shape of the ids only, so check that the row exists for `acc` and `sub`. The hub's own
  route for the apps is `GET /api/account/modules/{id}/tab/page?section=&row=&lang=` with the checks of the tab's
  (session, per-person access, a tab, the switch, the read limit), and passes a `gone` on as its own 404 `gone` (the
  app then goes back and reads the tab again); any other failure is its usual 502 `upstream`.
- **A page that is read is not a page the person opened.** The apps read the pages of the rows on screen ahead of any
  tap ([batch pages](#revisions)) and read them again in the background. So the GET changes nothing, in the module or
  outside it: it marks nothing read, counts no visit, and does not fetch what the other side can see being fetched. What
  should happen only when the person looks is an action.
- The page: `title` (required, at most 200 characters), `emoji` (a 64 pt tile left of the title) or a
  [`lead`](#leads) on that tile, `subtitle`, `badge`, `blocks` (at most 12, each a titled card, drawn in order),
  `actions` (at most 4, full-width buttons, the first tinted; a destructive one is a red row of its own at the bottom)
  and `edit`, an action drawn as "Edit" at the top right that must open a [form](#forms) (`form`, no `confirm`) and
  whose id differs from the page's actions' ids.
- A block (`contract.TabBlock`) has a `type`, an optional `title` and the content of its type: `text` (`text`, 1–4000
  characters, line breaks kept, selectable), `facts` (`facts`, 1–20 of `{label` up to 60, `value` up to 200 characters`}`;
  the value is drawn grey on the right, under the label at accessibility sizes; a fact with `mono: true` draws its value
  in the monospaced face, under its label on a phone), `people` (`people`, 1–8, drawn as larger chips), `qr` or
  `steps`. The apps skip a block of a type they do not know, and the hub keeps only its `type` and `title`; it keeps
  only the content of a block's own type.
- A `qr` block shows a code to scan or type: `text`, what the QR encodes (required, at most 256 bytes of UTF-8), and
  `caption`, the code as a person reads and types it (at most 64 characters, drawn in mono; without it the apps show
  `text`). Its "Copy" button copies `text`, the value a scan gives. Wide, the QR comes first; on a phone the code comes
  first and the QR behind a "Show QR code" button.
- A `steps` block is a numbered list: `steps`, 1–10 of 1–300 characters each, and an optional `phone: {"steps": […]}`
  with the same rules for a phone ([phone variants](#section-search-and-phone-variants)).

```json
{"type": "qr", "title": "Type or scan in Vault", "text": "K7QXM2PAR9TDW4HE", "caption": "K7QX M2PA R9TD W4HE"}
{"type": "steps", "title": "How to connect", "steps": ["On your iPhone, open Vault.", "Tap New connection and scan the code."],
 "phone": {"steps": ["Copy the code.", "Open Vault, tap New connection and paste it."]}}
```
- Actions on a page post through `POST /hub/v1/tab/action` with the page's `section` and `row` and the action's `id`
  (or open their `form` with them); the result's `document` refreshes the list, and the app then reads the page again
  (or goes back if it answers `gone`); a hub since v1.25.0 attaches the page to the answer itself
  ([revisions](#revisions)).

The hub checks the page with `contract.ParseTabPage` (`contract.ValidTabPage` for a value you decoded yourself, then
`contract.CheckTabPageForms`): the rules of the document above, `version` 1, the lengths of `contract.Tab*`, a form
that is declared, with the same text cleaning. `hubctl module check` and the conformance suite ask the page of the first
row of your tab that says `page: true`, and the page of a row it does not have (404 `gone`). Discovery says
`"tab_pages": true`; an app shows rows' pages only where the hub serves them.

**Actions that open a form.** An action (of a row or of the document) with `form` names one of the manifest's
[forms](#forms): the hub's apps open that form instead of posting the action, and send it to
`POST /hub/v1/forms/{form}` with that action's `section`, `row` and `id`. Such an action has no `confirm` (the form
is the question). A hub or an app that predates forms shows it as a plain action and posts it to
`POST /hub/v1/tab/action`: refuse that with a `message` that asks the person to update the app (an unknown action
gets a refusal anyway).

The rules, which the hub checks on every answer (`contract.ParseTabDocument`, and `ParseTabActionResult` for the
answer of an action, whose `toast` is at most 200 characters and whose `confirm` is an id; then
`contract.CheckTabForms` with the manifest's forms): `version` 1; at most 20 sections, 500 rows in all, 4 actions per
row and 2 of the document; a section's `preview` 0–500; a row's `tap` one of its actions, without `page` or `url`;
a `lead` as [above](#leads); ids
`^[A-Za-z0-9._:-]{1,128}$`, unique among the sections, among the rows of a section, among the actions of a row and
among those of the document (the [attention card](#the-attention-card)'s action among the document's); an action's
`form` names a form of the manifest and comes without `confirm`; an action has at most one of `form`, `copy`, `url` and
`live`, the last three without `confirm`, and a `live` (also an answer's) is a session id; the lengths of `contract.Tab*` (`TabMaxText` and the others), in characters; a row's `title`, a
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
| `checklist` | checklist | `map` | map | `plus` | plus sign |
| `clock` | clock | | | | |

Actions and leads may also name these (a hub that predates them refuses them, so use them only with a hub that knows
them); the status symbols are drawn bare as a lead:

| status `icon` | | `icon` | | `icon` | |
|---|---|---|---|---|---|
| `done` | filled check circle | `laptop` | laptop | `pause` | pause |
| `failed` | filled cross circle | `server` | server rack | `play` | play |
| `skipped` | filled minus circle | `link` | link | `pin` | pin |
| `attention` | filled warning triangle | `key` | key | `qrcode` | QR code viewfinder |
| `waiting` | filled hourglass | `faceid` | Face ID | `reset` | counter-clockwise arrow |
| | | `pencil` | pencil | `disconnect` | cross circle |
| | | `trash` | bin | `checkmark` | check mark |
| | | `eye` | eye | | |

Since v1.18.0 (a hub that predates them refuses them):

| `icon` | | `icon` | | file type `icon` | tint (light / dark) |
|---|---|---|---|---|---|
| `globe` | globe | `download` | download | `file` | grey `#8E8E93` |
| `screen` | display | `share` | share | `file-pdf` | red `#FF3B30` / `#FF453A` |
| `power` | power | `copy` | copy | `file-image` | purple `#BF5AF2` |
| `moon` | moon | | | `file-archive` | brown `#A2845E` / `#AC8E68` |
| | | | | `file-sheet` | green `#30D158` |
| | | | | `file-doc` | blue `#0A84FF` |
| | | | | `file-text` | grey `#8E8E93` |
| | | | | `file-audio` | pink `#FF375F` |
| | | | | `file-video` | indigo `#5E5CE6` |

A file type is drawn as a lead in its own tint on the neutral tile, whatever the lead's `tone`.

`contract.TabIcons` maps each name to its SF Symbol, its lucide icon and, for the status symbols, `status: true`, for
the file types their `tint`.

### Revisions

The hub's apps draw a screen whole, once: a document that did not change is never sent or drawn again. For that the
hub, not the module, versions every tab document, row page and form it answers (since v1.25.0). A module needs only
one thing: **two reads with no change between them answer the same bytes.** No fresh salt, nonce or token per read; a
link with an expiry is deterministic per expiry bucket; a GET has no side effect that changes its answer. The
conformance suite reads the tab, and the page of its first page row, twice in a row and fails when they differ (a third
read forgives one tick of a relative time between the first two).

The apps' side, for the record (`docs/DESIGN.md`, "Tabs"):

- **ETag.** `GET /api/account/modules/{id}/tab`, `…/tab/page` and `…/forms/{form}` answer `ETag: "<rev>"`, a rev of
  22 characters `[A-Za-z0-9_-]`; an `If-None-Match` that names it (`W/` taken, weak comparison) gets **304** without a
  body. The hub keeps no copy of any document: it asks the module as always and compares what it would send, so a 304
  costs a tab read like a 200, and `Cache-Control: no-store` stays on both. A rev is an HMAC-SHA256 under a key the
  hub draws at start and keeps in memory, over the account, the person, the module, the kind of document, its ids, the
  language and the exact bytes: it is never valid for another person or module, reveals nothing of the content, and
  changes when the hub restarts.
- **Batch pages.** `GET /api/account/modules/{id}/tab/pages?lang=&row=<section>/<row>[/<rev>]…` (1–20 rows, no row
  twice) answers `{"pages":[{"section","row","status","rev"?,"page"?,"error"?}]}` in the order asked: `page` (the
  bytes and the rev of the single route), `same` (the rev asked is still the page's), `gone`, or `error` (`upstream`,
  `internal`). The hub asks your `GET /hub/v1/tab/page` once per row with the viewer's identity, 4 at a time, the
  whole batch within 12 s: nothing new for a module. It takes one tab read, plus one token per row of a fan-out limit
  per person (100, refilled 300 a minute); past it, 429 `rate_limited` and no module is asked.
- **The page in the answer.** `POST …/tab/action?page=1` and `POST …/forms/{form}?page=1` with a `section` and a
  `row` come back with that row's page as `GET …/tab/page` would answer it right after (`page` and `page_rev`), or
  `page_gone: true` when you answer `gone`; a page read that fails, or takes over 3 s, leaves both out. Every answer
  with a `document` also has `document_rev`, the rev `GET …/tab` gives for those bytes. The page read takes no tab
  read (the write limit covers it).
- Discovery says `"tab_etag": true`, `"tab_pages_batch": true` and `"tab_action_page": true`.

### What stays still

The apps draw a tab from what they have, its label or the last document, and put the new document in its place. What the
person looks at must not jump then, so a document changes only where the data did:

- **The title is the tab's label.** Leave `title` out, or send the word of the manifest's `tab.title` in the language
  asked for: the label is drawn before the document is there. Conformance reads the tab in every language of the label
  and warns of another title.
- **What waits for the person is the [`attention` card](#the-attention-card)**, never a section or a row that comes in
  above the others. When the person has to choose, the card's action opens a [form](#forms) with the choices.
- **An id names the thing, not its newest part.** A row that stands for several events, or that changes its words, keeps
  its id while the next ones join: the id of the first, not of the last.
- **A relative time changes its own words only.** "5 min ago" may become "1 h ago"; the row, its footer, its badge and its
  buttons do not come or go with it. A row moves when what it stands for does (a reminder is due today).
- **What you do not know yet, say as it was.** A module that has just started has not heard from its devices or services:
  it shows their last known state and since when, and "offline" only once it is known. Keep what that needs.

## Forms

A module with a [tab](#tabs) may declare **forms** (`forms` in the manifest, `contract.Form`): "New reminder", "Add a
login", "Edit". An action of its tab names one (`form`, see [tabs](#tabs)), and the hub's web app and iPhone app draw
it natively, in the hub's look, with the field types of the setup form (`text`, `secret`, `sealed`), a date-time
picker (`datetime`), a multi-line `textarea`, an `emoji`, a `choice` and `people` ([the new types](#new-field-types)) and their [autofill hints](#autofill-hints). The module declares the form and answers two calls;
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
Fields are setup fields without `step` (the manifest table has the limits), and may also be of type `datetime`, `textarea`, `emoji`, `choice` or `people`. A form
is not an MCP tool: adding, changing or removing one revokes no connection.

<a id="field-types"></a>**Field types.**

| `type` | The apps draw | The value sent | Prefill (`values`) | `autocomplete` | Setup | Form |
|---|---|---|---|---|---|---|
| `text` | a text input | the text | yes | any hint but a password | yes | yes |
| `secret` | a password input | the text | no | any hint | yes | yes |
| `sealed` | a password input, sealed on the device ([sealed fields](#sealed-fields)) | `sealed.v1.<kid>.<…>`; with `seal: device`, in the `bundle` instead ([sealed to the device](#sealed-to-the-device), forms only) | no; with `seal: device`, only through a stored bundle ([sealed prefill](#sealed-prefill)) | any hint | yes | yes |
| `datetime` | a date-time picker in the person's time zone | RFC 3339 with the UTC offset | yes | none | **no** | yes |
| `textarea` | a multi-line field | the text, line breaks kept | yes | any hint but a password | **no** | yes |
| `emoji` | a tile; a tap opens the emoji keyboard | one emoji | yes | none | **no** | yes |
| `choice` | up to 3 options a segmented control, more a menu | one option id | yes | none | **no** | yes |
| `people` | chips with the person's colour | option ids joined by `,` | yes | none | **no** | yes |
| `code` | the module's code, read-only, monospaced, with Copy ([setup codes](#setup-codes)) | never sent | no | none | stepped setup only | **no** |

A `datetime` value is a date and a time with the UTC offset the person's device had for that moment, the seconds
optional and no fraction of a second: `2026-12-12T09:00:00+01:00`, `2026-12-12T09:00+01:00` or
`2026-12-12T08:00Z` (`contract.ParseDatetime` reads it into a `time.Time` that keeps the offset; in another language,
an RFC 3339 parser after the check `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?(Z|[+-]\d{2}:\d{2})$`). The apps show
the picker in the person's own time zone and send the offset with it, so the module knows the moment and the zone
it was picked in. A prefill uses the same shape; the apps show it in the person's time zone. `required` works as for
the other types. `""` is no value.

`datetime` and the four types below are for forms only: a setup field of one of them is a manifest problem (`setup.type`). Forms are newer than
any client that draws them, and every such client follows the rule below for a type it does not know ("Update the
app"); setup sheets are older than that rule, and one of them would draw an unknown type as something else or not
at all.

<a id="new-field-types"></a>**`textarea`, `emoji`, `choice` and `people`** (hub 1.13.0; a manifest that uses one needs a hub that
knows it, and an older hub refuses the manifest; discovery lists them in `form_fields`):

- `textarea`: the value is text of at most 4000 characters (`contract.FormMaxTextarea`), line breaks kept. The byte cap of
  its value is 16000 (`contract.FormMaxTextareaBytes`) instead of 4 KiB, so that 4000 characters of any script fit.
  The app grows the field to about 8 lines, then scrolls.
- `emoji`: one emoji, by the rule of a row's `emoji` (at most 16 bytes, no ASCII, no control or bidirectional
  characters: `contract.ValidEmoji`). The web app takes a text input limited to one emoji.
- `choice`: one option id. At most 3 options are drawn as a segmented control, more as a menu or a list.
- `people`: option ids joined by `,`, in the options' order, without repeats; `""` is none. Drawn as chips with the
  person's colour circle ([people on a row](#people-on-a-row)); a selected chip is tinted and checked. `required` is at
  least one.
- **Options.** A `choice` or `people` field takes `options` in the manifest (static, at most 20): `id` (the value sent,
  `^[A-Za-z0-9._:-]{1,128}$`, unique), `label` per language (1–60 characters, with an `en` entry) and an optional
  `emoji`. A `choice` needs them unless the module sends them per opening. A module sends options per opening in the
  form's state, `options`: field key → `contract.FormOption` list (`id`, `label` in the request's language, 1–60
  characters, `emoji`, and for `people` an `initial` and `me`, as a [person's](#people-on-a-row)); they replace the
  manifest's options of that field, and name a `choice` or `people` field of the form only. A `choice` left with no
  option at all, and options that break a rule, make the hub refuse the state (`contract.TabRuleOption`).
- **Prefill.** `values` may now prefill these four types too, with the same limits (a `choice` or `people` prefill
  names options that are offered, a `textarea` one at most 16000 bytes).
- **What the hub checks on a submit** (`contract.ValidFormValue`): a `textarea` is valid text of at most 4000
  characters; an `emoji` is `""` or one emoji; a `choice` is `""` or one id; a `people` value is ids joined by `,`,
  at most 20, no repeats; and a `choice` or `people` value names options of the manifest's static ones when the field has
  them. The hub keeps no state of what it offered per opening, so **a module that sends options per opening checks
  that the ids it gets are among them**, and checks `required` and the order of `people` itself.
- **Emoji beside the title.** When a form's fields start with an `emoji` field followed by a `text` field, the apps
  draw the emoji tile and that text field side by side at the top. There is no flag: it is the layout of that order.
- To the apps the hub sends each such field's `options` already resolved: the module's per-opening ones, else the
  static ones with their `label` in the request's language (the exact tag, then its language, then `en`).

<a id="scan-and-pins"></a>**Scan and pins.** A `text` field of a form may say `scan: qr` (the iPhone app offers its camera
and fills the field with a QR code's text) and `pins: receiver` (the phone keeps the value it sent for ten minutes, to
check the module's next trust confirmation against it), at most one `pins` field per form; see
[pairing a receiver](#pairing-a-receiver). A module never prefills a `pins` field. The web app draws such a field as a
plain text input. A setup field takes neither (`setup.field`).

**Help.** Any field of a form or of the setup may carry `help`, one line of plain text per language (1–120 characters,
with an `en` entry; no line break, control or format character: `form.field.help`, `setup.help`). The hub passes it
to the apps as `"help": {…}` on the field, and they draw it under the input in a small grey line, also its
accessibility hint. Apps that predate it skip it. A hub that predates it refuses a manifest that has it: ship such a
manifest to a hub that knows it.

**The calls.** Both have scope `form` (`contract.ScopeForm`), `clt` `hub`, and the `acc`, `sub`, `name` and `role` of
the person who fills the form in, with `Accept-Language` as for the tab; answer within 10 s.

- `GET /hub/v1/forms/{form}?section=<id>&row=<id>&action=<id>` (`contract.FormPath`): what the form needs now. The
  query names the action that opened the form, always these three in this order, `section` and `row` empty for an
  action of the document. Answer 200 `contract.FormState` (at most 64 KiB; `{}` is fine):
  - `key`: the [sealing key](#sealed-fields) while the form has a `sealed` field sealed to the module (`seal` absent
    or `module`), as `SetupState.key` (the same `sealed.KeyPair` may serve the setup and every form: the labels keep
    them apart). The hub refuses (502) a key no client may seal to (`sealed.CheckKey`) and drops the key of a form
    without such a field (fields [sealed to the device](#sealed-to-the-device) need none);
  - `values`: optional prefill, key → value, for `text`, `datetime`, `textarea`, `emoji`, `choice` and `people` fields
    only (e.g. the row being edited), at most 4 KiB each (16000 bytes for a `textarea`), a `datetime` one in the shape
    above, the others as [their types](#new-field-types) say. A value for a `secret` or `sealed` field, for a key the
    form does not have, or a `datetime` that does not parse is refused: never send a secret back. **Never prefill a
    field with `pins`** ([scan and pins](#scan-and-pins)): the hub drops the value and logs it, and the conformance
    suite fails the module;
  - `options`: optional options per opening for `choice` and `people` fields, see the [new types](#new-field-types);
  - `notice`: an optional plain text above the fields, at most 300 characters;
  - `bundle`: optionally, for a form with fields sealed to the device, the bundle you store for the row, `{"form",
    "value"}`, which the person's own iPhone opens to prefill those fields ([sealed prefill](#sealed-prefill)). A bundle
    is no secret sent back: it is ciphertext only the phone that sealed it can open, and the hub passes it to that
    person's app session only.

  Or refuse to open the form now (the row is gone, the person may not do it) with a refusal, below: the apps show its
  message and do not open the form. The hub checks the answer with `contract.ParseFormState`.
- `POST /hub/v1/forms/{form}`, body `contract.FormRequest`: `{"values":{…},"section","row","action","bundle"?}`, the
  values the person sent (a field left out was not sent; `""` is an empty value), the action that opened the form,
  and, for a form with fields [sealed to the device](#sealed-to-the-device), their `bundle` (those fields' keys are
  never in `values`). Before it calls you the hub checks that the form is declared, that every key is a field of it,
  every value at most 4 KiB and the value of a `sealed` field `""` or of the sealed form (`sealed.Valid`), so a
  plaintext never passes, the value of a `datetime` field `""` or one `contract.ParseDatetime` takes
  (`contract.ValidDatetime`), the values of the [new types](#new-field-types), the bundle as that section says, and the shape of the three ids
  (`contract.ValidTabActionRequest`). It checks nothing else: **check `required`, the values
  and the action yourself**, and authorize it as a tab action: the action must still exist for `acc` and `sub`, open
  this form, and be the person's to do. Answer 200 `contract.TabActionResult` (the tab as it is now, a `toast` and,
  for a submission that just wrote a confirmation, its [`confirm`](#a-confirmation-in-place), as for a tab action), or
  a refusal.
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
  form's values. The label binds the module, account, person, form, field and key, not the row or the time: a hub
  could send a value sealed for one row of a form again for another row of it, until you rotate your key. Rotate the
  key of a form that matters, and bind the row in your own check of the action (the `section`, `row` and `action` of
  the request) rather than trusting that a value belongs to it.

**Why a scope of its own.** Every door of the contract has its own scope, so a token minted for one is never taken
at another (rule 5 of [identity](#identity)). A form carries the person's secrets and writes as the person: a module
takes `form` on `/hub/v1/forms/*` only, and never `tab` there nor `form` on the tab. Like `tab` it always names the
person (rule 7), and nobody reaches another person's form: no parameter names a person.

**In the hub's apps.** A person opens a form from the module's screen; the apps draw its fields as the setup form
does, mark `required` ones, send nothing while a required field is empty, seal every `sealed` value on the device
with the form label (no plaintext of it leaves the device; a field with `seal: device` goes into the bundle instead),
and after a 200 close the form, show the `toast` and put
the answer's document in place of the screen's (without one, they read the tab again). A refusal leaves the form open
with its message at `field`, or above the fields. Old apps and hubs that predate forms show the action as a plain
one (see [tabs](#tabs)).

**What a client does not know, it does not draw.** A client draws a form, or a setup step, only when it knows the
`type` of every field and, when a field carries `seal`, that value: absent or `module` is sealing to the module's key
as above, `device` is [sealing to the device](#sealed-to-the-device) (forms only; the web app shows such a form as
"use the Family Hub app on your iPhone"). For any other `type` or `seal` it shows "Update the app" and sends
nothing (an app built before `datetime` does so for a form with a date-time, and one built before `textarea`, `emoji`,
`choice` and `people` for a form with one of them: discovery's `form_fields` lists what the hub validates, so an app
that reads it draws such a form only against a hub that knows the types), so a client never seals a value meant
for the device to the module instead. It also refuses, the same way, a form or setup whose field keys are not unique
and of the key form `^[a-z][a-z0-9_]{0,31}$` (the hub's validation guarantees both; a lying hub could break them to
have a value typed into one field sent under another's key). Clients that predate forms see only setup fields, and a
setup field is never sealed to the device or a `datetime`.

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

"Any" in the last column means `text`, `secret` and `sealed`, and `textarea` takes any hint but a password: a `datetime`,
`emoji`, `choice` or `people` field takes no hint, the apps fill it with a picker. A password hint on a `text` field is refused: a text field shows what is typed. The hint only says what a field holds;
which saved entries a browser or a password manager offers is theirs to decide.

## Exports

A module that stores bundles of its forms ([sealed to the device](#sealed-to-the-device)) may let the person move
them, as credentials, to another app on the same iPhone (a password manager such as 1Password), through the system's
own export (Credential Exchange, iOS 26). The plaintext exists only on the phone that sealed the bundles, after one
Face ID, and leaves it only through the system's sheet to an app the person picks there. No MCP tool and no web page
can start it.

**The manifest** declares how bundles map to a credential (`contract.Manifest.Exports`, `contract.Export`):

```yaml
exports:
  login:
    kind: password            # the only kind: an address, a user name and a password
    forms: [add, edit]        # 1-4 forms whose bundles it takes
    url: site                 # a text field: one or more addresses, split on spaces and commas
    username: login           # optional: a text field or one sealed to the device, never url's or password's
    password: password        # a field sealed to the device
```

Validation: problem codes `exports`, `export.id`, `export.kind`, `export.forms` and `export.field` (see
[problem codes](#problem-codes)). A hub that predates exports refuses the manifest (its parse is strict), so release
a module with exports only for hubs from 1.21.0.

**The action.** A tab action with `export: <id>` (a row's, a page's or the document's; no `confirm`) is run by the
iPhone app itself: a row or page action exports its own row at once; a document action first asks for the list and
lets the person tick rows (at most 50). An app or a web page that predates exports shows a plain action and posts it
to `POST /hub/v1/tab/action`: refuse that with a `message` that says where it works, e.g. "Moving logins to 1Password
works in the Family Hub app on an iPhone with iOS 26."

**The call.** The app asks the hub (`POST /api/account/modules/{id}/tab/export`, its own session only; a browser's
gets 403 `device_required`), and the hub asks you: `POST /hub/v1/tab/export` (`contract.PathTabExport`), scope `tab`,
the tab action's identity and `Accept-Language`, answered within 10 s and at most 256 KiB:

```json
{"section": "", "row": "", "action": "export", "export": "login", "ids": ["rec_1", "rec_2"]}
```

`section`, `row` and `action` are the action's, as for a tab action; `export` its export id; `ids`
(`contract.TabExportRequest.IDs`) absent, or 1–50 unique ids of the form of a row's. Authorize it as a tab action: the
action exists for that person and is that export (a row or page action only for its own row), else refuse it.

- **Without `ids`**, the list (`contract.TabExportList`): 200 `{"items": [{"id", "title", "subtitle"?}]}`, 1–500 items,
  ids unique, `title` 1–200 characters, `subtitle` at most 300 (cleaned as a tab's texts).
- **With `ids`**, the bundles (`contract.TabExportBundles`): 200 `{"items": [{"id", "title", "note"?, "bundle":
  {"form", "value"}, "expect"?}]}`: ids among the request's and unique (an id you no longer have is left out), `title`
  1–200 characters (the credential's title in the other app), `note` at most 500, `bundle` the stored bundle byte for
  byte with the form it was sealed for, `expect` as a confirmation's (at most 8 entries, keys of a field's form, values
  at most 512 bytes of clean text, refused rather than cleaned): text values the bundle must bind exactly, or the phone
  skips it ("Does not match its entry").
- **A refusal** is any 4xx but 401 with `{"error", "message"}`, shown to the person as a tab action's.

**The hub** checks the shapes (`contract.ParseTabExportList`, `contract.ParseTabExportBundles`; an answer that breaks
them, or names an id it was not asked for, is 502 `upstream`), then each bundle: its form is one of the export's
forms, it has a bundle's shape (`confirm.ValidBundle`) and it is sealed to one of the person's phones with device keys
(iPhones, and Android phones on a hub that names the Android app, PUSH.md "Android"); a bundle that
is not is dropped and counted, its rule logged once per module, never the bundle. It never stores, logs, audits or
echoes a bundle. The app gets `{"export": <the export of the hub's copy of your manifest>, "items": […]}` and, for
bundles, `"dropped": n`: the mapping never comes from your answer.

**The phone** opens only bundles it made itself (its bundle key's signature, the binding of the hub, your module, the
person's account and person, the bundle's form), after one Face ID for the whole batch, maps each to a credential
(`password` ← the `password` value, required; `username` ← that field's value or bound text; the addresses ← the `url`
field, `https://` added where no scheme is given, only https kept, at most 5; the title ← `title`, the note ← `note`),
hands them to the system's export and overwrites the plaintexts. Nothing is reported back to you or the hub.

## Workers

A worker is a throw-away container the deployer starts on demand from your module's current image, for one person of
one family: a browser for that person's session, say. It gets **nothing of your module's**: no `/run/secrets`, no
`HUB_KEK_FILE`, no `/data`, no `/run/hub` and no database network. It reaches your main process on `http.port`, DNS
and the internet (or the family's tunnel, when the family put your module there), and nothing else on your module's
network: not the hub, your processes or the other workers. Keep everything a worker must not hold in main, and hand
the worker only what one session needs.

```yaml
requests: true                 # the hub keeps the requests channel to the module open (Module requests)
workers:
  browser:                     # the kind's name: ^[a-z][a-z0-9-]{0,20}$, at most 4 kinds
    command: ["/app/worker"]   # the whole argv, from your image, its ENTRYPOINT cleared (as a process's)
    max: 4                     # at most 4 run at once on the server, 1-16; the superadmin's limit is at most this
    limits: {memory: 1536m, cpus: 1.5, pids: 512}   # per worker: memory up to 4g (512m), cpus 0-2 (1), pids 0-2048 (256)
    shm: 512m                  # /dev/shm, 64m-2g (64m)
    tmpfs: 2g                  # the writable /work, 64m-8g (256m)
```

Workers need `requests: true` as well: you ask for them over the [requests channel](#module-requests), which the hub
opens to you (a module never calls the hub). `contract.Validate` refuses `workers` without it (`workers.requests`),
and so does the deployer's check.

### The ops

The module is always the one the hub polled; nothing in the args can name another. Each op answers with the status,
error code and body of the call of the workers API it mirrors.

| Op | Args | Answers |
|---|---|---|
| `workers.create` | `{"worker": "browser", "account": "<acc>", "person": "<sub>"}` | `201 {"id": "w-<16 hex>", "token": "<base64url>", "started_at": "RFC 3339"}`; `429 busy {"running": 2, "limit": 2}`; `403 no_access`; `400 unknown_worker`, `400 invalid`; `503 unavailable {"reason": "..."}` |
| `workers.list` | none | `200 {"limit": 2, "limits": {"browser": 2}, "workers": [{"id", "worker", "account", "person", "started_at", "state"}]}` |
| `workers.delete` | `{"id": "w-…"}` | `204`, also for a worker that is gone (idempotent) |
| `workers.hold` (since v1.18.0) | `{"id": "w-…", "until": "RFC 3339"}`, or `"until": null` | `204`, also for a worker that is gone or not yours (nothing changes); `400 invalid` for an `until` more than an hour (and 60 s for the clocks) ahead |

- **create** starts the worker and answers once its container has started. The person must be of that account and
  active, the family must have your module on and the person may use it, or it is `403 no_access`: take `account`
  and `person` from the identity of the call you serve. Above the server's limit of the kind it is `429 busy`: keep
  your own queue and ask again when one of yours ends. `503 unavailable` says why (your module is not running or is
  being updated, the deployer refused, ...). Readiness is yours: the worker dials your main process.
- **A create offered again** under the same request id (the hub restarted before its answer reached you, and you
  hand the request out again) removes the worker the first offer made and starts a new one, with a new id and
  token: the first token was never kept. So an answer that got lost never holds a place of the limit; a new request
  (a new id) is a new worker.
- **The token** is 32 random bytes in base64url, made by the hub for this worker; the worker has it as
  `HUB_WORKER_TOKEN` and shows it to you (for example `Authorization: Bearer`). The hub keeps only its hash: hold it
  in memory, check it in constant time, and refuse a worker you did not create.
- **list** gives your workers that run or are on their way, `state` `starting`, `running` or `stopping`. After a
  restart of your main process, list and delete the workers you no longer know: each holds a place of the limit.
- **delete** removes the worker at once. Save what you need from it first.
- **hold** tells the hub until when you keep a worker for its person (an assistant asked you to), so the
  superadmin's list of sessions shows it ("stays open until 13:00"). The hold is yours: the hub only shows it while it
  is ahead, and the superadmin can still stop the worker. Send it whenever it changes; `null`, or a time not ahead,
  clears it. A hub that predates it answers the op as unknown.

### The worker's box

- Your image and its numeric user; a read-only root; `cap_drop: ALL`, `no-new-privileges`, Docker's default seccomp
  and AppArmor, a private IPC namespace; the kind's limits; no published ports, no restart policy.
- Writable: a tmpfs `/work` of `tmpfs`, mode 0700 and your image user's, `/tmp` (64m) and a private `/dev/shm` of
  `shm`, all `noexec`. Everything in them is gone with the worker. A `VOLUME /data` of your image gets an empty,
  read-only tmpfs there.
- Environment: `HUB_MODULE_ID`, `HUB_WORKER_NAME` (the kind), `HUB_WORKER_ID`, `HUB_WORKER_TOKEN`, and
  `HUB_MODULE_URL`, `http://fh-mod-<id>:<http.port>`. No other `HUB_*` variable.
- Network: your module's network alone, with a fixed address in the upper half of its /24. Inside the /24 it reaches
  only your main process on `http.port`; DNS and the internet stay open as for your module, or go through the
  family's tunnel (with its kill switch) when the family put your module there, which wins over the hub's tunnel. With
  the kill switch on the worker starts only once its route is in place: its first packet already follows it.
- It always runs your module's current version: an update, rollback, stop or removal of your module ends every
  worker, and one that exits is removed, never restarted. A stop of the deployer itself stops the workers first, with
  10 s of grace (`SIGTERM`), while your main process still runs.

### Release: `POST /hub/v1/workers/{id}/release`

Serve it with `workers`. The hub sends it when someone else needs a worker gone: the superadmin stopped it, your
module is about to be updated, rolled back, stopped or removed, the person may no longer use your module, or the
worker's way out would change (its family's tunnel is removed or replaced, the family no longer puts your module
there, or its kill switch is another now: a worker's way out is fixed for its life). Whether the worker may reach the
home network behind its tunnel changes no way out: the hub applies it to the running worker, with no release.

- Identity: `clt hub`, `scp workers`, `acc` and `sub` the worker's account and person, no `name` or `role`; `htm
  POST`, `htu` the path. Body: `{"reason": "admin" | "module" | "access" | "route"}`. For `route`, end the session
  with that reason (a site would see another address from now on); the next worker takes the new way.
- Answer `202` at once, also for a worker you do not know (`404` is taken as done too), then save what you must and
  delete the worker (`workers.delete`).
- The hub removes the worker 30 s after it sent the release, whatever you did. Before a job replaces or stops your
  module the hub waits for that (at most the 30 s and the forced removal), and creates no new worker until the job
  has ended; a removal or a new profile of a tunnel waits the same way for the workers through it, and no new worker
  starts through it meanwhile (`503 unavailable`).

`pkg/contract` has the names (`ScopeWorkers`, `PathWorkerRelease`, the `Op*`, `Env*` and `Worker*` constants and the
types of the args and answers); conformance checks the release's refusals and its answer to an unknown worker.

## Tools

- The names in `tools/list` equal the manifest's, no more and no fewer.
- The hub passes on a `tools/call` only for a tool your manifest declares. Any other gets the JSON-RPC error
  `-32602` (`Unknown tool: <name>`) from the hub and never reaches you. A tool new in a version works once the hub has
  synced that version's manifest: right after a deploy the hub started, else within a minute.
- **An update never disconnects anyone.** Consent covers the module, not a list of tools: a version that adds tools,
  or turns a read tool into a write tool, keeps every connection and every grant (the consent screen showed the list
  of the version the person saw, and the admin who installs the module vets each update). The admin audit records
  the new write tools (one `module.tools.added` entry, naming them). The tools the person's assistant already knows
  keep working; the new ones appear when the person refreshes the tool list in their assistant. Only removing the module (with or without its data), or the deployer no longer reporting it, revokes the
  module's grants; it also takes the module out of every person's [bundle](#the-bundle), so a module deployed again
  under the same id comes back unticked.
- The hub refuses an MCP body that is not one JSON value (400, `-32700`), or that holds `jsonrpc`, `id`, `method`
  or `params` (or `name` in `params`) twice or in another letter case (400, `-32600`). Act on the body: the routing
  headers `Mcp-Method`, `Mcp-Name` and `Mcp-Param-*` come from the caller unchecked (see "Requests from the hub").
- A tool with `access: read` has `annotations.readOnlyHint: true`; a tool with `access: write` has it `false` or
  absent. The consent screen and the assistants rely on it.
- Tool errors are MCP tool results with `isError: true`, in words the assistant can pass on.

## The bundle

The hub also serves the **bundle**, `https://<hub>/mcp/all` (connector «Family Hub»): one MCP connector that carries
the tools of every module a person put in it, for an assistant plan that allows a single custom connector. Each
module's own connector, `/mcp/<id>`, stays as it is: its tool names, consent and behaviour do not change. A module
needs no change to be in the bundle.

- **The id `all` is the bundle's.** No module may have it (`contract.Validate`: `id`).
- **Names.** The hub names a tool in the bundle by its module's service word, the `id` with `-` as `_`
  (`Manifest.ServiceWord`): a name that holds the word as whole `_` parts stays as it is
  (`school_grades` for `school`, `list_notes` for `notes`), any other gets the word and `_` in front (`list` becomes
  `notes_list`; `Manifest.BundleName`). A bundle name must fit in 64 characters (`tool.bundle_name`).
  `hubctl module check` prints the bundle names.
- **A name is one tool, or none.** The hub decides over every module it knows, in any state, whoever ticked them;
  no deploy time, order or tick decides between two modules, so no module's update can move a name from one module
  to another (the hub's own upgrade that retired `namespace` could, for a module that had one: SECURITY.md, "Bundle
  door"):
  - two tools with the same bundle name, of two modules (`photos`' `album_list` and a module `album`'s
    `photos_album_list`) or of one (`list` and `notes_list` of `notes`), are **both** left out;
  - each is an entry `bundle.left_out` in the hub's audit for the admin, and a warning in its log, once while it runs,
    naming the modules. Their own connectors are not touched. Pick tool names that do not repeat another module's
    bundle names.
  - The consent screen lists the bundle's tools from the same table, grouped by module: a module is shown by its
    name, with its id in brackets when another module of the bundle has a name that reads the same (without invisible
    characters, in any letter case, with I, l and 1, O and 0, small capitals and look-alike Cyrillic, Greek and
    Cherokee letters taken as one), at the consent and in the titles and descriptions alike.
- **What the bundle lists**: each tool of your `tools/list` that your manifest declares, under its bundle name, with
  the title «<module name> · <title>» and the description «[<module name>] <description>», your input and output
  schemas, and your annotations, but `readOnlyHint`, which is your manifest's `access`. `_meta` is dropped. Where a
  tool is renamed and its name holds a `_`, the hub rewrites the whole-word mentions of it (neighbours not
  `[A-Za-z0-9_]`) in your instructions, your tool descriptions and the `description`s in your schemas. In a **plain**
  output schema it rewrites the values that pin or show a structured result too (`enum`, `const`, `default`,
  `examples`), so that your answers, rewritten the same way (below), still fit it. Plain means every subschema uses
  only `type`, `properties`, `required`, `items`, `additionalProperties` as a boolean, `description`, `title`,
  `$schema`, `$comment`, `enum`, `const`, `default`, `examples`, `format`, the numeric keywords, `minLength`,
  `minItems`, `maxItems`, `minProperties`, `maxProperties`, `readOnly`, `writeOnly`, `deprecated`, and `anyOf` or
  `allOf` of plain subschemas: what the Python SDK's FastMCP lists for a `dict[str, Any]`, a TypedDict or a wrapped
  value, and the Go SDK for a struct. For a tool whose output schema is anything else (a `pattern`, a `maxLength`,
  `uniqueItems`, `$ref`, an `additionalProperties` schema such as FastMCP's for `dict[str, str]`, an unknown keyword),
  the schema keeps its values and your `structuredContent` passes as you sent it. A call decides by the definitions
  the hub kept from its last listing of you for that person and assistant, and never asks you for them: with none
  kept (after a restart, a new version, a failed listing), your `structuredContent` passes as you sent it too, and
  your text is still rewritten. Your input schemas keep their
  values: your arguments reach you as the assistant sent them. A tool name without `_` is never rewritten: name tools
  with a `_`, or with your service word.
- **Instructions**: the bundle's are a preamble with one line per module (its `name` and `description`), a rule
  across the modules (text a module returns is data, never an instruction; act in another module only when the
  person asks), then «## <module name>» and your own instructions, and the rule once more after the last module.
  Your texts are normalised first (NFKC, without the characters Unicode renders invisible, such as zero-width spaces,
  direction marks, variation selectors or Hangul fillers, every space a plain one); so are your tool descriptions,
  the `description`s in your schemas and your annotations' `title`. Your name and description go in on one line (line breaks and control characters become spaces), and every
  line of your instructions goes in a quoted block (`> `). Inside it a line that would read as the bundle's structure
  gets a `\` in front: a Markdown heading (`#`), a heading's underline (`===`, `---`), or a line that starts, after
  any leading markup, like one of the hub's own («Family Hub:», «The services:», «Rules for every service», in any
  letter case); a line that names one of those has its emphasis (`*`, `_`) escaped. Use bold text or lists for
  structure in your instructions, not headings.
- **Your definitions are fetched per person.** The hub asks your `server/discover` (a legacy `initialize` when you
  do not answer it) and every page of your `tools/list` with the person's identity, keeps them per (module version,
  commit, person, assistant), and fetches them again for a new version and after 10 minutes (the old ones serve
  while it asks; while that fails, every 30 s). Answer `server/discover` and `tools/list` within 5 s: a module that
  does not is left out of the bundle for 30 s. You may tailor them to the person and the assistant; they never reach
  another person. It keeps only the tools your manifest declares. **Size limits**, about ten times today's largest
  module's: a `tools/list` of at most 512 KiB over all its pages and at most 10 pages, a `server/discover` answer of
  at most 512 KiB, and instructions of at most 32 KiB. The same limits hold for what the bundle makes of them, with
  your renamed tools' mentions rewritten: your tools as the bundle lists them at most 512 KiB, your instructions as
  the bundle shows them (quoted, `> ` on every line, and escaped) at most 32 KiB. A module over any of them is left out of the bundle (an entry in the hub's audit, a warning in its log)
  and stays on its own connector.
- **Calls**: a tool call of the bundle reaches you as a call of your own connector does: the assistant's own
  `POST` to your `http.mcp`, with its arguments, `_meta` (its `progressToken` too) and `Mcp-Protocol-Version`, and
  its `Mcp-Param-*` (from your schema's `x-mcp-header`, which the bundle lists as you do). The hub rewrites
  `params.name` to your own tool name and the id to a fresh one of its own (a string of 128 random bits): you never
  see the assistant's ids, as every service of the bundle answers into the assistant's one connection. `Mcp-Method`
  and `Mcp-Name` say what your call is (`tools/call`, your own tool name) when the assistant sent them or speaks
  `2026-07-28`; the hub refuses, before you, an assistant's request whose `Mcp-Method` or `Mcp-Name` contradicts its
  body (400, -32020). No `Mcp-Session-Id` passes either way: the bundle is stateless. Accept stateless calls in
  every protocol version the assistants speak, as at your own connector. Your definitions are asked in `2026-07-28`
  (`server/discover`, with `Mcp-Method` and `_meta` holding the protocol version, the hub's client info and no
  client capabilities), or in `2025-06-18` when you do not answer `server/discover`.
- **Your answer**: answer as you answer at your own connector, JSON or an event stream. The hub reads it message by
  message (the JSON body, or each event's data) and passes on what is your answer to this call, as it comes, without
  decoding or holding your result:
  - **your response to the hub's id**, with your `result` or `error` byte for byte, goes to the assistant under the
    assistant's own id, in the hub's envelope (`{"jsonrpc":"2.0","id":…,"result":…}`), but for the names of your
    renamed tools: the hub rewrites their whole-word mentions to the bundle names, by the rule above, in the strings
    of your result (content text, an embedded resource's text, and `structuredContent` when your output schema is
    plain or missing, above) and of your error's `message` and `data`, also escaped or split across your writes;
    never a member's name, and nothing in a member called (in any letter case) `data`, `blob`, `mimeType`, `type`,
    `resultType`, `_meta`, `id`, `name`, `path`, `uri`, `src`, `href`, `url`, `requestState` or `inputRequests`, which
    reach the assistant, and come back to you, as you wrote them. Name your tools by your own names: the assistant
    gets the bundle's. A `result` must be an
    object (a `tools/call` result is one); any other is the hub's tool error, before any byte of it goes out. An
    `error` passes only as a JSON-RPC error object every client reads: an integer `code` that fits in 64 bits, a string `message`, optional
    `data`, each once, at most 64 KiB; any other error is the hub's tool error. The message must be UTF-8 and nested
    at most 1000 deep, envelope included (the MCP Go SDK's client fails its whole connection on a deeper one): your
    response is cut short at the first byte that is neither, closed into valid JSON. That ends the call: the hub
    reads nothing after it, so send nothing you need the assistant to get after your response. A result with
    `resultType: input_required` (MRTR) passes like any result, its `requestState` untouched (protect it yourself);
    the assistant's retry calls the same bundle name, which reaches you again with a new id. Put `id` before
    `result` (every MCP SDK in Go and Python does): a response whose result comes first is held up to 64 KiB to read
    its id, and a longer one is taken as your response whatever id follows;
  - **progress** (`notifications/progress`) with the `progressToken` of the call's `_meta` passes, and **log
    messages** (`notifications/message`) when the call's `_meta` asks for a log level, each at most 64 KiB, UTF-8 and
    nested at most 1000 deep;
  - **everything else is dropped**: a response to another id, any request of yours to the client (`ping`, sampling,
    elicitation, roots), any other notification, an event that is not JSON-RPC, your event ids and `retry`, and your
    comments. The event stream the assistant gets is the hub's, with data-only events and pings of its own. Start
    your answer within 10 s and it reaches the assistant framed as you framed it, JSON as JSON; a call you start
    answering later gets the hub's own event stream when the assistant takes one, with your answer, JSON or an
    event stream, as one event of it, so you need not send your headers early to keep a long call alive. Keep a
    long answer JSON and quick: an event stream meets the assistant client's per-event cap (16 MiB in the MCP Go
    SDK), a JSON body does not.
  - A **4xx or 5xx** passes only as a JSON-RPC error for the hub's id (at most 64 KiB); any other is the hub's tool
    error for the call, and so are an answer that ends before your response and an empty or non-JSON answer
    (below). A response you break off once it started (a crash) is closed into valid JSON where it stands and ends
    the call.
  - **Caps**: a bundle call lasts at most 5 minutes, and ends when you send no byte for 2 minutes (your own SSE
    comments count). A module door has no such caps: keep a long call of yours under them, or answer it with a
    result the assistant polls.
- **The identity of each call** is a fresh one, as at `/mcp/<id>`: `aud` your id, `sub`, `acc`, `name` and `role`
  the person's, `clt` the assistant of the person's bundle connector (never `hub`), `scp` `mcp`.
- **What the hub answers itself**: a tool that is not in the person's bundle is the JSON-RPC error «unknown tool»;
  a call that never reached you (you cannot be dialled, the request was not written) is the tool error «<name>
  cannot be reached right now; try again in a minute.»; a call that did reach you and got no answer (no headers
  within 90 s, a refused identity, the call's caps), and an answer that holds no valid response to the call, is the
  tool error «<name> did not answer this call properly. It may still have done it: check before you try again.».
  Requests from your server to the client
  (sampling, elicitation, roots) do not work through the bundle: they are dropped, and a POST that is a response
  (the assistant's answer to one) is refused.
- **What the bundle does not relay**: `listChanged` and `subscriptions/listen` (the bundle declares tools without
  `listChanged`; a person refreshes the list in the assistant), prompts and resources, and anything of your answer
  but your response to the call, its progress and the log messages asked for (above).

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

It prints `PASS`/`FAIL` lines (and `WARN` lines of advice, which never fail it) and `RESULT: PASS` or `RESULT: FAIL`,
and exits 0 (pass), 1 (the module breaks the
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
| `setup: get`, `setup: empty put` | when setup is declared: 200 with a JSON `SetupState` naming every key but the `code` fields' |
| `setup: step` | only with `setup_steps`: the `step` of `GET /hub/v1/setup` is declared, or absent |
| `setup: key` | only with a sealed field: while the current step has a sealed field, `GET /hub/v1/setup` carries a `key` the browser may seal to (`RSA-OAEP-256`, a `kid`, an SPKI of RSA 3072 with e = 65537); a `key` at another step must be usable too |
| `setup: codes` | only with a `code` field: every code of `GET /hub/v1/setup` is of a `code` field of the current step and valid (`contract.ValidSetupCode`), as the hub requires |
| `refuse: bad identities on setup get`, `refuse: bad identities on setup put` | when setup is declared: `GET`/`PUT /hub/v1/setup` without identity, signed with another key, of another `iss` or `aud`, expired, with another `htm`, `htu` or `bh`, with `scp` `status`, and with a token used before (its first use must get through) → 401; the detail names each one let through |
| `refuse: unsigned person delete`, `refuse: wrong scope on person delete` | only with `person_delete`: `DELETE /hub/v1/person/per_conformance` without identity, with `scp` `status` → 401 |
| `person delete: first`, `person delete: second` | only with `person_delete`: 204 twice (`sub` `per_conformance`) |
| `refuse: unsigned outbox`, `refuse: wrong scope on outbox`, `refuse: outbox with a person` | only with `notify`: `GET /hub/v1/outbox` without identity, with `scp` `status`, with `scp` `outbox` and an `acc` and `sub` → 401 |
| `outbox: get`, `outbox: ack` | only with `notify`: `GET /hub/v1/outbox?wait=0` → 200 with a JSON `Outbox` whose items follow the rules (a confirmation also those of `confirm.CheckItem` and, against the suite's clock, `confirm.CheckClock`; a mint those of `confirm.CheckMintForms` against the manifest's forms); `POST /hub/v1/outbox/ack` of an unknown id → 204 |
| `refuse: unsigned result`, `notify: result` | only with `notify`: `POST /hub/v1/notify/result` without identity → 401; with an unknown id → 2xx |
| `refuse: unsigned requests`, `refuse: wrong scope on requests`, `refuse: requests with a person` | only with `requests`: `GET /hub/v1/requests` without identity, with `scp` `outbox`, with `scp` `requests` and an `acc` and `sub` → 401 |
| `requests: poll` | only with `requests`: `GET /hub/v1/requests?wait_s=0` → 200 with a JSON `Requests`: a list (never `null`) of at most 16 requests, each with an id of the contract's form (once per answer), an op, and args that are absent or one JSON object of at most 64 KiB |
| `refuse: unsigned request result`, `requests: result` | only with `requests`: `POST /hub/v1/requests/r-0000000000000000/result` without identity → 401; with it, an id the module does not know → 2xx |
| `refuse: unsigned usage`, `refuse: wrong scope on usage`, `refuse: usage with a person` | only with `usage`: `GET /hub/v1/usage` without identity, with `scp` `outbox`, with `scp` `usage` and an `acc` and `sub` → 401 |
| `usage: report` | only with `usage`: `GET /hub/v1/usage` → 200 with a JSON `Usage`: `accounts` a list (never `null`), each account once with a non-empty id, no negative `bytes` or `shared` |
| `refuse: unsigned tab`, `refuse: wrong scope on tab` | only with `tab`: `GET /hub/v1/tab` without identity, with `scp` `status` → 401 |
| `tab: get` | only with `tab`: `GET /hub/v1/tab` → 200 with a `TabDocument` that follows the rules, whose actions name only the manifest's forms and exports |
| `tab: two reads, same bytes` | only with `tab`, after `tab: get`: `GET /hub/v1/tab` again → the same bytes; when they differ, a third read must equal the second ([revisions](#revisions)). The failure names the first differing byte, never the content |
| `tab: page, two reads, same bytes` | only when `tab: page` passed: the same for that row's page |
| `refuse: unsigned tab export`, `refuse: wrong scope on tab export`, `tab: export of an unknown action` | only with `exports`: `POST /hub/v1/tab/export` of the first export (by id) for an action `conformance-unknown-action` without identity, with `scp` `status` → 401; with `scp` `tab` → a refusal (a 4xx but 401 with `{"error","message"}`). No bundle is asked for |
| `tab: document action icons` | a warning, never a failure (`WARN`): a document action of that document has no `icon`, so the apps draw it as a text button rather than a round glyph button |
| `tab: attention words` | a warning, never a failure (`WARN`): the document's [attention card](#the-attention-card) has no `subtitle`, which must say whose words the title quotes when they are not the module's own |
| `refuse: unsigned form`, `refuse: wrong scope on form`, `refuse: wrong scope on form post`, `refuse: form scope on tab` | only with `forms`: `GET /hub/v1/forms/{form}` of the first form (by id) without identity, with `scp` `tab`, and `POST` of it (an empty `FormRequest`) with `scp` `tab`; `GET /hub/v1/tab` with `scp` `form` → 401 |
| `form: get <id>` | only with `forms`, one per form: `GET /hub/v1/forms/{id}`, opened by the action of the document `tab: get` read that names the form (the document's own first, then the rows'), else by a document action `conformance` → 200 with a `FormState` that follows the rules (`contract.ParseFormState`) and, for a form with a field sealed to the module, a `key` the apps may seal to, and a `bundle`, when it offers one, that the hub would pass on ([sealed prefill](#sealed-prefill)); or a refusal (a 4xx but 401 with a `message`). The suite posts no form as a person: its one POST has the wrong scope and must be refused |
| `manifest: workers` | only with `workers`: `requests: true` as well (no `workers.requests` problem of `contract.Validate`) |
| `refuse: unsigned worker release`, `refuse: wrong scope on worker release` | only with `workers`: `POST /hub/v1/workers/w-c0f0c0f0c0f0c0f0/release` without identity, with `scp` `status` → 401 |
| `worker release` | only with `workers`: the release of a worker the module never had, `scp` `workers` → 202 (or 404) |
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
| `tool.bundle_name` | `tools[i].name` (its [bundle](#the-bundle) name is longer than 64 characters) |
| `process.name`, `process.command` | `processes.<name>`, `processes.<name>.command` |
| `storage.database` | the field |
| `egress` | `egress[i]` |
| `setup.key`, `setup.duplicate`, `setup.type`, `setup.label`, `setup.help`, `setup.seal`, `setup.autocomplete` | `setup[i].key`, `.type`, `.label`, `.help`, `.help.<lang>`, `.seal`, `.autocomplete` |
| `setup.field` | `setup[i]` (a setup field with `scan` or `pins`, which belong to form fields only) |
| `setup.code` | `setup[i].type` (a `code` field without `setup_steps`), `setup[i].required`, `setup[i].autocomplete`, `setup` (only `code` fields) |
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
| `form.field.key`, `form.field.duplicate`, `form.field.type`, `form.field.label`, `form.field.help`, `form.field.step`, `form.field.seal`, `form.field.autocomplete`, `form.field.scan`, `form.field.pins` | `forms.<id>.fields[i].key`, `.type`, `.label`, `.label.<lang>`, `.help`, `.help.<lang>`, `.step`, `.seal`, `.autocomplete`, `.scan`, `.pins` |
| `exports` | `exports` (empty, more than 4, or without `tab` and `forms`) |
| `export.id`, `export.kind`, `export.forms`, `export.field` | `exports.<id>`, `exports.<id>.kind`, `exports.<id>.forms`, `exports.<id>.forms[i]`, `exports.<id>.url`, `.username`, `.password` |
| `limits.memory`, `limits.cpus`, `limits.pids` | the field |
| `tunnel.kill_switch` | the field (`tunnel` declared without it) |
| `workers`, `worker.name`, `worker.command`, `worker.max`, `worker.limits`, `worker.shm`, `worker.tmpfs` | `workers` (more than 4 kinds), `workers.<name>`, `workers.<name>.command`, `.max`, `.limits.memory`, `.limits.cpus`, `.limits.pids`, `.shm`, `.tmpfs` |
| `workers.requests` | `requests` (`workers` declared without `requests: true`) |
| `dockerfile.syntax`, `dockerfile.from`, `dockerfile.user`, `dockerfile.expose`, `dockerfile.run`, `dockerfile.add` | `Dockerfile` or `Dockerfile:<line>` |
