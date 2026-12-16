# frozen_string_literal: true

# ruby test/machine_test.rb — the machine:reap script against a fixed process
# table. No real process is read, signalled or demoted. Stdlib only, like the
# script.
require "minitest/autorun"
require "fileutils"
require "json"
require "stringio"
require "tmpdir"
require_relative "../plugins/machine/skills/reap/machine"

class MachineTest < Minitest::Test
  UID = 501
  SELF = 900
  SNAP = "/bin/zsh -c source /Users/me/.claude/shell-snapshots/snapshot-zsh-17-abc.sh 2>/dev/null || true && " \
         "setopt NO_EXTENDED_GLOB 2>/dev/null || true && eval '%s' < /dev/null && pwd -P >| /tmp/claude-1-cwd"
  SCRATCH = "/private/tmp/claude-501/-Users-me-repo/abc/scratchpad"
  WORKTREE = "/Users/me/repo/.claude/worktrees/follow-3"
  GONE = "/Users/me/repo/.claude/worktrees/removed"

  # pid ppid pgid uid etime tdev command — `ps -axww -o pid=,ppid=,pgid=,uid=,etime=,tdev=,command=` on macOS.
  PS = <<~PS
    1     0     1     0 12-00:58:29   ?? /sbin/launchd
    100   1   100   501 05-00:00:00   ?? /System/Library/CoreServices/Finder.app/Contents/MacOS/Finder
    101   1    50   501 05-00:00:00   ?? ruby busy_loop.rb
    60    1    50   501 05-00:00:00   ?? ruby unrelated_daemon.rb
    102   1   102   501       30:00   ?? ruby young.rb
    103   1   103   501    03:00:00   ?? puma 6.4 (tcp://0.0.0.0:3000)
    104   1   104   502 05-00:00:00   ?? ruby someone_elses.rb
    105   1   105   501    02:00:00   ?? node node_modules/.bin/vite
    106   1   106   501 05-00:00:00   ?? /opt/homebrew/bin/tmux new -s work
    200  46   200   501 01-00:00:00   ?? #{format(SNAP, 'until gh pr checks 5 | grep -q pass; do sleep 15; done')}
    201 200   200   501       00:05   ?? sleep 15
    202  46   202   501 01-00:00:00   ?? #{format(SNAP, 'bundle exec rspec spec/models')}
    203  46   203   501    02:00:00   ?? #{format(SNAP, 'while true; do sleep 60; done')}
    204 403   204   501 01-00:00:00   ?? #{format(SNAP, 'until curl -sf localhost:3000/up; do sleep 30; done')}
    300 202   202   501 01-00:00:00   ?? ruby bin/rspec spec/models
    400   1   400   501 02-00:00:00   ?? /Users/me/.local/bin/claude -p summarize
    410   1   410   501 02-00:00:00   ?? /Applications/Claude.app/Contents/MacOS/Claude
    401 410   401   501 02-00:00:00   ?? /Users/me/Library/Application Support/Claude/claude-code/2.1.0/claude --output-format stream-json
    402 700   402   501 03-00:00:00 16/3 /Users/me/.local/bin/claude --resume
    403 700   403   501 01-00:00:00 16/4 /Users/me/.local/bin/claude
    500 403   500   501    00:10:00   ?? /Users/me/.cache/ms-playwright/chromium_headless_shell-1/chrome-headless-shell --headless
    405 700   405   501    03:00:00 16/5 tail -f log/rspec.log
    406 600   406   501    03:00:00   ?? /Users/me/.local/bin/claude -p fix the rspec failures
    501   1   501   502    00:10:00   ?? python -m pytest
    600   1   600   501 03-00:00:00   ?? /Applications/Ghostty.app/Contents/MacOS/ghostty
    700 600   700   501 03-00:00:00 16/2 -/opt/homebrew/bin/fish
    800 700   800   501 03-00:00:00 16/2 /Users/me/.local/bin/claude --dangerously-skip-permissions
    899 800   899   501    07:00:00   ?? #{format(SNAP, 'until false; do sleep 15; done')}
    900 899   899   501       00:01   ?? ruby machine.rb report
  PS

  CWDS = {
    100 => SCRATCH, 101 => SCRATCH, 60 => "/", 102 => SCRATCH, 103 => "/Users/me/app", 104 => SCRATCH,
    105 => WORKTREE, 106 => WORKTREE, 300 => GONE, 405 => GONE, 406 => GONE, 400 => "/Users/me/app", 500 => "/Users/me/app", 501 => SCRATCH
  }.freeze

  NOW = Time.utc(2026, 10, 26, 12, 0, 0)

  def rows(text = PS)
    Machine.parse_ps(text)
  end

  def classifier(older_than: nil, text: PS)
    Machine::Classifier.new(rows(text), uid: UID, self_pid: SELF, older_than: older_than,
                                        dir_exists: ->(path) { path != GONE })
  end

  def findings(**opts)
    c = classifier(**opts)
    c.findings(CWDS.select { |pid, _| c.cwd_pids.include?(pid) })
  end

  def classes(found)
    found.map { |f| [f.row.pid, f.klass] }.sort
  end

  # --- reading the table ----------------------------------------------------

  def test_etime_reads_every_ps_shape
    assert_equal 5, Machine.parse_etime("00:05")
    assert_equal 1800, Machine.parse_etime("30:00")
    assert_equal 3 * 3600, Machine.parse_etime("03:00:00")
    assert_equal 2 * 86_400 + 3661, Machine.parse_etime("02-01:01:01")
  end

  def test_a_row_keeps_a_command_with_spaces_and_knows_whether_it_has_a_terminal
    row = rows.find { |r| r.pid == 401 }
    assert_equal 410, row.ppid
    assert_equal 2 * 86_400, row.age
    assert_match(/Application Support.*stream-json\z/, row.command)
    refute row.tty?
    assert rows.find { |r| r.pid == 402 }.tty?
  end

  def test_the_table_reads_ps_and_lsof_on_macos
    calls = []
    runner = lambda do |*argv|
      calls << argv
      argv.first == "ps" ? PS : "p101\nfcwd\nn#{SCRATCH}\np105\nfcwd\nn#{WORKTREE}\n"
    end
    table = Machine::ProcessTable.new(platform: :macos, runner: runner)
    assert_equal PS.lines.size, table.rows.size
    assert_equal({ 101 => SCRATCH, 105 => WORKTREE }, table.cwds([101, 105]))
    assert_equal ["ps", "-axww", "-o", "pid=,ppid=,pgid=,uid=,etime=,tdev=,command="], calls[0]
    assert_equal ["lsof", "-a", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", "-p", "101,105"], calls[1]
    assert_equal({}, table.cwds([]))
    assert_equal 2, calls.size
  end

  def test_the_table_reads_proc_on_linux_and_marks_a_deleted_directory
    links = { 7 => "/home/me/app", 8 => "/home/me/repo/.claude/worktrees/x (deleted)" }
    table = Machine::ProcessTable.new(platform: :linux, runner: ->(*_argv) { "" },
                                      readlink: ->(pid) { links.fetch(pid) { raise Errno::ENOENT } })
    assert_equal({ 7 => "/home/me/app", 8 => "/home/me/repo/.claude/worktrees/x" }, table.cwds([7, 8, 9]))
  end

  def test_linux_asks_ps_for_the_tty_column
    calls = []
    Machine::ProcessTable.new(platform: :linux, runner: ->(*argv) { calls << argv && "" }).rows
    assert_equal ["ps", "-e", "-ww", "-o", "pid=,ppid=,pgid=,uid=,etime=,tty=,command="], calls[0]
  end

  # --- classifying ----------------------------------------------------------

  def test_every_row_gets_its_class
    assert_equal [
      [101, "orphan"], [105, "orphan"], [200, "stale-wait"], [204, "stale-wait"], [300, "gone-worktree"],
      [400, "headless-claude"], [402, "idle-session"]
    ], classes(findings)
  end

  def test_the_ancestor_chain_other_users_and_system_daemons_are_never_selected
    found = findings(older_than: 0).map { |f| f.row.pid }
    # 899 is a seven-hour wait loop and 800 a three-day session: both are this process's ancestors.
    [1, 100, 104, 501, 600, 700, 800, 899, SELF].each { |pid| refute_includes found, pid }
  end

  def test_only_candidates_that_need_a_working_directory_are_looked_up
    pids = classifier.cwd_pids
    # Orphan candidates (ppid 1, not a system daemon, old enough) and runners.
    assert_includes pids, 101
    assert_includes pids, 300
    assert_includes pids, 500
    [100, 102, 104, 410, 600, 800, 899].each { |pid| refute_includes pids, pid }
  end

  def test_older_than_replaces_every_age_threshold
    found = classes(findings(older_than: 0))
    assert_includes found, [102, "orphan"]
    assert_includes found, [203, "stale-wait"]
    assert_includes found, [403, "idle-session"]
  end

  def test_a_wait_loop_is_judged_by_what_it_evals_not_by_its_preamble
    found = classes(findings(older_than: 0))
    refute_includes found, [202, "stale-wait"]
  end

  def test_a_headless_claude_under_a_live_app_is_left_alone
    refute_includes findings.map { |f| f.row.pid }, 401
  end

  def test_on_linux_an_orphan_reparented_to_the_session_subreaper_counts
    text = <<~PS
      1     0     1     0 12-00:00:00 ?     /sbin/init
      700   1   700   501 12-00:00:00 ?     /usr/lib/systemd/systemd --user
      710 700   710   501 05-00:00:00 ?     ruby busy_loop.rb
      720 700   720   501 05-00:00:00 ?     /usr/lib/systemd/systemd-tmpfiles --user
    PS
    c = classifier(text: text)
    assert_equal [710], c.cwd_pids
    assert_equal [[710, "orphan"]], classes(c.findings(710 => "/tmp/claude-501/x", 720 => "/tmp/claude-501/x"))
  end

  # Bundles and ~/Library are system or app locations only for the executable
  # itself, and never for a runner or a claude CLI.
  def test_a_runner_or_claude_under_library_or_in_a_bundle_is_not_a_system_daemon
    text = <<~PS
      1     0     1     0 12-00:00:00   ?? /sbin/launchd
      710   1   710   501 05-00:00:00   ?? /Users/me/Library/Caches/ms-playwright/chromium_headless_shell-1/chrome-mac/headless_shell --headless
      711   1   711   501 05-00:00:00   ?? /Users/me/Library/Caches/ms-playwright/chromium-1/Chromium.app/Contents/MacOS/Chromium --headless
      712   1   712   501 05-00:00:00   ?? /Users/me/Library/Application Support/Claude/claude-code/2.1.0/claude -p x
      713   1   713   501 05-00:00:00   ?? ruby x.rb --browser /Applications/X.app/Contents/MacOS/X
      714   1   714   501 05-00:00:00   ?? /Users/me/Library/Helpers/sync-agent
    PS
    c = classifier(text: text)
    assert_equal [710, 711, 712, 713], c.cwd_pids
    found = classes(c.findings(710 => GONE, 711 => SCRATCH, 712 => "/Users/me", 713 => SCRATCH, 714 => SCRATCH))
    assert_equal [[710, "orphan"], [711, "orphan"], [712, "headless-claude"], [713, "orphan"]], found
  end

  # macOS's own python3 runs from inside Xcode's bundles: an interpreter is
  # judged by its script's working directory, not by where it is installed.
  def test_an_interpreter_inside_a_bundle_is_not_a_system_daemon
    py = "/Applications/Xcode.app/Contents/Developer/Library/Frameworks/Python3.framework/Versions/3.9/Resources/" \
         "Python.app/Contents/MacOS/Python script.py"
    text = "1 0 1 0 12-00:00:00 ?? /sbin/launchd\n730 1 730 501 05-00:00:00 ?? #{py}\n" \
           "731 1 731 501 05-00:00:00 ?? /usr/libexec/ruby-helper\n"
    c = classifier(text: text)
    assert_equal [730], c.cwd_pids
    assert_equal [[730, "orphan"]], classes(c.findings(730 => SCRATCH))
  end

  # A launchd job may run without TMPDIR: the system's per-user temp dir stands in.
  def test_tmp_roots_without_tmpdir_use_the_system_temp_dir
    assert_equal ["/tmp", "/private/tmp", "/var/folders/x/T", "/private/var/folders/x/T"],
                 Machine.tmp_roots(nil, "/var/folders/x/T/")
    assert_equal ["/tmp", "/private/tmp"], Machine.tmp_roots(nil, "/tmp")
  end

  def test_a_checkout_named_like_a_scratchpad_is_not_one
    text = "1 0 1 0 12-00:00:00 ?? /sbin/launchd\n720 1 720 501 05-00:00:00 ?? ruby x.rb\n"
    c = classifier(text: text)
    assert_empty c.findings(720 => "/Users/me/Code/claude-501/app")
    assert_empty c.findings(720 => "/private/tmp/claude-502/x")
    refute_empty c.findings(720 => "/tmp/claude-501/x")
  end

  # --- reaping --------------------------------------------------------------

  class FakeSignals
    attr_reader :sent

    def initialize(survivors)
      @sent = []
      @survivors = survivors
    end

    def kill(signal, target)
      @sent << [signal, target]
    end

    def alive?(pid)
      @survivors.include?(pid)
    end
  end

  def reaper(signals, out)
    clock = [0.0]
    Machine::Reaper.new(rows: rows, self_pid: SELF, uid: UID, signals: signals, out: out,
                        clock: -> { clock[0] }, sleeper: ->(s) { clock[0] += s })
  end

  def test_auto_kills_only_orphans_and_stale_waits
    selected = Machine::Reaper.select(findings, auto: true)
    assert_equal [101, 105, 200, 204], selected.map { |f| f.row.pid }.sort
  end

  # The issue settled stale-wait as auto: a six-hour wait loop under a live
  # (often idle) session is exactly the case it was written for.
  def test_a_stale_wait_is_auto_whether_or_not_its_session_is_alive
    assert findings.find { |f| f.row.pid == 204 }.auto?
    assert findings.find { |f| f.row.pid == 200 }.auto?
  end

  def test_a_session_manager_started_from_a_worktree_is_not_an_orphan
    refute_includes findings(older_than: 0).map { |f| f.row.pid }, 106
  end

  # Runner patterns match the command being run, not words in its arguments.
  def test_a_runner_word_in_an_argument_is_not_a_runner
    pids = findings(older_than: 0).map { |f| f.row.pid }
    refute_includes pids, 405
    refute_includes pids, 406
    runner = Machine.matcher(Machine::RUNNER_PATTERNS)
    [
      "bundle exec rspec spec/models", "ruby /Users/me/.gem/bin/rspec", "env RAILS_ENV=test bin/rails test",
      "python3 -m pytest -q", "node --max-old-space-size=4096 node_modules/.bin/jest", "npx playwright test",
      "go test ./...", "/x/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing --headless",
      "puma 6.4 (tcp://0.0.0.0:3000)", "sh -c 'bundle exec rspec'",
      "node /r/node_modules/playwright/lib/common/process.js", "node /r/node_modules/@playwright/test/cli.js test",
      "node /r/node_modules/jest/bin/jest.js", "node /r/node_modules/vite/bin/vite.js"
    ].each { |cmd| assert runner.match?(cmd), cmd }
    ["tail -f log/rspec.log", "/Users/me/rspec/tool --x", "node /r/node_modules/@playwright/mcp/cli.js",
     "ruby /Users/me/Code/jest/script.rb", "claude -p fix the rspec failures", "vim spec/rspec_helper.rb", "grep -r jest .",
     "#{format(SNAP, 'bundle exec rspec')}"].each { |cmd| refute runner.match?(cmd), cmd }
  end

  def test_a_headless_claude_under_a_shell_in_a_code_directory_is_still_reported
    text = <<~PS
      1     0     1     0 12-00:00:00   ?? /sbin/launchd
      740   1   740   501 05-00:00:00   ?? /bin/zsh /Users/me/Code
      741 740   741   501 05-00:00:00   ?? /Users/me/.local/bin/claude -p x
      750   1   750   501 05-00:00:00   ?? /usr/share/code/code --type=renderer
      751 750   751   501 05-00:00:00   ?? /Users/me/.local/bin/claude -p y
    PS
    assert_equal [[741, "headless-claude"]], classes(classifier(text: text).findings({}))
  end

  def test_kill_selects_the_named_classes
    selected = Machine::Reaper.select(findings, classes: %w[idle-session gone-worktree])
    assert_equal [300, 402], selected.map { |f| f.row.pid }.sort
  end

  def test_term_goes_to_the_group_when_the_group_is_all_targets_and_kill_follows_for_survivors
    signals = FakeSignals.new([101, -200])
    out = StringIO.new
    reaper(signals, out).reap(Machine::Reaper.select(findings, auto: true))
    # 101 shares group 50 with an unrelated live process: only the pid. 105
    # leads a group of its own; 200's group holds only its own child, and a
    # member of a group that outlives TERM gets KILL too.
    assert_equal [["TERM", 101], ["TERM", -105], ["TERM", -200], ["TERM", -204], ["KILL", 101], ["KILL", -200]], signals.sent
    assert_match(/killed orphan 101 .*KILL/, out.string)
    assert_match(/killed stale-wait 200 /, out.string)
  end

  def test_dry_run_signals_nothing_and_names_each_target
    signals = FakeSignals.new([])
    out = StringIO.new
    reaper(signals, out).reap(Machine::Reaper.select(findings, auto: true), dry_run: true)
    assert_empty signals.sent
    assert_equal 4, out.string.lines.grep(/\Awould kill /).size
  end

  def test_an_already_gone_target_is_not_an_error
    signals = FakeSignals.new([])
    def signals.kill(_signal, _target)
      raise Errno::ESRCH
    end
    out = StringIO.new
    reaper(signals, out).reap(Machine::Reaper.select(findings, auto: true))
    assert_match(/already gone/, out.string)
  end

  # --- governing ------------------------------------------------------------

  def governor(platform:, state:, calls:, now: NOW)
    later = rows.each { |r| r.age += (now - NOW).to_i }
    Machine::Governor.new(rows: later, uid: UID, self_pid: SELF, patterns: Machine::GOVERN_PATTERNS,
                          platform: platform, runner: ->(*argv) { calls << argv && "" },
                          state_path: state, now: now, out: StringIO.new)
  end

  def test_govern_demotes_each_test_process_once_on_macos
    Dir.mktmpdir do |dir|
      state = File.join(dir, "machine", "governed.json")
      calls = []
      governor(platform: :macos, state: state, calls: calls).govern
      assert_equal [300, 500].map { |pid| ["taskpolicy", "-b", "-p", pid.to_s] }, calls
      calls.clear
      governor(platform: :macos, state: state, calls: calls, now: NOW + 60).govern
      assert_empty calls
    end
  end

  def test_govern_uses_renice_and_ionice_on_linux
    Dir.mktmpdir do |dir|
      calls = []
      governor(platform: :linux, state: File.join(dir, "g.json"), calls: calls).govern
      assert_equal [%w[renice -n 10 -p 300], %w[ionice -c3 -p 300]], calls.first(2)
      assert_equal 4, calls.size
    end
  end

  # Without ionice (a container) renice still counts: it never runs twice.
  def test_govern_on_linux_records_a_pid_when_only_ionice_fails
    Dir.mktmpdir do |dir|
      state = File.join(dir, "g.json")
      calls = []
      runner = ->(*argv) { calls << argv && (argv.first == "ionice" ? nil : "") }
      2.times do
        Machine::Governor.new(rows: rows, uid: UID, self_pid: SELF, patterns: Machine::GOVERN_PATTERNS,
                              platform: :linux, runner: runner, state_path: state, now: NOW, out: StringIO.new).govern
      end
      assert_equal 2, calls.count { |argv| argv.first == "renice" }
    end
  end

  def test_govern_forgets_dead_pids_and_redemotes_a_reused_one
    Dir.mktmpdir do |dir|
      state = File.join(dir, "g.json")
      started = (NOW - 86_400).to_i
      File.write(state, JSON.generate("999" => 1, "202" => started, "300" => started, "500" => 1))
      calls = []
      governor(platform: :macos, state: state, calls: calls).govern
      assert_equal [%w[taskpolicy -b -p 500]], calls
      assert_equal %w[202 300 500], JSON.parse(File.read(state)).keys.sort
    end
  end

  def test_govern_dry_run_runs_and_writes_nothing
    Dir.mktmpdir do |dir|
      state = File.join(dir, "g.json")
      calls = []
      out = StringIO.new
      Machine::Governor.new(rows: rows, uid: UID, self_pid: SELF, patterns: Machine::GOVERN_PATTERNS,
                            platform: :macos, runner: ->(*argv) { calls << argv && "" },
                            state_path: state, now: NOW, out: out).govern(dry_run: true)
      assert_empty calls
      refute File.exist?(state)
      assert_equal 2, out.string.lines.grep(/\Awould demote /).size
    end
  end

  def test_govern_skips_other_users_and_its_own_ancestors
    text = PS.sub("until false; do sleep 15; done", "bundle exec rspec")
    calls = []
    Dir.mktmpdir do |dir|
      Machine::Governor.new(rows: rows(text), uid: UID, self_pid: SELF, patterns: Machine::GOVERN_PATTERNS,
                            platform: :macos, runner: ->(*argv) { calls << argv && "" },
                            state_path: File.join(dir, "g.json"), now: NOW, out: StringIO.new).govern
    end
    pids = calls.map(&:last)
    refute_includes pids, "899"
    refute_includes pids, "501"
  end

  def exempt_governor(text: PS, exempt: [], state:, out: StringIO.new, calls: [])
    Machine::Governor.new(rows: rows(text), uid: UID, self_pid: SELF, patterns: Machine::GOVERN_PATTERNS,
                          exempt: exempt, platform: :macos, runner: ->(*argv) { calls << argv && "" },
                          state_path: state, now: NOW, out: out)
  end

  def test_govern_leaves_a_process_matching_govern_exempt_alone
    Dir.mktmpdir do |dir|
      state = File.join(dir, "g.json")
      calls = []
      out = StringIO.new
      exempt_governor(exempt: ["chrome-headless-shell"], state: state, calls: calls, out: out).govern
      assert_equal [%w[taskpolicy -b -p 300]], calls
      assert_equal %w[300], JSON.parse(File.read(state)).keys
      refute_match(/exempt/, out.string)
    end
  end

  def test_govern_dry_run_names_each_exempt_process
    Dir.mktmpdir do |dir|
      out = StringIO.new
      exempt_governor(exempt: ["rspec spec/models"], state: File.join(dir, "g.json"), out: out).govern(dry_run: true)
      lines = out.string.lines.map(&:chomp)
      assert_equal ["exempt 300 ruby bin/rspec spec/models"], lines.grep(/\Aexempt /)
      assert_equal 1, lines.grep(/\Awould demote 500 /).size
      assert_equal 2, lines.size
    end
  end

  def test_an_exempt_pattern_matches_where_the_command_runs_it_not_an_argument
    Dir.mktmpdir do |dir|
      calls = []
      exempt_governor(exempt: ["models"], state: File.join(dir, "g.json"), calls: calls).govern
      assert_equal [300, 500].map { |pid| ["taskpolicy", "-b", "-p", pid.to_s] }, calls
    end
  end

  def test_the_normal_qos_word_on_a_command_line_exempts_it_wherever_it_stands
    late = "ruby bin/rspec spec/a spec/b spec/c spec/d spec/e spec/f spec/g --machine-normal-qos"
    text = PS.sub("ruby bin/rspec spec/models", late)
             .sub("chrome-headless-shell --headless", "chrome-headless-shell --headless --machine-normal-qos-x")
    Dir.mktmpdir do |dir|
      calls = []
      out = StringIO.new
      exempt_governor(text: text, state: File.join(dir, "g.json"), calls: calls, out: out).govern(dry_run: true)
      assert_equal 1, out.string.lines.grep(/\Aexempt 300 /).size
      assert_equal 1, out.string.lines.grep(/\Awould demote 500 /).size
      exempt_governor(text: text, state: File.join(dir, "g.json"), calls: calls).govern
      assert_equal [%w[taskpolicy -b -p 500]], calls
    end
  end

  def test_an_exempt_process_already_recorded_is_not_demoted_again_or_kept
    Dir.mktmpdir do |dir|
      state = File.join(dir, "g.json")
      File.write(state, JSON.generate("300" => (NOW - 86_400).to_i))
      text = PS.sub("ruby bin/rspec spec/models", "ruby bin/rspec spec/models --machine-normal-qos")
      calls = []
      exempt_governor(text: text, state: state, calls: calls).govern
      assert_equal [%w[taskpolicy -b -p 500]], calls
      assert_equal %w[500], JSON.parse(File.read(state)).keys
    end
  end

  # lsof exits 1 when one of the pids it was given has exited, and still
  # prints the others.
  def test_capture_keeps_the_output_of_a_command_that_fails
    assert_equal "p1\n", Machine.capture("sh", "-c", "echo p1; exit 1")
    assert_equal "", Machine.capture("/nonexistent/command")
  end

  def test_a_zombie_is_not_alive
    stat = { %w[ps -o stat= -p 123] => "Z+\n", %w[ps -o stat= -p 124] => "S\n",
             %w[ps -axo pgid=,stat=] => "  50 Z\n  51 S\n  50 Z+\n" }
    signals = Machine::Signals.new(probe: ->(_target) { 1 }, runner: ->(*argv) { stat.fetch(argv) }, platform: :macos)
    refute signals.alive?(123)
    assert signals.alive?(124)
    refute signals.alive?(-50)
    assert signals.alive?(-51)
    linux = Machine::Signals.new(probe: ->(_target) { 1 }, platform: :linux,
                                 runner: ->(*argv) { argv == %w[ps -e -o pgid=,stat=] ? "51 S\n" : "" })
    assert linux.alive?(-51)
    gone = Machine::Signals.new(probe: ->(_target) { raise Errno::ESRCH }, runner: ->(*_argv) { raise "unused" })
    refute gone.alive?(123)
  end

  # --- runaway ----------------------------------------------------------------

  # An agent session (10) whose Bash tool call (11) started read-only tools.
  RUNAWAY_PS = <<~PS
    10     1    10   501 06-00:00:00 16/1 /Users/me/.local/bin/claude --dangerously-skip-permissions
    11    10    11   501    06:00:00   ?? #{format(SNAP, 'grep -rn PATTERN -- bin config .claude')}
    12    11    11   501    06:00:00   ?? grep -rn PATTERN -- bin config .claude
    13    11    11   501       29:59   ?? grep -rn PATTERN -- bin
    14    11    11   501       40:00   ?? find . -name '*.log' -delete
    15    11    11   501       40:00   ?? find / -name '*.log'
    16    11    11   501       40:00   ?? ruby script.rb grep
    17     1    17   501    02:00:00   ?? grep -rn PATTERN /
    18    11    11   501       40:00   ?? /usr/bin/ls -laR /
    19    11    11   501       40:00   ?? ls -la /
    20    11    11   501       40:00   ?? sort -o out.txt in.txt
    21    11    11   501       40:00   ?? sort -u in.txt
    22    11    11   501       40:00   ?? find . -type f -exec rm {} ;
    23    11    11   501       40:00   ?? /opt/homebrew/bin/rg -n PATTERN
    24    11    11   501       40:00   ?? tail -f log/test.log
    25    11    11   501    02:00:00   ?? wc -l big.txt
    26    25    11   501    02:00:00   ?? ruby machine.rb report
    27    11    27   502    02:00:00   ?? grep -rn PATTERN /
    28     1    28   501    02:00:00   ?? grep --help-me-not
  PS

  def runaways(text = RUNAWAY_PS, self_pid: 900, older_than: nil)
    c = Machine::Classifier.new(Machine.parse_ps(text), uid: UID, self_pid: self_pid, older_than: older_than,
                                                        dir_exists: ->(_path) { true })
    c.findings({}).select { |f| f.klass == "runaway" }.map { |f| f.row.pid }.sort
  end

  def test_a_runaway_is_a_read_only_tool_under_claude_older_than_half_an_hour
    # 12 grep; 15 find without a writing flag; 18 ls -R; 20/21: sort -o writes, sort -u reads; 23 rg; 25 wc
    assert_equal [12, 15, 18, 21, 23, 25], runaways
  end

  def test_a_runaway_is_auto
    assert_equal 1800, Machine::CLASSES.fetch("runaway")[0]
    assert_includes Machine::AUTO, "runaway"
    found = Machine::Classifier.new(Machine.parse_ps(RUNAWAY_PS), uid: UID, self_pid: 900).findings({})
    assert found.select { |f| f.klass == "runaway" }.all?(&:auto?)
  end

  def test_a_runaway_is_never_a_writer_a_younger_process_another_users_or_one_without_a_claude_parent
    found = runaways
    refute_includes found, 13 # 29 min 59 s
    refute_includes found, 14 # find -delete
    refute_includes found, 16 # an interpreter running a script that names grep
    refute_includes found, 17 # parent is PID 1: no session above it
    refute_includes found, 19 # ls without -R
    refute_includes found, 20 # sort -o
    refute_includes found, 22 # find -exec
    refute_includes found, 24 # tail -f is not a one-shot tool
    refute_includes found, 27 # another user's
    refute_includes found, 28
  end

  def test_a_runaway_never_matches_the_callers_ancestors
    # 26 is this process: its parent wc (25) is a read-only tool under claude, but an ancestor.
    refute_includes runaways(self_pid: 26), 25
    assert_includes runaways(self_pid: 900), 25
  end

  def test_older_than_moves_the_runaway_threshold
    assert_includes runaways(older_than: 0), 13
  end

  def test_read_only_tool_judges_find_ls_and_sort_by_their_arguments
    assert Machine.read_only_tool?("/usr/bin/grep -r x .")
    assert Machine.read_only_tool?("find . -name x")
    refute Machine.read_only_tool?("find . -name x -execdir rm {} +")
    refute Machine.read_only_tool?("find . -fprint out.txt")
    assert Machine.read_only_tool?("ls --recursive")
    refute Machine.read_only_tool?("ls -l")
    refute Machine.read_only_tool?("sort --output=x y")
    refute Machine.read_only_tool?("")
  end

  def test_status_counts_a_runaway_as_auto_reapable
    c = Machine::Classifier.new(Machine.parse_ps(RUNAWAY_PS), uid: UID, self_pid: 900)
    assert_equal "load 3/12 · 6 auto-reapable, 1 to review · /machine:reap",
                 Machine.status_line(c.findings({}), load: 2.6, cores: 12)
  end

  # --- status ---------------------------------------------------------------

  def test_status_is_silent_when_clean
    assert_nil Machine.status_line([], load: 28.4, cores: 12)
  end

  def test_status_is_one_line_otherwise
    assert_equal "load 28/12 · 4 auto-reapable, 3 to review · /machine:reap",
                 Machine.status_line(findings, load: 28.4, cores: 12)
    auto_only = findings.select(&:auto?)
    assert_equal "load 3/12 · 4 auto-reapable · /machine:reap", Machine.status_line(auto_only, load: 2.6, cores: 12)
  end

  # --- the command line -----------------------------------------------------

  def cli(*argv, clean: false, platform: :macos, config: nil)
    out = StringIO.new
    calls = []
    signals = FakeSignals.new([])
    text = clean ? PS.lines.reject { |l| l =~ /\A(101|102|105|200|203|204|300|400|402|403) / }.join : PS
    table = Struct.new(:rows, :cwd_map) do
      def cwds(pids)
        cwd_map.select { |pid, _| pids.include?(pid) }
      end
    end.new(Machine.parse_ps(text), CWDS)
    Dir.mktmpdir do |dir|
      if config
        FileUtils.mkdir_p(File.join(dir, "machine"))
        File.write(File.join(dir, "machine", "config.json"), JSON.generate(config))
      end
      ctx = Machine::Context.new(table: table, uid: UID, self_pid: SELF, platform: platform, signals: signals,
                                 runner: ->(*call) { calls << call && "" }, state_dir: dir, config_dir: dir, now: NOW,
                                 out: out, load: -> { 28.4 }, cores: 12, dir_exists: ->(path) { path != GONE })
      code = nil
      capture_io { code = Machine.main(argv, ctx) }
      [out.string, code, signals.sent, calls]
    end
  end

  def test_report_prints_one_line_per_finding
    out, code, = cli("report")
    assert_equal 0, code
    assert_equal 7, out.lines.size
    assert_match(/\Aorphan\s+101\s+5d\s+#{Regexp.escape(SCRATCH)}\s+ruby busy_loop\.rb$/, out.lines.first)
  end

  def test_report_json
    out, = cli("report", "--json", "--older-than", "0")
    data = JSON.parse(out)
    row = data.find { |f| f["pid"] == 102 }
    assert_equal({ "class" => "orphan", "auto" => true, "age_seconds" => 1800, "cwd" => SCRATCH }, row.slice("class", "auto", "age_seconds", "cwd"))
  end

  def test_report_on_a_clean_machine
    out, = cli("report", clean: true)
    assert_equal "nothing to reap\n", out
  end

  def test_reap_auto_dry_run_names_the_auto_classes_only
    out, code, sent = cli("reap", "--auto", "--dry-run")
    assert_equal 0, code
    assert_empty sent
    assert_equal %w[101 105 200 204], out.lines.map { |l| l.split[3] }.sort
  end

  def test_reap_kill_takes_class_names
    _out, _code, sent = cli("reap", "--kill", "idle-session", "headless-claude")
    assert_equal [["TERM", -400], ["TERM", -402]], sent
  end

  def test_reap_refuses_an_unknown_class_and_a_missing_mode
    _out, code, sent = cli("reap", "--kill", "everything")
    assert_equal 2, code
    assert_empty sent
    assert_equal 2, cli("reap")[1]
    assert_equal 2, cli("reap", "--auto", "--kill", "orphan")[1]
    assert_empty cli("reap", "--auto", "--kill", "orphan")[2]
  end

  # What is left after the four auto targets are killed: the fixture table is
  # static, so the killed pids are left out by pid rather than gone from `ps`.
  LEFT = "load 28/12 · 3 to review · /machine:reap"

  def test_reap_notify_sends_the_kill_count_and_what_is_left_once
    out, code, _sent, calls = cli("reap", "--auto", "--notify")
    assert_equal 0, code
    assert_equal 4, out.lines.grep(/\Akilled /).size
    assert_equal [["osascript", "-e", "display notification \"killed 4 · #{LEFT}\" with title \"machine:reap\""]], calls
  end

  def test_reap_notify_on_linux_uses_notify_send
    assert_equal [["notify-send", "machine:reap", "killed 4 · #{LEFT}"]],
                 cli("reap", "--auto", "--notify", platform: :linux)[3]
  end

  def test_the_mac_notification_escapes_the_applescript_string
    calls = []
    ctx = Machine::Context.new(platform: :macos, runner: ->(*call) { calls << call && "" })
    Machine.notify(ctx, %q(a "quoted" \ path))
    assert_equal [["osascript", "-e", %q(display notification "a \"quoted\" \\\\ path" with title "machine:reap")]], calls
  end

  def test_reap_notify_is_silent_when_clean_and_in_a_dry_run
    assert_empty cli("reap", "--auto", "--notify", clean: true)[3]
    assert_empty cli("reap", "--auto", "--notify", "--dry-run")[3]
  end

  def test_the_notification_says_nothing_left_when_status_is_clean
    assert_equal "killed 2 · nothing left", Machine.notification(2, nil)
    assert_equal "killed 0 · #{LEFT}", Machine.notification(0, LEFT)
    assert_nil Machine.notification(0, nil)
  end

  def test_a_command_refuses_the_flags_it_does_not_take
    assert_equal 2, cli("govern", "--json")[1]
    assert_equal 2, cli("report", "--dry-run")[1]
    assert_equal 2, cli("report", "--auto")[1]
    assert_equal 2, cli("govern", "--notify")[1]
  end

  def test_status_from_the_command_line
    assert_equal "load 28/12 · 4 auto-reapable, 3 to review · /machine:reap\n", cli("status")[0]
    assert_equal ["", 0], cli("status", clean: true).first(2)
  end

  def test_status_never_fails
    ctx = Machine::Context.new(table: nil, uid: UID, self_pid: SELF, platform: :macos, signals: nil, runner: nil,
                               state_dir: "/nonexistent", config_dir: "/nonexistent", now: NOW, out: StringIO.new,
                               load: -> { raise "boom" }, cores: 12, dir_exists: ->(_) { true })
    _out, err = capture_io { assert_equal 0, Machine.main(["status"], ctx) }
    assert_equal "", ctx.out.string
    assert_match(/\Amachine: status: /, err)
  end

  def test_older_than_accepts_units
    assert_equal 0, Machine.duration("0")
    assert_equal 90, Machine.duration("90")
    assert_equal 1800, Machine.duration("30m")
    assert_equal 6 * 3600, Machine.duration("6h")
    assert_equal 2 * 86_400, Machine.duration("2d")
    assert_raises(ArgumentError) { Machine.duration("soon") }
  end

  def test_govern_patterns_come_from_the_config_file_when_it_sets_them
    Dir.mktmpdir do |dir|
      FileUtils.mkdir_p(File.join(dir, "machine"))
      File.write(File.join(dir, "machine", "config.json"), JSON.generate("govern_patterns" => ["vite"]))
      assert_equal ["vite"], Machine.govern_patterns(dir)
      assert_equal Machine::GOVERN_PATTERNS, Machine.govern_patterns(File.join(dir, "none"))
    end
  end

  def test_govern_exempt_comes_from_the_config_file_and_falls_back_on_its_own
    Dir.mktmpdir do |dir|
      FileUtils.mkdir_p(File.join(dir, "machine"))
      config = File.join(dir, "machine", "config.json")
      File.write(config, JSON.generate("govern_exempt" => ["rspec --tag bench"]))
      assert_equal ["rspec --tag bench"], Machine.govern_exempt(dir)
      assert_equal Machine::GOVERN_PATTERNS, Machine.govern_patterns(dir)
      File.write(config, JSON.generate("govern_patterns" => ["vite"], "govern_exempt" => "rspec"))
      assert_equal [], Machine.govern_exempt(dir)
      assert_equal ["vite"], Machine.govern_patterns(dir)
      File.write(config, "{")
      assert_equal [], Machine.govern_exempt(dir)
      assert_equal [], Machine.govern_exempt(File.join(dir, "none"))
    end
  end

  # The README's examples.
  def test_an_exempt_pattern_needs_its_words_where_the_command_runs_them
    assert Machine.matcher(["rspec --tag bench"]).match?("bundle exec rspec --tag bench")
    refute Machine.matcher(["rspec --tag bench"]).match?("bundle exec rspec spec/x --tag bench")
    refute Machine.matcher(["bench"]).match?("rspec spec/bench")
  end

  def test_a_blank_pattern_matches_nothing
    refute Machine.matcher(["", "  "]).match?("ruby bin/rspec spec/models")
    assert Machine.matcher(["", "rspec"]).match?("ruby bin/rspec spec/models")
  end

  def test_govern_dry_run_from_the_command_line_reads_govern_exempt
    out, code, _, calls = cli("govern", "--dry-run", config: { "govern_exempt" => ["chrome-headless-shell"] })
    assert_equal 0, code
    assert_empty calls
    assert_equal 1, out.lines.grep(/\Aexempt 500 /).size
    assert_equal 1, out.lines.grep(/\Awould demote 300 /).size
    assert_equal 2, out.lines.size
  end
end

# `run` spawns real, short-lived processes: no table, no stubbed signals.
class MachineRunTest < Minitest::Test
  SCRIPT = File.expand_path("../plugins/machine/skills/reap/machine.rb", __dir__)

  def supervise(*argv, **opts)
    err = StringIO.new
    signals = Machine::Signals.new(platform: RUBY_PLATFORM.include?("darwin") ? :macos : :linux)
    code = Machine::Supervisor.new(argv, signals: signals, err: err, grace: 1, **opts).call
    [code, err.string]
  end

  def alive?(pid)
    Process.kill(0, pid)
    true
  rescue Errno::ESRCH
    false
  end

  def read_pid(path)
    20.times do
      text = File.read(path) if File.exist?(path)
      return text.to_i if text && !text.strip.empty?

      sleep 0.1
    end
    flunk "no pid in #{path}"
  end

  def wait_gone(pid)
    30.times do
      return true unless alive?(pid)

      sleep 0.1
    end
    false
  end

  def test_the_exit_code_of_the_command_is_the_exit_code_of_the_run
    assert_equal [0, ""], supervise("true")
    assert_equal [3, ""], supervise("sh", "-c", "exit 3")
  end

  def test_a_signalled_command_exits_128_plus_the_signal
    assert_equal 137, supervise("sh", "-c", "kill -9 $$").first
  end

  def test_a_command_that_cannot_start_exits_127
    code, err = supervise("/nonexistent/machine-run-test")
    assert_equal 127, code
    assert_match(/machine: run: .*nonexistent/, err)
  end

  def test_the_command_runs_in_a_process_group_of_its_own
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pgid")
      supervise("sh", "-c", "ps -o pgid= -p $$ > #{path}")
      refute_equal Process.getpgrp, File.read(path).to_i
    end
  end

  def test_what_the_command_started_dies_with_it
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      code, err = supervise("sh", "-c", "sleep 60 & echo $! > #{path}; exit 4")
      assert_equal 4, code
      assert_match(/killing what it left running/, err)
      assert wait_gone(read_pid(path)), "the grandchild is still running"
    end
  end

  def test_a_grandchild_that_ignores_term_is_killed
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      supervise("sh", "-c", "(trap '' TERM; sleep 60) & echo $! > #{path}; exit 0")
      assert wait_gone(read_pid(path)), "the grandchild survived TERM"
    end
  end

  def test_a_timeout_kills_the_group_and_exits_124
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      started = Time.now
      code, err = supervise("sh", "-c", "sleep 60 & echo $! > #{path}; wait", timeout: 1)
      assert_equal 124, code
      assert_match(/timed out after 1s/, err)
      assert_operator Time.now - started, :<, 10
      assert wait_gone(read_pid(path))
    end
  end

  def test_a_command_that_ends_before_its_timeout_keeps_its_own_code
    assert_equal 0, supervise("true", timeout: 30).first
  end

  def test_over_the_memory_limit_the_group_is_killed_and_exits_125
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      readings = []
      rss = ->(pgid) { readings << pgid && (File.exist?(path) && !File.read(path).strip.empty? ? 3 * 1_048_576 : 0) }
      clock = [0.0]
      real = Machine::RUN_MEM_EVERY
      code, err = supervise("sh", "-c", "sleep 60 & echo $! > #{path}; wait", max_mem: 2 * 1_048_576, rss: rss,
                            clock: -> { clock[0] += real }, sleeper: ->(_s) { sleep 0.05 })
      assert_equal 125, code
      assert_match(/memory limit \(3 MB of 2 MB\)/, err)
      assert_equal 1, readings.uniq.size
      assert wait_gone(read_pid(path))
    end
  end

  def test_under_the_memory_limit_the_command_runs_to_its_end
    clock = [0.0]
    code, = supervise("sh", "-c", "sleep 0.3", max_mem: 10 * 1_048_576, rss: ->(_pgid) { 1_048_576 },
                      clock: -> { clock[0] += 1.0 }, sleeper: ->(_s) { sleep 0.1 })
    assert_equal 0, code
  end

  def test_sizes_and_the_group_rss_reader
    assert_equal 8 * 1024**3, Machine.size("8G")
    assert_equal 512 * 1024**2, Machine.size("512m")
    assert_equal 1536 * 1024**2, Machine.size("1.5GB")
    assert_equal 4096, Machine.size("4096")
    assert_raises(ArgumentError) { Machine.size("lots") }
    ps = "10 100\n10 50\n11 999\n"
    assert_equal 150 * 1024, Machine.group_rss(:macos, ->(*argv) { argv == %w[ps -axo pgid=,rss=] ? ps : "" }, 10)
    assert_equal 0, Machine.group_rss(:linux, ->(*_argv) { nil }, 10)
  end

  def wrapper(*args, **spawn_opts)
    Process.spawn(RbConfig.ruby, "--disable-gems", SCRIPT, "run", *args, **spawn_opts)
  end

  def test_a_term_sent_to_the_wrapper_reaches_the_group_and_the_wrapper_follows
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      pid = wrapper("--", "sh", "-c", "echo $$ > #{path}; exec sleep 60")
      child = read_pid(path)
      title = `ps -o command= -p #{pid}`
      assert_match(/machine run/, title)
      Process.kill("TERM", pid)
      _, status = Process.wait2(pid)
      assert_equal 143, status.exitstatus
      assert wait_gone(child)
    end
  end

  def test_a_hangup_sent_to_the_wrapper_reaches_the_group
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      pid = wrapper("--", "sh", "-c", "echo $$ > #{path}; exec sleep 60")
      child = read_pid(path)
      Process.kill("HUP", pid)
      _, status = Process.wait2(pid)
      assert_equal 129, status.exitstatus
      assert wait_gone(child), "the command outlived a hangup"
    end
  end

  def test_a_command_reading_a_terminal_gets_no_input_instead_of_stopping
    code, = supervise("cat", timeout: 5, tty: -> { true })
    assert_equal 0, code
  end

  def test_a_command_that_cannot_be_executed_exits_126
    code, err = supervise("/etc/hosts")
    assert_equal 126, code
    assert_match(/machine: run: \/etc\/hosts/, err)
  end

  def test_a_memory_limit_under_a_megabyte_reads_in_kilobytes
    Dir.mktmpdir do |dir|
      path = File.join(dir, "pid")
      clock = [0.0]
      _, err = supervise("sh", "-c", "sleep 60 & echo $! > #{path}; wait", max_mem: 100 * 1024,
                         rss: ->(_pgid) { 300 * 1024 }, clock: -> { clock[0] += Machine::RUN_MEM_EVERY },
                         sleeper: ->(_s) { sleep 0.05 })
      assert_match(/memory limit \(300 KB of 100 KB\)/, err)
    end
  end

  def test_the_command_line_takes_a_timeout_and_the_command_after_two_dashes
    pid = wrapper("--timeout", "1", "--", "sleep", "60")
    _, status = Process.wait2(pid)
    assert_equal 124, status.exitstatus
    pid = wrapper("--timeout", "0", "--", "sh", "-c", "exit 7")
    _, status = Process.wait2(pid)
    assert_equal 7, status.exitstatus
  end

  def test_run_without_a_command_or_with_a_bad_option_is_a_usage_error
    ctx = Machine::Context.new(signals: nil, platform: :macos, runner: ->(*_a) { "" })
    [%w[--timeout 5], %w[--timeout soon -- true], %w[--max-mem lots -- true], %w[stray -- true]].each do |args|
      code = nil
      _, err = capture_io { code = Machine.main(["run", *args], ctx) }
      assert_equal 2, code, args.inspect
      assert_match(/usage: machine\.rb/, err)
    end
  end
end

# `log` against fixture output of ps, sysctl, memory_pressure and /proc.
class MachineLogTest < Minitest::Test
  NOW = Time.utc(2026, 12, 17, 12, 0, 0)

  # pid pcpu rss etime command
  PS_BUSY = <<~PS
    10  250.0 3800000 06:00:00 grep -rn PATTERN -- bin config .claude
    11   90.5  500000 01:00:00 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer
    12   10.0   40000    05:00 ruby /app/bin/rails server -p 3000
    13    0.5    1000    00:30 ruby machine.rb log
    14    0.0    1000    00:30 zsh
  PS
  PS_IDLE = "10 1.0 1000 01:00 ruby a.rb\n11 2.0 1000 01:00 ruby b.rb\n"

  MEMORY_OK = "The system has 17179869184 (1048576 pages with a page size of 16384).\nSystem-wide memory free percentage: 62%\n"
  MEMORY_LOW = MEMORY_OK.sub("62%", "7%")

  def macos_runner(ps: PS_BUSY, memory: MEMORY_OK, pressure: "1")
    lambda do |*argv|
      case argv.first
      when "ps" then ps
      when "memory_pressure" then memory
      when "sysctl" then argv.include?("vm.loadavg") ? "{ 5.50 4.00 3.25 }\n" : "#{pressure}\n"
      else ""
      end
    end
  end

  def context(dir, platform: :macos, runner: macos_runner, files: {}, self_pid: 13, cwds: { 10 => "/work/app" })
    table = Struct.new(:map) do
      def cwds(pids)
        map.select { |pid, _| pids.include?(pid) }
      end
    end.new(cwds)
    Machine::Context.new(table: table, uid: 501, self_pid: self_pid, platform: platform, runner: runner, now: NOW,
                         out: StringIO.new, cores: 4, log_dir: dir, sleeper: ->(_s) {},
                         read_file: ->(path) { files.fetch(path) { raise Errno::ENOENT } })
  end

  def log(*argv, **opts)
    Dir.mktmpdir do |dir|
      ctx = context(dir, **opts)
      code = nil
      _, err = capture_io { code = Machine.main(["log", *argv], ctx) }
      path = File.join(dir, "load.jsonl")
      lines = File.exist?(path) ? File.readlines(path).map { |l| JSON.parse(l) } : []
      yield(lines, code, err, dir) if block_given?
      lines
    end
  end

  def test_a_quiet_machine_writes_nothing
    log(runner: macos_runner(ps: PS_IDLE)) do |lines, code, _err, dir|
      assert_equal 0, code
      assert_empty lines
      refute File.exist?(File.join(dir, "load.jsonl"))
    end
  end

  def test_cpu_over_the_limit_writes_one_line_with_the_top_ten_by_cpu
    log do |lines, code|
      assert_equal 0, code
      assert_equal 1, lines.size
      entry = lines.first
      assert_equal "2026-12-17T12:00:00Z", entry["time"]
      assert_equal 87.8, entry["cpu"] # (250 + 90.5 + 10 + 0.5) / 4 cores
      assert_equal 62.0, entry["mem_available_pct"]
      assert_equal 10_158, entry["mem_available_mb"]
      assert_equal "normal", entry["memory_pressure"]
      assert_equal [5.5, 4.0, 3.25], entry["load"]
      assert_equal [10, 11, 12], entry["top"].first(3).map { |p| p["pid"] }
      first = entry["top"].first
      assert_equal 250.0, first["cpu"]
      assert_equal 3_710, first["rss_mb"]
      assert_equal 6 * 3600, first["elapsed_seconds"]
      assert_equal "grep -rn PATTERN -- bin config .claude", first["command"]
      assert_equal "/work/app", first["cwd"]
      assert_nil entry["top"][1]["cwd"]
    end
  end

  def test_the_log_never_lists_itself_and_keeps_ten_processes
    ps = (1..14).map { |i| "#{100 + i} #{10 + i}.0 1000 01:00 ruby p#{i}.rb\n" }.join + "13 99.0 1000 00:01 ruby machine.rb log\n"
    log(runner: macos_runner(ps: ps), self_pid: 13) do |lines|
      pids = lines.first["top"].map { |p| p["pid"] }
      assert_equal 10, pids.size
      refute_includes pids, 13
      assert_equal 114, pids.first
    end
  end

  def test_the_cpu_threshold_is_an_option
    quiet = macos_runner(ps: "10 120.0 1000 01:00 ruby a.rb\n") # 30% of four cores
    assert_empty log(runner: quiet)
    assert_equal 1, log("--cpu", "20", runner: quiet).size
  end

  def test_memory_pressure_or_low_memory_writes_a_line_whatever_the_cpu
    assert_equal "warn", log(runner: macos_runner(ps: PS_IDLE, pressure: "2")).first["memory_pressure"]
    assert_equal "critical", log(runner: macos_runner(ps: PS_IDLE, pressure: "4")).first["memory_pressure"]
    low = log(runner: macos_runner(ps: PS_IDLE, memory: MEMORY_LOW))
    assert_equal 7.0, low.first["mem_available_pct"]
    assert_empty log(runner: macos_runner(ps: PS_IDLE, memory: MEMORY_OK))
  end

  LINUX_PS = "10 5.0 2048 01:00:00 grep -r x /\n"
  STAT1 = "cpu  100 0 100 800 0 0 0 0 0 0\n"
  STAT2 = "cpu  190 0 190 820 0 0 0 0 0 0\n" # +180 busy, +20 idle: 90%

  def test_on_linux_cpu_is_the_change_in_proc_stat_and_memory_comes_from_meminfo
    reads = [STAT1, STAT2]
    slept = []
    files = { "/proc/loadavg" => "1.00 2.00 3.00 1/100 5\n",
              "/proc/meminfo" => "MemTotal: 16000000 kB\nMemFree: 100 kB\nMemAvailable: 1280000 kB\n" }
    reader = ->(path) { path == "/proc/stat" ? reads.shift : files.fetch(path) }
    Dir.mktmpdir do |dir|
      ctx = context(dir, platform: :linux, runner: ->(*_argv) { LINUX_PS })
      ctx.read_file = reader
      ctx.sleeper = ->(s) { slept << s }
      capture_io { assert_equal 0, Machine.main(["log"], ctx) }
      entry = JSON.parse(File.read(File.join(dir, "load.jsonl")))
      assert_equal 90.0, entry["cpu"]
      assert_equal 8.0, entry["mem_available_pct"]
      assert_equal 1250, entry["mem_available_mb"]
      assert_nil entry["memory_pressure"]
      assert_equal [1.0, 2.0, 3.0], entry["load"]
      assert_equal [0.5], slept
    end
  end

  def test_a_log_past_keep_mb_moves_to_dot_one_and_a_new_one_starts
    Dir.mktmpdir do |dir|
      path = File.join(dir, "load.jsonl")
      File.write(path, "x" * 1_100_000)
      File.write("#{path}.1", "older")
      ctx = context(dir)
      capture_io { Machine.main(["log", "--keep", "1"], ctx) }
      assert_equal 1_100_000, File.size("#{path}.1")
      assert_equal 1, File.readlines(path).size
      capture_io { Machine.main(["log", "--keep", "1"], ctx) }
      assert_equal 2, File.readlines(path).size, "under the limit: appended"
    end
  end

  def test_the_log_directory_is_created_and_a_failed_sample_is_not_a_crash
    Dir.mktmpdir do |dir|
      nested = File.join(dir, "a", "b")
      ctx = context(nested)
      capture_io { Machine.main(["log"], ctx) }
      assert File.exist?(File.join(nested, "load.jsonl"))
      silent = context(File.join(dir, "c"), runner: ->(*_argv) { nil })
      code = nil
      capture_io { code = Machine.main(["log"], silent) }
      assert_equal 0, code
    end
  end

  def test_log_refuses_options_it_does_not_take
    [%w[--since 1h], %w[--show --cpu 50], %w[--show --keep 3], %w[--cpu 120], %w[--keep 0], %w[--cpu lots]].each do |args|
      code = nil
      _, err = capture_io { code = Machine.main(["log", *args], context(Dir.tmpdir)) }
      assert_equal 2, code, args.inspect
      assert_match(/usage: machine\.rb/, err)
    end
  end

  # --- --show ---------------------------------------------------------------

  def entry(time, *commands)
    { "time" => time.utc.iso8601, "cpu" => 90.0,
      "top" => commands.map { |c| { "pid" => 1, "cpu" => 50.0, "command" => c } } }
  end

  def show(entries, *argv, older: [])
    Dir.mktmpdir do |dir|
      File.write(File.join(dir, "load.jsonl"), (entries.map { |e| JSON.generate(e) } + ["not json", "{}"]).join("\n"))
      File.write(File.join(dir, "load.jsonl.1"), older.map { |e| JSON.generate(e) }.join("\n"))
      ctx = context(dir)
      capture_io { assert_equal 0, Machine.main(["log", "--show", *argv], ctx) }
      ctx.out.string
    end
  end

  def test_show_counts_busy_samples_per_hour_and_the_commands_on_top
    rails = "ruby /app/bin/rails server -p 3000"
    entries = [
      entry(NOW - 60, rails), entry(NOW - 120, rails, "grep x"), entry(NOW - 3700, "grep -rn y ."),
      entry(NOW - 7300, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper --type=gpu"),
      entry(NOW - 3 * 86_400, "old")
    ]
    out = show(entries, older: [entry(NOW - 7400, rails)])
    assert_match(/5 busy samples in the last 1d/, out)
    assert_match(/2026-12-17 11:00  2$/, out)
    assert_match(/2026-12-17 10:00  1$/, out)
    assert_match(/2026-12-17 09:00  2$/, out)
    assert_match(/ 60%  ruby rails \(3 of 5\)/, out)
    assert_match(/ 20%  grep y \(1 of 5\)/, out)
    assert_match(/20%  Google Chrome Helper \(1 of 5\)/, out)
    refute_match(/old/, out)
  end

  def test_show_since_narrows_the_window_and_an_empty_log_says_so
    entries = [entry(NOW - 60, "ruby a.rb"), entry(NOW - 7200, "ruby b.rb")]
    assert_match(/1 busy samples in the last 1h/, show(entries, "--since", "1h"))
    assert_match(/no busy samples in the last 1d/, show([]))
    Dir.mktmpdir do |dir|
      ctx = context(File.join(dir, "missing"))
      capture_io { Machine.main(["log", "--show"], ctx) }
      assert_match(/no busy samples/, ctx.out.string)
    end
  end

  def test_normalise_keeps_the_executable_and_the_first_meaningful_argument
    assert_equal "ruby rails", Machine.normalise("/opt/homebrew/bin/ruby /app/bin/rails server -p 3000")
    assert_equal "bundle rspec", Machine.normalise("bundle exec rspec spec/x_spec.rb")
    assert_equal "grep PATTERN", Machine.normalise("grep -rn PATTERN -- bin")
    assert_equal "ruby foo.rb", Machine.normalise("ruby -w RAILS_ENV=test foo.rb")
    assert_equal "zsh", Machine.normalise("zsh")
    assert_equal "Google Chrome Helper (Renderer)",
                 Machine.normalise("/A/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer")
  end
end
