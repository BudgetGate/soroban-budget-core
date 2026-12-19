#!/bin/sh
set -eu

REPO="BudgetGate/soroban-budget-core"
INSTALL_DIR="${INSTALL_DIR:-.}"
VERSION="${VERSION:-}"

# Detect OS and Architecture
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  linux)   OS="linux" ;;
  darwin)  OS="darwin" ;;
  *) 
    echo "Error: Unsupported operating system: $OS"
    echo "Windows users should use the PowerShell instructions in the README."
    exit 1
    ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "Error: Unsupported architecture: $ARCH"
    exit 1
    ;;
esac

BINARY_NAME="budget-core-${OS}-${ARCH}"

# Determine version
if [ -z "$VERSION" ]; then
  echo "Fetching latest release version..."
  VERSION="$(curl -sSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" | grep -o 'v[0-9.]\+')"
  if [ -z "$VERSION" ]; then
    # Fallback to hardcoded safe latest if redirect fails
    VERSION="v0.2.8"
  fi
fi

BASE_URL="https://github.com/$REPO/releases/download/$VERSION"

TEMP_DIR="$(mktemp -d)"
cleanup() {
  rm -rf "$TEMP_DIR"
}
trap cleanup EXIT

cd "$TEMP_DIR"

echo "Downloading $BINARY_NAME and checksums for $VERSION..."
curl -sSLO "$BASE_URL/$BINARY_NAME"
curl -sSLO "$BASE_URL/SHA256SUMS"

# Verify checksum
echo "Verifying checksum..."
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum -c --ignore-missing SHA256SUMS >/dev/null 2>&1 || {
    echo "Error: Checksum verification failed!"
    exit 1
  }
elif command -v shasum >/dev/null 2>&1; then
  shasum -a 256 -c --ignore-missing SHA256SUMS >/dev/null 2>&1 || {
    echo "Error: Checksum verification failed!"
    exit 1
  }
else
  echo "Error: No sha256sum or shasum command available."
  exit 1
fi

# Verify GitHub attestation if gh is available
if command -v gh >/dev/null 2>&1; then
  echo "Verifying GitHub build attestation..."
  if ! gh attestation verify "$BINARY_NAME" -R "$REPO" >/dev/null 2>&1; then
    echo "Error: GitHub attestation verification failed!"
    exit 1
  fi
else
  echo "Notice: GitHub CLI (gh) not found, skipping attestation verification."
fi

# Install binary
chmod +x "$BINARY_NAME"
mkdir -p "$INSTALL_DIR"
mv "$BINARY_NAME" "$INSTALL_DIR/budget-core"

echo "Success! Installed budget-core to $INSTALL_DIR/budget-core"
