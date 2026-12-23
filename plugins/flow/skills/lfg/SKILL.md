---
name: lfg
description: The full engineering workflow for one issue or description, from a fresh branch to a merge-ready PR — understand, explore, plan, open a draft PR, TDD, verify, Fable validation by rigor tier, mark it ready, then /flow:finish-prs until CI is green and every review thread is answered. Never merges. Use for any non-trivial feature or fix.
argument-hint: "GitHub issue number/URL, a plan file, or a description; optional --rigor light|standard|critical [--why \"<reason>\"]"
model: opus
allowed-tools: Bash(*), Read, Write, Edit, Glob, Grep, Agent, Skill, TaskCreate, TaskUpdate, TaskList, ScheduleWakeup, ToolSearch, mcp__cubic__get_pr_issues, mcp__cubic__update_pr_issue_status, mcp__cubic__trigger_pr_review
---

# /flow:lfg — $ARGUMENTS

`main` below is the default branch: Workflow → Base when set, else `main`.

One pass from nothing to a merge-ready PR. The phases are the same everywhere; every fact they act
on comes from the repository. **Read `AGENTS.md` first**, its `## Workflow` section above all
(Verify, Specs, CI, Review bot, Merge, PR contract, Conflicts, Worktree setup, Release). "Workflow → X"
below means that line; a missing line means none. AGENTS.md's never-do rules bind every phase.

## Phase 0: Branch

1. `git fetch origin main`. **The review base** is what this change is measured against, as
   `origin/<branch>`, resolved once: the PR's base when a PR exists
   (`gh pr view <PR> --json baseRefName --jq .baseRefName`); else HEAD's upstream
   (`git rev-parse --abbrev-ref --symbolic-full-name @{u}`) when it is `origin/<x>` and `<x>` is not
   the current branch's name (the branch the work was cut from); else `origin/main`.
   A branch cut from `main` gets `origin/main`, so every command below reads as it
   always has. A branch is **stacked** when its review base is not `origin/main`: it was cut from
   another open PR's branch, its parent. It also fetches that branch (`git fetch origin <parent branch>`).
2. **Already prepared?** An orchestrator (`/flow:follow-through`) may have created the branch in a
   worktree, stacked or not. Keep it, and say so, only when all hold: `git branch --show-current` is
   `issue-<number>-…` for this issue, `git status --porcelain` is empty, `HEAD` equals the review base.
3. Otherwise `git switch -c issue-<number>-<slug> <review base>` (`feature/<slug>` without an issue).
   Works in a worktree too, where `git checkout main` fails.
   A stacked start is `git switch -c issue-<number>-<slug> --track <review base>`, and says so:
   stacked on `<parent branch>`, whose PR this one merges after. A session left on another issue's
   branch cuts from that branch's review base (step 1), never from the branch itself: `origin/main`
   for a main-cut branch, and its parent for a stacked one with a PR or not yet pushed, else
   `origin/main`.
4. **Start the clock.** `printf 'Started: %s (#%s)\n\n## Log\n\n## Problems\n' "$(date -u +%FT%TZ)" <n>` is the start
   of `implementation-notes.md` at the repo root (never committed; `(#<n>)` left out without an
   issue). When step 3 created the branch, any `implementation-notes.md` already there is a leftover
   of another attempt: replace it, problems and all. On a branch that already had this issue's work
   (step 2, or a resume), keep the file: one without a stamp gets one prepended, a file missing
   `## Log` or `## Problems` gets the missing heading, `## Problems` last, and a stamp naming
   another issue is rewritten to this one, keeping its time. A stacked branch adds
   `Base: <review base>` under the stamp (kept on a resume). Phases 6.5 and 7 read the review base
   from that line, because Phase 3.5's push changes the upstream; a missing line
   means `origin/main`.
