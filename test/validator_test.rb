# frozen_string_literal: true

# ruby test/validator_test.rb — the validator answers alone on every tier: a
# Fable advisor behind a Fable validator is the same read again at full price.
# Its re-runs read the delta since the last validated snapshot.
require "minitest/autorun"

class ValidatorTest < Minitest::Test
  AGENT = File.expand_path("../plugins/flow/agents/fable-validator.md", __dir__)

  def test_it_never_calls_the_advisor
    assert_includes File.read(AGENT), "Never call the advisor tool, on any tier"
  end

  def test_it_no_longer_defers_to_the_harness
    refute_includes File.read(AGENT), "use it as the harness says"
  end

  # Delta re-runs (#45): a later pass reads what changed since the snapshot
  # the caller recorded, and says which mode ran so /flow:effort can count it.
  def test_it_answers_with_its_mode_under_the_verdict
    text = File.read(AGENT)

    assert_includes text, "`Mode: full` or `Mode: delta since <short sha>`"
  end

  def test_a_delta_pass_needs_the_snapshot_check_and_the_previous_answer
    text = File.read(AGENT)

    assert_includes text, "`Validator mode: delta since`"
    assert_includes text, "the previous answer"
    assert_match(/otherwise.*full pass/i, text)
  end

  def test_a_delta_pass_settles_every_earlier_finding
    assert_match(/each earlier Blocker, Risk and note.*fixed.*not fixed/i, File.read(AGENT))
  end

  def test_lfg_records_a_snapshot_after_each_answer
    lfg = File.read(File.expand_path("../plugins/flow/skills/lfg/SKILL.md", __dir__))

    assert_includes lfg, "skills/lfg/snapshot.rb record"
    assert_includes lfg, "skills/lfg/snapshot.rb check"
  end

  def test_finish_prs_follows_the_same_mode_rules
    finish = File.read(File.expand_path("../plugins/flow/skills/finish-prs/SKILL.md", __dir__))

    assert_includes finish, "skills/lfg/snapshot.rb record"
    assert_includes finish, "skills/lfg/snapshot.rb check"
  end

  def test_no_line_conditions_the_advisor_on_a_tier
    conditioned = File.readlines(AGENT).grep(/advisor/i).grep(/`(light|standard|critical)`/)

    assert_empty conditioned, "the advisor is conditioned on a tier"
  end
end
