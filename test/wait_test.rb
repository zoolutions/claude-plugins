# frozen_string_literal: true

# ruby test/wait_test.rb — an agent never ends its turn on a wait that nothing
# will wake, a run that may outlast the Bash cap starts detached, and the
# validator never shares a running worktree with its caller. An unattended
# run that ends its turn with nothing in the background stalls until someone
# messages it; a foreground run past the cap is cancelled.
require "minitest/autorun"

class WaitTest < Minitest::Test
  FLOW = File.expand_path("../plugins/flow", __dir__)

  def skill(name)
    File.read(File.join(FLOW, "skills", name, "SKILL.md"), encoding: "UTF-8")
  end

  def agent
    File.read(File.join(FLOW, "agents", "fable-validator.md"), encoding: "UTF-8")
  end

  def phase(text, heading)
    text[/^#+ #{Regexp.escape(heading)}.*?(?=^## |\z)/m] or flunk("no section #{heading}")
  end

  NOTIFIER = /never\s+end\s+a\s+turn\s+waiting.*unless\s+a\s+background\s+task\s+that\s+notifies/im

  def test_finish_prs_phase_3_defines_the_turn_rule_and_the_detached_run
    waiting = phase(skill("finish-prs"), "Phase 3: Waiting")

    assert_match(NOTIFIER, waiting)
    assert_match(/run_in_background/, waiting)
    assert_match(/600000/, waiting)
    assert_match(/detach/i, waiting)
    assert_match(/`takt wait <id>`/, waiting)
  end

  # The interactive wake-up and the merge-ready handover to the user are
  # legitimate turn ends: the rule names waits on a check, a job or an agent.
  def test_the_turn_rule_leaves_the_user_and_scheduled_wakeups_alone
    waiting = phase(skill("finish-prs"), "Phase 3: Waiting")

    assert_match(/a check, a job or an agent/, waiting)
    assert_match(/`ScheduleWakeup` and the default\s+mode's handover to the user are not such waits/, waiting)
    assert_match(/Otherwise wait in the foreground/, waiting)
  end

  # Without Takt the backgrounded run itself is bounded; under Takt the job's
  # own --timeout bounds it, so the timeout rule exempts only its wait.
  def test_the_detached_run_is_bounded_and_its_wait_exempt
    waiting = phase(skill("finish-prs"), "Phase 3: Waiting")

    assert_match(/without it, the run\s+itself goes `run_in_background`,\s+under `timeout <seconds>` \(or `gtimeout`\), at most 2 h/, waiting)
    assert_match(/not the detached run's own wait/, waiting)
    assert_match(/Takt stops a job at\s+its own `--timeout`/, waiting)
    assert_match(/starts detached\s+and is waited on in the background/, waiting)
    assert_match(/One blocking\s+command\s+that\s+ends\s+with\s+the\s+run, not a poll/, waiting)
  end

  def test_lfg_points_at_the_rule_where_it_waits
    lfg = skill("lfg")

    validation = phase(lfg, "Phase 6.5: Fable validation by rigor")
    assert_match(NOTIFIER, validation)
    assert_match(/otherwise spawn it in the\s+foreground/, validation)
    assert_match(/If it is neither running nor has answered, spawn it again/, validation)

    finish = phase(lfg, "Phase 8: Finish the PR")
    assert_match(%r{Phase 8.*?/flow:finish-prs` Phase 3}m, finish)
    assert_match(NOTIFIER, finish)
    assert_includes finish, "ScheduleWakeup", "an interactive lfg wakes on ScheduleWakeup"
  end

  def test_tdd_detaches_a_long_full_suite
    assert_match(/Bash cap.*detach/im, phase(skill("tdd"), "Done"))
  end

  def test_lfg_detaches_a_long_verify_run
    assert_match(/Bash cap.*detach/im, phase(skill("lfg"), "Phase 6: Verify"))
  end

  def test_the_follow_through_brief_carries_both_rules
    brief = skill("follow-through")[/^```\nYou are running issue.*?^```/m]

    assert_match(NOTIFIER, brief)
    assert_match(/detach/i, brief)
    # The timeout clause follows the detached wait and exempts it.
    assert_operator brief.index("starts detached"), :<, brief.index("Anything else backgrounded")
    assert_match(/Every wait on a check, a review or the queue ends on its own/, brief)
    assert_match(%r{notifies on exit \(/flow:finish-prs Phase 3}, brief)
  end

  # Two runs in one worktree share its test database and built assets: one
  # run's cleanup deletes the other's files.
  def test_the_caller_runs_nothing_in_the_worktree_while_the_validator_runs
    [phase(skill("lfg"), "Phase 6.5: Fable validation by rigor"), skill("finish-prs")].each do |text|
      assert_match(/while (the|it) validator runs.*no (tests|specs), builds? or servers/im, text)
    end
    assert_match(/While the validator runs, run no tests.*spawn it in the\s+foreground or as a background agent/m,
                 skill("finish-prs"))
  end

  def test_the_validator_runs_one_job_at_a_time_like_its_caller
    assert_match(/one at a time/, agent)
    assert_match(/detach/i, agent)
    assert_match(/never start a run while your caller/i, agent)
    assert_includes agent, "Your caller runs nothing in this worktree while you run"
    assert_match(/through the machine's job runner when it has one/, agent)
    # Its last message is the verdict: a turn ended on a wait would hand back no answer.
    assert_match(/never answer before every run you started has ended/i, agent)
  end

  # The owner decided a usage limit parks the run: a weaker model in the
  # validator's place would pass changes the gate exists to stop.
  def test_a_usage_limit_parks_and_never_switches_model
    [phase(skill("lfg"), "Phase 6.5: Fable validation by rigor"),
     skill("follow-through")[/^```\nYou are running issue.*?^```/m]].each do |text|
      assert_match(/usage or rate limit.*parks.*never another model/im, text)
    end
    assert_match(/never a skipped pass/, phase(skill("lfg"), "Phase 6.5: Fable validation by rigor"))
    assert_match(/usage or rate limit on it is a blocker \(2f\), never a reason for another model/,
                 skill("finish-prs"))
  end

  # Every caller of the validator carries the shared-worktree and usage-limit rules.
  def test_the_architect_follows_lfg_when_it_runs_the_validator
    architect = File.read(File.expand_path("../plugins/rails-app/skills/architect/SKILL.md", __dir__), encoding: "UTF-8")

    assert_match(%r{as in `/flow:lfg` 6\.5}, architect)
    assert_match(/run no tests, builds or servers in the worktree/, architect)
    assert_match(NOTIFIER, architect)
    assert_match(/usage or rate limit on it stops the run,\s+never another model/, architect)
  end

  def test_the_readme_names_the_rules_and_their_test
    readme = File.read(File.join(FLOW, "README.md"), encoding: "UTF-8")

    assert_includes readme, "`test/wait_test.rb`"
    assert_match(/never ends? (its|a) turn/i, readme)
    assert_includes readme, "ScheduleWakeup"
  end
end
