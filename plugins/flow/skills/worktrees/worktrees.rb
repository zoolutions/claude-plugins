#!/usr/bin/env ruby
# frozen_string_literal: true

# Every worktree of a repository, and with --all every clone under a root,
# classified by state: what is safe to remove, and why the rest is kept. The
# rule is ../../CHECKOUTS.md → Worktree lifecycle; this is its one
# implementation. /flow:worktrees prints the report, and the flow skills'
# sweeps read --json and run only the commands of `removable` entries.
#
#   worktrees.rb [--repo <path>] [--cwd <dir>] [--json] [--no-size]
#   worktrees.rb --all [--root <dir>] [--cwd <dir>] [--json] [--no-size]
#
# Verdicts, first match wins: current (holds --cwd), in-use (a process works
# in it), prunable (registered, directory gone), locked, fresh (made under an
# hour ago: an agent may be starting in it), dirty (untracked files count, and
# so does a rebase, merge, cherry-pick, revert or bisect stopped in it),
# open-pr, unpushed (HEAD not on origin/<default>, and no merged or closed
# PR whose head is or holds HEAD, and its changes are not on origin/<default>
# under other hashes), ignored-files (a removable worktree holds a gitignored
# file that is not regenerable and differs from the primary checkout's copy),
# unknown (gh failed or git could not compare, and nothing proves it
# finished), removable (a merged or closed PR's head is HEAD or holds it, or
# HEAD is already on origin/<default>, or its changes are: a squash or rebase
# merge, found by patch-id without gh). A detached worktree is matched to its
# PR by head, a branch by name.
#
# The table also gives each worktree's size (du -sk, a few at a time, each
# under a time limit; "?" when it fails or times out; --no-size skips it, and
# the total that Safe to remove frees) and its last activity: the newest of
# its last commit, its index and its uncommitted or untracked files, never
# walking an ignored tree. A removable worktree turns unknown when the process list
# cannot be read. Only a worktree under
# <main>/.claude/worktrees gets removal commands; one elsewhere is reported.
#
# Read-only. It runs git worktree list, status, log, merge-base, cherry, diff,
# patch-id, ls-files, rev-parse, remote get-url and symbolic-ref (status with
# --no-optional-locks, so it never takes the index lock), du, gh pr list, and
# lsof (macOS) or /proc (Linux), and prints the removal commands without
# running one.
# --all finds clones at <root>/*/.git and <root>/*/*/.git only, never inside
# a checkout, and works through the clones on a few threads. Exit 0, or 2
# for a usage error. Stdlib only, Ruby >= 2.6.

require "json"
require "open3"
require "find"
require "fileutils"
require "optparse"
require "time"
require "shellwords"

