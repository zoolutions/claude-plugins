#!/bin/sh
# bump-tools-lock.sh <version> <checksums.txt> <tools>
#
# Pins plugins/flow/tools.lock to the release tools-v<version>: sets version=,
# sets ported= to <tools> (what the released `flow-tools --tools` prints; empty
# while no tool is registered), and sets every sha256.<os>-<arch>= the lock
# lists to the hash checksums.txt gives the asset flow-tools-<os>-<arch>,
# matched by exact name. Every other line is kept byte for byte, and running it
# twice changes nothing. On any error the lock is left untouched.
#
# The release workflow runs it; so can a person. TOOLS_LOCK names another lock
# (the tests use it).

set -eu
unset CDPATH
me=bump-tools-lock

die() {
  code=$1
  shift
  printf '%s: %s\n' "$me" "$*" >&2
  exit "$code"
}

if [ $# -ne 3 ]; then
  printf 'usage: %s <version> <checksums.txt> <tools>\n' "$0" >&2
  exit 2
fi
version=$1
sums=$2

here=$(cd -P -- "$(dirname -- "$0")" && pwd -P)
lock=${TOOLS_LOCK:-$(dirname -- "$(dirname -- "$here")")/plugins/flow/tools.lock}

# X.Y.Z, digits only: the tag is tools-vX.Y.Z, and check-tools-lock.sh fetches its checksums.txt.
case $version in
  '' | *[!0-9.]* | .* | *. | *..*) die 1 "version \"$version\" is not X.Y.Z" ;;
esac
[ "$(printf '%s' "$version" | tr -cd . | wc -c | tr -d ' ')" -eq 2 ] || die 1 "version \"$version\" is not X.Y.Z"

# One space between names, none around them.
tools=$(printf '%s' "$3" | tr '\t\r\n' '   ' | tr -s ' ')
tools=${tools# }
tools=${tools% }
case $tools in
  *[!a-z0-9_\ -]*) die 1 "tools \"$tools\" holds a character a tool name cannot have" ;;
esac

[ -f "$sums" ] && [ -r "$sums" ] || die 1 "cannot read $sums"
[ -s "$sums" ] || die 1 "$sums is empty"
[ -f "$lock" ] && [ -r "$lock" ] || die 1 "cannot read $lock"

tmp=$(mktemp "$(dirname -- "$lock")/.tools.lock.XXXXXX") || die 1 "cannot write beside $lock"
trap 'rm -f "$tmp"' EXIT
trap 'rm -f "$tmp"; exit 129' HUP
trap 'rm -f "$tmp"; exit 130' INT
trap 'rm -f "$tmp"; exit 143' TERM
# The temp file takes the lock's mode, so the rename below keeps it.
cp -p "$lock" "$tmp" || die 1 "cannot write beside $lock"

if ! awk -v version="$version" -v tools="$tools" '
  FNR == NR {
    sub(/\r$/, "")
    if ($0 ~ /^[ \t]*$/) next
    name = $2
    sub(/^\*/, "", name)
    if (NF != 2) { bad = bad "checksums line " FNR " is not \"<sha256>  <name>\": " $0 "\n"; next }
    if ((name in hash) && hash[name] != $1) dup[name] = 1
    hash[name] = $1
    next
  }
  {
    line = $0
    sub(/\r$/, "", line)
    if (line ~ /^[ \t]*#/ || index(line, "=") == 0) { print; next }
    key = substr(line, 1, index(line, "=") - 1)
    gsub(/^[ \t]+|[ \t]+$/, "", key)
    if (key == "version") { print "version=" version; saw_version = 1; next }
    if (key == "ported") { print "ported=" tools; saw_ported = 1; next }
    if (key !~ /^sha256\./) { print; next }
    asset = "flow-tools-" substr(key, 8)
    if (!(asset in hash)) bad = bad "checksums.txt has no " asset " (the lock lists " key ")\n"
    else if (asset in dup) bad = bad "checksums.txt gives " asset " two different hashes\n"
    else if (length(hash[asset]) != 64 || hash[asset] ~ /[^0-9a-f]/) bad = bad "the hash of " asset " is not 64 lowercase hex digits: " hash[asset] "\n"
    print key "=" hash[asset]
  }
  END {
    if (!saw_version) bad = bad "the lock has no version= line\n"
    if (!saw_ported) bad = bad "the lock has no ported= line\n"
    if (bad != "") { printf "%s", bad > "/dev/stderr"; exit 1 }
  }
' "$sums" "$lock" >"$tmp"; then
  die 1 "$lock left unchanged"
fi

if cmp -s "$tmp" "$lock"; then
  printf '%s: %s already pins %s\n' "$me" "$lock" "$version"
  exit 0
fi
# A rename, so the lock is never half written.
mv -f "$tmp" "$lock" || die 1 "cannot replace $lock"
printf '%s: %s now pins %s (ported: %s)\n' "$me" "$lock" "$version" "${tools:-none}"
