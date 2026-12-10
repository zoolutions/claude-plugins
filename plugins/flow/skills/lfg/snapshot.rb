#!/usr/bin/env ruby
# frozen_string_literal: true

# The state flow:fable-validator last judged, so its next pass reads only what
# changed since. /flow:lfg runs the validator before it commits, so a commit
# sha is not enough: `record` snapshots the working tree (tracked, staged and
# untracked files; ignored ones not) as a commit whose parent is HEAD, through
# a throw-away index, and keeps it under refs/flow/validated/<branch> so it is
# never garbage-collected. The real index and the working tree are never
# touched. Refs outside refs/heads are shared by every worktree of a clone;
# the branch name keeps them apart.
#
#   snapshot.rb record [--tier <tier>] [--branch <name>] [--root <dir>]
#   snapshot.rb check  [--tier <tier>] [--branch <name>] [--base <ref>] [--labels a,b] [--root <dir>]
#   snapshot.rb prune  [--root <dir>]
#
# `record --tier` keeps the rigor tier the validator judged at (a `Flow-Tier:`
# line in the snapshot's message). `check --tier` gives the tier in force:
# when it is higher than the snapshot's, or the snapshot has none, the rest
# of the change was read only at a lower depth, so the next pass is full.
#
# `record` first prunes: it deletes the snapshot of every branch that no
# longer exists locally, which would pin that branch's history and block a
# new branch under its name (`feature` vs `feature/again`). `prune` does only
# that, for a caller that has just deleted a branch.
#
# `check` decides how the next validator pass reads the change and prints:
#
#   Validator mode: delta since <short sha>
#   since: <snapshot sha>
#   now: <tree of the working tree as it is now>
#   read: git diff <since> <now> -- <path>
#   changed:
#   M<TAB>path
#
# or `Validator mode: full — <reason>`. It fails closed to full when there is
# no branch or no snapshot, the ref is not a readable commit, the history the
# snapshot was taken on was rewritten, a merge is in progress, the base was
# merged in since (the merge base moved), the tier rose (above), any git
# command fails, or the delta
# touches a rigor-critical path the snapshot had not changed (the earlier
# passes never read it). Critical is what rigor.rb says for the whole change;
# when rigor.rb falls back (no rigor file), the change touches its own gate
# (a `config` reason, first adoption included) or a PR label raises it to
# critical, every path is critical, so any file the earlier passes did not
# see means full.
#
# Exit 0 for any decision, 1 when record cannot record, 2 for a usage error.
# Stdlib only, Ruby >= 2.6.

require "fileutils"
require "open3"
require "optparse"
require "tmpdir"
require_relative "rigor"

