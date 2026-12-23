# frozen_string_literal: true

# ruby test/draft_test.rb — a PR an agent opens is a draft only while the
# agent still has changes to make, so nobody merges it half-finished. Once the
# last change is pushed it is marked ready, without waiting for CI, and stays
# ready: the review bot skips drafts, so a draft gets no review.
require "minitest/autorun"

class DraftTest < Minitest::Test
  PLUGINS = File.expand_path("../plugins", __dir__)
  FINISH = "flow/skills/finish-prs/SKILL.md"

  def read(path) = File.read(File.join(PLUGINS, path), encoding: "UTF-8")

  def finish = read(FINISH)

  # Every file under plugins/, so a new skill that opens a PR is held to it too.
  def test_every_gh_pr_create_in_any_plugin_opens_a_draft
    openers = Dir.glob(File.join(PLUGINS, "**", "*.md")).select { File.read(it, encoding: "UTF-8").include?("gh pr create") }

    assert_operator openers.size, :>=, 4, "the four known openers went missing"
    openers.each do |path|
      text = File.read(path, encoding: "UTF-8")

      refute_match(/gh pr create(?! --draft(?:[\s`]|$))/, text, "#{path} has a gh pr create without --draft")
      refute_match(/\*\*ready for review\*\*/, text, "#{path} still opens the PR ready for review")
    end
  end

  def test_the_known_openers_name_the_draft
    %w[
      flow/skills/lfg/SKILL.md
      rails-app/skills/appsignal-debug/SKILL.md
      rails-app/skills/architect/SKILL.md
      ruby-gem/skills/release/SKILL.md
    ].each { assert_includes read(it), "gh pr create --draft", it }
  end

  def test_ready_once_nothing_is_left_to_change
    assert_match(/### 2b′\. Ready for review.*?\*\*Draft → ready\.\*\*.*?nothing left to change.*?no validator pass is due at this head.*?the last\s+answer is not `BLOCK`, every note of a `PASS WITH NOTES` fixed or rebutted.*?Then run\s+`gh pr ready <PR>` at once, unasked/m, finish)
    assert_match(/Never wait for running checks, the bot or the user first/, finish)
    # Before the review round, which waits on CI and the bot.
    assert_operator finish.index("### 2b′."), :<, finish.index("### 2c.")
    refute_includes finish, "2c′"
    # An up-to-date base skips 2b, and a round that pushed the last fix comes back here.
    assert_includes finish, '"Already up to date" → 2b′.'
    assert_match(/### 2c\. One review round.*?Your own draft still → 2b′ when the round ends.*?### 2d\./m, finish)
  end

  # Every change lands on the PR from the first edit on.
  def test_lfg_opens_the_draft_before_the_first_edit
    lfg = read("flow/skills/lfg/SKILL.md")
    open_pr = lfg[/^## Phase 3\.5: Open the draft PR.*?(?=^## Phase 4)/m]

    assert_includes open_pr, "git commit --allow-empty"
    assert_includes open_pr, "gh pr create --draft"
    assert_includes open_pr, "`Status: in progress (/flow:lfg)`"
    assert_equal 1, lfg.scan("gh pr create").size
    assert_match(/→ commit and push/, lfg[/^## Phase 4.*?(?=^## Phase 5)/m])
    assert_match(/not marked ready before PASS or PASS WITH NOTES/, lfg)
    refute_match(/no PR before PASS/, lfg)
    # The marker outlives the effort numbers and screenshots: a run that stops there is still unfinished.
    assert_match(/`Status:` line stays first.*?screenshots are in.*?the `Status:` line goes in one last body edit, and right after it run `gh pr ready <PR>`/m, lfg[/^## Phase 7.*?(?=^## Phase 8)/m])
  end

  # The other skills that open a draft validate it before it is marked ready.
  def test_the_rails_skills_validate_before_ready
    %w[architect appsignal-debug].each do |name|
      text = read("rails-app/skills/#{name}/SKILL.md")

      assert_match(/its\s+first commit, push and `Status:` line included/, text, name)
      assert_match(/6\.5.*?`Rigor:` and `Validator:` lines.*?`gh pr ready <PR>`/m, text, name)
    end
  end

  # A draft /flow:lfg is still building is not finished or merged by another run.
  def test_a_pr_still_being_built_is_left_to_lfg
    assert_match(/\*\*A PR still being built\.\*\*.*?`Status: in progress`/m, finish)
    assert_operator finish.index("**A PR still being built.**"), :<, finish.index("### 2a.")
    follow = read("flow/skills/follow-through/SKILL.md")
    assert_includes follow, "is your own (`author` is `gh api user --jq .login`) draft"
    queries = follow.lines.grep(/\Agh pr list .*isDraft,body/)
    assert_equal 2, queries.size
    queries.each { assert_includes it, '(.body // "" | test(' }
    assert_operator follow.index("draft whose body has a `Status: in progress` line"), :<, follow.index("| an open PR closes it")
    assert_match(/As soon as Phase 7 has marked the PR ready, post/, follow)
  end

  # The bot skips drafts, so nothing is merge-ready until it has seen the head.
  def test_after_ready_the_bot_reviews_before_merge_ready
    assert_match(/\*\*After ready, wait for the bot\.\*\*/, finish)
    assert_match(/the bot has reviewed `headRefOid` in any state/, finish)
    assert_match(/The review bot has reviewed the head\s+\(2b′'s after-ready wait\)/, finish)
    assert_match(/still none → not merge-ready: default mode reports ⚠️ needs-user\s+with `review bot has not reviewed <short sha>`, `automerge` parks \(2f\)/, finish)
  end

  def test_standard_after_its_one_run_parks_instead_of_merging
    assert_match(/park \(2f\)\s+with `standard: validated at <short sha>, changed since`/, finish)
  end

  def test_a_ready_pr_never_goes_back_to_draft
    assert_match(/\*\*Ready stays ready\.\*\* Never `gh pr ready --undo`/, finish)
    Dir.glob(File.join(PLUGINS, "**", "*.md")).each do |path|
      refute_match(/(?<!Never )`gh pr ready(?: \S+)? --undo/, File.read(path, encoding: "UTF-8"), "#{path} turns a ready PR back into a draft")
    end
  end

  def test_someone_elses_draft_is_never_marked_ready
    assert_match(/\*\*Someone else's draft, first\.\*\* Before 2a, `gh pr view <PR> --json isDraft,author,body`/, finish)
    assert_match(/`automerge` parks it \(2f\) with `draft by <author>`/, finish)
    # Checked before anything that would change the branch.
    assert_operator finish.index("**Someone else's draft, first.**"), :<, finish.index("### 2a.")
  end

  def test_a_draft_is_never_merge_ready_or_merged
    assert_match(/a draft is never\s+merge-ready, in either mode/, finish)
    assert_match(/^- Merge a draft, or report one merge-ready/, finish)
    assert_match(/The PR is ready \(2b′\), never a draft: a trigger spent on a draft/, finish)
  end

  def test_lfg_and_the_readme_say_when_the_draft_turns_ready
    assert_match(/nothing is left to push, the `Status:` line goes/, read("flow/skills/lfg/SKILL.md"))
    readme = read("flow/README.md")
    assert_includes readme, "each of your own marked ready as soon as you have nothing left to change and never turned back into a draft"
    assert_includes readme, "merge-ready only once the review bot has reviewed that head"
  end
end
