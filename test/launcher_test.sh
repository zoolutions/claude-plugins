#!/bin/sh
# Tests for plugins/flow/bin/flow-tools, in POSIX sh: `sh test/launcher_test.sh`
# (dash on Linux, bash 3.2 in POSIX mode on macOS). Each case builds a fake
# plugin root with stub tool scripts, an isolated HOME and XDG_CACHE_HOME, and
# the committed "binary" for this platform beside the launcher, a shell script.
# A `ruby` shim on PATH runs the stub scripts with sh, so no Ruby is needed.

# Nothing from the caller's environment may steer a case.
unset CDPATH FLOW_TOOLS_DEV FLOW_TOOLS_NO_DOWNLOAD FLOW_TOOLS_RELEASE_URL FLOW_TOOLS_LAUNCHER \
  LAUNCHER STDIN_FILE STUB_STDIN STUB_EXIT
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
repo=$(dirname -- "$here")
launcher_src=$repo/plugins/flow/bin/flow-tools
tools="effort budget load rigor snapshot worktrees"

# Go's caches stay where the real HOME has them: cases isolate HOME.
if command -v go >/dev/null 2>&1; then
  GOCACHE=$(go env GOCACHE) GOMODCACHE=$(go env GOMODCACHE) GOPATH=$(go env GOPATH)
  export GOCACHE GOMODCACHE GOPATH
fi

work=$(mktemp -d) || exit 1
work=$(cd -P -- "$work" && pwd -P)
trap 'chmod -R u+w "$work" 2>/dev/null; rm -rf "$work"' EXIT
pass=0
fail=0
skip=0

case $(uname -s) in Darwin) os=darwin ;; Linux) os=linux ;; *) os=unknown ;; esac
case $(uname -m) in x86_64 | amd64) arch=amd64 ;; arm64 | aarch64) arch=arm64 ;; *) arch=unknown ;; esac
asset=flow-tools-$os-$arch

script_for() {
  case $1 in
    effort) printf '%s\n' skills/effort/effort.rb ;;
    budget) printf '%s\n' skills/follow-through/budget.rb ;;
    load) printf '%s\n' skills/follow-through/load.rb ;;
    rigor) printf '%s\n' skills/lfg/rigor.rb ;;
    snapshot) printf '%s\n' skills/lfg/snapshot.rb ;;
    worktrees) printf '%s\n' skills/worktrees/worktrees.rb ;;
  esac
}

# A fresh case: $case_dir, $root (plugin root), $launcher, $binary (the
# committed binary for this platform), $home, $cache_home, $shim (PATH
# directory holding the ruby shim), $out, $err.
setup() {
  case_dir=$(mktemp -d "$work/case.XXXXXX") || exit 1
  root=$case_dir/plugins/flow
  launcher=$root/bin/flow-tools
  binary=$root/bin/$asset
  mkdir -p "$root/bin" "$case_dir/home" "$case_dir/cache" "$case_dir/shim"
  cp "$launcher_src" "$launcher" && chmod 755 "$launcher"
  for tool in $tools; do
    script=$root/$(script_for "$tool")
    mkdir -p "$(dirname -- "$script")"
    cat >"$script" <<EOF
printf 'ruby-fallback:$tool:'
for arg in "\$@"; do printf '[%s]' "\$arg"; done
printf '\n'
printf 'launcher=%s\n' "\$FLOW_TOOLS_LAUNCHER"
[ -n "\${STUB_STDIN:-}" ] && cat
exit "\${STUB_EXIT:-0}"
EOF
  done
  printf '#!/bin/sh\nexec sh "$@"\n' >"$case_dir/shim/ruby"
  chmod 755 "$case_dir/shim/ruby"
  cat >"$binary" <<EOF
#!/bin/sh
printf 'binary:'
for arg in "\$@"; do printf '[%s]' "\$arg"; done
printf '\n'
printf 'launcher=%s\n' "\$FLOW_TOOLS_LAUNCHER"
[ -n "\${STUB_STDIN:-}" ] && cat
exit "\${STUB_EXIT:-0}"
EOF
  chmod 755 "$binary"
  home=$case_dir/home
  cache_home=$case_dir/cache
  shim=$case_dir/shim
  out=$case_dir/out
  err=$case_dir/err
  rm -f "$root/tools.lock"
}

