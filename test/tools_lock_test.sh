#!/bin/sh
# Tests for .github/scripts/bump-tools-lock.sh and check-tools-lock.sh, in
# POSIX sh: `sh test/tools_lock_test.sh` (dash on Linux, bash 3.2 in POSIX
# mode on macOS). Each case writes a lock and a checksums.txt in a temp dir;
# the release the check fetches is a file:// directory, so no network is used.

# Nothing from the caller's environment may steer a case.
unset CDPATH TOOLS_LOCK TOOLS_RELEASE_URL
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
repo=$(dirname -- "$here")
bump_src=$repo/.github/scripts/bump-tools-lock.sh
check_src=$repo/.github/scripts/check-tools-lock.sh

work=$(mktemp -d) || exit 1
work=$(cd -P -- "$work" && pwd -P)
trap 'rm -rf "$work"' EXIT
pass=0
fail=0

H_DA=$(printf '%064d' 0 | tr 0 a)
H_DB=$(printf '%064d' 0 | tr 0 b)
H_LA=$(printf '%064d' 0 | tr 0 c)
H_LB=$(printf '%064d' 0 | tr 0 d)
H_WIN=$(printf '%064d' 0 | tr 0 e)
H_M=$(printf '%064d' 0 | tr 0 f)

# A fresh case: $case_dir, $lock (TOOLS_LOCK), $sums, $out, $err, $release
# (the file:// directory a check fetches tools-v<version>/checksums.txt from).
setup() {
  case_dir=$(mktemp -d "$work/case.XXXXXX") || exit 1
  lock=$case_dir/tools.lock
  sums=$case_dir/checksums.txt
  out=$case_dir/out
  err=$case_dir/err
  release=$case_dir/release
  mkdir -p "$release"
  # The lock exactly as #64 ships it.
  cat >"$lock" <<'EOF'
# Written by the tools release workflow; merging a change to this file is the update. See bin/flow-tools.
version=
ported=
sha256.darwin-arm64=
sha256.darwin-amd64=
sha256.linux-arm64=
sha256.linux-amd64=
EOF
  # Bare names, as sha256sum prints them inside dist/; windows and machine-tools too.
  cat >"$sums" <<EOF
$H_DB  flow-tools-darwin-amd64
$H_DA  flow-tools-darwin-arm64
$H_LA  flow-tools-linux-amd64
$H_LB  flow-tools-linux-arm64
$H_WIN  flow-tools-windows-amd64.exe
$H_M  machine-tools-darwin-amd64
$H_M  machine-tools-darwin-arm64
$H_M  machine-tools-linux-amd64
$H_M  machine-tools-linux-arm64
EOF
}

# publish <version>: serves $sums as the release tools-v<version>.
publish() {
  mkdir -p "$release/tools-v$1"
  cp "$sums" "$release/tools-v$1/checksums.txt"
}

bump() { # bump <args...>
  TOOLS_LOCK=$lock sh "$bump_src" "$@" >"$out" 2>"$err"
  status=$?
}

check_lock() { # check_lock [<checksums.txt>]
  TOOLS_LOCK=$lock TOOLS_RELEASE_URL=file://$release sh "$check_src" "$@" >"$out" 2>"$err"
  status=$?
}

failed=
check() { # check <description> <condition...>
  desc=$1
  shift
  if ! "$@"; then
    failed="$failed
    expected: $desc"
  fi
}
has() { grep -F -e "$2" "$1" >/dev/null 2>&1; }
lacks() { ! has "$1" "$2"; }
is() { [ "$1" = "$2" ]; }
same() { cmp -s "$1" "$2"; }

result() { # result <name>
  if [ -z "$failed" ]; then
    pass=$((pass + 1))
    printf 'ok - %s\n' "$1"
  else
    fail=$((fail + 1))
    printf 'not ok - %s%s\n    status: %s\n    stdout: %s\n    stderr: %s\n' "$1" "$failed" \
      "$status" "$(cat "$out" 2>/dev/null)" "$(cat "$err" 2>/dev/null)"
  fi
  failed=
}

# --- bump ------------------------------------------------------------------

t_bump_sets_version_hashes_and_ported() {
  setup
  bump 0.1.0 "$sums" "budget load"
  check "exit 0" is "$status" 0
  cat >"$case_dir/want" <<EOF
# Written by the tools release workflow; merging a change to this file is the update. See bin/flow-tools.
version=0.1.0
ported=budget load
sha256.darwin-arm64=$H_DA
sha256.darwin-amd64=$H_DB
sha256.linux-arm64=$H_LB
sha256.linux-amd64=$H_LA
EOF
  check "the lock is the release's" same "$lock" "$case_dir/want"
  result "bump sets the version, each platform's hash by name and ported="
}

