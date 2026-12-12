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

  # Phase 7's push rewrites the upstream: the base is read back, not resolved again.
  def test_lfg_records_a_stacked_base_and_reads_it_back
    lfg = skill("lfg")

    assert_includes lfg, "`Base: <review base>`"
    assert_match(/a missing line\s+means `origin\/main`/, lfg)
  end

  # A stacked worktree starts on its parent's branch, not on origin/main.
  def test_lfg_keeps_a_prepared_branch_that_equals_its_review_base
    assert_match(/`HEAD` equals the review base/, skill("lfg"))
  end

  def test_lfg_phase_6_5_measures_against_the_review_base
    lfg = skill("lfg")

    assert_includes lfg, "rigor.rb --base <review base> --summary --labels"
    assert_includes lfg, "snapshot.rb check --base <review base> --tier"
    assert_match(/the base branch \(the review\s+base without `origin\/`\)/, lfg)
    refute_match(/(rigor|snapshot)\.rb[^`\n]*--base origin\/main/, lfg)
  end

  def test_lfg_opens_a_stacked_pr_on_its_parent_branch
    lfg = skill("lfg")

    assert_includes lfg, "`git push -u origin HEAD`"
    assert_includes lfg, "`--base <parent branch>`"
  end

  # --- /flow:finish-prs ----------------------------------------------------

  def test_finish_prs_reads_the_base_from_the_pr_each_round
    finish = skill("finish-prs")

    assert_includes finish, "gh pr view <PR> --json baseRefName --jq .baseRefName"
    assert_match(/read\s+afresh each round/, finish)
  end

  def test_finish_prs_measures_and_syncs_against_the_prs_base
    finish = skill("finish-prs")

    assert_includes finish, "git fetch origin <base> --quiet && git merge origin/<base>"
    assert_includes finish, "git merge-tree --write-tree --name-only origin/<base> FETCH_HEAD"
    assert_includes finish, "rigor.rb --base origin/<base> --summary --labels"
    assert_includes finish, "`git diff origin/<base>...HEAD`"
    assert_includes finish, "snapshot.rb check --base origin/<base> --tier"
    refute_includes finish, "--base origin/main"
    refute_includes finish, "git merge origin/main"
  end

  # Merging a stacked PR would land it in its parent's branch.
  def test_finish_prs_never_merges_a_stacked_pr
    finish = skill("finish-prs")

    assert_match(/\*\*A stacked PR\*\* \(its base is not `main`\) is never merged here/, finish)
    assert_includes finish, "`stacked on <base>: merges after #<the parent's PR>`"
  end

  def test_finish_prs_retargets_a_pr_whose_parent_merged
    assert_includes skill("finish-prs"), "`gh pr edit <PR> --base main`"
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
    assert_match(/only unmet prerequisite is such a PR starts\s+\*\*stacked\*\*/, follow)
  end

  # The brief names the base only when stacked, so a default brief is unchanged.
  def test_follow_through_brief_names_the_base_only_when_stacked
    follow = skill("follow-through")

    assert_includes follow, "(branch <branch>)<stacked>"
    assert_match(/`<stacked>` is empty, or for a stacked start/, follow)
    assert_includes follow, "git log <review base>..HEAD"
  end

  def test_follow_through_resume_counts_commits_ahead_of_the_review_base
    refute_match(/commits ahead of `origin\/main`/, skill("follow-through"))
  end

  # --- flow:fable-validator ---------------------------------------------------

  def test_the_validator_diffs_against_the_base_it_is_given
    text = agent
    description = text[/^description: "(.*)"$/, 1]

    assert_includes description, "the diff against the base branch it is given"
    refute_includes description, "the diff against main"
  end
end