5. **Machine load.** `flow-tools load` (add
   `--max-cpu <p>`, `--min-mem <p>` and `--min-disk <p>` when Workflow → Agents sets
   `busy over <p>% CPU`, `under <p>% memory free` or `under <p>% disk free`), now and before each
   heavy step: the full suite run locally, a system or browser test run, `flow:fable-validator`.
   `busy` (the CPU is saturated, memory is short or the disk is nearly full) → say so once, run tests one file at a time, never two test commands at once, and go on: load
   slows this run down, never stops it. Any exit but 3 (no `flow-tools` on `PATH`, a crash) counts as ok.
6. **Budget.** At each phase boundary and with every load check, run
   `flow-tools budget --issue <n> --validator <passes so far> --review <rounds so far>`
   (`--estimate <plan file>` for a plan file). It prints one line, such as
   `Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2`, or nothing before the stamp.
   Time is wall clock since the stamp, so a long wait counts; a resumed run's line includes the time
   parked, which never shrinks its scope. Under the estimate, spend what the task needs. A part
   marked `(over)`: log a deviation, finish the smallest complete change and start nothing optional.
   Verify, the validator loop, every review thread and a defect found in the path (Phase 4) are never
   optional. It is a signal, never a stop.

## Phase 1: Understand

- Issue: `gh issue view <n> --json title,body,labels,comments`. Plan file: read it whole. Keep the
  issue's type/area labels for the PR (Workflow → PR contract says how labels work); never edit the
  issue's own labels. Note whether the plan has an `## Estimate` (Phase 3).
- **One PR per issue.** An umbrella (sub-issues, or task-list items `- [ ] #N`) is not run here:
  stop and name `/flow:follow-through <n>`, or `/flow:lfg` on its first open child. A plan whose
  steps would land as several PRs (phases, "one PR per step") is split first: `/flow:plan split <n>`
  (Skill tool; `--unattended` when an orchestrator runs this) makes #n the umbrella of one sub-issue
  per PR. Then `git branch -m issue-<first step>-<slug>`; this run takes the first step as `<n>`:
  rewrite the `Started:` stamp's `(#<n>)` to the step's number, keeping the time.
- Write acceptance criteria as GIVEN / WHEN / THEN: the validator is given them (Phase 6.5). Plan
  once you know the code path or data flow the change goes through and the edge cases the issue
  leaves unsaid.
- TaskCreate the steps.

## Phase 2: Explore

Find the related files (an Explore agent with `model: haiku` for broad sweeps), read how similar
features are built, the integration points, and the existing tests.

## Phase 3: Plan

Files to change and why; new files; migrations; the tests to write first. A library limitation is
never worked around silently: `/flow:plan upstream <owner/repo> <limitation>`, linked from the PR.

**Rigor.** Classify the planned files:
`printf '%s\n' <planned paths> | flow-tools rigor --files - --summary`.
It prints `Rigor: <tier> — <why>` from the rigor file that Workflow → Rigor names in the working
tree (there is no diff yet), and `critical` when there is none. Log the line in `implementation-notes.md`, so a critical change is known before
the first edit. Phase 6.5 decides on the real diff.

