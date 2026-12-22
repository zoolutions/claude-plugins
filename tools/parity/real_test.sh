#!/bin/sh
# Tests for tools/parity/real.sh's own diffing, in POSIX sh:
# `sh tools/parity/real_test.sh` (dash on Linux, bash 3.2 in POSIX mode on
# macOS). No real tool runs: every case points real.sh at stub "Ruby scripts"
# (sh scripts run by a stub `ruby`) and stub Go binaries that print what the
# case asks for, a stub `gh` answering from fixtures, a small git repository
# standing in for this one, and a root of fake clones. The stubs log every
# argv they get, so a case can assert that no removal or kill ever ran.

unset CDPATH PARITY_RUBY PARITY_PLUGINS PARITY_ROOTS PARITY_TOOLS PARITY_ALLOW_SKIP PARITY_TRIES \
  PARITY_FLOW_TOOLS PARITY_MACHINE_TOOLS PARITY_GIT_REPO PARITY_REPO PARITY_PRS PARITY_ISSUES \
  PARITY_LOAD_RUNS PARITY_SETTLE STUB_MODE STUB_GH_FAIL STUB_GH_NO_PRS STUB_LOG STUB_COUNT
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
real=$here/real.sh

if command -v go >/dev/null 2>&1; then
  modcache=$(go env GOMODCACHE)
  gopath=$(go env GOPATH)
fi
t=$(mktemp -d) || exit 1
t=$(cd -P -- "$t" && pwd -P)
trap '[ -n "${REAL_TEST_KEEP:-}" ] || rm -rf "$t"' EXIT
pass=0
fail=0

git_q() { git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c core.hooksPath=/dev/null "$@"; }

# The repository real.sh reads PRs from: a base commit and a "merged PR".
mkdir -p "$t/repo" && cd "$t/repo" || exit 1
git_q init -q
printf 'one\n' >a.txt
git_q add -A && git_q commit -q -m base
mkdir docs && printf 'two\n' >>a.txt && printf 'doc\n' >docs/b.md
git_q add -A && git_q commit -q -m 'the merged PR'
merged=$(git rev-parse HEAD)
cd "$t" || exit 1

mkdir -p "$t/fix" "$t/bin" "$t/go" "$t/home" "$t/cwd" "$t/roots/org/clone/.git" "$t/empty-root" \
  "$t/plugins/flow/skills/effort" "$t/plugins/flow/skills/follow-through" "$t/plugins/flow/skills/lfg" \
  "$t/plugins/flow/skills/worktrees" "$t/plugins/machine/skills/reap"
printf '[{"number":7,"mergeCommit":{"oid":"%s"},"files":[{"path":"a.txt"},{"path":"docs/b.md"}]}]\n' "$merged" \
  >"$t/fix/prs.json"
printf '[{"number":3},{"number":4}]\n' >"$t/fix/issues.json"

cat >"$t/bin/gh" <<EOF
#!/bin/sh
printf 'gh' >>"\$STUB_LOG"; printf ' [%s]' "\$@" >>"\$STUB_LOG"; echo >>"\$STUB_LOG"
[ -n "\${STUB_GH_FAIL:-}" ] && { echo 'gh: not logged in' >&2; exit 1; }
case "\$1 \$2" in
  "auth status") exit 0 ;;
  "repo view") echo '{"nameWithOwner":"o/r"}' ;;
  "pr list") if [ -n "\${STUB_GH_NO_PRS:-}" ]; then echo '[]'; else cat '$t/fix/prs.json'; fi ;;
  "issue list") cat '$t/fix/issues.json' ;;
  *) exit 1 ;;
esac
EOF
cat >"$t/bin/ruby" <<'EOF'
#!/bin/sh
[ "$1" = -v ] && { echo 'ruby 0.0.0 (stub)'; exit 0; }
[ "$1" = --disable-gems ] && shift
exec sh "$@"
EOF

# What every stub prints: $side (ruby|go) and $tool are set by the stub.
# STUB_MODE: same (default), byte (Go's text differs by one byte), code (Go
# exits 1), value (one JSON value differs), drift (the Ruby side's first run
# differs from its later ones, which match Go).
cat >"$t/behave.sh" <<'EOF'
printf '%s %s' "$side" "$tool" >>"$STUB_LOG"; printf ' [%s]' "$@" >>"$STUB_LOG"; printf ' cwd=%s\n' "$PWD" >>"$STUB_LOG"
mode=${STUB_MODE:-same}
json=
for a in "$@"; do [ "$a" = --json ] && json=1; done
[ "$tool" = load ] && json=
code=0
if [ "$mode" = fail ] && [ "$tool" = budget ]; then
  echo "$tool: gh failed" >&2
  exit 2
