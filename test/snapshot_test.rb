# frozen_string_literal: true

# ruby test/snapshot_test.rb — the validated-state snapshot that lets a
# validator re-run read only the delta, against throw-away git repositories.
# Stdlib only, like the script.
require "minitest/autorun"
require "fileutils"
require "open3"
require "tmpdir"
require_relative "../plugins/flow/skills/lfg/snapshot"

class SnapshotTest < Minitest::Test
  RIGOR = <<~YAML
    version: 1
    default: standard
    critical:
      paths: ["app/payments/**"]
    light:
      paths: ["docs/**"]
  YAML

  AGENTS = <<~MD
    # Project

    ## Workflow

    - **Rigor:** `.github/review-rigor.yml`
  MD

  def setup
    @dir = Dir.mktmpdir("snapshot")
    git("init", "-q", "-b", "main")
    git("config", "user.email", "test@example.com")
    git("config", "user.name", "Test")
    git("config", "commit.gpgsign", "false")
    write("app/total.rb", "def total(xs) = xs.sum\n")
    write("app/payments/charge.rb", "class Charge; end\n")
    write("docs/guide.md", "guide\n")
    write(".gitignore", "tmp/\n")
    commit("base")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "-c", "work")
  end

  def teardown
    FileUtils.rm_rf(@dir)
  end

  def git(*args)
    out, status = Open3.capture2e("git", "-C", @dir, *args)
    raise "git #{args.join(' ')}: #{out}" unless status.success?

    out
  end

  def write(path, text)
    full = File.join(@dir, path)
    FileUtils.mkdir_p(File.dirname(full))
    File.write(full, text)
  end

  def commit(message)
    git("add", "-A")
    git("commit", "-q", "-m", message)
  end

  def configure_rigor
    write(".github/review-rigor.yml", RIGOR)
    write("AGENTS.md", AGENTS)
    git("switch", "-q", "main")
    commit("configure")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "work")
    git("merge", "-q", "--ff-only", "main")
  end

  def configure_rigor_with_label
    write(".github/review-rigor.yml", RIGOR.sub("  paths: [\"app/payments/**\"]\n", "  paths: [\"app/payments/**\"]\n  labels: [\"risk:high\"]\n"))
    write("AGENTS.md", AGENTS)
    git("switch", "-q", "main")
    commit("configure")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "work")
    git("merge", "-q", "--ff-only", "main")
  end

  def record
    FlowSnapshot.record(root: @dir)
  end

  def check
    FlowSnapshot.check(root: @dir, base: "origin/main")
  end

  def index_bytes
    File.binread(git("rev-parse", "--path-format=absolute", "--git-path", "index").strip)
  end

  def tree_files(sha)
    git("ls-tree", "-r", "--name-only", sha).split("\n")
  end

  # --- record ---------------------------------------------------------------

  def test_record_captures_tracked_staged_and_untracked_work_without_touching_git_state
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    write("app/staged.rb", "staged\n")
    git("add", "app/staged.rb")
    write("app/staged.rb", "staged, then edited\n")
    write("app/new.rb", "untracked\n")
    write("tmp/cache", "ignored\n")
    status = git("status", "--porcelain=v2", "--untracked-files=all")
    index = index_bytes

    sha = record

    assert_equal status, git("status", "--porcelain=v2", "--untracked-files=all")
    assert_equal index, index_bytes
    assert_equal sha, git("rev-parse", "refs/flow/validated/work").strip
    assert_equal git("rev-parse", "HEAD").strip, git("rev-parse", "#{sha}^1").strip
    assert_equal "def total(xs) = xs.sum + 1\n", git("show", "#{sha}:app/total.rb")
    assert_equal "staged, then edited\n", git("show", "#{sha}:app/staged.rb")
    assert_equal "untracked\n", git("show", "#{sha}:app/new.rb")
    refute_includes tree_files(sha), "tmp/cache"
  end

  def test_the_snapshot_survives_gc
    write("app/new.rb", "untracked\n")
    sha = record
    git("gc", "-q", "--prune=now")

    assert_equal sha, git("rev-parse", "refs/flow/validated/work").strip
    assert_equal "untracked\n", git("show", "refs/flow/validated/work:app/new.rb")
  end

  # No identity anywhere: not in the repository, the user's global config or
  # the system's, and none guessed from the host name (useConfigOnly), as on
  # a fresh CI runner.
  def test_record_needs_no_identity
    git("config", "--unset", "user.email")
    git("config", "--unset", "user.name")
    git("config", "user.useConfigOnly", "true")
    git("config", "commit.gpgsign", "true")
    git("config", "gpg.program", "/nonexistent/gpg")
    write("app/new.rb", "untracked\n")
    saved = ENV.to_h.slice("GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "EMAIL")
    ENV["GIT_CONFIG_GLOBAL"] = File::NULL
    ENV["GIT_CONFIG_NOSYSTEM"] = "1"
    ENV.delete("EMAIL")

    assert_match(/\A\h{40}\z/, record)
  ensure
    %w[GIT_CONFIG_GLOBAL GIT_CONFIG_NOSYSTEM EMAIL].each { |key| saved&.key?(key) ? ENV[key] = saved[key] : ENV.delete(key) }
  end

  # A snapshot ref of a branch that no longer exists pins its history and
  # blocks a branch under the same name (refs/flow/validated/feature vs
  # .../feature/again). record removes those; a live branch's ref stays.
  def test_record_prunes_refs_of_deleted_branches
    git("branch", "feature")
    git("branch", "kept")
    FlowSnapshot.record(root: @dir, branch: "feature")
    kept = FlowSnapshot.record(root: @dir, branch: "kept")
    git("branch", "-D", "feature")
    git("switch", "-q", "-c", "feature/again")

    sha = record

    assert_equal sha, git("rev-parse", "refs/flow/validated/feature/again").strip
    assert_equal kept, git("rev-parse", "refs/flow/validated/kept").strip
    assert_equal %w[refs/flow/validated/feature/again refs/flow/validated/kept],
                 git("for-each-ref", "--format=%(refname)", "refs/flow/validated/").split.sort
  end

  def test_prune_alone
    git("branch", "gone")
    FlowSnapshot.record(root: @dir, branch: "gone")
    git("branch", "-D", "gone")

    assert_equal ["refs/flow/validated/gone"], FlowSnapshot.prune(root: @dir)
    assert_empty git("for-each-ref", "refs/flow/validated/")
  end

  def test_record_again_moves_the_ref
    first = record
    write("app/new.rb", "untracked\n")
    second = record

    refute_equal first, second
    assert_equal second, git("rev-parse", "refs/flow/validated/work").strip
  end

  def test_record_on_a_detached_head_raises
    git("switch", "-q", "--detach")
    assert_raises(FlowSnapshot::Error) { record }
  end

  def test_record_works_from_a_subdirectory
    write("app/new.rb", "untracked\n")
    sha = FlowSnapshot.record(root: File.join(@dir, "app"))

    assert_includes tree_files(sha), "app/new.rb"
  end

  # --- check: delta ---------------------------------------------------------

  def test_a_fix_to_a_seen_file_is_a_delta_naming_only_that_file
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    write("app/new.rb", "seeded defect\n")
    since = record
    write("app/new.rb", "fixed\n")

    decision = check

    assert_equal "delta", decision.mode
    assert_equal since, decision.since
    assert_equal [["M", "app/new.rb"]], decision.changes
    assert_equal "fixed\n", git("show", "#{decision.now}:app/new.rb")
  end

  def test_no_change_since_the_snapshot_is_an_empty_delta
    write("app/new.rb", "seen\n")
    record
    decision = check

    assert_equal "delta", decision.mode
    assert_empty decision.changes
  end

  def test_a_committed_fix_is_still_a_delta
    write("app/new.rb", "seeded defect\n")
    record
    write("app/new.rb", "fixed\n")
    commit("fix")

    assert_equal "delta", check.mode
  end

  def test_the_rendered_delta_names_the_read_command_and_the_files
    write("app/new.rb", "seen\n")
    since = record
    write("app/new.rb", "fixed\n")
    text = FlowSnapshot.render(check)

    assert_match(/\AValidator mode: delta since #{since[0, 7]}\n/, text)
    assert_includes text, "since: #{since}\n"
    assert_match(/^read: git diff #{since} \h{40} -- <path>$/, text)
    assert_includes text, "M\tapp/new.rb"
  end

  def test_an_unseen_light_path_stays_delta_with_a_rigor_file
    configure_rigor
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    record
    write("docs/guide.md", "changed\n")

    assert_equal "delta", check.mode
  end

  # --- check: full, failing closed -------------------------------------------

  def test_no_snapshot_is_full
    decision = check

    assert_equal "full", decision.mode
    assert_match(/no validated snapshot/, decision.reason)
  end

  def test_a_deleted_ref_is_full
    write("app/new.rb", "seen\n")
    record
    git("update-ref", "-d", "refs/flow/validated/work")

    assert_equal "full", check.mode
  end

  def test_a_ref_that_is_not_a_commit_is_full
    blob = git("hash-object", "-w", "app/total.rb").strip
    git("update-ref", "refs/flow/validated/work", blob)
    decision = check

    assert_equal "full", decision.mode
    assert_match(/not a readable commit/, decision.reason)
  end

  def test_a_detached_head_is_full
    git("switch", "-q", "--detach")
    assert_equal "full", check.mode
  end

  def test_an_unseen_path_without_a_rigor_file_is_full
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    record
    write("docs/guide.md", "changed\n")
    decision = check

    assert_equal "full", decision.mode
    assert_match(%r{docs/guide\.md}, decision.reason)
  end

  def test_an_unseen_critical_path_is_full
    configure_rigor
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    record
    write("app/payments/charge.rb", "class Charge; def refund; end; end\n")
    decision = check

    assert_equal "full", decision.mode
    assert_match(%r{app/payments/charge\.rb}, decision.reason)
  end

  # First adoption: the change adds the Rigor line and its file, so rigor.rb
  # reads them from the working tree. A path that file calls light is no
  # reason to trust it: the change wrote its own gate.
  def test_an_unseen_path_is_full_when_the_change_brings_its_own_rigor_file
    write(".github/review-rigor.yml", RIGOR)
    write("AGENTS.md", AGENTS)
    record
    write("docs/guide.md", "changed\n")
    decision = check

    assert_equal "full", decision.mode
    assert_match(%r{docs/guide\.md}, decision.reason)
  end

  # A label that raises the change to critical (risk:high) makes every path
  # critical: the light docs path no longer stays delta when it is unseen.
  def test_an_unseen_path_is_full_under_a_critical_label
    configure_rigor_with_label
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    record
    write("docs/guide.md", "changed\n")

    assert_equal "delta", check.mode
    decision = FlowSnapshot.check(root: @dir, base: "origin/main", labels: ["risk:high"])
    assert_equal "full", decision.mode
    assert_match(%r{docs/guide\.md}, decision.reason)
  end

  # The tier in force can rise between two passes (a critical signal, a
  # label, a --rigor override, a higher Rigor: line): the rest of the change
  # was read only at the lower depth, so the next pass is full.
  def test_a_tier_that_rose_since_the_snapshot_is_full
    write("app/new.rb", "seen\n")
    FlowSnapshot.record(root: @dir, tier: "standard")
    write("app/new.rb", "fixed\n")
    decision = FlowSnapshot.check(root: @dir, base: "origin/main", tier: "critical")

    assert_equal "full", decision.mode
    assert_match(/tier rose to critical since the snapshot \(standard\)/, decision.reason)
  end

  def test_the_same_or_a_lower_tier_stays_delta
    write("app/new.rb", "seen\n")
    FlowSnapshot.record(root: @dir, tier: "critical")
    write("app/new.rb", "fixed\n")

    assert_equal "delta", FlowSnapshot.check(root: @dir, base: "origin/main", tier: "critical").mode
    assert_equal "delta", FlowSnapshot.check(root: @dir, base: "origin/main", tier: "standard").mode
  end

  def test_a_snapshot_without_a_tier_is_full_when_a_tier_is_asked
    write("app/new.rb", "seen\n")
    record
    decision = FlowSnapshot.check(root: @dir, base: "origin/main", tier: "standard")

    assert_equal "full", decision.mode
    assert_match(/no tier/, decision.reason)
  end

  def test_the_base_merged_in_since_the_snapshot_is_full
    write("app/new.rb", "seen\n")
    commit("work")
    record
    git("switch", "-q", "main")
    write("README.md", "main moved\n")
    commit("main moved")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "work")
    git("merge", "-q", "--no-edit", "main")
    decision = check

    assert_equal "full", decision.mode
    assert_match(/base/, decision.reason)
  end

  def test_the_base_moving_without_a_merge_stays_delta
    write("app/new.rb", "seen\n")
    commit("work")
    record
    git("switch", "-q", "main")
    write("README.md", "main moved\n")
    commit("main moved")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "work")

    assert_equal "delta", check.mode
  end

  def test_a_merge_in_progress_is_full
    write("app/new.rb", "seen\n")
    commit("work")
    record
    git("switch", "-q", "main")
    write("README.md", "main moved\n")
    commit("main moved")
    git("switch", "-q", "work")
    git("merge", "-q", "--no-commit", "--no-ff", "main")
    decision = check

    assert_equal "full", decision.mode
    assert_match(/merge/, decision.reason)
  end

  def test_rewritten_history_is_full
    write("app/new.rb", "seen\n")
    commit("work")
    record
    git("commit", "-q", "--amend", "-m", "reworded")
    decision = check

    assert_equal "full", decision.mode
    assert_match(/rewritten/, decision.reason)
  end

  def test_a_missing_base_is_full
    write("app/new.rb", "seen\n")
    record
    decision = FlowSnapshot.check(root: @dir, base: "origin/nope")

    assert_equal "full", decision.mode
  end

  def test_the_rendered_full_names_the_reason
    assert_match(/\AValidator mode: full — no validated snapshot/, FlowSnapshot.render(check))
  end

  # --- a stacked branch (#54) -------------------------------------------------

  # Checked against its parent's branch, a stacked branch's own fix is a delta.
  # Once the parent squash-merges, the PR is retargeted to main and main is
  # merged in: the next check is full once, and the one after is a delta again.
  def test_a_stacked_branch_retargeted_after_its_parent_merged_is_full_once
    configure_rigor
    git("switch", "-q", "-c", "parent", "main")
    write("app/parent.rb", "parent\n")
    commit("parent")
    git("update-ref", "refs/remotes/origin/parent", "HEAD")
    git("switch", "-q", "-c", "child")
    write("app/child.rb", "seen\n")
    commit("child")
    record
    write("app/child.rb", "fixed\n")
    commit("child fix")

    assert_equal "delta", FlowSnapshot.check(root: @dir, base: "origin/parent").mode

    git("switch", "-q", "main")
    git("merge", "-q", "--squash", "parent")
    commit("parent squashed")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "child")
    git("merge", "-q", "--no-edit", "main")
    retargeted = check

    assert_equal "full", retargeted.mode
    assert_match(/base was merged in/, retargeted.reason)

    record
    write("app/child.rb", "fixed again\n")

    assert_equal "delta", check.mode
  end

  # --- the command line -------------------------------------------------------

  def test_cli_record_then_check
    script = File.expand_path("../plugins/flow/skills/lfg/snapshot.rb", __dir__)
    write("app/new.rb", "seen\n")
    out, status = Open3.capture2e("ruby", script, "record", "--root", @dir)
    assert status.success?, out
    assert_match(%r{\ARecorded \h{7} as refs/flow/validated/work\n\z}, out)

    write("app/new.rb", "fixed\n")
    out, status = Open3.capture2e("ruby", script, "check", "--root", @dir, "--base", "origin/main")
    assert status.success?, out
    assert_match(/\AValidator mode: delta since/, out)

    out, status = Open3.capture2e("ruby", script, "check", "--root", @dir, "--base", "origin/main", "--labels", "a,b")
    assert status.success?, out
  end

  # The skills call the command line: labels and the tier reach the decision.
  def test_cli_labels_and_tier_reach_the_check
    script = File.expand_path("../plugins/flow/skills/lfg/snapshot.rb", __dir__)
    configure_rigor_with_label
    write("app/total.rb", "def total(xs) = xs.sum + 1\n")
    _out, status = Open3.capture2e("ruby", script, "record", "--root", @dir, "--tier", "standard")
    assert status.success?
    write("docs/guide.md", "changed\n")
    base = ["ruby", script, "check", "--root", @dir, "--base", "origin/main"]

    assert_match(/\AValidator mode: delta/, Open3.capture2e(*base, "--tier", "standard", "--labels", "").first)
    assert_match(%r{\AValidator mode: full — docs/guide\.md},
                 Open3.capture2e(*base, "--tier", "standard", "--labels", "risk:high").first)
    assert_match(/\AValidator mode: full — the tier rose/, Open3.capture2e(*base, "--tier", "critical").first)
  end

  def test_cli_rejects_an_unknown_tier
    script = File.expand_path("../plugins/flow/skills/lfg/snapshot.rb", __dir__)
    _out, status = Open3.capture2e("ruby", script, "record", "--root", @dir, "--tier", "extreme")
    assert_equal 2, status.exitstatus
  end

  def test_cli_usage_error
    script = File.expand_path("../plugins/flow/skills/lfg/snapshot.rb", __dir__)
    _out, status = Open3.capture2e("ruby", script, "bogus")
    assert_equal 2, status.exitstatus
  end
end
