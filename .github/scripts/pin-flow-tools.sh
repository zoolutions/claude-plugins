#!/bin/sh
# pin-flow-tools.sh <version> <release dir> <tools>
#
# Pins the flow plugin to the release tools-v<version>, in one staged change:
#   1. checks flow-tools-<os>-<arch> in <release dir>, for darwin and linux on
#      arm64 and amd64, against <release dir>/checksums.txt by exact name;
#   2. rewrites plugins/flow/tools.lock with bump-tools-lock.sh (<tools> is
#      what the released `flow-tools --tools` prints);
#   3. copies the four assets into plugins/flow/bin, mode 755, each through a
#      temp file in that directory and a rename;
#   4. runs check-tools-lock.sh against that checksums.txt and
#      check-flow-binaries.sh;
#   5. stages the lock and the four binaries (git add --chmod=+x).
# A failure in steps 1-2 changes nothing; a failure later puts the lock, the
# binaries and the index back as they were before the run (removing a binary
# that was not there). Running it twice changes nothing.
#
# The release workflow's bump job runs it; so can a person, from a checkout.
# TOOLS_LOCK and TOOLS_BIN name another lock and bin directory, as for the
# scripts it runs.

set -eu
unset CDPATH
me=pin-flow-tools
platforms="darwin-arm64 darwin-amd64 linux-arm64 linux-amd64"

die() {
  code=$1
  shift
  printf '%s: %s\n' "$me" "$*" >&2
  exit "$code"
}

if [ $# -ne 3 ]; then
  printf 'usage: %s <version> <release dir> <tools>\n' "$0" >&2
  exit 2
fi
version=$1
rel=$2
tools=$3

here=$(cd -P -- "$(dirname -- "$0")" && pwd -P)
lock=${TOOLS_LOCK:-$(dirname -- "$(dirname -- "$here")")/plugins/flow/tools.lock}
[ -f "$lock" ] && [ -r "$lock" ] || die 1 "cannot read $lock"
lock_dir=$(cd -P -- "$(dirname -- "$lock")" && pwd -P) || die 1 "cannot resolve $lock"
lock=$lock_dir/${lock##*/}
bin=${TOOLS_BIN:-$lock_dir/bin}
[ -d "$bin" ] || die 1 "$bin is not a directory"
bin=$(cd -P -- "$bin" && pwd -P) || die 1 "cannot resolve $bin"
[ -d "$rel" ] || die 1 "$rel is not a directory"
sums=$rel/checksums.txt
[ -f "$sums" ] && [ -s "$sums" ] || die 1 "cannot read $sums, or it is empty"
# The scripts below read the same lock and directory.
TOOLS_LOCK=$lock
TOOLS_BIN=$bin
export TOOLS_LOCK TOOLS_BIN

if command -v shasum >/dev/null 2>&1; then
  sha256_of() { shasum -a 256 "$1"; }
elif command -v sha256sum >/dev/null 2>&1; then
  sha256_of() { sha256sum "$1"; }
else
  die 1 "neither shasum nor sha256sum is on PATH"
fi

# 1. Every asset is the one checksums.txt names.
nl='
'
bad=
for p in $platforms; do
  asset=flow-tools-$p
  want=$(awk -v name="$asset" '
    { sub(/\r$/, ""); n = $2; sub(/^\*/, "", n) }
    NF == 2 && n == name { print $1 }
  ' "$sums" | sort -u)
  if [ ! -f "$rel/$asset" ]; then
    bad="$bad$asset: missing from $rel$nl"
  elif [ -z "$want" ]; then
    bad="$bad$asset: checksums.txt has no line for it$nl"
  else
    case $want in
      *"$nl"*) bad="$bad$asset: checksums.txt gives it two different hashes$nl" ;;
      *)
        sum=$(sha256_of "$rel/$asset") || die 1 "cannot hash $rel/$asset"
        sum=${sum%% *}
        [ "$sum" = "$want" ] || bad="$bad$asset: checksums.txt says $want, the file is $sum$nl"
        ;;
    esac
  fi
done
if [ -n "$bad" ]; then
  printf '%s: the release in %s is not what its checksums.txt says:\n%s' "$me" "$rel" "$bad" >&2
  die 1 "nothing changed"
fi

# What the run may change, kept so a later failure can put it back.
saved=$(mktemp -d) || die 1 "cannot make a temp directory"
tmp=
saved_ok=
done_ok=
# Until every copy is taken nothing has changed, and a missing copy proves
# nothing, so only a complete backup is put back.
restore() {
  [ -n "$tmp" ] && rm -f "$tmp"
  tmp=
  if [ -n "$saved_ok" ] && [ -z "$done_ok" ]; then
    cp -p "$saved/tools.lock" "$lock" 2>/dev/null ||
      printf '%s: could not restore %s from %s\n' "$me" "$lock" "$saved" >&2
    for p in $platforms; do
      if [ -f "$saved/flow-tools-$p" ]; then
        cp -p "$saved/flow-tools-$p" "$bin/flow-tools-$p" 2>/dev/null ||
          printf '%s: could not restore %s\n' "$me" "$bin/flow-tools-$p" >&2
      else
        rm -f "$bin/flow-tools-$p"
      fi
    done
    # Only step 5 changes the index; putting the saved copy back is a no-op before it.
    if [ -f "$saved/index" ]; then
      cp -p "$saved/index" "$index" 2>/dev/null ||
        printf '%s: could not restore %s\n' "$me" "$index" >&2
    else
      rm -f "$index"
    fi
  fi
  rm -rf "$saved"
}
trap restore EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
cp -p "$lock" "$saved/tools.lock" || die 1 "cannot save $lock"
index=$(git -C "$lock_dir" rev-parse --path-format=absolute --git-path index) ||
  die 1 "$lock_dir is not in a git repository"
# A git older than 2.31 echoes the unknown option (`--path-format=…`) first
# instead of failing; an absolute path may itself hold a newline.
case $index in
  '' | [!/]*) die 1 "cannot find the index of $lock_dir (git 2.31 or newer is needed)" ;;