fi
[ "$mode" = code ] && [ "$side" = go ] && code=1
a=1
[ "$mode" = value ] && [ "$side" = go ] && a=2
word=hello
[ "$mode" = byte ] && [ "$side" = go ] && word=hellp
[ "$mode" = restless-snapshot ] && [ "$side" = go ] && [ "$tool" = snapshot ] && word=hellp
if [ "$side" = ruby ]; then
  case $mode in
    drift | settles | restless | restless-snapshot)
      n=$(cat "$STUB_COUNT" 2>/dev/null || echo 0)
      echo $((n + 1)) >"$STUB_COUNT"
      # drift: the first run moves; settles: the first 7 do (every try of
      # the first case, so it is retried at the end); restless: all do.
      [ "$mode" = drift ] && [ "$n" = 0 ] && word=moving
      [ "$mode" = settles ] && [ "$n" -lt 7 ] && word=moving$n
      [ "${mode%-snapshot}" = restless ] && [ "$tool" = budget ] && word=moving$n
      ;;
  esac
fi
if [ "$side" = ruby ]; then
  age=9 idle=10 at=2026-01-01T00:00:00Z cpu=10
else
  age=10 idle=99 at=2026-01-01T00:00:09Z cpu=93
fi
case $tool in
  load)
    mem=50
    [ "$mode" = format ] && [ "$side" = go ] && mem=50.0
    printf 'cpu %s%% · mem %s%% free · disk 39%% free · load %s.5/12 — ok\n' "$cpu" "$mem" "$cpu"
    ;;
  machine)
    case $1 in
      status) printf 'load %s/12 · 2 to review · /machine:reap\n' "$cpu" ;;
      *) if [ -n "$json" ]; then
           if [ "$side" = ruby ]; then printf '{"a":%s,"b":{"c":[1,2]},"age_seconds":%s}\n' "$a" "$age"
           else printf '{\n  "b": {"c": [1, 2]},\n  "age_seconds": %s,\n  "a": %s\n}\n' "$age" "$a"; fi
         else
           # A report row: its age (%4s) ticks between the runs, as a live process's does.
           printf '%-15s %7d %4s  %s  %s\n' idle-session 25734 "${age}s" - "machine $1 says $word"
         fi ;;
    esac ;;
  *) if [ -n "$json" ]; then
       if [ "$side" = ruby ]; then printf '{"a":%s,"b":{"c":[1,2]},"idle_seconds":%s,"measured_at":"%s"}\n' "$a" "$idle" "$at"
       else printf '{"measured_at":"%s","idle_seconds":%s,"b":{"c":[1,2]},"a":%s}\n' "$at" "$idle" "$a"; fi
     else
       echo "$tool says $word"
       # worktrees --all's table: the Active cell ticks a minute between the runs, and the column's width with it.
       if [ "$tool" = worktrees ] && [ "$1" = --all ]; then
         if [ "$side" = ruby ]; then
           printf 'Path  Branch  PR  Dirty  Age  Active  Size  Verdict\nwt    b       —   no     0d   9m      20M   fresh: made 9 min ago\n'
         else
           printf 'Path  Branch  PR  Dirty  Age  Active  Size  Verdict\nwt    b       —   no     0d   10m     20M   fresh: made 9 min ago\n'
         fi
       fi
       [ "$tool" = effort ] && printf '<!-- flow:effort {"v":1,"measured_at":"%s","pr":7} -->\n' "$at"
       [ "$tool" = rigor ] && cat
     fi ;;
esac
exit "$code"
EOF

stub() { # stub <path> <side> <tool>
  printf '#!/bin/sh\nside=%s tool=%s\n. "%s"\n' "$2" "$3" "$t/behave.sh" >"$1"
  chmod 755 "$1"
}
stub "$t/plugins/flow/skills/effort/effort.rb" ruby effort
stub "$t/plugins/flow/skills/follow-through/budget.rb" ruby budget
stub "$t/plugins/flow/skills/follow-through/load.rb" ruby load
stub "$t/plugins/flow/skills/lfg/rigor.rb" ruby rigor
stub "$t/plugins/flow/skills/lfg/snapshot.rb" ruby snapshot
stub "$t/plugins/flow/skills/worktrees/worktrees.rb" ruby worktrees
stub "$t/plugins/machine/skills/reap/machine.rb" ruby machine
stub "$t/go/machine-tools" go machine
cat >"$t/go/flow-tools" <<EOF
#!/bin/sh
side=go tool=\$1
shift
. "$t/behave.sh"
EOF
chmod 755 "$t/go/flow-tools" "$t/bin/gh" "$t/bin/ruby"

