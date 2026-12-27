# Family Hub

A self-hosted hub for services that a family shares. People sign in once with a passkey, and the hub connects each
service to ChatGPT or Claude as its own MCP connector. Every family (account) sees only its own data. The services are
modules: containers built from Git repositories that follow a small contract, installed by the superadmin with a button.

## What a module is

A module is an MCP server in a container, with a manifest (`hub-module.yaml`) in the root of its repository. The hub
handles sign-in, OAuth and consent, signs a short-lived identity token for every call it forwards, and runs the module
in a fixed sandbox: read-only root, no extra capabilities and its own network behind a firewall that blocks private
ranges, the host and the other modules. The hosts a module's manifest lists under `egress` document its intent; they
are not enforced. A module stores its own data. The contract is in [docs/CONTRACT.md](docs/CONTRACT.md), with a small
working module in [examples/hello](examples/hello).

## Architecture

- **Hub** (`cmd/hub`, `internal/*`): Go, Gin, Zap, Fx, on [MCP Gatekeeper](https://github.com/devXpro/mcp-gatekeeper)
  (passkey login, the OAuth 2.1 authorization server, accounts and the audit). The hub adds the gateway that fronts the
  modules, the module registry, the admin API and the MongoDB store.
- **Web app** (`web/`, served by the hub): the React app for sign-in, connections, consent, setup and the admin.
- **Deployer** (`cmd/deployer`, `internal/deployer/*`): a separate small binary that holds the Docker socket. It fetches
  allowlisted repositories, builds them on its own BuildKit, runs them under the sandbox profile and keeps the
  firewall. The hub talks to it over a unix socket with signed requests.
- **Module kit** (`pkg/contract`, `pkg/conformance`, `cmd/hubctl`, `examples/hello`): the contract types, a verifier,
  a conformance suite and a checker for module authors.
- **Stack** (`deploy/`): one folder, one `docker compose`: hub, MongoDB, the deployer and a front door (Caddy with
  Let's Encrypt, a Cloudflare Tunnel, or a local port for your own reverse proxy), set up by `deploy/install.sh`, which
  the one-command installer `deploy/get.sh` runs.

## Requirements

- A Linux host with Docker 28.0.2 or later and the Compose plugin (the installer adds them on Ubuntu 22.04/24.04 and
  Debian 12/13), about 4 GB of RAM.
- A domain: pointed at the server with ports 80 and 443 open (Caddy gets the certificate), on Cloudflare (the stack
  runs a Cloudflare Tunnel, so no ports need to be open), or behind a reverse
  proxy of your own that terminates TLS.

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server with a domain name pointed at it, one command installs the hub
(Docker included), asks a few questions and prints the link for your first passkey:

```sh
curl -fsSL https://familyhub.devxpro.net/install.sh | sudo bash
```

The address serves [deploy/get.sh](deploy/get.sh) of the latest release. The front door is Caddy with Let's Encrypt (the default),
Cloudflare Tunnel, or your own reverse proxy, and the official modules you accept are allowed, built and started.
[docs/INSTALL.md](docs/INSTALL.md) explains what it does and covers the manual install, the first passkey, the
repository allowlist, Cloudflare rules, proxy and Caddy mode, upgrades, moving to another server and backups.

## Writing a module

Read [docs/CONTRACT.md](docs/CONTRACT.md), copy [examples/hello](examples/hello), and check your module with
`go run ./cmd/hubctl module check <dir>` from a checkout of this repository (see [docs/TESTING.md](docs/TESTING.md)). The conformance suite in `pkg/conformance` checks the
runtime behaviour a module must have.

## Security

The hub is built so that a family sees only its own data, the superadmin has no product path to other families' data,
secrets stay out of logs, and dangerous actions need a fresh passkey. The threat model and the accepted and open risks
are in [docs/SECURITY.md](docs/SECURITY.md).

To report a vulnerability, use GitHub's private vulnerability reporting (the **Security** tab, **Report a
vulnerability**), as described in [SECURITY.md](SECURITY.md). Please do not file public issues for vulnerabilities.

## Language

The web app speaks 14 languages: English, Russian, Ukrainian, German, Polish, Spanish, French, Italian, Brazilian
Portuguese, Dutch, Turkish, Arabic (right to left), and Simplified and Traditional Chinese. It picks the first of the
browser's languages that it has (English if none), and every person can change it under Family → Language; the choice is
saved on that device. The texts of a module come from its manifest. Documentation is in English.

## Development

```sh
make lint test                           # Go lint and unit tests
npm --prefix web ci && npm --prefix web test
```

Integration tests, the web smoke test and the module kit are described in [docs/TESTING.md](docs/TESTING.md). The web
app's design notes are in [docs/DESIGN.md](docs/DESIGN.md).

The native iPhone app lives in [ios/](ios/README.md); it is built and tested on a Mac, not in CI.

## License

[MIT](LICENSE).
