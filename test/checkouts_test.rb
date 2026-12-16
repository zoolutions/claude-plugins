# frozen_string_literal: true

# ruby test/checkouts_test.rb — one canonical checkout per repository,
# worktrees only inside it, and a sweep on every run's way out (#58). Every
# skill that finds a repository or makes a worktree points at the one rule,
# so a new skill cannot drift back to sibling clones or sibling worktrees.
require "minitest/autorun"

class CheckoutsTest < Minitest::Test
  ROOT = File.expand_path("..", __dir__)
  PLUGINS = File.join(ROOT, "plugins")
  FLOW = File.join(PLUGINS, "flow")
  RULE = File.join(FLOW, "CHECKOUTS.md")
  SWEEP = "skills/worktrees/worktrees.rb --json"

  def read(path)
    File.read(path, encoding: "UTF-8")
  end

  def skill(plugin, name)
    read(File.join(PLUGINS, plugin, "skills", name, "SKILL.md"))
  end

  def flat(text)
    text.gsub(/\s+/, " ")
  end

  # --- the rule ------------------------------------------------------------------

  def test_the_rule_has_its_three_sections
    text = read(RULE)

    assert_match(/^## Where a repository lives$/, text)
    assert_match(/^## One clone per repository$/, text)
    assert_match(/^## Worktree lifecycle$/, text)
  end

  def test_the_rule_names_the_path_the_origin_check_and_the_removal_guards
    text = read(RULE)

    assert_includes text, "~/Code/<owner>/<repo>"
    assert_includes text, "git -C <path> remote get-url origin"
    assert_includes text, "headRefOid"
    assert_includes text, "never `--force`"
  end

  def test_the_rule_keeps_numbered_parallel_clones
    text = flat(read(RULE))

    assert_includes text, "`<repo>-2`"
    assert_match(/never removes one/, text)
  end

  def test_the_rule_stays_short
    assert_operator File.readlines(RULE).size, :<=, 62, "CHECKOUTS.md must stay within 62 lines"
  end

  # --- the skills that find a repository or sweep ----------------------------------

  def test_follow_through_and_plan_find_libraries_by_the_rule
    [skill("flow", "follow-through"), skill("flow", "plan")].each do |text|
      assert_includes text, "${CLAUDE_PLUGIN_ROOT}/CHECKOUTS.md"
      refute_includes text, "parent of this repo's root"
    end
  end

  def test_finish_prs_and_follow_through_sweep
    [skill("flow", "finish-prs"), skill("flow", "follow-through")].each do |text|
      assert_includes text, SWEEP
    end
  end

  def test_follow_through_sweeps_at_entry_and_close_out
    text = skill("flow", "follow-through")
    entry = text[/^### 0\.5 .*?(?=^### 0\.6)/m]
    close = text[/^## Phase 2: Close out.*?(?=^## Never)/m]

    assert_includes entry, SWEEP
    assert_includes close, SWEEP
    assert_match(/kept: dirty/, close)
  end

  def test_finish_prs_sweeps_before_the_first_pr_and_before_the_report
    text = skill("flow", "finish-prs")
    first = flat(text[/^## Phase 1: .*?(?=^## Phase 2)/m])
    report = flat(text[/^## Phase 4: Report.*?(?=^## Never)/m])

    assert_includes first, SWEEP
    assert_includes first, "Under a `/flow:follow-through` brief, skip this sweep"
    assert_includes report, "The sweep again (Phase 1) before the report"
    assert_includes report, "the next run's sweep removes it then (`/flow:worktrees` only prints the commands)"
    assert_includes report, "`finish-292 kept: open-pr`"
  end

  # The orchestrator sweeps; its agents never do, or they would remove a
  # sibling's merged worktree before the orchestrator books it.
  def test_follow_through_agents_leave_the_sweep_to_the_orchestrator
    text = skill("flow", "follow-through")
    brief = flat(text[/^```\nYou are running issue.*?^```/m])
    entry = flat(text[/^### 0\.5 .*?(?=^### 0\.6)/m])

    assert_includes brief, "Skip its worktree sweeps (its Phase 1 and Phase 4): this orchestrator sweeps"
    assert_includes entry, "classified `resume-worktree` or `resume-pr`"
    assert_includes entry, "A dry run only prints what it would remove"
    assert_includes entry, "a `#` line only quotes it"
    assert_includes flat(text), "a worktree or branch already gone was swept: go on"
  end

  def test_a_mismatched_library_checkout_parks
    text = flat(skill("flow", "follow-through")[/^### 1\.4 .*?(?=^## Phase 2)/m])

    assert_includes text, "books that upstream entry `needs-user` with the path and the origin found"
    assert_includes flat(skill("flow", "plan")), "(per `${CLAUDE_PLUGIN_ROOT}/CHECKOUTS.md` → Where a repository lives)"
  end

  def test_the_rule_keeps_what_the_script_keeps
    text = flat(read(RULE))

    assert_includes text, "not locked"
    assert_includes text, "no rebase, merge, cherry-pick, revert or bisect is stopped in it"
    assert_includes text, "Only a worktree under `.claude/worktrees/` gets commands"
    assert_includes text, "their agents never sweep"
    assert_includes text, "must equal `<owner>/<repo>`, ignoring case"
    assert_includes text, "most of whose repositories belong to that owner"
    assert_includes text, "for a detached `HEAD`, the PR whose head it is"
    assert_includes text, "no PR is open and `HEAD` is an ancestor of `origin/<default>`"
  end

  def test_finish_prs_leaves_a_given_worktree_to_its_creators_sweep
    text = flat(skill("flow", "finish-prs"))

    assert_includes text, "a worktree you were given is left to its creator's sweep"
    refute_includes text, "belongs to its creator"
  end

  def test_the_worktrees_skill_is_read_only_and_runs_the_script
    text = skill("flow", "worktrees")

    assert_match(/^name: worktrees$/, text)
    assert_match(/^description: .*read-only/i, text)
    assert_match(/^model: haiku$/, text)
    assert_match(/^allowed-tools: Bash\(ruby:\*\), Read$/, text)
    assert_includes text, "ruby ${CLAUDE_PLUGIN_ROOT}/skills/worktrees/worktrees.rb $ARGUMENTS"
    assert_includes text, "${CLAUDE_PLUGIN_ROOT}/CHECKOUTS.md"
  end

  # --- every plugin's Markdown -----------------------------------------------------

  def markdown
    Dir.glob(File.join(PLUGINS, "**", "*.md")).sort
  end

  def test_no_sibling_worktrees_anywhere
    markdown.each do |path|
      refute_includes read(path), "git worktree add ../", path
    end
  end

  def test_clones_only_by_the_rule_or_the_throw_away_release_clone
    allowed = [RULE, File.join(PLUGINS, "ruby-gem", "skills", "release", "SKILL.md")]
    markdown.each do |path|
      next if allowed.include?(path)

      refute_match(/gh repo clone|git clone/, read(path), path)
    end
    assert_includes read(allowed.last), "mktemp -d"
  end

  def test_appsignal_debug_keeps_its_worktree_inside_the_clone
    text = skill("rails-app", "appsignal-debug")

    assert_includes text, "git worktree add .claude/worktrees/fix-<error-slug> -b fix/<error-slug> origin/main"
    assert_includes flat(text[/^## Report.*/m]), "`.claude/worktrees/fix-<error-slug>`, kept until its PR merges"
  end

  def test_the_release_clone_is_removed_on_every_exit
    text = flat(skill("ruby-gem", "release"))

    assert_match(/removed \(`rm -rf`\) on every exit, `needs-user` included/, text)
  end

  # --- listings --------------------------------------------------------------------

  def test_every_listing_names_the_command
    [File.join(FLOW, "README.md"), File.join(FLOW, ".claude-plugin", "plugin.json"),
     File.join(ROOT, ".claude-plugin", "marketplace.json")].each do |path|
      assert_includes read(path), "/flow:worktrees", path
    end
    flow_row = read(File.join(ROOT, "README.md")).lines.find { |line| line.start_with?("| [`flow`]") }
    assert_includes flow_row, "/flow:worktrees"
  end

  def test_the_root_readme_lists_the_tests_and_the_checkout_layout
    readme = read(File.join(ROOT, "README.md"))

    assert_includes readme, "ruby test/worktrees_test.rb"
    assert_includes readme, "ruby test/checkouts_test.rb"
    assert_includes readme, "plugins/flow/CHECKOUTS.md"
    assert_includes readme, "~/Code/<owner>/<repo>"
  end
end
