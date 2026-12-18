#!/bin/sh
# Parity of machine-tools with machine.rb: `sh tools/parity/machine.sh`.
# Prints `parity: identical` and exits 0, or prints each difference and exits 1.
#
# 1. Fixture runs. Both implementations run the same command lines against
#    stubs on PATH (ps, lsof, sysctl, memory_pressure, taskpolicy, renice,
#    ionice, osascript, notify-send) that answer from the fixture table of
#    test/machine_test.rb, its pids moved to 5,000,000 and up so that a signal
#    reaches no process (no system gives out pids that high), and the stubs
#    that act only record their arguments. Stdout, stderr, the exit code, the
#    notifications, the demotions, governed.json and load.jsonl are compared.
#    Linux reads working directories, CPU, memory and load from /proc, which
#    no stub answers: there the fixture finds no working directory, the load
#    average is masked and `log`'s sampling runs only on macOS; the live run
#    and the Go unit tests cover those paths.
# 2. A live run. A `sleep` reparented to init in a scratchpad directory is an
#    orphan; both implementations report the real process table with
#    `report --json --older-than 0`, which must list it, and the two reports
#    must be equal apart from age_seconds. Read-only.
#
# Every run gets its own XDG_CACHE_HOME, XDG_CONFIG_HOME and XDG_STATE_HOME.
# MACHINE_TOOLS names the binary (default: the dispatcher in plugins/machine/bin);
# RUBY the interpreter (default: ruby).

unset CDPATH
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
repo=$(cd -P -- "$here/../.." && pwd -P) || exit 1
script=$repo/plugins/machine/skills/reap/machine.rb
tools=${MACHINE_TOOLS:-$repo/plugins/machine/bin/machine-tools}
ruby=${RUBY:-ruby}
uid=$(id -u)
other=$((uid + 1))

work=$(mktemp -d) || exit 1
work=$(cd -P -- "$work" && pwd -P)
live_pid=
live_dir=
cleanup() {
  [ -n "$live_pid" ] && kill "$live_pid" 2>/dev/null
  [ -n "$live_dir" ] && rm -rf "$live_dir"
  [ -n "${MACHINE_PARITY_KEEP:-}" ] || rm -rf "$work"
}
[ -n "${MACHINE_PARITY_KEEP:-}" ] && echo "work: $work" >&2
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

case $(uname -s) in Darwin) platform=macos ;; *) platform=linux ;; esac
diffs=0

scratch=/private/tmp/claude-$uid/-Users-me-repo/abc/scratchpad
worktree=$work/repo/.claude/worktrees/follow-3
gone=$work/repo/.claude/worktrees/removed
mkdir -p "$worktree" "$work/stubs" "$work/fixture"

snap() {
  printf "/bin/zsh -c source /Users/me/.claude/shell-snapshots/snapshot-zsh-17-abc.sh 2>/dev/null || true && setopt NO_EXTENDED_GLOB 2>/dev/null || true && eval '%s' < /dev/null && pwd -P >| /tmp/claude-1-cwd" "$1"
}

# test/machine_test.rb's PS: pid ppid pgid uid etime tdev command, pids + 5,000,000.
cat >"$work/fixture/ps" <<EOF
      1       0       1      0 12-00:58:29   ?? /sbin/launchd
