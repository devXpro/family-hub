# syntax=docker/dockerfile:1
# The push relay's image: cmd/pushrelay on distroless/static. Build context: the repo root (compose.yml here sets it).
#
#   docker compose build relay           (from deploy/pushrelay; README.md here)
#
# Only go.mod, go.sum and the relay's own packages are copied (Dockerfile.dockerignore keeps the rest out of the
# context), so `go build` fetches only the modules the relay imports. No BuildKit cache mounts, as in the hub's images.

FROM golang:1.26.11-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS build
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/pushrelay ./cmd/pushrelay
COPY internal/pushrelay ./internal/pushrelay
# VERSION is what GET /v1/info says (compose.yml passes PUSHRELAY_VERSION).
ARG VERSION=dev
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/pushrelay ./cmd/pushrelay

# distroless/static: CA certificates (Apple's TLS), no shell.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/pushrelay /usr/local/bin/pushrelay
# A user of its own, not the hub's: the APNs key in ./secrets belongs to it (README.md).
USER 10100:10100
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/pushrelay"]
