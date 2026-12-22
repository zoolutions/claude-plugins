#!/bin/sh
# Tests for plugins/flow/bin/flow-tools, in POSIX sh: `sh test/launcher_test.sh`
# (dash on Linux, bash 3.2 in POSIX mode on macOS). Each case builds a fake
# plugin root with stub tool scripts, an isolated HOME and XDG_CACHE_HOME, and a
# release served from a file:// directory whose "binary" is a shell script.
# A `ruby` shim on PATH runs the stub scripts with sh, so no Ruby is needed.

# Nothing from the caller's environment may steer a case.
unset CDPATH FLOW_TOOLS_DEV FLOW_TOOLS_NO_DOWNLOAD FLOW_TOOLS_RELEASE_URL FLOW_TOOLS_LAUNCHER \
  LAUNCHER STDIN_FILE STUB_STDIN STUB_EXIT RAN_MARKER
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

if command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | awk '{ print $1 }'; }
else
  sha256() { sha256sum "$1" | awk '{ print $1 }'; }
fi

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

# A fresh case: $case_dir, $root (plugin root), $launcher, $cache_home, $release,
# $shim (PATH directory holding the ruby shim), $out, $err.
setup() {
  case_dir=$(mktemp -d "$work/case.XXXXXX") || exit 1
  root=$case_dir/plugins/flow
  launcher=$root/bin/flow-tools
  mkdir -p "$root/bin" "$case_dir/home" "$case_dir/cache" "$case_dir/release" "$case_dir/shim"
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
  cat >"$case_dir/release/$asset" <<EOF
#!/bin/sh
[ -n "\${RAN_MARKER:-}" ] && : >"\$RAN_MARKER"
printf 'binary:'
for arg in "\$@"; do printf '[%s]' "\$arg"; done
printf '\n'
printf 'launcher=%s\n' "\$FLOW_TOOLS_LAUNCHER"
[ -n "\${STUB_STDIN:-}" ] && cat
exit "\${STUB_EXIT:-0}"
EOF
  cache_home=$case_dir/cache
  release=$case_dir/release
  shim=$case_dir/shim
  out=$case_dir/out
  err=$case_dir/err
  rm -f "$root/tools.lock"
}

# write_lock <ported> [<version>] [<sha256 for this platform>]
write_lock() {
  {
    printf '# written by the test\n'
    printf 'version=%s\n' "${2-1.2.3}"
    printf 'ported=%s\n' "$1"
    for p in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
      if [ "$p" = "$os-$arch" ]; then
        printf 'sha256.%s=%s\n' "$p" "${3-$(sha256 "$release/$asset")}"
      else
        printf 'sha256.%s=%s\n' "$p" 0000000000000000000000000000000000000000000000000000000000000000
      fi
    done
  } >"$root/tools.lock"
}

cached_dir() { printf '%s\n' "$cache_home/zoolutions-claude-plugins/flow-tools/$1"; }

