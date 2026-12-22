#!/bin/sh
# check-flow-binaries.sh
#
# Fails unless plugins/flow/bin holds exactly the binaries tools.lock pins:
# with version= set, each of darwin and linux on arm64 and amd64 (and any other
# platform the lock lists) has a file flow-tools-<os>-<arch> whose sha256 is
# the lock's sha256.<os>-<arch>=; with version= empty, no binary is there. Any
# other flow-tools-* file fails too (a windows .exe, a platform the lock does
# not list). Offline: check-tools-lock.sh checks the lock against the release,
# so the chain is binary = lock = release. Keys are read as the launcher reads
# them: comments skipped, the last of a repeated key wins. Mode 100755 is the
# test workflow's check, not this one's.
#
# TOOLS_LOCK names another lock, and TOOLS_BIN another bin directory (default:
# bin/ beside the lock), for the tests.

set -eu
unset CDPATH
me=check-flow-binaries

die() {
  code=$1
  shift
  printf '%s: %s\n' "$me" "$*" >&2
  exit "$code"
}

if [ $# -ne 0 ]; then
  printf 'usage: %s\n' "$0" >&2
  exit 2
fi

here=$(cd -P -- "$(dirname -- "$0")" && pwd -P)
lock=${TOOLS_LOCK:-$(dirname -- "$(dirname -- "$here")")/plugins/flow/tools.lock}
[ -f "$lock" ] && [ -r "$lock" ] || die 1 "cannot read $lock"
bin=${TOOLS_BIN:-$(dirname -- "$lock")/bin}
[ -d "$bin" ] || die 1 "$bin is not a directory"

if command -v shasum >/dev/null 2>&1; then
  sha256_of() { shasum -a 256 "$1"; }
elif command -v sha256sum >/dev/null 2>&1; then
  sha256_of() { sha256sum "$1"; }
else
  die 1 "neither shasum nor sha256sum is on PATH"
fi

# "version<TAB>v", then "sha256<TAB><os>-<arch><TAB>hash" per platform the
# lock lists, in the order first listed.
parsed=$(awk '
  { sub(/\r$/, "") }
  /^[ \t]*#/ { next }
  {
    i = index($0, "=")
    if (i == 0) next
    k = substr($0, 1, i - 1)
    v = substr($0, i + 1)
    gsub(/^[ \t]+|[ \t]+$/, "", k)
    gsub(/^[ \t]+|[ \t]+$/, "", v)
  }
  k == "version" { version = v }
  k ~ /^sha256\./ {
    p = substr(k, 8)
    if (!(p in sha)) order[++n] = p
    sha[p] = v
  }
  END {
    printf "version\t%s\n", version
    for (i = 1; i <= n; i++) printf "sha256\t%s\t%s\n", order[i], sha[order[i]]
  }
' "$lock")
tab=$(printf '\t')
version=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "version" { sub(/^[^\t]*\t/, ""); print }')
lock_hash() { # lock_hash <os>-<arch>: the lock's hash, empty when unlisted
  printf '%s\n' "$parsed" | awk -F "$tab" -v p="$1" '$1 == "sha256" && $2 == p { sub(/^[^\t]*\t[^\t]*\t/, ""); print }'
}
listed=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "sha256" { print $2 }')

nl='
'
bad=
add() { bad="$bad$*$nl"; }

if [ -z "$version" ]; then
  for f in "$bin"/flow-tools-*; do
    [ -e "$f" ] || [ -L "$f" ] || continue
    add "$f: the lock pins no release, so no binary belongs here"
  done
  if [ -n "$bad" ]; then
    printf '%s pins no release (version= is empty), yet %s holds binaries:\n%s' "$lock" "$bin" "$bad" >&2
    exit 1
  fi
  printf '%s: notice: %s pins no release (version= is empty) and %s holds no binary\n' "$me" "$lock" "$bin"
  exit 0
fi

# The four the launcher runs on, then any other the lock lists.
want="darwin-arm64 darwin-amd64 linux-arm64 linux-amd64"
for p in $listed; do
  case " $want " in *" $p "*) ;; *) want="$want $p" ;; esac
done

ok=0
for p in $want; do
  f=$bin/flow-tools-$p
  sha=$(lock_hash "$p")
  if [ ! -f "$f" ]; then
    add "$p: $f is missing"
  elif [ -z "$sha" ]; then
    add "$p: the lock has no sha256.$p= for $f"
  else
    sum=$(sha256_of "$f") || die 1 "cannot hash $f"
    sum=${sum%% *}
    if [ "$sum" = "$sha" ]; then
      ok=$((ok + 1))
    else
      add "$p: the lock pins $sha, $f is $sum"
    fi
  fi
done

for f in "$bin"/flow-tools-*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  name=${f##*/}
  p=${name#flow-tools-}
  case " $want " in
    *" $p "*) ;;
    *) add "$f: the lock pins no flow-tools-$p" ;;
  esac
done

if [ -n "$bad" ]; then
  printf '%s and %s do not match:\n%s' "$bin" "$lock" "$bad" >&2
  exit 1
fi
printf '%s holds the binaries %s pins for %s (%d platforms)\n' "$bin" "$lock" "$version" "$ok"
