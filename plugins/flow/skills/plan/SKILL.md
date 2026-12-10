---
name: plan
description: Investigate, design and write a self-contained plan — a GitHub issue (default) or docs/plans/ markdown — that /flow:lfg executes without guessing, with the effort estimate its PR is measured against. `upstream <owner/repo> <limitation>` plans a public issue for a library limitation and, for a library we own, carries the fix through to a release and an adoption issue. Read-only on source code.
argument-hint: "issue <feature> | md <feature> | split <issue> [--unattended] | upstream <owner/repo> <limitation> [--unattended] | <feature>"
model: fable
allowed-tools: Bash(*), Read, Grep, Glob, Write, Agent, AskUserQuestion
---

# /flow:plan — design expensive, execute cheap

This runs on the most capable model on purpose: the thinking happens here, execution later on
cheaper ones. That only works if the plan is **self-contained** — an executor with none of this
session must implement it without guessing. Repository facts: `AGENTS.md`, its `## Workflow` section
above all.

| `$ARGUMENTS` starts with | Artifact |
|---|---|
| `issue`, or anything not starting with `md`, `file` or `upstream` | a GitHub issue |
| `md` / `file` | `docs/plans/YYYY-MM-DD-<slug>.md` (date from `date +%F`), left uncommitted |
| `split <issue>` | that issue as the umbrella of one sub-issue per PR — **Split mode** (Phase 4) |
| `upstream <owner/repo>` | an issue on that library's tracker — **Upstream mode** replaces Phases 1–5 |

**Hard constraints:** never edit source code, commit or branch (the only file you write is a plan or
an upstream draft under `docs/plans/`); never reproduce a secret; dedupe first
(`gh issue list --search "<keywords>"`) and extend an existing issue instead of duplicating it.

## Phase 1 — Investigate

When a sweep is wide and mechanical (every caller of a symbol, every file in an area), hand it to an
Explore agent (`model: haiku`; `model: sonnet` when it must read and summarise a whole subsystem),
and run independent sweeps in parallel. Read the load-bearing files yourself. Read whatever AGENTS.md points at for
past decisions (module notes, per-directory CLAUDE.md). `git log` the area: extend recent work, don't
fight it.

## Phase 2 — Unknowns, then interview

List what the request leaves open (defaults, naming, public API or config surface, rollout and
upgrade), the edge cases the code allows, and anything without precedent here. Then `AskUserQuestion`,
one question at a time, highest blast radius first, 2–5 questions (zero is fine when nothing is open),
each with concrete options and a recommended default. Skip anything the code or AGENTS.md answers.
Record answers as `Settled in interview:` bullets. Under `--unattended` (an orchestrator), take the
recommended default and record it as `Assumed:` instead.

## Phase 3 — Design

Two or three candidate approaches with real tradeoffs; pick one, say why the others lost. Respect
every invariant AGENTS.md states (architecture, interactivity, authorization, i18n, testing strategy).
Name the test strategy. A library limitation in the way gets its own `upstream` plan first.

**One PR per issue.** When the approach needs more than one PR (steps that must land and deploy
apart, phases, an XL estimate), split it: an **umbrella** issue (Problem / Goal, Context, Decision,
Out of scope, and a table of its steps) and one **sub-issue per PR**, each a complete plan in the
Phase 4 format with its own estimate. Never one issue whose steps say "one PR each": every PR of
such a plan says `Refs #N`, so none closes it and it outlives its last step.

