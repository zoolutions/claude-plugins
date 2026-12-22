#!/bin/sh
# Real-data parity: `sh tools/parity/real.sh`. Runs every Ruby script and the
# Go binary built from this checkout side by side on this machine's real
# inputs, with the same arguments, working directory and environment, and
# diffs stdout, the exit code and, where a tool prints JSON, the parsed JSON
# (`jq -S`, so key order is not compared). stderr is not compared: each port
# documents its own wording there.
#
#   worktrees  --repo <clone> (text and --json) for every clone at
#              <root>/*/.git and <root>/*/*/.git, then --all --root <root>
#   effort     <pr> and <pr> --json, for the last merged PRs of this repository
#   rigor      each of those PRs' files through --files -, with the
#              repository's rigor configuration and with one whose signal
#              patterns use lookaround; and --base/--since on each PR's diff
#   snapshot   check, record, check, an edit, check, a commit, check, on each
#              PR's diff in a scratch clone under the temp directory
#   load       load, load --json and load with every gate tripped, ten times
#              each: the figures move, so their shape is compared
#   budget     the open and closed issues of this repository, each with a
#              notes file stamped 2.1 h ago
#   machine    report, report --older-than 0, report --json --older-than 0 and
#              status (its exit code and whether it printed)
#
# Each case prints `ok <tool> <args>` or `DIFF <tool> <args> (<what>):` with
# the unified diff under it. A case where both sides exit non-zero with
# nothing on stdout proves nothing (stderr is not compared): it prints
# `empty <tool> <args>: ...` and fails the run. A case whose sides differ runs the Ruby side
# again: when Ruby's own answer moved (a process started, a worktree's files
# changed), the pair runs again, up to PARITY_TRIES times; when Ruby's answer
# is steady and Go's is not it, that is a difference. A case whose Ruby answer
# moved on every try (an agent at work in a worktree) prints `moving` and runs
# again once the rest is done, PARITY_SETTLE seconds later; moving still, it
# is `unsettled <tool> <args>` with the diff under it, and fails the run. A tool whose input is
# missing (no gh login, no clones) prints `skip <tool>: <why>` and fails the
# run, unless PARITY_ALLOW_SKIP names it. The last line is
# `parity: <n> cases, <m> differences[, <k> skipped][, <e> empty][, <u>
# unsettled]`; exit 0 only for no differences, no empty or unsettled case and
# no skip that was not allowed, 2 for a usage error.
#
# Read-only: it reads real repositories and runs read-only gh calls. It writes
# only under one mktemp -d, which it removes. Every cache go writes while it
# builds (build, modules, telemetry) is there too: modules come from this
# machine's module cache (read as a GOPROXY) or, when that lacks one, the
# network. The one exception is go's own telemetry counters, which the three
# `go env` calls that read the caller's settings may bump in the user's
# config directory. snapshot
# runs only in its scratch clones. It never
# runs worktrees --remove, snapshot prune, effort --write or a machine reap or
# govern.
#
# Environment:
#   PARITY_ROOTS        the roots of the clones, `:`-separated (default $HOME/Code)
#   PARITY_TOOLS        the tools to run (default: all seven)
#   PARITY_ALLOW_SKIP   tools whose skip does not fail the run
#   PARITY_TRIES        how often a moving case runs (default 3)
#   PARITY_SETTLE       seconds before the cases that moved on every try run again (default 60)
#   PARITY_PRS, PARITY_ISSUES, PARITY_LOAD_RUNS   20, 30 and 10
#   PARITY_RUBY         the Ruby interpreter (default ruby)
#   PARITY_REPO         OWNER/NAME for gh (default: gh repo view in PARITY_GIT_REPO)
# For tests: PARITY_PLUGINS (the plugins/ directory holding the Ruby scripts),
# PARITY_FLOW_TOOLS and PARITY_MACHINE_TOOLS (Go binaries; default: built from
# tools/), PARITY_GIT_REPO (the repository whose PRs are read; default this one).

