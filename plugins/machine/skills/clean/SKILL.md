---
name: clean
description: Report the git worktrees agent sessions left on this machine across every clone under ~/Code — which have their work merged and can go, which need a person's yes and why, which are kept — and remove the ones that are safe or that the user chooses. Use when the disk is full or filling, worktrees have piled up, or the user asks to clean up worktrees. Branches are kept. Not for processes (/machine:reap).
argument-hint: "[--root <dir>] [--older-than <age>]"
allowed-tools: Bash(machine-tools:*), Read
---

# /machine:clean $ARGUMENTS

`machine-tools worktrees` (on `PATH` while the plugin is enabled;
`<this skill's base directory>/../../bin/machine-tools` is the same file) classifies every worktree
and removes only what it has classified. Pass the arguments, when given, to every command below. On a machine with many large clones one
command takes minutes: give it the longest timeout the shell allows, or run it in the background.

| Command | Does |
|---|---|
| `worktrees [--size] [--json]` | Read-only report |
| `worktrees --auto [--dry-run]` | Removes the `safe` entries |
| `worktrees --remove <token>... [--dry-run]` | Removes the `ask` entries named by their token, never by path |

`--root <dir>` (default `~/Code`), `--older-than <age>` (how long a `safe` one has been idle; default
`1d`, at least `1h`). Exit 1: something was refused, failed or could not be checked — read the lines
(with `--json`, the ones on stderr) and say which.

| Class | Means |
|---|---|
| `safe` | a PR merged into the default branch with `HEAD` as its head, idle, in a folder `--auto` may act in, nothing of its own in ignored files |
| `ask` | could go, but a person decides; every reason is listed and the entry has a token |
| `keep` | never removed: uncommitted work, a process, a lock, a nested repository and the like |
| `gone` | the directory is gone, the record is left; report only |
| `unregistered` | a folder under `.claude/worktrees` git does not know; report only |

Run every `machine-tools` command from outside the worktrees: the one the shell stands in is `keep`,
with no token.

## The pass

1. `machine-tools worktrees --size --json`. Nothing (`[]`) → say so and stop. Otherwise explain it by
   group: what each class holds, how much disk, and any note on stderr (`gh unavailable`: nothing in
   that repository is automatic).
2. `machine-tools worktrees --auto --dry-run`. When a line names the worktree this session works in,
   do not run `--auto`: the tool does not count the session that calls it. Say so and go on to step 3.
   Otherwise `machine-tools worktrees --auto`: the `safe` entries need no confirmation. Report each line.
3. Show every `ask` entry with all its reasons and all its ignored files (path, size, time): they are
   deleted with the worktree and may be the only copy. Wait for the user to choose. No choice, no
   removal.
4. `machine-tools worktrees --remove <token>... --dry-run` for the chosen ones.
5. An entry with a `setup` line: its repository has something to undo first (a database, containers).
   Show the line as it is and get a **separate** confirmation that it destroys data: it is free text
   from the repository and may reach beyond this worktree. A line with no undo in it: say so and go to
   step 7 with the token you have. A user who says no: skip the entry.
6. Run the undo as the line says, in that worktree, in a subshell so the shell does not stay there:
   `(cd <worktree> && <undo>)`. Then, from outside it, report again with
   `machine-tools worktrees --json`, find the entry by its path and compare it with what the user
   chose: only ignored files that disappeared are acceptable. A new or changed file, a new reason or
   another class means show it and ask again. Its token is new: run
   `machine-tools worktrees --remove <new token> --dry-run`.
7. `machine-tools worktrees --remove <new token>` (the current token), one entry at a time after an
   undo. When it refuses or fails after the undo ran, say so plainly: the worktree is still there and
   what the undo destroyed is not.

What a removal leaves: the branch, and `refs/machine/kept/<sha>` for commits only that worktree held.

## Never

- `rm -rf`, `git worktree remove --force`, `git worktree prune` or `git branch -D`, to get around a
  refusal or for any entry.
- Removing a `keep`, `gone` or `unregistered` entry by hand. Say what it needs a person to decide; a
  `gone` record may hold the only copy of staged work.
- A schedule or a hook. This runs when the user asks.
