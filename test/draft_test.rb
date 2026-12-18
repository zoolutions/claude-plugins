# frozen_string_literal: true

# ruby test/draft_test.rb — a PR an agent opens stays a draft until the agent
# is done with it, so nobody merges it while a fix, a CI run or the validator
# is still in flight: a draft cannot be merged, and its readiness is the
# agent's signal that the work is finished.
require "minitest/autorun"

class DraftTest < Minitest::Test
  PLUGINS = File.expand_path("../plugins", __dir__)
  FINISH = "flow/skills/finish-prs/SKILL.md"

  def read(path) = File.read(File.join(PLUGINS, path), encoding: "UTF-8")

  def finish = read(FINISH)

  # Every file under plugins/, so a new skill that opens a PR is held to it too.
  def test_every_gh_pr_create_in_any_plugin_opens_a_draft
    openers = Dir.glob(File.join(PLUGINS, "**", "*.md")).select { File.read(it, encoding: "UTF-8").include?("gh pr create") }

    assert_operator openers.size, :>=, 4, "the four known openers went missing"
    openers.each do |path|
      text = File.read(path, encoding: "UTF-8")

      refute_match(/gh pr create(?! --draft(?:[\s`]|$))/, text, "#{path} has a gh pr create without --draft")
      refute_match(/\*\*ready for review\*\*/, text, "#{path} still opens the PR ready for review")
    end
  end

  def test_the_known_openers_name_the_draft
    %w[
      flow/skills/lfg/SKILL.md
      rails-app/skills/appsignal-debug/SKILL.md
      rails-app/skills/architect/SKILL.md
      ruby-gem/skills/release/SKILL.md
    ].each { assert_includes read(it), "gh pr create --draft", it }
  end

  def test_ready_only_after_the_gates_and_the_validator
    assert_includes finish, "### 2c′. Ready for review"
    # One ordered match: the gates, then the settled notes, then the ready command, in that order.
    assert_match(/### 2c′\. Ready for review.*?\*\*Draft → ready\.\*\* Read on the draft: 2d's gates 1–3 hold, and 2e has run every validator pass.*?every note of a `PASS WITH NOTES`\s+fixed or rebutted.*?Then run `gh pr ready <PR>`\./m, finish)
    assert_equal 1, finish.scan("Then run `gh pr ready <PR>`.").size
    # A standard head changed after its one run is not validated: it stays a draft.
    assert_match(/Standard, once its one run of this\s+invocation is spent, with a code change since: the head is not validated, so it stays a draft/, finish)
    refute_match(/a later\s+change calls for none/, finish)
    assert_match(/2c′ reads gates 1–3 and its own validator condition on the draft/, finish)
  end

  # The bot skips drafts, so nothing is merge-ready until it has seen the head.
  def test_after_ready_the_bot_reviews_before_merge_ready
    assert_match(/\*\*After ready, wait for the bot\.\*\*/, finish)
    assert_match(/the bot has reviewed `headRefOid` in any state/, finish)
    assert_match(/The review bot has reviewed the head\s+\(2c′'s after-ready wait\)/, finish)
    assert_match(/still none → not merge-ready: default mode reports ⚠️ needs-user\s+with `review bot has not reviewed <short sha>`, `automerge` parks \(2f\)/, finish)
  end

  def test_standard_after_its_one_run_parks_instead_of_merging
    assert_match(/park \(2f\)\s+with `standard: validated at <short sha>, changed since`/, finish)
  end

  def test_a_code_change_after_ready_goes_back_to_draft
    assert_match(/first runs `gh pr ready <PR> --undo`, then\s+marks it ready again/, finish)
    # Before the push, not after: 2a's conflict merge and 2c's round each undo first.
    assert_match(/A conflict to resolve on a ready PR you opened: `gh pr ready <PR> --undo` before the merge commit/, finish)
    assert_match(/A ready PR you opened, with anything the round will change code for/, finish)
    assert_match(/`gh pr ready <PR> --undo` first, before any push \(2c′\)\. Then invoke `\/flow:github-review-pr <PR>`/, finish)
    assert_operator finish.index("--undo` first, before any push"), :<, finish.index("### 2c′.")
  end

  def test_someone_elses_draft_is_never_marked_ready
    assert_match(/\*\*Someone else's draft, first\.\*\* Before 2a, `gh pr view <PR> --json isDraft,author`/, finish)
    assert_match(/`automerge` parks it \(2f\) with `draft by <author>`/, finish)
    # Checked before anything that would change the branch.
    assert_operator finish.index("**Someone else's draft, first.**"), :<, finish.index("### 2a.")
  end

  # The undo is for the agent's own PR: a colleague's ready PR is never turned into a draft.
  def test_someone_elses_ready_pr_stays_ready
    assert_match(/Someone else's ready PR\s+stays ready through every round \(never turned into a draft\)/, finish)
    refute_match(/on a ready PR: `gh pr ready <PR> --undo`/, finish)
    refute_match(/^A ready PR with anything/, finish)
  end

  def test_a_draft_is_never_merge_ready_or_merged
    assert_match(/need a ready PR, and one 2c′ marked ready also has its\s+after-ready wait done: a\s+draft is never merge-ready, in either mode/, finish)
    assert_match(/^- Merge a draft, or report one merge-ready/, finish)
    assert_match(/The PR is ready \(2c′\), never a draft: a trigger spent on a draft/, finish)
  end

  def test_lfg_and_the_readme_say_when_the_draft_turns_ready
    assert_match(%r{The PR stays a draft until `/flow:finish-prs` 2c′ marks it ready}, read("flow/skills/lfg/SKILL.md"))
    readme = read("flow/README.md")
    assert_includes readme, "each of your own a draft until its gates and validator hold, then marked ready"
    assert_includes readme, "merge-ready only once the review bot has reviewed that head"
  end
end