set -eu
unset CDPATH
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P)
repo=$(cd -P -- "$here/../.." && pwd -P)
# shellcheck source=diff.sh source-path=SCRIPTDIR
. "$here/diff.sh"

all="worktrees effort rigor snapshot load budget machine"
selected=${PARITY_TOOLS:-$all}
for tool in $selected; do
  case " $all " in
    *" $tool "*) ;;
    *)
      echo "real.sh: unknown tool \"$tool\" in PARITY_TOOLS (want some of: $all)" >&2
      exit 2
      ;;
  esac
done
ruby=${PARITY_RUBY:-ruby}
plugins=${PARITY_PLUGINS:-$repo/plugins}
git_repo=${PARITY_GIT_REPO:-$repo}
roots=${PARITY_ROOTS:-$HOME/Code}
allow=${PARITY_ALLOW_SKIP:-}
tries=${PARITY_TRIES:-3}
settle=${PARITY_SETTLE:-60}
prs=${PARITY_PRS:-20}
issues=${PARITY_ISSUES:-30}
loads=${PARITY_LOAD_RUNS:-10}
for count in "PARITY_TRIES=$tries" "PARITY_SETTLE=$settle" "PARITY_PRS=$prs" "PARITY_ISSUES=$issues" \
  "PARITY_LOAD_RUNS=$loads"; do
  # A whole number of at most six digits; only PARITY_SETTLE may be 0.
  case ${count#*=} in
    '' | *[!0-9]* | ???????*) count_ok= ;;
    *) count_ok=1 ;;
  esac
  if [ -n "$count_ok" ] && [ "${count%%=*}" != PARITY_SETTLE ] && [ "${count#*=}" -lt 1 ]; then
    count_ok=
  fi
  if [ -z "$count_ok" ]; then
    echo "real.sh: ${count%%=*} wants a whole number from 1 to 999999 (PARITY_SETTLE from 0), not \"${count#*=}\"" >&2
    exit 2
  fi
done

LANG=en_US.UTF-8
LC_ALL=en_US.UTF-8
# No git it runs (the header's, go's VCS stamp, each tool's) takes a lock or
# refreshes an index in a checkout: only reads.
GIT_OPTIONAL_LOCKS=0
# The launcher exports its own path to whatever it runs; worktrees prints it.
FLOW_TOOLS_LAUNCHER=$plugins/flow/bin/flow-tools
export LANG LC_ALL FLOW_TOOLS_LAUNCHER GIT_OPTIONAL_LOCKS

work=$(mktemp -d "${TMPDIR:-/tmp}/parity-real.XXXXXX")
work=$(cd -P -- "$work" && pwd -P)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
mkdir -p "$work/xdg/cache" "$work/xdg/state" "$work/bin"
# machine report and status read these and never write; nothing is left behind if they did.
XDG_CACHE_HOME=$work/xdg/cache
XDG_STATE_HOME=$work/xdg/state
export XDG_CACHE_HOME XDG_STATE_HOME

uses() { case " $selected " in *" $1 "*) return 0 ;; *) return 1 ;; esac }
selected_flow=
for tool in $selected; do [ "$tool" = machine ] || selected_flow=1; done