t_bump_keeps_other_lines_byte_for_byte() {
  setup
  {
    printf '# a comment with = in it\n'
    printf '\n'
    printf 'unknown.key = kept as is  \n'
    cat "$lock"
    printf '   # indented comment\n'
  } >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  bump 0.1.0 "$sums" ""
  check "exit 0" is "$status" 0
  check "comment line 1" is "$(sed -n 1p "$lock")" "# a comment with = in it"
  check "blank line 2" is "$(sed -n 2p "$lock")" ""
  check "unknown key untouched" is "$(sed -n 3p "$lock")" "unknown.key = kept as is  "
  check "indented comment untouched" is "$(tail -n 1 "$lock")" "   # indented comment"
  check "version set" has "$lock" "version=0.1.0"
  check "line count kept" is "$(wc -l <"$lock" | tr -d ' ')" 11
  result "bump leaves every line it does not own byte for byte"
}

t_bump_with_no_tools_empties_ported() {
  setup
  printf 'ported=budget\n' >>"$lock"
  # flow-tools --tools prints an empty line while no tool is registered.
  bump 0.1.0 "$sums" ""
  check "exit 0" is "$status" 0
  check "every ported= line is empty" is "$(grep -c '^ported=$' "$lock")" 2
  check "no ported tool left" lacks "$lock" "ported=budget"
  result "bump with an empty tool list (the 0.1.0 release) empties ported="
}

t_bump_normalizes_tool_whitespace() {
  setup
  bump 0.1.0 "$sums" "  budget	 load
"
  check "exit 0" is "$status" 0
  check "single spaces" has "$lock" "ported=budget load"
  result "bump writes the tool list with single spaces"
}

t_bump_twice_is_a_no_op() {
  setup
  bump 0.1.0 "$sums" "budget"
  cp "$lock" "$case_dir/first"
  bump 0.1.0 "$sums" "budget"
  check "exit 0" is "$status" 0
  check "unchanged" same "$lock" "$case_dir/first"
  result "bump twice leaves the file unchanged"
}

t_bump_missing_platform_leaves_the_lock() {
  setup
  cp "$lock" "$case_dir/before"
  grep -v 'flow-tools-linux-arm64$' "$sums" >"$case_dir/partial"
  bump 0.1.0 "$case_dir/partial" ""
  check "exit 1" is "$status" 1
  check "names the asset" has "$err" "flow-tools-linux-arm64"
  check "lock untouched" same "$lock" "$case_dir/before"
  check "no temp file left" is "$(find "$case_dir" -name '.tools.lock.*' | wc -l | tr -d ' ')" 0
  result "bump fails, leaving the lock untouched, when the checksums lack a platform"
}

t_bump_matches_by_name_not_position() {
  setup
  # Prefix-sharing names and a reversed order must not be matched.
  cat >"$sums" <<EOF
$H_WIN  flow-tools-linux-amd64.sig
$H_LA  flow-tools-linux-amd64
$H_WIN  xflow-tools-darwin-arm64
$H_DA *flow-tools-darwin-arm64
$H_DB  flow-tools-darwin-amd64
$H_LB  flow-tools-linux-arm64
EOF
  bump 0.1.0 "$sums" ""
  check "exit 0" is "$status" 0
  check "linux-amd64 by exact name" has "$lock" "sha256.linux-amd64=$H_LA"
  check "darwin-arm64 from a binary-mode line" has "$lock" "sha256.darwin-arm64=$H_DA"
  check "no near-miss hash" lacks "$lock" "$H_WIN"
  result "bump matches each hash by exact asset name, never by position or prefix"
}

