#!/usr/bin/env bash
# Tests check-gatekeeper-pin.sh against a throwaway local "gatekeeper" repository with an annotated tag.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

git init -q "$tmp/gk"
git -C "$tmp/gk" -c user.name=Alice -c user.email=alice@example.com commit -q --allow-empty -m one
git -C "$tmp/gk" -c user.name=Alice -c user.email=alice@example.com tag -a v1.2.3 -m v1.2.3
git -C "$tmp/gk" -c user.name=Alice -c user.email=alice@example.com tag -a v1.3.0-rc.1 -m v1.3.0-rc.1
good="$(git -C "$tmp/gk" rev-parse HEAD)"
other="$(printf 'b%.0s' $(seq 40))"

# fixture <go.mod version> <package.json commit> <lockfile commit> [extra go.mod text]
fixture() {
  rm -rf "$tmp/repo" && mkdir -p "$tmp/repo/web"
  printf 'module example.com/x\n\nrequire (\n\tgithub.com/devXpro/mcp-gatekeeper %s\n)\n%s' "$1" "${4:-}" >"$tmp/repo/go.mod"
  printf '{\n  "dependencies": {\n    "@devxpro/mcp-gatekeeper-ui": "github:devXpro/mcp-gatekeeper#%s",\n    "x": "1"\n  }\n}\n' "$2" \
    >"$tmp/repo/web/package.json"
  printf '{\n  "packages": {\n    "node_modules/@devxpro/mcp-gatekeeper-ui": {\n      "version": "0.0.0",\n      "resolved": "git+ssh://git@github.com/devXpro/mcp-gatekeeper.git#%s",\n      "license": "MIT"\n    }\n  }\n}\n' "$3" \
    >"$tmp/repo/web/package-lock.json"
}

run() { GATEKEEPER_REPO="$tmp/gk" "$here/check-gatekeeper-pin.sh" "$tmp/repo" >/dev/null 2>&1; }
expect_ok() { run || { echo "FAIL: $1 should pass" >&2; exit 1; }; echo "ok: $1"; }
expect_fail() { if run; then echo "FAIL: $1 should fail" >&2; exit 1; fi; echo "ok: $1"; }

fixture v1.2.3 "$good" "$good";  expect_ok "tag and lockfile agree"
fixture v1.2.3 "$good" "$other"; expect_fail "lockfile points at another commit"
fixture v1.2.3 "$other" "$good"; expect_fail "package.json differs from the lockfile"
fixture v1.2.4 "$good" "$good";  expect_fail "tag missing on the remote"
fixture v1.2.3 "$good" "$good" "$(printf '\nreplace github.com/devXpro/mcp-gatekeeper => example.com/fork/mcp-gatekeeper v1.2.3\n')"
expect_fail "single-line replace"
fixture v1.2.3 "$good" "$good" "$(printf '\nreplace github.com/devXpro/mcp-gatekeeper v1.2.3 => ../fork\n')"
expect_fail "single-line replace of one version to a directory"
fixture v1.2.3 "$good" "$good" "$(printf '\nreplace (\n\texample.com/y => example.com/z v1.0.0\n\tgithub.com/devXpro/mcp-gatekeeper => example.com/fork/mcp-gatekeeper v1.2.3\n)\n')"
expect_fail "replace in a block"
fixture v1.2.3 "$good" "$good" "$(printf '\nreplace example.com/y => example.com/z v1.0.0\n')"
expect_ok "replace of another module"
fixture v1.2.4-0.20261201000000-"${good:0:12}" "$good" "$good"; expect_fail "pseudo-version, even of the tagged commit"
fixture v1.2.4-0.20261201000000-"${other:0:12}" "$good" "$good"; expect_fail "pseudo-version of another commit"
fixture v1.3.0-rc.1 "$good" "$good"; expect_ok "pre-release tag"
fixture v1.3.0-rc.2 "$good" "$good"; expect_fail "pre-release tag missing on the remote"
fixture v1.3.0-rc.1 "$good" "$other"; expect_fail "pre-release tag, lockfile points at another commit"
fixture v1.3.0-rc.1.0.20261201000000-"${good:0:12}" "$good" "$good"; expect_fail "pseudo-version after a pre-release"
fixture v1.2.3+incompatible "$good" "$good"; expect_fail "build-suffixed version"