**Estimate.** The plan has an `## Estimate`: that is what this PR is measured against. None (a plan
written before plans had one, an issue without a plan, a description): write one now, before the
first edit, at the top of
`implementation-notes.md` (under its `Started:` line, which stays first), by `../effort/SKILL.md` → The estimate (beside this skill's directory),
calibrated as it says. Never revise either after the work starts: the deviation is the measurement.

## Phase 3.5: Open the draft PR

Now, before the first edit, so every change lands on the PR as it is made. A branch that has an open PR
(a resume) keeps it: never a second one.

1. GitHub needs a commit to open a PR: with none ahead of the review base,
   `git commit --allow-empty -m "chore: start #<n>"` (the squash drops it).
2. Push with `-u`. A stacked branch (a `Base:` line) pushes with `git push -u origin HEAD`, because its
   upstream is still the parent's branch. It
   opens its PR with `--base <the `Base:` line's branch>` (without `origin/`), and with no
   `--base` without the line; a stacked PR merges after its parent (`/flow:finish-prs` 2e).
3. `gh pr create --draft` with the final title and the labels from Phase 1. The body opens with
   `Status: in progress (/flow:lfg)`, which keeps other runs off it, then the plan in a few lines,
   `Closes #<n>` (one PR per issue, Phase 1; `Refs #N` only for other issues it touches), and the
   headings Workflow → PR contract requires, with what is known. A contract check that stays red until
   Phase 7 writes the body is expected.

It is a draft because you are still changing it: nobody merges it, and the review bot waits.

## Phase 4: Implement (TDD)

A bug fix runs Phase 5 first: the root cause decides where the failing test and the fix belong.

**Deviation log from the first edit.** The moment reality forces a choice the plan did not settle,
add one line under `## Log` in `implementation-notes.md` at the repo root: deviation (planned X, did Y, because Z),
discovery (a fact the plan did not know), or judgment call (a choice the user might have made
differently). Take the conservative option and keep going. Never commit the file.

**Problem log beside it.** Whatever got in the run's way is one line under `## Problems`, the last
section of the same file, when it happens (only these lines; a note or a validator pass goes in the
log): `- <kind>: <what> — <what the run did instead>`. Kinds: `tool-failed` (a tool
or script failed or returned nothing), `credential` (missing or refused), `hook-denied` (a hook
blocked a step unexpectedly), `wait` (a wait ran long), `rate-limit`. The next run meets the same
obstacle unless someone reads this.

**Everything found is this PR's work.** A defect the work turns up in the code it touches or the
path it fixes is fixed in this PR with its own failing test, even when the scope grows: a sibling
of the bug, a second way the same thing fails, a broken caller, a gap the validator or a reviewer
names. Never a follow-up issue for it, and never "found while …, out of scope" in the PR body. Log it
as a discovery. Only a defect in an unrelated subsystem gets its own issue, and the PR says why it
is unrelated. A half fix costs a second branch, review, CI run and release for the same path.

Per logical unit: a failing test first (run it, see it fail for the right reason) → the minimum code
to pass → refactor green → Workflow → Verify on the changed files → commit and push, so the draft
shows it. Never wait for CI here. `/flow:tdd` is the long form.

## Phase 5: Root cause (bug fixes — before Phase 4)

Trace the failing value back to where it was created; `git log -S` / `git blame` for why the code is
the way it is; map every caller; fix at the earliest point the error could be prevented. Every
caller or sibling the trace shows broken the same way is fixed here too
(Phase 4 → Everything found). Never `rescue nil`, a blind `&.`, a presence guard, `find` → `find_by`, or an early return
that hides the cause.

## Phase 6: Verify

All of Workflow → Verify, and the local gate of `/flow:tdd` → Done: the tests for what changed
(Workflow → Specs → changed, else each changed file's tests) when CI runs the full suite, else the
full suite. **Verified** means: the request is met, every acceptance criterion holds and a test
proves it, the fix is at the root cause, and no defect found along the way is left to a follow-up.
A run that may outlast the Bash cap (a full suite, a slow directory) starts detached and is waited
on in the background (`/flow:finish-prs` Phase 3), never in the foreground until the cap cancels it.

## Phase 6.5: Fable validation by rigor

**A stacked branch whose parent landed.** Here and again at the start of Phase 7, a stacked branch
looks up its parent's PR
(`gh pr list --head <parent branch> --state all --json number,state,baseRefName,mergedAt`). Its
parent's PR merged after the `Started:` stamp (none open): replace the `Base:` line with that PR's base
(`origin/<its baseRefName>`; no line when that is `main`), fetch and merge it, and run this phase
from the top against it, and `gh pr edit <PR> --base <its baseRefName>`. Closed unmerged: ask, or park under an orchestrator.

**The tier.** Run
`flow-tools rigor --base <review base> --summary --labels <the issue's labels, comma-separated>`.
It prints `Rigor: <tier> — <why>`. The tier is the highest that any changed path, added-line
signal or label reaches in the rigor file that Workflow → Rigor names, both read at the merge base,
so a change never chooses its own gate. A change that touches that rigor file, adds or removes a
Rigor line in AGENTS.md, or leaves a Workflow Rigor line naming another file or none, is critical
(`config`). When the base has no Rigor line or lacks its file
(first adoption), the working tree's is read, with a warning, and the change is critical too. Every
unknown state prints `critical`: no Rigor line, a bad rigor file, or a git error.

**Overrides.**
- `--rigor <tier>` in the arguments raises the tier.
- A `--rigor` below the computed tier needs `--why "<reason>"`. The PR body then reads
  `Rigor: <lower> (lowered from <computed>: <reason>)`.
- Under `/flow:follow-through` the tier is never lowered.

**Why tiers.** The second model's value is its first read of the change. Confirming a fix of its
own notes rarely finds anything new, so only critical changes pay for it, and a re-run reads only
the delta.

| Tier | The validator |
|---|---|
| **light** | None. Workflow → Verify and the review bot are the gate. |
| **standard** | One pass. PASS WITH NOTES → fix each note you agree with (failing test first for code) and rebut the rest in one line each in the PR body. **No re-run.** |
| **critical** | The full loop. BLOCK or PASS WITH NOTES → fix every blocker and note (failing test first) and run it again. A factually wrong note gets a one-line rebuttal in the PR body. Nothing is accepted as a risk or deferred. |

**Running it, standard and critical.**
- Spawn `flow:fable-validator` with the issue, the acceptance criteria, the base branch (the review
  base without `origin/`) and the tier.
- **While the validator runs,** run no tests, builds or servers in this worktree: they share its test
  database and built assets. Never end a turn waiting on it unless a background task that notifies
  on completion is running (the validator as a background agent); otherwise spawn it in the
  foreground. If it is neither running nor has answered, spawn it again.
- A usage or rate limit on `flow:fable-validator` stops the run, or parks it under an orchestrator,
  logged as `rate-limit`: never another model in its place, never a skipped pass.
- **Snapshot each answer.** The moment an answer arrives, before the first edit it causes, run
  `flow-tools snapshot record --tier <the tier it ran at>`. It records
  the working tree the validator judged, untracked files included, under
  `refs/flow/validated/<branch>`, and leaves the index and the working tree untouched. A fix made
  before the snapshot would count as validated.
- **Every run after the first** reads only the delta. Before each check, run the tier command again
  (a fix can add a critical signal): the tier in force is the higher of it and the tier so far, and
  the validator gets it. A tier lowered with `--why` stays lowered while the command prints no higher than the
  tier it was lowered from. After the last edit, immediately before the spawn, run `flow-tools snapshot check --base <review base> --tier <the tier in force> --labels <the issue's labels, comma-separated; "" for none>`
  and give the validator its output verbatim, the previous answer whole and your rebuttals (a
  disputed finding with no code change can only be withdrawn if the validator sees why). When the
  snapshot cannot stand for what was read (the tier rose, the base was merged in, a rigor-critical
  path is new, and the other cases the README lists), it prints `Validator mode: full — <why>` and
  the validator reads it all.
- On either tier, BLOCK → fix every blocker (failing test first) and run it again. A blocker you
  dispute gets a one-line rebuttal in the PR body instead of a fix, and the validator runs again.
- The loop ends on PASS. It also ends on a PASS WITH NOTES whose notes you rebutted without changing
  code, which on critical means every note was rebutted.
- **No round limit.** An answer that made you change code (a BLOCK you fixed or, on critical, a
  PASS WITH NOTES whose notes you fixed) always earns another run, however many came before. The
  one stop: three BLOCKs in a row answered without a code change (rebuttals), so a disputed BLOCK
  cannot loop. Then ask (interactive) or park (orchestrator).
- On standard and critical, the PR is not marked ready before PASS or PASS WITH NOTES with every note
  fixed or rebutted. Push each fix to the draft. Light is marked ready after Workflow → Verify, with
  no validator.

**The PR body** carries:
- the `Rigor:` line;
- on standard and critical, `Validator: <verdict> at <short head sha> (<mode>)` and the validator's
  "Not verified" list. `<mode>` is `full` or `delta`, from the last answer's `Mode:` line; it never
  carries a sha, because `/flow:finish-prs` measures code changes from the line's last sha.

On standard, fixing a PASS WITH NOTES note changes code after the validated sha. Commit the fixes,
then append `, notes addressed at <short sha of that commit>` to the line. That later sha is the one
`/flow:finish-prs` measures code changes from.

`/flow:finish-prs` reads both lines.

## Phase 7: Finish the PR and mark it ready

**Read `${CLAUDE_PLUGIN_ROOT}/WRITING.md` before writing the body** (and before any reply or comment):
about 2,000 characters of prose, 5 lines a section, one line per check, deviation and rebuttal.

Commit and push what is left; every commit is conventional (`feat(scope): …`) and its body says why.
Then replace the draft's body (`gh pr edit <PR> --body-file <file>`): the `Status:` line stays first, and every
section Workflow → PR contract requires is there, in its order, plus Phase 6.5's
`Rigor:` and `Validator:` lines and `Closes #<n>`. Correct the title and labels when the work moved. The body ends with
`## Deviations & judgment calls`: one line per item in `implementation-notes.md`'s log (not its
estimate), the choice and its because, never the log's wording verbatim ("None — the plan held." if
empty). Under it, `### Harness problems`: the `## Problems` lines as logged (`None.` when empty). Then `/flow:effort <PR> --write` (Skill tool; add
`--estimate <file>` naming where the estimate is when it is not on the issue: the plan file you ran,
or `implementation-notes.md` when Phase 3 wrote it): it puts `## Effort & cost` before the deviations,
and you write its **Where it went** line when a row is outside the estimate. Keep
`implementation-notes.md` until Phase 9: Phase 8 still uses it. A UI change attaches
before/after screenshots (`gh pr comment <n> --attach '<file>#<alt>'`) when the PR contract asks for
them.

