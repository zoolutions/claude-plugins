# frozen_string_literal: true

# ruby test/worktrees_test.rb — the /flow:worktrees classifier against a fixed
# git, gh, lsof and filesystem. Nothing real is read, and the script never
# runs a command that changes anything: every case checks the argv it ran.
require "minitest/autorun"
require "tmpdir"
require "open3"
require "rbconfig"
require "json"
require "stringio"
require_relative "../plugins/flow/skills/worktrees/worktrees"

class WorktreesTest < Minitest::Test
  NOW = Time.utc(2026, 12, 16, 12, 0, 0)
  DAY = 86_400
  MAIN = "/code/acme/app"
  TREES = "#{MAIN}/.claude/worktrees"
  SELF = 4242
  GH = %w[gh pr list --state all --limit 1000 --json number,state,headRefName,headRefOid].freeze
  # The only commands the script may run (#58): everything else, mutating or
  # not, fails the case that ran it.
  ALLOWED = [
    /\Agit -C \S+ worktree list --porcelain( -z)?\z/,
    /\Agit --no-optional-locks -C .+ status --porcelain --untracked-files=normal\z/m,
    /\Agit -C .+ log -1 --format=%ct\z/m,
    /\Agit -C \S+ merge-base --is-ancestor \h+ (origin\/\S+|\h+)\z/,
    /\Agit -C .+ rev-parse (--show-toplevel|--absolute-git-dir)\z/m,
    /\Agit -C \S+ remote get-url origin\z/,
    /\Agit -C \S+ symbolic-ref refs\/remotes\/origin\/HEAD\z/,
    /\Agh pr list --state all --limit \d+ --json number,state,headRefName,headRefOid\z/,
    /\Alsof -n -P -w -b -O -d cwd -Fpn\z/,
    /\Adu -sk .+\z/m,
    /\Agit -C \S+ merge-base origin\/\S+ \h+\z/,
    /\Agit -C \S+ cherry origin\/\S+ \h+\z/,
    /\Agit -C \S+ diff --no-ext-diff \h+ \h+\z/,
    /\Agit -C \S+ log -p --no-ext-diff --no-merges -n \d+ \h+\.\.origin\/\S+\z/,
    /\Agit -C \S+ patch-id --stable\z/,
    /\Agit -C .+ ls-files --others --ignored --exclude-standard --directory -z\z/m
  ].freeze

  # A git, gh, lsof and filesystem that answer from tables and record every
  # call. An unknown command fails, so the script can only lean on what a case
  # sets up.
  class FakeSystem
    attr_reader :calls, :globbed
    attr_accessor :platform

    def initialize(platform: :macos)
      @platform = platform
      @runs = {}
      @dirs = []
      @files = {}
      @mtimes = {}
      @globs = {}
      @links = {}
      @real = {}
      @symlinks = []
      @calls = []
      @globbed = []
    end

    def on(*argv, out: "", status: 0)
      @runs[argv] = Worktrees::Result.new(out, status)
      self
    end

    def dir(*paths)
      @dirs.concat(paths)
      self
    end

    def file(path, text, mtime: nil)
      @files[path] = text
      @mtimes[path] = mtime if mtime
      self
    end

    def glob_result(pattern, paths)
      @globs[pattern] = paths
      self
    end

    def link(path, target)
      @links[path] = target
      self
    end

    attr_reader :envs

    def run(argv, chdir: nil, env: nil, stdin: nil, timeout: nil)
      (@envs ||= {})[argv] = env
      @calls << [argv, chdir]
      @runs.fetch(argv) { Worktrees::Result.new("", 127) }
    end

    def directory?(path)
      (@checked ||= []) << path
      @dirs.include?(path)
    end

    def checked
      @checked || []
    end

    def file?(path)
      @files.key?(path)
    end

    def read(path)
      @files[path]
    end

    def mtime(path)
      @mtimes[path]
    end

    def realpath(path)
      @real.fetch(path, path)
    end

    # A symlink by default; link: false is a plain directory whose realpath
    # is spelled differently (macOS composes a decomposed name).
    def resolve(path, target, link: true)
      @real[path] = target
      @symlinks << path if link
      self
    end

    def symlink?(path)
      @symlinks.include?(path)
    end

    def readlink(path)
      @links[path]
    end

    def files_under(dir, _limit)
      (@trees ||= {}).fetch(dir, [])
    end

    def tree_files(dir, files)
      (@trees ||= {})[dir] = files
      self
    end

    def same_file?(left, right)
      (@same ||= {}).fetch([left, right], false)
    end

    def same(left, right)
      (@same ||= {})[[left, right]] = true
      self
    end

    def now
      NOW
    end

    def pid
      SELF
    end

    def glob(pattern)
      @globbed << pattern
      @globs.fetch(pattern, [])
    end
  end

  def setup
    @systems = []
  end

  # Read-only, whatever the case: every argv any case ran is on the list.
  def teardown
    @systems.each do |sys|
      sys.calls.each do |argv, _|
        line = argv.join(" ").scrub
        assert(ALLOWED.any? { |pattern| pattern.match?(line) }, "the script ran a command off the list: #{line}")
      end
    end
  end

  # --- fixtures --------------------------------------------------------------

  # One repository: its main checkout and the worktrees given, each
  # { name:, head:, branch: (nil = detached), status: "", ancestor: 0|1|128,
  #   exists: true, locked: false, prunable: false, age: days, made: seconds ago }.
  def repo(trees, prs: [], gh_status: 0, lsof: "p#{SELF}\nfcwd\nn/elsewhere\n", default: "refs/remotes/origin/main\n",
           agents: nil, platform: :macos, lsof_status: 0)
    sys = FakeSystem.new(platform: platform)
    @systems << sys
    sys.dir(MAIN)
    sys.on("git", "-C", MAIN, "worktree", "list", "--porcelain", "-z", out: z(porcelain(trees)))
    sys.on("git", "-C", MAIN, "symbolic-ref", "refs/remotes/origin/HEAD", out: default.to_s, status: default ? 0 : 128)
    sys.on(*GH, out: JSON.generate(prs), status: gh_status)
    sys.on("lsof", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", out: lsof.to_s, status: lsof ? lsof_status : 1)
    sys.file("#{MAIN}/AGENTS.md", agents) if agents
    branch = default ? default.strip.sub("refs/remotes/origin/", "") : "main"
    trees.each do |t|
      path = path_of(t)
      next if t[:exists] == false

      sys.dir(path)
      sys.file("#{path}/.git", "gitdir: #{MAIN}/.git/worktrees/#{t[:name]}\n", mtime: NOW - t.fetch(:made, 30 * DAY))
      sys.on("git", "--no-optional-locks", "-C", path, "status", "--porcelain", "--untracked-files=normal",
             out: t.fetch(:status, ""), status: t.fetch(:status_exit, 0))
      gitdir = "#{MAIN}/.git/worktrees/#{t[:name]}"
      sys.on("git", "-C", path, "rev-parse", "--absolute-git-dir", out: "#{gitdir}\n")
      sys.file("#{gitdir}/#{t[:operation]}", "") if t[:operation]
      sys.on("du", "-sk", path, out: "#{t.fetch(:kb, 100)}\t#{path}\n") if t.fetch(:kb, 100)
      sys.on("git", "-C", path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z",
             out: t.fetch(:ignored, ""))
      sys.on("git", "-C", path, "log", "-1", "--format=%ct", out: "#{(NOW - t.fetch(:age, 3) * DAY).to_i}\n")
      sys.on("git", "-C", MAIN, "merge-base", "--is-ancestor", t[:head], "origin/#{branch}",
             status: t.fetch(:ancestor, 1))
    end
    sys
  end

  def path_of(tree)
    tree[:path] || "#{TREES}/#{tree[:name]}"
  end

  # git worktree list --porcelain -z ends every line with NUL instead; the
  # system scrubs what a command prints.
  def z(text)
    text.b.tr("\n", "\0").force_encoding(Encoding::UTF_8).scrub
  end

  def porcelain(trees)
    blocks = ["worktree #{MAIN}\nHEAD #{'0' * 40}\nbranch refs/heads/main\n"]
    trees.each do |t|
      lines = ["worktree #{path_of(t)}", "HEAD #{t[:head]}"]
      lines << (t[:branch] ? "branch refs/heads/#{t[:branch]}" : "detached")
      lines << "locked" if t[:locked]
      lines << "prunable gitdir file points to non-existent location" if t[:prunable]
      blocks << "#{lines.join("\n")}\n"
    end
    blocks.join("\n")
  end

  def pr(number, state, branch, oid)
    { "number" => number, "state" => state, "headRefName" => branch, "headRefOid" => oid }
  end

  def report(sys, cwd: "/elsewhere")
    Worktrees.scan(repo: MAIN, cwd: cwd, system: sys)
  end

  def entries(sys, **opts)
    report(sys, **opts)[:repos].first[:worktrees]
  end

  def verdict(sys, name, **opts)
    entry = entries(sys, **opts).find { |e| e[:path] == "#{TREES}/#{name}" }
    refute_nil entry, "#{name} is not listed"
    entry
  end

  def tree(name, head, branch = "issue-#{name}", **rest)
    { name: name, head: head, branch: branch }.merge(rest)
  end

  # --- verdicts, first match wins ---------------------------------------------

  def test_the_main_checkout_is_never_listed
    sys = repo([tree("a", "a" * 40, ancestor: 0)])

    paths = entries(sys).map { |e| e[:path] }
    assert_equal ["#{TREES}/a"], paths
  end

  def test_current_contains_the_given_cwd
    sys = repo([tree("a", "a" * 40, ancestor: 0)])

    entry = verdict(sys, "a", cwd: "#{TREES}/a/lib")
    assert_equal "current", entry[:verdict]
    assert_empty entry[:commands]
  end

  def test_in_use_lists_the_pids_inside_and_respects_path_boundaries
    lsof = "p#{SELF}\nfcwd\nn/elsewhere\np77\nfcwd\nn#{TREES}/b/app\np78\nfcwd\nn#{TREES}/b-2\n"
    sys = repo([tree("b", "b" * 40, ancestor: 0), tree("b-2", "c" * 40, ancestor: 0)], lsof: lsof)

    b = verdict(sys, "b")
    assert_equal "in-use", b[:verdict]
    assert_equal [77], b[:pids]
    assert_equal [78], verdict(sys, "b-2")[:pids]
  end

  # lsof prints a path as stored (macOS: decomposed) while the worktree's
  # realpath is composed: both sides are compared as realpaths.
  def test_a_process_cwd_spelled_differently_still_counts
    nfd = "#{TREES}/cafe\u0301"
    nfc = "#{TREES}/caf\u00e9"
    sys = repo([tree("x", "a" * 40, ancestor: 0, path: nfc)], lsof: "p#{SELF}\nfcwd\nn/elsewhere\np71\nfcwd\nn#{nfd}/lib\n")
    sys.resolve("#{nfd}/lib", "#{nfc}/lib", link: false)

    entry = entries(sys).first
    assert_equal ["in-use", [71]], entry.values_at(:verdict, :pids)
  end

  # Under a C locale lsof escapes every non-ASCII byte; it runs under UTF-8,
  # and an escape that still comes through is decoded.
  def test_lsof_runs_under_utf8_and_its_escapes_are_decoded
    sys = repo([tree("x", "a" * 40, ancestor: 0, path: "#{TREES}/caf\u00e9")],
               lsof: "p#{SELF}\nfcwd\nn/elsewhere\np72\nfcwd\nn#{TREES}/caf\\xc3\\xa9\n")

    assert_equal [72], entries(sys).first[:pids]
    lsof = sys.calls.map(&:first).find { |argv| argv.first == "lsof" }
    assert_equal({ "LC_ALL" => "en_US.UTF-8" }, sys.envs[lsof])
  end

  # lsof also escapes a backslash and tab, newline and the like; one pass
  # decodes them all, so an escaped backslash before x41 stays literal.
  def test_lsof_backslash_and_control_escapes_are_decoded_in_one_pass
    paths = { "back" => "#{TREES}/back\\slash", "tab" => "#{TREES}/tab\there", "lit" => "#{TREES}/lit\\x41" }
    trees = paths.map { |name, path| tree(name, "a" * 40, ancestor: 0, path: path) }
    lsof = "p#{SELF}\nfcwd\nn/elsewhere\n" \
           "p81\nfcwd\nn#{TREES}/back\\\\slash\n" \
           "p82\nfcwd\nn#{TREES}/tab\\there\n" \
           "p83\nfcwd\nn#{TREES}/lit\\\\x41\n"
    sys = repo(trees, lsof: lsof)

    pids = entries(sys).map { |e| [e[:path], e[:pids]] }.to_h
    assert_equal({ "back" => [81], "tab" => [82], "lit" => [83] }, paths.transform_values { |path| pids[path] })
  end

  # An ASCII cwd is never resolved: lsof -b avoids stat calls that can hang on
  # a dead network mount, and lsof already prints an ASCII path canonical.
  def test_an_ascii_cwd_is_taken_as_printed
    sys = repo([tree("x", "a" * 40, ancestor: 0)], lsof: "p#{SELF}\nfcwd\nn/elsewhere\np74\nfcwd\nn/mnt/link\n")
    sys.resolve("/mnt/link", "#{TREES}/x")

    assert_equal [], entries(sys).first[:pids]
  end

  def test_a_proc_cwd_is_taken_as_the_kernel_gives_it
    sys = repo([tree("x", "a" * 40, ancestor: 0)], platform: :linux)
    sys.glob_result("/proc/[0-9]*", ["/proc/#{SELF}", "/proc/94"])
    sys.link("/proc/#{SELF}/cwd", "/elsewhere")
    sys.link("/proc/94/cwd", "/mnt/link")
    sys.resolve("/mnt/link", "#{TREES}/x")

    assert_equal [], entries(sys).first[:pids]
  end

  def test_realpath_of_a_name_with_a_nul_byte_returns_it_unchanged
    assert_equal "/nowhere/a\0b", Worktrees::System.new.realpath("/nowhere/a\0b")
  end

  def test_a_proc_link_not_tagged_utf8_does_not_crash
    sys = repo([tree("x", "a" * 40, ancestor: 0, path: "#{TREES}/caf\u00e9")], platform: :linux)
    sys.glob_result("/proc/[0-9]*", ["/proc/#{SELF}", "/proc/93"])
    sys.link("/proc/#{SELF}/cwd", "/elsewhere")
    sys.link("/proc/93/cwd", "#{TREES}/caf\u00e9".b)

    assert_equal [93], entries(sys).first[:pids]
  end

  # A folder name may hold a newline; only the NUL-separated listing keeps it whole.
  def test_a_worktree_named_with_a_newline_is_read_whole
    sys = repo([tree("new\nline", "a" * 40, nil, ancestor: 0)])
    sys.on("git", "-C", MAIN, "worktree", "list", "--porcelain", "-z",
           out: "worktree #{MAIN}\0HEAD #{'0' * 40}\0branch refs/heads/main\0\0" \
                "worktree #{TREES}/new\nline\0HEAD #{'a' * 40}\0detached\0")

    entry = verdict(sys, "new\nline")
    assert_equal "removable", entry[:verdict]
    assert_empty report(sys)[:repos].first[:manual]
  end

  # git before 2.36 has no -z: the plain listing is read instead.
  def test_the_plain_listing_is_read_when_git_has_no_z
    sys = repo([tree("x", "a" * 40, ancestor: 0)])
    sys.on("git", "-C", MAIN, "worktree", "list", "--porcelain", "-z", status: 129)
    sys.on("git", "-C", MAIN, "worktree", "list", "--porcelain", out: porcelain([tree("x", "a" * 40)]))

    assert_equal "removable", verdict(sys, "x")[:verdict]
  end

  def test_prunable_when_registered_but_gone
    sys = repo([tree("gone", "d" * 40, exists: false, prunable: true), tree("missing", "e" * 40, exists: false)])

    assert_equal "prunable", verdict(sys, "gone")[:verdict]
    assert_equal "prunable", verdict(sys, "missing")[:verdict]
    assert_empty verdict(sys, "gone")[:commands]
    assert_includes report(sys)[:repos].first[:commands], "git -C #{MAIN} worktree prune"
  end

  def test_locked_is_kept
    sys = repo([tree("l", "f" * 40, ancestor: 0, locked: true)])

    assert_equal "locked", verdict(sys, "l")[:verdict]
  end

  def test_fresh_is_kept_while_its_agent_may_be_starting
    sys = repo([tree("agent-1a2b", "a" * 40, "worktree-agent-1a2b", ancestor: 0, made: 600)])

    entry = verdict(sys, "agent-1a2b")
    assert_equal "fresh", entry[:verdict]
    assert_empty entry[:commands]
  end

  def test_dirty_counts_untracked_files_and_a_failed_status
    sys = repo([tree("u", "a" * 40, ancestor: 0, status: "?? notes.md\n"),
                tree("s", "b" * 40, ancestor: 0, status_exit: 128)])

    u = verdict(sys, "u")
    assert_equal "dirty", u[:verdict]
    assert_equal true, u[:dirty]
    assert_equal "dirty", verdict(sys, "s")[:verdict]
  end

  def test_open_pr_is_kept
    sys = repo([tree("o", "a" * 40, "feat-x", ancestor: 1)], prs: [pr(12, "OPEN", "feat-x", "a" * 40)])

    entry = verdict(sys, "o")
    assert_equal "open-pr", entry[:verdict]
    assert_equal({ number: 12, state: "OPEN" }, entry[:pr])
  end

  def test_an_open_pr_on_a_reused_branch_name_wins
    prs = [pr(3, "MERGED", "fix", "a" * 40), pr(40, "OPEN", "fix", "9" * 40)]
    sys = repo([tree("r", "a" * 40, "fix", ancestor: 1)], prs: prs)

    assert_equal "open-pr", verdict(sys, "r")[:verdict]
  end

  def test_unpushed_when_the_merged_head_differs_or_nothing_reached_main
    sys = repo([tree("m", "a" * 40, "merged-ahead", ancestor: 1), tree("n", "b" * 40, "no-pr", ancestor: 1)],
               prs: [pr(5, "MERGED", "merged-ahead", "c" * 40)])

    assert_equal "unpushed", verdict(sys, "m")[:verdict]
    assert_equal "unpushed", verdict(sys, "n")[:verdict]
  end

  def test_unknown_when_gh_fails_and_head_is_not_on_the_default_branch
    sys = repo([tree("k", "a" * 40, ancestor: 1), tree("j", "b" * 40, ancestor: 0),
                tree("pr-4", "c" * 40, nil, ancestor: 1)], gh_status: 1)

    assert_equal "unknown", verdict(sys, "k")[:verdict]
    assert_equal "removable", verdict(sys, "j")[:verdict]
    assert_equal "unknown", verdict(sys, "pr-4")[:verdict]
  end

  def test_unknown_when_the_ancestry_check_errors
    sys = repo([tree("e", "a" * 40, ancestor: 128)])

    assert_equal "unknown", verdict(sys, "e")[:verdict]
  end

  def test_removable_squash_merged_closed_detached_and_stale
    prs = [pr(7, "MERGED", "squashed", "a" * 40), pr(8, "CLOSED", "dropped", "b" * 40)]
    sys = repo([tree("sq", "a" * 40, "squashed", ancestor: 1),
                tree("cl", "b" * 40, "dropped", ancestor: 1),
                tree("de", "c" * 40, nil, ancestor: 0),
                tree("st", "d" * 40, "stale", ancestor: 0)], prs: prs)

    %w[sq cl de st].each { |name| assert_equal "removable", verdict(sys, name)[:verdict], name }
    assert_equal({ number: 7, state: "MERGED" }, verdict(sys, "sq")[:pr])
  end

  def test_a_merged_pr_beside_an_older_one_on_the_same_name_matches_by_head
    prs = [pr(2, "MERGED", "fix", "1" * 40), pr(9, "MERGED", "fix", "a" * 40)]
    sys = repo([tree("f", "a" * 40, "fix", ancestor: 1)], prs: prs)

    entry = verdict(sys, "f")
    assert_equal "removable", entry[:verdict]
    assert_equal 9, entry[:pr][:number]
  end

  def test_nothing_is_removable_when_the_process_list_is_unreadable
    sys = repo([tree("a", "a" * 40, ancestor: 0)], lsof: "")

    entry = verdict(sys, "a")
    assert_equal "unknown", entry[:verdict]
    assert_empty entry[:commands]
  end

  def test_the_default_branch_comes_from_origin_head_else_main
    sys = repo([tree("t", "a" * 40, ancestor: 0)], default: "refs/remotes/origin/trunk\n")
    assert_equal "trunk", report(sys)[:repos].first[:default_branch]
    assert_equal "removable", verdict(sys, "t")[:verdict]

    sys = repo([tree("t", "a" * 40, ancestor: 0)], default: nil)
    assert_equal "main", report(sys)[:repos].first[:default_branch]
  end

  def test_untracked_files_count_whatever_the_config_says
    sys = repo([tree("a", "a" * 40, ancestor: 0)])
    report(sys)

    status = sys.calls.map(&:first).find { |argv| argv.include?("status") }
    assert_equal ["git", "--no-optional-locks", "-C", "#{TREES}/a", "status", "--porcelain", "--untracked-files=normal"],
                 status
  end

  def test_a_stopped_rebase_merge_or_bisect_is_kept_as_dirty
    sys = repo([tree("rb", "a" * 40, nil, ancestor: 0, operation: "rebase-merge"),
                tree("mg", "b" * 40, ancestor: 0, operation: "MERGE_HEAD"),
                tree("bi", "c" * 40, ancestor: 0, operation: "BISECT_LOG")])

    assert_equal ["dirty", "a rebase in progress"], verdict(sys, "rb").values_at(:verdict, :reason)
    assert_equal "a merge in progress", verdict(sys, "mg")[:reason]
    assert_equal "a bisect in progress", verdict(sys, "bi")[:reason]
  end

  def test_a_finished_worktree_outside_the_clone_gets_no_command
    sys = repo([tree("hand", "a" * 40, "release-1", ancestor: 0, path: "/code/acme/app-hand")])
    result = report(sys)[:repos].first
    entry = result[:worktrees].first

    assert_equal "removable", entry[:verdict]
    assert_match(/outside \.claude\/worktrees/, entry[:reason])
    assert_empty entry[:commands]
    assert_empty result[:commands]
  end

  # A detached worktree (pr-<N>, review-<N>) is matched to its PR by head.
  def test_a_detached_worktree_is_matched_to_its_pr_by_head
    prs = [pr(31, "MERGED", "feat", "a" * 40), pr(32, "OPEN", "other", "b" * 40)]
    sys = repo([tree("pr-31", "a" * 40, nil, ancestor: 1), tree("review-32", "b" * 40, nil, ancestor: 1)], prs: prs)

    assert_equal ["removable", { number: 31, state: "MERGED" }], verdict(sys, "pr-31").values_at(:verdict, :pr)
    assert_equal "open-pr", verdict(sys, "review-32")[:verdict]
  end

  # A branch only behind its merged PR's head holds nothing the PR lacks.
  def test_a_branch_behind_its_merged_pr_head_is_removable
    sys = repo([tree("b", "a" * 40, "behind", ancestor: 1), tree("x", "b" * 40, "ahead", ancestor: 1)],
               prs: [pr(8, "MERGED", "behind", "c" * 40), pr(9, "MERGED", "ahead", "d" * 40)])
    sys.on("git", "-C", MAIN, "merge-base", "--is-ancestor", "a" * 40, "c" * 40, status: 0)
    sys.on("git", "-C", MAIN, "merge-base", "--is-ancestor", "b" * 40, "d" * 40, status: 1)

    entry = verdict(sys, "b")
    assert_equal "removable", entry[:verdict]
    assert_match(/behind PR #8's head/, entry[:reason])
    assert_equal "unpushed", verdict(sys, "x")[:verdict]
  end

  def test_a_setup_line_of_none_is_not_quoted
    sys = repo([tree("st", "d" * 40, "stale", ancestor: 0)], agents: "- **Worktree setup:** none\n")

    entry = verdict(sys, "st")
    assert_equal "removable", entry[:verdict]
    assert_equal ["git -C #{MAIN} worktree remove #{TREES}/st && git -C #{MAIN} branch -D stale"], entry[:commands]
  end

  # A link back up the tree is reported once, never followed.
  def test_a_symlink_to_an_ancestor_is_not_followed
    sys = repo([tree("w1", "a" * 40, ancestor: 0)])
    sys.glob_result("#{TREES}/*", ["#{TREES}/w1", "#{TREES}/loop"])
    sys.dir("#{TREES}/loop")
    sys.resolve("#{TREES}/loop", "#{MAIN}/.claude")

    assert_equal ["#{TREES}/loop"], report(sys)[:repos].first[:manual].map { |m| m[:path] }
    refute_includes sys.globbed, "#{TREES}/loop/*"
  end

  def test_a_link_back_to_a_grouping_folder_is_read_once
    sys = repo([tree("w1", "a" * 40, ancestor: 0, path: "#{TREES}/grp/w1")])
    sys.glob_result("#{TREES}/*", ["#{TREES}/grp"])
    sys.glob_result("#{TREES}/grp/*", ["#{TREES}/grp/back", "#{TREES}/grp/w1"])
    sys.dir("#{TREES}/grp", "#{TREES}/grp/back")
    sys.resolve("#{TREES}/grp/back", "#{TREES}/grp")

    assert_equal ["#{TREES}/grp/back"], report(sys)[:repos].first[:manual].map { |m| m[:path] }
    assert_equal 1, sys.globbed.count("#{TREES}/grp/*")
  end

  # A link is never followed: it is reported, and the real folder is read.
  def test_a_link_to_a_grouping_folder_sorting_first_is_reported_not_followed
    sys = repo([tree("w1", "a" * 40, ancestor: 0, path: "#{TREES}/grp/w1")])
    sys.glob_result("#{TREES}/*", ["#{TREES}/alias", "#{TREES}/grp"])
    sys.glob_result("#{TREES}/grp/*", ["#{TREES}/grp/w1"])
    sys.dir("#{TREES}/alias", "#{TREES}/grp")
    sys.resolve("#{TREES}/alias", "#{TREES}/grp")

    manual = report(sys)[:repos].first[:manual]
    assert_equal ["#{TREES}/alias"], manual.map { |m| m[:path] }
    assert_match(/a link to #{Regexp.escape("#{TREES}/grp")}/, manual.first[:reason])
    refute_includes sys.globbed, "#{TREES}/alias/*"
  end

  def test_a_plain_folder_whose_realpath_is_spelled_differently_is_no_link
    nfd = "#{TREES}/cafe\u0301"
    nfc = "#{TREES}/caf\u00e9"
    sys = repo([tree("w1", "a" * 40, ancestor: 0, path: "#{nfc}/w1")])
    sys.glob_result("#{TREES}/*", [nfd])
    sys.glob_result("#{nfd}/*", ["#{nfd}/w1", "#{nfd}/stray"])
    sys.dir(nfd, "#{nfd}/stray")
    sys.resolve(nfd, nfc, link: false)
    sys.resolve("#{nfd}/w1", "#{nfc}/w1", link: false)
    sys.resolve("#{nfd}/stray", "#{nfc}/stray", link: false)

    assert_equal ["#{nfd}/stray"], report(sys)[:repos].first[:manual].map { |m| m[:path] }
  end

  def test_a_folder_grouping_worktrees_is_not_dangling
    sys = repo([tree("w1", "a" * 40, ancestor: 0, path: "#{TREES}/grp/w1")])
    sys.glob_result("#{TREES}/*", ["#{TREES}/grp"])
    sys.glob_result("#{TREES}/grp/*", ["#{TREES}/grp/w1", "#{TREES}/grp/stray"])
    sys.dir("#{TREES}/grp", "#{TREES}/grp/stray")

    assert_equal ["#{TREES}/grp/stray"], report(sys)[:repos].first[:manual].map { |m| m[:path] }
  end

  # --- precedence: each pair of neighbours, the earlier wins --------------------

  def test_current_wins_over_in_use
    lsof = "p#{SELF}\nfcwd\nn/elsewhere\np70\nfcwd\nn#{TREES}/a\n"
    sys = repo([tree("a", "a" * 40, ancestor: 0)], lsof: lsof)

    assert_equal "current", verdict(sys, "a", cwd: "#{TREES}/a")[:verdict]
  end

  def test_in_use_wins_over_prunable_and_prunable_over_locked
    lsof = "p#{SELF}\nfcwd\nn/elsewhere\np70\nfcwd\nn#{TREES}/gone\n"
    sys = repo([tree("gone", "a" * 40, exists: false, prunable: true),
                tree("lp", "b" * 40, exists: false, prunable: true, locked: true)], lsof: lsof)

    assert_equal "in-use", verdict(sys, "gone")[:verdict]
    assert_equal "prunable", verdict(sys, "lp")[:verdict]
  end

  def test_locked_wins_over_fresh_and_fresh_over_dirty
    sys = repo([tree("lf", "a" * 40, ancestor: 0, locked: true, made: 60),
                tree("fd", "b" * 40, ancestor: 0, made: 60, status: "?? x\n")])

    assert_equal "locked", verdict(sys, "lf")[:verdict]
    assert_equal "fresh", verdict(sys, "fd")[:verdict]
  end

  def test_dirty_wins_over_open_pr_and_open_pr_over_an_ancestor
    prs = [pr(1, "OPEN", "dp", "a" * 40), pr(2, "OPEN", "oa", "b" * 40)]
    sys = repo([tree("dp", "a" * 40, "dp", ancestor: 1, status: " M x\n"),
                tree("oa", "b" * 40, "oa", ancestor: 0)], prs: prs)

    assert_equal "dirty", verdict(sys, "dp")[:verdict]
    assert_equal "open-pr", verdict(sys, "oa")[:verdict]
  end

  # A merged or closed PR with another head keeps the worktree, unless HEAD
  # is already on the default branch: then nothing local can be lost.
  def test_a_merged_or_closed_pr_with_another_head_is_unpushed_unless_head_is_on_main
    prs = [pr(5, "MERGED", "m", "c" * 40), pr(6, "CLOSED", "c", "d" * 40), pr(7, "MERGED", "on", "e" * 40)]
    sys = repo([tree("m", "a" * 40, "m", ancestor: 1), tree("c", "b" * 40, "c", ancestor: 1),
                tree("on", "f" * 40, "on", ancestor: 0)], prs: prs)

    assert_equal "unpushed", verdict(sys, "m")[:verdict]
    assert_equal ["unpushed", { number: 6, state: "CLOSED" }], verdict(sys, "c").values_at(:verdict, :pr)
    on = verdict(sys, "on")
    assert_equal ["removable", { number: 7, state: "MERGED" }], on.values_at(:verdict, :pr)
    assert_match(/nothing ahead of origin\/main/, on[:reason])
  end

  def test_the_scripts_own_process_never_keeps_a_worktree
    sys = repo([tree("a", "a" * 40, ancestor: 0)], lsof: "p#{SELF}\nfcwd\nn#{TREES}/a\n")

    entry = verdict(sys, "a")
    assert_empty entry[:pids]
    assert_equal "removable", entry[:verdict]
  end

  def test_fresh_means_under_an_hour
    sys = repo([tree("young", "a" * 40, ancestor: 0, made: 59 * 60), tree("old", "b" * 40, ancestor: 0, made: 61 * 60)])

    assert_equal "fresh", verdict(sys, "young")[:verdict]
    assert_equal "removable", verdict(sys, "old")[:verdict]
  end

  # --- the JSON shape and the commands ----------------------------------------

  def test_the_json_shape
    sys = repo([tree("sq", "a" * 40, "squashed", ancestor: 1, age: 12)], prs: [pr(7, "MERGED", "squashed", "a" * 40)])
    out = StringIO.new

    assert_equal 0, Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere", "--json"], system: sys, out: out)
    entry = JSON.parse(out.string)["repos"].first["worktrees"].first
    assert_equal %w[path repo branch pr dirty age_days last_activity idle_seconds size_kb ignored pids verdict reason commands].sort, entry.keys.sort
    assert_equal({ "number" => 7, "state" => "MERGED" }, entry["pr"])
    assert_equal 12, entry["age_days"]
    assert_equal MAIN, entry["repo"]
    assert_equal false, entry["dirty"]
  end

  def test_safe_commands_remove_without_force_then_delete_a_named_branch
    sys = repo([tree("st", "d" * 40, "stale", ancestor: 0), tree("de", "c" * 40, nil, ancestor: 0)])

    st = verdict(sys, "st")[:commands]
    assert_equal ["git -C #{MAIN} worktree remove #{TREES}/st && git -C #{MAIN} branch -D stale"], st
    assert_equal ["git -C #{MAIN} worktree remove #{TREES}/de"], verdict(sys, "de")[:commands]
    refute(st.any? { |c| c.include?("--force") })
  end

  def test_the_default_branch_is_never_deleted
    sys = repo([tree("onmain", "d" * 40, "main", ancestor: 0)])

    commands = verdict(sys, "onmain")[:commands]
    assert_equal ["git -C #{MAIN} worktree remove #{TREES}/onmain"], commands
  end

  # The prune line is for a person's own terminal, where the plugin's bin/ is
  # not on PATH: it names the launcher by its absolute path.
  def test_the_repository_lines_run_once_after_every_removal
    sys = repo([tree("a", "a" * 40, ancestor: 0), tree("b", "b" * 40, ancestor: 0)])

    commands = with_launcher(nil) { report(sys)[:repos].first[:commands] }
    launcher = File.expand_path("../plugins/flow/bin/flow-tools", __dir__)
    assert_equal ["#{launcher} snapshot prune --root #{MAIN}", "git -C #{MAIN} worktree prune"], commands
  end

  # The launcher exports its resolved path, so a binary run from the cache
  # prints the same line.
  def test_the_launcher_the_environment_names_wins
    sys = repo([tree("a", "a" * 40, ancestor: 0)])

    commands = with_launcher("/opt/flow tools/bin/flow-tools") { report(sys)[:repos].first[:commands] }
    assert_equal "/opt/flow\\ tools/bin/flow-tools snapshot prune --root #{MAIN}", commands.first
  end

  def with_launcher(path)
    saved = ENV.fetch("FLOW_TOOLS_LAUNCHER", nil)
    path ? ENV["FLOW_TOOLS_LAUNCHER"] = path : ENV.delete("FLOW_TOOLS_LAUNCHER")
    yield
  ensure
    saved ? ENV["FLOW_TOOLS_LAUNCHER"] = saved : ENV.delete("FLOW_TOOLS_LAUNCHER")
  end

  def test_no_repository_lines_when_nothing_is_removable
    sys = repo([tree("u", "a" * 40, ancestor: 0, status: " M app.rb\n")])

    assert_empty report(sys)[:repos].first[:commands]
  end

  def test_the_worktree_setup_undo_comes_first
    agents = "# App\n\n## Workflow\n\n- **Worktree setup:** `bin/setup-worktree <N>`; undo `bin/drop-worktree <N>`\n"
    sys = repo([tree("st", "d" * 40, "stale", ancestor: 0)], agents: agents)

    commands = verdict(sys, "st")[:commands]
    assert_equal "# undo first (Workflow → Worktree setup): `bin/setup-worktree <N>`; undo `bin/drop-worktree <N>`",
                 commands.first
    assert_match(/\Agit -C .* worktree remove/, commands.last)
  end

  def test_the_human_output_quotes_the_undo_once_per_repository
    agents = "- **Worktree setup:** `bin/setup <N>`; undo `bin/drop <N>`\n"
    sys = repo([tree("a", "a" * 40, ancestor: 0), tree("b", "b" * 40, ancestor: 0)], agents: agents)
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)

    assert_equal 1, out.string.scan("# undo first").size
    assert_equal 2, out.string.scan("worktree remove").size
  end

  def test_paths_with_spaces_are_quoted
    spaced = "#{TREES}/my tree"
    sys = repo([tree("x", "d" * 40, "stale", ancestor: 0, path: spaced)])

    commands = entries(sys).first[:commands]
    assert_equal ["git -C #{MAIN} worktree remove #{TREES}/my\\ tree && git -C #{MAIN} branch -D stale"], commands
  end

  # --- dangling directories ----------------------------------------------------

  def test_dangling_directories_go_to_manual_and_never_get_a_command
    sys = repo([tree("a", "a" * 40, ancestor: 0)])
    sys.glob_result("#{TREES}/*", ["#{TREES}/a", "#{TREES}/orphan", "#{TREES}/stray"])
    sys.dir("#{TREES}/orphan", "#{TREES}/stray")
    sys.file("#{TREES}/orphan/.git", "gitdir: #{MAIN}/.git/worktrees/orphan\n")

    result = report(sys)[:repos].first
    manual = result[:manual]
    assert_equal ["#{TREES}/orphan", "#{TREES}/stray"], manual.map { |m| m[:path] }
    assert_match(/points at .*orphan, which is gone/, manual.first[:reason])
    assert_match(/not registered/, manual.last[:reason])
    all = result[:commands] + result[:worktrees].flat_map { |e| e[:commands] }
    refute(all.any? { |c| c.include?("rm ") })
  end

  # --- one read each ---------------------------------------------------------

  def test_one_process_read_and_one_gh_call_per_repository
    sys = repo([tree("a", "a" * 40, ancestor: 1), tree("b", "b" * 40, ancestor: 1)])
    report(sys)

    assert_equal 1, sys.calls.count { |argv, _| argv.first == "lsof" }
    gh = sys.calls.select { |argv, _| argv.first == "gh" }
    assert_equal [[GH, MAIN]], gh
  end

  def test_no_gh_call_without_a_worktree_besides_main
    sys = repo([])
    report(sys)

    assert_empty(sys.calls.select { |argv, _| argv.first == "gh" })
  end

  def test_linux_reads_proc
    sys = repo([tree("b", "b" * 40, ancestor: 0)], platform: :linux)
    sys.glob_result("/proc/[0-9]*", ["/proc/#{SELF}", "/proc/91"])
    sys.link("/proc/#{SELF}/cwd", "/elsewhere")
    sys.link("/proc/91/cwd", "#{TREES}/b (deleted)")

    entry = verdict(sys, "b")
    assert_equal "in-use", entry[:verdict]
    assert_equal [91], entry[:pids]
    assert_empty(sys.calls.select { |argv, _| argv.first == "lsof" })
  end

  # A live directory may end in " (deleted)": only a cwd that is gone loses
  # the kernel's marker.
  def test_a_live_directory_named_deleted_keeps_its_name
    sys = repo([tree("x (deleted)", "a" * 40, ancestor: 0), tree("x", "b" * 40, ancestor: 0)], platform: :linux)
    sys.glob_result("/proc/[0-9]*", ["/proc/#{SELF}", "/proc/92"])
    sys.link("/proc/#{SELF}/cwd", "/elsewhere")
    sys.link("/proc/92/cwd", "#{TREES}/x (deleted)")

    assert_equal [92], verdict(sys, "x (deleted)")[:pids]
    assert_equal [], verdict(sys, "x")[:pids]
  end

  # Only a cwd the kernel marked " (deleted)" is checked on disk: a stat on a
  # hung network mount would block the sweep.
  def test_proc_checks_the_disk_only_for_a_deleted_cwd
    sys = repo([tree("x", "a" * 40, ancestor: 0)], platform: :linux)
    sys.glob_result("/proc/[0-9]*", ["/proc/#{SELF}", "/proc/95", "/proc/96"])
    sys.link("/proc/#{SELF}/cwd", "/elsewhere")
    sys.link("/proc/95/cwd", "/mnt/nfs/app")
    sys.link("/proc/96/cwd", "#{TREES}/x (deleted)")
    entries(sys)

    assert_empty(sys.checked & ["/elsewhere", "/mnt/nfs/app"])
    assert_includes sys.checked, "#{TREES}/x (deleted)"
  end

  # lsof exits nonzero when it could not read every process: a partial list
  # cannot prove a worktree unused.
  def test_a_failed_lsof_makes_the_process_list_unreadable
    sys = repo([tree("x", "a" * 40, ancestor: 0)], lsof_status: 1)

    assert_equal "unknown", verdict(sys, "x")[:verdict]
    assert_match(/process list could not be read/, verdict(sys, "x")[:reason])
  end

  # A glob character in a parent folder is literal: only the last part is a
  # pattern.
  def test_glob_characters_in_a_path_are_escaped
    assert_equal "/code/\\[x\\]/\\{a,b\\}/\\*\\?", Worktrees.glob_escape("/code/[x]/{a,b}/*?")
    Dir.mktmpdir do |dir|
      parent = File.join(File.realpath(dir), "[ab]")
      Dir.mkdir(parent)
      Dir.mkdir(File.join(parent, "kid"))
      assert_equal [File.join(parent, "kid")], Worktrees::System.new.glob(File.join(Worktrees.glob_escape(parent), "*"))
    end
  end

  def test_the_scans_escape_their_fixed_paths
    sys = machine({})
    Worktrees.scan_all(root: "/code/[x]", cwd: "/elsewhere", system: sys)
    assert_includes sys.globbed, "/code/\\[x\\]/*/.git"

  end

  # Each level below .claude/worktrees is escaped too: a grouping folder
  # named with a glob character is still looked into.
  def test_a_grouping_folder_with_a_glob_character_is_looked_into
    sys = repo([tree("w1", "a" * 40, ancestor: 0, path: "#{TREES}/[g]/w1")])
    sys.glob_result("#{TREES}/*", ["#{TREES}/[g]"])
    sys.glob_result("#{TREES}/\\[g\\]/*", ["#{TREES}/[g]/w1", "#{TREES}/[g]/stray"])
    sys.dir("#{TREES}/[g]", "#{TREES}/[g]/stray")

    assert_equal ["#{TREES}/[g]/stray"], report(sys)[:repos].first[:manual].map { |m| m[:path] }
  end

  def test_glob_escape_keeps_a_name_that_is_not_utf8
    name = "/home/caf\xE9[x]".dup.force_encoding(Encoding::UTF_8)
    assert_equal "/home/caf\xE9\\[x\\]".b, Worktrees.glob_escape(name).b
    assert_equal Encoding::UTF_8, Worktrees.glob_escape(name).encoding
  end

  # A broken link under .claude/worktrees is still reported, with its target.
  def test_a_broken_link_is_reported
    sys = repo([])
    sys.glob_result("#{TREES}/*", ["#{TREES}/dead"])
    sys.resolve("#{TREES}/dead", "#{TREES}/dead")
    sys.link("#{TREES}/dead", "/gone")

    manual = report(sys)[:repos].first[:manual]
    assert_equal [["#{TREES}/dead", "a broken link to /gone"]], manual.map { |m| [m[:path], m[:reason]] }
  end

  # Only the first space separates a field from its value.
  def test_a_lock_reason_keeps_its_leading_space
    trees = Worktrees.parse_porcelain("worktree /a\0HEAD #{'0' * 40}\0\0worktree /b\0HEAD #{'a' * 40}\0locked  two\0\0" \
                                      "worktree /c\0HEAD #{'b' * 40}\0locked\0")
    assert_equal [nil, " two", true], trees.map { |t| t[:locked] }
  end

  # git prints the top level with one newline; a name may end in a space.
  def test_the_top_level_keeps_a_trailing_space
    sys = FakeSystem.new
    @systems << sys
    sys.on("git", "-C", "/w", "rev-parse", "--show-toplevel", out: "/code/app \n")

    assert_equal "/code/app ", Worktrees.toplevel("/w", sys)
  end

  # --- --all -----------------------------------------------------------------

  ROOT = "/code"

  def machine(clones)
    sys = FakeSystem.new
    @systems << sys
    sys.on("lsof", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", out: "p#{SELF}\nfcwd\nn/elsewhere\n")
    shallow = clones.keys.select { |path| path.b.count("/") == 2 }
    deep = clones.keys - shallow
    sys.glob_result("#{ROOT}/*/.git", shallow.map { |p| "#{p}/.git" })
    sys.glob_result("#{ROOT}/*/*/.git", deep.map { |p| "#{p}/.git" })
    clones.each do |path, origin|
      sys.dir(path, "#{path}/.git")
      sys.on("git", "-C", path, "remote", "get-url", "origin", out: "#{origin}\n")
      sys.on("git", "-C", path, "worktree", "list", "--porcelain", "-z", out: z("worktree #{path}\nHEAD #{'0' * 40}\nbranch refs/heads/main\n"))
    end
    sys
  end

  def all(sys)
    Worktrees.scan_all(root: ROOT, cwd: "/elsewhere", system: sys)
  end

  def test_all_discovers_clones_shallowly
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git", "/code/solo" => "https://github.com/me/solo")
    result = all(sys)

    assert_equal ["#{ROOT}/*/.git", "#{ROOT}/*/*/.git"], sys.globbed.reject { |g| g.include?(".claude/worktrees") }
    targets = sys.calls.map { |argv, _| argv[2] if argv[0] == "git" }.compact.uniq.sort
    assert_equal ["/code/acme/app", "/code/solo"], targets
    assert_equal 1, sys.calls.count { |argv, _| argv.first == "lsof" }
    assert_empty(sys.calls.select { |argv, _| argv.first == "gh" })
    assert_equal 2, result[:clones]
  end

  def test_all_finds_duplicates_across_url_forms
    sys = machine("/code/acme/app" => "git@github.com:Acme/App.git",
                  "/code/other/app" => "https://github.com/acme/app",
                  "/code/old/app-copy" => "ssh://git@github.com/acme/app.git")
    dup = all(sys)[:duplicates]

    assert_equal 1, dup.size
    assert_equal "acme/app", dup.first[:origin]
    assert_equal ["/code/acme/app", "/code/old/app-copy", "/code/other/app"], dup.first[:clones]
  end

  def test_numbered_clones_beside_their_primary_are_parallel_not_duplicates
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git",
                  "/code/acme/app-2" => "git@github.com:acme/app.git",
                  "/code/acme/app-3" => "https://github.com/acme/app.git")
    result = all(sys)

    assert_empty result[:duplicates]
    assert_equal [{ primary: "/code/acme/app", clones: ["/code/acme/app-2", "/code/acme/app-3"] }], result[:parallel]
    assert_empty result[:not_canonical]
  end

  def test_a_numbered_clone_elsewhere_is_a_duplicate
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git", "/code/old/app-2" => "git@github.com:acme/app.git")

    assert_equal ["/code/acme/app", "/code/old/app-2"], all(sys)[:duplicates].first[:clones]
  end

  # Under a C locale a non-ASCII argument arrives untagged (ASCII-8BIT or
  # US-ASCII): every path is re-tagged UTF-8.
  def test_cli_paths_are_tagged_utf8
    assert_equal ["/caf\u00e9", Encoding::UTF_8], [Worktrees::CLI.path("/caf\xC3\xA9".b), Worktrees::CLI.path("/caf\xC3\xA9".b).encoding]
  end

  # A relative or ~ argument under a C locale, from a non-ASCII directory:
  # expanded without mixing encodings.
  def test_relative_and_home_arguments_expand_under_a_c_locale
    Dir.mktmpdir do |dir|
      here = File.join(File.realpath(dir), "z\u00f6o")
      Dir.mkdir(here)
      script = File.expand_path("../plugins/flow/skills/worktrees/worktrees", __dir__)
      code = "require #{script.dump}; puts Worktrees::CLI.path(ARGV[0]), Worktrees::CLI.path(ARGV[1])"
      env = { "LC_ALL" => "C", "LANG" => "C", "HOME" => here }
      out, err, status = Open3.capture3(env, RbConfig.ruby, "-e", code, "./\u00e4pp", "~/C\u00f6de", chdir: here)

      assert status.success?, err
      assert_equal ["#{here}/\u00e4pp", "#{here}/C\u00f6de"], out.force_encoding(Encoding::UTF_8).lines.map(&:chomp)
    end
  end

  # A numbered clone of a primary whose name is not UTF-8 is still parallel.
  def test_a_numbered_clone_of_a_primary_that_is_not_utf8_is_parallel
    primary = "/code/acme/caf\xE9".dup.force_encoding(Encoding::UTF_8)
    slot = "/code/acme/caf\xE9-2".dup.force_encoding(Encoding::UTF_8)
    sys = machine(primary => "git@github.com:acme/cafe.git", slot => "git@github.com:acme/cafe.git")
    result = all(sys)

    assert_equal [{ primary: primary, clones: [slot] }], result[:parallel]
    assert_empty result[:duplicates]
  end

  # An empty or relative HOME is an error, as File.expand_path makes it, never
  # a scan of /Code or of a folder under the working directory.
  def test_a_home_that_is_not_absolute_is_an_error
    home = ENV["HOME"]
    ["", "rel"].each do |value|
      ENV["HOME"] = value
      assert_raises(ArgumentError) { Worktrees::CLI.path("~/Code") }
    end
  ensure
    ENV["HOME"] = home
  end

  # The root is re-tagged, so a clone directly under a non-ASCII root is still
  # compared with it.
  def test_a_non_ascii_root_from_a_c_locale_still_flags_a_clone_directly_under_it
    root = "/caf\u00e9"
    sys = FakeSystem.new
    @systems << sys
    sys.on("lsof", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", out: "p#{SELF}\nfcwd\nn/elsewhere\n")
    sys.glob_result("#{root}/*/.git", ["#{root}/top/.git"])
    sys.glob_result("#{root}/*/*/.git", [])
    sys.dir("#{root}/top", "#{root}/top/.git")
    sys.on("git", "-C", "#{root}/top", "remote", "get-url", "origin", out: "git@github.com:me/top.git\n")
    sys.on("git", "-C", "#{root}/top", "worktree", "list", "--porcelain", "-z",
           out: z("worktree #{root}/top\nHEAD #{'0' * 40}\nbranch refs/heads/main\n"))
    argv = ["--all", "--root", root, "--cwd", "/elsewhere", "--json"].map { |a| a.b.force_encoding(Encoding::US_ASCII) }
    out = StringIO.new

    assert_equal 0, Worktrees::CLI.run(argv, system: sys, out: out)
    assert_equal ["#{root}/top"], JSON.parse(out.string)["not_canonical"].map { |n| n["path"] }
  end

  # Linux allows a clone folder name that is not UTF-8: --all still reports.
  def test_all_survives_a_clone_folder_that_is_not_utf8
    bad = "/code/acme/caf\xE9".dup.force_encoding(Encoding::UTF_8)
    sys = machine(bad => "git@github.com:acme/cafe.git", "/code/acme/cafe-2" => "git@github.com:acme/cafe.git")
    out = StringIO.new

    assert_equal 0, Worktrees::CLI.run(["--all", "--root", ROOT, "--cwd", "/elsewhere"], system: sys, out: out)
    assert_includes out.string, "/code/acme/caf\uFFFD"
  end

  def test_not_canonical_unless_owner_folder_or_alias_folder
    sys = machine("/code/Acme/App" => "git@github.com:acme/app.git",
                  "/code/zoo/lib" => "git@github.com:zoolutions/lib.git",
                  "/code/zoo/kit" => "git@github.com:zoolutions/kit.git",
                  "/code/mixed/one" => "git@github.com:a/one.git",
                  "/code/mixed/two" => "git@github.com:b/two.git",
                  "/code/acme/renamed" => "git@github.com:acme/real-name.git",
                  "/code/top" => "git@github.com:me/top.git")
    paths = all(sys)[:not_canonical].map { |n| n[:path] }

    assert_equal ["/code/acme/renamed", "/code/mixed/one", "/code/mixed/two", "/code/top"], paths.sort
  end

  # An alias folder is its owner's when most of its GitHub clones are: a fork
  # or a sister company's repository beside them does not undo that.
  def test_an_alias_folder_is_the_owner_most_of_its_clones_have
    sys = machine("/code/manza/app" => "git@github.com:getmanza/app.git",
                  "/code/manza/api" => "git@github.com:getmanza/api.git",
                  "/code/manza/web" => "git@github.com:getmanza/web.git",
                  "/code/manza/zazu" => "git@github.com:getzazu/zazu.git")
    paths = all(sys)[:not_canonical].map { |n| n[:path] }

    assert_equal ["/code/manza/zazu"], paths
  end

  # Repositories are counted, not clones: numbered slots do not outvote.
  def test_numbered_slots_do_not_make_a_majority
    sys = machine("/code/co/a" => "git@github.com:x/a.git", "/code/co/a-2" => "git@github.com:x/a.git",
                  "/code/co/a-3" => "git@github.com:x/a.git",
                  "/code/co/b" => "git@github.com:y/b.git", "/code/co/c" => "git@github.com:y/c.git")

    assert_equal ["/code/co/a"], all(sys)[:not_canonical].map { |n| n[:path] }
  end

  # A folder named for one of its owners is that owner's, never another's alias.
  def test_an_owner_folder_is_no_alias_for_another_owner
    sys = machine("/code/y/a" => "git@github.com:x/a.git", "/code/y/b" => "git@github.com:x/b.git",
                  "/code/y/c" => "git@github.com:y/c.git")

    assert_equal ["/code/y/a", "/code/y/b"], all(sys)[:not_canonical].map { |n| n[:path] }
  end

  def test_all_reports_worktrees_of_every_clone
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git")
    sys.on("git", "-C", "/code/acme/app", "worktree", "list", "--porcelain", "-z",
           out: z("worktree /code/acme/app\nHEAD #{'0' * 40}\nbranch refs/heads/main\n\n" \
                  "worktree /code/acme/app/.claude/worktrees/x\nHEAD #{'a' * 40}\nbranch refs/heads/x\n"))
    sys.on(*GH, out: "[]")
    sys.dir("/code/acme/app/.claude/worktrees/x")
    sys.on("git", "--no-optional-locks", "-C", "/code/acme/app/.claude/worktrees/x", "status", "--porcelain",
           "--untracked-files=normal")
    sys.on("git", "-C", "/code/acme/app/.claude/worktrees/x", "rev-parse", "--absolute-git-dir",
           out: "/code/acme/app/.git/worktrees/x\n")
    sys.on("git", "-C", "/code/acme/app/.claude/worktrees/x", "ls-files", "--others", "--ignored",
           "--exclude-standard", "--directory", "-z")
    sys.on("git", "-C", "/code/acme/app", "symbolic-ref", "refs/remotes/origin/HEAD", out: "refs/remotes/origin/main\n")
    sys.on("git", "-C", "/code/acme/app", "merge-base", "--is-ancestor", "a" * 40, "origin/main", status: 0)
    repos = all(sys)[:repos]

    assert_equal ["/code/acme/app"], repos.map { |r| r[:repo] }
    assert_equal "removable", repos.first[:worktrees].first[:verdict]
  end

  def test_a_broken_clone_is_skipped_not_fatal
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git", "/code/acme/broken" => "git@github.com:acme/broken.git")
    sys.on("git", "-C", "/code/acme/broken", "worktree", "list", "--porcelain", "-z", status: 128)
    sys.on("git", "-C", "/code/acme/app", "worktree", "list", "--porcelain", "-z",
           out: z("worktree /code/acme/app\nHEAD #{'0' * 40}\nbranch refs/heads/main\n\n" \
                  "worktree /code/acme/app/.claude/worktrees/x\nHEAD #{'a' * 40}\nbranch refs/heads/x\nlocked\n"))
    sys.dir("/code/acme/app/.claude/worktrees/x")
    sys.on(*GH, out: "[]")
    result = all(sys)

    assert_equal 2, result[:clones]
    assert_equal ["/code/acme/app"], result[:repos].map { |r| r[:repo] }
  end

  # --- size, activity, patch merges, ignored files ---------------------------------

  def test_size_comes_from_du_and_the_total_is_what_safe_to_remove_frees
    sys = repo([tree("a", "a" * 40, ancestor: 1, kb: 2048), tree("b", "b" * 40, ancestor: 0, kb: 3 * 1024 * 1024),
                tree("c", "c" * 40, ancestor: 1, status: "?? x\n", kb: 500)])
    sys.on("git", "-C", MAIN, "merge-base", "origin/main", "a" * 40)
    entries = report(sys)[:repos].first
    sizes = entries[:worktrees].map { |e| [File.basename(e[:path]), e[:size_kb]] }.to_h

    assert_equal({ "a" => 2048, "b" => 3 * 1024 * 1024, "c" => 500 }, sizes)
    assert_equal({ total: 3 * 1024 * 1024, unknown: 0 }, entries[:freed_kb])
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)
    assert_includes out.string, "Safe to remove (frees 3.0G):"
    assert_match(/\ba\b.*\b2M\b/, out.string)
  end

  def test_du_runs_under_a_time_limit_and_a_failure_prints_a_question_mark
    sys = repo([tree("a", "a" * 40, ancestor: 0, kb: nil), tree("b", "b" * 40, ancestor: 0, kb: 10)])
    sys.on("du", "-sk", "#{TREES}/a", out: "", status: 124)
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)

    assert_nil entries(sys).find { |e| e[:path].end_with?("/a") }[:size_kb]
    assert_includes out.string, "Safe to remove (frees at least 10K, 1 unmeasured):"
    assert_match(%r{worktrees/a .* \? }, out.string)
  end

  def test_no_size_runs_no_du
    sys = repo([tree("a", "a" * 40, ancestor: 0)])
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere", "--no-size", "--json"], system: sys, out: out)

    refute(sys.calls.any? { |argv, _| argv.first == "du" })
    json = JSON.parse(out.string)["repos"].first
    assert_nil json["freed_kb"]
    assert_nil json["worktrees"].first["size_kb"]
  end

  def test_the_real_du_times_out_and_reports_a_size
    Dir.mktmpdir do |dir|
      File.write(File.join(dir, "f"), "x" * 5000)
      sys = Worktrees::System.new

      assert_operator sys.run(["du", "-sk", dir], timeout: 10).out.to_i, :>=, 4
      slow = sys.run(["sleep", "5"], timeout: 0.2)
      assert_equal 124, slow.status
      assert_equal 127, sys.run(["no-such-command-here"], timeout: 1).status
    end
  end

  def test_last_activity_is_the_newest_of_commit_index_and_uncommitted_files
    sys = repo([tree("a", "a" * 40, ancestor: 1, age: 5, status: " M app.rb\n?? new.txt\n")])
    sys.file("#{TREES}/a/.git", "gitdir: #{MAIN}/.git/worktrees/a\n", mtime: NOW - 30 * DAY)
    sys.file("#{MAIN}/.git/worktrees/a/index", "", mtime: NOW - 2 * DAY)
    sys.file("#{TREES}/a/app.rb", "", mtime: NOW - 5 * 3600)
    sys.file("#{TREES}/a/new.txt", "", mtime: NOW - 9 * 3600)
    entry = verdict(sys, "a")

    assert_equal 5 * 3600, entry[:idle_seconds]
    assert_equal 5, entry[:age_days]
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)
    assert_match(/\b5d\s+5h\b/, out.string)
  end

  def test_activity_ages_print_as_minutes_hours_days
    assert_equal "12m", Worktrees.idle(12 * 60)
    assert_equal "5h", Worktrees.idle(5 * 3600 + 59)
    assert_equal "3d", Worktrees.idle(3 * DAY + 5)
  end

  def test_activity_reads_only_the_listed_files_and_never_walks_a_tree
    sys = repo([tree("a", "a" * 40, ancestor: 1, status: (1..300).map { |i| "?? f#{i}\n" }.join)])
    verdict(sys, "a")

    assert_empty(sys.globbed.grep(/worktrees\/a/))
  end

  # A squash merge leaves the branch's commits off the default branch by hash:
  # patch-id finds its changes there without gh.
  def patch_fixture(head: "d" * 40, base: "9" * 40, cherry: nil, cherry_status: 0, mine: "p1", theirs: %w[p0 p1])
    sys = repo([tree("sq", head, "feature", ancestor: 1)], gh_status: 1)
    sys.on("git", "-C", MAIN, "merge-base", "origin/main", head, out: "#{base}\n", status: base ? 0 : 1)
    sys.on("git", "-C", MAIN, "cherry", "origin/main", head, out: cherry.to_s, status: cherry_status)
    sys.on("git", "-C", MAIN, "diff", "--no-ext-diff", base, head, out: "DIFF-MINE\n")
    sys.on("git", "-C", MAIN, "log", "-p", "--no-ext-diff", "--no-merges", "-n", "300", "#{base}..origin/main",
           out: "LOG-THEIRS\n")
    sys.on("git", "-C", MAIN, "patch-id", "--stable", out: "")
    sys.define_singleton_method(:run) do |argv, **opts|
      if argv[0..4] == ["git", "-C", MAIN, "patch-id", "--stable"]
        @calls << [argv, nil]
        text = opts[:stdin] == "DIFF-MINE\n" ? "#{mine} #{'0' * 40}\n" : theirs.map { |id| "#{id} #{'1' * 40}\n" }.join
        return Worktrees::Result.new(text, 0)
      end
      super(argv, **opts)
    end
    sys
  end

  def with_ancestry(sys, head, status)
    sys.on("git", "-C", MAIN, "merge-base", "--is-ancestor", head, "origin/main", status: status)
  end

  def test_a_squash_merge_is_removable_without_gh_and_says_why
    sys = patch_fixture
    with_ancestry(sys, "d" * 40, 1)
    entry = verdict(sys, "sq")

    assert_equal "removable", entry[:verdict]
    assert_includes entry[:reason], "merged by squash"
    refute_empty entry[:commands]
  end

  def test_a_rebase_merge_where_every_commit_is_on_main_is_removable
    sys = patch_fixture(cherry: "- aaa\n- bbb\n")
    with_ancestry(sys, "d" * 40, 1)
    entry = verdict(sys, "sq")

    assert_equal "removable", entry[:verdict]
    assert_includes entry[:reason], "merged by rebase"
  end

  def test_one_commit_not_on_main_keeps_a_branch_unpushed
    sys = patch_fixture(cherry: "- aaa\n+ bbb\n", mine: "px", theirs: %w[p0])
    with_ancestry(sys, "d" * 40, 1)
    entry = verdict(sys, "sq")

    assert_equal "unknown", entry[:verdict]
  end

  def test_a_branch_whose_changes_are_not_on_main_stays_unpushed_when_gh_works
    sys = patch_fixture(mine: "px", theirs: %w[p0])
    sys.on(*GH, out: "[]")
    entry = verdict(sys, "sq")

    assert_equal "unpushed", entry[:verdict]
  end

  def test_a_squash_merge_does_not_override_a_dirty_tree
    sys = patch_fixture
    sys.on("git", "--no-optional-locks", "-C", "#{TREES}/sq", "status", "--porcelain", "--untracked-files=normal",
           out: " M a\n")

    assert_equal "dirty", verdict(sys, "sq")[:verdict]
  end

  def test_a_closed_pr_with_other_commits_whose_changes_are_on_main_is_removable
    sys = patch_fixture
    sys.on(*GH, out: JSON.generate([pr(5, "MERGED", "feature", "e" * 40)]))
    sys.on("git", "-C", MAIN, "merge-base", "--is-ancestor", "d" * 40, "e" * 40, status: 1)
    entry = verdict(sys, "sq")

    assert_equal "removable", entry[:verdict]
    assert_includes entry[:reason], "merged by squash"
  end

  def test_ignored_files_that_are_not_regenerable_and_differ_keep_a_worktree
    sys = repo([tree("a", "a" * 40, ancestor: 0, ignored: ".env\0node_modules/\0config/master.key\0log/\0tmp/\0")])
    sys.same("#{TREES}/a/config/master.key", "#{MAIN}/config/master.key")
    entry = verdict(sys, "a")

    assert_equal "ignored-files", entry[:verdict]
    assert_equal [".env"], entry[:ignored]
    assert_includes entry[:reason], ".env"
    assert_empty entry[:commands]
  end

  def test_an_ignored_file_identical_to_the_primarys_is_a_copy_not_work
    sys = repo([tree("a", "a" * 40, ancestor: 0, ignored: ".env\0")])
    sys.same("#{TREES}/a/.env", "#{MAIN}/.env")

    assert_equal "removable", verdict(sys, "a")[:verdict]
  end

  def test_an_ignored_folder_is_compared_file_by_file
    sys = repo([tree("a", "a" * 40, ancestor: 0, ignored: "secrets/\0")])
    sys.tree_files("#{TREES}/a/secrets", ["#{TREES}/a/secrets/k1", "#{TREES}/a/secrets/k2"])
    sys.same("#{TREES}/a/secrets/k1", "#{MAIN}/secrets/k1")

    assert_equal "ignored-files", verdict(sys, "a")[:verdict]
    sys.same("#{TREES}/a/secrets/k2", "#{MAIN}/secrets/k2")
    assert_equal "removable", verdict(sys, "a")[:verdict]
  end

  def test_ignored_files_are_only_looked_for_when_the_worktree_would_be_removable
    sys = repo([tree("a", "a" * 40, ancestor: 1, ignored: ".env\0")])

    assert_equal "unpushed", verdict(sys, "a")[:verdict]
    refute(sys.calls.any? { |argv, _| argv.include?("ls-files") })
  end

  def test_a_failed_ignored_listing_is_unknown_not_removable
    sys = repo([tree("a", "a" * 40, ancestor: 0)])
    sys.on("git", "-C", "#{TREES}/a", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z",
           status: 128)

    assert_equal "unknown", verdict(sys, "a")[:verdict]
  end

  # --- the same against real repositories --------------------------------------------

  class QuietSystem < Worktrees::System
    def run(argv, **opts)
      return Worktrees::Result.new("", 1) if argv.first == "gh"
      return Worktrees::Result.new("p#{pid}\nfcwd\nn/\n", 0) if argv.first == "lsof"

      super
    end
  end

  def git!(dir, *args)
    out, status = Open3.capture2e({ "GIT_TRACE2_EVENT" => "0", "GIT_CONFIG_GLOBAL" => "/dev/null",
                                    "GIT_AUTHOR_NAME" => "t", "GIT_AUTHOR_EMAIL" => "t@t",
                                    "GIT_COMMITTER_NAME" => "t", "GIT_COMMITTER_EMAIL" => "t@t" },
                                  "git", "-C", dir, *args)
    assert status.success?, "git #{args.join(' ')}: #{out}"
    out
  end

  # origin + a clone with a worktree for every branch, as a repository would
  # have after a pull request merged: `how` is :squash, :rebase or nil.
  def merged_repo(dir, how)
    origin = File.join(dir, "origin.git")
    app = File.join(dir, "app")
    git!(dir, "init", "-q", "--bare", "-b", "main", origin)
    git!(dir, "clone", "-q", origin, app)
    git!(app, "checkout", "-q", "-b", "main")
    File.write(File.join(app, "base.txt"), (1..20).map { |i| "line #{i}\n" }.join)
    File.write(File.join(app, ".gitignore"), ".env\nnode_modules/\n")
    git!(app, "add", ".")
    git!(app, "commit", "-q", "-m", "base")
    git!(app, "push", "-q", "-u", "origin", "main")
    wt = File.join(app, ".claude", "worktrees", "feature")
    git!(app, "worktree", "add", "-q", "-b", "feature", wt, "main")
    File.write(File.join(wt, "one.txt"), "one\n")
    git!(wt, "add", ".")
    git!(wt, "commit", "-q", "-m", "one")
    File.write(File.join(wt, "two.txt"), "two\n")
    git!(wt, "add", ".")
    git!(wt, "commit", "-q", "-m", "two")
    if how
      File.write(File.join(app, "other.txt"), "other\n")
      git!(app, "add", ".")
      git!(app, "commit", "-q", "-m", "other")
    end
    case how
    when :squash
      git!(app, "merge", "-q", "--squash", "feature")
      git!(app, "commit", "-q", "-m", "squashed")
    when :rebase
      git!(app, "cherry-pick", "feature~1", "feature")
    end
    File.write(File.join(app, "base.txt"), "changed later\n") if how
    git!(app, "commit", "-q", "-am", "later") if how
    git!(app, "push", "-q", "origin", "main") if how
    git!(app, "fetch", "-q", "origin")
    # not fresh, so only the merge state decides
    old = Time.now - 2 * DAY
    File.utime(old, old, File.join(wt, ".git"))
    [app, wt]
  end

  def real_entry(app)
    result = Worktrees.scan(repo: app, cwd: "/", system: QuietSystem.new)
    result[:repos].first[:worktrees].first
  end

  def test_real_git_squash_merge_is_found_by_patch_id
    Dir.mktmpdir do |dir|
      app, = merged_repo(File.realpath(dir), :squash)
      entry = real_entry(app)

      assert_equal "removable", entry[:verdict], entry[:reason]
      assert_includes entry[:reason], "merged by squash"
      assert_operator entry[:size_kb], :>, 0
    end
  end

  def test_real_git_rebase_merge_is_found_by_cherry
    Dir.mktmpdir do |dir|
      app, = merged_repo(File.realpath(dir), :rebase)
      entry = real_entry(app)

      assert_equal "removable", entry[:verdict], entry[:reason]
      assert_includes entry[:reason], "merged by rebase"
    end
  end

  def test_real_git_unmerged_branch_is_not_removable
    Dir.mktmpdir do |dir|
      app, = merged_repo(File.realpath(dir), nil)

      # gh is unavailable here, so nothing proves it finished
      assert_equal "unknown", real_entry(app)[:verdict]
    end
  end

  def test_real_git_ignored_env_keeps_a_merged_worktree_until_it_matches_the_primary
    Dir.mktmpdir do |dir|
      app, wt = merged_repo(File.realpath(dir), :squash)
      FileUtils.mkdir_p(File.join(wt, "node_modules"))
      File.write(File.join(wt, "node_modules", "x"), "junk")
      File.write(File.join(wt, ".env"), "SECRET=1\n")
      entry = real_entry(app)

      assert_equal "ignored-files", entry[:verdict]
      assert_equal [".env"], entry[:ignored]

      File.write(File.join(app, ".env"), "SECRET=1\n")
      assert_equal "removable", real_entry(app)[:verdict]
      File.write(File.join(app, ".env"), "SECRET=2\n")
      assert_equal "ignored-files", real_entry(app)[:verdict]
    end
  end

  def test_real_activity_reads_an_untracked_file_but_not_an_ignored_tree
    Dir.mktmpdir do |dir|
      app, wt = merged_repo(File.realpath(dir), nil)
      FileUtils.mkdir_p(File.join(wt, "node_modules"))
      File.write(File.join(wt, "node_modules", "x"), "junk")
      File.utime(Time.now, Time.now, File.join(wt, "node_modules", "x"))
      old = Time.now - 10 * DAY
      %w[one.txt two.txt].each { |f| File.utime(old, old, File.join(wt, f)) }
      fresh = real_entry(app)
      assert_operator fresh[:idle_seconds], :<=, 3 * DAY

      File.write(File.join(wt, "scratch.txt"), "x")
      assert_operator real_entry(app)[:idle_seconds], :<, 60
    end
  end

  def test_real_activity_reads_files_in_an_untracked_directory_and_a_non_ascii_name
    Dir.mktmpdir do |dir|
      app, wt = merged_repo(File.realpath(dir), nil)
      old = Time.now - 10 * DAY
      ENV["GIT_COMMITTER_DATE"] = old.iso8601
      git!(wt, "commit", "-q", "--amend", "--no-edit", "--date", old.iso8601)
      ENV.delete("GIT_COMMITTER_DATE")
      FileUtils.mkdir_p(File.join(wt, "newdir"))
      File.write(File.join(wt, "newdir", "a.txt"), "x")
      File.write(File.join(wt, "\u00e4.txt"), "x")
      index = File.join(app, ".git", "worktrees", "feature", "index")
      ([index, File.join(wt, "one.txt"), File.join(wt, "two.txt")] + Dir.glob(File.join(wt, "{newdir/*,newdir,\u00e4.txt}")))
        .each { |f| File.utime(old, old, f) if File.exist?(f) }
      assert_operator real_entry(app)[:idle_seconds], :>, 5 * DAY

      File.utime(Time.now, Time.now, File.join(wt, "newdir", "a.txt"))
      File.utime(old, old, File.join(wt, "newdir"))
      assert_operator real_entry(app)[:idle_seconds], :<, 60

      File.utime(old, old, File.join(wt, "newdir", "a.txt"))
      File.utime(Time.now, Time.now, File.join(wt, "\u00e4.txt"))
      assert_operator real_entry(app)[:idle_seconds], :<, 60
    end
  end

  def test_the_ignored_comparison_skips_reading_files_of_different_sizes
    Dir.mktmpdir do |dir|
      a = File.join(dir, "a")
      b = File.join(dir, "b")
      File.write(a, "short")
      File.write(b, "longer text")
      refute Worktrees::System.new.same_file?(a, b)
      File.write(b, "short")
      assert Worktrees::System.new.same_file?(a, b)
    end
  end

  # --- the command line ---------------------------------------------------------

  def test_human_output_has_the_table_and_the_blocks
    sys = repo([tree("st", "d" * 40, "stale", ancestor: 0), tree("u", "a" * 40, ancestor: 0, status: "?? x\n")])
    out = StringIO.new

    assert_equal 0, Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)
    text = out.string
    %w[Path Branch PR Dirty Age Processes Verdict].each { |col| assert_includes text, col }
    assert_includes text, "Safe to remove (frees 100K):"
    assert_includes text, "git -C #{MAIN} worktree remove #{TREES}/st"
    assert_match(/u .*dirty/, text)
  end

  def test_all_output_names_the_sections
    sys = machine("/code/acme/app" => "git@github.com:acme/app.git", "/code/acme/app-2" => "git@github.com:acme/app.git",
                  "/code/x/app" => "git@github.com:acme/app.git")
    out = StringIO.new

    assert_equal 0, Worktrees::CLI.run(["--all", "--root", ROOT, "--cwd", "/elsewhere"], system: sys, out: out)
    assert_includes out.string, "Duplicate clones:"
    assert_includes out.string, "Parallel clones:"
    assert_includes out.string, "Not at the canonical path:"
  end

  # A path argument that is not UTF-8 is a usage error, never a backtrace.
  def test_a_path_that_is_not_utf8_exits_2
    %w[--root --repo --cwd].each do |flag|
      argv = ["--all", flag, "/tmp/caf\xE9".b].reject { |a| a == "--all" && flag != "--root" }
      err = StringIO.new
      assert_equal 2, Worktrees::CLI.run(argv, system: FakeSystem.new, out: StringIO.new, err: err), flag
      assert_includes err.string, "Usage", flag
    end
  end

  def test_a_usage_error_exits_2
    out = StringIO.new
    err = StringIO.new

    [["--bogus"], ["--root", "/x"], ["stray"], ["--repo", MAIN, "--all"]].each do |argv|
      assert_equal 2, Worktrees::CLI.run(argv, system: FakeSystem.new, out: out, err: err), argv.join(" ")
    end
    assert_match(/unexpected argument: stray/, err.string)
    assert_match(/--repo and --all exclude each other/, err.string)
    assert_empty out.string
  end

  def test_human_output_lists_manual_entries
    sys = repo([])
    sys.glob_result("#{TREES}/*", ["#{TREES}/copy"])
    sys.dir("#{TREES}/copy", "#{TREES}/copy/.git")
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)

    assert_includes out.string, "Manual:\n  #{TREES}/copy: a separate clone inside .claude/worktrees"
  end

  # A newline in a path, lock reason or Manual name never breaks a row: the
  # table and Manual show it escaped; the command keeps it, quoted.
  def test_human_output_escapes_control_characters_in_rows
    sys = repo([tree("new\nline", "a" * 40, nil, ancestor: 0), tree("held", "b" * 40, nil, ancestor: 0)])
    sys.on("git", "-C", MAIN, "worktree", "list", "--porcelain", "-z",
           out: "worktree #{MAIN}\0HEAD #{'0' * 40}\0branch refs/heads/main\0\0" \
                "worktree #{TREES}/new\nline\0HEAD #{'a' * 40}\0detached\0\0" \
                "worktree #{TREES}/held\0HEAD #{'b' * 40}\0detached\0locked two\nlines\0")
    sys.glob_result("#{TREES}/*", ["#{TREES}/held", "#{TREES}/new\nline", "#{TREES}/odd\tdir"])
    sys.dir("#{TREES}/odd\tdir")
    out = StringIO.new
    Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"], system: sys, out: out)

    table, safe, manual = out.string.split("\n\n").first.split(/^(?=Safe to remove|Manual:)/)
    assert_equal 3, table.lines.size - 1, table
    assert_includes table, ".claude/worktrees/new\\nline"
    assert_includes table, "two\\nlines"
    assert_includes safe, "new'\n'line"
    assert_includes manual, "#{TREES}/odd\\tdir: "
  end

  # Linux allows a name that is not UTF-8: both reports still print it,
  # scrubbed, while the scan keeps its bytes.
  def test_a_name_that_is_not_utf8_still_prints_in_text_and_json
    bad = "#{TREES}/caf\xE9".dup.force_encoding(Encoding::UTF_8)
    sys = repo([])
    sys.glob_result("#{TREES}/*", [bad, "#{TREES}/caf\u00e9"])
    sys.dir(bad, "#{TREES}/caf\u00e9")
    [[], ["--json"]].each do |flags|
      out = StringIO.new
      assert_equal 0, Worktrees::CLI.run(["--repo", MAIN, "--cwd", "/elsewhere"] + flags, system: sys, out: out)
      assert_includes out.string, "caf\uFFFD"
      assert_includes out.string, "caf\u00e9"
    end
  end

  # Under a C locale Linux tags names US-ASCII; the system re-tags them UTF-8,
  # keeping the bytes, as it does command output.
  def test_the_system_tags_filesystem_names_utf8
    Dir.mktmpdir do |dir|
      Dir.mkdir(File.join(dir, "caf\u00e9"))
      found = Worktrees::System.new.glob(File.join(dir, "*").b)
      assert_equal [Encoding::UTF_8], found.map(&:encoding)
      assert_equal [Encoding::UTF_8], [Worktrees::System.new.realpath(found.first.b).encoding]
    end
    ascii = "caf\u00e9".b.force_encoding(Encoding::US_ASCII)
    assert_equal "caf\u00e9", Worktrees.utf8(ascii)
  end

  def test_not_a_repository_is_a_usage_error
    sys = FakeSystem.new
    @systems << sys
    err = StringIO.new

    assert_equal 2, Worktrees::CLI.run(["--repo", "/nowhere"], system: sys, out: StringIO.new, err: err)
    assert_match(/not a git repository/, err.string)
  end

  def test_normalising_origins
    %w[https://github.com/Acme/App.git git@github.com:acme/app ssh://git@github.com/acme/app.git
       https://github.com/acme/app/].each do |url|
      assert_equal "acme/app", Worktrees.normalize_origin(url), url
    end
  end
end