# write_lock <ported> [<version>] [<sha256 for this platform>]: the launcher
# reads only ported=; the rest is there to show it is ignored.
write_lock() {
  {
    printf '# written by the test\n'
    printf 'version=%s\n' "${2-1.2.3}"
    printf 'ported=%s\n' "$1"
    for p in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
      if [ "$p" = "$os-$arch" ]; then
        printf 'sha256.%s=%s\n' "$p" "${3-$(printf '%064d' 0 | tr 0 a)}"
      else
        printf 'sha256.%s=%s\n' "$p" 0000000000000000000000000000000000000000000000000000000000000000
      fi
    done
  } >"$root/tools.lock"
}

# run <env assignments...> -- <args...>: runs the launcher with HOME,
# XDG_CACHE_HOME and PATH set for the case.
run() {
  assigns=
  while [ $# -gt 0 ] && [ "$1" != -- ]; do
    assigns="$assigns
$1"
    shift
  done
  [ "${1-}" = -- ] && shift
  (
    HOME=$home XDG_CACHE_HOME=$cache_home
    export HOME XDG_CACHE_HOME
    unset FLOW_TOOLS_DEV FLOW_TOOLS_NO_DOWNLOAD FLOW_TOOLS_RELEASE_URL FLOW_TOOLS_LAUNCHER
    old_ifs=$IFS
    IFS='
'
    for a in $assigns; do export "${a?}"; done
    IFS=$old_ifs
    exec env PATH="$shim:$PATH" "${LAUNCHER:-$launcher}" "$@"
  ) <"${STDIN_FILE:-/dev/null}" >"$out" 2>"$err"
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
empty() { [ ! -s "$1" ]; }
has_word() { case " $1 " in *" $2 "*) return 0 ;; *) return 1 ;; esac }
no_temp_files() {
  [ -z "$(find "$cache_home" -name '.flow-tools*' 2>/dev/null)" ]
}
# Nothing written under HOME or XDG_CACHE_HOME.
untouched() {
  [ -z "$(find "$home" "$cache_home" -mindepth 1 2>/dev/null)" ]
}
fallback_line() { # fallback_line <tool>: the one line a ported tool prints on its way to Ruby
  printf 'flow-tools: no %s binary (' "$1"
}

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

skipped() { # skipped <name> <reason>
  skip=$((skip + 1))
  printf 'ok - %s # SKIP %s\n' "$1" "$2"
}

# --- cases -----------------------------------------------------------------

t_ruby_fallback_passes_everything_through() {
  setup
  write_lock ""
  printf 'line one\nline two\n' >"$case_dir/stdin"
  STDIN_FILE=$case_dir/stdin run STUB_STDIN=1 STUB_EXIT=3 -- budget --issue 64 "two words" "" last
  check "exit 3" is "$status" 3
  check "args" has "$out" "ruby-fallback:budget:[--issue][64][two words][][last]"
  check "stdin" has "$out" "line two"
  check "quiet stderr" empty "$err"
  result "unported tool runs its Ruby script with args, stdin and exit code"
}

t_every_tool_maps_to_its_script() {
  setup
  write_lock ""
  for tool in $tools; do
    run -- "$tool" x
    check "$tool runs its script" has "$out" "ruby-fallback:$tool:[x]"
  done
  result "every tool maps to its Ruby script"
}

t_ported_tool_runs_the_committed_binary() {
  setup
  write_lock "budget"
  printf 'in\n' >"$case_dir/stdin"
  STDIN_FILE=$case_dir/stdin run STUB_STDIN=1 STUB_EXIT=4 -- budget "a b" ""
  check "exit 4" is "$status" 4
  check "binary ran with the tool name" has "$out" "binary:[budget][a b][]"
  check "stdin" has "$out" "in"
  check "FLOW_TOOLS_LAUNCHER" has "$out" "launcher=$launcher"
  check "quiet stderr" empty "$err"
  check "nothing written under HOME or XDG_CACHE_HOME" untouched
  result "a ported tool runs the committed binary with args, stdin and exit code, and writes nothing"
}

