#!/usr/bin/env bash
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
echo "Deploying OpenZeppelin Token contract example in $HERE..."
# This script acts as the deploy and fixture generation helper for the token example.