# run <env assignments...> -- <args...>: runs the launcher with HOME,
# XDG_CACHE_HOME, PATH and FLOW_TOOLS_RELEASE_URL set for the case.
run() {
  assigns=
  while [ $# -gt 0 ] && [ "$1" != -- ]; do
    assigns="$assigns
$1"
    shift
  done
  [ "${1-}" = -- ] && shift
  (
    HOME=$case_dir/home XDG_CACHE_HOME=$cache_home FLOW_TOOLS_RELEASE_URL=file://$release
    export HOME XDG_CACHE_HOME FLOW_TOOLS_RELEASE_URL
    unset FLOW_TOOLS_DEV FLOW_TOOLS_NO_DOWNLOAD FLOW_TOOLS_LAUNCHER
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

t_cold_cache_downloads_then_hot_path() {
  setup
  write_lock "budget"
  printf 'in\n' >"$case_dir/stdin"
  STDIN_FILE=$case_dir/stdin run STUB_STDIN=1 STUB_EXIT=4 -- budget "a b" ""
  check "exit 4" is "$status" 4
  check "binary ran with the tool name" has "$out" "binary:[budget][a b][]"
  check "stdin" has "$out" "in"
  check "binary cached" test -x "$(cached_dir 1.2.3)/$asset"
  check "no temp files" no_temp_files
  rm -rf "$release"
  run -- budget again
  check "hot path exit 0" is "$status" 0
  check "hot path runs the cached binary" has "$out" "binary:[budget][again]"
  check "hot path quiet" empty "$err"
  result "cold cache downloads, verifies and runs; the warm cache needs no release"
}

t_wrong_sha_never_runs_the_download() {
  setup
  write_lock "budget" 1.2.3 "$(printf '%064d' 0 | tr 0 a)"
  run RAN_MARKER="$case_dir/ran" -- budget x
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "tamper warning" has "$err" "may have been tampered with"
  check "downloaded file never executed" test ! -e "$case_dir/ran"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)/$asset"
  check "no temp files" no_temp_files
  result "a wrong sha256 deletes the download unrun, warns and runs Ruby"
}

t_missing_asset_falls_back_naming_the_url() {
  setup
  write_lock "budget"
  rm -f "$release/$asset"
  run -- budget x
  check "exit 0" is "$status" 0
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "names the url" has "$err" "file://$release/$asset"
  check "not reported as tampering (curl 8.14 with --retry exits 0 on a failure)" lacks "$err" "tampered"
  check "no temp files" no_temp_files
  result "a missing asset falls back to Ruby and names the URL"
}

t_missing_asset_without_ruby_script_exits_69() {
  setup
  write_lock "budget"
  rm -f "$release/$asset" "$root/skills/follow-through/budget.rb"
  run -- budget x
  check "exit 69" is "$status" 69
  check "names the url" has "$err" "file://$release/$asset"
  check "names the cache dir" has "$err" "$(cached_dir 1.2.3)"
  check "names the hosts" has "$err" "github.com"
  check "says how to prime" has "$err" "shasum -a 256"
  check "not reported as tampering" lacks "$err" "tampered"
  check "no temp files" no_temp_files
  result "no binary and no Ruby script exits 69 with what to allow"
}

t_no_download_env() {
  setup
  write_lock "budget"
  run FLOW_TOOLS_NO_DOWNLOAD=1 -- budget x
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)"
  check "says why" has "$err" "FLOW_TOOLS_NO_DOWNLOAD"
  result "FLOW_TOOLS_NO_DOWNLOAD=1 never downloads"
}

t_unwritable_cache() {
  if [ "$(id -u)" = 0 ]; then
    skipped "a ported tool with an unwritable cache runs its Ruby script and exits 0" "root writes anywhere"
    return
  fi
  setup
  write_lock "budget"
  chmod 555 "$cache_home"
  run -- budget x
  chmod 755 "$cache_home"
  check "exit 0" is "$status" 0
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "names the cache" has "$err" "$cache_home"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)"
  result "a ported tool with an unwritable cache runs its Ruby script and exits 0"
}

t_concurrent_cold_launches() {
  setup
  write_lock "budget"
  pids=
  i=1
  while [ $i -le 8 ]; do
    (
      HOME=$case_dir/home XDG_CACHE_HOME=$cache_home FLOW_TOOLS_RELEASE_URL=file://$release
      export HOME XDG_CACHE_HOME FLOW_TOOLS_RELEASE_URL
      exec env PATH="$shim:$PATH" "$launcher" budget "$i"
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
  check "one file in the version dir" is "$(ls -A "$(cached_dir 1.2.3)")" "$asset"
  check "no temp files" no_temp_files
  result "8 concurrent cold launches all run the verified binary and leave one file"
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
  check "binary via chained link" has "$out" "binary:[budget][z]"
  check "binary sees the resolved path" has "$out" "launcher=$launcher"
  result "a symlinked launcher finds its root and exports its resolved path"
}

t_launcher_env_direct() {
  setup
  write_lock ""
  run FLOW_TOOLS_LAUNCHER=/somewhere/else -- rigor
  check "resolved path wins over the environment" has "$out" "launcher=$launcher"
  result "FLOW_TOOLS_LAUNCHER is the launcher's own resolved path"
}

t_relative_invocation() {
  setup
  write_lock ""
  (cd "$root/bin" && exec env HOME="$case_dir/home" PATH="$shim:$PATH" sh flow-tools budget r) >"$out" 2>"$err"
  status=$?
  check "ruby ran" has "$out" "ruby-fallback:budget:[r]"
  check "launcher absolute" has "$out" "launcher=$launcher"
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
  done
  result "-h, --help and help print usage and exit 0"
}

t_unsupported_platform_runs_ruby() {
  setup
  write_lock "budget"
  printf '#!/bin/sh\nprintf "Plan9 mips\\n"\n' >"$shim/uname"
  chmod 755 "$shim/uname"
  run -- budget p
  check "ruby ran" has "$out" "ruby-fallback:budget:[p]"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)"
  result "an unsupported platform runs Ruby"
}

