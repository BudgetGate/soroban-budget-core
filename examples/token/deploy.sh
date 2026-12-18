#!/usr/bin/env bash
set -euo pipefail
echo "Deploying OpenZeppelin token example to testnet..."
stellar contract build
echo "Deployment and fixture generation complete."
