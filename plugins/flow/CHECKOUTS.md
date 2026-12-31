# Checkouts and worktrees

Where a flow skill finds a repository, where it puts a worktree, and when a worktree may go.
`flow-tools worktrees` implements the lifecycle below; `/flow:worktrees` prints it.

## Where a repository lives

- The checkout of `<owner>/<repo>` is `~/Code/<owner>/<repo>`, `<owner>` spelled as
  `gh repo view <owner>/<repo> --json nameWithOwner` gives it.
- An owner may live under an alias folder: a folder under `~/Code` named for none of its owners,
  most of whose repositories belong to that owner (a short company name for its org).
- Resolve in this order: `~/Code/<owner>/<repo>`; else any `~/Code/*/<repo>` whose origin is
  `<owner>/<repo>`, skipping numbered `<repo>-<n>` clones and anything under `.claude/worktrees/`;
  else clone to `~/Code/<owner>/<repo>`.
- Check a path that exists with `git -C <path> remote get-url origin`. Normalise the URL: lowercase,
  strip `https://github.com/`, `git@github.com:`, `ssh://git@github.com/` and a trailing `.git`. It
  must equal `<owner>/<repo>`, ignoring case.
- A match is used as it is. A missing path is cloned there: `mkdir -p ~/Code/<owner>`, then
  `gh repo clone <owner>/<repo> ~/Code/<owner>/<repo>`.
- A mismatch, or a path that is no git checkout, stops: the caller books `needs-user` with the path
  and the origin it found. It never clones beside it or into another folder, and never derives the
  path from where the current repository sits.

## One clone per repository

- Parallel work uses worktrees of the one clone, at `<clone>/.claude/worktrees/<name>`.
- Numbered parallel clones beside the primary (`<repo>-2`, `<repo>-3`) are the owner's, one per
  concurrent session. A skill never creates one, never uses one as a library checkout, and never
  removes one; their worktrees follow the lifecycle below like any other.
- A worktree never sits beside the clone (a sibling folder such as `../<repo>-fix-<slug>`).
- The one exception to one clone: a throw-away clone under `mktemp -d` that the run deletes on every
  exit, as `/ruby-gem:release` does.

## Worktree lifecycle

A worktree is removable when all of these hold:

- its tree is clean (`git status --porcelain` prints nothing, untracked files included) and no
  rebase, merge, cherry-pick, revert or bisect is stopped in it;
- no process has its working directory inside it, and the process list could be read;
- it is not the directory you are working in, not locked, and not made in the last hour;
- its PR (by branch name; for a detached `HEAD`, the PR whose head it is) is merged or closed and
  `HEAD` equals or is behind the PR's `headRefOid` (a squash merge defeats `git branch --merged`), or
  no PR is open and `HEAD` is an ancestor of `origin/<default>` (a failed lookup: only the latter), or
  its changes are on `origin/<default>` by patch-id (a squash or rebase merge, no PR needed);
- it holds no ignored file outside `node_modules`, `tmp`, `log` and the like that differs from the
  primary checkout's: a local `.env` may be the only one.

Removal, in this order, stopping at the first step that fails:

1. the repository's Workflow → Worktree setup undo;
2. `git worktree remove <path>` (ignored files go with it), never `--force` in a sweep;
3. `git branch -D <branch>` for a named branch other than the default;
4. `flow-tools snapshot prune`, then `git worktree prune`.

Everything else is kept and named in the run's report with its reason. Removal goes by state, never by name:
`follow-<N>`, `finish-<PR>`, `fix-<slug>`, `pr-<N>`, `review-<N>` and Claude Code's `agent-<hex>` are judged
alike. Only a worktree under `.claude/worktrees/` gets commands; a finished one elsewhere is reported for a
person to remove (`/machine:clean` can, once asked). **The sweep** runs `flow-tools worktrees --json`; for
each entry with `commands` it runs the setup undo once (a `#` line only quotes it), then the other lines in
order; then the repository's `commands` once. Orchestrators sweep at entry and close-out, so the next run
sweeps what a crashed one left (`/flow:worktrees` only prints); their agents never sweep.
