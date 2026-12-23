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
      text = line(notes(estimate: row))
      assert_includes text, expected, row
      assert_equal over, text.include?("(over)"), row
    end
    assert_equal "Budget: 1.4 h elapsed · validator 2 of 1-2",
                 line(notes(estimate: "| Validation passes | 1-2 |"), validator: 2)
    assert_equal "Budget: 1.4 h elapsed · validator 7 of ~6 (over)",
                 line(notes(estimate: "| Validation passes | ~6 |"), validator: 7)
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

  # A leftover notes file from another issue's run is not this run's clock.
  def test_a_stamp_naming_another_issue_prints_nothing
    text = notes(started: "2026-12-10T10:36:00Z (#12)", estimate: FULL)

    assert_nil FlowBudget.line(notes_text: text, issue: 47, now: NOW)
    assert_match(/\ABudget: 1\.4 h of/, FlowBudget.line(notes_text: text, issue: 12, now: NOW))
    assert_match(/\ABudget: 1\.4 h of/, FlowBudget.line(notes_text: text, now: NOW))
    assert_match(/\ABudget: 1\.4 h of/, FlowBudget.line(notes_text: notes(estimate: FULL), issue: 47, now: NOW))
  end

  # The issue's estimate as /flow:effort finds it: the latest comment whose
  # table parses, else the body.
  def test_the_issue_estimate_skips_a_comment_whose_table_does_not_parse
    body = "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n"
    good = "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 3–5 h |\n"
    empty = "## Estimate\n\nTo be decided.\n"
    gh = ->(comments) { ->(*_args) { JSON.generate("body" => body, "comments" => comments.map { |c| { "body" => c } }) } }

    assert_equal body, FlowBudget.issue_text(47, nil, run: gh.call([empty]))
    assert_equal good, FlowBudget.issue_text(47, nil, run: gh.call([good, empty]))
    sized = "## Estimate\n\n| | Estimate |\n|---|---|\n| Size | M |\n"
    assert_equal sized, FlowBudget.issue_text(47, nil, run: gh.call([good, sized]))
    assert_nil FlowBudget.issue_text(47, nil, run: ->(*_args) { nil })
    assert_nil FlowBudget.issue_text(47, nil, run: ->(*_args) { "not json" })
  end

  def test_a_notes_file_with_crlf_line_ends
    text = notes(started: "2026-12-10T10:36:00Z (#47)", estimate: FULL).gsub("\n", "\r\n")

    assert_equal "Budget: 1.4 h of 2–4 h · validator 0 of 1–2 · review 0 of 1–2",
                 FlowBudget.line(notes_text: text, issue: 47, now: NOW)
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
    File.read(File.join(FLOW, "skills", name, "SKILL.md"), encoding: "UTF-8")
  end

  def test_lfg_stamps_the_start_and_prints_the_budget
    lfg = skill("lfg")

    assert_includes lfg, "Started: "
    assert_includes lfg, "flow-tools budget --issue <n>"
    assert_match(/never a stop/i, lfg)
    assert_match(/wall clock/i, lfg)
    assert_match(/every review thread and a defect found in the path \(Phase 4\) are never\s+optional/, lfg)
    assert_match(/time\s+parked, which never shrinks its scope/, lfg)
  end

  # A split renames the run to its first step: the stamp follows, or every
  # later --issue <step> call would find a foreign stamp and print nothing.
  def test_a_split_moves_the_stamp_to_the_step
    assert_match(/rewrite the `Started:` stamp's `\(#<n>\)` to the step's number, keeping the time/, skill("lfg"))
  end

  def test_a_fresh_branch_replaces_any_notes_file
    lfg = skill("lfg")

    assert_match(/When step 3 created the branch, any `implementation-notes\.md` already there is a leftover/, lfg)
    assert_match(/without a stamp gets one prepended/, lfg)
  end

  # The log and the problem list are read by heading: a fresh notes file has
  # both from its first line, or the first entry lands outside them.
  def test_the_notes_file_starts_with_both_sections
    lfg = skill("lfg")

    assert_includes lfg, %q(printf 'Started: %s (#%s)\n\n## Log\n\n## Problems\n')
    assert_match(/a file missing\s+`## Log` or `## Problems` gets the missing heading, `## Problems` last/, lfg)
  end

  def test_lfg_logs_problems_and_copies_them_into_the_pr
    lfg = skill("lfg")

    assert_includes lfg, "## Problems"
    %w[tool-failed credential hook-denied wait rate-limit].each { |kind| assert_includes lfg, "`#{kind}`" }
    assert_includes lfg, "### Harness problems"
  end

  # The notes file lives until the close-out, so Phase 8 still prints the
  # line (with its review rounds) and logs what blocks it after the PR opens.
  def test_lfg_keeps_the_notes_through_phase_8
    lfg = skill("lfg")
    phase8 = lfg[/^## Phase 8.*?(?=^## Phase 9)/m]
    phase9 = lfg[/^## Phase 9.*/m]

    assert_includes phase8, "--review"
    assert_includes phase8, "### Harness problems"
    assert_match(/delete `implementation-notes\.md` \(never the plan file\) after Phase 8 ends, also when the close-out was\s+posted earlier/i, phase9)
    refute_match(/Then delete\s+`implementation-notes\.md`/, lfg[/^## Phase 7.*?(?=^## Phase 8)/m])
  end

  def test_follow_through_briefs_the_estimate_and_collects_problems
    text = skill("follow-through")

    assert_match(/^Estimate: /, text)
    assert_includes text, "\"problems\""
    assert_match(/harness problems.*most frequent first/im, text)
    assert_match(/keep\s+implementation-notes\.md until Phase 8 ends/i, text)
    assert_match(/latest comment whose table parses, else the body/, text)
    assert_includes text, "--json number,title,state,labels,body,comments"
    assert_match(/the PR body's ### Harness problems list once Phase 7 wrote the body, else the `## Problems` of\s+implementation-notes\.md/, text)
    assert_match(/A problem met in Phase 8\s+goes into the PR body's ### Harness problems/, text)
    refute_includes text, "there is no notes file"
    assert_includes text, "\"version\", \"reason\", \"problems\""
    refute_match(/lfg-resume \(skip Phase 0,/, text)
  end

  def test_effort_names_the_problem_count
    effort = skill("effort")

    assert_match(/harness problems/i, effort)
    assert_match(/items of the five kinds/, effort)
    refute_match(/edit, at the top of `implementation-notes\.md`\./, effort)
  end

  # --- the command line -------------------------------------------------------

  SCRIPT = File.expand_path("../plugins/flow/skills/follow-through/budget.rb", __dir__)

  def test_cli_reads_the_notes_file
    Dir.mktmpdir do |dir|
      started = (Time.now.utc - 5400).iso8601
      File.write(File.join(dir, "implementation-notes.md"), notes(started: started, estimate: FULL))
      out, status = Open3.capture2e("ruby", SCRIPT, "--validator", "1", chdir: dir)

      assert status.success?, out
      assert_equal "Budget: 1.5 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n", out.dup.force_encoding("UTF-8")
    end
  end

  def test_cli_estimate_file_is_the_fallback
    Dir.mktmpdir do |dir|
      File.write(File.join(dir, "implementation-notes.md"), notes(started: (Time.now.utc - 600).iso8601))
      File.write(File.join(dir, "plan.md"), "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n")
      out, status = Open3.capture2e("ruby", SCRIPT, "--estimate", "plan.md", chdir: dir)

      assert status.success?, out
      assert_equal "Budget: 10 min of 1–2 h\n", out.dup.force_encoding("UTF-8")
    end
  end

  # The notes hold "2–4 h" and " — ": a run whose shell has no UTF-8 locale
  # still gets its line, from the notes or from an estimate file.
  def test_cli_under_a_c_locale
    Dir.mktmpdir do |dir|
      started = (Time.now.utc - 5400).iso8601
      File.write(File.join(dir, "implementation-notes.md"),
                 notes(started: started, estimate: FULL) + "\n## Problems\n- wait: CI — waited\n")
      env = { "LC_ALL" => "C", "LANG" => "C", "LC_CTYPE" => "C" }
      out, status = Open3.capture2e(env, "ruby", SCRIPT, "--validator", "1", chdir: dir)
      assert status.success?, out
      assert_equal "Budget: 1.5 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n", out.dup.force_encoding("UTF-8")

      File.write(File.join(dir, "implementation-notes.md"), notes(started: started))
      File.write(File.join(dir, "plan.md"), "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n")
      out, status = Open3.capture2e(env, "ruby", SCRIPT, "--estimate", "plan.md", chdir: dir)
      assert status.success?, out
      assert_equal "Budget: 1.5 h of 1–2 h\n", out.dup.force_encoding("UTF-8")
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
