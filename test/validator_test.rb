# frozen_string_literal: true

# ruby test/validator_test.rb — the validator answers alone on every tier: a
# Fable advisor behind a Fable validator is the same read again at full price.
require "minitest/autorun"

class ValidatorTest < Minitest::Test
  AGENT = File.expand_path("../plugins/flow/agents/fable-validator.md", __dir__)

  def test_it_never_calls_the_advisor
    assert_includes File.read(AGENT), "Never call the advisor tool, on any tier"
  end

  def test_it_no_longer_defers_to_the_harness
    refute_includes File.read(AGENT), "use it as the harness says"
  end

  def test_no_line_conditions_the_advisor_on_a_tier
    conditioned = File.readlines(AGENT).grep(/advisor/i).grep(/`(light|standard|critical)`/)

    assert_empty conditioned, "the advisor is conditioned on a tier"
  end
end
