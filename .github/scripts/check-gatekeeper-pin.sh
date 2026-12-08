#!/usr/bin/env bash
# The SPA's @devxpro/mcp-gatekeeper-ui is a git dependency pinned by commit, and go.mod pins mcp-gatekeeper by tag.
# Both must name the same commit, and the tag must still resolve to it on the public repo. A mismatch means the UI
# the hub serves is not the UI of the gatekeeper release it embeds.
#
# go.mod must name a release tag (vX.Y.Z, or a pre-release such as vX.Y.Z-rc.1) and must not replace the module: a
# pseudo-version or a replace can point at a commit that only exists in a fork, while a tag can only be created on the
# public repo itself.
#
# Usage: check-gatekeeper-pin.sh [repo-root]
# GATEKEEPER_REPO overrides the remote (the test points it at a local repository).
# Needs go and jq.
set -euo pipefail

root="${1:-.}"
remote="${GATEKEEPER_REPO:-https://github.com/devXpro/mcp-gatekeeper.git}"
module="github.com/devXpro/mcp-gatekeeper"

modjson="$(go mod edit -json "$root/go.mod")"
version="$(printf '%s' "$modjson" | jq -r --arg m "$module" '[.Require[]? | select(.Path == $m) | .Version] | first // empty')"
[ -n "$version" ] || { echo "check-gatekeeper-pin: no mcp-gatekeeper in go.mod" >&2; exit 1; }
replaced="$(printf '%s' "$modjson" | jq -r --arg m "$module" '[.Replace[]? | select(.Old.Path == $m)] | length')"
if [ "$replaced" != "0" ]; then
  echo "check-gatekeeper-pin: go.mod replaces $module; pin a release tag instead" >&2
  exit 1
fi
if ! [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$ ]] ||
  [[ "$version" =~ [.-](0\.)?[0-9]{14}-[0-9a-f]{12}$ ]]; then
  echo "check-gatekeeper-pin: go.mod names $module $version; only a release tag (vX.Y.Z or a pre-release" \
    "vX.Y.Z-rc.1) is accepted, never a pseudo-version" >&2
  exit 1
fi

# The lockfile's resolved URL ends in #<full commit>.
locked="$(sed -n '/"node_modules\/@devxpro\/mcp-gatekeeper-ui": {/,/}/s/.*"resolved": ".*#\([0-9a-f]\{40\}\)".*/\1/p' \
  "$root/web/package-lock.json")"
[ -n "$locked" ] || { echo "check-gatekeeper-pin: no 40-hex commit for the UI package in web/package-lock.json" >&2; exit 1; }

# package.json must name the same commit as the lockfile.
declared="$(sed -n 's/.*"@devxpro\/mcp-gatekeeper-ui": "github:devXpro\/mcp-gatekeeper#\([0-9a-f]\{40\}\)".*/\1/p' \
  "$root/web/package.json")"
if [ "$declared" != "$locked" ]; then
  echo "check-gatekeeper-pin: web/package.json ($declared) and web/package-lock.json ($locked) differ" >&2
  exit 1
fi

# An annotated tag lists its commit on the peeled line (^{}); a lightweight tag lists it directly.
refs="$(git ls-remote "$remote" "refs/tags/$version" "refs/tags/$version^{}")"
tagged="$(printf '%s\n' "$refs" | awk -v r="refs/tags/$version^{}" '$2 == r { print $1 }')"
[ -n "$tagged" ] || tagged="$(printf '%s\n' "$refs" | awk -v r="refs/tags/$version" '$2 == r { print $1 }')"
[ -n "$tagged" ] || { echo "check-gatekeeper-pin: tag $version not found on $remote" >&2; exit 1; }

if [ "$tagged" != "$locked" ]; then
  echo "check-gatekeeper-pin: go.mod $version is $tagged, but the UI package is locked at $locked" >&2
  exit 1
fi
echo "check-gatekeeper-pin: go.mod $version and the UI package both name ${tagged:0:12}"
