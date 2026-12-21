// Package worktrees is worktrees.rb (`flow-tools worktrees`): every worktree
// of a repository, and with --all every clone under a root, classified by
// state: what is safe to remove, and why the rest is kept. The rule is
// plugins/flow/CHECKOUTS.md → Worktree lifecycle; the verdicts, their order,
// the reason strings and the JSON keys are the script's, read by the
// skills' sweeps.
//
// It is read-only. It runs git worktree list, status, log, merge-base,
// cherry, diff, patch-id, ls-files, rev-parse, remote get-url and
// symbolic-ref, du, gh pr list, and lsof (macOS) or /proc (Linux), and
// prints the removal commands without running one.
//
// The port matches the script's stdout and exit code; it differs here:
//   - stderr: messages start with "flow-tools worktrees:" and the usage
//     names flow-tools; where Ruby ends with a backtrace (a "~user" or a HOME
//     that is not absolute, a removed working directory, a gh answer of an
//     unexpected shape, a launcher and a main checkout of incompatible
//     encodings) the port prints one line. Both exit 1.
//   - With FLOW_TOOLS_LAUNCHER unset or empty, the prune line names
//     `flow-tools`, where the script names its own plugin's launcher.
//   - A pid or a size past 2^63 saturates, where Ruby makes a Bignum.
//   - --help prints OptionParser's banner as Ruby 3.4's bundled optparse
//     writes it, "Usage: worktrees [options]"; optparse 0.7 and later,
//     installed as a gem, strip only executable extensions and print
//     "worktrees.rb".
//   - A directory that cannot be opened is resolved by name on macOS and
//     only its folder asked of the kernel, so its own name keeps the case it
//     was asked in, where realpath(3) gives the stored case.
package worktrees