module Worktrees
  DAY = 86_400
  FRESH = 3600
  PR_LIMIT = 1000
  WORKERS = 8
  SIZE_WORKERS = 4
  SIZE_TIMEOUT = 30
  # Uncommitted files whose mtime is read, and files compared with the
  # primary checkout's copy, per worktree: a bound, not a count.
  STAT_LIMIT = 200
  PATCH_COMMITS = 300
  PATCH_BYTES = 8 * 1024 * 1024
  # Ignored paths a build or a install makes again; anything else ignored may
  # be a local .env or a credentials file.
  REGENERABLE = %w[node_modules tmp log logs coverage build DerivedData .bundle .gradle Pods dist .next .cache
                   .terraform examples.txt .DS_Store].freeze
  # The plugin's launcher, for a prune line a person pastes into a terminal
  # where bin/ is not on PATH. The launcher exports its own path, so a binary
  # run from the cache prints the same line.
  LAUNCHER = File.expand_path("../../bin/flow-tools", __dir__)
  LSOF = %w[lsof -n -P -w -b -O -d cwd -Fpn].freeze
  # Under a C locale lsof prints every non-ASCII byte as \xNN.
  UTF8 = { "LC_ALL" => "en_US.UTF-8" }.freeze
  GITHUB = %r{\A(?:https?://(?:[^@/]+@)?github\.com/|git@github\.com:|ssh://git@github\.com/)}.freeze
  SETUP = /^\s*(?:[-*]\s+)?\*\*Worktree setup:\*\*\s*(.+?)\s*$/.freeze
  NUMBERED = /\A(.+)-(\d+)\z/.freeze
  OPERATIONS = { "rebase-merge" => "a rebase", "rebase-apply" => "a rebase", "MERGE_HEAD" => "a merge",
                 "CHERRY_PICK_HEAD" => "a cherry-pick", "REVERT_HEAD" => "a revert",
                 "BISECT_LOG" => "a bisect" }.freeze

  class NotARepository < StandardError; end

  Result = Struct.new(:out, :status) do
    def ok?
      status.zero?
    end
  end

  # The machine: commands, files and the clock. Tests pass a fake.
  class System
    def run(argv, chdir: nil, env: nil, stdin: nil, timeout: nil)
      opts = { err: File::NULL }
      opts[:chdir] = chdir if chdir
      return run_timed(argv, opts, env, timeout) if timeout

      opts[:stdin_data] = stdin.to_s
      out, status = Open3.capture2(*[env].compact, *argv, opts)
      Result.new(out.dup.force_encoding(Encoding::UTF_8).scrub, status.exitstatus || 1)
    rescue SystemCallError
      Result.new("", 127)
    end

    # Killed after `timeout` seconds: status 124, what it printed dropped.
    def run_timed(argv, opts, env, timeout)
      Open3.popen2(*[env].compact, *argv, opts) do |input, out, wait|
        input.close
        reader = Thread.new do
          out.read
        rescue IOError
          ""
        end
        reader.report_on_exception = false
        if reader.join(timeout)
          Result.new(reader.value.to_s.dup.force_encoding(Encoding::UTF_8).scrub, wait.value.exitstatus || 1)
        else
          begin
            Process.kill("KILL", wait.pid)
          rescue SystemCallError
            nil
          end
          Result.new("", 124)
        end
      end
    rescue SystemCallError
      Result.new("", 127)
    end

    # The files below `dir` (links and folders left out), at most limit + 1 of
    # them: the caller only needs to know there are more.
    def files_under(dir, limit)
      found = []
      Find.find(dir) do |path|
        next unless File.file?(path) && !File.symlink?(path)

        found << Worktrees.utf8(path)
        break if found.size > limit
      end
      found
    rescue SystemCallError
      found || []
    end

    def same_file?(left, right)
      File.file?(left) && File.file?(right) && File.size(left) == File.size(right) && FileUtils.compare_file(left, right)
    rescue SystemCallError
      false
    end

    def directory?(path)
      File.directory?(path)
    end

    def file?(path)
      File.file?(path)
    end

    def read(path)
      File.read(path, encoding: "UTF-8").scrub
    rescue SystemCallError
      nil
    end

    def mtime(path)
      File.mtime(path)
    rescue SystemCallError
      nil
    end

    # Names keep their bytes, tagged UTF-8 (a C locale tags them US-ASCII);
    # only the report scrubs them.
    def realpath(path)
      Worktrees.utf8(File.realpath(path))
    rescue SystemCallError, ArgumentError
      path
    end

    def readlink(path)
      Worktrees.utf8(File.readlink(path))
    rescue SystemCallError
      nil
    end

    def symlink?(path)
      File.symlink?(path)
    end

    def glob(pattern)
      Dir.glob(pattern).map { |name| Worktrees.utf8(name) }.sort
    end

    def now
      Time.now
    end

    def pid
      Process.pid
    end

    def platform
      RUBY_PLATFORM.include?("darwin") ? :macos : :linux
    end
  end

  module_function

  # A path as a glob pattern that matches only itself.
  def glob_escape(path)
    utf8(path.b.gsub(/[\\\[\]{}*?]/n) { |char| "\\#{char}" })
  end

  def utf8(text)
    text.dup.force_encoding(Encoding::UTF_8)
  end

  # Every string valid UTF-8, for JSON and the text report: a name Linux
  # allows may not be.
  def printable(value)
    case value
    when String then utf8(value).scrub
    when Array then value.map { |item| printable(item) }
    when Hash then value.map { |key, item| [key, printable(item)] }.to_h
    else value
    end
  end

  def inside?(path, dir)
    return false unless path && dir

    path == dir || path.start_with?(dir.end_with?("/") ? dir : "#{dir}/")
  end

  def launcher
    ENV.fetch("FLOW_TOOLS_LAUNCHER", "").empty? ? LAUNCHER : ENV.fetch("FLOW_TOOLS_LAUNCHER")
  end

  def quote(text)
    Shellwords.escape(text.to_s)
  end

  # owner/repo for a GitHub remote in any of its forms; another host's URL,
  # lowercased and without `.git`, so duplicates there still group.
  def normalize_origin(url)
    text = url.to_s.strip.downcase
    return nil if text.empty?

    text.sub(GITHUB, "").sub(%r{/+\z}, "").sub(/\.git\z/, "")
  end

  # Records end in a blank line; with -z every line ends in NUL instead.
  def parse_porcelain(text)
    text = text.to_s
    sep = text.include?("\0") ? "\0" : "\n"
    text.split("#{sep}#{sep}").map do |block|
      tree = {}
      block.split(sep).each do |line|
        key, separator, value = line.partition(" ")
        value = nil if separator.empty?
        case key
        when "worktree" then tree[:path] = value
        when "HEAD" then tree[:head] = value
        when "branch" then tree[:branch] = value.to_s.sub(%r{\Arefs/heads/}, "")
        when "bare" then tree[:bare] = true
        when "locked" then tree[:locked] = value || true
        when "prunable" then tree[:prunable] = value || true
        end
      end
      tree
    end.select { |tree| tree[:path] }
  end

  # Every process's working directory, read once per run.
  class Processes
    def self.load(system)
      map = system.platform == :macos ? lsof(system) : proc_fs(system)
      new(map, system.pid)
    end

    # A non-ASCII cwd as a realpath, the form worktree paths are compared in
    # (macOS composes a name lsof prints as stored). An ASCII one is taken as
    # printed: resolving every cwd would stat a dead network mount, which -b
    # is there to avoid.
    def self.lsof(system)
      pid = nil
      listing = system.run(LSOF, env: UTF8)
      # A nonzero exit means a partial list: unreadable, never "no process".
      return {} unless listing.ok?

      listing.out.each_line.with_object({}) do |line, map|
        case line[0]
        when "p" then pid = line[1..-1].to_i
        when "n"
          next unless pid

          cwd = unescape(line[1..-1].chomp)
          map[pid] = cwd.ascii_only? ? cwd : system.realpath(cwd)
        end
      end
    end

    ESCAPES = { "\\" => "\\", "b" => "\b", "f" => "\f", "n" => "\n", "r" => "\r", "t" => "\t" }.freeze

    # lsof escapes a backslash, \b \f \n \r \t and any other byte as \xNN;
    # one pass, so an escaped backslash before "x41" stays literal.
    def self.unescape(text)
      text.b.gsub(/\\(?:x(\h\h)|([\\bfnrt]))/n) do
        Regexp.last_match(1) ? [Regexp.last_match(1).hex].pack("C") : ESCAPES[Regexp.last_match(2)].b
      end.force_encoding(Encoding::UTF_8).scrub
    end

    # The kernel's link is canonical already; it marks a removed cwd
    # " (deleted)", which a live directory may also be named.
    def self.proc_fs(system)
      system.glob("/proc/[0-9]*").each_with_object({}) do |dir, map|
        link = system.readlink("#{dir}/cwd")
        next unless link

        cwd = link.dup.force_encoding(Encoding::UTF_8).scrub
        # Only a marked cwd is checked on disk: a stat on a hung network mount
        # would block the sweep, which lsof's -b avoids on macOS.
        cwd = cwd.sub(/ \(deleted\)\z/, "") if cwd.end_with?(" (deleted)") && !system.directory?(cwd)
        map[File.basename(dir).to_i] = cwd
      end
    end

    # The script's own process is always there: without it the read failed,
    # and "no process inside" cannot be told from "could not look".
    def initialize(map, self_pid)
      @readable = map.key?(self_pid)
      @cwds = map.reject { |pid, _| pid == self_pid }
    end

    def readable?
      @readable
    end

    def inside(dir)
      @cwds.select { |_, cwd| Worktrees.inside?(cwd, dir) }.keys.sort
    end
  end

  # One clone: its worktrees classified, the dangling directories, the
  # commands that remove what is finished.
  class Repository
    def initialize(path, system:, cwd:, processes:, size: true)
      @path = path
      @size = size
      @patched = {}
      @system = system
      @cwd = system.realpath(cwd)
      @processes = processes
      @ancestry = {}
    end

    def report
      # -z keeps a path with a newline whole; git before 2.36 lacks it.
      listing = git(@path, "worktree", "list", "--porcelain", "-z")
      listing = git(@path, "worktree", "list", "--porcelain") unless listing.ok?
      raise NotARepository, @path unless listing.ok?

      trees = Worktrees.parse_porcelain(listing.out)
      @main = trees.shift&.fetch(:path) || @path
      @default = trees.empty? ? nil : default_branch
      @prs = trees.empty? ? [] : pull_requests
      @setup = worktree_setup
      worktrees = trees.map { |tree| classify(tree) }
      measure(worktrees) if @size
      { repo: @main, default_branch: @default, worktrees: worktrees, manual: dangling(trees),
        commands: worktrees.any? { |e| e[:commands].any? || e[:verdict] == "prunable" } ? repository_commands : [],
        freed_kb: @size ? freed(worktrees) : nil }
    end

    private

    def git(dir, *args)
      @system.run(["git", "-C", dir, *args])
    end

    # Untracked files count whatever status.showUntrackedFiles says (git
    # worktree remove obeys it too), and the scan never takes index.lock in a
    # worktree another session is committing in.
    def git_status(path)
      @system.run(["git", "--no-optional-locks", "-C", path, "status", "--porcelain", "--untracked-files=normal"])
    end

    # A rebase, merge, cherry-pick, revert or bisect stopped in the worktree:
    # its state lives in the worktree's git dir, not in the tree.
    def operation(path)
      dir = git(path, "rev-parse", "--absolute-git-dir")
      return "git could not find its git dir" unless dir.ok?

      found = OPERATIONS.find do |name, _|
        target = File.join(dir.out.strip, name)
        @system.directory?(target) || @system.file?(target)
      end
      found && "#{found.last} in progress"
    end

    def default_branch
      ref = git(@main, "symbolic-ref", "refs/remotes/origin/HEAD")
      ref.ok? && ref.out.strip =~ %r{\Arefs/remotes/origin/(.+)\z} ? Regexp.last_match(1) : "main"
    end

    # One call for the repository: every PR, any state. nil when gh failed.
    def pull_requests
      result = @system.run(["gh", "pr", "list", "--state", "all", "--limit", PR_LIMIT.to_s,
                            "--json", "number,state,headRefName,headRefOid"], chdir: @main)
      return nil unless result.ok?

      list = JSON.parse(result.out)
      list.is_a?(Array) ? list : nil
    rescue JSON::ParserError
      nil
    end

    def worktree_setup
      line = @system.read(File.join(@main, "AGENTS.md")).to_s[SETUP, 1]
      line unless line.nil? || line.delete("`").strip.match?(/\Anone\b/i)
    end

    # du per existing worktree, a few at a time; nil is "?".
    def measure(worktrees)
      present = worktrees.select { |entry| @system.directory?(entry[:path]) }
      sizes = Worktrees.in_parallel(present, workers: SIZE_WORKERS) { |entry| size_kb(entry[:path]) }
      present.zip(sizes).each { |entry, kb| entry[:size_kb] = kb }
    end

    def size_kb(path)
      result = @system.run(["du", "-sk", path], timeout: SIZE_TIMEOUT)
      return nil if result.status == 124 || result.status == 127

      result.out[/\A(\d+)/, 1]&.to_i
    end

    # What Safe to remove frees: the sum, and how many removals it could not
    # measure.
    def freed(worktrees)
      removed = worktrees.select { |entry| entry[:commands].any? }
      { total: removed.sum { |entry| entry[:size_kb].to_i }, unknown: removed.count { |entry| entry[:size_kb].nil? } }
    end

    def classify(tree)
      path = tree[:path]
      exists = @system.directory?(path)
      status = exists ? git_status(path) : nil
      committed = exists ? commit_time(path) : nil
      active = exists ? last_activity(path, status, committed) : nil
      entry = { path: path, repo: @main, branch: tree[:branch], pr: nil,
                dirty: status&.ok? ? !status.out.strip.empty? : nil, age_days: days_since(committed),
                last_activity: active&.utc&.iso8601, idle_seconds: active ? [(@system.now - active).to_i, 0].max : nil,
                size_kb: nil, ignored: [],
                pids: @processes.inside(@system.realpath(path)), verdict: nil, reason: nil, commands: [] }
      entry[:verdict], entry[:reason] = verdict(tree, entry, exists, status)
      if entry[:verdict] == "removable"
        if Worktrees.inside?(@system.realpath(path), @system.realpath(File.join(@main, ".claude", "worktrees")))
          entry[:commands] = removal(tree)
        else
          entry[:reason] += "; outside .claude/worktrees, so no sweep removes it: a person decides"
        end
      end
      entry
    end

    def verdict(tree, entry, exists, status)
      kept = kept(tree, entry, exists, status)
      return kept if kept

      decided = by_pull_request(tree, entry) || by_ancestry(tree)
      return decided unless decided.first == "removable"

      decided = holds_ignored_work(tree, entry) || decided
      return decided unless decided.first == "removable" && !@processes.readable?

      ["unknown", "the process list could not be read"]
    end

    def kept(tree, entry, exists, status)
      return ["current", "the directory this runs from"] if Worktrees.inside?(@cwd, @system.realpath(tree[:path]))
      return ["in-use", "process #{entry[:pids].join(', ')} works in it"] if entry[:pids].any?
      return ["prunable", "its directory is gone; `git worktree prune` drops the record"] if tree[:prunable] || !exists
      return ["locked", tree[:locked].is_a?(String) ? "locked: #{tree[:locked]}" : "locked"] if tree[:locked]

      made = @system.mtime(File.join(tree[:path], ".git"))
      if made && @system.now - made < FRESH
        return ["fresh", "made #{((@system.now - made) / 60).floor} min ago; an agent may be starting in it"]
      end
      return ["dirty", "git status failed"] unless status.ok?

      changed = status.out.lines.count { |line| !line.strip.empty? }
      return ["dirty", "#{changed} uncommitted or untracked #{changed == 1 ? 'file' : 'files'}"] if changed.positive?

      stopped = operation(tree[:path])
      ["dirty", stopped] if stopped
    end

    # A branch's PRs by name; a detached worktree's (pr-<N>, review-<N>) by head.
    def by_pull_request(tree, entry)
      return nil unless @prs

      key, value = tree[:branch] ? ["headRefName", tree[:branch]] : ["headRefOid", tree[:head]]
      mine = @prs.select { |pr| pr[key] == value }
      open = mine.find { |pr| pr["state"] == "OPEN" }
      return record(entry, open, ["open-pr", "PR ##{open['number']} is open"]) if open

      done = mine.select { |pr| %w[MERGED CLOSED].include?(pr["state"]) }
      match = done.sort_by { |pr| [pr["state"] == "MERGED" ? 0 : 1, -pr["number"].to_i] }
                  .find { |pr| pr["headRefOid"] == tree[:head] }
      if match
        return record(entry, match, ["removable", "PR ##{match['number']} #{match['state'].downcase}; HEAD is its head"])
      end

      behind = done.find { |pr| contains?(pr["headRefOid"], tree[:head]) }
      if behind
        return record(entry, behind, ["removable", "PR ##{behind['number']} #{behind['state'].downcase}; " \
                                                   "HEAD is behind PR ##{behind['number']}'s head"])
      end

      latest = done.max_by { |pr| pr["number"].to_i }
      return nil unless latest

      if ancestor?(tree[:head]) == true
        return record(entry, latest, ["removable", "PR ##{latest['number']} #{latest['state'].downcase}; " \
                                                   "nothing ahead of origin/#{@default}"])
      end

      merged = squashed(tree)
      return record(entry, latest, ["removable", "PR ##{latest['number']} #{latest['state'].downcase}; #{merged}"]) if merged

      record(entry, latest, ["unpushed", "PR ##{latest['number']} #{latest['state'].downcase} at " \
                                         "#{latest['headRefOid'].to_s[0, 7]}, but HEAD is #{tree[:head].to_s[0, 7]}"])
    end

    def record(entry, pr, decision)
      entry[:pr] = { number: pr["number"], state: pr["state"] }
      decision
    end

    def by_ancestry(tree)
      on = "origin/#{@default}"
      case ancestor?(tree[:head])
      when true
        ["removable", tree[:branch] ? "no PR; nothing ahead of #{on}" : "detached at a commit already on #{on}"]
      when false
        merged = squashed(tree)
        return ["removable", "#{tree[:branch] ? 'no PR; ' : ''}#{merged}"] if merged
        return ["unknown", "gh pr list failed and HEAD is not on #{on}"] if @prs.nil?

        ["unpushed", "#{tree[:branch] ? 'no PR, and ' : ''}HEAD is not on #{on}"]
      else
        ["unknown", "git could not compare HEAD with #{on}"]
      end
    end

    def ancestor?(head)
      return nil unless head

      @ancestry.fetch(head) do
        status = git(@main, "merge-base", "--is-ancestor", head, "origin/#{@default}").status
        @ancestry[head] = { 0 => true, 1 => false }[status]
      end
    end

    # Whether commit `ancestor` is in `target`'s history; false when git
    # cannot tell (a head never fetched here).
    def contains?(target, ancestor)
      return false unless target && ancestor

      git(@main, "merge-base", "--is-ancestor", ancestor, target).status.zero?
    end

    def commit_time(path)
      stamp = git(path, "log", "-1", "--format=%ct")
      stamp.ok? && stamp.out.strip =~ /\A\d+\z/ ? Time.at(stamp.out.to_i) : nil
    end

    def days_since(time)
      time && ((@system.now - time) / DAY).floor
    end

    # The newest of the last commit, the index and the files git status lists
    # (a bounded few: an ignored tree is never walked).
    def last_activity(path, status, committed)
      dot_git = @system.read(File.join(path, ".git")).to_s[/\Agitdir:\s*(.+)$/, 1]
      index = dot_git && @system.mtime(File.join(File.expand_path(dot_git.strip, path), "index"))
      names = status&.ok? ? status.out.lines.first(STAT_LIMIT).map { |line| changed_path(line) } : []
      ([committed, index] + names.flat_map { |name| mtimes_of(path, name) }).compact.max
    end

    # The path in a porcelain line (the new name of a rename), with git's
    # quoting of unusual names undone.
    def changed_path(line)
      name = line.chomp[3..-1].to_s.split(" -> ").last.to_s
      name.start_with?('"') && name.end_with?('"') ? unquote(name[1..-2]) : name
    end

    ESCAPES = { "n" => "\n", "t" => "\t", "\"" => "\"", "\\" => "\\" }.freeze

    def unquote(name)
      bytes = name.gsub(/\\(?:([0-7]{3})|(.))/) { $1 ? $1.to_i(8).chr : ESCAPES.fetch($2, $2) }
      Worktrees.utf8(bytes.b)
    end

    # git lists a new directory as one entry, and editing a file in it does
    # not change the directory's own time, so its files are read too.
    def mtimes_of(path, name)
      here = File.join(path, name)
      return [@system.mtime(here)] unless name.end_with?("/")

      [@system.mtime(here.chomp("/"))] + @system.files_under(here.chomp("/"), STAT_LIMIT).first(STAT_LIMIT).map { |file| @system.mtime(file) }
    end

    # "merged by squash" or "merged by rebase" when HEAD's changes are on
    # origin/<default> under other hashes, found without gh.
    def squashed(tree)
      return nil unless tree[:head]

      @patched.fetch(tree[:head]) do
        how = merged_by_patch(tree[:head])
        @patched[tree[:head]] = how && "merged by #{how}: its changes are on origin/#{@default}"
      end
    end

    def merged_by_patch(head)
      on = "origin/#{@default}"
      base = git(@main, "merge-base", on, head)
      return nil unless base.ok? && !base.out.strip.empty?

      cherry = git(@main, "cherry", on, head)
      marks = cherry.ok? ? cherry.out.lines.map { |line| line[0] } : []
      return "rebase" if marks.any? && marks.all? { |mark| mark == "-" }

      mine = patch_ids(git(@main, "diff", "--no-ext-diff", base.out.strip, head))
      return nil if mine.empty?

      theirs = patch_ids(git(@main, "log", "-p", "--no-ext-diff", "--no-merges", "-n", PATCH_COMMITS.to_s,
                             "#{base.out.strip}..#{on}"))
      (mine & theirs).any? ? "squash" : nil
    end

    def patch_ids(diff)
      return [] unless diff.ok? && !diff.out.empty? && diff.out.bytesize <= PATCH_BYTES

      ids = @system.run(["git", "-C", @main, "patch-id", "--stable"], stdin: diff.out)
      ids.ok? ? ids.out.lines.map { |line| line.split.first }.compact : []
    end

    # Ignored files outside the regenerable folders that differ from the
    # primary checkout's copy: a copy made by worktree setup is not work, a
    # local .env or credentials file is.
    def holds_ignored_work(tree, entry)
      listing = git(tree[:path], "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
      return ["unknown", "git could not list the ignored files"] unless listing.ok?

      work = listing.out.split("\0").map { |name| Worktrees.utf8(name) }.reject { |name| regenerable?(name) }
                    .select { |name| differs_from_primary?(tree[:path], name) }
      return nil if work.empty?

      entry[:ignored] = work
      shown = work.first(3).join(", ")
      more = work.size > 3 ? " and #{work.size - 3} more" : ""
      ["ignored-files", "holds ignored files the primary checkout lacks or has different: #{shown}#{more}"]
    end

    def regenerable?(name)
      parts = name.split("/")
      parts.any? { |part| REGENERABLE.include?(part) } || name.start_with?("vendor/bundle") || name.end_with?(".log")
    end

    def differs_from_primary?(path, name)
      here = File.join(path, name)
      return !@system.same_file?(here, File.join(@main, name)) unless name.end_with?("/")

      files = @system.files_under(here.chomp("/"), STAT_LIMIT)
      files.size > STAT_LIMIT || files.any? do |file|
        !@system.same_file?(file, File.join(@main, file[(path.size + 1)..-1]))
      end
    end

    # One line, so a refused removal never deletes the branch.
    def removal(tree)
      lines = []
      lines << "# undo first (Workflow → Worktree setup): #{@setup}" if @setup
      remove = "git -C #{Worktrees.quote(@main)} worktree remove #{Worktrees.quote(tree[:path])}"
      if tree[:branch] && tree[:branch] != @default
        remove += " && git -C #{Worktrees.quote(@main)} branch -D #{Worktrees.quote(tree[:branch])}"
      end
      lines << remove
    end

    def repository_commands
      ["#{Worktrees.quote(Worktrees.launcher)} snapshot prune --root #{Worktrees.quote(@main)}",
       "git -C #{Worktrees.quote(@main)} worktree prune"]
    end

    # Directories under .claude/worktrees that git does not know.
    def dangling(trees)
      known = ([@main] + trees.map { |tree| tree[:path] }).map { |path| @system.realpath(path) }
      root = File.join(@main, ".claude", "worktrees")
      unknown_below(root, known)
    end

    # A folder that only groups worktrees is looked into; a link is never
    # followed, only reported (by lstat: on macOS a realpath may spell a
    # plain folder's name differently).
    def unknown_below(parent, known)
      @system.glob(File.join(Worktrees.glob_escape(parent), "*")).sort.flat_map do |dir|
        link = @system.symlink?(dir)
        next [] unless link || @system.directory?(dir)

        real = @system.realpath(dir)
        next [{ path: dir, reason: link_reason(dir, real) }] if link
        next [] if known.include?(real)
        next unknown_below(dir, known) if known.any? { |path| Worktrees.inside?(path, real) }

        [{ path: dir, reason: dangling_reason(dir) }]
      end
    end

    # realpath gives back the link itself when its target is gone.
    def link_reason(dir, real)
      real == dir ? "a broken link to #{@system.readlink(dir)}" : "a link to #{real}"
    end

    def dangling_reason(dir)
      dot_git = File.join(dir, ".git")
      return "a separate clone inside .claude/worktrees" if @system.directory?(dot_git)

      gitdir = @system.read(dot_git).to_s[/\Agitdir:\s*(.+)$/, 1]
      return "no .git file; not registered in git worktree list" unless gitdir

      gitdir = File.expand_path(gitdir.strip, dir)
      return "its .git points at #{gitdir}, which is gone" unless @system.directory?(gitdir)

      "not registered in git worktree list"
    end
  end

  def scan(cwd:, system:, repo: nil, size: true)
    path = repo || toplevel(cwd, system)
    processes = Processes.load(system)
    { repos: [Repository.new(path, system: system, cwd: cwd, processes: processes, size: size).report] }
  end

  def toplevel(cwd, system)
    top = system.run(["git", "-C", cwd, "rev-parse", "--show-toplevel"])
    raise NotARepository, cwd unless top.ok?

    top.out.chomp
  end

  def scan_all(root:, cwd:, system:, size: true)
    processes = Processes.load(system)
    pattern = glob_escape(root)
    clones = (system.glob(File.join(pattern, "*", ".git")) + system.glob(File.join(pattern, "*", "*", ".git")))
             .select { |dot_git| system.directory?(dot_git) }.map { |dot_git| File.dirname(dot_git) }.uniq.sort
    origins = clones.zip(in_parallel(clones) { |clone| origin(clone, system) }).to_h
    repos = in_parallel(clones) do |clone|
      Repository.new(clone, system: system, cwd: cwd, processes: processes, size: size).report
    rescue NotARepository
      nil
    end
    parallel = parallel_clones(origins)
    { root: root, clones: clones.size, repos: repos.compact.select { |r| r[:worktrees].any? || r[:manual].any? },
      duplicates: duplicates(origins, parallel), parallel: parallel,
      not_canonical: not_canonical(root, origins, parallel) }
  end

  # The work is waiting on git and gh, so a few threads overlap it; results
  # keep the input's order.
  def in_parallel(items, workers: WORKERS)
    queue = Queue.new
    items.each_with_index { |item, i| queue << [item, i] }
    results = Array.new(items.size)
    Array.new([workers, items.size].min) do
      Thread.new do
        loop do
          item, i = begin
            queue.pop(true)
          rescue ThreadError
            break
          end
          results[i] = yield(item)
        end
      end
    end.each(&:join)
    results
  end

  def origin(clone, system)
    url = system.run(["git", "-C", clone, "remote", "get-url", "origin"])
    url.ok? ? normalize_origin(url.out) : nil
  end

  def by_origin(origins)
    origins.reject { |_, origin| origin.nil? }.group_by { |_, origin| origin }
           .map { |origin, pairs| [origin, pairs.map(&:first).sort] }.sort
  end

  # <repo>-<n> beside its primary <repo>, the same origin: one slot per
  # concurrent session, kept on purpose.
  def parallel_clones(origins)
    by_origin(origins).flat_map do |_, paths|
      paths.map do |path|
        match = File.basename(path).b.match(NUMBERED)
        primary = match && File.join(File.dirname(path), Worktrees.utf8(match[1]))
        [primary, path] if primary && paths.include?(primary)
      end.compact.group_by(&:first).map { |primary, pairs| { primary: primary, clones: pairs.map(&:last).sort } }
    end
  end

  def duplicates(origins, parallel)
    slots = parallel.flat_map { |p| p[:clones] }
    by_origin(origins).map do |origin, paths|
      rest = paths - slots
      { origin: origin, clones: rest } if rest.size > 1
    end.compact
  end

  # Not <root>/<owner>/<repo>, nor <repo> in an alias folder: one named for
  # none of its owners, where most of the repositories have that owner (a
  # fork beside them does not undo it; numbered slots count once).
  def not_canonical(root, origins, parallel)
    slots = parallel.flat_map { |p| p[:clones] }
    repos = Hash.new { |hash, folder| hash[folder] = [] }
    origins.each { |path, origin| repos[File.dirname(path)] |= [origin] if github?(origin) }
    owners = repos.map { |folder, list| [folder, list.map { |origin| origin.split("/").first }] }.to_h
    origins.sort.map do |path, origin|
      next if slots.include?(path) || !github?(origin)

      owner, name = origin.split("/")
      folder = File.dirname(path)
      next if canonical?(path, name, folder, root, owner, owners[folder])

      { path: path, origin: origin, expected: File.join(root, owner, name) }
    end.compact
  end

  def canonical?(path, name, folder, root, owner, folder_owners)
    return false if folder == root || !File.basename(path).casecmp(name).zero?

    named = File.basename(folder)
    return true if named.casecmp(owner).zero?
    return false if folder_owners.any? { |other| named.casecmp(other).zero? }

    folder_owners.count(owner) * 2 > folder_owners.size
  end

  def github?(origin)
    !origin.nil? && origin.match?(%r{\A[^/:@\s]+/[^/:@\s]+\z})
  end

  # --- output ------------------------------------------------------------------

  COLUMNS = %w[Path Branch PR Dirty Age Active Size Processes Verdict].freeze

  def format(result)
    sections = result[:repos].map { |repo| format_repo(repo) }
    if result.key?(:duplicates)
      sections.unshift("#{result[:clones]} clones under #{result[:root]}.")
      sections << block("Duplicate clones:", result[:duplicates].map { |d| "#{d[:origin]}: #{d[:clones].join(', ')}" })
      sections << block("Parallel clones:", result[:parallel].map { |p| "#{p[:primary]}: #{p[:clones].join(', ')}" })
      sections << block("Not at the canonical path:",
                        result[:not_canonical].map { |n| "#{n[:path]} (#{n[:origin]}): expected #{n[:expected]}" })
    end
    "#{sections.join("\n\n")}\n"
  end

  def format_repo(repo)
    head = "#{repo[:repo]}#{repo[:default_branch] ? " (default branch: #{repo[:default_branch]})" : ''}"
    return "#{head}\nNo worktrees besides the main checkout." if repo[:worktrees].empty? && repo[:manual].empty?

    parts = [head]
    parts << table(repo[:worktrees].map { |entry| row(repo, entry) }) unless repo[:worktrees].empty?
    title = "Safe to remove#{freeing(repo[:freed_kb])}:"
    safe = repo[:worktrees].flat_map { |entry| entry[:commands] } + repo[:commands]
    safe = safe.each_with_index.reject { |line, i| line.start_with?("#") && safe.index(line) < i }.map(&:first)
    parts << block(title, safe) unless safe.empty?
    parts << block("Manual:", repo[:manual].map { |m| visible("#{m[:path]}: #{m[:reason]}") }) unless repo[:manual].empty?
    parts.join("\n")
  end

  def row(repo, entry)
    path = entry[:path].start_with?("#{repo[:repo]}/") ? entry[:path][(repo[:repo].size + 1)..-1] : entry[:path]
    pr = entry[:pr] ? "##{entry[:pr][:number]} #{entry[:pr][:state].downcase}" : "—"
    dirty = { true => "yes", false => "no" }.fetch(entry[:dirty], "?")
    age = entry[:age_days] ? "#{entry[:age_days]}d" : "?"
    pids = entry[:pids].empty? ? "—" : entry[:pids].join(",")
    active = entry[:idle_seconds] ? idle(entry[:idle_seconds]) : "?"
    size = if entry[:size_kb] then bytes(entry[:size_kb])
           else repo[:freed_kb] && entry[:idle_seconds] ? "?" : "—"
           end
    cells = [path, entry[:branch] || "(detached)", pr, dirty, age, active, size, pids,
             "#{entry[:verdict]}: #{entry[:reason]}"]
    cells.map { |cell| visible(cell) }
  end

  # "3d", "5h", "12m": the age of the newest sign of work.
  def idle(seconds)
    return "#{seconds / DAY}d" if seconds >= DAY
    return "#{seconds / 3600}h" if seconds >= 3600

    "#{seconds / 60}m"
  end

  def bytes(kb)
    return "#{kb}K" if kb < 1024
    return "#{(kb / 1024.0).round}M" if kb < 1024 * 1024

    "%.1fG" % (kb / 1024.0 / 1024)
  end

  # " (frees 1.2G)" after Safe to remove; "at least" when a size is unknown.
  def freeing(freed)
    return "" unless freed && (freed[:total].positive? || freed[:unknown].positive?)

    unknown = freed[:unknown].positive?
    " (frees #{unknown ? 'at least ' : ''}#{bytes(freed[:total])}#{unknown ? ", #{freed[:unknown]} unmeasured" : ''})"
  end

  # A newline or tab in a name or lock reason is shown escaped, so a row stays
  # one line. Commands keep theirs: the quoting already pastes it right.
  def visible(text)
    text.to_s.gsub(/[[:cntrl:]]/) { |char| char.inspect[1..-2] }
  end

  def table(rows)
    widths = COLUMNS.each_index.map { |i| ([COLUMNS[i]] + rows.map { |r| r[i] }).map(&:length).max }
    ([COLUMNS] + rows).map do |cells|
      cells.each_with_index.map { |cell, i| i == cells.size - 1 ? cell : cell.ljust(widths[i]) }.join("  ")
    end.join("\n")
  end

  def block(title, lines)
    ([title] + (lines.empty? ? ["  none"] : lines.map { |line| "  #{line}" })).join("\n")
  end

  module CLI
    module_function

    USAGE = "Usage: worktrees.rb [--repo <path>] [--cwd <dir>] [--json] [--no-size]\n" \
            "       worktrees.rb --all [--root <dir>] [--cwd <dir>] [--json] [--no-size]"

    # Under a C locale a non-ASCII argument arrives untagged (ASCII-8BIT or
    # US-ASCII): every path is tagged UTF-8 like the names the system reads.
    def run(argv, system: System.new, out: $stdout, err: $stderr)
      opts = parse(argv.map { |arg| Worktrees.utf8(arg) })
      return usage(err, opts) if opts.is_a?(String)

      cwd = path(opts[:cwd] || Dir.pwd)
      result = if opts[:all]
                 Worktrees.scan_all(root: path(opts[:root] || "~/Code"), cwd: cwd, system: system, size: opts[:size])
               else
                 Worktrees.scan(repo: opts[:repo] && path(opts[:repo]), cwd: cwd, system: system, size: opts[:size])
               end
      result = Worktrees.printable(result)
      out.puts(opts[:json] ? JSON.pretty_generate(result) : Worktrees.format(result))
      0
    rescue NotARepository => e
      err.puts "worktrees.rb: not a git repository: #{e.message}"
      2
    end

    # Each part tagged before joining, so a C locale's Dir.pwd or HOME never
    # meets a UTF-8 argument; an absolute path reads neither.
    def path(text)
      text = Worktrees.utf8(text)
      expanded = if text == "~" || text.start_with?("~/")
                   File.join(Worktrees.utf8(File.expand_path("~")), text[2..-1].to_s)
                 elsif text.start_with?("/", "~")
                   File.expand_path(text)
                 else
                   File.expand_path(text, Worktrees.utf8(Dir.pwd))
                 end
      Worktrees.utf8(File.expand_path(Worktrees.utf8(expanded)))
    end

    def parse(argv)
      opts = { size: true }
      rest = OptionParser.new do |o|
        o.on("--repo PATH") { |v| opts[:repo] = v }
        o.on("--all") { opts[:all] = true }
        o.on("--root DIR") { |v| opts[:root] = v }
        o.on("--cwd DIR") { |v| opts[:cwd] = v }
        o.on("--json") { opts[:json] = true }
        o.on("--no-size") { opts[:size] = false }
      end.parse(argv)
      return "unexpected argument: #{rest.join(' ')}" unless rest.empty?
      return "--root needs --all" if opts[:root] && !opts[:all]
      return "--repo and --all exclude each other" if opts[:repo] && opts[:all]

      opts
    rescue OptionParser::ParseError => e
      e.message
    rescue ArgumentError
      # OptionParser matches its patterns on an argument that is not UTF-8.
      "an argument is not valid UTF-8"
    end

    def usage(err, message)
      err.puts "worktrees.rb: #{message}"
      err.puts USAGE
      2
    end
  end
end

exit Worktrees::CLI.run(ARGV) if $PROGRAM_NAME == __FILE__