t_lock_hashes_are_not_read_at_runtime() {
  setup
  write_lock "budget" 1.2.3 "$(printf '%064d' 0 | tr 0 b)"
  run -- budget x
  check "exit 0" is "$status" 0
  check "binary ran" has "$out" "binary:[budget][x]"
  check "quiet stderr" empty "$err"
  result "a sha256 in the lock that differs from the binary still runs it: CI checks the hashes"
}

t_missing_binary_falls_back_to_ruby() {
  setup
  write_lock "budget"
  rm -f "$binary"
  run -- budget x
  check "exit 0" is "$status" 0
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "the fallback line" has "$err" "$(fallback_line budget)"
  check "names the path" has "$err" "$binary"
  check "says it runs Ruby" has "$err" "running the Ruby script instead"
  check "one line" is "$(wc -l <"$err" | tr -d ' ')" 1
  setup
  write_lock "budget"
  chmod 644 "$binary"
  run -- budget y
  check "not executable: ruby ran" has "$out" "ruby-fallback:budget:[y]"
  check "not executable: the fallback line" has "$err" "$(fallback_line budget)"
  setup
  write_lock "budget"
  rm -f "$binary"
  mkdir "$binary"
  run -- budget z
  check "a directory: ruby ran" has "$out" "ruby-fallback:budget:[z]"
  check "a directory: the fallback line" has "$err" "$(fallback_line budget)"
  result "a ported tool whose binary is missing or not executable runs Ruby, saying so in one line"
}

t_missing_binary_without_ruby_script_exits_69() {
  setup
  write_lock "budget"
  rm -f "$binary" "$root/skills/follow-through/budget.rb"
  run -- budget x
  check "exit 69" is "$status" 69
  check "names the tool" has "$err" "flow-tools: budget has no Ruby script"
  check "names the path" has "$err" "$binary is missing or not executable"
  check "says how to fix it" has "$err" "claude plugin update flow@zoolutions"
  check "no URL" lacks "$err" "://"
  check "no hosts" lacks "$err" "github.com"
  check "nothing on stdout" empty "$out"
  result "a ported tool with no binary and no Ruby script exits 69, naming the path and the update"
}

t_retired_env_vars_change_nothing() {
  setup
  write_lock "budget"
  run FLOW_TOOLS_NO_DOWNLOAD=1 FLOW_TOOLS_RELEASE_URL=file:///nonexistent -- budget x
  check "exit 0" is "$status" 0
  check "binary ran" has "$out" "binary:[budget][x]"
  check "quiet stderr" empty "$err"
  write_lock ""
  run FLOW_TOOLS_NO_DOWNLOAD=1 FLOW_TOOLS_RELEASE_URL=file:///nonexistent -- budget y
  check "unported: ruby, quietly" has "$out" "ruby-fallback:budget:[y]"
  check "unported: quiet stderr" empty "$err"
  result "FLOW_TOOLS_NO_DOWNLOAD and FLOW_TOOLS_RELEASE_URL change nothing"
}

t_read_only_plugin_and_home_run_the_binary() {
  if [ "$(id -u)" = 0 ]; then
    skipped "a read-only plugin, HOME and cache still run the binary" "root writes anywhere"
    return
  fi
  setup
  write_lock "budget"
  chmod -R a-w "$root" "$home" "$cache_home"
  run -- budget x
  chmod -R u+w "$root" "$home" "$cache_home"
  check "exit 0" is "$status" 0
  check "binary ran" has "$out" "binary:[budget][x]"
  check "quiet stderr" empty "$err"
  check "nothing written" untouched
  result "a read-only plugin, HOME and cache still run the binary (the sandbox's case)"
}

