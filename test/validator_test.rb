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

  # ~90% of Fable use is this agent; an unset effort inherits the caller's.
  # Medium trims per-run reasoning and never changes the model.
  def test_it_runs_on_fable_at_medium_effort
    front = File.read(AGENT)[/\A---\n(.*?)\n---/m, 1]

    assert_match(/^model: fable\neffort: medium$/, front)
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
    assert_match(/each earlier Blocker, Risk and note.*fixed.*not fixed.*withdrawn/i, File.read(AGENT))
  end

  # A rebutted BLOCK with no code change is a delta of nothing: without a way
  # to withdraw it, the validator would have to BLOCK again until the loop stops.
  def test_callers_pass_the_rebuttals_with_the_previous_answer
    %w[lfg finish-prs].each do |skill|
      text = File.read(File.expand_path("../plugins/flow/skills/#{skill}/SKILL.md", __dir__))

      assert_match(/previous answer whole and your rebuttals/, text, skill)
    end
  end

  # Process items are listed in step 4 of "What you do"; step 3 is the criteria.
  def test_not_verified_points_at_the_process_items_step
    assert_includes File.read(AGENT, encoding: "UTF-8"), "every process or contract item you noticed (step 4)"
  end

  def test_a_delta_answer_carries_the_earlier_not_verified_items
    assert_match(/repeats every earlier \*\*Not verified\*\* item that still stands/, File.read(AGENT))
  end

  def test_finish_prs_prunes_the_snapshot_of_a_deleted_branch
    finish = File.read(File.expand_path("../plugins/flow/skills/finish-prs/SKILL.md", __dir__))

    assert_includes finish, "skills/lfg/snapshot.rb prune"
  end

  def test_lfg_records_a_snapshot_after_each_answer
    lfg = File.read(File.expand_path("../plugins/flow/skills/lfg/SKILL.md", __dir__))

    assert_includes lfg, "skills/lfg/snapshot.rb record"
    assert_includes lfg, "skills/lfg/snapshot.rb check"
  end

  # The check decides on the labels and the tier in force; record keeps the
  # tier it was judged at. Both skills pass them on every call.
  def test_both_skills_pass_the_tier_and_the_labels
    %w[lfg finish-prs].each do |skill|
      text = File.read(File.expand_path("../plugins/flow/skills/#{skill}/SKILL.md", __dir__))

      assert_match(/snapshot\.rb record --tier </, text, skill)
      assert_match(/snapshot\.rb check --base (<review base>|origin\/<base>) --tier <[^>]+> --labels </, text, skill)
    end
  end

  # A fix can add a critical signal to a file the last pass saw: the tier in
  # force is classified again before each check, never carried over.
  def test_lfg_classifies_again_before_each_check
    lfg = File.read(File.expand_path("../plugins/flow/skills/lfg/SKILL.md", __dir__))

    assert_match(/before each check, run the tier command again/i, lfg)
    assert_match(/the tier in force is the higher of it and the tier so far/, lfg)
  end

  # A --rigor lowering with --why holds while the computed tier is no higher
  # than the one it was lowered from, as in finish-prs 2e.
  def test_a_lowered_tier_stays_lowered_across_re_runs
    lfg = File.read(File.expand_path("../plugins/flow/skills/lfg/SKILL.md", __dir__))

    assert_match(/A tier lowered with `--why` stays lowered while the command prints no higher than the\s+tier it was lowered from/, lfg)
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
