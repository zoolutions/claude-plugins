# frozen_string_literal: true

# ruby test/stacked_base_test.rb — a branch stacked on another open PR's
# branch is measured against that branch, not the default one (#54): the
# tier, the snapshot check and the validator all read only its own commits,
# and a branch cut from the default branch reads exactly as before.
require "minitest/autorun"

class StackedBaseTest < Minitest::Test
  FLOW = File.expand_path("../plugins/flow", __dir__)

  def skill(name)
    File.read(File.join(FLOW, "skills", name, "SKILL.md"), encoding: "UTF-8")
  end

  def agent
    File.read(File.join(FLOW, "agents", "fable-validator.md"), encoding: "UTF-8")
  end

  # --- /flow:lfg ------------------------------------------------------------

  # Resolved once: the PR's base, else HEAD's upstream when it is another
  # branch (the one the work was cut from), else the default branch.
  def test_lfg_resolves_the_review_base_once_in_phase_0
    lfg = skill("lfg")

    assert_includes lfg, "**The review base**"
    assert_includes lfg, "gh pr view <PR> --json baseRefName"
    assert_includes lfg, "git rev-parse --abbrev-ref --symbolic-full-name @{u}"
    assert_match(/else `origin\/main`/, lfg)
    assert_match(/A branch cut from `main` gets `origin\/main`, so every command below reads as it\s+always has/, lfg)
  end

  # Phase 3.5's push rewrites the upstream: the base is read back, not resolved again.
  def test_lfg_records_a_stacked_base_and_reads_it_back
    lfg = skill("lfg")

    assert_includes lfg, "`Base: <review base>`"
    assert_match(/a missing line\s+means `origin\/main`/, lfg)
  end

  # A stacked worktree starts on its parent's branch, not on origin/main.
  def test_lfg_keeps_a_prepared_branch_that_equals_its_review_base
    lfg = skill("lfg")
    flat = lfg.gsub(/\s+/, " ")

    assert_match(/`HEAD` equals the review base/, lfg)
    assert_includes lfg, "Otherwise `git switch -c issue-<number>-<slug> <review base>`"
    assert_includes flat, "A stacked start is `git switch -c issue-<number>-<slug> --track <review base>`"
    assert_includes flat, "and says so: stacked on `<parent branch>`"
    assert_includes flat, "A session left on another issue's branch cuts from that branch's review base (step 1), never from the branch itself"
    assert_includes flat, "`origin/main` for a main-cut branch"
    assert_includes flat, "its parent for a stacked one with a PR or not yet pushed, else `origin/main`"
    refute_includes flat, "stacks the new issue on it."
  end

  def test_lfg_phase_6_5_measures_against_the_review_base
    lfg = skill("lfg")

    assert_includes lfg, "flow-tools rigor --base <review base> --summary --labels"
    assert_includes lfg, "flow-tools snapshot check --base <review base> --tier"
    assert_match(/the base branch \(the review\s+base without `origin\/`\)/, lfg)
    refute_match(/flow-tools (rigor|snapshot)[^`\n]*--base origin\/main/, lfg)
  end

  def test_lfg_opens_a_stacked_pr_on_its_parent_branch
    lfg = skill("lfg")

    assert_includes lfg, "`git push -u origin HEAD`"
    assert_match(/opens its PR with `--base <the `Base:` line's branch>` \(without `origin\/`\), and with no\s+`--base` without the line/, lfg)
    refute_includes lfg, "`--base <parent branch>`"
  end

  # --- /flow:finish-prs ----------------------------------------------------

  def test_finish_prs_reads_the_base_from_the_pr_each_round
    finish = skill("finish-prs")

    assert_includes finish, "gh pr view <PR> --json baseRefName,createdAt"
    assert_match(/read\s+afresh each round/, finish)
  end

  def test_finish_prs_measures_and_syncs_against_the_prs_base
    finish = skill("finish-prs")

    assert_includes finish, "git fetch origin <base> --quiet && git merge origin/<base>"
    assert_includes finish, "git merge-tree --write-tree --name-only origin/<base> FETCH_HEAD"
    assert_includes finish, "flow-tools rigor --base origin/<base> --summary --labels"
    assert_includes finish, "`git diff origin/<base>...HEAD`"
    assert_includes finish, "flow-tools snapshot check --base origin/<base> --tier"
    refute_includes finish, "--base origin/main"
    refute_includes finish, "git merge origin/main"
  end

  # Merging a stacked PR would land it in its parent's branch.
  def test_finish_prs_never_merges_a_stacked_pr
    finish = skill("finish-prs")

    assert_match(/\*\*A PR whose base is not `main`\*\* is never merged here/, finish)
    assert_includes finish, "`stacked on <base>: merges after #<the parent's PR>`"
    assert_includes finish, "`base is <base>, not main`"
  end

  def test_finish_prs_says_the_retarget_costs_one_full_pass
    assert_match(/prints `full — the base was merged in since the snapshot` once/, skill("finish-prs"))
  end

  # --- /flow:follow-through -------------------------------------------------

  # The default start is byte-for-byte what it was.
  def test_follow_through_keeps_the_default_worktree_command
    assert_includes skill("follow-through"),
                    "`git worktree add .claude/worktrees/follow-<N> -b issue-<N>-<slug> origin/main`"
  end

  def test_follow_through_starts_a_dependent_of_a_merge_parked_parent_stacked
    follow = skill("follow-through")

    assert_includes follow, "**parked for its merge**"
    assert_includes follow,
                    "`git worktree add .claude/worktrees/follow-<N> --track -b issue-<N>-<slug> origin/<parent branch>`"
    assert_includes follow, "after the same leftover `issue-<N>-*` branch rule as above"
    assert_match(/only unmet prerequisite is such a PR starts\s+\*\*stacked\*\*/, follow)
    assert_match(/its base is `main` or an open PR's head branch/, follow)
    assert_match(/for a stacked parent, also its own parent's merge/, follow)
  end

  # The brief names the base only when stacked, so a default brief is unchanged.
  def test_follow_through_brief_names_the_base_only_when_stacked
    follow = skill("follow-through")

    assert_includes follow, "(branch <branch>)<stacked>"
    assert_match(/`<stacked>` is empty, or for a stacked start/, follow)
    assert_includes follow, "git log <review base>..HEAD"
  end

  def test_follow_through_resume_counts_commits_ahead_of_the_review_base
    follow = skill("follow-through")

    refute_match(/commits ahead of `origin\/main`/, follow)
    assert_includes follow, "commits ahead of its review base"
    assert_match(/worktree with nothing ahead of its review base is stale/, follow)
  end

  # GitHub links `Closes #N` only on a PR based on the default branch, so a
  # resumed run finds a stacked child's PR by its head branch.
  def test_follow_through_finds_a_stacked_pr_by_its_head_branch
    follow = skill("follow-through")

    assert_includes follow, %q{select(.headRefName | startswith("issue-<N>-"))}
    refute_includes follow, %q{select(.baseRefName != "main")}
  end

  # --- what "stacked" means, and a parent that merges mid-run ---------------

  def test_lfg_defines_stacked_as_a_review_base_other_than_main
    assert_match(/A branch is \*\*stacked\*\* when its review base is not `origin\/main`/, skill("lfg"))
  end

  def test_lfg_drops_the_stack_when_the_parent_merged_mid_run
    lfg = skill("lfg")

    assert_match(/parent's PR merged after the `Started:` stamp/, lfg)
    assert_match(/replace the `Base:` line with that PR's base/, lfg)
    # The draft is open by then: it is retargeted, not opened on another base.
    assert_includes lfg, "`gh pr edit <PR> --base <its baseRefName>`"
  end

  def test_lfg_phase_8_merges_the_base_in
    lfg = skill("lfg")

    assert_match(/default mode: merge its base in/, lfg)
    refute_match(/default mode: merge main in/, lfg)
  end

  # A long-lived branch that was once a PR head is not a parent: only a PR
  # merged after this one opened is, and the child moves to that PR's base.
  def test_finish_prs_retargets_only_after_a_parent_that_merged_after_it_opened
    finish = skill("finish-prs")

    assert_match(/`mergedAt` later than this PR's `createdAt`/, finish)
    assert_includes finish, "`gh pr edit <PR> --base <that PR's baseRefName>`"
    assert_match(/re-save the body/, finish)
  end

  def test_finish_prs_calls_a_pr_stacked_only_while_its_parent_is_open
    assert_match(/\*\*stacked\*\* when an open PR has `<base>` as its head/, skill("finish-prs"))
  end

  # --- flow:fable-validator ---------------------------------------------------

  def test_the_validator_diffs_against_the_base_it_is_given
    text = agent
    description = text[/^description: "(.*)"$/, 1]

    assert_includes description, "the diff against the base branch it is given"
    refute_includes description, "the diff against main"
    assert_includes text, %q{git diff "origin/$base...HEAD"}
    refute_match(/git diff "?origin\/main\.\.\.HEAD/, text)
  end
end
