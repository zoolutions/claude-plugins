#!/usr/bin/env ruby
# frozen_string_literal: true

# Superseded by `machine-tools` (plugins/machine/bin, built from
# tools/cmd/machine-tools), which the README's schedules, SessionStart line and
# /machine:reap call. This script stays as the parity oracle
# (tools/parity/machine.sh, tools/parity/real.sh), and still runs every job a
# machine wired before the binary loaded (README: migration) until it is
# re-wired: keep it while any such job may exist. It goes with the other Ruby
# scripts.
#
# The processes agent sessions leave behind, found and reaped, and test runs
# kept at background priority. Reads `ps` and the working directories of the
# few processes whose class depends on one (`lsof` on macOS, /proc on Linux).
# Stdlib only, Ruby >= 2.6.
#
#   machine.rb report [--json] [--older-than AGE]
#   machine.rb reap (--auto | --kill CLASS...) [--dry-run] [--older-than AGE] [--notify]
#   machine.rb govern [--dry-run]
#   machine.rb status
#   machine.rb run [--timeout DUR] [--max-mem SIZE] -- COMMAND [ARGS...]
#   machine.rb log [--cpu PERCENT] [--keep MB]
#   machine.rb log --show [--since DUR]
#
# `reap --notify` ends with a desktop notification (osascript on macOS,
# notify-send on Linux, silent without either) when it killed something or
# something is left to review: the scheduled job's form. The process is named
# `machine <command>` in `ps`, so a schedule is told from a leftover.
#
# `log` is one load sample for a schedule: it writes a line to
# $XDG_STATE_HOME/machine/load.jsonl only when the machine is busy.
#
# `run` is the wrapper an agent's tool call goes through: the command runs in a
# process group of its own, and what it left behind dies with it.
#
# Never touched: this process's ancestors, PID 1's system daemons, anything
# another user owns.

require "etc"
require "fileutils"
require "json"
require "open3"
require "optparse"
require "time"

