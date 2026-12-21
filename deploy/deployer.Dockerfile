# syntax=docker/dockerfile:1
# The deployer image: cmd/deployer, git (module sources), the docker CLI with buildx (builds and containers through
# the mounted Docker socket), the firewall helper's packages and script (deploy/firewall) and the tunnel daemon
# (cmd/fh-tunnel), which the deployer runs from this image. Build context: the repo root (the stack's ./src).
#
# No BuildKit cache mounts here. Module builds run on a BuildKit of their own (docs/SECURITY.md, "Building: a builder
# of its own"), apart from the daemon that builds these images; keeping cache mounts out of the stack's own images
# is defence in depth, so a planted cache could never be compiled into them. Builds take a little longer; do not
# add `--mount=type=cache` back.

FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/deployer ./cmd/deployer && \
    go build -trimpath -ldflags="-s -w" -o /out/fh-tunnel ./cmd/fh-tunnel

# docker:cli is Alpine with the docker CLI and its buildx plugin.
FROM docker:29.10.0-cli@sha256:34507eb5069d8be82c95dd3b6987d4250fd5fee49b82e2509b7d7a7030740d6d
RUN apk add --no-cache git ca-certificates bash iptables iptables-legacy
COPY --chmod=0755 deploy/firewall/fh-firewall.sh /usr/local/bin/fh-firewall
COPY --from=build /out/deployer /usr/local/bin/deployer
# The tunnel daemon (cmd/fh-tunnel), which the deployer runs from this image only when the hub has tunnels.
COPY --from=build /out/fh-tunnel /usr/local/bin/fh-tunnel
# The root file system is read-only in the stack: HOME and the docker CLI's config live on the /tmp tmpfs.
ENV HOME=/tmp/deployer DOCKER_CONFIG=/tmp/deployer/.docker
ENTRYPOINT ["/usr/local/bin/deployer"]
CMD ["serve"]
