#!/bin/sh
# build-machine-tools.sh <dir> [<os>/<arch> ...]
# build-machine-tools.sh --check
#
# Builds tools/cmd/machine-tools as plugins/machine/bin/ commits it:
# machine-tools-<os>-<arch>, mode 755, for darwin/arm64, darwin/amd64,
# linux/amd64 and linux/arm64 (or the targets named). CGO off, -trimpath,
# no VCS stamp, no -X version and the exact toolchain of tools/go.mod's
# `toolchain` line, so the bytes depend only on the source: the release
# workflow, CI and a developer get the same files.
#
# --check rebuilds all four into a temp directory and fails, naming each,
# when a file under plugins/machine/bin differs from its rebuild.

set -eu
unset CDPATH
me=build-machine-tools
repo=$(cd -P -- "$(dirname -- "$0")/../.." && pwd -P)
targets="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64"

die() {
  printf '%s: %s\n' "$me" "$*" >&2
  exit 1
}

[ $# -ge 1 ] || die "usage: $me <dir> [<os>/<arch> ...] | $me --check"

toolchain=$(awk '$1 == "toolchain" { print $2 }' "$repo/tools/go.mod")
[ -n "$toolchain" ] || die "tools/go.mod has no toolchain line"
GOTOOLCHAIN=$toolchain
export GOTOOLCHAIN

build() {
  out=$(cd -P -- "$1" && pwd -P)
  shift
  # shellcheck disable=SC2086 # the four targets, split on spaces
  [ $# -gt 0 ] || set -- $targets
  for target in "$@"; do
    case $target in
      darwin/arm64 | darwin/amd64 | linux/amd64 | linux/arm64) ;;
      *) die "not a machine-tools target: $target" ;;
    esac
    goos=${target%/*}
    goarch=${target#*/}
    # Every setting that changes code generation is pinned, so the caller's
    # environment (GOAMD64=v3, GOEXPERIMENT, GOFLAGS) cannot change the bytes.
    (cd "$repo/tools" && CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch GOAMD64=v1 GOARM64=v8.0 \
      GOEXPERIMENT='' GOFLAGS='' GOWORK=off go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$out/machine-tools-$goos-$goarch" ./cmd/machine-tools)
    chmod 755 "$out/machine-tools-$goos-$goarch"
  done
}

if [ "$1" != --check ]; then
  dir=$1
  shift
  mkdir -p "$dir"
  build "$dir" "$@"
  exit 0
fi

[ $# -eq 1 ] || die "usage: $me --check"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
build "$work"
bad=
for target in $targets; do
  name=machine-tools-${target%/*}-${target#*/}
  if ! cmp -s "$work/$name" "$repo/plugins/machine/bin/$name"; then
    bad="$bad $name"
  fi
done
if [ -n "$bad" ]; then
  printf '%s: plugins/machine/bin differs from a rebuild with %s:%s\n' "$me" "$toolchain" "$bad" >&2
  printf 'Rebuild them: .github/scripts/build-machine-tools.sh plugins/machine/bin\n' >&2
  exit 1
fi
echo "$me: the four committed binaries equal a rebuild with $toolchain"
