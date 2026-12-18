#!/bin/sh
# The binary, started through the dispatcher, is named `machine <command>` in
# ps (issue #23): `sh test/machine_procname_test.sh`. Up to 50 times, start
# `machine-tools status` and read its command line from ps while it runs
# (tens of milliseconds: it runs ps and lsof itself). Read-only: status
# signals nothing and writes nothing.

unset CDPATH
here=$(cd -P -- "$(dirname -- "$0")" && pwd -P) || exit 1
dispatcher=$(dirname -- "$here")/plugins/machine/bin/machine-tools

tries=0
while [ "$tries" -lt 50 ]; do
  tries=$((tries + 1))
  "$dispatcher" status >/dev/null 2>&1 &
  pid=$!
  seen=
  i=0
  while [ "$i" -lt 20 ]; do
    i=$((i + 1))
    title=$(ps -o command= -p "$pid" 2>/dev/null) || break
    case $title in
      "machine status"*)
        seen=$title
        break
        ;;
    esac
  done
  kill "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  if [ -n "$seen" ]; then
    echo "$seen"
    exit 0
  fi
done
echo "machine procname: no attempt of 50 saw \`machine status\` in ps" >&2
exit 1
