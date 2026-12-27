# Installing Family Hub

## Quick start: one command

**You need:**

- a Linux server you are root on: Ubuntu 22.04 or 24.04, or Debian 12 or 13, amd64 or arm64 (arm64 needs ARMv8.2-A
  or newer for MongoDB 8: a Raspberry Pi 5 works, a Pi 4 does not);
- about 4 GB of RAM and 10 GB of free disk for the stack, plus whatever your modules need;
- a domain name for the hub, e.g. `hub.example.com`. Passkeys and the assistants' connectors are bound to it, so
  pick it once. For the default mode (Caddy), its A record (and AAAA, if the server has IPv6) points at the server,
  and ports 80 and 443 reach it from the internet (open them in your cloud provider's firewall too). For Cloudflare
  Tunnel, the domain's zone is on Cloudflare and no port needs to be open.

**Run, on the server:**

```sh
curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash
```

The address serves [`deploy/get.sh`](../deploy/get.sh) of the latest release. To read it first:
`curl -fsSLo get.sh https://familyhub.devxpro.net/install.sh && less get.sh && sudo bash get.sh`.

**It asks** (on the terminal, even though its input is the download):

1. **The public URL**, `https://hub.example.com`. It checks the form and the DNS: in Caddy mode, whether the name
   points at this server, and says how to fix it if not.
2. **The mode:**
   - **Caddy** (the default, for any VPS): Caddy on ports 80 and 443 with a certificate from Let's Encrypt, which it
     renews by itself ([Caddy mode](#caddy-mode)). An e-mail for the Let's Encrypt account is optional.
   - **Cloudflare Tunnel**: no open ports. It runs `hub admin cloudflare connect` and prints the link to authorize,
     then the Cache Rule to create, with your host filled in ([Cloudflare Tunnel](#cloudflare-tunnel),
     [Cloudflare rules](#cloudflare-rules)). The link works only while `cloudflared` waits for it, several minutes; if
     it expires unused, the installer offers a fresh one ("Press Enter for a new link, Ctrl-C to stop"). If the host
     has a DNS record of its own, it asks before the tunnel replaces it (`--overwrite-dns` answers yes).
   - **Your own reverse proxy** on the server ([Proxy mode](#proxy-mode)). The installer prints what the proxy must
     do, with a complete nginx server block and a Caddyfile for your host and port, then checks
     `https://<host>/healthz` through it and says exactly what to fix until the hub answers ("press Enter to check
     again").
3. **UFW**, in Caddy mode when UFW is active: whether to allow 80/tcp, 443/tcp and 443/udp.
4. **The official modules** (below): it shows each one's repository and what its manifest declares (the hosts it
   reaches, its notifications, its secrets), then asks "Install these modules (add them to the allowlist, build and
   start them)? [Y/n]".

**Then it:**

1. checks the server: the system, the architecture and the CPU (on amd64 MongoDB 8 needs AVX, so a CPU without it
   stops the install at once; on arm64 one older than ARMv8.2-A is a warning), RAM and disk (a warning with the
   numbers), and ports 80 and 443 in Caddy mode;
2. installs Docker Engine and its Compose plugin from Docker's own apt repository if Docker is missing (the
   repository's key is checked against Docker's published fingerprint), and refuses a Docker older than 28.0.2; then
   loads the kernel's `wireguard` module, now and at every boot, when the kernel has it, and keeps systemd-networkd
   from deleting the tunnels' rules ([WireGuard for tunnels](#wireguard-for-tunnels));
3. downloads the hub's latest release tag `vX.Y.Z` into a fresh temporary folder and checks that it got the commit
   the repository names for that tag;
4. runs `deploy/install.sh` with your answers ([Install by hand](#install-by-hand) says what it writes), so the stack lands in
   `/opt/family-hub`;
5. builds and starts the stack and waits for the hub;
6. makes it reachable: in Caddy mode it waits up to two minutes for the certificate, in tunnel mode it connects the
   tunnel, waits for cloudflared to register with Cloudflare and asks for `https://<host>/healthz` through Cloudflare,
   in proxy mode it checks your proxy (at the terminal, whatever still fails can be fixed and checked again);
7. adds the official modules you accepted with `deployer allow add` (a repository allowed already with other refs
   goes on to the install, whose plan holds the ref to them) and installs each with `hub admin module install` (what
   **Admin → Install a module** does), one at a time: every step of the build is reported, and each module runs before
   the next starts; one that declares secrets is built and started, and waits for them;
8. prints the link for the first passkey, and the same link as a QR code for your phone's camera.

Open the link on your phone and make the first passkey (the link works once, for 15 minutes). Then sign in, open
**Admin**, and for each installed module pick under **Access → Who can use it** the families that may use it, yours
too: a new module is open to none. **Family → Services** then switches it on and shows the address to connect it from
ChatGPT or Claude. **Admin → Install a module** adds more.

**It succeeds only when everything did** (exit status 0). When the hub cannot be reached from outside (Caddy has no
certificate, the tunnel's authorization was never given, cloudflared does not register or the hub does not answer
through it, the proxy does not answer, or you pressed Ctrl-C while it waited) it says so plainly, prints no setup link
and no "installed", and ends with the command that finishes the job: the same one-liner. When an official module does
not install, the hub stays up and the installer prints the setup link, then names each failed module with its error
and exits with 1: running the same command again installs it again. Ctrl-C anywhere after the questions ends the run
the same way (exit status 1, the command that finishes it); an install of a module that was under way goes on in the
hub.

**Scripted**, with no questions: the answers as flags and `--yes`, e.g.

```sh
curl -fsSL https://familyhub.devxpro.net/install.sh |
  sudo bash -s -- --public-url https://hub.example.com --mode caddy --email ops@example.com --yes
```

`--mode` is `caddy`, `tunnel` or `proxy` (with `--port`, the hub's loopback port, 8080 by default). `--no-modules`
skips the official modules, `--modules-url` takes another list, `--no-ufw` leaves UFW alone, `--overwrite-dns` lets
the tunnel replace a DNS record of the host, `--proxy-ca` names the CA of a proxy certificate browsers do not trust by
themselves ([Proxy mode](#proxy-mode)), `--dir`, `--ref`, `--repo` and `--token-file` go to install.sh, and `--force`
installs on a system that is not supported (with Docker installed beforehand). `bash get.sh --help` lists them all.
`--yes` accepts every default, and the default is yes: **the official modules are installed** (added to the
allowlist, built and started, their declarations printed in the output), and the UFW rules are added. Pass
`--no-modules` with `--yes` to install the hub alone. With `--yes` nobody is at the terminal: an authorization link
that expires, or a proxy that does not answer, ends the run (exit status 1) with the command that finishes it.

**Running it again** is safe: it finds the stack in `--dir`, keeps its `.env`, keys, data, public URL and mode, and
brings it up again. It connects a tunnel that is not connected yet, and checks one that is, end to end: when the hub
does not answer through it, cloudflared is restarted and checked again, and a tunnel that still does not work ends
the run with 1. It prints a setup link only while there is no superadmin. The official modules: `data/official-modules`
records each one the installer asked about and what became of it, so a run offers only the modules it has not asked
about yet, installs again without asking those you accepted that did not install, and leaves the rest alone: one that
is there stays at its version (updates are **Admin → the module → Update**), and one you removed in Admin is not added
back. Over a stack whose `src/` predates `hub admin module install` (v1.15.0 or older) it adds them to the allowlist
only and says to upgrade. It does not upgrade `src/` ([Upgrades](#upgrades)) or switch modes (each mode's section says
how).

It sends nothing anywhere: the only connections are the downloads above (Docker's apt repository, the hub's GitHub
repository, the official-modules list and each offered module's `hub-module.yaml`, read with a shallow `git clone`
that fetches that file alone), the deployer's clones and builds of the modules you install, and, in Caddy mode,
Caddy's to Let's Encrypt; in tunnel mode, `cloudflared`'s to Cloudflare, and the installer's check of
`https://<host>/healthz` through Cloudflare (resolved with Cloudflare's DNS over HTTPS, `1.1.1.1`, when this server's
resolver does not know the new name yet).

### The official modules

The hub's repository names no module. The installer reads a list from
`https://familyhub.devxpro.net/modules.txt` (published by the project's site from its module catalog; `--modules-url`
takes another https address), shows the names with what each module's manifest declares (`egress`, which the hub does
not enforce, `notify` and `secrets`), and asks before it installs anything. A list it cannot read never stops the
install: it warns and goes on. Each module you accept is added to the allowlist and installed from the first ref of
its entry, one at a time (on a small server the first build of each takes a few minutes); a module that declares
deploy secrets is built and started and says it waits for them: set them in **Admin → the module → Secrets**. Your
answer is kept in `data/official-modules` (see "Running it again"). The format is one allowlist entry per line, with
an optional name after `#`:

```
# lines starting with # are comments
github.com/example/notes@main            # Notes
github.com/example/tasks@main,stable     # Tasks
```

**The allowlist is the trust boundary** ([Which repos the deployer may build](#which-repos-the-deployer-may-build)):
an allowed repo's code runs on your server with the hub's trust, at any commit its listed refs reach. Adding the
official list means trusting its publisher, and whoever can push to those repos' listed refs, with that. If you do
not, answer no (or pass `--no-modules`) and allow repos one by one. `docker compose exec deployer deployer allow
list` shows the result and `allow remove` takes an entry out.

## The stack

The hub runs as one Docker Compose stack in one folder. Everything it keeps is under that folder, so it moves to
another server with `tar`. Any Linux host with Docker 28.0.2 or later and the Compose plugin works (install.sh
refuses an older engine: the firewall relies on a rule Docker added in 28.0.2, see SECURITY.md); no ports need to be
open when Cloudflare Tunnel is the front door.

## What the folder holds

```
/opt/family-hub/                 (any path)
  compose.yml                    includes src/deploy/compose.yml (written once by install.sh)
  .env                           settings and the Mongo passwords, 0600
  src/                           this repo (a clone at a branch or tag)
  data/hub/                      keys/ (identity, deploy, settings and push relay keys, identity.jwks, deploy.pub),
                                 admin.sock, mongo.uri
  data/mongo/, data/mongo-key/   the hub's MongoDB (replica set rs0) and its keyfile
  data/tunnel/                   cloudflared config.yml, credentials.json, tunnel.json, 0600
  data/deployer/                 state.json, allowlist.yaml, github-token, secrets/, jobs/, work/, jwks/ (the modules' copy of identity.jwks),
                                 runtime.json, tunnels.json (the hub's tunnels without their keys, once it sent any),
                                 tunnel/ (only with tunnels: their keys, 0600, and the tunnel daemon's files)
  data/modules/<id>/             each module's /data and its database
  data/caddy/                    Caddy mode: Caddy's certificates and ACME account (data/), its config/, root 0700
  data/official-modules          the official modules the installer asked about, and what became of each (root, 0600)
  run/deployer.sock              the deployer's socket, recreated on every start
```

The services are `hub` (container `fh-hub`), `mongo` (`fh-mongo`), `deployer` (`fh-deployer`) and `cloudflared`
(`fh-cloudflared`, left out in proxy and Caddy mode), and in Caddy mode `caddy` (`fh-caddy`, on the host's network).
The networks are `fh-edge` (hub and cloudflared), `fh-core` (hub and Mongo,
internal) and `fh-deploy` (the deployer's egress for git). The deployer creates `fh-mod-<id>` networks for modules.

The deployer holds the Docker socket, which is root on the host; whoever controls that container controls the server.
It still runs with `cap_drop: [ALL]` and four capabilities back (`CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `FSETID`), a
read-only root file system and `no-new-privileges`, as hygiene. The firewall's `NET_ADMIN` lives only in a one-shot
helper container it starts.

The core services have memory and pids limits (hub 256 MiB, Mongo 2 GiB, deployer 1 GiB, cloudflared and Caddy 256 MiB). Mongo runs
with a read-only root and no capabilities beyond the ones its entrypoint needs to switch to its own user.

## Networks

Two address ranges are fixed, and the hub's edge rules depend on both:

| Range | Default | Setting in `.env` | What it is |
|---|---|---|---|
| `fh-edge` | `10.230.0.0/24` | `FH_EDGE_SUBNET` | pinned in `compose.yml` with `ipam`. The hub believes `CF-Connecting-IP` and `X-Forwarded-For` only from a peer in it (cloudflared; in proxy mode the Docker gateway, where published-port traffic comes from). The hub deletes both headers from any other peer, so a stranger cannot choose the address that rate limits and the audit see |
| module pool | `10.231.0.0/16` | `FH_MODULE_POOL` | one IPv4 prefix, not a list: the deployer hands each module network a /24 from it (`FD_SUBNET_POOL`), and two prefixes stop it at start. The hub answers 403 to every request from a peer in it: modules never call the hub |

Both come from `.env` into `compose.yml`, so the hub's settings and the networks cannot drift apart. Change them only on
a clash with the host's own networks, before the first start, and keep them from overlapping each other (the hub
refuses to start if they do). Docker keeps a network's address range, so after changing `FH_EDGE_SUBNET` on a running
stack run `docker compose down` before `up -d`.

## WireGuard for tunnels

The hub can send a module's traffic out through a WireGuard tunnel, for example through a family's home router
(docs/SECURITY.md §5, "Tunnels"). The server needs the kernel's `wireguard` module for that (Linux 5.6 and later have
it; Ubuntu 22.04 and 24.04 and Debian 12 and 13 ship it). The one-command installer loads it now and at every boot when
the kernel has it, writing `/etc/modules-load.d/family-hub-wireguard.conf`; a kernel with WireGuard built in needs
nothing. For an install by hand:

```sh
modinfo wireguard >/dev/null && echo wireguard | sudo tee /etc/modules-load.d/family-hub-wireguard.conf && sudo modprobe wireguard
```

Without the module nothing changes: the hub shows tunnels as not available on this server.

Nothing of the tunnels runs until the hub has one: no container, no file, no rule. With one, the deployer runs a small
daemon in a container of its own, `fh-tunnel-<stack id>`, from the deployer's image: the host's network namespace,
`NET_ADMIN` and `NET_RAW`, a read-only root, no Docker socket and only `data/deployer/tunnel` mounted (the keys,
0600, and the daemon's config and status). It uses, on the host, the interfaces `fhwg-1` to `fhwg-64`, the routing
tables 47001 to 47065 (the last one a blackhole that holds kill-switch traffic whose tunnel is gone), ip rules at
priorities 9000, 9100 and 9200 (protocol 70), and a chain `FAMILY-HUB-TUN` in the filter, mangle and nat tables;
keep these free on a host that runs other VPNs. When the hub removes its last tunnel, all of it goes again (once
nothing is held in the blackhole). `FD_TUNNEL_IMAGE` runs the daemon from another image (development only).

systemd-networkd, where it manages the server's network (Ubuntu's netplan default), deletes when it starts the ip rules
and routes its `.network` files do not name, the daemon's among them. The installer writes
`/etc/systemd/networkd.conf.d/family-hub.conf` so that it keeps them (systemd 249 or later; 246 to 248 keep the routes
only); networkd reads it at its next start, which is when it would delete them, so nothing is restarted. For an install
by hand:

```sh
sudo mkdir -p /etc/systemd/networkd.conf.d && printf '[Network]\nManageForeignRoutingPolicyRules=no\nManageForeignRoutes=no\n' | sudo tee /etc/systemd/networkd.conf.d/family-hub.conf
```

Without it the daemon still puts back what networkd deleted within 15 seconds.

## Workers

A module may declare workers: throw-away containers of its image, one per person (CONTRACT.md, "Workers"). They need
nothing of the install but the kernel's bridge netfilter: the firewall keeps a worker from the rest of its module's
network with rules that see the traffic inside a bridge only while `net.bridge.bridge-nf-call-iptables` is 1 (the
`br_netfilter` module, which the firewall's own rules load). The deployer starts no worker while it is off, and says
so; `sysctl net.bridge.bridge-nf-call-iptables` shows it. A worker of a module that a family put through its tunnel
leaves through that tunnel ([WireGuard for tunnels](#wireguard-for-tunnels)), with the tunnel's kill switch.

## Install by hand

This is what the [one command](#quick-start-one-command) does after its checks and questions.

You need the domain first: passkeys and connector URLs bind to the host of the public URL, so pick it once (e.g.
`https://hub.example.com`).

```sh
d=$(mktemp -d)                     # a new folder only you can write to
git clone --branch vX.Y.Z https://github.com/devXpro/family-hub.git "$d"   # vX.Y.Z: the latest release
sudo "$d/deploy/install.sh" \
  --public-url https://hub.example.com \
  --dir /opt/family-hub            # the default
```

To install from a fork, add `--repo <git url>`.

Clone into a new `mktemp -d` folder, not a fixed path such as `/tmp/family-hub`, which may already exist and belong
to another user of the host. `deploy/install.sh` downloaded alone works too (it clones `src/` itself); it goes into
such a folder as well. The latest release is on the repo's Releases page.

A GitHub token is optional: the deployer needs one only for private module repos on its allowlist (the hub's own repo
is public). Make it a fine-grained token for exactly those repos, with Contents read-only and an expiry; not a classic
token, whose `repo` scope can write to every private repo you can reach. Put it in a file only root reads and add
`--token-file <file>`. It is kept in `data/deployer/github-token`, so every backup holds it too.

`install.sh`:
1. clones the repo into `src/` at its latest release tag `vX.Y.Z` (`--ref <branch|tag>` picks another) with the token,
   if any, sent as an HTTP header, never in a URL; the token is kept in `data/deployer/github-token` (root, 0600),
   where both the deployer and later `git -C src fetch` read it. `src/` is made readable for everyone: it holds code
   only, and Mongo reads its init script from it as uid 999;
2. writes `.env` with fresh Mongo passwords, the Mongo keyfile and `data/hub/mongo.uri`, the last two as the users
   that own their folders (mongod, the hub) through `setpriv` from util-linux; a symlink there stops it;
3. creates `data/` and `run/` with the owners the containers need (hub 10001, mongod 999, deployer root; `run/` is
   group 10001, so the hub reaches the deployer's 0660 socket);
4. writes `compose.yml`, validates it and runs `docker compose up -d --build`;
5. prints the next steps.

It is safe to run again: existing `.env`, keys, keyfile and data are kept. `--no-up` stops before `up`. `--src <dir>`
copies a local checkout instead of cloning. `--caddy` installs [Caddy mode](#caddy-mode) and `--proxy`
[proxy mode](#proxy-mode); without either, the front door is Cloudflare Tunnel.

On the first start Mongo creates its root user and the hub's user, then its health check initiates the replica set;
the hub waits for that and creates its keys in `data/hub/keys/`. After a reboot Docker starts every container at once
(`depends_on` applies only to `docker compose up`), so the hub waits for Mongo to answer as the replica set's primary,
for up to three minutes, instead of exiting; its log says "waiting for Mongo" meanwhile.

## First steps

Run these in the stack folder.

```sh
# 1. The tunnel (skip in proxy and Caddy mode).
docker compose exec hub hub admin cloudflare connect --hostname hub.example.com
docker compose restart cloudflared

# 2. The first passkey: open the link on your phone within 15 minutes.
docker compose exec hub hub admin setup-link

# 3. Which repos, and which refs of them, the deployer may build (see "Which repos the deployer may build").
# Replace the placeholders with a repo you control: the entry below is refused as it stands.
docker compose exec deployer deployer allow add 'github.com/<owner>/<repo>@<ref>,<ref>'

# 4. Everything at a glance.
docker compose exec hub hub admin status
```

5. Install a module: sign in, open Admin → Install a module, enter an allowed repository and a branch, tag or commit
   (examples/hello shows what a module repo holds), check the plan and install. Then Family → Services: switch the
   service on for your family and connect it from ChatGPT or Claude with the address shown there. From the server,
   `docker compose exec hub hub admin module install github.com/<owner>/<repo>@<ref>` does the same.

`hub admin help` lists every admin command. They run inside the hub over `data/hub/admin.sock` and print links to your
terminal only:

| Command | What it does |
|---|---|
| `setup-link` | a one-time link for the first superadmin passkey (only while there is none, or after `reset-access`) |
| `reset-access` | wipes the superadmin's passkeys and sessions and prints a new setup link |
| `cloudflare connect --hostname <h> [--overwrite-dns]` | creates the tunnel and its DNS record (below) |
| `cloudflare disconnect` | deletes the hub's tunnel and its DNS record, after a fresh authorization (below) |
| `module install [--if-missing] [--timeout <d>] <repo>@<ref>` | installs a module as Admin → Install a module does, and waits until it runs (below) |
| `rotate-identity` | replaces the key that signs module calls; the old one stays in `identity.jwks` for 10 minutes |
| `status` | database, superadmin, keys, deployer, modules, tunnel (its words follow the stack's mode) |

**`module install`** takes an allowed repository and one branch, tag or commit: `github.com/<owner>/<repo>@<ref>`
(`<owner>/<repo>` means GitHub; a link to the repo works too). It does what the web's install does, with the same
checks and audit entry (`module.deploy`, without a person: the operator ran it): the deployer fetches the source and
checks the manifest (a repo off the allowlist is refused with the `deployer allow add` command, a fatal finding with
its words), then builds and starts the planned commit, and the command prints each step as it ends ("Building the
image: done (2m14s)", a line a minute while one runs) until the hub shows the module running. Before it builds, it
prints what the manifest declares (egress, notifications, secrets). A failure names the step, shows the end of the
build log and exits with 1, and so does a job that ends well while the hub does not show the module running within 30
seconds (the command names the state it shows). A commit that runs already is not deployed again, and another commit
of an installed module is an update. `--if-missing` leaves a repository that has a module already as it is, whatever
its version: the installer uses it. A module that is there but in the state `failed` is an error either way
(installing it again would not start it): start it in Admin → the module, or read `docker logs fh-mod-<id>`.
`--timeout` (30 minutes by default) bounds the wait; the deployer goes on after it, and the command run again waits for
that same job. A first install of a module that declares deploy secrets ends with "is built and started, and waits
for its secrets": set them in Admin → the module → Secrets. Text from the module's repository or build (its name, a
check's message, the build log) is printed without control characters.

## Which repos the deployer may build

The allowlist is the one thing between a deploy request and code that runs on your server, so list exact repos with the
refs they may deploy from, never a wildcard such as `github.com/example/*`:

```sh
# Replace the placeholders with a repo you control: the entry below is refused as it stands.
docker compose exec deployer deployer allow add 'github.com/<owner>/<repo>@<ref>,<ref>'
docker compose exec deployer deployer allow list
```

An entry is `host/owner/name@ref,ref`. A deploy is accepted only for a commit that one of the listed refs reaches;
without `@…` the repo's default branch is the only ref.

**Protect every listed ref on GitHub** (a branch ruleset or protection that lets only the repo's owner push): the history
of those refs is what the deployer builds and runs, with the hub's trust. Two things make an unprotected ref unsafe:
GitHub shares git objects between a repo and all its forks, so a commit from a fork can be fetched through the
upstream repo by its id; and a collaborator with write access can push to any branch that no rule covers. The refs
list keeps both out of the deployer, but only while the refs themselves can be pushed to by the repo's owner alone.

Removing a repo from the allowlist stops its modules from starting and from rolling back, as well as from building.
A private repo here needs the GitHub token to cover it (see Install).

## Updating modules

A module's releases are annotated tags `vX.Y.Z` on its allowed branch, equal to the manifest's `version`
([CONTRACT.md, "Releases"](CONTRACT.md#releases)). The allowlist needs no entry for them: a tag is a name for its
commit, and that commit must still be one an allowed ref reaches.

- **Admin → the module** shows the update row: "Update: v1.0.0 → v1.1.0" with "What's new" (the release on
  GitHub), or "The latest version, v1.1.0, is installed" with "Check again". A repo without release tags names
  commits (the head of its first allowed branch against the commit that runs). When the deployer cannot read the repo
  (GitHub down, the token gone, the repo dropped from the allowlist) the row is the plain "Update", and the deploy
  form starts at `main`.
- **"Update: ..."** plans the latest tag at once and shows "v1.0.0 → v1.1.0" with both commits; "Update <module>"
  deploys it after the passkey check. A tag whose manifest says another version is refused (`release.version`): fix
  the manifest, tag a new version. "Change the source" takes a branch, a tag or a commit for anything else.
- **The commit that runs is never deployed again**: its plan says "The latest version is already installed" and
  offers no button, and the deployer answers 409 "already installed". Start, stop, "Secrets" and "Roll back" work as
  usual, and a missing image is still rebuilt when the module starts.
- The deployer reads a repo's tags about once a minute per module (a partial clone without checkout, with the GitHub
  token, in `data/deployer/work`); "Check again" reads at once.

Protect the release tags as you protect the listed branches: a tag ruleset on `v*` that lets only you create, move or
delete them (GitHub → the repo → Settings → Rules → Rulesets → New tag ruleset, target `v*`, restrict creations,
updates and deletions, bypass for the repo owner).

## Cloudflare Tunnel

`hub admin cloudflare connect --hostname <host>` needs no Cloudflare API
token:

1. It runs `cloudflared tunnel login` and prints a `https://dash.cloudflare.com/…` link. Open it in a browser signed in
   to Cloudflare, pick the zone of the host and press Authorize. The link works only while cloudflared waits for it:
   several minutes (about ten with cloudflared 2026.11). When it gives up, the command ends with "the Cloudflare
   authorization did not complete"; run it again for a fresh link (the installer offers one by itself).
2. It creates the tunnel `family-hub-<host with dashes>` and writes its credentials to `data/tunnel/credentials.json`.
   A second run reuses that tunnel.
3. It adds the CNAME of the host. If the host already has a DNS record it stops; run it again with `--overwrite-dns` to
   replace that record.
4. It writes `data/tunnel/config.yml` (ingress: the host → `http://fh-hub:8080`, everything else 404).
5. It deletes the account certificate (`cert.pem`): it only ever lived in a temporary directory of the hub container.

The host must be the host of `FH_PUBLIC_URL`. Then `docker compose restart cloudflared`; until the config exists the
cloudflared container exits and Docker retries it, which is expected. A connect or disconnect that is still waiting for
its authorization (after a Ctrl-C, `docker compose exec` leaves it running in the hub) is stopped by the next one; one
that is past its authorization, creating or deleting the tunnel, is left to finish (seconds) and the next one waits for
it, so no tunnel is left half made. Only a link that was shown and expired is "the Cloudflare authorization did not
complete"; a login that fails before it prints the link (no network, no cloudflared) says what failed.

**To remove the tunnel**, run `docker compose exec hub hub admin cloudflare disconnect`. It prints a fresh
authorization link (pick the zone of the host again), then:

1. deletes the host's CNAME to the tunnel (`<tunnel id>.cfargotunnel.com`) through Cloudflare's API, with the token
   inside the new account certificate (`cloudflared` itself cannot delete a DNS record). A record of the host that
   points elsewhere is left alone;
2. deletes the tunnel (`cloudflared tunnel delete -f`, also while the stack's cloudflared still runs it);
3. removes `config.yml`, `credentials.json` and `tunnel.json` from `data/tunnel`, and the certificate.

Then `docker compose stop cloudflared` (or switch the stack to another mode). If you pick a zone that does not hold the
host, it deletes nothing and says to run it again and pick the host's zone. If Cloudflare refuses to delete the DNS
record (or cannot tell the zone's name), the tunnel and its files still go and the command says to delete the CNAME in
the dashboard (the zone, DNS, Records), exiting with 1. If it cannot delete the tunnel (you picked a zone of another
Cloudflare account), it keeps the files, so you can run it again. The audit log's `admin.cloudflare.disconnect` entry
lists what was deleted, also when only part of it was (`result: partial`).

## Cloudflare rules

Two rules in the zone of the host (dashboard, the zone, Rules). The first is required, the second only if needed.

**1. Cache Rule: bypass the cache (required).** Cloudflare caches static-looking URLs (`.pdf`, images, …) by default and
may keep an answer to a request that carried `Authorization`. The hub sends `Cache-Control: no-store` on every answer
and drops the one a module sets, but the edge must not depend on that alone: a cached file would be served to anyone,
without reaching the hub's checks. Create a Cache Rule named `family-hub: never cache`, with a custom filter
expression (Edit expression), cache eligibility **Bypass cache**:

```
(http.host eq "hub.example.com" and (
  starts_with(http.request.uri.path, "/api/") or
  starts_with(http.request.uri.path, "/oauth/") or
  starts_with(http.request.uri.path, "/mcp/") or
  starts_with(http.request.uri.path, "/.well-known/")))
```

Use your host in place of `hub.example.com`. The rest of the host is the SPA's own bundle (`/assets/*`), which is fine
to cache. After saving, check one answer: `curl -sI https://hub.example.com/.well-known/oauth-authorization-server`
should show `cf-cache-status: BYPASS` (or `DYNAMIC`) and `cache-control: no-store`, never `HIT`.

**2. WAF skip rule (only if bot protection blocks an assistant).** If ChatGPT or Claude cannot reach the connector and
the Cloudflare Security Events log shows their requests blocked (the installer says so when Cloudflare answers its
check of `https://<host>/healthz` with a challenge), add a custom rule with action **Skip** (the
remaining custom rules, Managed Rules and Bot Fight / Super Bot Fight, as the plan allows) for the paths
`/oauth/*`, `/.well-known/*` and `/mcp/*`. Do not skip `/api/*`: the SPA's login and the app API keep the edge's
protection. The hub rate-limits and audits behind it either way.

## Proxy mode

With your own reverse proxy (Caddy, nginx, HAProxy) on the host instead of Cloudflare:

```sh
sudo "$d/deploy/install.sh" --public-url https://hub.example.com --proxy --port 8080   # add --token-file <file> for private module repos
```

This adds `src/deploy/compose.proxy.yml` to the stack's `compose.yml`: no cloudflared, the hub published on
`127.0.0.1:${FH_PORT}` only, and the client address taken from `X-Forwarded-For` (believed only from `fh-edge`, where
Docker's gateway delivers published-port traffic, see Networks). The hub uses the right-most address of the header's
last line, the one your proxy appends itself, and ignores anything the client sent in front of it; a value that is not
an IP address counts as the proxy. Your proxy terminates TLS for the host, forwards to `127.0.0.1:8080` and must put
the client's address last in `X-Forwarded-For`: a proxy that passes the client's own header on unchanged lets every
client choose its address for the rate limits and the audit. It must not buffer or compress `/mcp/*` (server-sent
events), must pass WebSocket upgrades through (the `Upgrade` and `Connection` headers: the viewers of live sessions,
docs/CONTRACT.md "Live sessions"), must allow requests and answers of up to an hour (tools may stream for minutes; a
live session lives at most an hour) and bodies of 2 MB (the hub's own limit). Without the header every client shares the proxy's address, and the hub logs a warning once.

The one-command installer prints these requirements with the two configurations below, your host and port filled in, and
then asks your proxy for `https://<host>/healthz` on this server, as a browser would (your certificate checked against
the system's): at `127.0.0.1`, then at each of the server's own addresses (not Docker's bridges), never through the
public DNS, which might point at another server. Until the hub answers it says what to fix: nothing listening on port
443, a certificate that is not valid for the host, a proxy that answers but cannot reach the hub (502), or a server
block that is missing or forwards elsewhere. At the terminal you fix it and press Enter to check again; with `--yes` the
run ends with the command that finishes it. A proxy whose certificate browsers do not trust by themselves, on purpose
(Cloudflare's Origin CA behind Cloudflare's proxy, a CA of your own), passes with `--proxy-ca <that CA's certificate,
PEM>`: the check then trusts that CA too.

Caddy gets and renews the host's certificate by itself and sets `X-Forwarded-For` and `X-Forwarded-Proto`:

```
hub.example.com {
	reverse_proxy 127.0.0.1:8080 {
		flush_interval -1
	}
}
```

nginx, a `map` and a complete `server` block of their own (e.g. `/etc/nginx/conf.d/family-hub.conf`, which nginx
reads inside its `http` block), with the paths of a certificate issued for the host (here certbot's):

```
map $http_upgrade $connection_upgrade {
	default upgrade;
	''      close;
}

server {
	listen 443 ssl;
	listen [::]:443 ssl;
	server_name hub.example.com;
	ssl_certificate     /etc/letsencrypt/live/hub.example.com/fullchain.pem;
	ssl_certificate_key /etc/letsencrypt/live/hub.example.com/privkey.pem;
	client_max_body_size 2m;

	location / {
		proxy_pass http://127.0.0.1:8080;
		proxy_http_version 1.1;
		proxy_set_header Host $host;
		proxy_set_header Upgrade $http_upgrade;
		proxy_set_header Connection $connection_upgrade;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_buffering off;
		proxy_request_buffering off;
		proxy_read_timeout 1h;
		proxy_send_timeout 1h;
		gzip off;
	}
}
```

`$remote_addr` replaces whatever `X-Forwarded-For` the client sent. The `map` and the `Upgrade` and `Connection` lines
pass a live session's WebSocket upgrade on (nginx drops both headers otherwise), and a plain request goes on as before
(`Connection: close`, nginx's default); the hour of `proxy_read_timeout` covers a live session, which the hub pings
every 25 s. Add a `server` on port 80 that redirects to
`https://` if you want plain HTTP to land somewhere.

HAProxy (`option forwardfor` adds the client's address as a line of its own, after whatever the client sent):

```
frontend hub
	mode http
	bind :443 ssl crt /etc/haproxy/certs/hub.example.com.pem
	option forwardfor
	timeout client 1h
	default_backend hub

backend hub
	mode http
	timeout connect 5s
	timeout server 1h
	server hub 127.0.0.1:8080
```

To switch an existing stack, edit the `include` list in `compose.yml` (uncomment the proxy line, or comment it) and
run `docker compose up -d --remove-orphans`.

## Caddy mode

Caddy mode is proxy mode with the stack's own reverse proxy: [Caddy](https://caddyserver.com) on the server's ports
80 and 443 gets a certificate for the host from Let's Encrypt, renews it well before it expires, redirects plain HTTP
to HTTPS and serves HTTP/3 on UDP 443. It is the installer's default, and it needs nothing but a VPS whose ports 80
and 443 the internet reaches.

```sh
sudo "$d/deploy/install.sh" --public-url https://hub.example.com --caddy [--acme-email ops@example.com]
```

This includes `src/deploy/compose.proxy.yml` and `src/deploy/compose.caddy.yml`: everything proxy mode does (no
cloudflared, the hub on `127.0.0.1:${FH_PORT}`, the client address from `X-Forwarded-For`), plus the `caddy` service
(`fh-caddy`, an image pinned by digest) with `src/deploy/caddy/Caddyfile`. Its certificates and ACME account live in
`data/caddy/data`, so a backup or a move of the folder keeps them.

- **DNS first.** The host's A record (and AAAA, if the server has IPv6) must point at the server before Caddy can get
  a certificate: Let's Encrypt connects to port 80 or 443 of every address the name has. Caddy retries by itself;
  `docker compose logs caddy` says why it fails meanwhile. The one-command installer waits two minutes for the
  certificate; without one it prints no setup link and exits with 1, and the same command run again finishes (at the
  terminal you can fix the DNS or the ports and press Enter to check again instead).
- **The e-mail** (`--acme-email`, `FH_ACME_EMAIL` with `FH_CADDY_TLS=acme-email`) is the ACME account's contact and
  optional. Let's Encrypt no longer sends expiry warnings; Caddy renews on its own.
- **The client address.** Caddy runs on the host's network, so it sees every client's own address, IPv4 or IPv6. (On a
  Docker bridge with published ports, Docker's userland proxy would hand IPv6 clients over from the bridge's gateway,
  and every IPv6 client would share one address in the rate limits and the audit.) Caddy trusts no proxy in front of
  it: it sets `X-Forwarded-For` to the client's address and drops what the client sent, and also drops
  `CF-Connecting-IP` and `X-Real-IP`. The hub believes the header only from `fh-edge`, where Docker's gateway delivers
  the published loopback port, exactly as in proxy mode (see Networks).
- **What Caddy adds and leaves alone.** HSTS (a year) on answers that have none (the hub sets it on its pages), no
  `Server` header, no compression, no buffering (`flush_interval -1`, for the MCP streams) and no cache: this Caddy has
  no cache module, and the hub sends `Cache-Control: no-store`. Body limits, security headers and timeouts are the
  hub's own. The admin endpoint is off (on the host's network it would listen on the host's `localhost:2019`), so a
  change is a restart: `docker compose up -d caddy`.
- **Caddy's container** runs as root with every capability dropped but `NET_BIND_SERVICE`, a read-only root file
  system, `no-new-privileges`, 256 MiB and 128 pids.
- **Tests without a public domain.** `--caddy-tls staging` takes Let's Encrypt's staging CA (real ACME, untrusted
  certificates) and `--caddy-tls internal` Caddy's own CA (`data/caddy/data/caddy/pki/authorities/local/root.crt`),
  for a machine the internet cannot reach. Never on a real hub.

**Firewalls.** Caddy listens on the host itself, so the host's firewall decides who reaches it:

- **UFW** must allow `80/tcp` and `443/tcp`, and `443/udp` for HTTP/3. The installer offers to add those rules when
  UFW is active (`ufw allow 80/tcp`, `ufw allow 443/tcp`, `ufw allow 443/udp`).
- **firewalld, an nftables ruleset of your own, or the cloud provider's firewall** (security groups and the like,
  outside the server): open the same ports there yourself.
- **The hub's own firewall** (the deployer's `FAMILY-HUB` and `FAMILY-HUB-INPUT` chains, docs/SECURITY.md) filters
  only connections that start in the module, build and stack networks. It never touches connections from the
  internet to ports 80 and 443, or Caddy's to the hub (from the host to Docker's published loopback port; the hub's
  answers are replies, which pass).
- **Docker and UFW:** ports Docker publishes bypass UFW, since Docker writes its own iptables rules. The stack publishes
  only `127.0.0.1:${FH_PORT}`, which nothing outside the server reaches either way.

To switch an existing stack to Caddy mode, set `FH_CADDY_TLS` and `FH_ACME_EMAIL` in `.env` if the defaults (Let's
Encrypt, no e-mail) do not suit you, create `data/caddy/data` and `data/caddy/config` (root, 0700), uncomment both lines in the
`include` list of `compose.yml` and run `docker compose up -d --remove-orphans`. For a stack that used the tunnel,
also point the host's DNS record at the server instead of the tunnel.

## Native apps

A native app is a program of your own on a computer or phone that connects to the hub with OAuth, the way an
assistant's connector does, and then calls the app API of a module (`http.api`, docs/CONTRACT.md). The hub accepts
only the apps that `FH_NATIVE_APPS` in `.env` declares, none by default. Apps are separated by `;`, each
`<id>:<name>[:<ports>[:<schemes>]]`:

- `id`: the `software_id` the app registers with, a lowercase letter and then 1 to 30 lowercase letters, digits or
  `-`;
- `name`: what the consent screen shows, at most 64 characters, without `:` or `;` (quote the whole value in `.env`
  when a name has spaces);
- `ports`: the only loopback ports the app's redirect may use, separated by `,`; none allows any port (RFC 8252
  §7.3);
- `schemes`: the app's private-use URI schemes (RFC 8252 §7.1), lowercase reverse-DNS names with a dot, separated by
  `,`; the app may then also return to `<scheme>:/oauth/callback`.

```sh
FH_NATIVE_APPS=desk:Desk:8700:com.example.desk
FH_NATIVE_APPS="desk:Desk on the Mac:8700,8701:com.example.desk;notes:Notes"
```

A wrong value stops the hub at start with a message naming `FH_NATIVE_APPS`. `docker compose up -d` applies a change
(it recreates the hub's container). An app taken out of the list keeps its connections, but its calls to the app API
get 403 and it cannot connect again until it is back; at every start the hub logs an error for each such app with
connections, with the app's id and how many clients, connections and accounts it has
(`docker compose logs hub | grep FH_NATIVE_APPS`).

## The iPhone app

The iPhone app ("Family Hub AI") is another way into the same hub: it signs in with a passkey like the web, and works
with any hub. "Native apps" above is something else (OAuth clients of the modules' app API) and needs nothing here.
**The official app works out of the box:** with nothing in `.env`, the hub serves its scheme and name. Four settings
link the hub's web pages to an app; each one empty (or unset) takes the official app's value, and `off` sets none.

**Connecting the app needs no domain built into the app and no `FH_APPLE_APP_IDS`.** The app opens the hub's own page
`/connect-app` in a system browser sheet, the person signs in there with their passkey and agrees, and the sheet hands a
one-time code back to the app through `<FH_APP_SCHEME>://connect?…` (OAuth for native apps with PKCE; see
docs/SECURITY.md, "App connect"). So **`FH_APP_SCHEME` is what it needs**, and it is the official app's `familyhub`
unless you set it. With `FH_APP_SCHEME=off`, `/connect-app` says that this hub has no app set up, and the app cannot
connect to it at all (the older connection paths are off): that is how you keep the app away from a hub. The other three
settings only add buttons and hints to the web pages.

```sh
FH_APP_SCHEME=familyhub        # the default (empty is the same); off turns the app off
FH_APP_STORE_URL=https://apps.apple.com/app/id1234567890      # none by default; off is none too
FH_APP_NAME=Family Hub AI      # the default (empty is the same); off: "the app"
FH_APPLE_APP_IDS=ABCDE12345.com.example.familyhub     # only for an app with this hub's domain built in, see below
```

- `FH_APP_SCHEME`: the app's custom URI scheme, without `://` (lower case: a letter, then letters, digits, `+`, `-`
  or `.`; not `http`, `https`, `javascript` and the like), `familyhub` by default, or `off`. It turns on `/connect-app`
  (and the discovery document's `app.scheme`, which the app reads), and on an iPhone or iPad the
  done screen of a join page offers "Open in the app" (a tap only opens `<scheme>://open?hub=<this hub>&kind=connect`:
  the hub's address, no token, nothing copied, because any app may claim a scheme). On a computer the passkeys page's
  "Connect the app" shows a QR code of the same link for the phone's camera; on an iPhone it opens the app. The
  hub's first join screen, the device-link sheet and a recovery link offer nothing about the app.
- `FH_APP_STORE_URL`: the app's App Store page, `https://apps.apple.com/…/id<number>` (a country and a name in the
  path are fine), or empty or `off` for none, the default. With it, the done screen of a join page on an iPhone or iPad
  offers "Get the app", and Safari on an
  iPhone shows Apple's Smart App Banner for that app (`<meta name="apple-itunes-app" content="app-id=<number>">`) on
  every page of the hub.
- `FH_APP_NAME`: the app's name as the person sees it under its icon, 1 to 40 characters, none of `/ : @ < >`;
  `Family Hub AI` by default. The `/connect-app` consent uses it ("Connect Family Hub AI to your account?"); with `off`
  the consent says "the app". If you build an app of your own, set its scheme and its name.
- `FH_APPLE_APP_IDS` (optional, **only for an app you build yourself** with this hub's domain in its Associated
  Domains, `applinks:<host>` and `webcredentials:<host>`): the app ids, `<TEAMID>.<bundle id>` separated by `,`, that the
  hub names in `https://<host>/.well-known/apple-app-site-association`. The published app has no associated domains and
  uses no such file, so **leave it empty** for it: the path then answers 404 and nothing depends on it. If you do set
  it, `/join` links open your build and its passkeys use this domain.

The hub checks each value at start and refuses to start on a wrong one, naming the variable. `docker compose up -d`
applies a change. The settings reach the web app as `<meta name="fh-app-scheme">`, `<meta name="fh-app-store-url">` and
`<meta name="fh-app-name">` in its page.

Only if you set `FH_APPLE_APP_IDS`: Apple's CDN, not the iPhone, fetches the association file, over https, and follows no redirect: the hub answers the
exact path with `200` and `application/json` itself, and the edge must not redirect it either (a Cloudflare rule that
redirects the host, or a proxy that adds a path). The Cache Rule above already covers `/.well-known/*`; if bot
protection blocks Apple's fetcher, the WAF skip rule for `/.well-known/*` lets it through. Check with
`curl -sI https://hub.example.com/.well-known/apple-app-site-association` (expect `200` and
`content-type: application/json`). Apple's CDN keeps its copy for a while, so a change of `FH_APPLE_APP_IDS` reaches
the phones late.

### App Attest

The app connect takes a code only from a genuine copy of an allowed iOS app, which the app proves with Apple's App Attest
(the check is offline: the hub needs no access to Apple and stores nothing). It is on by default, for the official app,
so **if you use the official "Family Hub AI" from the App Store or TestFlight, you set nothing.** Discovery says
`"app_attest": true` and the app sends its attestation with the exchange.

```sh
FH_APP_ATTEST_APP_IDS=ABCDE12345.com.example.familyhub,FGHIJ67890.com.example.familyhub.beta
FH_APP_ATTEST_DEVELOPMENT=off
```

- `FH_APP_ATTEST_APP_IDS`: the allowed apps, `<TEAMID>.<bundle id>` separated by `,`. Default: the official app,
  `V79UBK43S9.com.devxpro.familyhub`. **You need it only if you build your own copy of the app** under your own Apple
  team: list your ID instead of, or next to, the official one. `none` switches attestation off: the app connect then
  works as before, with no proof of the app, for every app, the iPhone app too, so never use it to let an Android app
  in (with `FH_APP_ANDROID_CERT_DIGESTS` the hub refuses `none`; see The Android app). A malformed ID stops the hub at
  start, naming the variable.
- `FH_APP_ATTEST_DEVELOPMENT`: `on` or `off` (default). Apps run from Xcode on a device attest in Apple's development
  environment, which the hub refuses unless this is `on`. **You need it only to test such builds** (yours, from Xcode);
  TestFlight and App Store builds are production. The simulator cannot attest at all, so a hub with attestation on
  cannot be connected from it. Leave it off on a hub other people use.

A refused attestation is `400 attestation_invalid` and does not use the code up. The hub logs `auth: an app connect
attestation was refused` with the name of the failed check (`app` is another app, or a copy built under another team;
`environment` is a development build while the switch is off; `body` is an app too old to attest, or another client)
and the client address. docs/SECURITY.md, "App connect", says what it stops and what it does not.

The app needs nothing else from the operator. Every hub serves `https://<host>/.well-known/family-hub`, a small public
document the app reads before it signs in (the hub's name, release and API level, the sign-in facts the web app shows
anyway, and the two app links), and accepts the app's own session header. People connect the app themselves: from the app, through the hub's
`/connect-app` page in a system sheet (a person who already has an account), or with an invite, "Connect a device" (a device link from the passkeys page), or a recovery link an owner makes for a
person who lost their passkeys (the person's AI connections stay, and the notice they see once afterwards lists them with
"Disconnect all"; while the link is pending, they see a read-only banner). Where you are signed in lists the app's sessions
next to the browsers'.

**For a demo server only:** `FH_OPERATOR_LINKS=on` adds
`printf '%s\n' "$TOKEN" | docker compose exec -T hub hub admin issue-link device <person-id>`, a device link made from a
43-character base64url token you supply (empty input makes a random one), so a demo that is reset every night can hand
app reviewers the same links again. It prints the link to you only. Leave it `off` (the default) on a real hub. Whoever
holds a token becomes that person: on a demo that is the superadmin, with the superadmin's full role, so **a demo server
must hold nothing else** (no real family, no real module data).

**For a demo server only, too:** `FH_APP_CONNECT=off` (default `on`) takes app connect away. A review device can have no
iCloud Keychain, and a passkey made on the hub's web page in the system sheet is then not a safe bet. With `off`:

- `/.well-known/family-hub` has no `app_connect` and no `app_attest` (App Attest guards the app connect's exchange, so
  it goes too), and `app` has no `scheme`. The routes `POST /api/me/app-connect` and `POST /api/auth/app-connect/token`
  are not there (`404`), and `/connect-app` says that no app is set up, as with `FH_APP_SCHEME=off`. "Open in the app"
  of the web pages goes with the scheme.
- The iPhone app takes the path it had before app connect: **the reviewer pastes a one-time device link** (the
  `FH_OPERATOR_LINKS` links above) into the app, on its first screen or after "I already have an account". The app
  redeems the link itself: it makes its own key for the hub, kept behind Face ID or the passcode, and gets a session
  with the `Authorization: Session` header. There is no web passkey and no password.
- Device links, operator links, recovery links and the app's sessions work as before.

Leave it `on` on a real hub: with `on` the app signs in through the hub's page, and its attestation proves it is the
genuine app.

## The Android app

An Android app connects to the hub the way the iPhone app does once you name it with two settings. Nothing is on by
default: a hub without them serves no Android app, never contacts Google, and its documents and pages are the same
as without this feature.

```sh
FH_APP_BUNDLES=ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp,android:com.example.familyhub
FH_APP_ANDROID_CERT_DIGESTS=9F:86:D0:81:88:4C:7D:65:9A:2F:EA:A0:C5:5A:D0:15:A3:BF:4F:1B:2B:0B:82:2C:D1:5D:6C:15:B0:F0:0A:08
```

- `android:<applicationId>` in `FH_APP_BUNDLES` ("Pushes and calls" below): the app's applicationId. Alone, it lets
  the app's phones register for confirmations and device-sealed forms (docs/PUSH.md, "Android"), and nothing else:
  such an app signs in only with an invite, a device link or a recovery link.
- `FH_APP_ANDROID_CERT_DIGESTS`: the SHA-256 digests of the certificates the app is signed with, separated by `,`
  (at most 10): 64 hexadecimal digits, or 32 pairs separated by colons, either case, as `apksigner verify
  --print-certs` and the Play Console print them. Set without an `android:` entry, or malformed, it stops the hub at
  start, naming the variable.

With both:

- **App connect takes the Android app.** The exchange then also accepts Android Key Attestation, the Android app's
  proof that it is the genuine app on a phone with a locked, verified system (docs/SECURITY.md, "App connect");
  discovery says `"android_key_attestation": true`. The iPhone app's App Attest works as before. The Android app opens
  the same `/connect-app` page and comes back through the same `FH_APP_SCHEME`, so it must use the hub's scheme
  (`familyhub` unless you set another). Chrome marks the Custom Tab the page opens in as `cross-site`, with the app as
  its referrer (`android-app://<applicationId>/`): the hub serves `/connect-app` to that request too, and still
  refuses every other cross-site one (docs/SECURITY.md, "App connect").
- **The hub fetches Google's revocation list**, `https://android.googleapis.com/attestation/status`, at start and
  then once an hour to once a day, as its `Cache-Control` says: allow the hub's outgoing HTTPS to
  `android.googleapis.com`. Until the first list loads, Android app connect is refused (the iPhone's is not). Check
  with `docker compose logs hub | grep "attestation status list"`: `loaded` with the number of entries is good;
  `did not load` or `stale` says why not. The hub fetches it only while app connect is on (`FH_APP_CONNECT`).
- **Never set `FH_APP_ATTEST_APP_IDS=none` for Android.** The Android app does not need it, and it would switch App
  Attest off for the iPhone app: with an Android app the hub refuses to start with `none`. Leave it at its default
  (or your own iPhone apps).
- **`https://<host>/.well-known/assetlinks.json`** names the app (Digital Asset Links, Android's counterpart of
  `FH_APPLE_APP_IDS`'s file), so an Android app with this hub's domain in its manifest opens `/join` links itself. It
  is harmless for one without, which ignores it. The edge rules of the iPhone's file apply: the exact path answers `200`
  and `application/json` without a redirect, the Cache Rule above covers `/.well-known/*`, and if bot protection
  blocks Google's verifier, the WAF skip rule lets it through. Check with
  `curl -sI https://hub.example.com/.well-known/assetlinks.json`.
- **The web pages** get `<meta name="fh-app-android" content="on">` next to the scheme, so the sign-in pages offer
  "Open in the app" on Android phones as on an iPhone, and the passkeys page's QR code for any phone's camera. The
  web build must carry a gatekeeper UI package that knows the tag; with an older one Android phones see no app button,
  as before, and connect from the app itself.

**What to ask the app's publisher for:** the applicationId, and the SHA-256 of every certificate the app reaches phones
signed with. With Google Play App Signing that is the **app signing key** (Play Console, "App integrity"), not the
upload key; list the upload key too only if phones also run builds you install yourself, and both the old and the new
key while a signing key rotates. A wrong or missing digest refuses the genuine app (`attestation_invalid`, the hub's
log names the check `app`); a digest of someone else's app would let that app in, so take them only from the
publisher. Before you add the Android app, read docs/PUSH.md, "Android": every iPhone on the hub needs Family Hub AI
1.4.0 or later.

## Upgrades

```sh
git -C src fetch --tags
git -C src tag -l 'v*' --sort=-v:refname | grep -v -- - | head -n 3   # the newest releases (no -rc); notes on GitHub
git -C src checkout vX.Y.Z                            # the release to run
docker compose up -d --build
```

An upgrade goes from one release tag to a newer one, not to the tip of `main`. A stack installed from a branch
(`--ref main`) moves to a release the same way; to stay on the branch, run
`git -C src pull` instead of the checkout.

**From v1.15.0 or earlier**, run the last line this way, once:

```sh
docker compose stop deployer     # it stops the modules too; left running, it would undo the rules below in a minute
net=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Subnet}}')   # Docker's default bridge
for c in FAMILY-HUB FAMILY-HUB-INPUT; do
  for p in udp tcp; do sudo iptables -I "$c" -s "$net" -p "$p" --dport 53 -j RETURN; done
done
docker compose up -d --build     # the new deployer puts its own rules in their place and starts the modules again
```

The deployer of those releases drops DNS from Docker's default bridge, where the stack's images build, to a private
resolver. On a host whose resolver is systemd-resolved with a private upstream (most cloud images outside Azure, a VM,
a server at home that asks its router) a plain `docker compose up -d --build` stalls at its first downloads (`go mod
download`) or fails after a few minutes, for example with `npm error Exit handler never called!` from the web build.
Nothing is broken then: the old stack keeps running, so run the lines above. They let only the build's DNS through,
and only until the new deployer starts; elsewhere they change nothing. The one-command installer of v1.15.0 and earlier only added the
official modules to the allowlist: run the one-liner again after the upgrade and it installs them (it asks first,
unless a run of it was told yes already).

The hub's data, keys and sessions survive. Pending consent screens (10 minutes) are lost on a restart.

The hub and deployer Dockerfiles use no BuildKit cache mounts, so every upgrade downloads the Go and npm dependencies
again and takes a little longer. That is on purpose, as defence in depth: module builds run on a BuildKit of their own,
and the stack's own images never read a cache mount they could have touched. Do not add `--mount=type=cache` back to
`deploy/*.Dockerfile`.

## Pushes and calls

Modules that declare `notify` send alerts and calls to the people's iPhones and Apple Watches through the official
app (docs/PUSH.md). Apple delivers pushes only from the key of the team that signs the app, so the hub sends them
through that team's push relay; the relay sees device tokens and sealed bytes, never the text.

```sh
FH_PUSH_RELAY=https://push.devxpro.net    # the default; "off" turns pushes off
FH_APP_BUNDLES=ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp
```

- `FH_PUSH_RELAY`: the relay's origin, without a path (`https`; plain `http` only for `localhost`), or `off`. With
  `off` every item of a module ends `refused` (`disabled`), devices cannot register (409 `push_off`) and the discovery
  document says `"push": false`, so the app offers no notifications.
- `FH_APP_BUNDLES`: the app whose devices may register, per platform. Change it only for a build of the app of your
  own, which then needs a relay that holds your team's APNs key (`cmd/pushrelay`, `deploy/pushrelay/`). To let an
  Android app's phones in, add `android:<applicationId>` to the whole list, which replaces the default (e.g.
  `ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp,android:com.example.familyhub`); no default
  names one. An Android phone then registers for confirmations and forms sealed to the device, and for pushes
  through FCM (docs/PUSH.md, "Android"). Before you add it, every iPhone on the hub must run Family Hub AI 1.4.0 or
  later (older versions fail to read a device list with an Android phone). Taking the entry out again stops those
  phones' device keys only: the Android app stays signed in, so delete its passkey to cut a phone off. Never set
  `FH_APP_ATTEST_APP_IDS=none` to let an Android app in: it switches App Attest off for the iPhone app too. To let the
  Android app connect the way the iPhone app does, add its signing digests too ("The Android app" above).
- `FH_PUSH_RELAY_ANDROID`: the relay of the Android app's pushes, when it is not `FH_PUSH_RELAY`'s (empty, the
  default: the same relay). The Android app's publisher runs it with their Firebase project's service account; the
  iPhone app's relay usually has none, so set it to the relay that publisher names. Same rules as `FH_PUSH_RELAY`, and
  only with pushes on. The hub reads that relay's `GET /v1/info` (`FH_PUSH_RELAY`'s when it is empty) and says `fcm`
  in its discovery document only while the relay lists the Android app: left at an iPhone-only relay, Android phones
  register no push token and confirm from the app's list.
- The hub signs its requests to the relay with `data/hub/keys/push-relay.key`, which it makes at its first start
  (Ed25519, 0600), and makes the call capabilities with `data/hub/keys/call-cap.key` (32 random bytes, 0600). Both are
  in the folder, so the backup below covers them; a lost relay key is made again and changes nothing but the hub's
  rate-limit bucket at the relay, a lost capability key only ends the calls ringing then. The devices' seal keys are
  kept sealed with `settings.key`: losing that one means the app has to register its devices again.
- The hub reaches the relay over HTTPS from its own container; nothing comes in from it.

## Alerts

The admin alerts check only the modules you switch on in Admin → Alerts; none is watched until you pick them there.

The hub seals the alerts' Telegram bot token with `data/hub/keys/settings.key`, which it makes at its first start.
Back the key up with the folder as usual: without it the token has to be entered again.

## Moving the folder

Never run two copies at once: both would serve one tunnel, and Cloudflare would split the traffic between them.

```sh
cd /opt/family-hub && docker compose down          # the deployer stops every module first (up to 120 s)
umask 077                                           # sudo keeps it: the archive is root's alone
sudo tar --numeric-owner -cpzf /root/family-hub.tgz -C /opt family-hub
# copy it into /root on the new server, encrypted in transit (scp, rsync over ssh), then there:
sudo tar --numeric-owner -xpzf /root/family-hub.tgz -C /opt
cd /opt/family-hub && docker compose up -d --build
sudo rm /root/family-hub.tgz                        # on both servers: it holds every secret
```

Copy it straight into `/root` on the new server; a copy that passes through a home folder or `/tmp` is deleted there
too.

`-p` keeps the modes and `--numeric-owner` keeps the owners the containers need as numbers: without it tar maps owners
by name, and on a host where uid 999 or 10001 means another user, `data/mongo`, `data/hub` or a module's `db/` would
come out owned by the wrong one. Use it on both sides, and extract as root. On start the deployer rebuilds missing module images from the
recorded commits, re-applies its firewall and starts the modules; the tunnel comes up under the same name. A new server
must have the same Docker setup (the `docker` group is not needed: the deployer runs as root).

## Backup

The folder is the backup unit. For a consistent copy stop the stack for a moment:

```sh
umask 077                                           # sudo keeps it: the archive is root's alone
docker compose down && sudo tar --numeric-owner -cpzf /backup/family-hub-$(date +%F).tgz -C /opt family-hub && docker compose up -d
```

Restore with `sudo tar --numeric-owner -xpzf <archive> -C /opt`, again as root.

Treat the archive as secret: it holds `.env`, the hub's keys, the tunnel credentials and every module's data and keys.
Encrypt every copy that leaves the host (age or gpg), with the key kept apart from the backups.
Without a stop, `data/mongo` may be caught mid-write; a `mongodump` through `docker compose exec mongo` with the root
password from `.env` is the online alternative for the hub's database.

## Settings

The hub reads `FH_*` variables (compose.yml sets most of them):

| Variable | Default | Meaning |
|---|---|---|
| `FH_PUBLIC_URL` | required | the origin: OAuth issuer, passkey domain, base of links. https; plain http only for localhost |
| `FH_LISTEN` | `:8080` | the listener inside the container |
| `FH_DATA_DIR` | `/data` | keys, admin socket |
| `FH_ADMIN_SOCKET` | `<FH_DATA_DIR>/admin.sock` | the admin socket |
| `FH_MONGO_URI_FILE` | required | the file with the Mongo connection string (`/data/mongo.uri`) |
| `FH_MONGO_DATABASE` | `familyhub` | |
| `FH_DEPLOYER_SOCKET` | `/run/family-hub/deployer.sock` | |
| `FH_CLIENT_IP` | `cf-connecting-ip` | `cf-connecting-ip`, `x-forwarded-for` (proxy mode) or `remote` |
| `FH_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `FH_TUNNEL_DIR` | `/etc/cloudflared` | data/tunnel, the same path in the hub and in cloudflared |
| `FH_TUNNEL_SERVICE` | `http://fh-hub:8080` | where the tunnel sends traffic |
| `FH_CLOUDFLARED` | `cloudflared` | the CLI `cloudflare connect` runs (in the hub image) |
| `FH_EDGE` | empty | what serves the hub, `tunnel`, `proxy` or `caddy`: the compose files set it for each mode, and only the words of `hub admin status` depend on it |
| `FH_TRUSTED_PROXIES` | `10.230.0.0/24` | comma-separated CIDRs or addresses: the peers whose `CF-Connecting-IP` and `X-Forwarded-For` are believed. Any other peer loses both headers. Compose sets it from `FH_EDGE_SUBNET` |
| `FH_MODULE_POOL` | `10.231.0.0/16` | ONE IPv4 prefix (not comma-separated): the module networks. A request from a peer in it gets 403. Must not overlap `FH_TRUSTED_PROXIES` (the hub refuses to start). Compose also gives it to the deployer as `FD_SUBNET_POOL`, which takes one prefix and stops at start on two |
| `FH_CONSENT_STEPUP` | `stepup` | `stepup`: approving a NEW connector grant needs a fresh passkey assertion (signing in counts for 5 minutes, so a connector added right after login is one click; reconnecting an existing grant is always one click). `off`: approval is one click always |
| `FH_OAUTH_TXN_BINDING` | `on` | `on`: a consent transaction is bound to the browser that started it (the `__Host-fh_txn` cookie), so an authorize link sent to someone else's browser cannot be approved there. `off` drops the binding (only if an assistant window that loses the cookie cannot connect) |
| `FH_OAUTH_CONNECTOR_CALLBACK` | `refuse` | `refuse` or `allow`: whether ChatGPT's per-connector callback `/connector/oauth/<id>` is accepted. It applies to every client, the ones registered before included, at registration, in client metadata documents and on every authorize request. ChatGPT's and Claude's connectors use `/connector_platform_oauth_redirect` and `/api/mcp/auth_callback`, so `refuse` keeps them working. `allow` is an opt-in only for a ChatGPT connector that offers nothing else, and it reopens a known risk: a client anybody registers may name the callback of someone else's connector, so an approval can end up with a connector the person never chose |
| `FH_NATIVE_APPS` | empty | the native apps the hub accepts, `;`-separated `<id>:<name>[:<ports>[:<schemes>]]` (see Native apps); empty declares none |
| `FH_APP_SCHEME` | `familyhub` | the iPhone app's custom URI scheme without `://`, for `/connect-app` and "Open in the app" (see The iPhone app). Empty is the default, the official app's; `off` turns the app off |
| `FH_APP_STORE_URL` | none | the iPhone app's `https://apps.apple.com/…/id<number>` page, for "Get the app" and the Smart App Banner; empty or `off` is none |
| `FH_APP_NAME` | `Family Hub AI` | the iPhone app's name as the person sees it, used by the `/connect-app` consent ("Connect Family Hub AI to your account?"): 1 to 40 characters, none of `/ : @ < >`. Empty is the default; `off`: "the app" |
| `FH_APPLE_APP_IDS` | empty | `,`-separated `<TEAMID>.<bundle id>` for `/.well-known/apple-app-site-association`; only for an app built with this hub's domain; empty: that path is 404 |
| `FH_APP_ATTEST_APP_IDS` | `V79UBK43S9.com.devxpro.familyhub` | the iPhone apps the app connect accepts, proven by Apple's App Attest: `,`-separated `<TEAMID>.<bundle id>`, or `none` to switch the check off. The default is the official app (see App Attest) |
| `FH_APP_ATTEST_DEVELOPMENT` | `off` | `on` or `off`: `on` also accepts an app run from Xcode on a device (Apple's development environment) |
| `FH_PUSH_RELAY` | `https://push.devxpro.net` | the push relay that sends the iPhone app's notifications and calls, or `off` (see Pushes and calls) |
| `FH_APP_BUNDLES` | `ios:com.devxpro.familyhub,watchos:com.devxpro.familyhub.watchkitapp` | the apps whose devices may register for pushes: `,`-separated `<platform>:<bundle id>`, platform `ios`, `watchos` or `android` (its applicationId; none by default), each at most once |
| `FH_PUSH_RELAY_ANDROID` | empty | the push relay of the Android app's pushes (FCM) when it is not `FH_PUSH_RELAY` (see Pushes and calls) |
| `FH_APP_ANDROID_CERT_DIGESTS` | empty | the Android app's signing certificate SHA-256 digests, `,`-separated; with `android:` in `FH_APP_BUNDLES` the app connects like the iPhone app, with Android Key Attestation and Google's revocation list, and `/.well-known/assetlinks.json` names it (see The Android app); empty: none |
| `FH_OPERATOR_LINKS` | `off` | `on` or `off`: `on` adds `hub admin issue-link device <person-id>` (see The iPhone app). For a demo server only |
| `FH_APP_CONNECT` | `on` | `on` or `off`: `off` leaves app connect out of the discovery document and the routes, so the iPhone app signs in by a pasted device link (see The iPhone app). For a demo server only; empty is `on` |

`FH_EDGE_SUBNET` is not a hub variable: it is read by `compose.yml` only (see Networks). `.env` also holds `FH_PORT`
(proxy and Caddy mode), `FH_SOCKET_GID`, `FH_MODULE_POOL`, the two Mongo passwords and, in Caddy mode, `FH_CADDY_TLS`
(`acme`, the default, `acme-email`, `staging` or `internal`) and `FH_ACME_EMAIL`; compose reads them.

A wrong value stops the hub at start with a message naming the variable (`docker compose logs hub`).

## Local development of the SPA

`vite dev` serves the SPA on `http://localhost:5173` and proxies `/api` to `127.0.0.1:8080`. Run the hub outside
Docker with `FH_PUBLIC_URL=http://localhost:5173`: the browser's origin is then the hub's public URL, so the Origin
check and the passkey origin both match, and `localhost` is allowed over plain http. Only `/api` is proxied, so the
OAuth and MCP routes are not reachable through vite.
