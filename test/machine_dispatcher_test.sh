#!/bin/sh
# Tests for plugins/machine/bin/machine-tools, in POSIX sh:
# `sh test/machine_dispatcher_test.sh` (dash on Linux, bash 3.2 in POSIX mode
# on macOS). Each case copies the dispatcher beside four stub binaries that
# print their own name and arguments, and answers `uname -s` / `uname -m`
# from a stub on PATH.

unset CDPATH UNAME_S UNAME_M
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
dispatcher=$(dirname -- "$here")/plugins/machine/bin/machine-tools

work=$(mktemp -d) || exit 1
work=$(cd -P -- "$work" && pwd -P)
trap 'rm -rf "$work"' EXIT
pass=0
fail=0

mkdir -p "$work/bin" "$work/stub"
cp "$dispatcher" "$work/bin/machine-tools" && chmod 755 "$work/bin/machine-tools"
for target in darwin-arm64 darwin-amd64 linux-arm64 linux-amd64; do
  # shellcheck disable=SC2016 # the stub expands "$@" itself
  printf '#!/bin/sh\nprintf "%%s" %s; for a in "$@"; do printf " [%%s]" "$a"; done; echo; exit 7\n' "$target" \
    >"$work/bin/machine-tools-$target"
  chmod 755 "$work/bin/machine-tools-$target"
done
cat >"$work/stub/uname" <<'STUB'
#!/bin/sh
case $1 in
  -s) echo "$UNAME_S" ;;
  -m) echo "$UNAME_M" ;;
  *) exit 1 ;;
esac
STUB
chmod 755 "$work/stub/uname"

# check <uname -s> <uname -m> <expected stdout> <expected stderr> <expected exit>
check() {
  out=$(UNAME_S=$1 UNAME_M=$2 PATH="$work/stub:$PATH" "$work/bin/machine-tools" status "two words" 2>"$work/err")
  code=$?
  err=$(cat "$work/err")
  if [ "$out" = "$3" ] && [ "$err" = "$4" ] && [ "$code" -eq "$5" ]; then
    pass=$((pass + 1))
  else
    fail=$((fail + 1))
    printf 'FAIL %s/%s: exit %s, stdout [%s], stderr [%s]; want exit %s, [%s], [%s]\n' \
      "$1" "$2" "$code" "$out" "$err" "$5" "$3" "$4"
  fi
}

check Darwin arm64 "darwin-arm64 [status] [two words]" "" 7
check Darwin x86_64 "darwin-amd64 [status] [two words]" "" 7
check Linux aarch64 "linux-arm64 [status] [two words]" "" 7
check Linux x86_64 "linux-amd64 [status] [two words]" "" 7
check Linux arm64 "linux-arm64 [status] [two words]" "" 7
check Linux amd64 "linux-amd64 [status] [two words]" "" 7
check FreeBSD amd64 "" "machine-tools: unsupported platform FreeBSD/amd64" 1
check Linux riscv64 "" "machine-tools: unsupported platform linux/riscv64" 1

# By name from PATH, as the plugin's bin/ is on a session's PATH.
out=$(UNAME_S=Linux UNAME_M=x86_64 PATH="$work/stub:$work/bin:$PATH" machine-tools report)
if [ "$out" = "linux-amd64 [report]" ]; then pass=$((pass + 1)); else
  fail=$((fail + 1))
  printf 'FAIL on PATH: [%s]\n' "$out"
fi

# Run from its own directory as `sh machine-tools`.
out=$(cd "$work/bin" && UNAME_S=Darwin UNAME_M=arm64 PATH="$work/stub:$PATH" sh machine-tools log)
if [ "$out" = "darwin-arm64 [log]" ]; then pass=$((pass + 1)); else
  fail=$((fail + 1))
  printf 'FAIL from its directory: [%s]\n' "$out"
fi

echo "machine dispatcher: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