t_concurrent_launches_all_run_the_binary() {
  setup
  write_lock "budget"
  pids=
  i=1
  while [ $i -le 8 ]; do
    (
      exec env HOME="$home" XDG_CACHE_HOME="$cache_home" PATH="$shim:$PATH" "$launcher" budget "$i"
    ) >"$case_dir/out.$i" 2>"$case_dir/err.$i" &
    pids="$pids $!"
    i=$((i + 1))
  done
  i=1
  for pid in $pids; do
    wait "$pid"
    check "launch $i exits 0" is "$?" 0
    check "launch $i ran the binary" has "$case_dir/out.$i" "binary:[budget][$i]"
    check "launch $i quiet" empty "$case_dir/err.$i"
    i=$((i + 1))
  done
  check "nothing written" untouched
  result "8 concurrent launches all run the committed binary"
}

t_symlinks_resolve_to_the_plugin_root() {
  setup
  write_lock "budget"
  mkdir -p "$case_dir/a" "$case_dir/b"
  ln -s ../plugins/flow/bin/flow-tools "$case_dir/a/relative"
  ln -s "$case_dir/a/relative" "$case_dir/b/chained"
  LAUNCHER=$case_dir/b/chained run -- load y
  check "ruby via chained link" has "$out" "ruby-fallback:load:[y]"
  check "launcher is the resolved path" has "$out" "launcher=$launcher"
  LAUNCHER=$case_dir/b/chained run -- budget z
  check "the binary beside the real script ran" has "$out" "binary:[budget][z]"
  check "binary sees the resolved path" has "$out" "launcher=$launcher"
  result "a symlinked launcher finds its root, runs the binary beside the real script and exports its resolved path"
}

t_launcher_env_direct() {
  setup
  write_lock "budget"
  run FLOW_TOOLS_LAUNCHER=/somewhere/else -- rigor
  check "ruby: resolved path wins over the environment" has "$out" "launcher=$launcher"
  run FLOW_TOOLS_LAUNCHER=/somewhere/else -- budget
  check "binary ran" has "$out" "binary:[budget]"
  check "binary: resolved path wins over the environment" has "$out" "launcher=$launcher"
  result "FLOW_TOOLS_LAUNCHER is the launcher's own resolved path"
}

t_relative_invocation() {
  setup
  write_lock "load"
  (cd "$root/bin" && exec env HOME="$home" PATH="$shim:$PATH" sh flow-tools budget r) >"$out" 2>"$err"
  status=$?
  check "ruby ran" has "$out" "ruby-fallback:budget:[r]"
  check "launcher absolute" has "$out" "launcher=$launcher"
  (cd "$root/bin" && exec env HOME="$home" PATH="$shim:$PATH" sh flow-tools load s) >"$out" 2>"$err"
  status=$?
  check "binary ran" has "$out" "binary:[load][s]"
  check "binary: launcher absolute" has "$out" "launcher=$launcher"
  result "sh flow-tools from its own directory resolves the root"
}

t_unknown_tool_exits_2() {
  setup
  run -- nope
  check "exit 2" is "$status" 2
  check "names it" has "$err" "unknown tool"
  check "nothing on stdout" empty "$out"
  result "an unknown tool exits 2"
}

t_no_argument_exits_2() {
  setup
  run --
  check "exit 2" is "$status" 2
  check "usage on stderr" has "$err" "usage: flow-tools"
  result "no argument prints usage to stderr and exits 2"
}

t_help_forms_exit_0() {
  setup
  for form in -h --help help; do
    run -- "$form"
    check "$form exits 0" is "$status" 0
    check "$form usage on stdout" has "$out" "usage: flow-tools"
    check "$form lists tools" has "$out" "effort budget load rigor snapshot worktrees"
    check "$form names --version" has "$out" "flow-tools --version"
    check "$form names no retired variable" lacks "$out" "NO_DOWNLOAD"
    check "$form names no release URL" lacks "$out" "RELEASE_URL"
  done
  result "-h, --help and help print usage and exit 0"
}

