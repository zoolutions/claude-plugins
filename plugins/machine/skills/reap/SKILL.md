---
name: reap
description: Find the processes agent sessions left behind on this machine — orphaned scripts in a scratchpad or worktree, Claude wait loops polling for a condition that can no longer come true, test runners and dev servers in a removed worktree, claude processes with no terminal, sessions idle for days — explain each, and kill what the user confirms. Also demotes running test suites to background priority. Use when the machine is slow or hot, load is high, the SessionStart line says `/machine:reap`, or before a long unattended run.
argument-hint: "[--kill]"
allowed-tools: Bash(*), Read
---

# /machine:reap — $ARGUMENTS

`machine-tools`, a Go binary in the plugin's `bin/`, reads `ps` and, for the few processes
whose class depends on it, their working directory (`lsof` on macOS, `/proc` on Linux). It never
touches this session's own ancestors, PID 1's system daemons, or anything another user owns.

## Run it

`machine-tools <command>` (on `PATH` while the plugin is enabled; `<this skill's base directory>/../../bin/machine-tools` is the same file):

| Command | Does |
|---|---|
| `report [--json] [--older-than AGE]` | One line per finding: class, pid, age, working directory, command |
| `reap --auto [--dry-run]` | Kills the auto classes only (`orphan`, `stale-wait`, `runaway`) |
| `reap --auto --notify` | The same, then a desktop notification (`osascript` on macOS, `notify-send` on Linux) when it killed something or something is left: the scheduled job's form |
| `reap --kill <class>… [--dry-run]` | Kills the named classes |
| `govern [--dry-run]` | Moves running test processes to background QoS, once each |
| `run [--timeout DUR] [--max-mem SIZE] -- <command> [args…]` | Runs the command in a process group of its own and kills whatever is left in the group when it exits; see below |
| `log [--cpu PERCENT] [--keep MB]` | One load sample; appends a line to `load.jsonl` only when the machine is busy: the scheduled job's form |
| `log --show [--since DUR]` | Summarises the log: busy samples per hour, the commands most often on top |
| `status` | One line when there is something (`load 28/12 · 2 auto-reapable, 3 to review · /machine:reap`), nothing otherwise; always exits 0 |

A kill is SIGTERM to the process group (only when every process in the group is a target or a
target's child; otherwise the pid alone), then SIGKILL after 5 s for survivors. `AGE` is seconds or
`30m`, `6h`, `2d`; `--older-than` replaces every class's age threshold, so `--older-than 0` also
selects a live session's wait loop that started a minute ago. Never pair it with a real `reap`.

## Running a command with a leash

`run` is for a command that may start something that outlives it (a recursive `grep`, a dev server,
a test run): `machine-tools run --timeout 10m -- <command> [args…]` (the binary as in Run it). Everything after `--` is
the command. It runs in a process group of its own; when it exits, any process still left in the
group is killed (SIGTERM, SIGKILL after 5 s). Its exit code is the command's own (128+signal when
signalled), with four of its own:

| Code | Means |
|---|---|
| 124 | `--timeout DUR` passed (default `1h`, `0` for none): the group was killed |
| 125 | `--max-mem SIZE` (`512M`, `8G`; default none): the group's summed memory passed it, checked every 3 s: the group was killed |
| 126 | the command was found but cannot be executed (no permission, a directory) |
| 127 | the command could not be found or started |

SIGINT, SIGTERM and SIGHUP sent to `run` go on to the group. SIGKILL cannot be caught: if `run` is
killed that way, the command keeps running. The command's stdin is `/dev/null` when `run`'s is a
terminal (a background group that reads it would stop), so `run` is not for interactive commands. A process that starts its own session or
group (`setsid`, a daemon) leaves the group and is not covered. Its title in `ps` is `machine run`.

## The load log

`log` takes one sample in well under 2 s (no `top`): CPU use, available memory, memory pressure
(macOS), the load average. When CPU is above `--cpu` (default 85), memory pressure is `warn` or
`critical`, or less than 10% of memory is available, it appends one JSON line to
`$XDG_STATE_HOME/machine/load.jsonl` (default `~/.local/state/machine/`): the time (UTC), the
readings, and the top 10 processes by CPU with pid, %cpu, rss, elapsed time, command and working
directory. Otherwise it writes nothing. Past `--keep` MB (default 5) the file becomes `load.jsonl.1`.
`log --show` answers "what keeps the machine busy": samples per hour and the normalised commands
(executable plus first argument) that most often topped the list, for the last `--since` (default 24 h).
Use it when the user asks why the machine is slow and `report` finds nothing.

