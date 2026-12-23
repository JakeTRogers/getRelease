#!/bin/sh
# Installs the latest release of getRelease, and has getRelease record itself so that
# `getRelease upgrade --all` keeps it up to date:
#
#   curl -fsSL https://github.com/JakeTRogers/getRelease/releases/latest/download/install.sh | sh
#
# It downloads the getRelease binary for this machine and the release's checksums.txt, and
# checks the binary against it. Then it runs that binary to install the same release through
# getRelease's own pipeline, with no cooldown: running this script already trusts the release.
#
# Every release attaches this script. It is POSIX sh for Linux and macOS, and needs curl or
# wget, and sha256sum or shasum.
set -eu

repo=JakeTRogers/getRelease
download=https://github.com/$repo/releases/latest/download

usage() {
  cat <<EOF
usage: install.sh [install-dir]

Downloads getRelease for this machine from the latest release, checks it
against the release's checksums.txt, and has it install itself, with no
cooldown, so that \`getRelease upgrade --all\` keeps it up to date.

install-dir is saved as getRelease's installDir before it installs itself,
so getRelease and every tool it installs go there. Without it, getRelease
goes to its installDir: /usr/local/bin unless you have changed it.
EOF
}

# The whole script is read before main runs, so a download cut short runs nothing.
main() {
  case ${1-} in
  -h | --help)
    usage
    exit
    ;;
  -*)
    usage >&2
    exit 1
    ;;
  esac
  if [ $# -gt 1 ]; then
    usage >&2
    exit 1
  fi
  dir=${1-}
  # The quoted ~ is literal: getRelease expands it when it reads installDir.
  # shellcheck disable=SC2088
  case $dir in
  '' | /* | '~' | '~/'*) ;;
  *) dir=$PWD/$dir ;;
  esac

  # The release names each binary for its platform as uname spells it on Linux and macOS.
  os=$(uname -s)
  arch=$(uname -m)
  case "$os $arch" in
  'Linux x86_64' | 'Linux aarch64' | 'Darwin x86_64' | 'Darwin arm64') ;;
  *) fail "there is no getRelease binary for $os $arch" ;;
  esac
  binary=getRelease_${os}_$arch
  has curl || has wget || fail "neither curl nor wget is on your PATH"
  has sha256sum || has shasum || fail "neither sha256sum nor shasum is on your PATH"

  tmp=$(mktemp -d "${TMPDIR:-/tmp}/getRelease.XXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM
  echo "Downloading $binary and checksums.txt from the latest release of $repo"
  fetch "$binary"
  fetch checksums.txt
  want=$(awk -v name="$binary" '$2 == name { print $1 }' "$tmp/checksums.txt")
  [ -n "$want" ] || fail "checksums.txt has no checksum for $binary"
  got=$(sha256 "$tmp/$binary")
  [ "$got" = "$want" ] || fail "$binary does not match its checksum in checksums.txt"

  chmod +x "$tmp/$binary"
  # getRelease prints its version as "getRelease 2.3.1 (linux/amd64)", and its tags are v2.3.1.
  version=$("$tmp/$binary" version)
  version=${version#getRelease }
  version=${version%% *}

  if [ -n "$dir" ]; then
    "$tmp/$binary" config set installDir "$dir"
  fi
  "$tmp/$binary" "$repo@v$version" --cooldown 0
}

# fetch downloads an Asset of the latest release into $tmp, with curl or wget.
fetch() {
  if has curl; then
    curl -fsSL -o "$tmp/$1" "$download/$1"
  else
    wget -q -O "$tmp/$1" "$download/$1"
  fi || fail "could not download $download/$1"
}

# sha256 prints the SHA-256 of a file, with sha256sum or shasum.
sha256() {
  if has sha256sum; then
    sha256sum "$1"
  else
    shasum -a 256 "$1"
  fi | awk '{ print $1 }'
}

has() {
  command -v "$1" >/dev/null 2>&1
}

fail() {
  echo "install.sh: $*" >&2
  exit 1
}

main "$@"