t_empty_or_missing_lock_runs_ruby() {
  setup
  run -- budget m
  check "missing lock: ruby" has "$out" "ruby-fallback:budget:[m]"
  : >"$root/tools.lock"
  run -- budget e
  check "empty lock: ruby" has "$out" "ruby-fallback:budget:[e]"
  write_lock "budget" ""
  run -- budget v
  check "empty version: ruby" has "$out" "ruby-fallback:budget:[v]"
  write_lock "budget" 1.2.3 ""
  run -- budget s
  check "empty sha: ruby" has "$out" "ruby-fallback:budget:[s]"
  check "never downloaded" test ! -e "$(cached_dir 1.2.3)"
  result "a missing or empty lock, version or sha256 means not ported"
}

# Whatever the shipped lock ports (nothing before the cut-over, all six after
# its bump PR): a ported tool goes to the pinned binary, here refused a
# download so the case needs no network, and any other runs Ruby quietly.
t_shipped_lock_runs_what_it_ports() {
  setup
  cp "$repo/plugins/flow/tools.lock" "$root/tools.lock"
  ported=$(sed -n 's/^ported=//p' "$root/tools.lock" | tail -n 1)
  for tool in $ported; do
    check "$tool is a flow tool" has_word "$tools" "$tool"
  done
  for tool in $tools; do
    if has_word "$ported" "$tool"; then
      run FLOW_TOOLS_NO_DOWNLOAD=1 -- "$tool" q
      check "$tool goes to the pinned binary" has "$err" "no $tool binary (FLOW_TOOLS_NO_DOWNLOAD=1)"
    else
      run -- "$tool" q
      check "$tool runs Ruby quietly" empty "$err"
    fi
    check "$tool: Ruby ran (no binary here)" has "$out" "ruby-fallback:$tool:[q]"
    check "$tool: exit 0" is "$status" 0
  done
  result "the shipped tools.lock: a tool it ports goes to the pinned binary, any other runs Ruby"
}

t_invalid_lock_values_run_ruby() {
  setup
  write_lock "budget" "../../etc"
  run -- budget i
  check "bad version: ruby" has "$out" "ruby-fallback:budget:[i]"
  check "bad version: warned" has "$err" "tools.lock"
  write_lock "budget" 1.2.3 "not-a-sha"
  run -- budget j
  check "bad sha: ruby" has "$out" "ruby-fallback:budget:[j]"
  check "bad sha: warned" has "$err" "tools.lock"
  check "never downloaded" test ! -e "$(cached_dir 1.2.3)"
  result "an invalid version or sha256 in the lock runs Ruby with a warning"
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
  (exec env HOME="$case_dir/home" PATH="$minbin" "$launcher" budget x) >"$out" 2>"$err"
  status=$?
  check "exit 127" is "$status" 127
  check "names the tool" has "$err" "budget"
  check "names ruby" has "$err" "ruby"
  result "no ruby on PATH exits 127 naming the tool"
}

t_no_home_runs_ruby() {
  setup
  write_lock "budget"
  (
    unset HOME XDG_CACHE_HOME
    exec env FLOW_TOOLS_RELEASE_URL="file://$release" PATH="$shim:$PATH" "$launcher" budget h
  ) >"$out" 2>"$err"
  status=$?
  check "ruby ran" has "$out" "ruby-fallback:budget:[h]"
  check "says why" has "$err" "cache"
  result "no HOME and no XDG_CACHE_HOME falls back to Ruby"
}

t_relative_xdg_cache_home_is_ignored() {
  setup
  write_lock "budget"
  (
    cd "$case_dir" || exit 1
    exec env HOME="$case_dir/home" XDG_CACHE_HOME=relative FLOW_TOOLS_RELEASE_URL="file://$release" \
      PATH="$shim:$PATH" "$launcher" budget r
  ) >"$out" 2>"$err"
  status=$?
  check "binary ran" has "$out" "binary:[budget][r]"
  check "cached under HOME" test -x "$case_dir/home/.cache/zoolutions-claude-plugins/flow-tools/1.2.3/$asset"
  check "nothing relative" test ! -e "$case_dir/relative"
  result "a relative XDG_CACHE_HOME is ignored, as the XDG spec says"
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
  (exec env HOME="$case_dir/home" PATH="$minbin" FLOW_TOOLS_DEV=1 "$launcher" budget x) >"$out" 2>"$err"
  status=$?
  check "exit 1" is "$status" 1
  check "names go" has "$err" "needs go on PATH"
  result "FLOW_TOOLS_DEV=1 without go exits 1"
}

