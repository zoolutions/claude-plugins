# flow

The engineering workflow every repository shares. Costs nothing until a skill is invoked; no hooks,
no gates, no memory layer.

```bash
claude plugin install flow@zoolutions
```

| Skill | For |
|---|---|
| `/flow:lfg <issue>` | Issue → merge-ready PR: understand, plan, TDD, verify, `flow:fable-validator` by rigor tier, PR, then `/flow:finish-prs` until CI is green and every thread is answered. Never merges |
| `/flow:follow-through <epic \| issues>` | Epic → merged, unattended: dependency waves, one Opus agent per issue in its own worktree, `/flow:finish-prs automerge`, upstream library fixes carried to a release and an adoption issue. `--dry-run` prints the waves |
| `/flow:finish-prs [prs] [automerge]` | Ordered PRs → merge-ready in review rounds, each of your own a draft until its gates and validator hold, then marked ready, and merge-ready only once the review bot has reviewed that head (others' PRs keep their state); `automerge` merges (or queues) once mergeable, green, thread-free, review-bot-approved and validated per its rigor tier; a queue also needs main green |
| `/flow:plan [issue\|md\|upstream <owner/repo>] …` | A self-contained plan as an issue or markdown, with an effort estimate; `upstream` plans a public library issue and, for a library we own, carries the fix through |
| `/flow:effort <pr> [--write]` | The PR body's `## Effort & cost`: time, tokens per role and model, validation passes, review rounds, diff, against the estimate. `/flow:lfg` writes it when the PR opens, `/flow:finish-prs` refreshes it before the hand-off |
| `/flow:github-review-pr <pr>` | One pass: conflicts → CI failures → review threads |
| `/flow:github-review-failures <pr>` | Fix every red check (merge-queue evictions included) |
| `/flow:github-review-comments <pr>` | Fix or answer every review thread, bots included |
| `/flow:tdd <behaviour>` | RED → GREEN → REFACTOR |
| `/flow:review-pr <pr> [post]` | Bugs and rule breaches, confidence-scored |
| `/flow:debug-flaky <run \| pr \| test>` | Root-cause an intermittent failure; never a retry or sleep |
| `/flow:worktrees [--all] [--json] [--no-size]` | Read-only: every worktree with its PR, dirty state, age, last activity, size, live processes and verdict (squash and rebase merges are recognised, ignored files that hold work keep a worktree), the exact commands that remove the finished ones under `.claude/worktrees/`, dangling directories; `--all` adds duplicate, parallel and misplaced clones under `~/Code` |

## Checkouts and worktrees

[`CHECKOUTS.md`](CHECKOUTS.md) is where every skill finds a repository (`~/Code/<owner>/<repo>`, or
an alias folder for that owner, checked against its origin) and where a worktree goes (inside the
clone, under `.claude/worktrees/`). Numbered parallel clones (`<repo>-2`) are the owner's and never
removed. `flow-tools worktrees` decides, by state alone, which worktrees are finished:
`/flow:follow-through` and `/flow:finish-prs` sweep at entry and before their report, so a crashed
run is cleaned up by the next one, and `/flow:worktrees` shows the same verdicts read-only.
`test/checkouts_test.rb` and `test/worktrees_test.rb` keep the skills and the script on that rule.

## flow-tools

`bin/flow-tools <tool> [args]` runs the plugin's tools: `effort`, `budget`, `load`, `rigor`,
`snapshot` and `worktrees`. Claude Code puts `bin/` on the Bash tool's `PATH` (at the end) while the
plugin is enabled, in subagents and `claude -p` too. A tool runs from the Go binary once a release
carries it and [`tools.lock`](tools.lock) lists it in `ported=`. Until then, or when the binary
cannot be had, it runs the tool's Ruby script with the same arguments, stdin and exit code.
In your own terminal `bin/` is not on `PATH`: run a `flow-tools` line of this README as
`<the plugin's directory>/bin/flow-tools …`.

The first call downloads `flow-tools-<os>-<arch>` from the `tools-v<version>` release into
`<cache>/zoolutions-claude-plugins/flow-tools/<version>/`, where `<cache>` is `XDG_CACHE_HOME` when it
is an absolute path, else `~/.cache`. It checks the download against the
lock's sha256 and moves it into place; later calls run it with no network. A checksum mismatch
deletes the download unrun and says so. `bin/flow-tools --version` always runs the pinned binary
(`flow-tools <version>`), ported tool or not; with no release pinned it exits 1. Under
`FLOW_TOOLS_DEV=1` it runs the checkout's build instead, whose version is `dev`.

| Variable | Effect |
|---|---|
| `FLOW_TOOLS_DEV=1` | build `tools/cmd/flow-tools` from a checkout of this repository and run it for every tool, ported or not (needs `go`; a plugin cache copy has no source) |
| `FLOW_TOOLS_NO_DOWNLOAD=1` | download nothing: a cached binary, else the Ruby script |
| `FLOW_TOOLS_RELEASE_URL` | the release URL before `/flow-tools-<os>-<arch>` (the tests use `file://`) |
| `FLOW_TOOLS_LAUNCHER` | set by the launcher to its own resolved path, so a command a tool prints names it |

Under the Bash sandbox the cache directory is not writable and `github.com` is not reachable, so a
ported tool whose binary is not cached yet runs its Ruby script (one line on stderr says why). To use the binary there, allow
writes to `~/.cache/zoolutions-claude-plugins` (or point `XDG_CACHE_HOME` at a writable directory)
and the hosts `github.com` and `release-assets.githubusercontent.com`, where its download
redirects. A tool with no Ruby script left exits 69 and prints the URL and, when it has a cache
directory, that directory and the commands that put the binary in place by hand; without one it
asks for `HOME` or `XDG_CACHE_HOME`. After a checksum mismatch it exits 69 too, saying the asset is
not the one the lock pins, since access is not the problem.

## Writing on GitHub

Every PR body, review reply, status comment and issue the skills write follows
[`WRITING.md`](WRITING.md): each thing said once, behaviour rather than files, one line per check,
history only when it changed the result, and budgets. A body's prose is about 2,000 characters, a
reply one or two sentences. The repository's PR contract decides which sections exist, and
`WRITING.md` decides how long they are. `test/writing_test.rb` keeps every writing skill pointed at
it.

## Models

Skills name a model by alias (`opus`, `sonnet`, `haiku`, `fable`), never by a full ID, so a new model
needs no edit here. Claude Code 2.1.354 or later runs `opus` as Opus 5.6 and `sonnet` as Sonnet 5.6 on
the Anthropic API; an older version still runs the 5.5 models. Run `claude update`, then restart the
sessions that are open.

Each skill pins the model its judgment needs: Fable plans (`/flow:plan`) and validates
(`flow:fable-validator`), Opus orchestrates and implements, Sonnet runs the narrower steps. A
**mechanical read** goes to an `Agent` with `model: haiku`: a read whose answer is a list, an excerpt,
a count or a status, such as the failing lines of a CI log, every file that names a symbol, the run
ids of a PR. The brief asks for the text verbatim, with paths, lines and ids, and no judgment.

A read the model must judge stays with that model: code it is about to change (Claude Code's Edit
refuses a file the session has not read), a diff under review, a failure being diagnosed. A summary
drops the one detail a review turns on, so the judge reads the source, and an excerpt that leaves the
question open sends it back to the source too.

Skills that delegate this way: `/flow:lfg` Phase 2 and `/flow:plan` Phase 1 (broad sweeps),
`/flow:github-review-failures` Phase 2 (CI logs), `/flow:debug-flaky` 1–2 (run logs).
`/flow:review-pr` also scores its findings on `haiku`, but that is judgment, not a read: a cheap,
independent second opinion that can only drop a finding, never add one.

The skills were last put through a prompt audit (`/claude-api prompt-audit`) on 2026-12-10, against
the model each one pins: lines that only told the model how to think became goals and completion
criteria; every line a script or another skill reads back stayed. It is re-run after each model
release. `test/prompt_audit_test.rb` keeps the removed scaffolds out and the parsed labels in.

## The `## Workflow` section

Every fact the skills act on comes from the repository's `AGENTS.md`, one line per label. A missing
label means "none". Keep it true of the tree; keep it short.

```markdown
## Workflow

- **Verify:** <commands run before every commit>
- **Specs:** fast loop `<cmd> <file>`; full suite `<cmd>`; changed `<cmd running the tests for the diff against base>`; two worktrees at once: <yes | how>
- **Agents:** at most <n> at once (missing: 3); busy over <p>% CPU (missing: 85), under <p>% memory free (missing: 20) or under <p>% disk free (missing: 10)
- **CI:** required `<check>`; jobs `<names>`; full suite on <the PR | the merge queue>; failure report <marker | none>
- **Review bot:** cubic | coderabbit | none
- **Merge:** queue — `gh pr merge <PR> --match-head-commit <sha>` | squash — `gh pr merge <PR> --squash --delete-branch`; optional fallback after the gate: `--admin` for <the protection the gate covers>
- **PR contract:** <required body sections in order, label rule, screenshots rule>
- **Conflicts:** `<file>` — <rule>; …
- **Worktree setup:** <commands with <N> = issue or PR number, and how to undo them | none>
- **Release:** <`bin/release <v>` / `/ruby-gem:release` | none>; changelog <path | none>
- **Main health:** <command printing success/failure for main> (missing: the skills read the CI status of main's head, never assume green)
- **Upstream:** libraries we own `<owner/*>`; scrub `<denylist command | none>`
- **Bench:** <benchmark command for /ruby-gem:perf | none>
- **Rigor:** `<path to the rigor file>` (missing: every change is critical)
- **Base:** <default branch, when it is not `main`>
```

`changed` is the local gate when CI runs the full suite (on the PR or in the merge queue); without
that CI fact the full suite runs locally. `Agents` caps how many agents `/flow:follow-through` keeps
alive; before each spawn, and before `/flow:lfg`'s heavy steps, `flow-tools load` samples CPU use for a
second, reads the memory still available (and the kernel's memory pressure) and the free disk of
the working directory (busy under 10% or under 20 GB free; `--min-disk`, `--min-disk-gb` and
`--disk-path` change that): busy slows a run down, never stops it. The load average is printed, never gated on: it counts queued work, not CPU
use, so a `max load <x>× cores` fact is no longer read and can be deleted. Beside it, `flow-tools budget`
prints what the run has spent against its estimate
(`Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2`, `(over)` past a high end; time is
wall clock), from the `Started:` stamp `/flow:lfg` writes at the top of `implementation-notes.md`:
a signal to finish the smallest complete change, never a stop. The same
file keeps a `## Problems` log of what got in the run's way (a failed tool, a missing credential, a
denied hook, a long wait, a rate limit); it reaches the PR body as `### Harness problems` and a
`/flow:follow-through` close-out lists them across its PRs, most frequent first.

An agent never ends its turn on a wait nothing will wake: only a background agent, a
`run_in_background` command or an interactive session's `ScheduleWakeup` wakes it, so every other
wait runs in the foreground. A run that may
outlast the Bash cap starts detached and is waited on in the background, and nothing runs in a
worktree while the validator does (`/flow:finish-prs` Phase 3, `/flow:lfg` 6.5; `test/wait_test.rb`).

## Rigor: how hard a change is validated

`flow-tools rigor` classifies a change against the repository's rigor file. `/flow:lfg` Phase 6.5
and `/flow:finish-prs` 2e then spend validation by tier:

| Tier | `flow:fable-validator` |
|---|---|
| light | none: Workflow → Verify and the review bot are the gate |
| standard | one pass for a clean verdict. A BLOCK is re-validated. Notes are fixed or rebutted and never re-run. No round limit; stops only after three BLOCKs in a row rebutted without a code change |
| critical | the full loop: blockers and code-changing notes are fixed and re-validated until it passes. Notes rebutted without a code change end the loop. No round limit; stops only after three BLOCKs in a row rebutted without a code change |

On every tier the validator answers alone: it never calls the advisor (a second read by the same
model at full price). It runs on Fable at `effort: medium` by default, set in its frontmatter so it
no longer inherits the caller's level. `CLAUDE_CODE_EFFORT_LEVEL`, or an `effort` given when the
agent is spawned, still takes precedence; the model never changes.

On both tiers the validator reviews every changed file, never a sample; on critical it reads each
one whole and follows every caller and every other writer of what changed.

That is the first pass, and every pass that cannot trust the last one. After each answer,
`flow-tools snapshot record` keeps the working tree the validator judged under
`refs/flow/validated/<branch>` (and drops those of deleted branches). A later pass gets
`flow-tools snapshot check`, the previous answer and the rebuttals: it settles each earlier finding as fixed,
not fixed or withdrawn, then reads only what changed since, with the same depth per tier. The check falls back to a full pass when the snapshot is missing or unreadable,
history was rewritten, a merge is in progress, the base was merged in, the tier rose since the
snapshot, a git command fails, or the delta touches a rigor-critical path no earlier pass saw (a
critical label makes every path critical).
Each answer names its mode (`Mode: full` or `Mode: delta since <sha>`); `/flow:effort` counts both. A repository that keeps
review rules in a root `REVIEW.md` (severity, lenses, a do-not-file list, and the rule files it
names) gets them applied too: read at the merge base, so a change cannot rewrite its own rules, and
reported at their severity.

```yaml
version: 1
default: standard                    # a file no rule matches gets this tier
critical:
  paths:   ["app/services/payments/", "db/migrate/**"]
  signals:                           # regular expressions (Ruby syntax; see below) on ADDED lines only
    - "with_lock"                    # any file
    - { pattern: "_cents\\b", paths: ["app/**"] }   # only added lines in these files
  labels:  ["risk:high"]
light:
  paths:   ["docs/**", "**/*.md"]
```

The rules:
- A change takes the highest tier that any of these reaches: a changed path, a signal on an added
  line, or a PR label.
- Renames match on both paths, and a deleted file counts too.
- Signals and labels only ever raise the tier.
- Globs have `File.fnmatch` semantics (`FNM_PATHNAME | FNM_EXTGLOB | FNM_DOTMATCH`), implemented in
  Go. `dir/` and `dir/**` mean everything under `dir`.
- The configuration comes from the base, so a change never chooses its own gate. `--base` reads
  AGENTS.md and the rigor file at `git merge-base <base> HEAD`; `--since <sha>` reads them at that
  sha. `--files -` (planning, no diff yet) and an explicit `--config <path>` read the working tree.
- A branch stacked on another open PR's branch passes that branch as `--base` (`/flow:lfg` Phase 0
  → review base; `/flow:finish-prs` reads it from the PR), so neither the tier nor the snapshot
  check reads the parent's commits; a branch cut from the default branch passes
  `origin/<default branch>`. A stacked branch's gate is its parent's configuration, the one it
  merges on top of.
- A change to the gate is critical, with a `config` reason: one that touches the base's rigor file,
  adds or removes a `**Rigor:**` line in AGENTS.md, or leaves a Workflow Rigor line that names
  another file or none (say, after renaming the heading above it).
- First adoption: when the base has no Rigor line, or lacks the file it names, the working tree's
  configuration is read with a warning, and the change is critical too. The fallback never lowers
  the tier.
- Every unknown state prints `critical`: no Rigor line, a missing or invalid file, a Rigor path
  outside the repository, or a git error. That is how flow validated before tiers existed, so an
  error never lowers the bar.
- `/flow:lfg --rigor <tier>` raises the tier. A lower tier needs `--why`, and the reason goes into the
  PR body. An orchestrator never lowers the tier.

```bash
flow-tools rigor --base origin/main [--summary | --json] [--labels a,b]
printf '%s\n' <paths> | flow-tools rigor --files -     # planned files, no diff yet
flow-tools rigor --since <sha>                          # only this PR's own commits since <sha>
```

### Signal pattern syntax

Signals are written in Ruby's regexp syntax. By default `flow-tools rigor` runs the Ruby script,
which matches them with Ruby, until a release lists `rigor` in `tools.lock` (#75); with
`FLOW_TOOLS_DEV=1` it runs the Go port (regexp2, after translation), which matches them the same
way Ruby 3.4 does and refuses what it cannot. A signal is a regexp, not a substring: `a.b`
matches `axb`. The translation keeps Ruby's meaning where Go's engines differ: `\w`, `\d`, `\s` and
`\h` are ASCII (`\s` includes `\v`), `\b` and `[[:alpha:]]`-style brackets are Unicode, `(?i)` folds
as Ruby does (`ſ` matches `s`, `ß` matches `ss`), `^`, `$` and `.` work on lines, `a{,2}` is `a{0,2}`,
`a{2}?` is optional and `(?i)` in the middle of a group applies to the rest of it, later branches
included.

A construct Ruby accepts but the port cannot match exactly is rejected: the rigor file is invalid,
the change is critical, and the `--json` reason reads `bad signal "<pattern>": not supported:
<construct>`. A pattern Ruby itself rejects is a bad signal too. Matching one line stops after 2 s
(Ruby has no limit); a timeout is critical as well.

| Rejected construct | Example | Write instead |
|---|---|---|
| possessive quantifier | `a++`, `a*+`, `a?+` | an atomic group: `(?>a+)` |
| subexpression call | `\g<name>` | — |
| keep | `\K` | a look-behind: `(?<=a)b` |
| linebreak, grapheme, \N or \O escape | `\R`, `\X`, `\N`, `\O` | — |
| search-start anchor | `\G` | — |
| absence operator | `(?~abc)` | — |
| conditional group | `(?(1)a\|b)` | — |
| class intersection | `[a-z&&[^aeiou]]` | list the characters |
| property name | `\p{Alpha}` spelled otherwise, scripts such as `\p{Greek}` | a listed name: `\p{L}`, `\p{Alpha}`, `[[:alpha:]]` |
| property without braces | `\pL` | `\p{L}` |
| \u{...} escape | `\u{1F600}` | `\uXXXX` or the character itself |
| octal escape or multi-digit backreference | `\0`, `\012`, `\10` | the same byte as `\xNN`: `\x00` for `\0`, `\x0A` for `\012`, `\x08` for `\10` (after ten groups `\10` is a backreference, which has no replacement) |
| control or meta escape | `\cA`, `\C-a` (Ruby itself refuses `\M-a` in a UTF-8 pattern) | `\x01` for `\cA` and `\C-a` |
| escaped letter, digit or non-ASCII character Ruby reads as itself | `\y`, `\é`, `[\A]` | the character itself |
| charset option | `(?a)`, `(?d)`, `(?u)` | — |
| backreference | `(a)\1`, `\k<name>` | spell the text out |
| duplicate or non-ASCII group name | `(?<a>x)(?<a>y)`, `(?<é>x)` | distinct ASCII names |
| non-ASCII literal under (?i) | `(?i)é` | a class: `[éÉ]` |
| non-ASCII class member, property or POSIX bracket under (?i) | `(?i)[é]`, `(?i)\p{Lu}` | drop `(?i)` for that part: `(?-i:[éÉ])` |
| case-folded pair across a one-letter class under (?i) | `(?i)[s]s` | write the letters plainly: `(?i)ss` |
| "[:" that is not a POSIX bracket | `[[:foo]]` | `[:]` first or last: `[a:]` |
| class holding ß or a ligature under (?i) | `(?i)[^a-z]`, `(?i)[\W]` (a negated class holds them) | `(?-i:[^a-zA-Z])` |
| case-folded pair inside a look-behind under (?i) | `(?i)(?<=ss)b` | `(?<=[sS][sS])b` |
| (?i) s or k before more of the pattern | `(?i:s)t`, `(?i)(?:s\|a)t`, `(?i:\w)t`, `(?i:s)(?:é\|😀)` (Ruby misses `ſ` and `K` there) | end the pattern with the case-folded run (a group or an option splits it), or follow the run with `*` or `+`: `(?i)st`, `(?i)secret\s*=` |
| repeat of two or more copies that can match empty | `(?:\B\|x){3}`, `(?:x?){2}` (Ruby leaves the loop after an empty copy: `(?:\B\|x){3}$` misses `xx`) | repeat the part that consumes, with the bounds you mean: `(?:x?){2}` is `x{0,2}` |
| greedy class before a (?i) literal | `[A-Z_]+(?i:key)`, `[^a]*(?i:a)` (Ruby misses `API_KEY` and `1A`: it makes the repeat possessive) | make the repeat lazy: `[A-Z_]+?(?i:key)` (a look-ahead, `(?:x+)?` and `(?i)\W+` count too) |
| (?i) s or k with \z or \Z | `(?i)s\z` (Ruby misses `ſ` and `K` there) | `$`, or `(?-i:[sS])\z` |
| repeat of s, t, f, i or l under (?i) | `(?i)s{2}`, `(?i)(?:ts){2}`, `(?i)ss{1}` | write it out: `(?i)ss`, `(?i)tsts` |
| ".*" after an anchor or look-around | `\B.+x`, `(?m)\z.*` | `[^\n]*`, or put the anchor after it |
| isolated (?x) or (?-x) inside a group | `(?:a(?x) b)` | `(?x:...)` or `(?x)` at the start |
| quantified anchor or look-around | `^*`, `\b+`, `(?=a)*` | drop the quantifier |
| capture or look-behind inside a look-behind | `(?<=(a))b`, `(?<=(?<=a)b)c` | `(?<=(?:a))b` |
| invalid interval under (?x) | `(?x)a{1, 2}` | `a{1,2}`, or `\{` for a brace |
| "-" before a nested class | `[a-[y]]`, `[a[x]-[y]]` | `[a\-[y]]` |
| comment then "?" after an opening parenthesis | `((?#c)?a)` | drop the comment |
| comment with a backslash | `(?#a\)b)` | — |
| nesting deeper than 200 | — | — |
| case-folding expansion too large | `(?i)` and a long run of `s`, `f` | — |

The YAML is read as Psych's `safe_load` reads it (Ruby 3.4, psych 5.2): only the first document, no
aliases, no Ruby classes (a symbol, a date or `!ruby/object` is an error), `yes`/`no`/`on`/`off` are
booleans while `y` and `n` are strings, `<<` merges, a duplicate key keeps its last value and a
leading BOM counts as a column. A file Psych refuses is refused. Some files Psych loads are refused
too, so they are critical:
- a `?` inside an unquoted flow scalar (`[app/pay?.rb]`): quote it, `["app/pay?.rb"]`;
- the `\/` escape in a double-quoted scalar: write `/`;
- a tab in a line's leading white space (a blank line's too), even where YAML allows one: indent
  with spaces;
- `!!binary`, `!!omap`, a `!ruby/...` tag (`!ruby/object:Hash` too), and a mapping tagged `!!str`
  with keys besides `str`.
- a tag followed directly by a `,` in a flow collection (`[!a,b]`, `[!a, b]`): quote the value
  instead of tagging an empty one.

A syntax error is worded by yaml.v3, not libyaml. When a file holds both an unknown alias and an
earlier error, the alias error is reported.
