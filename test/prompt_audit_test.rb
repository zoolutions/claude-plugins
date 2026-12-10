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
    assert_match(/\*\*Verified\*\* means: the request is met/, lfg)
    refute_match(/\*\*Done\*\* means/, lfg)
  end

  # A delegation line on a Fable-pinned skill says when a sub-agent pays.
  def test_plan_delegates_only_wide_mechanical_sweeps
    plan = skill("plan")

    refute_includes plan, "Delegate mechanical sweeps"
    assert_match(/When a sweep is wide and mechanical/, plan)
  end

  # Labels a script or another skill parses keep their writer: the sentence
  # that tells the skill to write it, not a mention elsewhere.
  def test_parsed_labels_are_still_written
    lfg = skill("lfg")
    finish = skill("finish-prs")

    assert_includes lfg, "**The PR body** carries:\n- the `Rigor:` line;"
    assert_match(/plus Phase 6\.5's\s+`Rigor:` and `Validator:` lines/, lfg)
    assert_includes lfg, "`Validator: <verdict> at <short head sha> (<mode>)`"
    assert_match(/None \(a plan\s+written before plans had one, an issue without a plan, a description\): write one now/, lfg)
    assert_match(/Then `\/flow:effort <PR> --write` \(Skill tool; add/, lfg)
    assert_includes finish, "rewrite the line when the tier rose"
    assert_includes finish, "`Validator: <verdict> at <short sha> (<mode>)`"
    assert_match(/Then the final numbers: `\/flow:effort <PR> --write`/, finish)
    assert_includes skill("plan"), "## Estimate\n<The table from"
    assert_includes skill("effort"), "<!-- flow:effort:start -->"
  end

  # Pressure language: a boundary at normal volume, bold where it matters.
  def test_no_caps_emphasis_in_flow_text
    files = Dir.glob(File.join(FLOW, "**", "*.md"))
    refute_empty files
    files.each do |path|
      refute_match(/\b(NOT|SKIP|NEVER|MUST|ALWAYS|CRITICAL|IMPORTANT)\b/, File.read(path, encoding: "UTF-8"), path)
    end
  end

  # A re-raised finding is settled only while its fix still holds at the head.
  def test_a_re_raise_is_settled_only_while_the_fix_holds
    [skill("finish-prs"), skill("github-review-comments")].each do |text|
      assert_match(/while that fix or answer still holds at the head/, text)
    end
  end

  def test_the_readme_dates_the_audit
    assert_match(/prompt audit .*\d{4}-\d{2}-\d{2}.*re-run after (each|every) model\s+release/im,
                 File.read(File.join(FLOW, "README.md"), encoding: "UTF-8"))
  end
end