t_unsupported_platform_runs_ruby() {
  setup
  write_lock "budget"
  printf '#!/bin/sh\nprintf "Plan9 mips\\n"\n' >"$shim/uname"
  chmod 755 "$shim/uname"
  run -- budget p
  check "exit 0" is "$status" 0
  check "ruby ran" has "$out" "ruby-fallback:budget:[p]"
  check "the fallback line" has "$err" "$(fallback_line budget)"
  check "names the platform" has "$err" "Plan9 mips"
  run -- load q
  check "unported: ruby" has "$out" "ruby-fallback:load:[q]"
  check "unported: quiet" empty "$err"
  result "an unsupported platform runs Ruby, naming the platform for a ported tool"
}

t_empty_or_missing_lock_runs_ruby() {
  setup
  run -- budget m
  check "missing lock: ruby" has "$out" "ruby-fallback:budget:[m]"
  check "missing lock: quiet" empty "$err"
  : >"$root/tools.lock"
  run -- budget e
  check "empty lock: ruby" has "$out" "ruby-fallback:budget:[e]"
  check "empty lock: quiet" empty "$err"
  write_lock ""
  run -- budget p
  check "empty ported=: ruby" has "$out" "ruby-fallback:budget:[p]"
  check "empty ported=: quiet" empty "$err"
  write_lock "budget" ""
  run -- budget v
  check "empty version, ported: the binary" has "$out" "binary:[budget][v]"
  write_lock "budget" 1.2.3 ""
  run -- budget s
  check "empty sha, ported: the binary" has "$out" "binary:[budget][s]"
  result "a missing or empty lock or ported= runs Ruby quietly; version= and sha256 do not matter"
}

# Whatever the shipped lock ports: a ported tool runs the stub binary, and
# any other runs Ruby quietly.
t_shipped_lock_runs_what_it_ports() {
  setup
  cp "$repo/plugins/flow/tools.lock" "$root/tools.lock"
  ported=$(sed -n 's/^ported=//p' "$root/tools.lock" | tail -n 1)
  for tool in $ported; do
    check "$tool is a flow tool" has_word "$tools" "$tool"
  done
  for tool in $tools; do
    run -- "$tool" q
    if has_word "$ported" "$tool"; then
      check "$tool runs the binary" has "$out" "binary:[$tool][q]"
    else
      check "$tool runs Ruby" has "$out" "ruby-fallback:$tool:[q]"
    fi
    check "$tool: quiet" empty "$err"
    check "$tool: exit 0" is "$status" 0
  done
  result "the shipped tools.lock: a tool it ports runs the binary, any other runs Ruby"
}

t_only_ported_is_read() {
  setup
  write_lock "budget" "../../etc"
  run -- budget i
  check "bad version: the binary" has "$out" "binary:[budget][i]"
  check "bad version: quiet" empty "$err"
  write_lock "budget" 1.2.3 "not-a-sha"
  run -- budget j
  check "bad sha: the binary" has "$out" "binary:[budget][j]"
  check "bad sha: quiet" empty "$err"
  result "a malformed version= or sha256 in the lock still runs the binary of a ported tool"
}

t_last_duplicate_key_wins() {
  setup
  write_lock "budget"
  printf 'ported=\n' >>"$root/tools.lock"
  run -- budget d
  check "the later ported= wins" has "$out" "ruby-fallback:budget:[d]"
  write_lock ""
  printf 'ported=load budget\n' >>"$root/tools.lock"
  run -- budget d
  check "the later ported= wins again" has "$out" "binary:[budget][d]"
  result "the last of a duplicated key wins"
}

t_only_listed_tools_are_ported() {
  setup
  write_lock "load budgetx"
  run -- budget n
  check "budget not ported" has "$out" "ruby-fallback:budget:[n]"
  result "a tool runs the binary only when ported= names it exactly"
}