module FlowSnapshot
  REF_PREFIX = "refs/flow/validated/"
  TIER_LINE = /^Flow-Tier: (\S+)$/.freeze
  # A snapshot is bookkeeping, not authorship: no configured identity needed,
  # and never signed (a signing prompt would stall an unattended run).
  IDENTITY = {
    "GIT_AUTHOR_NAME" => "flow", "GIT_AUTHOR_EMAIL" => "",
    "GIT_COMMITTER_NAME" => "flow", "GIT_COMMITTER_EMAIL" => ""
  }.freeze

  class Error < StandardError; end

  Decision = Struct.new(:mode, :reason, :since, :now, :changes)

  module_function

  def record(root:, branch: nil, tier: nil)
    top = toplevel(root)
    ref = ref_for(top, branch)
    prune(root: top)
    args = ["commit-tree", "--no-gpg-sign", tree(top), "-m", "flow: validated snapshot (#{ref})"]
    args += ["-m", "Flow-Tier: #{tier}"] if tier
    head = try(top, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
    args += ["-p", head] if head
    sha = git(top, *args, env: IDENTITY).strip
    git(top, "update-ref", ref, sha)
    sha
  end

  # Deletes the snapshot of every branch that no longer exists; returns the
  # refs it deleted.
  def prune(root:)
    top = toplevel(root)
    refs = git(top, "for-each-ref", "--format=%(refname)", REF_PREFIX).split("\n")
    stale = refs.reject { |ref| try(top, "rev-parse", "--verify", "--quiet", "refs/heads/#{ref.delete_prefix(REF_PREFIX)}") }
    stale.each { |ref| git(top, "update-ref", "-d", ref) }
    stale
  end

  def check(root:, branch: nil, base: "origin/main", labels: [], tier: nil)
    top = toplevel(root)
    ref = ref_for(top, branch)
    return full("no validated snapshot at #{ref}") unless try(top, "rev-parse", "--verify", "--quiet", ref)

    since = try(top, "rev-parse", "--verify", "--quiet", "#{ref}^{commit}")
    return full("#{ref} is not a readable commit") unless since

    reason = history_reason(top, since, base) || tier_reason(top, since, tier)
    return full(reason) if reason

    now = tree(top)
    changes = name_status(git(top, "diff", "--no-renames", "--name-status", "-z", since, now))
    hit = unseen_critical(top, base, since, changes.map(&:last), labels)
    return full("#{hit}: a rigor-critical path the earlier passes did not see") if hit

    Decision.new("delta", nil, since, now, changes)
  rescue Error, FlowRigor::GitError => e
    full("git error: #{e.message}")
  end

  def full(reason)
    Decision.new("full", reason, nil, nil, [])
  end

  # Why the snapshot cannot stand for what the validator read, or nil.
  def history_reason(top, since, base)
    parent = try(top, "rev-parse", "--verify", "--quiet", "#{since}^1")
    return "the snapshot has no parent commit" unless parent
    return "history rewritten since the snapshot" unless ancestor?(top, parent, "HEAD")
    return "a merge is in progress" if try(top, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")

    then_base = git(top, "merge-base", base, parent).strip
    now_base = git(top, "merge-base", base, "HEAD").strip
    "the base was merged in since the snapshot" unless then_base == now_base
  end

  # Why the tier in force asks for more than the snapshot was judged at, or nil.
  def tier_reason(top, since, tier)
    return nil unless tier

    judged = git(top, "log", "-1", "--format=%B", since)[TIER_LINE, 1]
    return "the snapshot records no tier" unless judged && FlowRigor::TIERS.include?(judged)

    "the tier rose to #{tier} since the snapshot (#{judged})" if FlowRigor::TIERS.index(tier) > FlowRigor::TIERS.index(judged)
  end

  # The first delta path that rigor.rb calls critical and the snapshot had not
  # changed against the merge base, or nil.
  def unseen_critical(top, base, since, paths, labels = [])
    return nil if paths.empty?

    merge_base = git(top, "merge-base", base, "HEAD").strip
    seen = name_list(git(top, "diff", "--no-renames", "--name-only", "-z", merge_base, since))
    unseen = paths - seen
    return nil if unseen.empty?

    result = FlowRigor.classify(root: top, base: base, labels: labels)
    whole = result.reasons.any? do |reason|
      %w[fallback config].include?(reason[:kind]) || (reason[:kind] == "label" && reason[:tier] == "critical")
    end
    return unseen.first if whole

    critical = result.reasons.select { |reason| reason[:tier] == "critical" && reason[:file] }.map { |reason| reason[:file] }
    unseen.find { |path| critical.include?(path) }
  end

  # The working tree as a tree object, built in a copy of the index so the
  # stat cache is reused and the real index is left alone.
  def tree(top)
    Dir.mktmpdir("flow-snapshot") do |dir|
      index = File.join(dir, "index")
      real = git(top, "rev-parse", "--path-format=absolute", "--git-path", "index").strip
      FileUtils.cp(real, index) if File.file?(real)
      env = { "GIT_INDEX_FILE" => index }
      git(top, "add", "-A", env: env)
      git(top, "write-tree", env: env).strip
    end
  end

  def ref_for(top, branch)
    name = branch || git(top, "branch", "--show-current").strip
    raise Error, "no branch (detached HEAD)" if name.empty?

    ref = REF_PREFIX + name
    git(top, "check-ref-format", ref)
    ref
  end

  def toplevel(root)
    git(root, "rev-parse", "--show-toplevel").strip
  end

  def ancestor?(top, older, newer)
    _out, _err, status = Open3.capture3("git", "-C", top, "merge-base", "--is-ancestor", older, newer)
    status.success?
  end

  def git(dir, *args, env: {})
    out, err, status = Open3.capture3(env, "git", "-C", dir, "-c", "core.quotePath=false", *args)
    raise Error, "git #{args.first(2).join(' ')}: #{err.strip}" unless status.success?

    out.force_encoding(Encoding::UTF_8).scrub
  end

  def try(dir, *args)
    out, _err, status = Open3.capture3("git", "-C", dir, *args)
    status.success? ? out.strip : nil
  end

  def name_list(raw)
    raw.split("\0").reject(&:empty?)
  end

  def name_status(raw)
    raw.split("\0").each_slice(2).map { |status, path| [status, path] }
  end

  def render(decision)
    return "Validator mode: full — #{decision.reason}" if decision.mode == "full"

    lines = [
      "Validator mode: delta since #{decision.since[0, 7]}",
      "since: #{decision.since}",
      "now: #{decision.now}",
      "read: git diff #{decision.since} #{decision.now} -- <path>",
      "changed:"
    ]
    lines += decision.changes.empty? ? ["(nothing)"] : decision.changes.map { |status, path| "#{status}\t#{path}" }
    lines.join("\n")
  end

  def main(argv)
    options = { root: Dir.pwd, base: "origin/main" }
    parser = OptionParser.new do |opts|
      opts.banner = "usage: snapshot.rb record|check|prune [--tier <tier>] [--branch <name>] [--base <ref>] [--labels a,b] [--root <dir>]"
      opts.on("--branch NAME") { |value| options[:branch] = value }
      opts.on("--base REF") { |value| options[:base] = value }
      opts.on("--root DIR") { |value| options[:root] = value }
      opts.on("--tier TIER", FlowRigor::TIERS) { |value| options[:tier] = value }
      opts.on("--labels LIST") { |value| options[:labels] = value.split(",").map(&:strip).reject(&:empty?) }
    end
    command, *rest = argv
    parser.parse!(rest)
    raise OptionParser::InvalidArgument, "unexpected #{rest.join(' ')}" unless rest.empty?

    case command
    when "record"
      sha = record(root: options[:root], branch: options[:branch], tier: options[:tier])
      puts "Recorded #{sha[0, 7]} as #{ref_for(toplevel(options[:root]), options[:branch])}"
    when "check"
      puts render(check(root: options[:root], branch: options[:branch], base: options[:base],
                        labels: options[:labels] || [], tier: options[:tier]))
    when "prune"
      prune(root: options[:root]).each { |ref| puts "Deleted #{ref}" }
    else
      raise OptionParser::InvalidArgument, "command must be record, check or prune"
    end
    0
  rescue OptionParser::ParseError => e
    warn "snapshot.rb: #{e.message}"
    warn parser.banner
    2
  rescue Error => e
    warn "snapshot.rb: #{e.message}"
    1
  end
end

exit FlowSnapshot.main(ARGV) if $PROGRAM_NAME == __FILE__
