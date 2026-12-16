---
name: worktrees
description: Read-only report of this repository's worktrees (or, with --all, every clone under ~/Code) — which are safe to remove, which are kept and why (dirty, open PR, unpushed, a live process), dangling directories, duplicate and misplaced clones — with the exact removal commands for the user to run. Never removes anything.
argument-hint: "[--repo <path>] [--all [--root <dir>]] [--json]"
model: haiku
allowed-tools: Bash(ruby:*), Read
---

# /flow:worktrees $ARGUMENTS

Run `ruby ${CLAUDE_PLUGIN_ROOT}/skills/worktrees/worktrees.rb $ARGUMENTS` and relay its output as it
is: the table per repository, then `Safe to remove:`, `Manual:` and, with `--all`,
`Duplicate clones:`, `Parallel clones:` and `Not at the canonical path:`.

What "safe" means, and why everything else is kept, is `${CLAUDE_PLUGIN_ROOT}/CHECKOUTS.md` →
Worktree lifecycle. Numbered parallel clones (`<repo>-2`) are the owner's and listed apart from
duplicates, with no command.

This skill never runs a printed command: the user does. A `# undo first` line comes before a
removal when the repository's Workflow → Worktree setup has something to undo. `Manual:` entries and
duplicate or misplaced clones get no command at all; say what each needs a person to decide.
