#!/usr/bin/env bash
set -euo pipefail

TAG="${1:-}"
if [ -z "$TAG" ]; then
  echo "Usage: $0 <tag>"
  exit 1
fi

echo "Verifying release reproducibility for $TAG..."
# Rebuild binary with release flags and check against SHA256SUMS if available
