#!/bin/sh
# Tests for .github/scripts/bump-tools-lock.sh, check-tools-lock.sh,
# check-flow-binaries.sh and pin-flow-tools.sh, in POSIX sh:
# `sh test/tools_lock_test.sh` (dash on Linux, bash 3.2 in POSIX mode on
# macOS). Each case writes a lock and a checksums.txt in a temp dir; the
# release the check fetches is a file:// directory, so no network is used.
# The pin cases run in a throw-away git repository holding copies of the
# scripts, so they never touch this checkout.

# Nothing from the caller's environment may steer a case.
unset CDPATH TOOLS_LOCK TOOLS_RELEASE_URL TOOLS_BIN GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
repo=$(dirname -- "$here")
bump_src=$repo/.github/scripts/bump-tools-lock.sh
check_src=$repo/.github/scripts/check-tools-lock.sh
binaries_src=$repo/.github/scripts/check-flow-binaries.sh
pin_src=$repo/.github/scripts/pin-flow-tools.sh
platforms="darwin-arm64 darwin-amd64 linux-arm64 linux-amd64"

if command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | awk '{ print $1 }'; }
else
  sha256() { sha256sum "$1" | awk '{ print $1 }'; }
fi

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
  check "exit 1: the later wrong hash is the one that counts" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  result "check reads the last of a repeated key, as the launcher does"
}

t_check_rejects_a_hash_with_an_embedded_tab() {
  setup
  bump 0.1.0 "$sums" ""
  # "<hash><TAB>junk", read whole, is not 64 hex digits.
  awk -v h="$H_LA" '/^sha256.linux-amd64=/ { print "sha256.linux-amd64=" h "\tjunk"; next } { print }' "$lock" >"$case_dir/lock" &&
    mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  result "check fails a hash with an embedded tab, which is no hash"
}