# real <env assignments...>: runs real.sh against the stubs, from $t/cwd with
# HOME and TMPDIR of the case's own; sets $out and $status.
real() {
  n=$((pass + fail))
  log=$t/log.$n
  out=$t/out.$n
  rm -rf "$t/tmp" && mkdir "$t/tmp"
  : >"$log"
  (
    cd "$t/cwd" || exit 1
    export HOME="$t/home" TMPDIR="$t/tmp" STUB_LOG="$log" STUB_COUNT="$t/count.$n" PATH="$t/bin:$PATH" \
      PARITY_RUBY="$t/bin/ruby" PARITY_PLUGINS="$t/plugins" PARITY_FLOW_TOOLS="$t/go/flow-tools" \
      PARITY_MACHINE_TOOLS="$t/go/machine-tools" PARITY_GIT_REPO="$t/repo" PARITY_ROOTS="$t/roots" \
      PARITY_LOAD_RUNS=2 PARITY_TRIES=3 PARITY_SETTLE=0
    for a in "$@"; do export "${a?}"; done
    exec sh "$real"
  ) >"$out" 2>&1
  status=$?
}

failed=
check() { # check <description> <condition...>
  desc=$1
  shift
  "$@" || failed="$failed
    expected: $desc"
}
has() { grep -F -e "$2" "$1" >/dev/null 2>&1; }
lacks() { ! has "$1" "$2"; }
is() { [ "$1" = "$2" ]; }
last_line() { [ "$(tail -n 1 "$out")" = "$1" ]; }
last_matches() { tail -n 1 "$out" | grep -E -e "$1" >/dev/null; }
result() {
  if [ -z "$failed" ]; then
    pass=$((pass + 1))
    printf 'ok - %s\n' "$1"
  else
    fail=$((fail + 1))
    printf 'not ok - %s%s\n    status: %s\n    output:\n%s\n' "$1" "$failed" "$status" "$(sed 's/^/      /' "$out")"
  fi
  failed=
}

# --- cases -----------------------------------------------------------------

t_identical_sides_pass() {
  real
  check "exit 0" is "$status" 0
  check "0 differences" last_matches '^parity: [0-9]+ cases, 0 differences$'
  check "no DIFF" lacks "$out" "DIFF"
  check "no skip" lacks "$out" "skip"
  check "names the Ruby" has "$out" "ruby 0.0.0 (stub)"
  check "one ok line per case" is "$(grep -c '^ok ' "$out")" "$(tail -n 1 "$out" | sed 's/^parity: \([0-9]*\) cases.*/\1/')"
  for tool in worktrees effort rigor snapshot load budget machine; do
    check "a $tool case" grep -q "^ok $tool " "$out"
  done
  result "the same text, exit code and JSON in another key order: 0 differences, exit 0"
}

t_normalisations_are_listed_and_applied() {
  real
  check "exit 0" is "$status" 0
  check "age_seconds listed" has "$out" "age_seconds"
  check "idle_seconds listed" has "$out" "idle_seconds"
  check "measured_at listed" has "$out" "measured_at"
  check "load figures listed" grep -q '^  load: ' "$out"
  check "machine status listed" grep -q '^  machine status: ' "$out"
  check "worktrees --all's Active listed" grep -q '^  worktrees --all (text): ' "$out"
  check "worktrees --all ok despite its Active cell" grep -q '^ok worktrees --all --root [^ ]*$' "$out"
  check "machine report --json ok despite its age_seconds" grep -q '^ok machine report --json' "$out"
  check "machine report's age column listed" grep -q '^  machine report (text): ' "$out"
  check "machine report ok despite its age column" grep -q '^ok machine report$' "$out"
  result "documented normalisations (age_seconds, load figures, ...) are dropped on both sides and listed"
}

t_one_byte_of_stdout_differs() {
  real STUB_MODE=byte
  check "exit 1" is "$status" 1
  check "DIFF budget" grep -q '^DIFF budget ' "$out"
  check "the unified diff" has "$out" "+budget says hellp"
  check "the Ruby line" has "$out" "-budget says hello"
  check "differences counted" last_matches '^parity: [0-9]+ cases, [1-9][0-9]* differences$'
  result "one byte of stdout: DIFF, exit 1"
}