5000100       1 5000100 $uid 05-00:00:00   ?? /System/Library/CoreServices/Finder.app/Contents/MacOS/Finder
5000101       1 5000050 $uid 05-00:00:00   ?? ruby busy_loop.rb
5000060       1 5000050 $uid 05-00:00:00   ?? ruby unrelated_daemon.rb
5000102       1 5000102 $uid       30:00   ?? ruby young.rb
5000103       1 5000103 $uid    03:00:00   ?? puma 6.4 (tcp://0.0.0.0:3000)
5000104       1 5000104 $other 05-00:00:00   ?? ruby someone_elses.rb
5000105       1 5000105 $uid    02:00:00   ?? node node_modules/.bin/vite
5000106       1 5000106 $uid 05-00:00:00   ?? /opt/homebrew/bin/tmux new -s work
5000200 5000046 5000200 $uid 01-00:00:00   ?? $(snap 'until gh pr checks 5 | grep -q pass; do sleep 15; done')
5000201 5000200 5000200 $uid       00:05   ?? sleep 15
5000202 5000046 5000202 $uid 01-00:00:00   ?? $(snap 'bundle exec rspec spec/models')
5000203 5000046 5000203 $uid    02:00:00   ?? $(snap 'while true; do sleep 60; done')
5000204 5000403 5000204 $uid 01-00:00:00   ?? $(snap 'until curl -sf localhost:3000/up; do sleep 30; done')
5000300 5000202 5000202 $uid 01-00:00:00   ?? ruby bin/rspec spec/models
5000400       1 5000400 $uid 02-00:00:00   ?? /Users/me/.local/bin/claude -p summarize
5000410       1 5000410 $uid 02-00:00:00   ?? /Applications/Claude.app/Contents/MacOS/Claude
5000401 5000410 5000401 $uid 02-00:00:00   ?? /Users/me/Library/Application Support/Claude/claude-code/2.1.0/claude --output-format stream-json
5000402 5000700 5000402 $uid 03-00:00:00 16/3 /Users/me/.local/bin/claude --resume
5000403 5000700 5000403 $uid 01-00:00:00 16/4 /Users/me/.local/bin/claude
5000500 5000403 5000500 $uid    00:10:00   ?? /Users/me/.cache/ms-playwright/chromium_headless_shell-1/chrome-headless-shell --headless
5000405 5000700 5000405 $uid    03:00:00 16/5 tail -f log/rspec.log
5000406 5000600 5000406 $uid    03:00:00   ?? /Users/me/.local/bin/claude -p fix the rspec failures
5000501       1 5000501 $other    00:10:00   ?? python -m pytest
5000600       1 5000600 $uid 03-00:00:00   ?? /Applications/Ghostty.app/Contents/MacOS/ghostty
5000700 5000600 5000700 $uid 03-00:00:00 16/2 -/opt/homebrew/bin/fish
5000800 5000700 5000800 $uid 03-00:00:00 16/2 /Users/me/.local/bin/claude --dangerously-skip-permissions
5000899 5000800 5000899 $uid    07:00:00   ?? $(snap 'until false; do sleep 15; done')
5000900 5000899 5000899 $uid       00:01   ?? ruby machine.rb report
5000950 5000800 5000950 $uid    06:00:00   ?? grep -rn PATTERN -- bin config .claude
EOF

cat >"$work/fixture/cwds" <<EOF
5000100 $scratch
5000101 $scratch
5000060 /
5000102 $scratch
5000103 /Users/me/app
5000104 $scratch
5000105 $worktree
5000106 $worktree
5000300 $gone
5000405 $gone
5000406 $gone
5000400 /Users/me/app
5000500 /Users/me/app
5000501 $scratch
5000950 /Users/me/app
EOF

# pid pcpu rss etime command, for `log`.
cat >"$work/fixture/ps-log" <<'EOF'
5000010  250.0 3800000 06:00:00 grep -rn PATTERN -- bin config .claude
5000011   90.5  500000 01:00:00 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer
5000012   10.0   40000    05:00 ruby /app/bin/rails server -p 3000
5000014    0.0    1000    00:30 zsh
EOF

stub() {
  printf '#!/bin/sh\n%s\n' "$2" >"$work/stubs/$1"
  chmod 755 "$work/stubs/$1"
}
fixture=$work/fixture
stub ps "case \$* in
  *pid=,ppid=*) cat '$fixture/ps' ;;
  *pid=,pcpu=*) cat '$fixture/ps-log' ;;
  *'stat= -p'*) exit 1 ;;
esac"
stub lsof "pids=
while [ \$# -gt 0 ]; do [ \"\$1\" = -p ] && pids=\$2; shift; done
for pid in \$(echo \"\$pids\" | tr , ' '); do
  awk -v p=\"\$pid\" '\$1 == p { sub(/^[^ ]+ /, \"\"); print \"p\" p; print \"fcwd\"; print \"n\" \$0 }' '$fixture/cwds'
done"
stub sysctl "case \$* in
  *vm.loadavg*) echo '{ 5.50 4.00 3.25 }' ;;
  *) echo 1 ;;