t_no_ruby_exits_127() {
  setup
  write_lock ""
  minbin=$case_dir/minbin
  mkdir -p "$minbin"
  for cmd in sh awk uname dirname basename readlink; do
    p=$(command -v "$cmd") && ln -s "$p" "$minbin/$cmd"
  done
  (exec env HOME="$home" PATH="$minbin" "$launcher" budget x) >"$out" 2>"$err"
  status=$?
  check "exit 127" is "$status" 127
  check "names the tool" has "$err" "budget"
  check "names ruby" has "$err" "ruby"
  write_lock "budget"
  rm -f "$binary"
  (exec env HOME="$home" PATH="$minbin" "$launcher" budget x) >"$out" 2>"$err"
  status=$?
  check "ported, no binary, no ruby: exit 127" is "$status" 127
  check "ported: the fallback line first" has "$err" "$(fallback_line budget)"
  check "ported: no promise of a release" lacks "$err" "until a release"
  result "no ruby on PATH exits 127 naming the tool"
}

t_no_home_runs_the_binary() {
  setup
  write_lock "budget"
  (
    unset HOME XDG_CACHE_HOME
    exec env PATH="$shim:$PATH" "$launcher" budget h
  ) >"$out" 2>"$err"
  status=$?
  check "exit 0" is "$status" 0
  check "binary ran" has "$out" "binary:[budget][h]"
  check "quiet stderr" empty "$err"
  result "no HOME and no XDG_CACHE_HOME still runs the binary"
}

t_relative_xdg_cache_home_is_ignored() {
  if ! command -v go >/dev/null 2>&1; then
    skipped "FLOW_TOOLS_DEV=1 ignores a relative XDG_CACHE_HOME" "no go"
    return
  fi
  setup
  ln -s "$repo/tools" "$case_dir/tools"
  (
    cd "$case_dir" || exit 1
    exec env HOME="$home" XDG_CACHE_HOME=relative FLOW_TOOLS_DEV=1 PATH="$shim:$PATH" "$launcher" --version
  ) >"$out" 2>"$err"
  status=$?
  check "the dev build answered" has "$out" "flow-tools dev"
  check "built under HOME" test -x "$home/.cache/zoolutions-claude-plugins/flow-tools/dev/flow-tools"
  check "nothing relative" test ! -e "$case_dir/relative"
  result "FLOW_TOOLS_DEV=1 ignores a relative XDG_CACHE_HOME, as the XDG spec says"
}

t_dev_builds_and_runs_go() {
  if ! command -v go >/dev/null 2>&1; then
    skipped "FLOW_TOOLS_DEV=1 builds and runs the Go binary" "no go"
    return
  fi
  setup
  write_lock ""
  ln -s "$repo/tools" "$case_dir/tools"
  run FLOW_TOOLS_DEV=1 -- --version
  check "the Go binary answered (--version has no Ruby script)" has "$out" "flow-tools dev"
  check "exit 0 from the binary" is "$status" 0
  check "built into the cache" test -x "$cache_home/zoolutions-claude-plugins/flow-tools/dev/flow-tools"
  check "a dev build" is "$("$cache_home/zoolutions-claude-plugins/flow-tools/dev/flow-tools" --version)" "flow-tools dev"
  run FLOW_TOOLS_DEV=1 -- budget --help
  check "a tool with a script, not in ported=, runs in Go" has "$out" "usage: budget.rb"
  check "and not its script" lacks "$out" "ruby-fallback"
  check "and not the committed binary" lacks "$out" "binary:"
  check "no temp dirs" no_temp_files
  result "FLOW_TOOLS_DEV=1 builds and runs the Go binary"
}

t_dev_without_tools_dir() {
  setup
  run FLOW_TOOLS_DEV=1 -- budget x
  check "exit 1" is "$status" 1
  check "says the cache copy has no source" has "$err" "plugin cache"
  check "ruby did not run" lacks "$out" "ruby-fallback"
  result "FLOW_TOOLS_DEV=1 without tools/ exits 1"
}