flow=${PARITY_FLOW_TOOLS:-}
machine=${PARITY_MACHINE_TOOLS:-}
echo "ruby: $("$ruby" -v)"
if { [ -z "$flow" ] && [ -n "$selected_flow" ]; } || { [ -z "$machine" ] && uses machine; }; then
  # Every cache go writes (build, modules, its telemetry under the config
  # dir) goes to the temp dir. Modules come from the caller's own module
  # cache, read as a proxy, before the caller's proxy; the caller's settings
  # are read first.
  # Which source it built, read with the caller's git config (global
  # excludes, safe.directory) before the build's environment replaces HOME.
  built=$(git -C "$repo" rev-parse --short HEAD)
  [ -z "$(git -C "$repo" status --porcelain -- tools)" ] || built="$built with uncommitted changes under tools/"
  (cd "$repo/tools" &&
    modcache=$(go env GOMODCACHE) && proxy=$(go env GOPROXY) && goenv=$(go env GOENV) &&
    GOPROXY="file://$modcache/cache/download,$proxy" GOENV=$goenv HOME=$work/gohome \
      XDG_CONFIG_HOME=$work/gohome/.config GOPATH=$work/gopath GOCACHE=$work/gocache \
      GOMODCACHE=$work/gomod GOFLAGS=-modcacherw &&
    export GOPROXY GOENV HOME XDG_CONFIG_HOME GOPATH GOCACHE GOMODCACHE GOFLAGS &&
    go build -o "$work/bin/flow-tools" ./cmd/flow-tools &&
    go build -o "$work/bin/machine-tools" ./cmd/machine-tools &&
    echo "go: $(go version | sed 's/^go version //'), built from $built")
fi
[ -z "${PARITY_FLOW_TOOLS:-}" ] || echo "go: $flow (PARITY_FLOW_TOOLS, not built here)"
[ -z "${PARITY_MACHINE_TOOLS:-}" ] || echo "go: $machine (PARITY_MACHINE_TOOLS, not built here)"
flow=${flow:-$work/bin/flow-tools}
machine=${machine:-$work/bin/machine-tools}
echo "normalised on both sides before the diff (each moves between two runs by nature):"
echo "  machine report --json: age_seconds (a process ages between the runs)"
echo "  machine report (text): each row's age column (the same clock, printed as 45s, 3m, 2h or 1d)"
echo "  worktrees --json: idle_seconds (seconds since a worktree's last activity)"
echo "  effort: measured_at (the clock when it ran), in its text and its --json"
echo "  load: every run of digits (CPU, memory, disk and load are sampled live); their format, its words and exit code are compared"
echo "  machine status: its exit code and whether it printed (its counts are live)"
echo "  worktrees --all (text): each row's Active cell and the column spacing it sets (a minute ticks during the"
echo "    minute-long run; the --repo text cases compare it exactly, and --json masks idle_seconds)"
echo "  JSON: parsed and key-sorted with jq -S"

cases=0
diffs=0
empties=0
unsettled=0
deferring=1
queued=0
skips=0
skipped=0

skip() { # skip <tool> <why>
  skipped=$((skipped + 1))
  case " $allow " in
    *" $1 "*) echo "skip $1: $2 (allowed by PARITY_ALLOW_SKIP)" ;;
    *)
      skips=$((skips + 1))
      echo "skip $1: $2"
      ;;
  esac
}

script_of() {
  case $1 in
    effort) echo flow/skills/effort/effort.rb ;;
    budget) echo flow/skills/follow-through/budget.rb ;;
    load) echo flow/skills/follow-through/load.rb ;;
    rigor) echo flow/skills/lfg/rigor.rb ;;
    snapshot) echo flow/skills/lfg/snapshot.rb ;;
    worktrees) echo flow/skills/worktrees/worktrees.rb ;;
  esac
}

# side <ruby|go> <dir> <tool> <args...>: one side of a case, in the current
# directory, stdin from $stdin; writes <dir>/out and <dir>/code.
stdin=/dev/null
side() {
  s_side=$1
  s_dir=$2
  s_tool=$3
  shift 3
  mkdir -p "$s_dir"
  if [ "$s_side" = ruby ]; then
    if [ "$s_tool" = machine ]; then
      set -- "$ruby" --disable-gems "$plugins/machine/skills/reap/machine.rb" "$@"
    else
      set -- "$ruby" "$plugins/$(script_of "$s_tool")" "$@"
    fi
  elif [ "$s_tool" = machine ]; then
    set -- "$machine" "$@"
  else
    set -- "$flow" "$s_tool" "$@"
  fi
  s_code=0
  "$@" <"$stdin" >"$s_dir/out" 2>"$s_dir/err" || s_code=$?
  echo "$s_code" >"$s_dir/code"
}

