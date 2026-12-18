#!/usr/bin/env bash
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "Usage: $0 <tag>" >&2
  exit 1
fi

TAG="$1"
REPO="BudgetGate/soroban-budget-core"
BASE_URL="https://github.com/$REPO/releases/download/$TAG"

TEMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TEMP_DIR"' EXIT

cd "$TEMP_DIR"

echo "Fetching SHA256SUMS for $TAG..."
curl -sSLO "$BASE_URL/SHA256SUMS"

echo "Cloning repository at tag $TAG..."
git clone --quiet --depth 1 --branch "$TAG" "https://github.com/$REPO.git" repo
cd repo

GO_VERSION="$(grep '^go ' go.mod | awk '{print $2}')"
echo "Building with Go $GO_VERSION (-trimpath, CGO_ENABLED=0)..."

platforms=(
  "linux amd64"
  "linux arm64"
  "darwin amd64"
  "darwin arm64"
  "windows amd64 .exe"
  "windows arm64 .exe"
)

for p in "${platforms[@]}"; do
  read -r os arch ext <<< "$p"
  bin_name="budget-core-$os-$arch$ext"
  echo "Building $bin_name..."
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags "-X main.version=$TAG" \
    -o "../$bin_name"
done

cd ".."

echo "Verifying checksums against published SHA256SUMS..."
sha256sum --check SHA256SUMS

echo "All release binaries rebuilt and verified successfully!"
