// Package machine is plugins/machine/skills/reap/machine.rb in Go: the
// commands report, reap, govern, status, run and log, with the same seams
// (a process table, signals, a command runner, a clock) and the same
// output. Stdout, exit codes, governed.json and load.jsonl are byte for
// byte the Ruby script's; tools/parity/machine.sh checks it.
//
// Ruby behaviour it reproduces on purpose: ASCII-only whitespace (\s and
// split, so \v separates and a no-break space does not), String#to_i and
// #to_f leniency, Float#to_s and #round, Array#sum's compensated addition,
// the json gem's string escapes and its acceptance of /* */ and //
// comments, and OptionParser (abbreviations, --help, --version, the
// completion options, the Integer, Float and Array acceptors).
//
// Exit codes that differ from machine.rb, on purpose:
//   - The binary answers --version, --tools and -h/--help/help before the
//     first command, exit 0, as every tools binary does (cli.Dispatch);
//     machine.rb takes them as an unknown command, exit 2.
//   - `--version=PKG` looks up a Ruby constant in machine.rb:
//     `--version=JSON` prints the json gem's version and `--version=Machine`
//     "Machine version unknown", both exit 0. The binary has no such
//     constants, so every package is "no version found in package PKG",
//     exit 1, as Ruby says for a name that is not a constant.
//   - A failure Ruby would raise past main (a governed.json that cannot be
//     written) prints `machine: <error>` and exits 1, as Ruby's uncaught
//     exception does, without its backtrace. A failed wait in `run` (not
//     the command's exit) also ends the command's process group first;
//     machine.rb leaves it running.
//
// Other differences, outside the parity bar (issue #73's out of scope):
//   - `log` keeps ps's order among processes with equal CPU and RSS; Ruby's
//     sort_by leaves that order to qsort.
//   - Invalid UTF-8 in a process's command line: Ruby raises in report and
//     reap (exit 1) and status prints nothing; the binary reports the bytes.
//   - With $HOME unset, the static binary finds the home directory in
//     /etc/passwd (or, on macOS, the directory service); Ruby's getpwuid
//     also asks NSS sources such as LDAP on Linux.
//   - `report --json` with nothing to report prints `[]`, as Ruby 3.4's json
//     does; /usr/bin/ruby 2.6's json 2.1 prints "[\n\n]".
package machine
