# syntax=docker/dockerfile:1
# The hub image: the SPA (web/) built into internal/web/dist, embedded in the Go binary cmd/hub, and the cloudflared
# CLI that `hub admin cloudflare connect` runs. Build context: the repo root (the stack's ./src).
#
#   docker compose build hub            (from the stack folder; compose.yml in docs/INSTALL.md)
#
# No BuildKit cache mounts here. Module builds run on a BuildKit of their own (docs/SECURITY.md, "Building: a builder
# of its own"), apart from the daemon that builds these images; keeping cache mounts out of the stack's own images
# is defence in depth, so a planted cache could never be compiled into them. Builds take a little longer; do not
# add `--mount=type=cache` back.

FROM node:22.22-alpine@sha256:e58326d0d441090181ac150dc2078d3e2cf6a0d42e809aebba3ef5880935ffdd AS web
# git: the SPA's shared screens are MCP Gatekeeper's UI package, a git dependency (github:devXpro/mcp-gatekeeper#<commit>).
RUN apk add --no-cache git
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/ ./
# vite.config.ts reads ../internal/web/csp.txt and writes the build into ../internal/web/dist, as `make web` does.
COPY internal/web/csp.txt /src/internal/web/csp.txt
RUN npm run build

FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/web/dist ./internal/web/dist
RUN go build -trimpath -ldflags="-s -w" -o /out/hub ./cmd/hub

# The same version as the cloudflared service in compose.yml.
FROM cloudflare/cloudflared:2026.11.1@sha256:e613aadbc2d9511785d2e67a86b0c8ac18dd63a3f9af0d06faf04cbfdcb35f2d AS cloudflared

# distroless/static: CA certificates (CIMD fetches, Cloudflare) and tzdata, no shell.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/hub /usr/local/bin/hub
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared
ENV FH_DATA_DIR=/data
# The stack gives data/hub to this user (install.sh); the deployer's socket shares its group.
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/hub"]
CMD ["serve"]
