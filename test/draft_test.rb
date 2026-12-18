# frozen_string_literal: true

# ruby test/draft_test.rb — a PR an agent opens stays a draft until the agent
# is done with it, so nobody merges it while a fix, a CI run or the validator
# is still in flight: a draft cannot be merged, and its readiness is the
# agent's signal that the work is finished.
require "minitest/autorun"

class DraftTest < Minitest::Test
  PLUGINS = File.expand_path("../plugins", __dir__)

  def read(path) = File.read(File.join(PLUGINS, path), encoding: "UTF-8")

  def test_every_skill_that_opens_a_pr_opens_a_draft
    %w[
      flow/skills/lfg/SKILL.md
      rails-app/skills/appsignal-debug/SKILL.md
      rails-app/skills/architect/SKILL.md
      ruby-gem/skills/release/SKILL.md
    ].each do |path|
      text = read(path)

      assert_includes text, "gh pr create --draft", "#{path} opens a PR without --draft"
      refute_match(/gh pr create(?! --draft)/, text, "#{path} has a gh pr create without --draft")
      refute_match(/\*\*ready for review\*\*/, text, "#{path} still opens the PR ready for review")
    end
  end

  def test_finish_prs_marks_the_pr_ready_only_when_the_agent_is_done
    text = read("flow/skills/finish-prs/SKILL.md")

    assert_includes text, "### 2c′. Ready for review"
    assert_includes text, "gh pr ready <PR>"
    assert_includes text, "gh pr ready <PR> --undo"
    assert_match(/isDraft/, text)
  end

  def test_finish_prs_never_merges_or_hands_over_a_draft
    text = read("flow/skills/finish-prs/SKILL.md")

    assert_match(/Not a draft\./, text)
    assert_match(/Merge a draft/, text)
  end

  def test_lfg_and_the_readme_say_when_the_draft_turns_ready
    assert_match(%r{draft until `/flow:finish-prs` 2c′}, read("flow/skills/lfg/SKILL.md"))
    assert_match(/draft/, read("flow/README.md"))
  end
end
