# frozen_string_literal: true

# ruby test/writing_test.rb — every flow skill that writes on GitHub points at
# the one writing rule, so a new writer cannot drift back to transcripts.
require "minitest/autorun"

class WritingTest < Minitest::Test
  FLOW = File.expand_path("../plugins/flow", __dir__)
  RULE = File.join(FLOW, "WRITING.md")
  WRITERS = %w[lfg finish-prs follow-through github-review-comments effort plan].freeze

  def test_the_rule_exists_and_sets_budgets
    text = File.read(RULE)

    assert_match(/^## Budgets$/, text)
    assert_match(/Fixed in <sha>\./, text)
  end

  def test_every_writer_points_at_the_rule
    WRITERS.each do |skill|
      text = File.read(File.join(FLOW, "skills", skill, "SKILL.md"))

      assert_includes text, "${CLAUDE_PLUGIN_ROOT}/WRITING.md", "#{skill} does not point at WRITING.md"
    end
  end

  # The problems list is read back by /flow:effort and /flow:follow-through:
  # the line budget never cuts it.
  def test_the_problems_list_is_exempt_from_the_budgets
    assert_includes File.read(RULE, encoding: "UTF-8"), "the `### Harness problems` list"
  end

  def test_the_rule_stays_short
    assert_operator File.readlines(RULE).size, :<=, 60, "WRITING.md must obey its own budget"
  end
end
