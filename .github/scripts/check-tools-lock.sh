#!/bin/sh
# check-tools-lock.sh [checksums.txt]
#
# Fails unless plugins/flow/tools.lock pins exactly what its release holds:
# every sha256.<os>-<arch>= the lock lists must equal the hash checksums.txt
# gives flow-tools-<os>-<arch>, and the four platforms the launcher runs on
# must be listed. checksums.txt is the argument, else it is fetched from the
# release tools-v<version> the lock names. Keys are read as the launcher reads
# them: comments skipped, the last of a repeated key wins.
# A lock that pins nothing (empty version=, no hash, no tool) passes with a
# notice: that is the state before the first release. It does not check
# ported= against the binary: the release workflow's bump sets it from what the
# released binary's --tools prints, and a port PR never edits the lock.
#
# TOOLS_LOCK names another lock and TOOLS_RELEASE_URL replaces the releases
# URL before /tools-v<version>/checksums.txt (the tests use both).

set -eu
unset CDPATH
me=check-tools-lock

die() {
  code=$1
  shift
  printf '%s: %s\n' "$me" "$*" >&2
  exit "$code"
}

if [ $# -gt 1 ]; then
  printf 'usage: %s [checksums.txt]\n' "$0" >&2
  exit 2
fi

here=$(cd -P -- "$(dirname -- "$0")" && pwd -P)
lock=${TOOLS_LOCK:-$(dirname -- "$(dirname -- "$here")")/plugins/flow/tools.lock}
[ -f "$lock" ] && [ -r "$lock" ] || die 1 "cannot read $lock"

# The lock, its keys read as the launcher reads them: "version<TAB>v", "ported<TAB>p", then
# "sha256<TAB><os>-<arch><TAB>hash" per platform, in the order first listed.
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
  k == "ported" { gsub(/[ \t]+/, " ", v); ported = v }
  k ~ /^sha256\./ {
    p = substr(k, 8)
    if (!(p in sha)) order[++n] = p
    sha[p] = v
  }
  END {
    printf "version\t%s\nported\t%s\n", version, ported
    for (i = 1; i <= n; i++) printf "sha256\t%s\t%s\n", order[i], sha[order[i]]
  }
' "$lock")
tab=$(printf '\t')
# The whole value, a tab in it included.
version=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "version" { sub(/^[^\t]*\t/, ""); print }')
ported=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "ported" { print $2 }')
platforms=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "sha256" { print $2 }')
pinned=$(printf '%s\n' "$parsed" | awk -F "$tab" '$1 == "sha256" && $3 != "" { print $2 }')

if [ -z "$version" ]; then
  if [ -n "$ported" ] || [ -n "$pinned" ]; then
    die 1 "$lock has an empty version= but still pins tools (ported=$ported) or hashes (for: $(printf '%s' "$pinned" | tr '\n' ' ')); a lock with no release pins nothing"
  fi
  printf '%s: notice: %s pins no release (version= is empty); nothing to check\n' "$me" "$lock"
  exit 0
fi

case $version in
  *[!0-9.]* | .* | *. | *..*) die 1 "version \"$version\" in $lock is not X.Y.Z" ;;
esac
[ "$(printf '%s' "$version" | tr -cd . | wc -c | tr -d ' ')" -eq 2 ] || die 1 "version \"$version\" in $lock is not X.Y.Z"
# Each platform the launcher runs on must be pinned, or the bump would commit no binary for it.
unlisted=
for p in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  printf '%s\n' "$platforms" | grep -qxF "$p" || unlisted="$unlisted $p"
done

if [ $# -eq 1 ]; then
  sums=$1
  [ -f "$sums" ] && [ -r "$sums" ] || die 1 "cannot read $sums"
  [ -s "$sums" ] || die 1 "$sums is empty"
else
  command -v curl >/dev/null 2>&1 || die 1 "no curl on PATH to fetch the release's checksums.txt"
  url=${TOOLS_RELEASE_URL:-https://github.com/zoolutions/claude-plugins/releases/download}/tools-v$version/checksums.txt
  sums=$(mktemp) || die 1 "cannot make a temp file"
  trap 'rm -f "$sums"' EXIT
  trap 'rm -f "$sums"; exit 129' HUP
  trap 'rm -f "$sums"; exit 130' INT
  trap 'rm -f "$sums"; exit 143' TERM
  # macOS's curl 8.14 exits 0 when --retry meets a 404 or a missing file://:
  # an empty download is a failed one.
  if ! curl -fsSL --retry 2 --connect-timeout 10 --max-time 60 -o "$sums" "$url" || [ ! -s "$sums" ]; then
    die 1 "the download of $url failed or was empty: does the release tools-v$version exist?"
  fi
fi

if ! printf '%s\n' "$parsed" | awk -F "$tab" -v lock="$lock" -v version="$version" -v sums="$sums" -v unlisted="$unlisted" '
  BEGIN {
    n = split(unlisted, missing, " ")
    for (i = 1; i <= n; i++) bad = bad missing[i] ": the lock has no sha256." missing[i] "= line\n"
    while ((getline line < sums) > 0) {
      sub(/\r$/, "", line)
      if (split(line, f, " ") != 2) continue
      name = f[2]
      sub(/^\*/, "", name)
      hash[name] = f[1]
    }
    close(sums)
  }
  $1 == "sha256" && NF != 3 { bad = bad $2 ": the lock hash holds a tab\n"; next }
  $1 == "sha256" {
    asset = "flow-tools-" $2
    if ($3 == "") bad = bad $2 ": the lock has no hash\n"
    else if (!(asset in hash)) bad = bad $2 ": the release tools-v" version " has no " asset "\n"
    else if (hash[asset] != $3) bad = bad $2 ": the lock pins " $3 ", the release has " hash[asset] "\n"
    else ok++
  }
  END {
    if (bad != "") {
      printf "%s does not match the release tools-v%s:\n%s", lock, version, bad > "/dev/stderr"
      exit 1
    }
    printf "%s matches the release tools-v%s (%d platforms)\n", lock, version, ok
  }
'; then
  exit 1
fi
