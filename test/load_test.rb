# frozen_string_literal: true

# ruby test/load_test.rb — the flow load check against stubbed CPU samples,
# memory figures, a load average and a core count. Stdlib only, like the
# script. Nothing here reads the live system or sleeps: the platform, the
# paths, the command runner, the sleep and the clock are injected.
require "minitest/autorun"
require "fileutils"
require "tmpdir"
require_relative "../plugins/flow/skills/follow-through/load"

class LoadTest < Minitest::Test
  HEALTHY_DISK = { pct: 61.0, gb: 300.0 }.freeze

  # The disk defaults to a healthy one, so the other signals' lines read as before
  # plus `disk 61% free`.
  def check(cpu: 56.5, mem: 45.0, pressure: nil, psi: nil, load: 39.5, cores: 12, disk: HEALTHY_DISK, **thresholds)
    FlowLoad.check(cpu: cpu, mem: mem, pressure: pressure, psi: psi, load: load, cores: cores, disk: disk,
                   **thresholds)
  end

  def write(dir, name, text)
    path = File.join(dir, name)
    File.binwrite(path, text)
    path
  end

  # A runner that answers each command from a table: a missing entry fails
  # the command, as a missing tool or an unknown sysctl name does.
  def runner(table)
    ->(*command) { table[command.join(" ")] }
  end

  # --- check: the issue's example lines, exactly -----------------------------

  def test_the_acceptance_line
    assert_equal ["cpu 57% · mem 45% free · disk 61% free · load 39.5/12 — ok", 0],
                 FlowLoad.check(cpu: 56.5, mem: 45, pressure: 1, load: 39.5, cores: 12, disk: HEALTHY_DISK)
  end

  def test_a_warn_level_is_reported_not_gated
    assert_equal ["cpu 45% · mem 44% free (warn) · disk 61% free · load 33.1/12 — ok", 0],
                 check(cpu: 45, mem: 44, pressure: 2, load: 33.1)
  end

  def test_a_saturated_cpu_is_busy
    assert_equal ["cpu 93% · mem 45% free · disk 61% free · load 14.2/12 — busy (cpu over 85%)", 3],
                 check(cpu: 93, load: 14.2)
  end

  def test_short_memory_is_busy
    assert_equal ["cpu 41% · mem 12% free · disk 61% free · load 6.0/12 — busy (memory under 20% free)", 3],
                 check(cpu: 41, mem: 12, load: 6.0)
  end

  def test_critical_pressure_is_busy
    assert_equal ["cpu 41% · mem 31% free (critical) · disk 61% free · load 6.0/12 — busy (memory pressure critical)", 3],
                 check(cpu: 41, mem: 31, pressure: 4, load: 6.0)
  end

  def test_psi_over_the_limit_is_busy
    assert_equal ["cpu 41% · mem 38% free (psi 14.2) · disk 61% free · load 6.0/12 — busy (memory pressure 14.2 over 10)", 3],
                 check(cpu: 41, mem: 38, psi: 14.2, load: 6.0)
  end

  def test_both_reasons
    assert_equal ["cpu 93% · mem 12% free · disk 61% free · load 30.1/12 — busy (cpu over 85%, memory under 20% free)", 3],
                 check(cpu: 93, mem: 12, load: 30.1)
  end

  def test_unknown_cpu_lets_memory_decide
    assert_equal ["cpu unknown · mem 45% free · disk 61% free · load 39.5/12 — ok", 0], check(cpu: nil)
    assert_equal 3, check(cpu: nil, mem: 12).last
  end

  def test_unknown_memory_lets_cpu_decide
    assert_equal ["cpu 93% · mem unknown · disk 61% free · load 39.5/12 — busy (cpu over 85%)", 3], check(cpu: 93, mem: nil)
    assert_equal 0, check(cpu: 41, mem: nil).last
  end

  def test_both_unknown_is_unknown_whatever_the_load
    assert_equal ["cpu unknown · mem unknown · disk unknown · load 3.2/12 — unknown", 0], check(cpu: nil, mem: nil, disk: nil, load: 3.2)
    assert_equal 0, check(cpu: nil, mem: nil, load: 400.0).last
  end

  # --- check: boundaries, rounding and the load average ----------------------

  def test_exactly_at_a_threshold_is_ok_and_just_past_it_is_busy
    assert_equal 0, check(cpu: 85.0).last
    assert_equal 3, check(cpu: 85.01).last
    assert_equal 0, check(mem: 20.0).last
    assert_equal 3, check(mem: 19.99).last
    assert_equal 0, check(psi: 10.0).last
    assert_equal 3, check(psi: 10.01).last
  end

  def test_thresholds_compare_the_unrounded_value
    line, code = check(cpu: 85.4)
    assert_equal 3, code
    assert_match(/\Acpu 85% /, line)
  end

  def test_custom_thresholds
    assert_equal 0, check(cpu: 93, max_cpu: 95).last
    assert_equal 3, check(cpu: 60, max_cpu: 50).last
    assert_equal 3, check(mem: 30, min_mem: 35).last
    assert_equal 0, check(mem: 12, min_mem: 10).last
  end

  def test_a_fractional_threshold_prints_as_given
    assert_match(/busy \(cpu over 72\.5%\)\z/, check(cpu: 80, max_cpu: 72.5).first)
    assert_match(/busy \(memory under 30\.5% free\)\z/, check(mem: 30, min_mem: 30.5).first)
  end

  def test_the_load_average_never_changes_the_exit
    assert_equal 0, check(load: 0.1).last
    assert_equal 0, check(load: 1_000.0).last
    assert_equal 3, check(cpu: 99, load: 0.1).last
  end

  def test_an_unknown_load_or_core_count_prints_unknown
    assert_match(/ · disk 61% free · load unknown — ok\z/, check(load: nil).first)
    assert_match(/ · disk 61% free · load 39\.5\/\? — ok\z/, check(cores: nil).first)
  end

  def test_memory_free_unknown_with_critical_pressure_is_still_busy
    assert_equal ["cpu 41% · mem unknown (critical) · disk 61% free · load 6.0/12 — busy (memory pressure critical)", 3],
                 check(cpu: 41, mem: nil, pressure: 4, load: 6.0)
  end

  # A pressure reading alone is no memory figure: below critical it gates
  # nothing, so with no CPU either the verdict stays unknown.
  def test_a_lone_pressure_reading_below_critical_is_unknown
    assert_equal ["cpu unknown · mem unknown (warn) · disk unknown · load 3.2/12 — unknown", 0],
                 check(cpu: nil, mem: nil, disk: nil, pressure: 2, load: 3.2)
    assert_equal ["cpu unknown · mem unknown · disk unknown · load 3.2/12 — unknown", 0],
                 check(cpu: nil, mem: nil, disk: nil, pressure: 1, psi: 0.0, load: 3.2)
    assert_equal 3, check(cpu: nil, mem: nil, psi: 12.0).last
  end

  def test_a_zero_psi_is_not_printed
    assert_equal "cpu 57% · mem 45% free · disk 61% free · load 39.5/12 — ok", check(psi: 0.0).first
  end

  # --- the macOS CPU sample: iostat -n 0 -c 2 -w 1 ---------------------------

  IOSTAT = <<~OUT
          cpu    load average
     us sy id   1m   5m   15m
     21 14 66  44.18 39.95 38.76
     40 50 11  44.18 39.95 38.76
  OUT

  def test_iostat_last_row_wins
    assert_in_delta 89.0, FlowLoad.parse_iostat(IOSTAT)
  end

  # The first row is the average since boot, not a sample.
  def test_iostat_one_row_is_no_sample
    assert_nil FlowLoad.parse_iostat(IOSTAT.lines[0, 3].join)
  end

  def test_iostat_without_an_id_column
    assert_nil FlowLoad.parse_iostat("     cpu\n us sy\n 21 14\n 40 50\n")
  end

  def test_iostat_garbage
    assert_nil FlowLoad.parse_iostat("")
    assert_nil FlowLoad.parse_iostat(nil)
    assert_nil FlowLoad.parse_iostat("\xff\xfe".dup.force_encoding("UTF-8"))
    assert_nil FlowLoad.parse_iostat(" us sy id\n 21 14 66\n 40 50 x\n")
  end

  def test_macos_cpu_reads_iostat_without_sleeping
    slept = []
    cpu = FlowLoad.read_cpu(platform: "arm64-darwin27", run: runner("iostat -n 0 -c 2 -w 1" => IOSTAT),
                            sleep: ->(s) { slept << s })
    assert_in_delta 89.0, cpu
    assert_empty slept
  end

  def test_macos_cpu_with_a_failing_iostat_is_nil
    assert_nil FlowLoad.read_cpu(platform: "arm64-darwin27", run: runner({}), sleep: ->(_) {})
  end

  # --- the Linux CPU sample: /proc/stat and the cgroup quota -----------------

  def test_proc_stat_counts_iowait_as_idle
    before = "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3\n"
    after  = "cpu  150 0 150 850 150 0 0 0 0 0\ncpu0 1 2 3\n"
    # Δtotal 300, Δ(idle + iowait) 200: one third busy.
    assert_in_delta 33.33, FlowLoad.proc_stat_cpu(before, after), 0.01
  end

  def test_proc_stat_zero_delta_is_nil
    line = "cpu  100 0 100 700 100 0 0 0\n"
    assert_nil FlowLoad.proc_stat_cpu(line, line)
  end

  def test_proc_stat_short_or_bad_line_is_nil
    assert_nil FlowLoad.proc_stat_cpu("cpu 1 2 3\n", "cpu 2 3 4\n")
    assert_nil FlowLoad.proc_stat_cpu("intr 1 2 3 4 5 6 7 8\n", "intr 2 3 4 5 6 7 8 9\n")
    assert_nil FlowLoad.proc_stat_cpu(nil, nil)
  end

  def test_quota_cpu_half_used
    # 2-core quota, 1 s elapsed, 1 core-second used.
    assert_in_delta 50.0, FlowLoad.quota_cpu("200000 100000\n", 0, 1_000_000, 1.0)
  end

  def test_quota_cpu_over_the_quota_caps_at_100
    assert_in_delta 100.0, FlowLoad.quota_cpu("100000 100000\n", 0, 3_000_000, 1.0)
  end

  def test_quota_cpu_without_a_quota_is_nil
    assert_nil FlowLoad.quota_cpu("max 100000\n", 0, 1_000_000, 1.0)
    assert_nil FlowLoad.quota_cpu(nil, 0, 1_000_000, 1.0)
    assert_nil FlowLoad.quota_cpu("200000 100000\n", nil, 1_000_000, 1.0)
    assert_nil FlowLoad.quota_cpu("200000 100000\n", 0, 1_000_000, 0.0)
  end

  def test_usage_usec
    assert_equal 1234, FlowLoad.usage_usec("usage_usec 1234\nuser_usec 1000\n")
    assert_nil FlowLoad.usage_usec("user_usec 1000\n")
    assert_nil FlowLoad.usage_usec(nil)
  end

  # Writes the "after" files inside the injected sleep, so one sample spans it.
  # `levels`: the cgroup and its ancestors, innermost first, each with an
  # optional `cpu_stat: [before, after]` and `cpu_max:`.
  def linux_cpu(dir, stat:, cpu_stat: nil, cpu_max: nil, levels: [{ cpu_stat: cpu_stat, cpu_max: cpu_max }])
    proc_stat = write(dir, "stat", stat.first)
    cgroups = levels.each_index.map { |i| File.join(dir, "cg", *Array.new(levels.size - 1 - i, "child")) }
    cgroups.each { |cg| FileUtils.mkdir_p(cg) }
    levels.zip(cgroups).each do |level, cg|
      File.write(File.join(cg, "cpu.stat"), level[:cpu_stat].first) if level[:cpu_stat]
      File.write(File.join(cg, "cpu.max"), level[:cpu_max]) if level[:cpu_max]
    end
    clock = [10.0, 11.0]
    slept = []
    sleeper = lambda do |seconds|
      slept << seconds
      File.write(proc_stat, stat.last)
      levels.zip(cgroups).each { |level, cg| File.write(File.join(cg, "cpu.stat"), level[:cpu_stat].last) if level[:cpu_stat] }
    end
    cpu = FlowLoad.read_cpu(platform: "x86_64-linux", sleep: sleeper, clock: -> { clock.shift },
                            proc_stat_path: proc_stat, cgroups: cgroups)
    [cpu, slept]
  end

  def test_linux_cpu_reads_a_quota_set_on_an_ancestor
    Dir.mktmpdir do |dir|
      cpu, = linux_cpu(dir, stat: ["cpu  100 0 100 700 100 0 0 0\n", "cpu  150 0 150 850 150 0 0 0\n"],
                            levels: [{ cpu_stat: ["usage_usec 0\n", "usage_usec 100000\n"], cpu_max: "max 100000\n" },
                                     { cpu_stat: ["usage_usec 0\n", "usage_usec 900000\n"], cpu_max: "100000 100000\n" },
                                     {}])
      assert_in_delta 90.0, cpu
    end
  end

  def test_linux_cpu_host_only_sleeps_once
    Dir.mktmpdir do |dir|
      cpu, slept = linux_cpu(dir, stat: ["cpu  100 0 100 700 100 0 0 0\n", "cpu  150 0 150 850 150 0 0 0\n"])
      assert_in_delta 33.33, cpu, 0.01
      assert_equal [1], slept
    end
  end

  def test_linux_cpu_takes_the_higher_of_host_and_quota
    Dir.mktmpdir do |dir|
      cpu, = linux_cpu(dir, stat: ["cpu  100 0 100 700 100 0 0 0\n", "cpu  150 0 150 850 150 0 0 0\n"],
                            cpu_stat: ["usage_usec 0\n", "usage_usec 1500000\n"], cpu_max: "200000 100000\n")
      assert_in_delta 75.0, cpu
    end
    Dir.mktmpdir do |dir|
      cpu, = linux_cpu(dir, stat: ["cpu  100 0 100 700 100 0 0 0\n", "cpu  150 0 150 850 150 0 0 0\n"],
                            cpu_stat: ["usage_usec 0\n", "usage_usec 200000\n"], cpu_max: "200000 100000\n")
      assert_in_delta 33.33, cpu, 0.01
    end
  end

  def test_linux_cpu_unreadable_is_nil
    assert_nil FlowLoad.read_cpu(platform: "x86_64-linux", proc_stat_path: "/nonexistent/stat",
                                 cgroups: ["/nonexistent/cg"], sleep: ->(_) { flunk "slept" }, clock: -> { 0.0 })
  end

  def test_an_unsupported_platform_reads_no_cpu_or_memory
    assert_nil FlowLoad.read_cpu(platform: "x64-mingw32", sleep: ->(_) { flunk "slept" })
    assert_equal({ mem: nil, pressure: nil, psi: nil }, FlowLoad.read_mem(platform: "x64-mingw32"))
  end

  # --- memory: macOS sysctl --------------------------------------------------

  def macos_mem(level:, pressure:)
    table = {}
    table["sysctl -n kern.memorystatus_level"] = "#{level}\n" if level
    table["sysctl -n kern.memorystatus_vm_pressure_level"] = "#{pressure}\n" if pressure
    FlowLoad.read_mem(platform: "arm64-darwin27", run: runner(table))
  end

  def test_macos_memory_level_and_pressure
    assert_equal({ mem: 45.0, pressure: 1, psi: nil }, macos_mem(level: 45, pressure: 1))
    assert_equal({ mem: 45.0, pressure: 2, psi: nil }, macos_mem(level: 45, pressure: 2))
    assert_equal({ mem: 45.0, pressure: 4, psi: nil }, macos_mem(level: 45, pressure: 4))
  end

  def test_macos_a_failing_sysctl_reads_nil_for_that_figure
    assert_equal({ mem: nil, pressure: 4, psi: nil }, macos_mem(level: nil, pressure: 4))
    assert_equal({ mem: 45.0, pressure: nil, psi: nil }, macos_mem(level: 45, pressure: nil))
    assert_equal({ mem: nil, pressure: nil, psi: nil }, macos_mem(level: nil, pressure: nil))
  end

  def test_macos_garbage_sysctl_output_reads_nil
    assert_equal({ mem: nil, pressure: nil, psi: nil }, macos_mem(level: "unknown oid", pressure: "x"))
    assert_equal({ mem: nil, pressure: nil, psi: nil }, macos_mem(level: 140, pressure: 3))
  end

  # --- memory: Linux /proc/meminfo, the cgroup and PSI -----------------------

  MEMINFO = "MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    4000000 kB\n"

  def test_meminfo_available_share
    assert_in_delta 25.0, FlowLoad.meminfo_free(MEMINFO)
    assert_nil FlowLoad.meminfo_free("MemTotal: 16000000 kB\n")
    assert_nil FlowLoad.meminfo_free("MemTotal: 0 kB\nMemAvailable: 0 kB\n")
    assert_nil FlowLoad.meminfo_free(nil)
  end

  def test_cgroup_memory_share
    # 1000 max, 700 current, 200 of it reclaimable page cache: 500 free of 1000.
    assert_in_delta 50.0, FlowLoad.cgroup_free("1000\n", "700\n", "anon 500\ninactive_file 200\n")
    assert_nil FlowLoad.cgroup_free("max\n", "700\n", "inactive_file 200\n")
    assert_nil FlowLoad.cgroup_free("1000\n", nil, "inactive_file 200\n")
    assert_nil FlowLoad.cgroup_free("1000\n", "700\n", "anon 500\n")
    assert_nil FlowLoad.cgroup_free("garbage", "700\n", "inactive_file 200\n")
  end

  def test_cgroup_memory_share_stays_within_0_and_100
    assert_in_delta 0.0, FlowLoad.cgroup_free("1000\n", "1500\n", "inactive_file 0\n")
    assert_in_delta 100.0, FlowLoad.cgroup_free("1000\n", "100\n", "inactive_file 200\n")
  end

  def test_psi_some_avg10
    assert_in_delta 14.2, FlowLoad.psi("some avg10=14.20 avg60=3.00 avg300=1.00 total=12345\nfull avg10=2.00 avg60=0.00 avg300=0.00 total=1\n")
    assert_nil FlowLoad.psi("full avg10=2.00 avg60=0.00\n")
    assert_nil FlowLoad.psi("some avg10=nope\n")
    assert_nil FlowLoad.psi(nil)
  end

  CGROUP_FILES = { memory_max_path: "memory.max", memory_current_path: "memory.current",
                   memory_stat_path: "memory.stat", cgroup_pressure_path: "memory.pressure" }.freeze

  # `files`: /proc text by key, plus the cgroup's own files; `parent:` the same
  # cgroup keys for its parent, which the process's cgroup sits under.
  def linux_mem(dir, files, parent: {})
    parent_dir = File.join(dir, "cg")
    cgroup = File.join(parent_dir, "child")
    FileUtils.mkdir_p(cgroup)
    [[cgroup, files], [parent_dir, parent]].each do |cg, texts|
      CGROUP_FILES.each { |key, name| write(cg, name, texts[key]) if texts.key?(key) }
    end
    proc_paths = { meminfo_path: "meminfo", proc_pressure_path: "proc.pressure" }
    proc_paths = proc_paths.to_h { |key, name| [key, files.key?(key) ? write(dir, name, files[key]) : File.join(dir, name)] }
    FlowLoad.read_mem(platform: "x86_64-linux", cgroups: [cgroup, parent_dir], **proc_paths)
  end

  def test_linux_memory_reads_a_limit_and_pressure_set_on_an_ancestor
    Dir.mktmpdir do |dir|
      mem = linux_mem(dir, { meminfo_path: MEMINFO, memory_max_path: "max\n" },
                      parent: { memory_max_path: "1000\n", memory_current_path: "950\n",
                                memory_stat_path: "inactive_file 0\n",
                                cgroup_pressure_path: "some avg10=12.00 avg60=0 avg300=0 total=1\n" })
      assert_in_delta 5.0, mem[:mem]
      assert_in_delta 12.0, mem[:psi]
    end
  end

  def test_linux_memory_takes_the_lower_share_and_the_higher_psi
    Dir.mktmpdir do |dir|
      mem = linux_mem(dir, { meminfo_path: MEMINFO, memory_max_path: "1000\n", memory_current_path: "900\n",
                           memory_stat_path: "inactive_file 0\n",
                           proc_pressure_path: "some avg10=2.50 avg60=0 avg300=0 total=1\n",
                           cgroup_pressure_path: "some avg10=14.20 avg60=0 avg300=0 total=1\n" })
      assert_in_delta 10.0, mem[:mem]
      assert_in_delta 14.2, mem[:psi]
      assert_nil mem[:pressure]
    end
    Dir.mktmpdir do |dir|
      mem = linux_mem(dir, { meminfo_path: MEMINFO, memory_max_path: "1000\n", memory_current_path: "100\n",
                           memory_stat_path: "inactive_file 0\n",
                           proc_pressure_path: "some avg10=14.20 avg60=0 avg300=0 total=1\n",
                           cgroup_pressure_path: "some avg10=2.50 avg60=0 avg300=0 total=1\n" })
      assert_in_delta 25.0, mem[:mem]
      assert_in_delta 14.2, mem[:psi]
    end
  end

  def test_linux_memory_with_missing_and_malformed_files
    Dir.mktmpdir do |dir|
      mem = linux_mem(dir, { meminfo_path: MEMINFO, memory_max_path: "max\n",
                           proc_pressure_path: "garbage", cgroup_pressure_path: "\xff\xfe" })
      assert_equal({ mem: 25.0, pressure: nil, psi: nil }, mem)
    end
    Dir.mktmpdir do |dir|
      assert_equal({ mem: nil, pressure: nil, psi: nil }, linux_mem(dir, {}))
    end
  end

  # --- the load average and cores (unchanged) --------------------------------

  def test_parses_the_macos_sysctl_shape
    assert_in_delta 2.44, FlowLoad.parse("{ 2.44 9.86 15.56 }")
  end

  def test_parses_the_linux_proc_loadavg_shape
    assert_in_delta 0.52, FlowLoad.parse("0.52 0.58 0.59 1/389 12345\n")
  end

  def test_parses_a_comma_decimal
    assert_in_delta 2.44, FlowLoad.parse("{ 2,44 9,86 15,56 }")
  end

  def test_odd_bytes_parse_to_nil
    assert_nil FlowLoad.parse("\xff\xfe load".dup.force_encoding("UTF-8"))
  end

  def test_odd_bytes_in_proc_loadavg_read_nil
    Dir.mktmpdir do |dir|
      assert_nil FlowLoad.read_load(platform: "x86_64-linux", proc_path: write(dir, "loadavg", "\xff\xfe\n"))
    end
  end

  def test_garbage_parses_to_nil
    assert_nil FlowLoad.parse("")
    assert_nil FlowLoad.parse(nil)
    assert_nil FlowLoad.parse("sysctl: unknown oid")
  end

  def test_reads_the_load_through_the_runner_on_macos
    assert_in_delta 2.44, FlowLoad.read_load(platform: "arm64-darwin27", run: runner("sysctl -n vm.loadavg" => "{ 2.44 9.86 15.56 }\n"))
    assert_nil FlowLoad.read_load(platform: "arm64-darwin27", run: runner({}))
  end

  def test_reads_a_proc_loadavg_file_on_linux
    Dir.mktmpdir do |dir|
      assert_in_delta 3.25, FlowLoad.read_load(platform: "x86_64-linux", proc_path: write(dir, "loadavg", "3.25 1.00 0.50 2/400 999\n"))
    end
  end

  def test_a_missing_proc_file_reads_nil
    assert_nil FlowLoad.read_load(platform: "x86_64-linux", proc_path: "/nonexistent/loadavg")
  end

  def test_an_unsupported_platform_reads_no_load
    assert_nil FlowLoad.read_load(platform: "x64-mingw32")
  end

  # A cgroup directory holding one cpu.max.
  def cpu_max(dir, name, text)
    cg = File.join(dir, name)
    FileUtils.mkdir_p(cg)
    write(cg, "cpu.max", text)
    cg
  end

  def test_a_cgroup_cpu_quota_lowers_the_core_count
    Dir.mktmpdir do |dir|
      assert_equal 2, FlowLoad.cores(nprocessors: 64, cgroups: [cpu_max(dir, "a", "200000 100000\n")])
      assert_equal 2, FlowLoad.cores(nprocessors: 64, cgroups: [cpu_max(dir, "b", "150000 100000\n")])
      assert_equal 4, FlowLoad.cores(nprocessors: 4, cgroups: [cpu_max(dir, "c", "800000 100000\n")])
    end
  end

  def test_the_tightest_quota_on_any_ancestor_sets_the_core_count
    Dir.mktmpdir do |dir|
      cgroups = [cpu_max(dir, "child", "max 100000\n"), cpu_max(dir, "parent", "300000 100000\n"),
                 cpu_max(dir, "root", "800000 100000\n")]
      assert_equal 3, FlowLoad.cores(nprocessors: 64, cgroups: cgroups)
    end
  end

  def test_no_cgroup_quota_keeps_the_core_count
    Dir.mktmpdir do |dir|
      assert_equal 12, FlowLoad.cores(nprocessors: 12, cgroups: [cpu_max(dir, "a", "max 100000\n")])
      assert_equal 12, FlowLoad.cores(nprocessors: 12, cgroups: [cpu_max(dir, "b", "garbage")])
      assert_equal 12, FlowLoad.cores(nprocessors: 12, cgroups: [File.join(dir, "missing")])
    end
  end

  def test_the_process_cgroup_and_its_ancestors_innermost_first
    assert_equal ["/cg/user.slice/session-1.scope", "/cg/user.slice", "/cg"],
                 FlowLoad.cgroup_dirs("0::/user.slice/session-1.scope\n", root: "/cg")
    assert_equal ["/cg"], FlowLoad.cgroup_dirs("0::/\n", root: "/cg")
  end

  def test_no_cgroup_v2_line_or_an_escaping_path_reads_the_root_only
    assert_equal ["/cg"], FlowLoad.cgroup_dirs("12:memory:/docker/abc\n", root: "/cg")
    assert_equal ["/cg"], FlowLoad.cgroup_dirs(nil, root: "/cg")
    assert_equal ["/cg"], FlowLoad.cgroup_dirs("0::/../../host.slice\n", root: "/cg")
  end

  # --- disk: df -Pk, the two floors, the line -------------------------------

  MACOS_DF = <<~DF
    Filesystem   1024-blocks      Used Available Capacity  Mounted on
    /dev/disk3s5   971350180 520000000 400000000    57%    /System/Volumes/Data
  DF
  LINUX_DF = <<~DF
    Filesystem     1024-blocks      Used Available Capacity Mounted on
    /dev/nvme0n1p2   102400000  92160000  10240000      91% /
  DF
  WRAPPED_DF = <<~DF
    Filesystem                                                1024-blocks     Used Available Capacity Mounted on
    //user@some-very-long-network-host.example.com/share/path
                                                                 1000000   400000    600000      40% /Volumes/My Share
  DF

  def test_parse_df_macos
    disk = FlowLoad.parse_df(MACOS_DF)
    assert_in_delta 100.0 * 400_000_000 / 920_000_000, disk[:pct], 0.001
    assert_in_delta 400_000_000 / 1024.0 / 1024, disk[:gb], 0.001
  end

  def test_parse_df_linux
    disk = FlowLoad.parse_df(LINUX_DF)
    assert_in_delta 10.0, disk[:pct], 0.001
    assert_in_delta 9.766, disk[:gb], 0.001
  end

  def test_parse_df_with_a_wrapped_device_name_and_a_mount_with_a_space
    disk = FlowLoad.parse_df(WRAPPED_DF)
    assert_in_delta 60.0, disk[:pct], 0.001
    assert_in_delta 600_000 / 1024.0 / 1024, disk[:gb], 0.001
  end

  def test_parse_df_garbage_is_nil
    [nil, "", "Filesystem 1024-blocks Used Available Capacity Mounted on\n", "no such file\n",
     "Filesystem a b c d e\n/dev/x 0 0 0 0% /\n"].each { |text| assert_nil FlowLoad.parse_df(text), text.inspect }
  end

  def test_read_disk_runs_df_on_the_path
    seen = nil
    run = ->(*command) { seen = command; LINUX_DF }
    assert_in_delta 10.0, FlowLoad.read_disk(path: "/work/tree", run: run)[:pct], 0.001
    assert_equal ["df", "-Pk", "--", "/work/tree"], seen
  end

  def test_read_disk_defaults_to_the_current_directory
    seen = nil
    FlowLoad.read_disk(run: ->(*command) { seen = command; nil })
    assert_equal ["df", "-Pk", "--", Dir.pwd], seen
  end

  def test_a_failing_df_reads_nil
    assert_nil FlowLoad.read_disk(path: "/x", run: runner({}))
    assert_nil FlowLoad.read_disk(path: "/x", run: ->(*) { raise Errno::ENOENT })
  end

  def test_a_disk_under_the_percent_floor_is_busy_and_prints_the_gigabytes
    assert_equal ["cpu 57% · mem 45% free · disk 4% free (180 GB) · load 39.5/12 — busy (disk under 10% free)", 3],
                 check(disk: { pct: 4.0, gb: 180.2 })
  end

  def test_a_disk_under_the_gigabyte_floor_is_busy
    assert_equal ["cpu 57% · mem 45% free · disk 30% free (18 GB) · load 39.5/12 — busy (disk under 20 GB free)", 3],
                 check(disk: { pct: 30.0, gb: 18.4 })
  end

  def test_both_disk_floors_give_both_reasons
    assert_equal ["cpu 57% · mem 45% free · disk 4% free (18 GB) · load 39.5/12 — " \
                  "busy (disk under 10% free, disk under 20 GB free)", 3],
                 check(disk: { pct: 4.0, gb: 18.9 })
  end

  def test_the_gigabytes_round_down_so_they_never_read_as_the_floor
    assert_match(/disk 30% free \(19 GB\)/, check(disk: { pct: 30.0, gb: 19.99 }).first)
  end

  def test_the_percent_rounds_down_when_it_gates_so_it_never_reads_as_the_floor
    line = check(disk: { pct: 9.6, gb: 100.0 }).first
    assert_match(/disk 9% free \(100 GB\)/, line)
    assert_match(/disk under 10% free/, line)
  end

  def test_exactly_at_a_disk_floor_is_ok_and_just_under_it_is_busy
    assert_equal 0, check(disk: { pct: 10.0, gb: 20.0 }).last
    assert_equal 3, check(disk: { pct: 9.99, gb: 500.0 }).last
    assert_equal 3, check(disk: { pct: 50.0, gb: 19.99 }).last
  end

  def test_custom_disk_floors
    assert_equal 0, check(disk: { pct: 5.0, gb: 100.0 }, min_disk: 4).last
    assert_equal 3, check(disk: { pct: 5.0, gb: 100.0 }, min_disk: 6).last
    assert_equal 0, check(disk: { pct: 50.0, gb: 8.0 }, min_disk_gb: 5).last
    assert_equal 3, check(disk: { pct: 50.0, gb: 8.0 }, min_disk_gb: 9.5).last
    assert_match(/busy \(disk under 9\.5 GB free\)\z/, check(disk: { pct: 50.0, gb: 8.0 }, min_disk_gb: 9.5).first)
  end

  def test_an_unknown_disk_never_gates
    assert_equal ["cpu 57% · mem 45% free · disk unknown · load 39.5/12 — ok", 0], check(disk: nil)
    assert_equal 3, check(disk: nil, cpu: 99).last
  end

  def test_a_readable_disk_alone_is_ok
    assert_equal 0, check(cpu: nil, mem: nil).last
    assert_equal 3, check(cpu: nil, mem: nil, disk: { pct: 2.0, gb: 5.0 }).last
  end

  # --- flags -----------------------------------------------------------------

  def test_defaults_without_flags
    assert_output("", "") { assert_equal({ max_cpu: 85.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options([])) }
  end

  def test_new_flags_in_both_forms
    assert_output("", "") do
      assert_equal({ max_cpu: 90.0, min_mem: 15.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(["--max-cpu", "90", "--min-mem", "15"]))
      assert_equal({ max_cpu: 72.5, min_mem: 0.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(["--max-cpu=72.5", "--min-mem=0"]))
      assert_equal({ max_cpu: 100.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(["--max-cpu", "100"]))
    end
  end

  def test_bad_values_warn_and_use_the_default
    { "--max-cpu" => ["0", "-1", "100.5", "nope", "NaN", "Infinity"],
      "--min-mem" => ["-1", "100", "nope", "NaN"] }.each do |flag, values|
      values.each do |bad|
        [[flag, bad], ["#{flag}=#{bad}"]].each do |argv|
          assert_output("", /\Aload\.rb: ignoring #{flag} "#{Regexp.escape(bad)}" \(want a number in .+\); using \d+\n\z/) do
            assert_equal({ max_cpu: 85.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(argv))
          end
        end
      end
    end
  end

  def test_a_flag_without_a_value_warns
    assert_output("", /\Aload\.rb: ignoring --max-cpu nil .*; using 85\n\z/) do
      assert_equal({ max_cpu: 85.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(["--max-cpu"]))
    end
  end

  RETIRED = "load.rb: --max no longer gates; the load average is reported only (see --max-cpu, --min-mem)\n"

  def test_the_retired_max_warns_once_and_changes_nothing
    [["--max", "2"], ["--max=2"], ["--max"], ["--max", "2", "--max=3"]].each do |argv|
      assert_output("", RETIRED) { assert_equal({ max_cpu: 85.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(argv)) }
    end
  end

  # The skills pass the Workflow fact's thresholds as the new flags, and no
  # text still names the load average as a threshold.
  def test_the_skills_and_readmes_name_the_new_fact
    root = File.expand_path("..", __dir__)
    flow = File.join(root, "plugins/flow")
    fact = "busy over <p>% CPU"
    %w[skills/follow-through/SKILL.md skills/lfg/SKILL.md].each do |path|
      text = File.read(File.join(flow, path), encoding: "UTF-8")
      assert_includes text, "`--max-cpu <p>`", path
      assert_includes text, "`--min-mem <p>`", path
      assert_includes text, "`--min-disk <p>`", path
      assert_includes text, "`under <p>% disk free`", path
      assert_includes text, "`#{fact}`", path
      refute_match(/max load|--max <x>/, text, path)
    end
    readme = File.read(File.join(flow, "README.md"), encoding: "UTF-8")
    assert_includes readme, "- **Agents:** at most <n> at once (missing: 3); #{fact} (missing: 85), under <p>% memory free (missing: 20) or under <p>% disk free (missing: 10)"
    assert_equal 1, readme.scan(/max load/).size, "only the sentence retiring the old fact"
    assert_includes File.read(File.join(root, "README.md"), encoding: "UTF-8"), "`ruby test/load_test.rb`"
  end

  def test_disk_flags_in_both_forms
    assert_output("", "") do
      opts = FlowLoad.options(["--min-disk", "5", "--min-disk-gb=50"])
      assert_equal [5.0, 50.0], [opts[:min_disk], opts[:min_disk_gb]]
      opts = FlowLoad.options(["--min-disk-gb", "0", "--min-disk=0"])
      assert_equal [0.0, 0.0], [opts[:min_disk], opts[:min_disk_gb]]
    end
  end

  def test_bad_disk_flags_warn_and_use_the_default
    [%w[--min-disk 100], %w[--min-disk -1], %w[--min-disk-gb -5], %w[--min-disk-gb many]].each do |argv|
      _, err = capture_io { FlowLoad.options(argv) }
      assert_match(/ignoring #{argv[0]}/, err)
    end
  end

  def test_the_disk_path_flag
    assert_equal "/data", FlowLoad.disk_path(["--disk-path", "/data"])
    assert_equal "/data", FlowLoad.disk_path(["--disk-path=/data"])
    assert_equal Dir.pwd, FlowLoad.disk_path([])
    assert_equal Dir.pwd, FlowLoad.disk_path(["--disk-path"])
  end

  def test_a_disk_path_that_is_missing_or_an_option_warns_and_uses_the_current_directory
    [["--disk-path"], ["--disk-path", "--min-disk", "5"], ["--disk-path", "-x"]].each do |argv|
      path = nil
      _, err = capture_io { path = FlowLoad.disk_path(argv) }
      assert_equal Dir.pwd, path
      assert_match(/ignoring --disk-path/, err)
    end
  end

  def test_df_gets_the_path_after_a_separator
    seen = nil
    FlowLoad.read_disk(path: "-x", run: ->(*args) { seen = args; "" })
    assert_equal ["df", "-Pk", "--", "-x"], seen
  end

  def test_the_new_flags_never_read_as_the_retired_one
    assert_output("", "") { FlowLoad.options(["--max-cpu", "90", "--max-cpu=91"]) }
    assert_output("", RETIRED) do
      assert_equal({ max_cpu: 90.0, min_mem: 20.0, min_disk: 10.0, min_disk_gb: 20.0 }, FlowLoad.options(["--max", "2", "--max-cpu", "90"]))
    end
  end
end