masks='walk(if type == "object" then with_entries(if .key == "age_seconds" or .key == "idle_seconds" or .key == "measured_at" then .value = "<masked>" else . end) else . end)'

# norm <kind> <dir>: <dir>/stdout and <dir>/exit, what the diff compares.
norm() {
  cp "$2/code" "$2/exit"
  case $1 in
    text) sed 's/"measured_at":"[^"]*"/"measured_at":"<masked>"/g' "$2/out" >"$2/stdout" ;;
    json)
      jq -S "$masks" <"$2/out" >"$2/stdout" 2>/dev/null ||
        { echo "(not JSON)" && cat "$2/out"; } >"$2/stdout"
      ;;
    shape) sed -E 's/[0-9]+/N/g' "$2/out" >"$2/stdout" ;;
    report) sed -E 's/^([^ ]+ +[0-9]+) +[0-9]+[smhd]  /\1 <age>  /' "$2/out" >"$2/stdout" ;;
    table) sed -E 's/ (yes|no|\?) +([0-9]+d|\?) +[0-9]+[mhd] / \1 \2 <active> /; s/  +/ /g' "$2/out" >"$2/stdout" ;;
    presence) if [ -s "$2/out" ]; then echo "printed" >"$2/stdout"; else echo "printed nothing" >"$2/stdout"; fi ;;
  esac
}

same() { cmp -s "$1/stdout" "$2/stdout" && cmp -s "$1/exit" "$2/exit"; }

# verdict <label> <case dir>: ok, or DIFF with the diff under it.
verdict() {
  cases=$((cases + 1))
  v_label=$(printf '%s\n' "$1" | sed "s#$work#<tmp>#g")
  shift
  set -- "$v_label" "$@"
  if [ ! -s "$2/ruby/out" ] && [ ! -s "$2/go/out" ] && [ "$(cat "$2/ruby/code")" != 0 ] &&
    cmp -s "$2/ruby/code" "$2/go/code"; then
    empties=$((empties + 1))
    echo "empty $1: both sides exited $(cat "$2/go/code") with no output"
  elif same "$2/ruby" "$2/go" || { [ -d "$2/again" ] && same "$2/again" "$2/go"; }; then
    v_note=
    [ -n "$moved" ] && v_note=" (the input moved between runs; matched on try $try)"
    [ -s "$2/go/out" ] || v_note="$v_note (no output on either side)"
    echo "ok $1$v_note"
  elif [ -n "$restless" ]; then
    unsettled=$((unsettled + 1))
    echo "unsettled $1: Ruby's own answer moved on every try, twice over; the last try's diff:"
    parity_word=unsettled
    parity_diff "$1" "$2/ruby" "$2/go" stdout exit || true
    parity_word=DIFF
  else
    diffs=$((diffs + 1))
    parity_diff "$1" "$2/ruby" "$2/go" stdout exit || true
  fi
}

# Shell-quotes each argument, for a queued case's line.
quote() {
  for q_arg in "$@"; do
    printf "'%s' " "$(printf '%s' "$q_arg" | sed "s/'/'\\\\''/g")"
  done
}

