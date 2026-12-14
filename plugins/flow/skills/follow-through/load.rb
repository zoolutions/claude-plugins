#!/usr/bin/env ruby
# frozen_string_literal: true

# Is this machine busy? Samples CPU use over one second and reads how much
# memory is still available, and prints one line:
#
#   cpu 57% · mem 45% free · load 39.5/12 — ok
#   cpu 93% · mem 12% free · load 30.1/12 — busy (cpu over 85%, memory under 20% free)
#
# Busy (exit 3) when CPU use is above --max-cpu, when the available memory is
# below --min-mem, or when the kernel reports memory pressure (macOS: level
# critical; Linux: PSI `some avg10` above 10). The load average is printed and
# never gates: it is a run-queue length, not CPU use. A signal that cannot be
# read prints `unknown` and does not gate; both unreadable is `unknown`, exit 0,
# so an unsupported platform never blocks the caller. Stdlib only, Ruby >= 2.6.
#
#   load.rb [--max-cpu <percent>] [--min-mem <percent>]   (defaults 85 and 20)
#
# The retired --max flag is still accepted and ignored, with one line on stderr.

require "etc"
require "open3"

module FlowLoad
  DEFAULT_MAX_CPU = 85.0
  DEFAULT_MIN_MEM = 20.0
  PSI_LIMIT = 10.0
  SAMPLE_SECONDS = 1
  BUSY = 3
  PRESSURE_WORDS = { 2 => "warn", 4 => "critical" }.freeze
  CRITICAL = 4
  RETIRED_MAX = "load.rb: --max no longer gates; the load average is reported only (see --max-cpu, --min-mem)"

  # Runs a command in the C locale; its stdout, or nil when it fails.
  RUN = lambda do |*command|
    out, status = Open3.capture2({ "LC_ALL" => "C" }, *command, err: File::NULL)
    status.success? ? out : nil
  end
  CLOCK = -> { Process.clock_gettime(Process::CLOCK_MONOTONIC) }

  module_function

  # --- the load average and cores: reported, never gating -------------------

  def parse(text)
    number = text.to_s.b[/\A[\s{]*(\d+(?:[.,]\d+)?)/, 1]
    number && Float(number.tr(",", "."))
  end

  def read_load(platform: RUBY_PLATFORM, proc_path: "/proc/loadavg", run: RUN)
    if platform.include?("darwin")
      parse(run.call("sysctl", "-n", "vm.loadavg"))
    elsif platform.include?("linux")
      parse(File.binread(proc_path))
    end
  rescue StandardError
    nil
  end

  # A cgroup v2 CPU quota (a container) caps the cores this machine can use.
  def cores(nprocessors: Etc.nprocessors, cpu_max_path: "/sys/fs/cgroup/cpu.max")
    quota, period = File.read(cpu_max_path).split.map { |field| Integer(field, exception: false) }
    return nprocessors unless quota && period && quota.positive? && period.positive?

    [nprocessors, (quota.to_f / period).ceil].min
  rescue StandardError
    nprocessors
  end

  # --- CPU ---------------------------------------------------------------------

  # `iostat -n 0 -c 2 -w 1`: the `id` column of the last row. The first row is
  # the average since boot, so one row is no sample.
  def parse_iostat(text)
    lines = text.to_s.b.lines.map(&:split).reject(&:empty?)
    header = lines.index { |fields| fields.include?("id") }
    return nil unless header

    rows = lines[(header + 1)..-1]
    return nil unless rows.size >= 2

    idle = Float(rows.last[lines[header].index("id")].to_s, exception: false)
    idle && idle.between?(0, 100) ? 100 - idle : nil
  end

  # The `cpu` line of /proc/stat, the first eight fields as integers.
  def proc_stat_fields(text)
    fields = text.to_s.b.lines.first.to_s.split
    return nil unless fields.first == "cpu"

    numbers = fields[1, 8].map { |field| Integer(field, exception: false) }
    numbers.size >= 5 && numbers.all? ? numbers : nil
  end

  # 100 × (1 − Δ(idle + iowait) / Δ total) between two /proc/stat reads.
  def proc_stat_cpu(before, after)
    a = proc_stat_fields(before)
    b = proc_stat_fields(after)
    return nil unless a && b && a.size == b.size

    total = b.sum - a.sum
    idle = (b[3] + b[4]) - (a[3] + a[4])
    return nil unless total.positive? && idle.between?(0, total)

    100.0 * (1 - idle.to_f / total)
  end

  def usage_usec(text)
    value = text.to_s.b[/^usage_usec (\d+)$/, 1]
    value && Integer(value)
  end

  # The share of a cgroup v2 CPU quota used over `elapsed` seconds, capped at 100.
  def quota_cpu(cpu_max, before_usec, after_usec, elapsed)
    quota, period = cpu_max.to_s.split.map { |field| Integer(field, exception: false) }
    return nil unless quota && period && quota.positive? && period.positive?
    return nil unless before_usec && after_usec && elapsed && elapsed.positive?

    used = (after_usec - before_usec) / 1_000_000.0 / elapsed
    (100.0 * used / (quota.to_f / period)).clamp(0.0, 100.0)
  end

  def read_cpu(platform: RUBY_PLATFORM, run: RUN, sleep: Kernel.method(:sleep), clock: CLOCK,
               proc_stat_path: "/proc/stat", cpu_stat_path: "/sys/fs/cgroup/cpu.stat",
               cpu_max_path: "/sys/fs/cgroup/cpu.max")
    if platform.include?("darwin")
      parse_iostat(run.call("iostat", "-n", "0", "-c", "2", "-w", SAMPLE_SECONDS.to_s))
    elsif platform.include?("linux")
      read_linux_cpu(sleep, clock, proc_stat_path, cpu_stat_path, cpu_max_path)
    end
  rescue StandardError
    nil
  end

  # The worst of the host figure and, under a quota, the cgroup's own figure.
  def read_linux_cpu(sleep, clock, proc_stat_path, cpu_stat_path, cpu_max_path)
    stat_before = read(proc_stat_path)
    usage_before = usage_usec(read(cpu_stat_path))
    started = clock.call
    return nil unless proc_stat_fields(stat_before) || usage_before

    sleep.call(SAMPLE_SECONDS)
    stat_after = read(proc_stat_path)
    usage_after = usage_usec(read(cpu_stat_path))
    elapsed = clock.call - started
    [proc_stat_cpu(stat_before, stat_after),
     quota_cpu(read(cpu_max_path), usage_before, usage_after, elapsed)].compact.max
  end

  # --- memory --------------------------------------------------------------------

  def percent(text)
    value = Float(text.to_s.b.strip, exception: false)
    value && value.between?(0, 100) ? value : nil
  end

  # MemAvailable / MemTotal from /proc/meminfo.
  def meminfo_free(text)
    total = text.to_s.b[/^MemTotal:\s+(\d+)/, 1].to_i
    available = text.to_s.b[/^MemAvailable:\s+(\d+)/, 1]
    return nil unless available && total.positive?

    [100.0 * Integer(available) / total, 100.0].min
  end

  # (max − (current − inactive_file)) / max for a cgroup v2 memory limit.
  def cgroup_free(memory_max, memory_current, memory_stat)
    max = Integer(memory_max.to_s.b.strip, exception: false)
    current = Integer(memory_current.to_s.b.strip, exception: false)
    inactive = memory_stat.to_s.b[/^inactive_file (\d+)$/, 1]
    return nil unless max && max.positive? && current && inactive

    (100.0 * (max - (current - Integer(inactive))) / max).clamp(0.0, 100.0)
  end

  # `some avg10` from a PSI file.
  def psi(text)
    value = text.to_s.b[/^some\b.*\bavg10=(\S+)/, 1]
    value && Float(value, exception: false)
  end

  # { mem: percent still available, pressure: macOS level, psi: Linux some avg10 }
  def read_mem(platform: RUBY_PLATFORM, run: RUN, meminfo_path: "/proc/meminfo",
               memory_max_path: "/sys/fs/cgroup/memory.max", memory_current_path: "/sys/fs/cgroup/memory.current",
               memory_stat_path: "/sys/fs/cgroup/memory.stat", proc_pressure_path: "/proc/pressure/memory",
               cgroup_pressure_path: "/sys/fs/cgroup/memory.pressure")
    if platform.include?("darwin")
      level = Integer(run.call("sysctl", "-n", "kern.memorystatus_vm_pressure_level").to_s.b.strip, exception: false)
      { mem: percent(run.call("sysctl", "-n", "kern.memorystatus_level")),
        pressure: [1, 2, 4].include?(level) ? level : nil, psi: nil }
    elsif platform.include?("linux")
      free = [meminfo_free(read(meminfo_path)),
              cgroup_free(read(memory_max_path), read(memory_current_path), read(memory_stat_path))].compact.min
      { mem: free, pressure: nil, psi: [psi(read(proc_pressure_path)), psi(read(cgroup_pressure_path))].compact.max }
    else
      { mem: nil, pressure: nil, psi: nil }
    end
  rescue StandardError
    { mem: nil, pressure: nil, psi: nil }
  end

  def read(path)
    File.binread(path)
  rescue StandardError
    nil
  end

  # --- the verdict ---------------------------------------------------------------

  def check(cpu:, mem:, load:, cores:, pressure: nil, psi: nil, max_cpu: DEFAULT_MAX_CPU, min_mem: DEFAULT_MIN_MEM)
    reasons = []
    reasons << "cpu over #{number(max_cpu)}%" if cpu && cpu > max_cpu
    reasons << "memory under #{number(min_mem)}% free" if mem && mem < min_mem
    reasons << "memory pressure critical" if pressure == CRITICAL
    reasons << "memory pressure #{number(psi)} over #{number(PSI_LIMIT)}" if psi && psi > PSI_LIMIT

    # A pressure reading alone is no memory figure: it only ever adds a reason.
    verdict = if !reasons.empty? then "busy (#{reasons.join(', ')})"
              elsif cpu || mem then "ok"
              else "unknown"
              end
    line = [cpu_text(cpu), mem_text(mem, pressure, psi), load_text(load, cores)].join(" · ")
    ["#{line} — #{verdict}", reasons.empty? ? 0 : BUSY]
  end

  def cpu_text(cpu)
    cpu ? "cpu #{cpu.round}%" : "cpu unknown"
  end

  def mem_text(mem, pressure, psi)
    detail = PRESSURE_WORDS[pressure] || (psi && psi.positive? ? "psi #{number(psi)}" : nil)
    text = mem ? "mem #{mem.round}% free" : "mem unknown"
    detail ? "#{text} (#{detail})" : text
  end

  def load_text(load, cores)
    load ? format("load %.1f/%s", load, cores || "?") : "load unknown"
  end

  # 85 → "85", 72.5 → "72.5", 14.2 → "14.2"
  def number(value)
    format("%.2f", value).sub(/\.?0+\z/, "")
  end

  # --- flags ---------------------------------------------------------------------

  def options(argv)
    warn RETIRED_MAX if argv.any? { |arg| arg == "--max" || arg.start_with?("--max=") }
    { max_cpu: flag(argv, "--max-cpu", DEFAULT_MAX_CPU, "(0, 100]") { |v| v > 0 && v <= 100 },
      min_mem: flag(argv, "--min-mem", DEFAULT_MIN_MEM, "[0, 100)") { |v| v >= 0 && v < 100 } }
  end

  def flag(argv, name, default, range)
    i = argv.index(name)
    raw = i ? argv[i + 1] : argv.map { |arg| arg[/\A#{name}=(.*)\z/, 1] }.compact.first
    return default unless i || raw

    value = Float(raw.to_s, exception: false)
    return value if value && value.finite? && yield(value)

    warn "load.rb: ignoring #{name} #{raw.inspect} (want a number in #{range}); using #{number(default)}"
    default
  end

  def main(argv)
    thresholds = options(argv)
    mem = read_mem
    line, code = check(cpu: read_cpu, mem: mem[:mem], pressure: mem[:pressure], psi: mem[:psi],
                       load: read_load, cores: cores, **thresholds)
    puts line
    exit code
  end
end

FlowLoad.main(ARGV) if $PROGRAM_NAME == __FILE__