t_only_the_exit_code_differs() {
  real STUB_MODE=code PARITY_TOOLS=budget
  check "exit 1" is "$status" 1
  check "DIFF on the exit code" grep -q '^DIFF budget .*(exit)' "$out"
  check "stdout is the same" lacks "$out" "(stdout)"
  check "every budget case differs" last_matches '^parity: 4 cases, 4 differences$'
  result "only the exit code differs: DIFF, exit 1"
}

t_one_json_value_differs() {
  real STUB_MODE=value PARITY_TOOLS=machine
  check "exit 1" is "$status" 1
  check "DIFF on the JSON case" grep -q '^DIFF machine report --json' "$out"
  check "names the value" has "$out" '+  "a": 2,'
  check "text cases still ok" grep -q '^ok machine report$' "$out"
  result "one JSON value differs: DIFF, exit 1"
}

t_a_number_formatted_otherwise_differs() {
  real STUB_MODE=format PARITY_TOOLS=load
  check "exit 1" is "$status" 1
  check "DIFF load" grep -q '^DIFF load' "$out"
  check "the masked figures" has "$out" "mem N.N% free"
  result "load's figures are masked digit runs, so 50 against 50.0 is still a DIFF"
}

t_both_sides_failing_silently_is_not_parity() {
  real STUB_MODE=fail PARITY_TOOLS="budget load"
  check "exit 1" is "$status" 1
  check "not ok" lacks "$out" "ok budget"
  check "says why" grep -q '^empty budget --issue 3 .*: both sides exited 2 with no output$' "$out"
  check "counted against the gate" last_matches '^parity: [0-9]+ cases, 0 differences, 4 empty$'
  result "both sides exiting non-zero with no stdout is reported empty and fails the run"
}

t_a_prebuilt_binary_is_named() {
  real PARITY_TOOLS=load
  check "names the binary it did not build" has "$out" "go: $t/go/flow-tools (PARITY_FLOW_TOOLS, not built here)"
  result "a prebuilt Go binary is named in the header"
}

# The build path: modules come from the caller's module cache, even one the
# caller exported, with no network (GOPROXY=off).
t_it_builds_from_an_exported_module_cache_offline() {
  name="the build reads the caller's module cache, exported or not, and leaves nothing but go's telemetry in HOME"
  # Offline needs this machine's module cache to hold every module, and a
  # local go as new as tools/go.mod asks.
  if ! command -v go >/dev/null 2>&1 ||
    ! (cd "$here/.." && GOPROXY=off GOTOOLCHAIN=local go list -deps ./cmd/flow-tools ./cmd/machine-tools >/dev/null 2>&1); then
    printf 'ok - %s # SKIP no go, or its module cache or toolchain cannot build tools/ offline\n' "$name"
    return
  fi
  mkdir -p "$t/build-home" "$t/build-config"
  # A tracked file whose stat changed makes a plain `git status` rewrite the
  # index; the run must leave it as it found it.
  touch -r "$here/../go.mod" "$t/go.mod.stamp"
  touch "$here/../go.mod"
  index=$(cd "$here/.." && git rev-parse --path-format=absolute --git-path index)
  index_before=$(cksum <"$index")
  real PARITY_TOOLS=load PARITY_LOAD_RUNS=1 PARITY_FLOW_TOOLS= GOPROXY=off GOTOOLCHAIN=local \
    GOMODCACHE="$modcache" GOPATH="$gopath" HOME="$t/build-home" XDG_CONFIG_HOME="$t/build-config"
  check "built" grep -q '^go: go.*, built from ' "$out"
  check "the checkout's index untouched" is "$(cksum <"$index")" "$index_before"
  touch -r "$t/go.mod.stamp" "$here/../go.mod"
  # The header says "uncommitted changes under tools/" exactly when tools/ has
  # some, as git sees it with the same HOME and config dir as the run.
  if [ -n "$(HOME="$t/build-home" XDG_CONFIG_HOME="$t/build-config" git -C "$here/.." --no-optional-locks status --porcelain -- .)" ]; then
    check "names the uncommitted changes under tools/" has "$out" "with uncommitted changes under tools/"
  else
    check "no uncommitted changes under tools/" lacks "$out" "with uncommitted changes"
  fi
  check "go.mod's mtime put back" is "$(find "$here/../go.mod" -newer "$t/go.mod.stamp")" ""
  check "go.mod's mtime put back, both ways" is "$(find "$t/go.mod.stamp" -newer "$here/../go.mod")" ""
  # The three `go env` reads of the caller's settings may count in go's telemetry.
  check "nothing in HOME but go's telemetry" is \
    "$(find "$t/build-home" "$t/build-config" -type f ! -path '*/go/telemetry/*' | head -n 1)" ""
  result "$name"
}

