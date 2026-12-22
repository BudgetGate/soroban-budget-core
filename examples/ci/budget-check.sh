#!/bin/sh
# budget-check.sh: the steps every CI example in this folder shares.
#
#   sh budget-check.sh install   download budget-core, verify its checksum, put it in ./bin
#   sh budget-check.sh run       measure the fixture and compare it with the baseline
#
# install  Downloads the release named by BUDGET_CORE_VERSION (default below) and its
#          SHA256SUMS, and installs the binary only when the checksum matches.
# run      Runs ./bin/budget-core (or BUDGET_CORE) on FIXTURE, compares with BASELINE when that
#          file exists (otherwise every function is reported as new), writes the Markdown report
#          to REPORT and prints it, and writes the new snapshot to NEW_SNAPSHOT. It exits with
#          core's exit code: 0 pass, 1 regression, 2 any usage or runtime error.
#
# The RPC URL is read by core from SOROBAN_RPC_URL. Set it from the CI system's secret store,
# never in the configuration file: many provider URLs contain a key.
set -eu

repo=BudgetGate/soroban-budget-core
version="${BUDGET_CORE_VERSION:-v0.2.8}"
bin_dir="${BIN_DIR:-bin}"
bin="${BUDGET_CORE:-$bin_dir/budget-core}"
fixture="${FIXTURE:-fixture.json}"
baseline="${BASELINE:-baseline.json}"
new_snapshot="${NEW_SNAPSHOT:-budget-snapshot.json}"
report="${REPORT:-budget-report.md}"
# Overridable for tests only: a folder laid out like the release download URLs.
releases="${BUDGET_CORE_RELEASES_URL:-https://github.com/$repo/releases}"

fail() {
  echo "budget-check.sh: $*" >&2
  exit 2
}

install_core() {
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "unsupported system $(uname -s)." ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) fail "unsupported architecture $(uname -m)." ;;
  esac
  asset="budget-core-$os-$arch"
  tag="v${version#v}"

  command -v curl >/dev/null 2>&1 || fail "curl is needed to download the release."
  if command -v sha256sum >/dev/null 2>&1; then
    got_sum() { sha256sum "$1" | cut -d ' ' -f 1; }
  elif command -v shasum >/dev/null 2>&1; then
    got_sum() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
  else
    fail "sha256sum or shasum is needed to verify the download."
  fi

  work="$(mktemp -d)"
  trap 'rm -rf "$work"' EXIT INT TERM
  curl -fsSL -o "$work/$asset" "$releases/download/$tag/$asset" \
    || fail "could not download $asset $tag (is $tag a release?)."
  curl -fsSL -o "$work/SHA256SUMS" "$releases/download/$tag/SHA256SUMS" \
    || fail "could not download the checksums of $tag."

  want="$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$work/SHA256SUMS")"
  [ -n "$want" ] || fail "SHA256SUMS of $tag has no checksum for $asset."
  got="$(got_sum "$work/$asset")"
  [ "$got" = "$want" ] || fail "the checksum of $asset does not match SHA256SUMS; nothing was installed."

  mkdir -p "$bin_dir"
  chmod +x "$work/$asset"
  mv "$work/$asset" "$bin_dir/budget-core"
  echo "Installed budget-core $tag (checksum verified)." >&2
}

run_core() {
  [ -x "$bin" ] || fail "$bin not found; run 'sh budget-check.sh install' first."
  set -- --fixture "$fixture" --output-json "$new_snapshot"
  if [ -f "$baseline" ]; then
    set -- "$@" --baseline "$baseline"
  else
    echo "No baseline at $baseline: every function is reported as new." >&2
  fi

  # Core's exit code is the result, so it must not stop the script. stdout is only the report.
  code=0
  "$bin" "$@" >"$report" || code=$?
  cat "$report"

  case "$code" in
    0) echo "Budget check passed." >&2 ;;
    1) echo "Budget check found a cost regression (exit 1); see the report above." >&2 ;;
    *) echo "Budget check could not run (exit $code); this is not a regression, see the errors above." >&2 ;;
  esac
  return "$code"
}

case "${1:-}" in
  install) install_core ;;
  run) run_core ;;
  *) echo "usage: sh budget-check.sh install|run" >&2; exit 2 ;;
esac