t_check_rejects_a_version_with_an_embedded_tab() {
  setup
  bump 0.1.0 "$sums" ""
  awk '/^version=/ { print "version=0.1.0\tjunk"; next } { print }' "$lock" >"$case_dir/lock" && mv "$case_dir/lock" "$lock"
  check_lock "$sums"
  check "exit 1" is "$status" 1
  check "names version" has "$err" "version"
  result "check fails a version with an embedded tab, which is not X.Y.Z"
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

# --- check-flow-binaries ---------------------------------------------------

# A plugin directory beside the case's lock: $plugin/tools.lock, $plugin/bin
# with the launcher and a distinct fake binary per platform, the lock pinning
# their hashes. Sets $lock to it.
setup_binaries() {
  setup
  plugin=$case_dir/plugins/flow
  bin=$plugin/bin
  mkdir -p "$bin"
  printf '#!/bin/sh\n' >"$bin/flow-tools"
  {
    printf '# a pinned lock\nversion=0.2.0\nported=budget\n'
    for p in $platforms; do
      printf 'binary for %s\n' "$p" >"$bin/flow-tools-$p"
      chmod 755 "$bin/flow-tools-$p"
      printf 'sha256.%s=%s\n' "$p" "$(sha256 "$bin/flow-tools-$p")"
    done
  } >"$plugin/tools.lock"
  lock=$plugin/tools.lock
}

check_binaries() { # check_binaries [<env assignments>...]
  env TOOLS_LOCK="$lock" "$@" sh "$binaries_src" >"$out" 2>"$err"
  status=$?
}

t_binaries_pass_when_they_match_the_lock() {
  setup_binaries
  check_binaries
  check "exit 0" is "$status" 0
  check "says how many" has "$out" "4 platforms"
  check "quiet stderr" is "$(cat "$err")" ""
  mv "$bin" "$case_dir/elsewhere"
  check_binaries TOOLS_BIN="$case_dir/elsewhere"
  check "TOOLS_BIN names another directory: exit 0" is "$status" 0
  result "check-flow-binaries passes four binaries that match the lock"
}

t_binaries_altered_byte_fails_naming_both_hashes() {
  setup_binaries
  want=$(sha256 "$bin/flow-tools-darwin-arm64")
  printf 'binary for darwin-arm65\n' >"$bin/flow-tools-darwin-arm64"
  got=$(sha256 "$bin/flow-tools-darwin-arm64")
  check_binaries
  check "exit 1" is "$status" 1
  check "names the platform" has "$err" "darwin-arm64"
  check "names the lock's hash" has "$err" "$want"
  check "names the file's hash" has "$err" "$got"
  check "not the matching ones" lacks "$err" "linux-amd64"
  result "check-flow-binaries fails a binary one byte off, naming the platform and both hashes"
}

t_binaries_missing_one_fails_naming_the_path() {
  setup_binaries
  rm -f "$bin/flow-tools-linux-arm64"
  check_binaries
  check "exit 1" is "$status" 1
  check "names the path" has "$err" "$bin/flow-tools-linux-arm64"
  result "check-flow-binaries fails a missing binary, naming its path"
}

t_binaries_unpinned_lock_with_none_passes() {
  setup
  plugin=$case_dir/plugins/flow
  mkdir -p "$plugin/bin"
  printf '#!/bin/sh\n' >"$plugin/bin/flow-tools"
  cp "$lock" "$plugin/tools.lock"
  lock=$plugin/tools.lock
  check_binaries
  check "exit 0" is "$status" 0
  check "a notice" has "$out" "no release"
  result "check-flow-binaries passes an unpinned lock with no binary, with a notice"
}

t_binaries_unpinned_lock_with_a_stray_fails() {
  setup
  plugin=$case_dir/plugins/flow
  mkdir -p "$plugin/bin"
  printf '#!/bin/sh\n' >"$plugin/bin/flow-tools"
  printf 'stray\n' >"$plugin/bin/flow-tools-linux-amd64"
  cp "$lock" "$plugin/tools.lock"
  lock=$plugin/tools.lock
  check_binaries
  check "exit 1" is "$status" 1
  check "names the stray" has "$err" "flow-tools-linux-amd64"
  result "check-flow-binaries fails a binary that an unpinned lock does not pin"
}

t_binaries_extra_windows_exe_fails() {
  setup_binaries
  printf 'windows\n' >"$bin/flow-tools-windows-amd64.exe"
  check_binaries
  check "exit 1" is "$status" 1
  check "names it" has "$err" "flow-tools-windows-amd64.exe"
  result "check-flow-binaries fails a flow-tools-* file the lock does not list"
}

t_binaries_last_duplicate_key_wins() {
  setup_binaries
  printf 'sha256.linux-amd64=%s\n' "$H_M" >>"$lock"
  check_binaries
  check "a later wrong hash: exit 1" is "$status" 1
  check "names linux-amd64" has "$err" "linux-amd64"
  printf 'sha256.linux-amd64=%s\n' "$(sha256 "$bin/flow-tools-linux-amd64")" >>"$lock"
  check_binaries
  check "a later right hash: exit 0" is "$status" 0
  result "check-flow-binaries reads the last of a repeated key, as the launcher does"
}

# --- pin-flow-tools --------------------------------------------------------

# A throw-away git repository ($repo_dir) with copies of the four scripts, a
# lock pinning 0.1.0 and no binary beside the launcher, committed; and a
# release directory ($rel) with the four unix assets (mode 0644, as a download
# leaves them) and their checksums.txt, windows and machine-tools lines too.
setup_pin() {
  setup
  repo_dir=$case_dir/repo
  rel=$case_dir/rel
  plugin=$repo_dir/plugins/flow
  bin=$plugin/bin
  mkdir -p "$repo_dir/.github/scripts" "$bin" "$rel"
  for s in "$bump_src" "$check_src" "$binaries_src" "$pin_src"; do
    cp "$s" "$repo_dir/.github/scripts/" && chmod 755 "$repo_dir/.github/scripts/${s##*/}"
  done
  printf '#!/bin/sh\n' >"$bin/flow-tools"
  chmod 755 "$bin/flow-tools"
  sed -e 's/^version=.*/version=0.1.0/' \
    -e "s/^sha256.darwin-arm64=.*/sha256.darwin-arm64=$H_DA/" -e "s/^sha256.darwin-amd64=.*/sha256.darwin-amd64=$H_DB/" \
    -e "s/^sha256.linux-arm64=.*/sha256.linux-arm64=$H_LB/" -e "s/^sha256.linux-amd64=.*/sha256.linux-amd64=$H_LA/" \
    "$lock" >"$plugin/tools.lock"
  lock=$plugin/tools.lock
  : >"$rel/checksums.txt"
  for p in $platforms; do
    printf 'release 0.2.0 for %s\n' "$p" >"$rel/flow-tools-$p"
    chmod 644 "$rel/flow-tools-$p"
    printf '%s  flow-tools-%s\n' "$(sha256 "$rel/flow-tools-$p")" "$p" >>"$rel/checksums.txt"
  done
  printf '%s  flow-tools-windows-amd64.exe\n%s  machine-tools-linux-amd64\n' "$H_WIN" "$H_M" >>"$rel/checksums.txt"
  git -C "$repo_dir" init -q
  git -C "$repo_dir" add -A
  commit_all initial
}

commit_all() { # commit_all <message>
  git -C "$repo_dir" -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false \
    commit -q -m "$1"
}

pin() { # pin <args...>
  (cd "$repo_dir" && sh .github/scripts/pin-flow-tools.sh "$@") >"$out" 2>"$err"
  status=$?
}

# Everything pin may touch: the lock, each binary and its mode, and the index.
state() {
  {
    cat "$lock"
    for p in $platforms; do
      f=$bin/flow-tools-$p
      if [ -f "$f" ]; then
        printf '%s %s %s\n' "$p" "$(sha256 "$f")" "$([ -x "$f" ] && echo x || echo -)"
      else
        printf '%s absent\n' "$p"
      fi
    done
    git -C "$repo_dir" ls-files -s
    git -C "$repo_dir" status --porcelain
  } 2>&1
}

t_pin_writes_the_lock_the_binaries_and_the_index() {
  setup_pin
  pin 0.2.0 "$rel" "budget load"
  check "exit 0" is "$status" 0
  check "version" has "$lock" "version=0.2.0"
  check "ported" has "$lock" "ported=budget load"
  for p in $platforms; do
    check "$p hash pinned" has "$lock" "sha256.$p=$(sha256 "$rel/flow-tools-$p")"
    check "$p is the release's bytes" same "$bin/flow-tools-$p" "$rel/flow-tools-$p"
    check "$p is mode 755" test -n "$(find "$bin/flow-tools-$p" -perm 0755)"
    check "$p staged as 100755" is "$(git -C "$repo_dir" ls-files -s "plugins/flow/bin/flow-tools-$p" | awk '{ print $1 }')" 100755
  done
  check "the lock and the four binaries are staged" is "$(git -C "$repo_dir" diff --cached --name-only | tr '\n' ' ')" \
    "plugins/flow/bin/flow-tools-darwin-amd64 plugins/flow/bin/flow-tools-darwin-arm64 plugins/flow/bin/flow-tools-linux-amd64 plugins/flow/bin/flow-tools-linux-arm64 plugins/flow/tools.lock "
  check "nothing unstaged" is "$(git -C "$repo_dir" status --porcelain | grep -v '^[AM] ' || true)" ""
  check "no temp file left" is "$(find "$plugin" -name '.*' -type f | wc -l | tr -d ' ')" 0
  check "a pinned check passes" sh -c "TOOLS_LOCK='$lock' sh '$binaries_src' >/dev/null"
  result "pin writes the lock and the four binaries (755) and stages all five"
}

t_pin_twice_is_a_no_op() {
  setup_pin
  pin 0.2.0 "$rel" "budget"
  check "first: exit 0" is "$status" 0
  state >"$case_dir/first"
  pin 0.2.0 "$rel" "budget"
  check "second: exit 0" is "$status" 0
  state >"$case_dir/second"
  check "nothing changed" same "$case_dir/first" "$case_dir/second"
  commit_all pinned
  state >"$case_dir/committed"
  pin 0.2.0 "$rel" "budget"
  check "after the commit: exit 0" is "$status" 0
  state >"$case_dir/third"
  check "nothing changed after the commit" same "$case_dir/committed" "$case_dir/third"
  result "pin run twice changes nothing"
}

t_pin_tampered_asset_leaves_everything() {
  setup_pin
  state >"$case_dir/before"
  printf 'release 0.2.0 for linux-arm65\n' >"$rel/flow-tools-linux-arm64"
  pin 0.2.0 "$rel" "budget"
  check "exit 1" is "$status" 1
  check "names the asset" has "$err" "flow-tools-linux-arm64"
  state >"$case_dir/after"
  check "lock, binaries and index untouched" same "$case_dir/before" "$case_dir/after"
  result "pin with an asset that differs from checksums.txt leaves all five files untouched"
}

t_pin_missing_asset_leaves_everything() {
  setup_pin
  state >"$case_dir/before"
  rm -f "$rel/flow-tools-darwin-amd64"
  pin 0.2.0 "$rel" "budget"
  check "exit 1" is "$status" 1
  check "names the asset" has "$err" "flow-tools-darwin-amd64"
  state >"$case_dir/after"
  check "lock, binaries and index untouched" same "$case_dir/before" "$case_dir/after"
  result "pin with a missing asset leaves all five files untouched"
}

t_pin_failing_check_restores_the_previous_pin() {
  setup_pin
  # HEAD pins 0.2.0 with its binaries; then 0.3.0 is pinned over it while a
  # stray file makes check-flow-binaries fail after the copy.
  pin 0.2.0 "$rel" "budget"
  commit_all pinned
  for p in $platforms; do
    printf 'release 0.3.0 for %s\n' "$p" >"$rel/flow-tools-$p"
  done
  : >"$rel/checksums.txt"
  for p in $platforms; do
    printf '%s  flow-tools-%s\n' "$(sha256 "$rel/flow-tools-$p")" "$p" >>"$rel/checksums.txt"
  done
  printf 'windows\n' >"$bin/flow-tools-windows-amd64.exe"
  state >"$case_dir/before"
  pin 0.3.0 "$rel" "budget"
  check "exit 1" is "$status" 1
  check "names the stray" has "$err" "flow-tools-windows-amd64.exe"
  state >"$case_dir/after"
  check "the 0.2.0 lock, binaries and index are back" same "$case_dir/before" "$case_dir/after"
  check "no temp file left" is "$(find "$plugin" -name '.*' -type f | wc -l | tr -d ' ')" 0
  result "pin restores the lock and the binaries when a check fails after the copy"
}

t_pin_failing_backup_changes_nothing() {
  setup_pin
  pin 0.2.0 "$rel" "budget"
  commit_all pinned
  state >"$case_dir/before"
  # A cp that fails on its second call: the backup of the first binary.
  real_cp=$(command -v cp)
  mkdir -p "$case_dir/shim"
  cat >"$case_dir/shim/cp" <<EOF
#!/bin/sh
n=\$(cat "$case_dir/cp-calls" 2>/dev/null || echo 0)
n=\$((n + 1))
echo "\$n" >"$case_dir/cp-calls"
[ "\$n" -eq 2 ] && exit 1
exec "$real_cp" "\$@"
EOF
  chmod 755 "$case_dir/shim/cp"
  (cd "$repo_dir" && PATH="$case_dir/shim:$PATH" sh .github/scripts/pin-flow-tools.sh 0.2.0 "$rel" "budget") >"$out" 2>"$err"
  status=$?
  check "exit 1" is "$status" 1
  check "says the save failed" has "$err" "cannot save"
  state >"$case_dir/after"
  check "lock, binaries and index untouched" same "$case_dir/before" "$case_dir/after"
  result "pin that cannot back up the binaries changes nothing"
}

t_pin_failing_git_add_restores_the_index() {
  setup_pin
  # Something already staged: a lock edit the run must not lose.
  printf '# staged by hand\n' >>"$lock"
  git -C "$repo_dir" add -- plugins/flow/tools.lock
  state >"$case_dir/before"
  # A git whose add of the lock fails, after the binaries were added.
  real_git=$(command -v git)
  mkdir -p "$case_dir/shim"
  cat >"$case_dir/shim/git" <<EOF
#!/bin/sh
for a in "\$@"; do
  case \$a in */tools.lock) [ "\$3" = add ] && exit 1 ;; esac
done
exec "$real_git" "\$@"
EOF
  chmod 755 "$case_dir/shim/git"
  (cd "$repo_dir" && PATH="$case_dir/shim:$PATH" sh .github/scripts/pin-flow-tools.sh 0.2.0 "$rel" "budget") >"$out" 2>"$err"
  status=$?
  check "exit 1" is "$status" 1
  check "says git add failed" has "$err" "git add failed"
  state >"$case_dir/after"
  check "lock, binaries and the staged lock edit untouched" same "$case_dir/before" "$case_dir/after"
  result "pin whose git add fails puts the index back as it was"
}