## The classes

| Class | Rule | Auto |
|---|---|---|
| `orphan` | parent is PID 1 (or a Linux session's `systemd --user`), older than 1 h, working directory in a Claude scratchpad (`/tmp/claude-<uid>/` or `$TMPDIR/claude-<uid>/`) or an agent worktree (`/.claude/worktrees/`); never a session manager, agent or data store (tmux, screen, ssh-agent, redis-server, postgres, …) | yes |
| `stale-wait` | a Claude Bash wrapper (`shell-snapshots/snapshot-`) whose command runs `until `, `while ` or `sleep `, older than 6 h | yes |
| `runaway` | a one-shot read-only tool (`grep`, `egrep`, `fgrep`, `rg`, `ag`, `ack`, `du`, `wc`, `cat`, `sort` without `-o`, `find` without `-delete`/`-exec`/`-execdir`/`-ok`/`-okdir`/`-fprint*`/`-fls`, `ls -R`) older than 30 min with a `claude` process among its ancestors | yes |
| `gone-worktree` | a test runner, browser or dev server whose working directory no longer exists | report |
| `headless-claude` | a `claude` CLI with no terminal, older than 1 h, not under a live app or IDE | report |
| `idle-session` | a `claude` CLI with a terminal, older than 2 days — age only, it may be in use | report |

Why `runaway` is auto: an agent's tool call is cut off after minutes, so a read-only tool that has
run for 30 min under a `claude` process outlived the call that started it. It only reads, so killing
it loses nothing, and the command can be run again. A writer (`find -delete`, `sort -o`) or a tool
with no `claude` above it (a person's own shell) is never matched.

A runner is a process that runs the pattern (`rspec`, `bundle exec rspec`, `python -m pytest`,
`node …/.bin/jest`), never one that merely names it in an argument (`tail -f log/rspec.log`,
`claude -p "fix the rspec failures"`).

## The pass

1. `report`. Nothing → say so and stop.
2. Explain each group in a line: what it is, why it is (or is not) safe to kill — an orphan's script
   has no session left to read its output; a stale wait polls for a state that has already passed;
   an `idle-session` is judged by age alone and may be a session in use or one the user means to come back to, a `headless-claude` may be a
   scheduled or remote-control run.
3. `reap --auto --dry-run`, then `reap --auto`: the auto classes need no confirmation.
4. A report-only class is killed only after the user confirms it, group by group or pid by pid
   (`--kill <class>`; one pid: `kill -TERM <pid>`). Without `--kill` in the arguments, list them and
   stop. Never kill a process this skill did not classify.
5. `govern --dry-run` when a suite is running; `govern` demotes it (`taskpolicy -b` on macOS,
   `renice 10` + `ionice -c3` on Linux). A demoted suite that trips its own timeouts is put back with
   `taskpolicy -B -p <pid>` (macOS). On Linux nice and I/O class are per thread, so restore every
   thread, from one listing of `/proc/<pid>/task`: `sudo renice 0 -p <those tids>`, then
   `ionice -c2 -n 4 -p <tid>` for each of them (`renice 0` without `-n`: BusyBox reads `-n` as an increment). On both, do the same for each
   worker it forked while demoted: `/proc/<pid>/task` lists threads, not children. `sudo` needs a
   password an agent has no terminal for: give the user that command to run.
   An `exempt` line is a run `govern` leaves alone on purpose (`govern_exempt` or
   `--machine-normal-qos`). It is not demoted from then on, but one demoted before it became exempt
   stays demoted: put it back as above before it measures. On Linux `ps -L -o tid=,ni= -p <pid>` shows
   10 for a demoted thread, but `govern` does not record the value it replaced: a run started at
   nice 10 looks the same, and one started at 5 goes back to 0. Restore a run you know started at 0,
   and ask the user about any other. On macOS `taskpolicy -B` on a process that was never demoted
   changes nothing.

The schedule (`govern` and `log` every 60 s, `reap --auto --notify` every 30 min) and the SessionStart `status`
line are wired per machine, not by this plugin: see the plugin's README. Every run is named
`machine <command>` in `ps`.