t_bump_rejects_bad_input() {
  setup
  cp "$lock" "$case_dir/before"
  bump v0.1.0 "$sums" ""
  check "a v-prefixed version: exit 1" is "$status" 1
  bump 0.1 "$sums" ""
  check "a two-part version: exit 1" is "$status" 1
  bump 0.1.0 "$sums" "budget;rm"
  check "a tool name with a ;: exit 1" is "$status" 1
  bump 0.1.0 "$case_dir/none" ""
  check "a missing checksums file: exit 1" is "$status" 1
  : >"$case_dir/empty"
  bump 0.1.0 "$case_dir/empty" ""
  check "an empty checksums file: exit 1" is "$status" 1
  check "an empty checksums file: says so" has "$err" "empty"
  bump 0.1.0 "$sums"
  check "two arguments: exit 2" is "$status" 2
  sed "s/^$H_LA /XYZ /" "$sums" >"$case_dir/badhash"
  bump 0.1.0 "$case_dir/badhash" ""
  check "a malformed hash: exit 1" is "$status" 1
  check "names the asset" has "$err" "flow-tools-linux-amd64"
  { cat "$sums"; printf '%s  flow-tools-linux-amd64\n' "$H_WIN"; } >"$case_dir/dup"
  bump 0.1.0 "$case_dir/dup" ""
  check "two hashes for one asset: exit 1" is "$status" 1
  check "lock untouched" same "$lock" "$case_dir/before"
  result "bump rejects a bad version, tool name, hash, duplicate or argument count"
}

t_bump_needs_version_and_ported_lines() {
  setup
  grep -v '^ported=' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  cp "$lock" "$case_dir/before"
  bump 0.1.0 "$sums" ""
  check "exit 1" is "$status" 1
  check "names ported=" has "$err" "ported="
  check "lock untouched" same "$lock" "$case_dir/before"
  result "bump fails on a lock with no ported= line"
}

# --- check -----------------------------------------------------------------

t_check_passes_after_bump() {
  setup
  bump 0.1.0 "$sums" ""
  check_lock "$sums"
  check "exit 0" is "$status" 0
  check "says ok" has "$out" "0.1.0"
  result "check passes after bump"
}

t_check_fetches_the_release_checksums() {
  setup
  bump 0.1.0 "$sums" ""
  publish 0.1.0
  check_lock
  check "exit 0" is "$status" 0
  result "check with no argument fetches checksums.txt of the release the lock names"
}

t_check_names_an_altered_hash() {
  setup
  bump 0.1.0 "$sums" ""
  sed "s/^sha256.linux-arm64=.*/sha256.linux-arm64=$H_M/" "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  sed "s/^sha256.darwin-amd64=.*/sha256.darwin-amd64=$H_M/" "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names linux-arm64" has "$err" "linux-arm64"
  check "names darwin-amd64 too" has "$err" "darwin-amd64"
  check "not the matching ones" lacks "$err" "darwin-arm64"
  result "check fails naming every platform whose hash differs"
}

t_check_fails_for_a_wrong_version() {
  setup
  bump 0.1.0 "$sums" ""
  publish 0.2.0
  check_lock
  check "exit 1" is "$status" 1
  check "names the url" has "$err" "tools-v0.1.0/checksums.txt"
  result "check fails when the release the lock names does not exist"
}

t_check_fails_on_an_empty_download() {
  setup
  bump 0.1.0 "$sums" ""
  mkdir -p "$release/tools-v0.1.0"
  : >"$release/tools-v0.1.0/checksums.txt"
  check_lock
  check "exit 1" is "$status" 1
  check "says the download is empty" has "$err" "empty"
  result "an empty checksums download is a failure, never a pass"
}

t_check_fails_on_an_empty_or_unrelated_argument() {
  setup
  bump 0.1.0 "$sums" ""
  : >"$case_dir/empty"
  check_lock "$case_dir/empty"
  check "an empty file: exit 1" is "$status" 1
  check "an empty file: says so" has "$err" "empty"
  check "an empty file: never matches" lacks "$out" "matches"
  printf '%s  something-else\n' "$H_M" >"$case_dir/unrelated"
  check_lock "$case_dir/unrelated"
  check "unrelated checksums: exit 1" is "$status" 1
  check "unrelated checksums: names a platform" has "$err" "flow-tools-linux-amd64"
  result "check fails on an empty or unrelated checksums.txt argument"
}

t_check_fails_for_a_missing_platform_hash() {
  setup
  bump 0.1.0 "$sums" ""
  sed 's/^sha256.linux-amd64=.*/sha256.linux-amd64=/' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  grep -v 'flow-tools-darwin-amd64$' "$sums" >"$case_dir/partial"
  bump 0.1.0 "$sums" ""
  check_lock "$case_dir/partial"
  check "a hash the release lacks: exit 1" is "$status" 1
  check "names darwin-amd64" has "$err" "darwin-amd64"
  result "check fails for a platform with no hash in the lock or in the release"
}

t_check_passes_an_unpinned_lock_with_a_notice() {
  setup
  check_lock
  check "exit 0" is "$status" 0
  check "a notice" has "$out" "no release"
  result "check passes the shipped lock (empty version=) with a notice"
}

