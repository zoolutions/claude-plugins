# frozen_string_literal: true

# ruby test/budget_test.rb — the flow budget line: elapsed time and passes
# against the estimate, from implementation-notes.md. Stdlib only, like the script.
require "minitest/autorun"
require "open3"
require "time"
require "tmpdir"
require_relative "../plugins/flow/skills/follow-through/budget"

class BudgetTest < Minitest::Test
  NOW = Time.iso8601("2026-12-10T12:00:00Z")

  def notes(started: "2026-12-10T10:36:00Z", estimate: nil)
    text = +""
    text << "Started: #{started}\n\n" if started
    text << "# Implementation notes\n\n## Log\n- Deviation: none yet\n"
    text << "\n## Estimate\n\n| | Estimate |\n|---|---|\n#{estimate}\n" if estimate
    text
  end

  def line(text, estimate_text: nil, validator: 0, review: 0, now: NOW)
    FlowBudget.line(notes_text: text, estimate_text: estimate_text, validator: validator, review: review, now: now)
  end

  FULL = "| Size | M |\n| Active time | 2–4 h |\n| Validation passes | 1–2 |\n| Review rounds | 1–2 |\n"

  def test_the_whole_line
    assert_equal "Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2",
                 line(notes(estimate: FULL), validator: 1)
  end

  def test_minutes_under_an_hour
    assert_equal "Budget: 24 min of 2–4 h · validator 0 of 1–2 · review 0 of 1–2",
                 line(notes(started: "2026-12-10T11:36:00Z", estimate: FULL))
  end

  # Every range form the estimate allows (/flow:effort → The estimate): the
  # line quotes the estimate as written and compares against its parsed bounds.
  def test_each_range_form
    {
      "| Active time | 2–4 h |" => ["of 2–4 h", false],
      "| Active time | 1 to 3 h |" => ["of 1 to 3 h", false],
      "| Active time | ~6 h |" => ["of ~6 h", false],
      "| Active time | 45 min |" => ["of 45 min (over)", true],
      "| Active time | 45 min–1.5 h |" => ["of 45 min–1.5 h", false],
      "| Active time | 30–90 min |" => ["of 30–90 min", false],
      "| Active time | 30–60 min |" => ["of 30–60 min (over)", true]
    }.each do |row, (expected, over)|
      assert_includes line(notes(estimate: row)), expected, row
      assert_equal over, FlowBudget.over?(notes(estimate: row), nil, validator: 0, review: 0, now: NOW), row
    end
    assert_equal "Budget: 1.4 h elapsed · validator 3 of 1 to 3",
                 line(notes(estimate: "| Validation passes | 1 to 3 |"), validator: 3)
    assert_includes line(notes(estimate: "| Review rounds | ~2 |"), review: 3), "review 3 of ~2 (over)"
  end

  def test_an_unparsable_estimate_row_is_left_out
    assert_equal "Budget: 1.4 h elapsed (no estimate)", line(notes(estimate: "| Active time | a while |"))
  end

  def test_past_the_estimate_is_marked_and_never_stops
    text = notes(started: "2026-12-10T07:00:00Z", estimate: FULL)

    assert_equal "Budget: 5.0 h of 2–4 h (over) · validator 3 of 1–2 (over) · review 0 of 1–2",
                 line(text, validator: 3)
    assert FlowBudget.over?(text, nil, validator: 3, review: 0, now: NOW)
    refute FlowBudget.over?(notes(estimate: FULL), nil, validator: 1, review: 0, now: NOW)
  end

  def test_no_estimate_prints_elapsed_only
    assert_equal "Budget: 1.4 h elapsed (no estimate)", line(notes)
  end

  def test_the_estimate_falls_back_to_the_issue
    issue = "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n"

    assert_equal "Budget: 1.4 h of 1–2 h", line(notes, estimate_text: issue)
  end

  def test_the_notes_estimate_wins_over_the_issue
    issue = "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 8–9 h |\n"

    assert_includes line(notes(estimate: FULL), estimate_text: issue), "of 2–4 h"
  end

  def test_rows_the_estimate_lacks_are_left_out
    assert_equal "Budget: 1.4 h of 2–4 h · review 1 of 1–2",
                 line(notes(estimate: "| Active time | 2–4 h |\n| Review rounds | 1–2 |"), review: 1)
  end

  def test_a_missing_start_prints_nothing
    assert_nil line(notes(started: nil, estimate: FULL))
    assert_nil line(nil)
    assert_nil line(notes(started: "yesterday-ish", estimate: FULL))
  end

  def test_a_start_in_the_future_prints_nothing
    assert_nil line(notes(started: "2026-12-10T13:00:00Z", estimate: FULL))
  end

  # --- the skills that use it ---------------------------------------------------

  FLOW = File.expand_path("../plugins/flow", __dir__)

  def skill(name)
    File.read(File.join(FLOW, "skills", name, "SKILL.md"))
  end

  def test_lfg_stamps_the_start_and_prints_the_budget
    lfg = skill("lfg")

    assert_includes lfg, "Started: "
    assert_includes lfg, "skills/follow-through/budget.rb"
    assert_match(/never a stop/i, lfg)
  end

  def test_lfg_logs_problems_and_copies_them_into_the_pr
    lfg = skill("lfg")

    assert_includes lfg, "## Problems"
    %w[tool-failed credential hook-denied wait rate-limit].each { |kind| assert_includes lfg, "`#{kind}`" }
    assert_includes lfg, "### Harness problems"
  end

  def test_follow_through_briefs_the_estimate_and_collects_problems
    text = skill("follow-through")

    assert_match(/^Estimate: /, text)
    assert_includes text, "\"problems\""
    assert_match(/harness problems.*most frequent first/im, text)
  end

  def test_effort_names_the_problem_count
    assert_match(/harness problems/i, skill("effort"))
  end

  # --- the command line -------------------------------------------------------

  SCRIPT = File.expand_path("../plugins/flow/skills/follow-through/budget.rb", __dir__)

  def test_cli_reads_the_notes_file
    Dir.mktmpdir do |dir|
      started = (Time.now.utc - 5400).iso8601
      File.write(File.join(dir, "implementation-notes.md"), notes(started: started, estimate: FULL))
      out, status = Open3.capture2e("ruby", SCRIPT, "--validator", "1", chdir: dir)

      assert status.success?, out
      assert_equal "Budget: 1.5 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n", out
    end
  end

  def test_cli_estimate_file_is_the_fallback
    Dir.mktmpdir do |dir|
      File.write(File.join(dir, "implementation-notes.md"), notes(started: (Time.now.utc - 600).iso8601))
      File.write(File.join(dir, "plan.md"), "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n")
      out, status = Open3.capture2e("ruby", SCRIPT, "--estimate", "plan.md", chdir: dir)

      assert status.success?, out
      assert_equal "Budget: 10 min of 1–2 h\n", out
    end
  end

  def test_cli_without_notes_prints_nothing_and_exits_zero
    Dir.mktmpdir do |dir|
      out, status = Open3.capture2e("ruby", SCRIPT, chdir: dir)

      assert status.success?
      assert_empty out
    end
  end

  def test_cli_usage_error
    _out, status = Open3.capture2e("ruby", SCRIPT, "--validator", "many")
    assert_equal 2, status.exitstatus
  end
end