module Machine
  # class => [minimum age in seconds, killed by `reap --auto`]
  CLASSES = {
    "orphan" => [3600, true],
    "stale-wait" => [6 * 3600, true],
    "runaway" => [1800, true],
    "gone-worktree" => [0, false],
    "headless-claude" => [3600, false],
    "idle-session" => [2 * 86_400, false]
  }.freeze
  AUTO = CLASSES.select { |_, (_, auto)| auto }.keys.freeze
  # One-shot tools that only read: a `runaway` is one of these, under a claude
  # session, after 30 minutes. `sort`, `find` and `ls` are judged by their arguments.
  READ_ONLY_TOOLS = %w[grep egrep fgrep rg ag ack du wc cat].freeze
  FIND_WRITES = %w[-delete -exec -execdir -ok -okdir -fprint -fprint0 -fprintf -fls].freeze
  GOVERN_PATTERNS = ["rspec", "bin/rails test", "pytest", "jest", "vitest", "playwright", "chrome-headless-shell",
                     "go test", "cargo test", "mix test"].freeze
  # Whose working directory decides `gone-worktree`: test runners, browsers, dev servers.
  RUNNER_PATTERNS = (GOVERN_PATTERNS + ["chrome", "chromium", "Chromium", "Google Chrome for Testing", "headless_shell",
                                        "firefox", "puma", "rails server", "rails s",
                                        "bin/dev", "foreman", "overmind", "vite", "webpack", "esbuild",
                                        "next dev"]).freeze
  # PID 1's children whose executable lives here are the system's or an app's,
  # never an agent's (matched against the executable, not its arguments).
  SYSTEM_DAEMON = %r{\A(?:/System/|/usr/libexec/|/usr/sbin/|/sbin/|/Library/|/Applications/|/usr/lib/systemd/|
                       /lib/systemd/|[^ ]*/Library/)|\.app/Contents/|\.xpc/|\.framework/}x.freeze
  # An interpreter is judged by its script, wherever it is installed (macOS's
  # python3 runs from inside Xcode's bundles).
  INTERPRETER = /\A(?:python[\d.]*|Python|ruby|node|perl|sh|bash|zsh|fish)\z/.freeze
  # Started from a worktree shell, still not an agent's leftover: session
  # managers, agents and data stores (by executable name).
  KEEP = /\A(?:tmux|screen|zellij|mosh-server|ssh-agent|gpg-agent|redis-server|valkey-server|memcached|postgres|
             mysqld|mongod)\z/x.freeze
  # A live IDE (by executable name; a macOS app is any .app bundle): a
  # headless claude under one is its child, not a leftover.
  IDE = /\A(?:code|cursor|zed|idea|webstorm|rubymine)\z/.freeze
  # What may stand before a runner on its command line: `bundle exec rspec`,
  # `python -m pytest`, `env RAILS_ENV=test bin/rails test`.
  LAUNCHER = /\A(?:env|time|nice|nohup|exec|bundle|be|ruby|node|python[\d.]*|Python|npx|pnpm|pnpx|yarn|npm|run|bun|
                 bunx|deno|uv|poetry|pipenv|xvfb-run|sh|bash|zsh)\z/x.freeze
  LEAD_WORDS = 8
  # A word on a command line that keeps the process at normal QoS: `govern`
  # never demotes it.
  NORMAL_QOS = "--machine-normal-qos"
  CLAUDE = %r{\A(?:\S*/)?claude(?:\s|\z)|\A.*/claude-code/[^/]+/claude(?:\s|\z)|\A\S*node\S*\s+\S*claude-code/cli\.m?js}.freeze
  SNAPSHOT = "shell-snapshots/snapshot-"
  WAIT = /(?:\A|[\s;&|(])(?:until|while|sleep)\s/.freeze
  WORKTREE = "/.claude/worktrees/"
  NO_TTY = ["", "?", "??", "-"].freeze
  # Where an orphan is reparented: PID 1, or a Linux session's subreaper.
  SUBREAPER = %r{\A\S*systemd --user}.freeze
  GRACE = 5
  RUN_TIMEOUT = 3600
  SIZE_UNITS = { "" => 1, "k" => 1024, "m" => 1024**2, "g" => 1024**3, "t" => 1024**4 }.freeze
  RUN_POLL = 0.1
  RUN_MEM_EVERY = 3
  EXIT_TIMEOUT = 124
  EXIT_MEMORY = 125
  EXIT_NOT_EXECUTABLE = 126
  EXIT_NOT_FOUND = 127
  LOG_FILE = "load.jsonl"
  LOG_CPU = 85.0
  LOG_KEEP_MB = 5
  LOG_LOW_MEMORY = 10.0 # percent available
  LOG_TOP = 10
  LOG_COMMAND = 100
  LOG_SINCE = 86_400
  LOG_PRESSURE = { "1" => "normal", "2" => "warn", "4" => "critical" }.freeze
  REPORT_WIDTH = 80

  Row = Struct.new(:pid, :ppid, :pgid, :uid, :age, :tty, :command) do
    def tty?
      !NO_TTY.include?(tty)
    end
  end

  # auto: killed by `reap --auto`.
  Finding = Struct.new(:klass, :row, :cwd, :auto) do
    def auto?
      auto ? true : false
    end
  end

  Context = Struct.new(:table, :uid, :self_pid, :platform, :signals, :runner, :state_dir, :config_dir, :now, :out,
                       :load, :cores, :dir_exists, :log_dir, :read_file, :sleeper, keyword_init: true)

  module_function

  # --- reading the table ----------------------------------------------------

  # `ps` etime: [[dd-]hh:]mm:ss.
  def parse_etime(text)
    days, clock = text.include?("-") ? text.split("-", 2) : [0, text]
    clock.split(":").map(&:to_i).reverse.each_with_index.sum { |n, i| n * 60**i } + days.to_i * 86_400
  end

  def parse_ps(text)
    text.to_s.each_line.map do |line|
      pid, ppid, pgid, uid, etime, tty, command = line.strip.split(/\s+/, 7)
      next unless command

      Row.new(pid.to_i, ppid.to_i, pgid.to_i, uid.to_i, parse_etime(etime), tty, command)
    end.compact
  end

  # Where Claude's scratchpads live: <root>/claude-<uid>/. Without TMPDIR (a
  # launchd job) the system's per-user temp dir stands in.
  def tmp_roots(tmpdir = ENV["TMPDIR"], systmp = Etc.systmpdir)
    roots = ["/tmp", "/private/tmp"]
    [tmpdir, systmp].each do |path|
      dir = path.to_s.chomp("/")
      next if dir.empty?

      roots += [dir, dir.start_with?("/private/") ? dir.sub("/private", "") : "/private#{dir}"]
    end
    roots.uniq
  end

  # A command's output whatever its exit status: `lsof -p a,b` exits 1 when
  # one pid has exited since `ps` ran, and still prints the others.
  def capture(*argv)
    out, _status = Open3.capture2(*argv, err: File::NULL)
    out
  rescue SystemCallError
    ""
  end

  def executable_name(command)
    File.basename(command.split(" ").first.to_s).chomp(":")
  end

  # A command that reads and prints, and writes nothing: grep and its kin,
  # du, wc, cat, sort (without -o), find (without -delete, -exec, …), ls -R.
  def read_only_tool?(command)
    name, *args = command.split(" ")
    case File.basename(name.to_s)
    when *READ_ONLY_TOOLS then true
    when "sort" then args.none? { |a| a.match?(/\A-[a-zA-Z]*o/) || a.start_with?("--output") }
    when "find" then (args & FIND_WRITES).empty?
    when "ls" then args.any? { |a| a == "--recursive" || a.match?(/\A-[a-zA-Z]*R/) }
    else false
    end
  end

  def run(*argv)
    out, status = Open3.capture2(*argv, err: File::NULL)
    status.success? ? out : nil
  rescue SystemCallError
    nil
  end

  # Every process, and the working directory of the ones asked for.
  class ProcessTable
    def initialize(platform:, runner: Machine.method(:capture), readlink: ->(pid) { File.readlink("/proc/#{pid}/cwd") })
      @platform = platform
      @runner = runner
      @readlink = readlink
    end

    def rows
      tty = @platform == :macos ? "tdev" : "tty" # macOS `tty` resolves device names: three times slower
      select = @platform == :macos ? ["-axww"] : ["-e", "-ww"]
      Machine.parse_ps(@runner.call("ps", *select, "-o", "pid=,ppid=,pgid=,uid=,etime=,#{tty}=,command="))
    end

    def cwds(pids)
      return {} if pids.empty?
      return linux_cwds(pids) unless @platform == :macos

      out = @runner.call("lsof", "-a", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", "-p", pids.join(","))
      pid = nil
      out.to_s.each_line.with_object({}) do |line, map|
        case line[0]
        when "p" then pid = line[1..-1].to_i
        when "n" then map[pid] = line[1..-1].chomp if pid
        end
      end
    end

    private

    def linux_cwds(pids)
      pids.each_with_object({}) do |pid, map|
        map[pid] = @readlink.call(pid).sub(/ \(deleted\)\z/, "")
      rescue SystemCallError
        next
      end
    end
  end

  # --- classifying ----------------------------------------------------------

  # A pattern matches where the command runs it: as the executable, or after
  # launchers, flags and VAR=value words — never as a word in an argument
  # (`tail -f log/rspec.log`, `claude -p "fix the rspec failures"`).
  class Patterns
    def initialize(patterns)
      @names = patterns
      @patterns = patterns.map(&:split).reject(&:empty?)
    end

    def match?(command)
      return true if bundled?(command)

      words = command.split(" ").first(LEAD_WORDS).map { |w| w.delete(%q('")) }
      words.each_index do |i|
        return true if @patterns.any? { |pattern| at?(words, i, pattern) }
        return false unless lead?(words[i], i)
      end
      false
    end

    private

    # A macOS app's executable may have spaces in its name
    # (`…/MacOS/Google Chrome for Testing`).
    def bundled?(command)
      executable = command.split(" -", 2).first.strip
      executable.include?(".app/Contents/MacOS/") && @names.any? { |name| executable.end_with?("/MacOS/#{name}") }
    end

    def at?(words, index, pattern)
      first = words[index]
      # A script in the runner's own package, after a launcher:
      # `node …/node_modules/jest/bin/jest.js`, `node …/node_modules/@playwright/test/cli.js`.
      name = Regexp.escape(pattern[0])
      return true if index.positive? && pattern.size == 1 && first.match?(%r{/node_modules/(?:#{name}|@#{name}/test)/})
      return false unless first == pattern[0] || first.end_with?("/#{pattern[0]}")

      pattern.drop(1).each_with_index.all? { |word, i| words[index + 1 + i] == word }
    end

    def lead?(word, index)
      File.basename(word).match?(LAUNCHER) || (index.positive? && (word.start_with?("-") || word.include?("=")))
    end
  end

  def matcher(patterns)
    Patterns.new(patterns)
  end

  # The pids a process must never be, and the pid → row index.
  module Guard
    def ancestors(by_pid, self_pid)
      chain = []
      pid = self_pid
      while pid && pid > 1 && !chain.include?(pid)
        chain << pid
        pid = by_pid[pid]&.ppid
      end
      chain
    end

    def lineage(by_pid, row)
      seen = []
      pid = row.ppid
      while pid && pid > 1 && (parent = by_pid[pid]) && !seen.include?(pid)
        seen << pid
        yield parent
        pid = parent.ppid
      end
    end
  end

  # Which class each process falls in; a process falls in at most one.
  class Classifier
    include Guard

    def initialize(rows, uid:, self_pid:, older_than: nil, dir_exists: ->(path) { File.directory?(path) },
                   tmp_roots: Machine.tmp_roots)
      @by_pid = rows.map { |r| [r.pid, r] }.to_h
      @scratchpad = %r{\A(?:#{tmp_roots.map { |root| Regexp.escape(root) }.join('|')})/claude-#{uid}(?:/|\z)}
      @older_than = older_than
      @dir_exists = dir_exists
      @runner = Machine.matcher(RUNNER_PATTERNS)
      protected = ancestors(@by_pid, self_pid)
      @rows = rows.reject { |r| r.pid <= 1 || r.uid != uid || protected.include?(r.pid) || daemon?(r) }
    end

    def cwd_pids
      @rows.select { |r| orphan_candidate?(r) || @runner.match?(r.command) }.map(&:pid)
    end

    def findings(cwds)
      @rows.map do |row|
        cwd = cwds[row.pid]
        klass = CLASSES.keys.find { |k| old?(row, k) && send(:"#{k.tr('-', '_')}?", row, cwd) }
        Finding.new(klass, row, cwd, auto?(klass, row)) if klass
      end.compact
    end

    private

    # A runner or a claude CLI is never a daemon, wherever it is installed.
    def daemon?(row)
      return false unless reparented?(row)
      return false if row.command.match?(CLAUDE) || @runner.match?(row.command)
      return true if Machine.executable_name(row.command).match?(KEEP)

      executable = row.command.split(" -", 2).first
      return false if executable[%r{[^/]*\z}].split(" ").first.to_s.match?(INTERPRETER)

      executable.match?(SYSTEM_DAEMON)
    end

    def reparented?(row)
      row.ppid == 1 || @by_pid[row.ppid]&.command&.match?(SUBREAPER) || false
    end

    def auto?(klass, _row)
      AUTO.include?(klass)
    end

    def app?(row)
      row.command.split(" -", 2).first.include?(".app/Contents/MacOS/") ||
        Machine.executable_name(row.command).match?(IDE)
    end

    def old?(row, klass)
      row.age >= (@older_than || CLASSES.fetch(klass)[0])
    end

    def orphan_candidate?(row)
      reparented?(row) && old?(row, "orphan")
    end

    def orphan?(row, cwd)
      reparented?(row) && cwd && (cwd.match?(@scratchpad) || cwd.include?(WORKTREE))
    end

    def stale_wait?(row, _cwd)
      row.command.include?(SNAPSHOT) && (row.command[/eval '(.*)'/m, 1] || row.command).match?(WAIT)
    end

    def gone_worktree?(row, cwd)
      cwd && @runner.match?(row.command) && !@dir_exists.call(cwd)
    end

    def headless_claude?(row, _cwd)
      return false if row.tty? || !row.command.match?(CLAUDE)

      lineage(@by_pid, row) { |parent| return false if app?(parent) }
      true
    end

    # A read-only tool an agent's tool call started and never ended: nothing
    # else needs it, and it can be run again.
    def runaway?(row, _cwd)
      return false unless Machine.read_only_tool?(row.command)

      lineage(@by_pid, row) { |parent| return true if parent.command.match?(CLAUDE) }
      false
    end

    def idle_session?(row, _cwd)
      row.tty? && row.command.match?(CLAUDE)
    end
  end

  # --- reaping --------------------------------------------------------------

  # The real signals: TERM/KILL, and whether a pid still runs.
  # A zombie answers `kill 0` but is dead: `ps` decides.
  class Signals
    def initialize(probe: ->(target) { Process.kill(0, target) }, runner: Machine.method(:capture), platform: :macos)
      @probe = probe
      @runner = runner
      @every = platform == :macos ? ["-axo"] : ["-e", "-o"]
    end

    def kill(signal, target)
      Process.kill(signal, target)
    end

    def alive?(target)
      @probe.call(target)
      target.positive? ? running?(@runner.call("ps", "-o", "stat=", "-p", target.to_s)) : group_running?(-target)
    rescue Errno::ESRCH
      false
    rescue Errno::EPERM
      true
    end

    private

    def running?(stat)
      stat = stat.to_s.strip
      !stat.empty? && !stat.start_with?("Z")
    end

    def group_running?(pgid)
      @runner.call("ps", *@every, "pgid=,stat=").to_s.each_line.any? do |line|
        group, stat = line.split
        group.to_i == pgid && running?(stat)
      end
    end
  end

  # TERM to each target's process group, KILL after GRACE seconds for survivors.
  class Reaper
    include Guard

    def self.select(findings, auto: false, classes: [])
      return findings.select(&:auto?) if auto

      findings.select { |f| classes.include?(f.klass) }
    end

    def initialize(rows:, self_pid:, uid:, signals:, out:, clock: -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) },
                   sleeper: ->(s) { sleep(s) })
      @rows = rows
      @by_pid = rows.map { |r| [r.pid, r] }.to_h
      @protected = ancestors(@by_pid, self_pid)
      @own_group = @by_pid[self_pid]&.pgid
      @uid = uid
      @signals = signals
      @out = out
      @clock = clock
      @sleeper = sleeper
    end

    # The pids it killed.
    def reap(targets, dry_run: false)
      if dry_run
        targets.each { |f| @out.puts("would kill #{line(f)}") }
        return []
      end

      pids = targets.map { |f| f.row.pid }
      sent = targets.map do |f|
        to = target(f.row, pids)
        [f, to, signal("TERM", to)]
      end
      # A group target survives while any member does: `kill 0` to -pgid.
      survivors = await(sent.select { |_, _, result| result == :sent }.map { |_, to, _| to })
      sent.select do |f, to, result|
        result = signal("KILL", to) == :sent ? :killed : :gone if survivors.include?(to)
        @out.puts(report(f, result))
        %i[sent killed].include?(result)
      end.map { |f, _, _| f.row.pid }
    end

    private

    # The group, when every process in it is a target or a target's
    # descendant; otherwise the pid alone.
    def target(row, pids)
      group = @rows.select { |r| r.pgid == row.pgid }
      whole = row.pgid > 1 && row.pgid != @own_group && group.all? do |r|
        r.uid == @uid && !@protected.include?(r.pid) && (pids.include?(r.pid) || descends?(r, pids))
      end
      whole ? -row.pgid : row.pid
    end

    def descends?(row, pids)
      lineage(@by_pid, row) { |parent| return true if pids.include?(parent.pid) }
      false
    end

    def signal(name, target)
      @signals.kill(name, target)
      :sent
    rescue Errno::ESRCH
      :gone
    rescue Errno::EPERM
      :denied
    end

    def await(targets)
      deadline = @clock.call + GRACE
      loop do
        targets = targets.select { |to| @signals.alive?(to) }
        return targets if targets.empty? || @clock.call >= deadline

        @sleeper.call(0.2)
      end
    end

    def report(finding, result)
      case result
      when :sent then "killed #{line(finding)} (TERM)"
      when :killed then "killed #{line(finding)} (KILL)"
      when :gone then "already gone: #{line(finding)}"
      else "not permitted: #{line(finding)}"
      end
    end

    def line(finding)
      "#{finding.klass} #{finding.row.pid} #{Machine.age(finding.row.age)} #{Machine.truncate(finding.row.command)}"
    end
  end

  # --- running --------------------------------------------------------------

  # Runs a command in a process group of its own and answers for the group:
  # when the command exits, whatever is left in it is killed; past the timeout
  # or the memory limit the whole group is. Says what it did on `err`; the
  # command's own output is untouched. Returns the exit code: the command's
  # (128+signal when signalled), 124 on a timeout, 125 over the memory limit,
  # 126 when it cannot be executed, 127 when it cannot be found. A terminal is
  # not handed on: the group is in the background and a read would stop it, so
  # the command reads end-of-file instead.
  class Supervisor
    def initialize(argv, signals:, err:, timeout: nil, max_mem: nil, rss: ->(_pgid) { 0 }, tty: -> { $stdin.tty? }, grace: GRACE,
                   clock: -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }, sleeper: ->(s) { sleep(s) })
      @argv = argv
      @signals = signals
      @err = err
      @timeout = timeout
      @max_mem = max_mem
      @rss = rss
      @tty = tty
      @grace = grace
      @clock = clock
      @sleeper = sleeper
    end

    def call
      begin
        options = { pgroup: true }
        options[:in] = File::NULL if @tty.call
        @pid = Process.spawn(*@argv, **options)
      rescue SystemCallError => e
        @err.puts("machine: run: #{@argv.first}: #{e.message}")
        return e.is_a?(Errno::EACCES) || e.is_a?(Errno::ENOEXEC) ? EXIT_NOT_EXECUTABLE : EXIT_NOT_FOUND
      end
      previous = %w[INT TERM HUP].map { |name| [name, Signal.trap(name) { |_n| @pending = name }] }
      begin
        watch
      ensure
        previous.each { |name, handler| Signal.trap(name, handler) }
      end
    end

    private

    def watch
      started = @clock.call
      next_mem = started + RUN_MEM_EVERY
      loop do
        reaped = Process.wait2(@pid, Process::WNOHANG)
        return finished(reaped[1]) if reaped

        now = @clock.call
        forward(now)
        return stop(EXIT_TIMEOUT, "timed out after #{@timeout}s") if @timeout && now - started >= @timeout
        if @max_mem && now >= next_mem
          used = @rss.call(@pid)
          return stop(EXIT_MEMORY, "over its memory limit (#{size(used, @max_mem)} of #{size(@max_mem, @max_mem)})") if used > @max_mem

          next_mem = now + RUN_MEM_EVERY
        end
        @sleeper.call(RUN_POLL)
      end
    end

    # A TERM, INT or HUP sent to the wrapper goes to the group; a group that
    # ignores it is killed after the grace period.
    def forward(now)
      if @pending && !@forwarded_at
        @forwarded_at = now
        send_signal(@pending)
      elsif @forwarded_at && !@killed && now - @forwarded_at >= @grace
        @killed = true
        send_signal("KILL")
      end
    end

    def finished(status)
      code = status.exited? ? status.exitstatus : 128 + status.termsig
      if @signals.alive?(-@pid)
        @err.puts("machine: run: the command exited, killing what it left running")
        end_group
      end
      code
    end

    def stop(code, why)
      @err.puts("machine: run: #{why}, killing its process group")
      end_group
      Process.wait2(@pid)
      code
    end

    # TERM to the group, KILL after the grace period for survivors.
    def end_group
      send_signal("TERM")
      deadline = @clock.call + @grace
      while @signals.alive?(-@pid) && @clock.call < deadline
        @sleeper.call(RUN_POLL)
      end
      send_signal("KILL") if @signals.alive?(-@pid)
    end

    # Megabytes, or kilobytes when the limit is under one.
    def size(bytes, limit)
      limit >= 1_048_576 ? "#{bytes / 1_048_576} MB" : "#{bytes / 1024} KB"
    end

    def send_signal(name)
      @signals.kill(name, -@pid)
    rescue SystemCallError
      nil
    end
  end

  # The summed RSS of a process group, in bytes (`ps` reports KB on both platforms).
  def group_rss(platform, runner, pgid)
    select = platform == :macos ? ["-axo"] : ["-e", "-o"]
    runner.call("ps", *select, "pgid=,rss=").to_s.each_line.sum do |line|
      group, kb = line.split
      group.to_i == pgid ? kb.to_i * 1024 : 0
    end
  end

  # "512M", "8G", "1.5G", "4096" (bytes); K, M, G, T, with or without a B.
  def size(text)
    number, unit = text.to_s.match(/\A(\d+(?:\.\d+)?)([kmgt]?)b?\z/i)&.captures
    raise ArgumentError, "not a size: #{text}" unless number

    (number.to_f * SIZE_UNITS.fetch(unit.downcase)).to_i
  end

  # --- logging load ---------------------------------------------------------

  Sample = Struct.new(:cpu, :mem_pct, :mem_mb, :pressure, :load, :procs) do
    def busy?(cpu_limit)
      cpu > cpu_limit || %w[warn critical].include?(pressure) || (mem_pct && mem_pct < LOG_LOW_MEMORY)
    end

    def top
      procs.sort_by { |p| [-p[:cpu], -p[:rss_kb]] }.first(LOG_TOP)
    end
  end

  # One reading of the machine in well under 2 s, without `top`. CPU: the sum
  # of `ps` %cpu over the cores on macOS (a decaying average); on Linux the
  # change in /proc/stat over half a second. A reading that cannot be had is nil.
  class Sampler
    def initialize(platform:, runner:, read_file:, sleeper:, cores:)
      @platform = platform
      @runner = runner
      @read_file = read_file
      @sleeper = sleeper
      @cores = cores
    end

    def call
      procs = processes
      mem_pct, mem_mb = memory
      Sample.new(cpu(procs), mem_pct, mem_mb, pressure, loadavg, procs)
    end

    private

    def processes
      select = @platform == :macos ? ["-axww"] : ["-e", "-ww"]
      @runner.call("ps", *select, "-o", "pid=,pcpu=,rss=,etime=,command=").to_s.each_line.map do |line|
        pid, pcpu, rss, etime, command = line.strip.split(/\s+/, 5)
        next unless command

        { pid: pid.to_i, cpu: pcpu.to_f, rss_kb: rss.to_i, age: Machine.parse_etime(etime), command: command }
      end.compact
    end

    def cpu(procs)
      return [procs.sum { |p| p[:cpu] } / [@cores, 1].max, 100.0].min.round(1) unless @platform == :linux

      first = proc_stat
      @sleeper.call(0.5)
      second = proc_stat
      total = second[0] - first[0]
      total.positive? ? ((1 - (second[1] - first[1]).to_f / total) * 100).round(1) : 0.0
    end

    # [total, idle] jiffies from the first line of /proc/stat.
    def proc_stat
      fields = read("/proc/stat").lines.first.to_s.split.drop(1).map(&:to_i)
      [fields.sum, fields[3].to_i + fields[4].to_i]
    end

    def memory
      return linux_memory unless @platform == :macos

      text = @runner.call("memory_pressure", "-Q").to_s
      pct = text[/free percentage:\s*(\d+)/, 1]&.to_f
      total = text[/system has (\d+)/, 1]&.to_i
      [pct, pct && total ? (total * pct / 100 / 1_048_576).round : nil]
    end

    def linux_memory
      info = read("/proc/meminfo")
      total = info[/^MemTotal:\s+(\d+)/, 1]&.to_f
      free = info[/^MemAvailable:\s+(\d+)/, 1]&.to_f
      return [nil, nil] unless total&.positive? && free

      [(free / total * 100).round(1), (free / 1024).round]
    end

    # macOS's kernel level; Linux has none that maps onto warn and critical.
    def pressure
      return nil unless @platform == :macos

      LOG_PRESSURE[@runner.call("sysctl", "-n", "kern.memorystatus_vm_pressure_level").to_s.strip]
    end

    def loadavg
      text = @platform == :macos ? @runner.call("sysctl", "-n", "vm.loadavg") : read("/proc/loadavg")
      text.to_s.scan(/\d+(?:\.\d+)?/).first(3).map(&:to_f)
    end

    def read(path)
      @read_file.call(path)
    rescue SystemCallError
      ""
    end
  end

  # The executable plus the first meaningful argument: `ruby /app/bin/rails
  # server -p 3000` is `ruby rails`, a macOS app is its executable's name.
  def normalise(command)
    head = command.split(" -", 2).first.to_s
    return File.basename(head) if head.include?(".app/Contents/MacOS/")

    name, *args = command.split(" ")
    arg = args.find { |a| !a.start_with?("-") && !a.include?("=") && a != "exec" }
    [File.basename(name.to_s).chomp(":"), arg && File.basename(arg)].compact.join(" ")
  end

  # The line one busy sample adds to the log.
  def log_entry(sample, cwds, now)
    top = sample.top.map do |p|
      { "pid" => p[:pid], "cpu" => p[:cpu], "rss_mb" => p[:rss_kb] / 1024, "elapsed_seconds" => p[:age],
        "command" => truncate(p[:command], LOG_COMMAND), "cwd" => cwds[p[:pid]] }
    end
    { "time" => now.utc.iso8601, "cpu" => sample.cpu, "mem_available_pct" => sample.mem_pct,
      "mem_available_mb" => sample.mem_mb, "memory_pressure" => sample.pressure, "load" => sample.load, "top" => top }
  end

  # Appends to load.jsonl, moving it to load.jsonl.1 first once it is past
  # `keep_mb` (the older .1 goes).
  def append_log(dir, entry, keep_mb)
    FileUtils.mkdir_p(dir)
    path = File.join(dir, LOG_FILE)
    File.rename(path, "#{path}.1") if File.exist?(path) && File.size(path) > keep_mb * 1_048_576
    File.open(path, "a") { |f| f.puts(JSON.generate(entry)) }
  end

  # The busy samples since `cutoff`, oldest file first; unreadable lines are skipped.
  def read_log(dir, cutoff)
    path = File.join(dir, LOG_FILE)
    ["#{path}.1", path].flat_map do |file|
      File.readlines(file).map do |line|
        entry = JSON.parse(line)
        entry if entry.is_a?(Hash) && Time.iso8601(entry["time"]) >= cutoff
      rescue JSON::ParserError, ArgumentError, TypeError
        nil
      end.compact
    rescue SystemCallError
      []
    end
  end

  def log_summary(entries, since_text)
    return "no busy samples in the last #{since_text}" if entries.empty?

    hours = entries.group_by { |e| Time.iso8601(e["time"]).utc.strftime("%Y-%m-%d %H:00") }
    tops = entries.map { |e| normalise(e["top"].first["command"]) if e["top"].is_a?(Array) && e["top"].first }.compact
    lines = ["#{entries.size} busy samples in the last #{since_text}", "per hour (UTC):"]
    hours.sort.each { |hour, list| lines << format("  %s  %d", hour, list.size) }
    lines << "most often on top:"
    tops.group_by { |c| c }.map { |c, list| [c, list.size] }.sort_by { |c, n| [-n, c] }.first(5).each do |command, n|
      lines << format("  %3d%%  %s (%d of %d)", (n * 100.0 / entries.size).round, command, n, entries.size)
    end
    lines.join("\n")
  end

  # --- governing ------------------------------------------------------------

  # Test processes to background QoS, once each; the pids done are remembered
  # with their start time, so a reused pid is demoted again. A process that
  # matches `exempt`, or carries NORMAL_QOS on its command line, is left alone.
  class Governor
    include Guard
    SAME_START = 5

    def initialize(rows:, uid:, self_pid:, patterns:, platform:, runner:, state_path:, now:, out:, exempt: [])
      by_pid = rows.map { |r| [r.pid, r] }.to_h
      protected = ancestors(by_pid, self_pid)
      match = Machine.matcher(patterns)
      skip = Machine.matcher(exempt)
      governed = rows.select { |r| r.pid > 1 && r.uid == uid && !protected.include?(r.pid) && match.match?(r.command) }
      @exempt, @rows = governed.partition { |r| r.command.split.include?(NORMAL_QOS) || skip.match?(r.command) }
      @all = rows
      @platform = platform
      @runner = runner
      @state_path = state_path
      @now = now
      @out = out
    end

    def govern(dry_run: false)
      state = live(read_state)
      @exempt.each do |row|
        state.delete(row.pid.to_s)
        @out.puts("exempt #{row.pid} #{Machine.truncate(row.command)}") if dry_run
      end
      @rows.each do |row|
        started = (@now - row.age).to_i
        next if state.key?(row.pid.to_s) && (state[row.pid.to_s] - started).abs <= SAME_START

        if dry_run
          @out.puts("would demote #{row.pid} #{Machine.truncate(row.command)}")
        # Recorded once the first command (taskpolicy, renice) succeeded:
        # renice never runs twice for one process, with or without ionice,
        # unless an exemption in between dropped its record.
        elsif commands(row.pid).map { |argv| @runner.call(*argv) }.first
          state[row.pid.to_s] = started
          @out.puts("demoted #{row.pid} #{Machine.truncate(row.command)}")
        end
      end
      write_state(state) unless dry_run
    end

    private

    def commands(pid)
      return [["taskpolicy", "-b", "-p", pid.to_s]] if @platform == :macos

      [["renice", "-n", "10", "-p", pid.to_s], ["ionice", "-c3", "-p", pid.to_s]]
    end

    # Only the pids still running with the start time recorded.
    def live(state)
      started = @all.map { |r| [r.pid.to_s, (@now - r.age).to_i] }.to_h
      state.select { |pid, at| started.key?(pid) && (started[pid] - at.to_i).abs <= SAME_START }
    end

    def read_state
      data = JSON.parse(File.read(@state_path))
      data.is_a?(Hash) ? data : {}
    rescue SystemCallError, JSON::ParserError
      {}
    end

    def write_state(state)
      FileUtils.mkdir_p(File.dirname(@state_path))
      File.write(@state_path, JSON.generate(state))
    end
  end

  # --- status ---------------------------------------------------------------

  def status_line(findings, load:, cores:)
    return nil if findings.empty?

    auto = findings.count(&:auto?)
    review = findings.size - auto
    counts = []
    counts << "#{auto} auto-reapable" if auto.positive?
    counts << "#{review} to review" if review.positive?
    "load #{load.round}/#{cores} · #{counts.join(', ')} · /machine:reap"
  end

  # What the scheduled reap tells the desktop; nil when it killed nothing and
  # nothing is left.
  def notification(killed, left)
    return nil if killed.zero? && left.nil?

    "killed #{killed} · #{left || 'nothing left'}"
  end

  def notify(ctx, message)
    if ctx.platform == :macos
      text = message.gsub(/["\\]/) { |c| "\\#{c}" }
      ctx.runner.call("osascript", "-e", "display notification \"#{text}\" with title \"machine:reap\"")
    else
      ctx.runner.call("notify-send", "machine:reap", message)
    end
  end

  def load_average(platform, runner)
    text = platform == :macos ? runner.call("sysctl", "-n", "vm.loadavg") : File.read("/proc/loadavg")
    text.to_s[/\d+(?:\.\d+)?/].to_f
  end

  # --- formatting -----------------------------------------------------------

  def age(seconds)
    return "#{seconds / 86_400}d" if seconds >= 86_400
    return "#{seconds / 3600}h" if seconds >= 3600
    return "#{seconds / 60}m" if seconds >= 60

    "#{seconds}s"
  end

  def truncate(text, width = REPORT_WIDTH)
    text.length > width ? "#{text[0, width - 1]}…" : text
  end

  # "0", "90" (seconds), "30m", "6h", "2d".
  def duration(text)
    number, unit = text.to_s.match(/\A(\d+)([smhd]?)\z/)&.captures
    raise ArgumentError, "not a duration: #{text}" unless number

    number.to_i * { "" => 1, "s" => 1, "m" => 60, "h" => 3600, "d" => 86_400 }.fetch(unit)
  end

  def govern_patterns(config_dir)
    config_list(config_dir, "govern_patterns", GOVERN_PATTERNS)
  end

  def govern_exempt(config_dir)
    config_list(config_dir, "govern_exempt", [])
  end

  # A list of strings from config.json, or the fallback when it sets none.
  def config_list(config_dir, key, fallback)
    data = JSON.parse(File.read(File.join(config_dir, "machine", "config.json")))
    list = data.is_a?(Hash) && data[key]
    list.is_a?(Array) && list.all? { |p| p.is_a?(String) } ? list : fallback
  rescue SystemCallError, JSON::ParserError
    fallback
  end

  # --- the command line -----------------------------------------------------

  USAGE = "usage: machine.rb report [--json] [--older-than AGE] | reap (--auto | --kill CLASS...) [--dry-run] " \
          "[--older-than AGE] [--notify] | govern [--dry-run] | status | " \
          "run [--timeout DUR] [--max-mem SIZE] -- COMMAND [ARGS...] | " \
          "log [--cpu PERCENT] [--keep MB] | log --show [--since DUR]"

  FLAGS = { "report" => %i[json older_than], "reap" => %i[auto kill dry_run older_than notify],
            "govern" => %i[dry_run], "log" => %i[cpu keep show since] }.freeze

  def default_context
    platform = RUBY_PLATFORM.include?("darwin") ? :macos : :linux
    home = Dir.home
    Context.new(table: ProcessTable.new(platform: platform), uid: Process.uid, self_pid: Process.pid,
                platform: platform, signals: Signals.new(platform: platform), runner: method(:run),
                state_dir: File.join(ENV.fetch("XDG_CACHE_HOME", File.join(home, ".cache")), "machine"),
                config_dir: ENV.fetch("XDG_CONFIG_HOME", File.join(home, ".config")), now: Time.now, out: $stdout,
                load: -> { load_average(platform, method(:run)) }, cores: Etc.nprocessors,
                dir_exists: ->(path) { File.directory?(path) },
                log_dir: File.join(ENV.fetch("XDG_STATE_HOME", File.join(home, ".local", "state")), "machine"),
                read_file: ->(path) { File.read(path) }, sleeper: ->(seconds) { sleep(seconds) })
  end

  def options(argv)
    opts = { classes: [] }
    rest = OptionParser.new do |o|
      o.on("--json") { opts[:json] = true }
      o.on("--auto") { opts[:auto] = true }
      o.on("--kill CLASS", Array) { |v| opts[:classes].concat(v) }
      o.on("--dry-run") { opts[:dry_run] = true }
      o.on("--older-than AGE") { |v| opts[:older_than] = duration(v) }
      o.on("--notify") { opts[:notify] = true }
      o.on("--cpu PERCENT", Float) { |v| opts[:cpu] = v }
      o.on("--keep MB", Integer) { |v| opts[:keep] = v }
      o.on("--show") { opts[:show] = true }
      o.on("--since DUR") { |v| opts[:since] = duration(v) }
    end.parse(argv)
    opts[:classes].concat(rest) if opts[:classes].any?
    opts[:rest] = opts[:classes].any? ? [] : rest
    opts
  end

  def findings_of(ctx, rows, older_than)
    classifier = Classifier.new(rows, uid: ctx.uid, self_pid: ctx.self_pid, older_than: older_than,
                                      dir_exists: ctx.dir_exists)
    classifier.findings(ctx.table.cwds(classifier.cwd_pids))
  end

  def main(argv, ctx = default_context)
    command, *args = argv
    return status(ctx) if command == "status"
    return supervise(ctx, args) if command == "run"

    opts = options(args)
    raise OptionParser::InvalidArgument, opts[:rest].join(" ") if opts[:rest].any?

    extra = opts.keys - [:rest, :classes] - FLAGS.fetch(command, [])
    extra << :kill if opts[:classes].any? && !FLAGS.fetch(command, []).include?(:kill)
    raise ArgumentError, "#{command} takes no --#{extra.first.to_s.tr('_', '-')}" if extra.any?

    case command
    when "report" then report(ctx, opts)
    when "reap" then reap(ctx, opts)
    when "govern" then govern(ctx, opts)
    when "log" then log(ctx, opts)
    else raise OptionParser::InvalidArgument, command.to_s
    end
  rescue OptionParser::ParseError, ArgumentError => e
    warn "machine: #{e.message}\n#{USAGE}"
    2
  end

  # The status line, nil when clean or when the table cannot be read (said on
  # stderr: the SessionStart hook drops it, a scheduled job logs it). `except`:
  # pids just killed, which `ps` may still list for a moment.
  def current_status(ctx, except: [])
    found = findings_of(ctx, ctx.table.rows, nil).reject { |f| except.include?(f.row.pid) }
    status_line(found, load: ctx.load.call, cores: ctx.cores)
  rescue StandardError => e
    warn "machine: status: #{e.message}"
    nil
  end

  def status(ctx)
    line = current_status(ctx)
    ctx.out.puts(line) if line
    0
  end

  def report(ctx, opts)
    found = findings_of(ctx, ctx.table.rows, opts[:older_than])
    if opts[:json]
      ctx.out.puts(JSON.pretty_generate(found.map do |f|
        { "class" => f.klass, "auto" => f.auto?, "pid" => f.row.pid, "ppid" => f.row.ppid,
          "age_seconds" => f.row.age, "cwd" => f.cwd, "command" => f.row.command }
      end))
    elsif found.empty?
      ctx.out.puts("nothing to reap")
    else
      found.each do |f|
        ctx.out.puts(format("%-15s %7d %4s  %s  %s", f.klass, f.row.pid, age(f.row.age), f.cwd || "-",
                            truncate(f.row.command)))
      end
    end
    0
  end

  def reap(ctx, opts)
    unknown = opts[:classes] - CLASSES.keys
    raise ArgumentError, "unknown class: #{unknown.join(', ')} (classes: #{CLASSES.keys.join(', ')})" if unknown.any?
    raise ArgumentError, "reap needs --auto or --kill CLASS" unless opts[:auto] || opts[:classes].any?
    raise ArgumentError, "reap takes --auto or --kill CLASS, not both" if opts[:auto] && opts[:classes].any?

    rows = ctx.table.rows
    targets = Reaper.select(findings_of(ctx, rows, opts[:older_than]), auto: opts[:auto], classes: opts[:classes])
    killed = Reaper.new(rows: rows, self_pid: ctx.self_pid, uid: ctx.uid, signals: ctx.signals, out: ctx.out)
                   .reap(targets, dry_run: opts[:dry_run])
    if opts[:notify] && !opts[:dry_run]
      message = notification(killed.size, current_status(ctx, except: killed))
      notify(ctx, message) if message
    end
    0
  end

  # `run`: what follows `--` is the command, verbatim.
  def supervise(ctx, args)
    split = args.index("--")
    own = split ? args[0...split] : args
    argv = split ? args[(split + 1)..-1] : []
    opts = {}
    rest = OptionParser.new do |o|
      o.on("--timeout DUR") { |v| opts[:timeout] = duration(v) }
      o.on("--max-mem SIZE") { |v| opts[:max_mem] = size(v) }
    end.parse(own)
    raise OptionParser::InvalidArgument, rest.join(" ") if rest.any?
    raise ArgumentError, "run needs a command after --" if argv.empty?

    timeout = opts.fetch(:timeout, RUN_TIMEOUT)
    Supervisor.new(argv, signals: ctx.signals, err: $stderr, timeout: timeout.positive? ? timeout : nil,
                         max_mem: opts[:max_mem], rss: ->(pgid) { group_rss(ctx.platform, ctx.runner, pgid) }).call
  end

  def log(ctx, opts)
    if opts[:show]
      raise ArgumentError, "log --show takes no --#{(opts.keys & %i[cpu keep]).first}" if (opts.keys & %i[cpu keep]).any?

      since = opts.fetch(:since, LOG_SINCE)
      ctx.out.puts(log_summary(read_log(ctx.log_dir, ctx.now - since), age(since)))
      return 0
    end
    raise ArgumentError, "log takes --since only with --show" if opts[:since]

    limit = opts.fetch(:cpu, LOG_CPU)
    keep = opts.fetch(:keep, LOG_KEEP_MB)
    raise ArgumentError, "--cpu is a percentage from 0 to 100" unless limit.between?(0, 100)
    raise ArgumentError, "--keep is a size in MB, at least 1" if keep < 1

    sampler = Sampler.new(platform: ctx.platform, runner: ctx.runner, read_file: ctx.read_file, sleeper: ctx.sleeper,
                          cores: ctx.cores)
    sample = sampler.call
    return 0 unless sample.busy?(limit)

    sample.procs.reject! { |p| p[:pid] == ctx.self_pid }
    cwds = begin
      ctx.table.cwds(sample.top.map { |p| p[:pid] })
    rescue StandardError
      {}
    end
    append_log(ctx.log_dir, log_entry(sample, cwds, ctx.now), keep)
    0
  end

  def govern(ctx, opts)
    Governor.new(rows: ctx.table.rows, uid: ctx.uid, self_pid: ctx.self_pid, patterns: govern_patterns(ctx.config_dir),
                 exempt: govern_exempt(ctx.config_dir), platform: ctx.platform, runner: ctx.runner,
                 state_path: File.join(ctx.state_dir, "governed.json"), now: ctx.now, out: ctx.out)
            .govern(dry_run: opts[:dry_run])
    0
  end
end

if $PROGRAM_NAME == __FILE__
  Process.setproctitle("machine #{ARGV.first}")
  exit(Machine.main(ARGV))
end