t_pin_signal_while_staging_restores_the_index() {
  setup_pin
  printf '# staged by hand\n' >>"$lock"
  git -C "$repo_dir" add -- plugins/flow/tools.lock
  state >"$case_dir/before"
  # A git that TERMs the script as it adds the lock, after the binaries were added.
  real_git=$(command -v git)
  mkdir -p "$case_dir/shim"
  cat >"$case_dir/shim/git" <<EOF
#!/bin/sh
for a in "\$@"; do
  case \$a in */tools.lock) [ "\$3" = add ] && { kill -TERM \$PPID; exit 1; } ;; esac
done
exec "$real_git" "\$@"
EOF
  chmod 755 "$case_dir/shim/git"
  (cd "$repo_dir" && PATH="$case_dir/shim:$PATH" sh .github/scripts/pin-flow-tools.sh 0.2.0 "$rel" "budget") >"$out" 2>"$err"
  status=$?
  check "exit 143" is "$status" 143
  state >"$case_dir/after"
  check "lock, binaries and the staged lock edit untouched" same "$case_dir/before" "$case_dir/after"
  result "pin stopped by a signal while staging puts the index back as it was"
}

t_pin_refuses_a_git_without_path_format() {
  setup_pin
  state >"$case_dir/before"
  # git before 2.31 echoes --path-format=absolute and prints a relative path.
  real_git=$(command -v git)
  mkdir -p "$case_dir/shim"
  cat >"$case_dir/shim/git" <<EOF
#!/bin/sh
if [ "\$3" = rev-parse ]; then
  printf '%s\n.git/index\n' --path-format=absolute
  exit 0
fi
exec "$real_git" "\$@"
EOF
  chmod 755 "$case_dir/shim/git"
  (cd "$repo_dir" && PATH="$case_dir/shim:$PATH" sh .github/scripts/pin-flow-tools.sh 0.2.0 "$rel" "budget") >"$out" 2>"$err"
  status=$?
  check "exit 1" is "$status" 1
  check "asks for git 2.31" has "$err" "git 2.31 or newer"
  state >"$case_dir/after"
  check "nothing changed" same "$case_dir/before" "$case_dir/after"
  result "pin refuses a git too old for --path-format before changing anything"
}