t_cdpath_does_not_move_the_root() {
  setup
  write_lock ""
  mkdir -p "$case_dir/elsewhere/plugins/flow/bin"
  (
    cd "$case_dir" || exit 1
    # sh gets the relative path as given, so $0 is relative.
    exec env CDPATH="$case_dir/elsewhere" HOME="$case_dir/home" PATH="$shim:$PATH" \
      sh plugins/flow/bin/flow-tools budget c
  ) >"$out" 2>"$err"
  status=$?
  check "exit 0" is "$status" 0
  check "ruby ran from the right root" has "$out" "ruby-fallback:budget:[c]"
  check "launcher is the real path" has "$out" "launcher=$launcher"
  result "an exported CDPATH does not move the plugin root"
}

t_a_failing_hasher_is_not_tampering() {
  setup
  write_lock "budget"
  printf '#!/bin/sh\nexit 1\n' >"$shim/shasum"
  printf '#!/bin/sh\nexit 1\n' >"$shim/sha256sum"
  chmod 755 "$shim/shasum" "$shim/sha256sum"
  run RAN_MARKER="$case_dir/ran" -- budget x
  check "ruby ran" has "$out" "ruby-fallback:budget:[x]"
  check "says the hash could not be computed" has "$err" "could not compute"
  check "not reported as tampering" lacks "$err" "tampered"
  check "download never executed" test ! -e "$case_dir/ran"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)/$asset"
  check "no temp files" no_temp_files
  result "a hasher that fails runs Ruby without a tamper warning"
}