t_dev_without_go() {
  setup
  mkdir -p "$case_dir/tools"
  : >"$case_dir/tools/go.mod"
  minbin=$case_dir/minbin
  mkdir -p "$minbin"
  for cmd in sh awk uname dirname basename readlink; do
    p=$(command -v "$cmd") && ln -s "$p" "$minbin/$cmd"
  done
  (exec env HOME="$home" PATH="$minbin" FLOW_TOOLS_DEV=1 "$launcher" budget x) >"$out" 2>"$err"
  status=$?
  check "exit 1" is "$status" 1
  check "names go" has "$err" "needs go on PATH"
  result "FLOW_TOOLS_DEV=1 without go exits 1"
}

t_cdpath_does_not_move_the_root() {
  setup
  write_lock "load"
  mkdir -p "$case_dir/elsewhere/plugins/flow/bin"
  (
    cd "$case_dir" || exit 1
    # sh gets the relative path as given, so $0 is relative.
    exec env CDPATH="$case_dir/elsewhere" HOME="$home" PATH="$shim:$PATH" \
      sh plugins/flow/bin/flow-tools budget c
  ) >"$out" 2>"$err"
  status=$?
  check "exit 0" is "$status" 0
  check "ruby ran from the right root" has "$out" "ruby-fallback:budget:[c]"
  check "launcher is the real path" has "$out" "launcher=$launcher"
  (
    cd "$case_dir" || exit 1
    exec env CDPATH="$case_dir/elsewhere" HOME="$home" PATH="$shim:$PATH" \
      sh plugins/flow/bin/flow-tools load c
  ) >"$out" 2>"$err"
  check "the binary from the right root" has "$out" "binary:[load][c]"
  result "an exported CDPATH does not move the plugin root"
}

t_no_network_tool_is_called() {
  setup
  write_lock "budget"
  for cmd in curl wget shasum sha256sum; do
    printf '#!/bin/sh\n: >"%s/called-%s"\nexit 1\n' "$case_dir" "$cmd" >"$shim/$cmd"
    chmod 755 "$shim/$cmd"
  done
  run -- budget x
  check "exit 0" is "$status" 0
  check "binary ran" has "$out" "binary:[budget][x]"
  check "quiet stderr" empty "$err"
  run -- --version
  check "--version: the binary" has "$out" "binary:[--version]"
  check "no curl, wget, shasum or sha256sum called" is "$(find "$case_dir" -name 'called-*' | wc -l | tr -d ' ')" 0
  result "neither a ported tool nor --version calls curl, wget, shasum or sha256sum"
}

# A shim that signals it started, then blocks until the test releases it:
# the launcher is killed while the shim is surely still running.
blocking_shim() { # blocking_shim <path> <exit code>
  cat >"$1" <<EOF2
#!/bin/sh
: >"$case_dir/shim-started"
i=0
while [ ! -e "$case_dir/shim-go" ] && [ \$i -lt 300 ]; do sleep 0.1; i=\$((i + 1)); done
exit $2
EOF2
  chmod 755 "$1"
}

# term_when_started <pid>: TERM once the shim started, then release it.
term_when_started() {
  i=0
  while [ ! -e "$case_dir/shim-started" ] && [ $i -lt 300 ]; do sleep 0.1; i=$((i + 1)); done
  kill -TERM "$1"
  : >"$case_dir/shim-go"
  wait "$1"
  status=$?
}

t_a_signal_during_a_dev_build_leaves_no_build_dir() {
  setup
  mkdir -p "$case_dir/tools"
  : >"$case_dir/tools/go.mod"
  blocking_shim "$shim/go" 1
  (
    exec env HOME="$home" XDG_CACHE_HOME="$cache_home" FLOW_TOOLS_DEV=1 \
      PATH="$shim:$PATH" "$launcher" budget x
  ) >"$out" 2>"$err" &
  term_when_started $!
  check "the shim started" test -e "$case_dir/shim-started"
  check "exit 143" is "$status" 143
  check "no build dir left" no_temp_files
  result "TERM during a FLOW_TOOLS_DEV build exits 143 and leaves no build directory"
}