esac
if [ -f "$index" ]; then
  cp -p "$index" "$saved/index" || die 1 "cannot save $index"
fi
for p in $platforms; do
  if [ -f "$bin/flow-tools-$p" ]; then
    cp -p "$bin/flow-tools-$p" "$saved/flow-tools-$p" || die 1 "cannot save $bin/flow-tools-$p"
  fi
done
saved_ok=1

# 2. The lock.
sh "$here/bump-tools-lock.sh" "$version" "$sums" "$tools" || die 1 "the lock was not pinned"

# 3. The binaries: the release's bytes, mode 755, each replaced by a rename.
for p in $platforms; do
  asset=flow-tools-$p
  if [ -f "$bin/$asset" ] && [ -x "$bin/$asset" ] && cmp -s "$rel/$asset" "$bin/$asset"; then
    continue
  fi
  tmp=$(mktemp "$bin/.flow-tools.XXXXXX") || die 1 "cannot write to $bin"
  if ! { cp "$rel/$asset" "$tmp" && chmod 755 "$tmp" && mv -f "$tmp" "$bin/$asset"; }; then
    die 1 "cannot install $bin/$asset"
  fi
  tmp=
done

# 4. binary = lock = release.
sh "$here/check-tools-lock.sh" "$sums" || die 1 "the lock does not match $sums"
sh "$here/check-flow-binaries.sh" || die 1 "the binaries do not match the lock"

# 5. One staged change: the lock and the four binaries, executable.
set --
for p in $platforms; do set -- "$@" "$bin/flow-tools-$p"; done
# The first add may land and the second fail: restore() puts the index back.
if ! { git -C "$lock_dir" add --chmod=+x -- "$@" && git -C "$lock_dir" add -- "$lock"; }; then
  die 1 "git add failed"
fi
done_ok=1
printf '%s: %s pins %s; %s holds its four binaries; both are staged\n' "$me" "$lock" "$version" "$bin"