t_a_moving_input_is_retried() {
  real STUB_MODE=drift PARITY_TOOLS=budget
  check "exit 0" is "$status" 0
  check "says the input moved" has "$out" "the input moved"
  check "0 differences" last_matches '^parity: 4 cases, 0 differences$'
  result "Ruby's own output moving between runs is retried, not a difference"
}

t_an_input_moving_on_every_try_is_retried_at_the_end() {
  real STUB_MODE=settles PARITY_TOOLS=budget
  check "exit 0" is "$status" 0
  check "says it moved and will be retried" grep -q '^moving budget --issue 3 .*retried at the end' "$out"
  check "retried after the rest" grep -q '^retrying 1 case whose input moved on every try' "$out"
  check "then ok, last" is "$(tail -n 2 "$out" | head -n 1 | cut -d' ' -f1-5)" "ok budget --issue 3 --notes"
  check "every case counted once" last_matches '^parity: 4 cases, 0 differences$'
  result "a case whose Ruby answer moves on every try is retried at the end, and passes once it holds still"
}

t_an_input_that_never_holds_still_fails() {
  real STUB_MODE=restless PARITY_TOOLS=budget
  check "exit 1" is "$status" 1
  check "unsettled, not DIFF" grep -q '^unsettled budget --issue 3 ' "$out"
  check "no DIFF" lacks "$out" "DIFF"
  check "the diff under it" has "$out" "+budget says hello"
  check "counted" last_matches '^parity: 4 cases, 0 differences, 4 unsettled$'
  result "a case whose Ruby answer never holds still is unsettled and fails the run"
}

t_a_difference_after_a_moving_case_is_a_difference() {
  real STUB_MODE=restless-snapshot PARITY_TOOLS="budget snapshot"
  check "exit 1" is "$status" 1
  check "the snapshot step is a DIFF" grep -q '^DIFF snapshot check --tier critical' "$out"
  check "not unsettled" lacks "$out" "unsettled snapshot"
  result "a real difference right after a queued moving case is still a DIFF"
}

t_missing_input_is_a_skip_that_fails() {
  real PARITY_ROOTS="$t/empty-root" PARITY_TOOLS="worktrees load"
  check "exit 1" is "$status" 1
  check "skip worktrees" grep -q '^skip worktrees: ' "$out"
  check "counted" last_matches '^parity: [0-9]+ cases, 0 differences, 1 skipped$'
  result "no clones: skip worktrees, and the run fails"
}

t_budget_needs_issues_not_merged_prs() {
  real STUB_GH_NO_PRS=1 PARITY_TOOLS="effort budget"
  check "exit 1" is "$status" 1
  check "effort skipped for want of PRs" grep -q '^skip effort: no merged PRs in o/r' "$out"
  check "budget still ran" grep -q '^ok budget --issue 3 ' "$out"
  result "a repository with issues but no merged PRs skips what needs PRs and still runs budget"
}

t_no_gh_login_skips_what_needs_it() {
  real STUB_GH_FAIL=1 PARITY_TOOLS="effort budget load"
  check "exit 1" is "$status" 1
  check "skip effort" grep -q '^skip effort: ' "$out"
  check "skip budget" grep -q '^skip budget: ' "$out"
  check "load still ran" grep -q '^ok load' "$out"
  result "no gh login: each tool that needs it is skipped, and the run fails"
}

t_an_allowed_skip_passes() {
  real PARITY_ROOTS="$t/empty-root" PARITY_TOOLS="worktrees load" PARITY_ALLOW_SKIP=worktrees
  check "exit 0" is "$status" 0
  check "still says skip" grep -q '^skip worktrees: .*PARITY_ALLOW_SKIP' "$out"
  check "counted" last_matches '^parity: [0-9]+ cases, 0 differences, 1 skipped$'
  result "a skip PARITY_ALLOW_SKIP names does not fail the run"
}

t_an_unknown_tool_is_a_usage_error() {
  real PARITY_TOOLS="budget nope"
  check "exit 2" is "$status" 2
  check "names it" has "$out" "nope"
  result "PARITY_TOOLS naming an unknown tool exits 2"
}