t_check_fails_a_lock_missing_a_launcher_platform() {
  setup
  bump 0.1.0 "$sums" ""
  grep -v '^sha256.linux-arm64=' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names linux-arm64" has "$err" "linux-arm64"
  sed "s/^sha256.darwin-arm64=.*/sha256.darwin-arm64=$H_M/" "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "both problems in one report: linux-arm64" has "$err" "linux-arm64"
  check "both problems in one report: darwin-arm64" has "$err" "darwin-arm64"
  result "check fails a pinned lock that drops one of the four platforms the launcher runs on"
}

t_check_fails_an_unpinned_lock_with_hashes() {
  setup
  bump 0.1.0 "$sums" "budget"
  sed 's/^version=.*/version=/' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "says why" has "$err" "version="
  result "check fails a lock with an empty version= that still pins hashes or tools"
}

t_check_ignores_windows_and_machine_lines() {
  setup
  bump 0.1.0 "$sums" ""
  sed 's/^\([0-9a-f]*\)  \(flow-tools-windows-amd64.exe\)$/0000  \2/' "$sums" >"$case_dir/odd"
  check_lock "$case_dir/odd"
  check "exit 0" is "$status" 0
  check "windows not mentioned" lacks "$err" "windows"
  result "windows and machine-tools lines in checksums.txt are ignored"
}

t_check_last_duplicate_key_wins() {
  setup
  bump 0.1.0 "$sums" ""
  printf 'sha256.linux-amd64=%s\n' "$H_M" >>"$lock"
  check_lock "$sums"
  check "exit 1: the later wrong hash is the one the launcher reads" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  result "check reads the last of a repeated key, as the launcher does"
}

t_check_rejects_a_hash_with_an_embedded_tab() {
  setup
  bump 0.1.0 "$sums" ""
  # The launcher reads "<hash><TAB>junk" whole and rejects it as not hex.
  awk -v h="$H_LA" '/^sha256.linux-amd64=/ { print "sha256.linux-amd64=" h "\tjunk"; next } { print }' "$lock" >"$case_dir/lock" &&
    mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  result "check fails a hash with an embedded tab, which the launcher rejects"
}

t_check_rejects_a_version_with_an_embedded_tab() {
  setup
  bump 0.1.0 "$sums" ""
  awk '/^version=/ { print "version=0.1.0\tjunk"; next } { print }' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names version" has "$err" "version"
  result "check fails a version with an embedded tab, which the launcher rejects"
}

t_bump_keeps_the_lock_mode() {
  setup
  chmod 640 "$lock"
  bump 0.1.0 "$sums" ""
  check "exit 0" is "$status" 0
  check "mode kept" test -n "$(find "$lock" -perm 0640)"
  check "pinned" has "$lock" "version=0.1.0"
  result "bump replaces the lock and keeps its mode"
}

t_check_rejects_a_bad_version() {
  setup
  bump 0.1.0 "$sums" ""
  sed 's/^version=.*/version=..\/..\/x/' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names version" has "$err" "version"
  result "check rejects a version that is not X.Y.Z"
}

for t in \
  t_bump_sets_version_hashes_and_ported t_bump_keeps_other_lines_byte_for_byte \
  t_bump_with_no_tools_empties_ported t_bump_normalizes_tool_whitespace t_bump_twice_is_a_no_op \
  t_bump_missing_platform_leaves_the_lock t_bump_matches_by_name_not_position t_bump_rejects_bad_input \
  t_bump_needs_version_and_ported_lines \
  t_check_passes_after_bump t_check_fetches_the_release_checksums t_check_names_an_altered_hash \
  t_check_fails_for_a_wrong_version t_check_fails_on_an_empty_download \
  t_check_fails_on_an_empty_or_unrelated_argument \
  t_check_fails_for_a_missing_platform_hash t_check_passes_an_unpinned_lock_with_a_notice \
  t_check_fails_an_unpinned_lock_with_hashes t_check_ignores_windows_and_machine_lines \
  t_check_fails_a_lock_missing_a_launcher_platform \
  t_check_last_duplicate_key_wins t_check_rejects_a_bad_version \
  t_check_rejects_a_hash_with_an_embedded_tab t_check_rejects_a_version_with_an_embedded_tab \
  t_bump_keeps_the_lock_mode; do
  "$t"
done

printf '# %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] && [ "$pass" -gt 0 ]
