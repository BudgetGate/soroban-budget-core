# Examples and Local Checks

## Running the Local Check

The local check script (`examples/local-check.sh`) builds the contract, deploys it to testnet using a throwaway key, measures it, and compares it with the committed or last local baseline.

### Usage

```bash
examples/local-check.sh
```

### Git Pre-Push Hook Guide

To run this check automatically before every push, you can set up a Git pre-push hook.

1. Create or edit `.git/hooks/pre-push`:

```bash
#!/usr/bin/env bash
set -euo pipefail

./examples/local-check.sh
```

2. Make it executable:

```bash
chmod +x .git/hooks/pre-push
```

### Skipping the Check

If you need to push a quick change or bypass the pre-push hook temporarily, use Git's `--no-verify` flag:

```bash
git push --no-verify
```