# pair <kind> <tool> <args...>: one case on live input, in the current directory.
pair() {
  p_kind=$1
  shift
  p_dir=$work/case
  try=0
  moved=
  restless=
  while :; do
    try=$((try + 1))
    rm -rf "$p_dir"
    side ruby "$p_dir/ruby" "$@"
    side go "$p_dir/go" "$@"
    norm "$p_kind" "$p_dir/ruby"
    norm "$p_kind" "$p_dir/go"
    same "$p_dir/ruby" "$p_dir/go" && break
    side ruby "$p_dir/again" "$@"
    norm "$p_kind" "$p_dir/again"
    if same "$p_dir/again" "$p_dir/go"; then
      moved=1
      break
    fi
    same "$p_dir/ruby" "$p_dir/again" && break
    moved=1
    if [ "$try" -ge "$tries" ]; then
      restless=1
      break
    fi
  done
  if [ -n "$restless" ] && [ -n "$deferring" ]; then
    queued=$((queued + 1))
    q_stdin=/dev/null
    if [ "$stdin" != /dev/null ]; then
      q_stdin=$work/queued.$queued.stdin
      cp "$stdin" "$q_stdin"
    fi
    quote "$p_kind" "$PWD" "$q_stdin" "$@" >>"$work/queue"
    echo >>"$work/queue"
    echo "moving $(printf '%s\n' "$*" | sed "s#$work#<tmp>#g"): Ruby's own answer moved on each of $tries tries; retried at the end"
    return 0
  fi
  verdict "$*" "$p_dir"
}

gh_ok=
gh_why=
prs_why=
gh_repo=
if uses effort || uses budget || uses rigor || uses snapshot; then
  if ! command -v gh >/dev/null 2>&1; then
    gh_why="no gh on PATH"
  elif ! gh auth status >/dev/null 2>&1; then
    gh_why="gh is not logged in"
  elif ! gh_repo=${PARITY_REPO:-$(cd "$git_repo" && gh repo view --json nameWithOwner | jq -r .nameWithOwner)} ||
    [ -z "$gh_repo" ]; then
    gh_why="gh repo view failed in $git_repo"
  else
    gh_ok=1
  fi
fi
# budget needs issues only; effort, rigor and snapshot need merged PRs.
if [ -n "$gh_ok" ] && { uses effort || uses rigor || uses snapshot; }; then
  if ! gh pr list --repo "$gh_repo" --state merged --limit "$prs" --json number,mergeCommit,files >"$work/prs.json" ||
    ! jq -e 'length > 0' "$work/prs.json" >/dev/null; then
    prs_why="no merged PRs in $gh_repo"
  fi
fi
cd "$git_repo"

# --- machine ---------------------------------------------------------------
if uses machine; then
  pair report machine report
  pair report machine report --older-than 0
  pair json machine report --json --older-than 0
  pair presence machine status
fi

# --- load ------------------------------------------------------------------
if uses load; then
  for args in "" "--json" "--max-cpu 1 --min-mem 99 --min-disk 99 --min-disk-gb 100000"; do
    i=0
    while [ "$i" -lt "$loads" ]; do
      i=$((i + 1))
      # shellcheck disable=SC2086 # the flags split on purpose
      pair shape load $args
    done
  done
fi

# --- budget ----------------------------------------------------------------
if uses budget; then
  if [ -z "$gh_ok" ]; then
    skip budget "$gh_why"
  elif ! gh issue list --repo "$gh_repo" --state all --limit "$issues" --json number >"$work/issues.json"; then
    skip budget "gh issue list failed"
  elif [ "$(jq length "$work/issues.json")" = 0 ]; then
    skip budget "$gh_repo has no issues"
  else
    # 2.1 h ago: the middle of a tenth of an hour, three minutes from either edge.
    ago=$(($(date +%s) - 7560))
    stamp=$(date -u -d "@$ago" +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || date -u -r "$ago" +%Y-%m-%dT%H:%M:%SZ)
    mkdir -p "$work/notes"
    for n in $(jq -r '.[].number' "$work/issues.json"); do
      printf 'Started: %s (#%s)\n\n## Log\n\n## Problems\n' "$stamp" "$n" >"$work/notes/$n.md"
      pair text budget --issue "$n" --notes "$work/notes/$n.md"
      pair text budget --issue "$n" --repo "$gh_repo" --notes "$work/notes/$n.md" --validator 2 --review 1
    done
  fi
fi

