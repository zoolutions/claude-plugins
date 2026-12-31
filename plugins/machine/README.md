# machine

Care for the machine agents run on. Agent sessions leave processes behind — an orphaned script at a
full core for days, wait loops polling for a state that already passed, test runners in a removed
worktree, a recursive `grep` at 100% CPU for hours after its tool call timed out, `claude` processes with no terminal — and several sessions' suites compete with the desktop.
This plugin finds them, kills the safest ones, and keeps test runs at background priority. Sessions
leave git worktrees behind too: it reports them across clones and removes the finished ones.

```bash
claude plugin install machine@zoolutions --scope user
```

Enabled per machine: keep the `"machine@zoolutions": true` that `install --scope user` writes to
`~/.claude/settings.json`, so `/machine:reap` and `/machine:clean` are there in every repository.

| Skill | For |
|---|---|
| `/machine:reap [--kill]` | Report what was left behind, explain each group, reap the auto classes, kill a report-only class only on confirmation; `govern` running suites |
| `/machine:clean [--root DIR]` | Report every worktree, remove the ones whose work is merged, ask about the rest; see [Worktrees](#worktrees) |

The tool is `bin/machine-tools`, a Go binary: a POSIX `sh` dispatcher that `exec`s the binary
committed beside it for this machine, `machine-tools-<os>-<arch>`, for macOS and Linux on arm64 and
amd64. Any other platform is unsupported. The binaries are built from `tools/cmd/machine-tools` in
this repository, and CI fails when a committed one differs from a rebuild. Nothing is downloaded and
nothing else is needed (`worktrees` also runs `git` and `gh`), so a schedule or a hook can call it on a machine that has just booted. While
the plugin is enabled, `bin/` is on `PATH`: `machine-tools <command>`.

| Command | Does |
|---|---|
| `report [--json] [--older-than AGE]` | One line per finding: class, pid, age, working directory, command |
| `reap (--auto \| --kill CLASS...) [--dry-run]` | SIGTERM to the process group, SIGKILL after 5 s; prints what it killed. `--auto`: `orphan`, `stale-wait` and `runaway` only |
| `govern [--dry-run]` | Running test processes to background QoS (`taskpolicy -b`; Linux `renice 10` + `ionice -c3`), once per process; an exempt run is not demoted |
| `run [--timeout DUR] [--max-mem SIZE] -- COMMAND [ARGS...]` | Runs the command in a process group of its own; when it exits, what is left in the group is killed (SIGTERM, SIGKILL after 5 s). `--timeout` (default `1h`, `0` for none) kills the group and exits 124; `--max-mem` (`512M`, `8G`; default none) kills it when the group's summed RSS, checked every 3 s, passes the limit and exits 125; otherwise the command's own exit code (128+signal when signalled). SIGINT, SIGTERM and SIGHUP sent to it go to the group (SIGKILL cannot be caught). A terminal on its stdin is replaced by `/dev/null`: not for interactive commands. Exit 126 when the command cannot be executed, 127 when not found. For a shell tool call that may leave a grandchild running |
| `log [--cpu PERCENT] [--keep MB]` | One load sample: CPU use, available memory, memory pressure (macOS), load average. When CPU is above `--cpu` (default 85), pressure is `warn` or `critical`, or under 10% of memory is available, it appends one JSON line (time in UTC, the readings, the top 10 processes by CPU with pid, %cpu, rss, elapsed time, command and working directory) to `$XDG_STATE_HOME/machine/load.jsonl` (default `~/.local/state/machine/load.jsonl`); otherwise it writes nothing. Past `--keep` MB (default 5) the file moves to `load.jsonl.1` |
| `log --show [--since DUR]` | Busy samples per hour (UTC) and the commands (executable plus first argument) most often on top, with their share; `--since` defaults to 24 h |
| `status` | One line for a SessionStart hook when there is something, nothing otherwise; exit 0, well under 300 ms |
| `worktrees [--size] [--json]`, `worktrees --auto [--dry-run]`, `worktrees --remove TOKEN... [--dry-run]` | Report, and remove, the worktrees of every clone under `--root`; see [Worktrees](#worktrees) |

Classes and their rules: [`skills/reap/SKILL.md`](skills/reap/SKILL.md). Never touched: the calling
process's ancestors, PID 1's system daemons, anything another user owns.

## Worktrees

```
machine-tools worktrees [--root DIR] [--older-than AGE] [--size] [--json]
machine-tools worktrees --auto [--root DIR] [--older-than AGE] [--dry-run]
machine-tools worktrees --remove TOKEN... [--root DIR] [--older-than AGE] [--dry-run]
```

Every worktree of the clones at depth 1-2 under `--root` (default `~/Code`) whose `.git` is a folder
(not one made with `--separate-git-dir`). Without a mode it only
reads. `--auto` removes the `safe` entries; `--remove` removes `ask` entries, named by the token the
report printed and never by path. There is no `--force`, no branch is deleted and
`git worktree prune` is never run. `--size` runs `du`. `--older-than` is how long a `safe` worktree
has been idle (default `1d`, at least `1h`). Exit 0; 1 when anything was refused, failed or could not
be checked, a `--root` that cannot be read included; 2 for a usage error. `/machine:clean` is the guided pass; nothing is ever scheduled.

| Class | Rule, first match | Removed by |
|---|---|---|
| `gone` | the directory is gone, git still has the record | nothing |
| `keep` | uncommitted or untracked files, a stopped operation, a process inside or naming the path, the current directory, locked, made in the last hour, the process list unreadable, edits hidden by skip-worktree, assume-unchanged or a clean filter (other than `lfs`), a nested or bare repository or registered worktree (not in `node_modules` or `vendor/bundle`), the primary checkout links into it, a symlinked path, submodules, a folder not writable, a file or folder not yours, a file with a flag that stops its deletion (macOS), a check that could not finish | nothing |
| `safe` | all of: on a branch; a PR merged into `origin`'s default branch with `HEAD` as its head, and no open PR; idle for `--older-than`; in an automatic folder; no setup undo declared; every ignored file in the list below or equal to the primary checkout's own copy; no agent session with its working directory in the clone; on Linux, PID 1 is `systemd` or `init` | `--auto` |
| `ask` | everything else, with every reason: unpushed, open or closed PR, no merged PR, detached, ignored files of its own, outside the automatic folders, `gh` unavailable (with commits not on the default branch it is then `keep`) | `--remove TOKEN` |

A directory under `.claude/worktrees/` that git does not know is listed as `unregistered`.

`--auto` removes little, on purpose: a repository with a `Worktree setup` line, and a worktree with
a config file that differs from the primary checkout's, built assets or `tmp/` contents beyond
`tmp/cache/`, is always `ask`.

- **Automatic folders:** a clone's `.claude/worktrees/`, the user cache directory, the temp roots, and
  `clean_scratch_roots`.
- **Ignored files deleted unread:** `node_modules/`, `vendor/bundle/`, `DerivedData/`, `coverage/`,
  `.next/`, `tmp/cache/`, `*.log`, `.DS_Store`. A folder that holds a tracked file is source, not one
  of these: `src/coverage/` with code in it has its ignored files listed. Every other ignored file is
  listed on the entry.
- **Tokens** are bound to the path, `HEAD`, branch, reasons and ignored files shown: a change makes
  `--remove` refuse. Give it the same `--root` and `--older-than` as the report.
- **Removal** moves the worktree to `<path>.machine-removing`, checks it again there and then runs
  `git worktree remove`; a change moves it back. So does a removal git refuses that deleted nothing;
  any other is `partially removed`, which names what is left. A tree left
  at that name by an interrupted run is `keep`, with the `git worktree move` command that restores it.
- **Saved commits:** a commit only the worktree named (detached `HEAD`, its reflog,
  `refs/worktree/*`) gets `refs/machine/kept/<sha>` in the clone. List them with
  `git for-each-ref refs/machine/kept`; delete one you do not need with `git update-ref -d <ref>`.
- **It refuses** to remove with `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR` or `GIT_INDEX_FILE` set,
  while another run holds `~/.local/state/machine/clean.lock` (or `$XDG_STATE_HOME`), and anything at
  all after a `git` or `gh` command timed out.
- **Unknown default branch** (`origin/HEAD` unset): `ask`;
  `git remote set-head origin --auto` sets it.
- **Gone records:** pruning one also drops staged work and unreferenced commits held only there. If
  the directory was moved, run `git worktree repair` first.

**Large clones:** a walk stops at 5,000,000 entries or 2 minutes, and what could not be checked is `keep`.
The primary checkout is walked for links, so when it is past the limit every worktree of that clone
is kept. The report itself can take minutes on a machine with many large clones.

What the checks cannot see:

- A session started outside the clone that only reads a worktree for longer than the idle floor. It
  loses a clean, merged checkout, which can be added again.
- A process that holds a file open without having its working directory inside.
- A symlink into a worktree from anywhere but the primary checkout.
- Linux's immutable and append-only attributes (`chattr`, which only root can set): a removal that
  meets one is `partially removed`.
- The contents of the allowlisted folders, apart from registered worktrees there.
- Other users' sessions.

## Configuration

`~/.config/machine/config.json` (or `$XDG_CONFIG_HOME/machine/config.json`) replaces the patterns
`govern` demotes:

```json
{ "govern_patterns": ["rspec", "bin/rails test", "pytest", "jest", "vitest", "playwright", "chrome-headless-shell", "go test", "cargo test", "mix test"] }
```

A pattern matches a process that runs it (`rspec`, `bundle exec rspec`, `python -m pytest`), not one
that names it in an argument (`tail -f log/rspec.log`). `govern` remembers what it demoted in `~/.cache/machine/governed.json` (pid and start time; a reused
pid is demoted again). A suite that runs too slowly in the background to pass its own timeouts goes
back with `taskpolicy -B -p <pid>` (Linux: the undo under "Keeping one run at normal QoS"), or leave its
pattern out of the config. Workers it forked while demoted inherit the demotion: restore each pid.

`clean_scratch_roots` in the same file adds folders where `worktrees --auto` may act: absolute paths
only (`~` is not expanded); `/`, `$HOME`, `--root` and any folder above those are ignored.

```json
{ "clean_scratch_roots": ["/data/scratch"] }
```

### Keeping one run at normal QoS

A timing-sensitive run (a benchmark that measures short sleeps: background QoS coalesces timers, so
`sleep(0.006)` can take 200 ms) opts out without narrowing `govern_patterns` for every other run, in
either of two ways:

- `govern_exempt` in the same `config.json`: patterns matched by the same rule, word for word right
  after the runner, so `"rspec --tag bench"` matches `bundle exec rspec --tag bench` but neither
  `bundle exec rspec spec/x --tag bench` (the words are not next to the runner) nor, for `"bench"`,
  `rspec spec/bench`. Default `[]`. It is race-free: it holds from the first `govern` that sees the
  process.

  ```json
  { "govern_exempt": ["rspec --tag bench"] }
  ```

- The word `--machine-normal-qos` anywhere on the process's command line, with no config. A runner
  that rejects an unknown argument (`rspec`, `pytest`) can carry it in its process title instead,
  set as early as the process can: Ruby `Process.setproctitle("#{$0} --machine-normal-qos")`,
  Python's `setproctitle` package. `govern` reads the title `ps` shows. A scheduled `govern` that
  runs before the title is set (during boot) has already demoted the process, so a run that sets
  its title late either uses `govern_exempt` or restores itself before measuring: on macOS
  `taskpolicy -B -p <its own pid>` (Ruby `system("taskpolicy", "-B", "-p", Process.pid.to_s)`).
  `setpriority(PRIO_DARWIN_PROCESS, 0, 0)` does not undo the `taskpolicy -b -p` that `govern` runs.

`govern --dry-run` prints `exempt <pid> <command>` for each. An exemption is per process: a browser
the run starts is still demoted when it matches a pattern itself, unless it is exempt too. It does
not undo an earlier demotion, and `--dry-run` still prints `exempt` for a process demoted before it
became exempt: on macOS it goes back with `taskpolicy -B -p <pid>`. On Linux nice and I/O class are
per thread, and a thread started while demoted inherits both, so the undo covers every thread in
`/proc/<pid>/task`. Lowering the nice value needs root; `renice 0` without `-n`, because BusyBox's
`renice` reads `-n` as an increment; `ionice -c2 -n 4`, the default best-effort level (BusyBox's
`ionice -c2` alone gives level 0):

```sh
pid=12345   # the demoted process
tids=$(ls /proc/$pid/task)   # one list for both, so no thread gets only one of them
sudo renice 0 -p $tids
for t in $tids; do ionice -c2 -n 4 -p "$t"; done
```

## Wiring a machine

The plugin ships no hooks and no schedule. The machine's own setup installs these, calling the binary
at the marketplace clone's stable path — never the `cache/<hash>` path, which changes on every update:

```
~/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools
```

Each job is one `exec`: the dispatcher replaces itself with the binary, so no shell stays in front of
it, and the binary names its process `machine govern` / `machine reap` / `machine log` in `ps`, so a
schedule is told from a leftover at a glance.
`reap --auto --notify` sends the desktop notification itself (`osascript` on macOS, `notify-send` on
Linux, silent without either) when it killed something or something is left to review.

A machine wired before the binary calls `skills/reap/machine.rb`: replace each file and the
SessionStart line with the text below, then re-load the jobs (`launchctl bootout` and `bootstrap`
each plist; `systemctl --user daemon-reload`, then restart each timer).

### SessionStart line

`~/.claude/settings.json` (merge into an existing `hooks` block):

```json
{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "line=$(~/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools status 2>/dev/null); [ -z \"$line\" ] || printf '{\"systemMessage\":\"%s\"}\\n' \"$line\"",
            "timeout": 5
          }
        ]
      }
    ]
  }
}
```

### macOS: launchd

`~/Library/LaunchAgents/world.zoolutions.machine.govern.plist`, every 60 s. launchd expands neither
`$HOME` nor `~` in `ProgramArguments`: write the home directory out (`YOU` below is your user name).

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>world.zoolutions.machine.govern</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools</string>
    <string>govern</string>
  </array>
  <key>StartInterval</key><integer>60</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardErrorPath</key><string>/tmp/machine-govern.log</string>
</dict>
</plist>
```

`~/Library/LaunchAgents/world.zoolutions.machine.reap.plist`, every 30 min, with a notification when
it killed something or something is left to review:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>world.zoolutions.machine.reap</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools</string>
    <string>reap</string><string>--auto</string><string>--notify</string>
  </array>
  <key>StartInterval</key><integer>1800</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardErrorPath</key><string>/tmp/machine-reap.log</string>
</dict>
</plist>
```

`~/Library/LaunchAgents/world.zoolutions.machine.log.plist`, every 60 s. It writes only when the
machine is busy:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>world.zoolutions.machine.log</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools</string>
    <string>log</string>
  </array>
  <key>StartInterval</key><integer>60</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardErrorPath</key><string>/tmp/machine-log.log</string>
</dict>
</plist>
```

Load each with `launchctl bootstrap gui/$(id -u) <plist>`; `launchctl bootout gui/$(id -u) <plist>`
removes it.

### Linux: systemd user timers

`~/.config/systemd/user/machine-govern.service` and `.timer`:

```ini
[Unit]
Description=machine: test processes to background priority

[Service]
Type=oneshot
ExecStart=%h/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools govern
```

```ini
[Timer]
OnBootSec=60
OnUnitActiveSec=60
AccuracySec=5

[Install]
WantedBy=timers.target
```

`~/.config/systemd/user/machine-reap.service` and `.timer`:

```ini
[Unit]
Description=machine: reap leftover agent processes

[Service]
Type=oneshot
ExecStart=%h/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools reap --auto --notify
```

```ini
[Timer]
OnBootSec=5min
OnUnitActiveSec=30min

[Install]
WantedBy=timers.target
```

`~/.config/systemd/user/machine-log.service` and `.timer`, every 60 s:

```ini
[Unit]
Description=machine: log the load when the machine is busy

[Service]
Type=oneshot
ExecStart=%h/.claude/plugins/marketplaces/zoolutions/plugins/machine/bin/machine-tools log
```

```ini
[Timer]
OnBootSec=60
OnUnitActiveSec=60
AccuracySec=5

[Install]
WantedBy=timers.target
```

`%h` is systemd's home directory.
`systemctl --user daemon-reload && systemctl --user enable --now machine-govern.timer machine-reap.timer machine-log.timer`.