t_pin_rejects_bad_arguments() {
  setup_pin
  state >"$case_dir/before"
  pin 0.2.0 "$rel"
  check "two arguments: exit 2" is "$status" 2
  pin 0.2 "$rel" "budget"
  check "a bad version: exit 1" is "$status" 1
  pin 0.2.0 "$case_dir/none" "budget"
  check "no release dir: exit 1" is "$status" 1
  state >"$case_dir/after"
  check "untouched" same "$case_dir/before" "$case_dir/after"
  result "pin rejects a bad argument count, version or release directory"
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
  t_bump_keeps_the_lock_mode \
  t_binaries_pass_when_they_match_the_lock t_binaries_altered_byte_fails_naming_both_hashes \
  t_binaries_missing_one_fails_naming_the_path t_binaries_unpinned_lock_with_none_passes \
  t_binaries_unpinned_lock_with_a_stray_fails t_binaries_extra_windows_exe_fails \
  t_binaries_last_duplicate_key_wins \
  t_pin_writes_the_lock_the_binaries_and_the_index t_pin_twice_is_a_no_op \
  t_pin_tampered_asset_leaves_everything t_pin_missing_asset_leaves_everything \
  t_pin_failing_check_restores_the_previous_pin t_pin_failing_backup_changes_nothing \
  t_pin_failing_git_add_restores_the_index t_pin_signal_while_staging_restores_the_index \
  t_pin_refuses_a_git_without_path_format \
  t_pin_rejects_bad_arguments; do
  "$t"
done

printf '# %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] && [ "$pass" -gt 0 ]