# --- effort ----------------------------------------------------------------
if uses effort; then
  if [ -z "$gh_ok" ] || [ -n "$prs_why" ]; then
    skip effort "${gh_why:-$prs_why}"
  else
    for n in $(jq -r '.[].number' "$work/prs.json"); do
      pair text effort "$n"
      pair json effort "$n" --json
    done
  fi
fi

# --- rigor -----------------------------------------------------------------
# A rigor file whose globs hit this repository's paths and whose signals use
# lookahead and lookbehind, which only regexp2 (not RE2) can run.
cat >"$work/rigor.yml" <<'EOF'
version: 1
default: standard
critical:
  paths: ["tools/internal/**", ".github/**", "plugins/*/bin/**", "**/*.lock"]
  signals:
    - "(?<![\\w.])exec\\b"
    - { pattern: "(?=.*\\bsha256)(?!.*#)", paths: ["**/*.sh", "**/*.yml"] }
    - { pattern: "(?<=func )[A-Z]\\w*(?=\\()", paths: ["tools/**/*.go"] }
  labels: ["risk:high"]
light:
  paths: ["**/*.md", "docs/**", "**/testdata/**"]
EOF
if uses rigor; then
  if [ -z "$gh_ok" ] || [ -n "$prs_why" ]; then
    skip rigor "${gh_why:-$prs_why}"
  else
    for n in $(jq -r '.[].number' "$work/prs.json"); do
      jq -r --argjson n "$n" '.[] | select(.number == $n) | .files[].path' "$work/prs.json" >"$work/files"
      stdin=$work/files
      pair json rigor --files - --json
      pair json rigor --files - --json --labels enhancement --config "$work/rigor.yml"
      pair text rigor --files - --summary --config "$work/rigor.yml"
      stdin=/dev/null
    done
  fi
fi

# --- snapshot (and rigor on each PR's real diff) ----------------------------
git_q() {
  git -c user.name=parity -c user.email=parity@example.invalid -c commit.gpgsign=false \
    -c core.hooksPath=/dev/null "$@"
}

# snap_state <pr> <merge commit> <base>: the PR's change, uncommitted, on a
# branch at its base, in a fresh clone at $work/snap. Both sides get the
# same path and the same fixed dates, so their snapshots have the same sha.
snap_state() {
  rm -rf "$work/snap"
  git_q clone -q --shared --no-checkout "$git_repo" "$work/snap" &&
    git_q -C "$work/snap" checkout -q -B "parity-$1" "$2" &&
    git_q -C "$work/snap" reset -q "$3"
}

# snap_steps <side> <pr> <base>: the scenario; step i writes $work/steps/i/<side>.
snap_steps() {
  (
    cd "$work/snap" || exit 1
    st_side=$1
    st_base=$3
    st_i=0
    step() {
      st_i=$((st_i + 1))
      side "$st_side" "$work/steps/$st_i/$st_side" "$@"
    }
    step snapshot check --tier critical --base "$st_base"
    step snapshot record --tier standard
    step snapshot check --tier standard --base "$st_base"
    step snapshot check --tier critical --base "$st_base"
    printf 'parity edit\n' >>README.md || exit 1
    printf 'a new file\n' >PARITY-NEW.txt || exit 1
    step snapshot check --tier standard --base "$st_base"
    step rigor --base "$st_base" --json --config "$work/rigor.yml"
    git_q add -A && git_q commit -q -m "parity: the PR's change, committed" || exit 1
    step snapshot check --tier standard --base "$st_base"
    step rigor --base "$st_base" --json --config "$work/rigor.yml"
    step rigor --since "$st_base" --json --config "$work/rigor.yml"
    step rigor --base "$st_base" --summary
  )
}