The PR is a draft only while you still change it. Once the body, the numbers and the screenshots are in
and nothing is left to push, the `Status:` line goes in one last body edit, and right after it run `gh pr ready <PR>` at once: never wait for CI, the review bot (it often
skips drafts) or the user. It then stays ready (`/flow:finish-prs` 2b′).

## Phase 8: Finish the PR — never merge

Run `/flow:finish-prs <PR>` (Skill tool) in its default mode: merge its base in, then rounds of conflicts →
CI → every review thread (the review bot's included), waiting on CI and the bot between rounds, until
merge-ready. Every finding is fixed or answered in its round. `/flow:lfg` never merges: the user does.
Only an orchestrator's brief (`/flow:follow-through`) runs this phase as
`/flow:finish-prs <PR> automerge`. A blocker outside the repository ends the phase: name it and what
removes it. Between rounds, the budget line runs with `--review <rounds so far>`. A problem met after
the PR opened goes to `## Problems` and to the body's `### Harness problems` (replacing `None.`).
Every wait here follows `/flow:finish-prs` Phase 3: never end a turn waiting on CI, the bot or a
run unless a background task that notifies on completion is running, or `ScheduleWakeup` will wake
you (an interactive session).

## Phase 9: Close-out

Delete `implementation-notes.md` (never the plan file) after Phase 8 ends, also when the close-out was
posted earlier (a `/flow:follow-through` brief posts it once the PR is ready). End the final message with
the following, one line per item (`${CLAUDE_PLUGIN_ROOT}/WRITING.md`):

1. **The decisions, not the diff** — the 3–5 non-obvious choices someone maintaining this must know,
   deviation-log items first.
2. **Three merge-gate questions** the user should be able to answer before merging; offer a
   walkthrough if any is not obvious.
3. **The umbrella, when this is its last open child.** Its parent
   (`gh api 'repos/{owner}/{repo}/issues/<n>/parent' --jq .number`, 404 = none), else the first `#N`
   after `Part of`. When `gh api 'repos/{owner}/{repo}/issues/<umbrella>/sub_issues' --jq '[.[] |
   select(.state == "open" and .number != <n>)] | length'` prints 0, merging closes the issue but not
   the umbrella: give `gh issue close <umbrella> --comment "<#N → #pr per child>"`. Under
   `/flow:follow-through`, leave it out: the orchestrator closes it.