esac"
stub memory_pressure "printf 'The system has 17179869184 (1048576 pages with a page size of 16384).\nSystem-wide memory free percentage: 62%%\n'"
for acting in taskpolicy renice ionice osascript notify-send; do
  stub "$acting" "printf '%s' '$acting' >>\"\$MACHINE_PARITY_CALLS\"; for a in \"\$@\"; do printf ' [%s]' \"\$a\" >>\"\$MACHINE_PARITY_CALLS\"; done; echo >>\"\$MACHINE_PARITY_CALLS\""
done

# Busy samples for `log --show`, an hour apart, written by Ruby relative to now.
show_log=$work/fixture/load.jsonl
"$ruby" --disable-gems -rjson -rtime -e '
  now = Time.now.utc
  [[60, "ruby /app/bin/rails server -p 3000"], [120, "grep -rn y ."], [3700, "bundle exec rspec spec/a"],
   [7300, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper --type=gpu"], [3 * 86_400, "old"]].each do |ago, cmd|
    puts JSON.generate("time" => (now - ago).iso8601, "cpu" => 90.0, "top" => [{ "pid" => 1, "cpu" => 50.0, "command" => cmd }])
  end
  puts JSON.generate("time" => now.strftime("%Y-%m-%d"), "cpu" => 90.0, "top" => [])
  puts "not json"
' >"$show_log" || exit 1

# run <impl> <state> <args...>: one command line in a state directory kept
# across the calls of one implementation; writes <state>/{out,err,code}.
run() {
  impl=$1
  state=$2
  shift 2
  mkdir -p "$state/cache" "$state/config" "$state/state"
  : >"$state/calls"
  if [ "$impl" = ruby ]; then
    set -- "$ruby" --disable-gems "$script" "$@"
  else
    set -- "$tools" "$@"
  fi
  PATH="$work/stubs:$PATH" XDG_CACHE_HOME=$state/cache XDG_CONFIG_HOME=$state/config XDG_STATE_HOME=$state/state \
    MACHINE_PARITY_CALLS=$state/calls "$@" >"$state/out" 2>"$state/err"
  echo $? >"$state/code"
}

compare() {
  label=$1
  shift
  for f in "$@"; do
    if ! cmp -s "$work/ruby/$f" "$work/go/$f"; then
      diffs=$((diffs + 1))
      echo "DIFF $label ($f):"
      diff "$work/ruby/$f" "$work/go/$f" | sed 's/^/  /'
    fi
  done
}

# Normalised copies of the files a command leaves, each implementation's own.
snapshot() {
  for impl in ruby go; do
    s=$work/$impl
    if [ -f "$s/cache/machine/governed.json" ]; then
      sed 's/:[0-9][0-9]*/:N/g' "$s/cache/machine/governed.json" >"$s/governed"
    else
      echo none >"$s/governed"
    fi
    if [ -f "$s/state/machine/load.jsonl" ]; then
      sed -E 's/"time":"[^"]*"/"time":T/' "$s/state/machine/load.jsonl" >"$s/load"
    else
      echo none >"$s/load"
    fi
  done
}

check() {
  for impl in ruby go; do
    run "$impl" "$work/$impl" "$@"
    if [ "$platform" = linux ]; then # /proc/loadavg is live there
      for f in out calls; do
        sed -E 's#load [0-9]+/#load N/#' "$work/$impl/$f" >"$work/$impl/$f.n" && mv "$work/$impl/$f.n" "$work/$impl/$f"
      done
    fi
  done
  snapshot
  compare "$*" out err code calls governed load
}

# expect <file> <text>: the last command's file (machine-tools') holds the
# text, so a stub that stopped answering cannot pass as parity.
expect() {
  if ! grep -qF -- "$2" "$work/go/$1"; then
    diffs=$((diffs + 1))
    echo "MISSING in $1: $2"
  fi
}

# A command line that ends the same way in both, its stderr wording aside.
check_exit() {
  for impl in ruby go; do run "$impl" "$work/$impl" "$@"; done
  compare "$*" out code
}

check report
if [ "$platform" = macos ]; then
  expect out "orphan          5000101   5d  $scratch  ruby busy_loop.rb"
  expect out "gone-worktree   5000300"
fi
expect out "stale-wait      5000200"
check report --json
expect out '"pid": 5000402,'
check report --older-than 0
check report --json --older-than=0
check report --older-than 2d
check report --ol 0 --js
check status
expect out "auto-reapable"
check status --whatever
check reap --auto --dry-run
check reap -ad
check reap --kill idle-session headless-claude --dry-run
check reap --kill=orphan,gone-worktree --dry-run --older-than 0
check reap --kill ,idle-session,,headless-claude --dry-run
check reap --kill ,bogus
check reap --auto --notify
expect out "already gone"
expect calls "killed 0"
check reap --kill runaway --older-than 0
check govern --dry-run
check govern
expect calls "5000300"
expect governed '"5000300":N'
check govern
mkdir -p "$work/ruby/config/machine" "$work/go/config/machine"
for impl in ruby go; do
  printf '{"govern_patterns": ["rspec", "vite"], "govern_exempt": ["chrome-headless-shell"]}\n' >"$work/$impl/config/machine/config.json"
done
check govern --dry-run
if [ "$platform" = macos ]; then # Linux samples /proc/stat over half a second: no two runs agree
  check log
  check log --cpu 0
  expect load "grep -rn PATTERN -- bin config .claude"
  check log --cpu 0 --keep 1
fi
for impl in ruby go; do
  mkdir -p "$work/$impl/state/machine"
  cp "$show_log" "$work/$impl/state/machine/load.jsonl"
done
check log --show
expect out "busy samples in the last 1d"
check log --show --since 1h
check log --show --since 2d
check
check bogus
check report --dry-run
check report stray
check reap
check reap --kill everything
check reap --auto --kill orphan
check report --older-than soon
check report --older-than
check log --cpu 120
check log --keep 0
check log --since 1h
check log --show --cpu 50
check govern --notify --json
check report --help
check run --help
check report --version
check report --x
check report -j=1
check report '--*-completion-bash=--k'
check report '--*-completion-bash=x'
check report '--*-completion-bash=--zz'
check run
check run --timeout soon -- true
check run --max-mem lots -- true
check run -- sh -c 'exit 3'
expect code 3
check run --timeout 1 -- sleep 5
check run --max-mem 1G -- true
check run -- /nonexistent/machine-parity
check run -- 'exit 4'
check_exit run -- sh -c 'kill -9 $$'

# 2. Live: a scratchpad orphan in the real process table.
live_dir=/tmp/claude-$uid/machine-parity.$$
mkdir -p "$live_dir" || exit 1
# The outer sh exits at once, so the sleep is reparented (a shell may fold a
# `( … & )` subshell into itself and keep the child).
# shellcheck disable=SC2016 # expanded by the inner shells
sh -c 'cd "$1" || exit 1; sh -c "echo \$\$ >pid; exec sleep 300" </dev/null >/dev/null 2>&1 &' sh "$live_dir"
i=0
while [ ! -s "$live_dir/pid" ] && [ "$i" -lt 50 ]; do
  i=$((i + 1))
  sleep 0.1
done
live_pid=$(cat "$live_dir/pid" 2>/dev/null)
[ -n "$live_pid" ] || { echo "parity: the live orphan did not start" >&2; exit 1; }

live() {
  if [ "$1" = ruby ]; then
    "$ruby" --disable-gems "$script" report --json --older-than 0
  else
    "$tools" report --json --older-than 0
  fi | sed '/"age_seconds"/d'
}
attempt=0
while :; do
  attempt=$((attempt + 1))
  live ruby >"$work/live-ruby"
  live go >"$work/live-go"
  if cmp -s "$work/live-ruby" "$work/live-go"; then break; fi
  if [ "$attempt" -ge 5 ]; then # the table changed between the runs five times over, or they differ
    diffs=$((diffs + 1))
    echo "DIFF live report --json --older-than 0:"
    diff "$work/live-ruby" "$work/live-go" | sed 's/^/  /'
    break
  fi
done
if ! grep -q "\"pid\": $live_pid,\$" "$work/live-go"; then
  diffs=$((diffs + 1))
  echo "MISSING the live orphan $live_pid in machine-tools report --json --older-than 0"
fi

if [ "$diffs" -ne 0 ]; then
  echo "parity: $diffs differences"
  exit 1
fi
echo "parity: identical"