if uses snapshot; then
  if [ -z "$gh_ok" ] || [ -n "$prs_why" ]; then
    skip snapshot "${gh_why:-$prs_why}"
  else
    GIT_AUTHOR_DATE="2026-01-01T00:00:00Z"
    GIT_COMMITTER_DATE="2026-01-01T00:00:00Z"
    export GIT_AUTHOR_DATE GIT_COMMITTER_DATE
    for line in $(jq -r '.[] | "\(.number):\(.mergeCommit.oid // "")"' "$work/prs.json"); do
      n=${line%%:*}
      merge=${line#*:}
      if [ -z "$merge" ] || ! base=$(git -C "$git_repo" rev-parse --verify -q "$merge^1^{commit}"); then
        skip snapshot "#$n: its merge commit ${merge:-(none)} or its parent is not in $git_repo (git fetch origin first)"
        continue
      fi
      rm -rf "$work/steps"
      built=1
      for s in ruby go; do
        if ! snap_state "$n" "$merge" "$base" || ! snap_steps "$s" "$n" "$base"; then
          built=
          break
        fi
      done
      if [ -z "$built" ]; then
        skip snapshot "#$n: the scratch clone at $work/snap could not be built (git clone, checkout, reset or commit failed)"
        continue
      fi
      moved=
      restless=
      try=1
      labels="snapshot check --tier critical|snapshot record --tier standard|snapshot check --tier standard|snapshot check --tier critical|snapshot check --tier standard, after an edit|rigor --base --json|snapshot check --tier standard, after a commit|rigor --base --json, after a commit|rigor --since --json|rigor --base --summary"
      i=0
      while [ -d "$work/steps/$((i + 1))" ]; do
        i=$((i + 1))
        label=$(printf '%s\n' "$labels" | cut -d'|' -f"$i")
        case $label in *--json*) kind=json ;; *) kind=text ;; esac
        norm "$kind" "$work/steps/$i/ruby"
        norm "$kind" "$work/steps/$i/go"
        verdict "$label (#$n, base ${base%"${base#???????}"})" "$work/steps/$i"
      done
    done
    unset GIT_AUTHOR_DATE GIT_COMMITTER_DATE
    rm -rf "$work/snap" "$work/steps"
  fi
fi

# --- worktrees -------------------------------------------------------------
# From the temp dir: run from a worktree, it would list its own lsof among the
# processes working there, and that pid differs every run.
if uses worktrees; then
  cd "$work"
  found=
  old_ifs=$IFS
  IFS=:
  for root in $roots; do
    IFS=$old_ifs
    for git_dir in "$root"/*/.git "$root"/*/*/.git; do
      [ -e "$git_dir" ] || continue
      found=1
      clone=${git_dir%/.git}
      pair text worktrees --repo "$clone"
      pair json worktrees --repo "$clone" --json
    done
  done
  IFS=$old_ifs
  if [ -z "$found" ]; then
    skip worktrees "no clone at <root>/*/.git or <root>/*/*/.git under $roots"
  else
    IFS=:
    for root in $roots; do
      IFS=$old_ifs
      pair table worktrees --all --root "$root"
      pair json worktrees --all --root "$root" --json
    done
    IFS=$old_ifs
  fi
fi

if [ "$queued" -gt 0 ]; then
  deferring=
  [ "$queued" -eq 1 ] && q_what="1 case" || q_what="$queued cases"
  echo "retrying $q_what whose input moved on every try, after ${settle}s"
  sleep "$settle"
  while IFS= read -r q_line; do
    eval "set -- $q_line"
    q_kind=$1
    cd "$2"
    stdin=$3
    shift 3
    pair "$q_kind" "$@"
  done <"$work/queue"
  stdin=/dev/null
fi

line="parity: $cases cases, $diffs differences"
[ "$skipped" -eq 0 ] || line="$line, $skipped skipped"
[ "$empties" -eq 0 ] || line="$line, $empties empty"
[ "$unsettled" -eq 0 ] || line="$line, $unsettled unsettled"
echo "$line"
[ "$diffs" -eq 0 ] && [ "$skips" -eq 0 ] && [ "$empties" -eq 0 ] && [ "$unsettled" -eq 0 ]