Then estimate the effort of the chosen approach: the `## Estimate` table and size bands in
`../effort/SKILL.md` → The estimate (beside this skill's directory), calibrated by the command there
against what recent PRs cost. The PR that executes the plan is measured against it (`/flow:effort`),
so name in "Would grow if" the unknown most likely to break it.

## Phase 4 — Emit

```markdown
# <Title>

## Problem / Goal
<What is wrong or missing, who it affects, what done looks like.>

## Context (read these first)
<`path` — why it matters. Self-contained: no "as discussed".>

## Decision
<Chosen approach and why; alternatives and why each lost.>
Settled in interview: <bullets the executor must not re-litigate>

## Implementation steps
<Ordered, small; specs before the code they cover; exact files.>

## Verification gates
<Workflow → Verify and the specs for this change, each with its expected outcome.>

## Estimate
<The table from `../effort/SKILL.md` → The estimate: Size, Active time, Validation passes, Review
rounds, Files, Would grow if.>

## Out of scope
<What an eager executor must not do.>

## Execution
`/flow:lfg <issue-number>` (or `/flow:lfg docs/plans/<file>.md`).
```

Issue: `gh issue create --title … --body-file <file>` (or a single-quoted heredoc), written by
`${CLAUDE_PLUGIN_ROOT}/WRITING.md` → Rules (a plan's length is its content). Labels per
Workflow → PR contract (typically: a plan label, one type, the areas the Context paths map to).

A split plan (Phase 3): create the umbrella, then each step, then attach each as a sub-issue
(`gh api -X POST 'repos/{owner}/{repo}/issues/<umbrella>/sub_issues' -F sub_issue_id=<the step's id
from gh api repos/{owner}/{repo}/issues/<n> --jq .id>`). A step that needs another first says so in a
sentence `/flow:follow-through` reads: `Builds on #N.` A step's first line is `Part of #<umbrella>.`
The umbrella's Execution is `/flow:follow-through <umbrella>`; each step's is `/flow:lfg <step>`.

**Split mode** (`split <n>`, an existing issue whose plan lands as several PRs): #n stays and becomes
the umbrella — rewrite its body to the umbrella shape, keeping its context; never a second umbrella.
Re-runnable: list its sub-issues and `gh issue list --state all --search '"Part of #<n>" in:body'`
first, and create and attach only the steps still missing. `--unattended` (an orchestrator or an
unattended lfg) skips the Phase 2 interview as everywhere else.

## Phase 5 — Handoff

The link (or path), the approach in 2–3 sentences, the estimate's size and active time (each step's,
for a split plan), the execute command. Stop: never implement.

---

## Upstream mode — `upstream <owner/repo> <limitation> [--unattended]`

A limitation, bug or missing feature in a library. The issue is **public**: it says nothing about
this repository, its product, its customers or its domain.

1. **Investigate the library, not the app.** Its source at the installed version (`bundle show <gem>`,
   `node_modules/<pkg>`, the vendored copy), its docs, its changelog. Quote the method or file that
   proves the limitation. Check whether a newer release already fixes it (then the plan is a bump).
2. **Dedupe upstream:** `gh issue list -R <owner/repo> --state all --search "<keywords>"`; extend an
   existing issue with a comment instead of opening a second.
3. **Generalise.** Neutral nouns (a list, an item, a `Widget`); a fresh standalone reproduction, never
   app code, paths, class names, routes, copy, links into this repository or screenshots. Keep numbers
   about the library (bytes, ms, request counts), drop where they were measured.
4. **Design the ask** in the library's own conventions: the proposed API, the alternatives and why
   they lose, the files to touch, the tests to add, the compatibility story — enough for an agent with
   only the library checkout. The ask covers every defect the investigation finds in that code path:
   one issue, never a second one for a sibling found along the way. Interview only when the API choice is genuinely open (never under
   `--unattended`: take the most conservative API and say so).
5. **Draft** to `docs/plans/YYYY-MM-DD-upstream-<repo>-<slug>.md`: Summary, Environment (versions),
   Reproduction, Observed / Expected, Proposed API, Implementation notes, Acceptance criteria,
   Estimate (as in Phase 3, for the library's change), Workaround today.
6. **Scrub.** Read it as a stranger: if it tells them what this repository builds, rewrite it. Then
   run the scrub Workflow → Upstream names (a denylist matcher); it must print nothing. A scrub of
   `none` is valid only in a public repository (nothing private to leak); a private repository
   without one stops at the draft and reports its path.
7. **Emit.**
   - **A library we own** (Workflow → Upstream lists the owners, e.g. `zoolutions/*`): file it,
     `gh issue create -R <owner/repo> --title … --body-file <draft>`, with labels that exist there
     (`gh label list -R <owner/repo>`), never this repository's.
   - **Anyone else's:** stop at the draft; the operator files it. Unattended: report the draft path.
8. **Carry it through (a library we own).**
   - **Adoption issue, here:** `gh issue create` in this repository: "Adopt <library> fix for
     <owner/repo>#<n>: bump to the release that closes it, remove the workaround at <file:line>", with
     the workaround's location, the upstream link and the check that proves the workaround is gone.
     Label it like any plan issue. Comment the upstream link at the workaround in the code
     (the caller does this in its PR).
   - **The fix, upstream:** `--unattended` (an agent under `/flow:follow-through`): do not start it —
     return `{repo, issue, adoption}`; the orchestrator runs it (its Phase 1.4). Interactive: spawn one
     `opus` agent in the library's checkout (`<parent of this repo's root>/<repo name>`, cloned with
     `gh repo clone` if missing), `description: "upstream <repo>#<n>"`: `cd <absolute library path>`
     in every Bash call, `-R <owner/repo>` on every `gh` call, the library's own AGENTS.md; run its
     `/flow:follow-through <n>`, then its Workflow → Release as a patch; report the version. Tell the
     user it is running and where.
9. **Hand off:** the upstream link, the adoption issue, the proposed API in two sentences, the
   workaround in use until the release.
