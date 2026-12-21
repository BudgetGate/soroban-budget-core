#!/bin/sh
# install.sh: download a budget-core release for this system, verify it and install it.
#
#   sh install.sh [--version 0.2.8] [--dir ~/.local/bin] [--skip-attestation]
#
# --version   The release to install, with or without the leading v. Default: the latest release.
# --dir       The folder to install budget-core into. Default: ~/.local/bin. The script never
#             uses sudo; pick a folder you can write to, or run it with sudo yourself.
# --skip-attestation
#             Do not verify the build attestation, even when the GitHub CLI is installed.
#
# The binary's SHA-256 must match the release's SHA256SUMS. When the GitHub CLI (gh) is installed,
# the release's build attestation is verified too. If either check fails, nothing is installed and
# the downloaded files are deleted. Linux and macOS on x86-64 and arm64; on Windows, follow the
# PowerShell steps in the README.
set -eu

repo=BudgetGate/soroban-budget-core
# Overridable for tests only: a folder laid out like the release download URLs.
releases="${BUDGET_CORE_RELEASES_URL:-https://github.com/$repo/releases}"
version=""
dir="${HOME:-.}/.local/bin"
attest=yes

fail() {
  echo "install.sh: $*" >&2
  exit 1
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) [ "$#" -ge 2 ] || fail "--version needs a value, for example --version 0.2.8."; version="$2"; shift 2 ;;
    --dir) [ "$#" -ge 2 ] || fail "--dir needs a folder."; dir="$2"; shift 2 ;;
    --skip-attestation) attest=no; shift ;;
    -h|--help) sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) fail "unknown option $1 (see --help)." ;;
  esac
done

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "unsupported system $(uname -s). On Windows, follow the PowerShell steps in the README." ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) fail "unsupported architecture $(uname -m); releases are built for x86-64 and arm64." ;;
esac
asset="budget-core-$os-$arch"

command -v curl >/dev/null 2>&1 || fail "curl is needed to download the release."
if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
  fail "sha256sum or shasum is needed to verify the download."
fi

if [ -z "$version" ]; then
  # GitHub redirects /releases/latest to /releases/tag/<tag>. There is no fallback version: if
  # the latest release cannot be found, nothing is installed.
  latest="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$releases/latest")" \
    || fail "could not look up the latest release at $releases/latest."
  version="${latest##*/tag/}"
  [ "$version" != "$latest" ] || fail "could not read a version from $latest; give one with --version."
fi
tag="v${version#v}"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT INT TERM

echo "Downloading $asset $tag..." >&2
curl -fsSL -o "$work/$asset" "$releases/download/$tag/$asset" \
  || fail "could not download $releases/download/$tag/$asset (is $tag a release?)."
curl -fsSL -o "$work/SHA256SUMS" "$releases/download/$tag/SHA256SUMS" \
  || fail "could not download the checksums for $tag."

want="$(awk -v name="$asset" '$2 == name || $2 == "*" name { print $1 }' "$work/SHA256SUMS")"
[ -n "$want" ] || fail "SHA256SUMS of $tag has no checksum for $asset; nothing was installed."
got="$(sha256 "$work/$asset")"
[ "$got" = "$want" ] || fail "the checksum of $asset does not match SHA256SUMS ($got, expected $want); nothing was installed."
echo "Checksum OK." >&2

if [ "$attest" = yes ] && command -v gh >/dev/null 2>&1; then
  gh attestation verify "$work/$asset" --repo "$repo" >&2 \
    || fail "the build attestation of $asset could not be verified; nothing was installed. If gh is not signed in, run gh auth login, or use --skip-attestation to rely on the checksum alone."
  echo "Attestation OK." >&2
elif [ "$attest" = yes ]; then
  echo "The GitHub CLI (gh) is not installed, so the build attestation was not verified; the checksum was." >&2
fi

mkdir -p "$dir" || fail "could not create $dir; choose another folder with --dir."
chmod +x "$work/$asset"
# Copy next to the target, then rename, so an interrupted install never leaves a partial binary.
cp "$work/$asset" "$dir/.budget-core.$$" || fail "could not write to $dir; choose another folder with --dir."
mv "$dir/.budget-core.$$" "$dir/budget-core" || { rm -f "$dir/.budget-core.$$"; fail "could not replace $dir/budget-core."; }
echo "Installed budget-core $tag to $dir/budget-core." >&2
case ":${PATH:-}:" in
  *":$dir:"*) ;;
  *) echo "$dir is not on your PATH; add it, or run $dir/budget-core." >&2 ;;
esac
