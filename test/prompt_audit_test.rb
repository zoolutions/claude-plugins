# frozen_string_literal: true

# ruby test/prompt_audit_test.rb — the flow skills state goals and completion
# criteria, not how to think (a prompt audit, re-run after each model
# release), and every line a script or skill reads back is still written.
require "minitest/autorun"

class PromptAuditTest < Minitest::Test
  FLOW = File.expand_path("../plugins/flow", __dir__)

  def skill(name)
    File.read(File.join(FLOW, "skills", name, "SKILL.md"), encoding: "UTF-8")
  end

  # Reasoning scaffolds written for older models: the model checks and plans
  # on its own, so these lines cost tokens on every run and add nothing.
  def test_lfg_has_no_reasoning_scaffolds
    lfg = skill("lfg")

    refute_includes lfg, "Comprehension gate"
    refute_includes lfg, "Do not go on until you can"
    refute_match(/five whys/i, lfg)
    refute_match(/re-read the request/i, lfg)
  end

  # What replaced them: the goal and when it is met.
  def test_lfg_states_goals_and_completion_criteria
    lfg = skill("lfg")

    assert_includes lfg, "Write acceptance criteria as GIVEN / WHEN / THEN"
    assert_match(/the code path or data flow the change goes through/, lfg)
    assert_match(/fix at the earliest point the error could be prevented/, lfg)
    assert_match(/\*\*Done\*\* means/, lfg)
  end

  # A delegation line on a Fable-pinned skill says when a sub-agent pays.
  def test_plan_delegates_only_wide_mechanical_sweeps
    plan = skill("plan")

    refute_includes plan, "Delegate mechanical sweeps"
    assert_match(/When a sweep is wide and mechanical/, plan)
  end

  # Labels a script or another skill parses keep their writer.
  def test_parsed_labels_are_still_written
    lfg = skill("lfg")
    finish = skill("finish-prs")

    assert_includes lfg, "Rigor: <tier>"
    assert_includes lfg, "`Validator: <verdict> at <short head sha> (<mode>)`"
    assert_includes finish, "`Validator: <verdict> at <short sha> (<mode>)`"
    assert_includes lfg, "/flow:effort <PR> --write"
    assert_includes skill("plan"), "## Estimate"
    assert_includes skill("effort"), "<!-- flow:effort:start -->"
  end

  def test_the_readme_dates_the_audit
    assert_match(/prompt audit .*\d{4}-\d{2}-\d{2}.*re-run after (each|every) model\s+release/im,
                 File.read(File.join(FLOW, "README.md"), encoding: "UTF-8"))
  end
end
