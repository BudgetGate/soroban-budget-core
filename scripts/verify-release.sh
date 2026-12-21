#!/usr/bin/env bash
# verify-release.sh <tag>: rebuild a published release from its tag and compare every binary with
# the release's SHA256SUMS.
#
#   scripts/verify-release.sh v0.2.8
#
# Clones the tag, builds each target with the Go version in the tag's go.mod and the release
# workflow's command (.github/workflows/release.yml), in the same folder and order, so the build
# information Go stamps into the binary (commit, time, modified) is the same. Needs git, Go (any
# version: the go command downloads the one go.mod names, verified by Go's checksum database) and
# curl. Exits 0 when every binary matches, 1 on a mismatch, 2 on any other failure.
set -euo pipefail
trap 'exit 2' ERR

repo_url="${REPO_URL:-https://github.com/BudgetGate/soroban-budget-core}"
tag="${1:-}"
if [ -z "$tag" ] || [ "$#" -ne 1 ]; then
  echo "Usage: $0 <tag>, for example $0 v0.2.8" >&2
  exit 2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

git -c advice.detachedHead=false clone --quiet --depth 1 --branch "$tag" "$repo_url.git" "$work/src"
curl -fsSL -o "$work/SHA256SUMS" "$repo_url/releases/download/$tag/SHA256SUMS"

cd "$work/src"
go_version="$(go mod edit -json | sed -n 's/^\t"Toolchain": "go\(.*\)",*$/\1/p')"
[ -n "$go_version" ] || go_version="$(go mod edit -json | sed -n 's/^\t"Go": "\(.*\)",*$/\1/p')"
export GOTOOLCHAIN="go$go_version" CGO_ENABLED=0 GOFLAGS=
echo "Rebuilding $tag with $(go version)" >&2

# The release workflow's Build step, unchanged.
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  goos="${target%/*}"; goarch="${target#*/}"
  ext=""; [ "$goos" = windows ] && ext=".exe"
  GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags "-s -w -X main.version=$tag" -o "dist/budget-core-$goos-$goarch$ext" .
done

mismatch=0
while read -r want name; do
  name="${name#\*}"
  if [ ! -f "dist/$name" ]; then
    echo "MISSING  $name: in SHA256SUMS but not built" >&2
    mismatch=1
    continue
  fi
  got="$(sha256sum "dist/$name" | cut -d ' ' -f 1)"
  if [ "$got" = "$want" ]; then
    echo "OK       $name $got"
  else
    echo "MISMATCH $name: rebuilt $got, published $want" >&2
    mismatch=1
  fi
done < "$work/SHA256SUMS"

if [ "$mismatch" -ne 0 ]; then
  echo "$tag does not rebuild to the published binaries. See the README (Reproducible builds) for what this means." >&2
  exit 1
fi
echo "Every binary of $tag matches the published SHA256SUMS." >&2