# A shim that signals it started, then blocks until the test releases it:
# the launcher is killed while the shim is surely still running.
blocking_shim() { # blocking_shim <path> <exit code> [<file the shim writes from its -o arg>]
  cat >"$1" <<EOF2
#!/bin/sh
while [ \$# -gt 1 ]; do
  case \$1 in -o) out=\$2 ;; esac
  shift
done
[ -n "\${out:-}" ] && printf 'partial' >"\$out"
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

t_a_signal_during_download_leaves_no_temp_file() {
  setup
  write_lock "budget"
  blocking_shim "$shim/curl" 28
  (
    exec env HOME="$case_dir/home" XDG_CACHE_HOME="$cache_home" FLOW_TOOLS_RELEASE_URL="file://$release" \
      PATH="$shim:$PATH" "$launcher" budget x
  ) >"$out" 2>"$err" &
  term_when_started $!
  check "the shim started" test -e "$case_dir/shim-started"
  check "exit 143" is "$status" 143
  check "ruby did not run" lacks "$out" "ruby-fallback"
  check "no temp files" no_temp_files
  result "TERM during a download exits 143 and leaves no temp file"
}

t_a_signal_during_a_dev_build_leaves_no_build_dir() {
  setup
  mkdir -p "$case_dir/tools"
  : >"$case_dir/tools/go.mod"
  blocking_shim "$shim/go" 1
  (
    exec env HOME="$case_dir/home" XDG_CACHE_HOME="$cache_home" FLOW_TOOLS_DEV=1 \
      PATH="$shim:$PATH" "$launcher" budget x
  ) >"$out" 2>"$err" &
  term_when_started $!
  check "the shim started" test -e "$case_dir/shim-started"
  check "exit 143" is "$status" 143
  check "no build dir left" no_temp_files
  result "TERM during a FLOW_TOOLS_DEV build exits 143 and leaves no build directory"
}

# --version is always ported: the binary answers it, and Ruby has no equivalent.
t_version_with_no_release_pinned_exits_1() {
  setup
  # An unpinned lock of its own: the shipped one pins a release once one is cut.
  write_lock "" "" ""
  run -- --version
  check "exit 1" is "$status" 1
  check "says so" has "$err" "flow-tools: no release pinned"
  check "nothing on stdout" empty "$out"
  rm -f "$root/tools.lock"
  run -- --version
  check "missing lock: exit 1" is "$status" 1
  check "missing lock: says so" has "$err" "no release pinned"
  write_lock "" 1.2.3 ""
  run -- --version
  check "no hash for this platform: exit 1" is "$status" 1
  check "no hash: says so" has "$err" "no release pinned"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  check "never downloaded" test ! -e "$(cached_dir 1.2.3)"
  result "--version with no release pinned exits 1 and runs no Ruby"
}

t_version_downloads_verifies_and_runs_the_pinned_binary() {
  setup
  write_lock ""
  run -- --version
  check "exit 0" is "$status" 0
  check "the binary answered" has "$out" "binary:[--version]"
  check "cached" test -x "$(cached_dir 1.2.3)/$asset"
  check "no temp files" no_temp_files
  rm -rf "$release"
  run FLOW_TOOLS_NO_DOWNLOAD=1 -- --version
  check "warm cache, no download: exit 0" is "$status" 0
  check "warm cache answered" has "$out" "binary:[--version]"
  check "warm cache quiet" empty "$err"
  result "--version downloads, verifies and runs the pinned binary though no tool is ported"
}

t_version_wrong_sha_never_runs_the_download() {
  setup
  write_lock "" 1.2.3 "$(printf '%064d' 0 | tr 0 a)"
  run RAN_MARKER="$case_dir/ran" -- --version
  check "exit 69" is "$status" 69
  check "tamper warning" has "$err" "may have been tampered with"
  check "names the binary, not a Ruby script" lacks "$err" "Ruby script"
  check "no access to allow: the bytes are wrong" lacks "$err" "Allow these"
  check "downloaded file never executed" test ! -e "$case_dir/ran"
  check "nothing cached" test ! -e "$(cached_dir 1.2.3)/$asset"
  check "no temp files" no_temp_files
  check "ruby never ran" lacks "$out" "ruby-fallback"
  result "--version refuses a binary whose sha256 differs and leaves nothing cached"
}

t_version_without_a_binary_says_what_to_allow() {
  setup
  write_lock ""
  run FLOW_TOOLS_NO_DOWNLOAD=1 -- --version
  check "exit 69" is "$status" 69
  check "says why" has "$err" "FLOW_TOOLS_NO_DOWNLOAD"
  check "names the url" has "$err" "file://$release/$asset"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  result "--version with no binary and no download exits 69 with what to allow"
}

t_version_never_runs_ruby_on_a_bad_lock_or_platform() {
  setup
  write_lock "" "../../etc"
  run -- --version
  check "bad version: exit 1" is "$status" 1
  check "bad version: names the lock" has "$err" "tools.lock"
  check "bad version: no Ruby promised" lacks "$err" "Ruby"
  write_lock "" 1.2.3 "not-a-sha"
  run -- --version
  check "bad sha: exit 1" is "$status" 1
  check "bad sha: no Ruby promised" lacks "$err" "Ruby"
  write_lock ""
  printf '#!/bin/sh\nprintf "Plan9 mips\\n"\n' >"$shim/uname"
  chmod 755 "$shim/uname"
  run -- --version
  check "unsupported platform: exit 1" is "$status" 1
  check "unsupported platform: says so" has "$err" "Plan9 mips"
  check "ruby never ran" lacks "$out" "ruby-fallback"
  result "--version exits 1 on an invalid lock or an unsupported platform"
}

for t in \
  t_ruby_fallback_passes_everything_through t_every_tool_maps_to_its_script \
  t_cold_cache_downloads_then_hot_path t_wrong_sha_never_runs_the_download \
  t_missing_asset_falls_back_naming_the_url t_missing_asset_without_ruby_script_exits_69 \
  t_no_download_env t_unwritable_cache t_concurrent_cold_launches \
  t_symlinks_resolve_to_the_plugin_root t_launcher_env_direct t_relative_invocation \
  t_unknown_tool_exits_2 t_no_argument_exits_2 t_help_forms_exit_0 \
  t_unsupported_platform_runs_ruby t_empty_or_missing_lock_runs_ruby t_shipped_lock_runs_what_it_ports \
  t_invalid_lock_values_run_ruby t_last_duplicate_key_wins t_only_listed_tools_are_ported \
  t_no_ruby_exits_127 t_no_home_runs_ruby t_relative_xdg_cache_home_is_ignored \
  t_dev_builds_and_runs_go t_dev_without_tools_dir t_dev_without_go \
  t_cdpath_does_not_move_the_root t_a_failing_hasher_is_not_tampering \
  t_a_signal_during_download_leaves_no_temp_file t_a_signal_during_a_dev_build_leaves_no_build_dir \
  t_version_with_no_release_pinned_exits_1 t_version_downloads_verifies_and_runs_the_pinned_binary \
  t_version_wrong_sha_never_runs_the_download t_version_without_a_binary_says_what_to_allow \
  t_version_never_runs_ruby_on_a_bad_lock_or_platform; do
  "$t"
done

printf '# %d passed, %d failed, %d skipped\n' "$pass" "$fail" "$skip"
[ "$fail" -eq 0 ] && [ "$pass" -gt 0 ]