t_a_count_that_is_not_a_number_is_a_usage_error() {
  for var in PARITY_TRIES PARITY_SETTLE PARITY_PRS PARITY_ISSUES PARITY_LOAD_RUNS; do
    real PARITY_TOOLS=budget "$var=x"
    check "$var=x exits 2" is "$status" 2
    check "$var=x is named" has "$out" "$var"
  done
  for var in PARITY_TRIES PARITY_PRS PARITY_ISSUES PARITY_LOAD_RUNS; do
    real PARITY_TOOLS=load "$var=0"
    check "$var=0 exits 2" is "$status" 2
  done
  real PARITY_TOOLS=load PARITY_LOAD_RUNS=99999999999999999999
  check "a count too big for test(1) exits 2" is "$status" 2
  for count in PARITY_PRS=1000000 PARITY_SETTLE=1000000 PARITY_TRIES=000000; do
    real PARITY_TOOLS=load "$count"
    check "$count exits 2" is "$status" 2
  done
  real PARITY_TOOLS=load PARITY_SETTLE=0
  check "PARITY_SETTLE=0 is fine" is "$status" 0
  real PARITY_TOOLS=load PARITY_PRS=999999 PARITY_ISSUES=999999 PARITY_TRIES=999999 PARITY_SETTLE=999999
  check "999999 is fine" is "$status" 0
  result "a count that is not a whole number from 1 to 999999 (PARITY_SETTLE: from 0) exits 2"
}

t_read_only() {
  real
  check "exit 0" is "$status" 0
  check "no --remove" lacks "$log" "[--remove]"
  check "no prune" lacks "$log" "[prune]"
  check "no --kill" lacks "$log" "[--kill]"
  check "no reap" lacks "$log" "[reap]"
  check "no govern" lacks "$log" "[govern]"
  check "no effort --write" lacks "$log" "[--write]"
  check "snapshot record ran (in a scratch clone)" has "$log" "snapshot [record]"
  check "gh read-only" is "$(grep '^gh' "$log" | grep -v -e '^gh \[auth\] \[status\]' -e '^gh \[repo\] \[view\]' \
    -e '^gh \[pr\] \[list\]' -e '^gh \[issue\] \[list\]' -c)" 0
  check "HOME untouched" is "$(find "$t/home" | wc -l | tr -d ' ')" 1
  check "cwd untouched" is "$(find "$t/cwd" | wc -l | tr -d ' ')" 1
  check "temp dir removed" is "$(find "$t/tmp" | wc -l | tr -d ' ')" 1
  check "the repository untouched" is "$(git -C "$t/repo" status --porcelain)" ""
  check "no new ref in the repository" is "$(git -C "$t/repo" for-each-ref | wc -l | tr -d ' ')" 1
  check "the clones untouched" is "$(find "$t/roots" | wc -l | tr -d ' ')" 4
  result "writes only under its temp dir, and runs no removal, prune or kill"
}

# A worktrees run lists the processes working in each worktree: run from a
# clone, it would list its own lsof, whose pid differs every run.
t_worktrees_runs_outside_every_clone() {
  real PARITY_TOOLS=worktrees
  check "exit 0" is "$status" 0
  check "ran" grep -q '^ruby worktrees ' "$log"
  check "every worktrees run is in the temp dir" is "$(grep ' worktrees ' "$log" | grep -c -v " cwd=$t/tmp/")" 0
  result "worktrees runs from the temp dir, so it never lists its own processes"
}

for c in t_identical_sides_pass t_normalisations_are_listed_and_applied t_one_byte_of_stdout_differs \
  t_only_the_exit_code_differs t_one_json_value_differs t_a_number_formatted_otherwise_differs \
  t_both_sides_failing_silently_is_not_parity t_a_prebuilt_binary_is_named t_it_builds_from_an_exported_module_cache_offline t_a_moving_input_is_retried \
  t_an_input_moving_on_every_try_is_retried_at_the_end t_an_input_that_never_holds_still_fails \
  t_a_difference_after_a_moving_case_is_a_difference \
  t_missing_input_is_a_skip_that_fails t_budget_needs_issues_not_merged_prs t_no_gh_login_skips_what_needs_it t_an_allowed_skip_passes \
  t_an_unknown_tool_is_a_usage_error t_a_count_that_is_not_a_number_is_a_usage_error t_read_only t_worktrees_runs_outside_every_clone; do
  "$c"
done

printf '# %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ] && [ "$pass" -gt 0 ]