# --version has no Ruby script: the committed binary answers it, whatever the lock says.
t_version_ignores_the_lock() {
  setup
  run -- --version
  check "missing lock: exit 0" is "$status" 0
  check "missing lock: the binary" has "$out" "binary:[--version]"
  : >"$root/tools.lock"
  run -- --version
  check "empty lock: the binary" has "$out" "binary:[--version]"
  write_lock "" "" ""
  run -- --version
  check "unpinned lock: the binary" has "$out" "binary:[--version]"
  check "quiet" empty "$err"
  result "--version runs the committed binary whatever the lock says"
}

t_version_runs_the_committed_binary() {
  setup
  write_lock ""
  run STUB_EXIT=5 -- --version
  check "the binary's exit code" is "$status" 5
  check "the binary answered" has "$out" "binary:[--version]"
  check "quiet stderr" empty "$err"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  check "nothing written" untouched
  result "--version runs the committed binary though no tool is ported"
}

t_version_without_a_binary_exits_69() {
  setup
  write_lock "budget"
  rm -f "$binary"
  run -- --version
  check "exit 69" is "$status" 69
  check "names the binary" has "$err" "the flow-tools binary"
  check "names the path" has "$err" "$binary is missing or not executable"
  check "says how to fix it" has "$err" "claude plugin update flow@zoolutions"
  check "no Ruby promised" lacks "$err" "Ruby"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  check "nothing on stdout" empty "$out"
  result "--version with no committed binary exits 69"
}

t_version_never_runs_ruby_on_a_bad_lock_or_platform() {
  setup
  write_lock "" "../../etc" "not-a-sha"
  run -- --version
  check "bad lock: the binary" has "$out" "binary:[--version]"
  printf '#!/bin/sh\nprintf "Plan9 mips\\n"\n' >"$shim/uname"
  chmod 755 "$shim/uname"
  run -- --version
  check "unsupported platform: exit 69" is "$status" 69
  check "unsupported platform: names it" has "$err" "Plan9 mips"
  check "unsupported platform: what ships" has "$err" "darwin and linux on arm64 and amd64"
  check "no Ruby promised" lacks "$err" "Ruby"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  rm -f "$root/skills/follow-through/budget.rb"
  write_lock "budget"
  run -- budget x
  check "a ported tool with no script there: exit 69" is "$status" 69
  check "names the tool" has "$err" "flow-tools: budget has no Ruby script"
  check "names the platform" has "$err" "Plan9 mips"
  check "what ships" has "$err" "it ships darwin and linux on arm64 and amd64"
  result "--version on an unsupported platform exits 69 naming it, as does a ported tool with no script"
}

for t in \
  t_ruby_fallback_passes_everything_through t_every_tool_maps_to_its_script \
  t_ported_tool_runs_the_committed_binary t_lock_hashes_are_not_read_at_runtime \
  t_missing_binary_falls_back_to_ruby t_missing_binary_without_ruby_script_exits_69 \
  t_retired_env_vars_change_nothing t_read_only_plugin_and_home_run_the_binary \
  t_concurrent_launches_all_run_the_binary \
  t_symlinks_resolve_to_the_plugin_root t_launcher_env_direct t_relative_invocation \
  t_unknown_tool_exits_2 t_no_argument_exits_2 t_help_forms_exit_0 \
  t_unsupported_platform_runs_ruby t_empty_or_missing_lock_runs_ruby t_shipped_lock_runs_what_it_ports \
  t_only_ported_is_read t_last_duplicate_key_wins t_only_listed_tools_are_ported \
  t_no_ruby_exits_127 t_no_home_runs_the_binary t_relative_xdg_cache_home_is_ignored \
  t_dev_builds_and_runs_go t_dev_without_tools_dir t_dev_without_go \
  t_cdpath_does_not_move_the_root t_no_network_tool_is_called \
  t_a_signal_during_a_dev_build_leaves_no_build_dir \
  t_version_ignores_the_lock t_version_runs_the_committed_binary \
  t_version_without_a_binary_exits_69 t_version_never_runs_ruby_on_a_bad_lock_or_platform; do
  "$t"
done

printf '# %d passed, %d failed, %d skipped\n' "$pass" "$fail" "$skip"
[ "$fail" -eq 0 ] && [ "$pass" -gt 0 ]
