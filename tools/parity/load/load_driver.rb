# frozen_string_literal: true

# ruby load_driver.rb CASES: runs each case of CASES through load.rb's
# functions and prints one line per case, for parity_test.go to compare
# with the Go port. A case is a function name and its arguments, tab
# separated, each argument typed by its first letter:
#
#   n nil · s<hex> a binary string · f<hex> a Float's bits · i<dec> an Integer
#   v<enc><hex>,<hex>… an argv in encoding U (UTF-8), B (BINARY) or A (US-ASCII)
#   r<hex>:<x|e|s<hex>>,… a runner: command → cannot start, exits 1, prints
#
# A result is nil, f<hex>, i<dec>, s<hex>, [a,b], {key=value,…} or
# "raise <Class>"; options and disk_path add "|err <stderr hex>", the
# runners "|ran <command hex>,…", the Linux CPU sample "|slept <n>".
require "stringio"
require "tmpdir"
require "fileutils"
require_relative "../../../plugins/flow/skills/follow-through/load"

Dir.singleton_class.define_method(:pwd) { "/pwd" }

def arg(text)
  case text[0]
  when "n" then nil
  when "s" then [text[1..]].pack("H*")
  when "f" then [text[1..]].pack("H*").unpack1("G")
  when "i" then Integer(text[1..])
  when "v"
    enc = { "U" => "UTF-8", "B" => "BINARY", "A" => "US-ASCII" }.fetch(text[1])
    text[2..].split(",", -1).reject(&:empty?).map { |hex| [hex == "-" ? "" : hex].pack("H*").force_encoding(enc) }
  when "r"
    text[1..].split(",").to_h do |entry|
      command, spec = entry.split(":", 2)
      [[command].pack("H*"), spec == "x" ? :missing : (spec == "e" ? nil : [spec[1..]].pack("H*"))]
    end
  else raise "unknown argument #{text}"
  end
end

def show(value)
  case value
  when nil then "nil"
  when Float then "f#{[value].pack("G").unpack1("H*")}"
  when Integer then "i#{value}"
  when String then "s#{value.b.unpack1("H*")}"
  when Array then "[#{value.map { |v| show(v) }.join(",")}]"
  when Hash then "{#{value.map { |k, v| "#{k}=#{show(v)}" }.join(",")}}"
  else raise "cannot show #{value.inspect}"
  end
end

def runner(table, ran)
  lambda do |*command|
    key = command.join(" ")
    ran << key
    raise Errno::ENOENT, key if table[key] == :missing

    table[key]
  end
end

def write(dir, name, text)
  path = File.join(dir, name)
  File.binwrite(path, text) unless text.nil?
  path
end

def call(name, args)
  case name
  when "options", "disk_path"
    old = $stderr
    $stderr = StringIO.new
    value = begin
      show(FlowLoad.public_send(name, *args))
    rescue StandardError => e
      "raise #{e.class}"
    end
    "#{value}|err #{$stderr.string.b.unpack1("H*")}"
  when "check"
    cpu, mem, load, cores, pressure, psi, pct, gb, max_cpu, min_mem, min_disk, min_disk_gb = args
    disk = pct.nil? ? nil : { pct: pct, gb: gb }
    show(FlowLoad.check(cpu: cpu, mem: mem, load: load, cores: cores, pressure: pressure, psi: psi, disk: disk,
                        max_cpu: max_cpu, min_mem: min_mem, min_disk: min_disk, min_disk_gb: min_disk_gb))
  when "cgroup_dirs" then show(FlowLoad.cgroup_dirs(args[0], root: args[1]))
  when "read_load_darwin", "read_cpu_darwin", "read_mem_darwin", "read_disk"
    ran = []
    run = runner(args[0], ran)
    value = case name
            when "read_load_darwin" then FlowLoad.read_load(platform: "arm64-darwin27", run: run)
            when "read_cpu_darwin" then FlowLoad.read_cpu(platform: "arm64-darwin27", run: run, sleep: ->(_) { raise "slept" })
            when "read_mem_darwin" then FlowLoad.read_mem(platform: "arm64-darwin27", run: run)
            else FlowLoad.read_disk(path: args[1], run: run)
            end
    "#{show(value)}|ran #{ran.map { |c| c.unpack1("H*") }.join(",")}"
  when "read_load_linux"
    Dir.mktmpdir { |dir| show(FlowLoad.read_load(platform: "x86_64-linux", proc_path: write(dir, "loadavg", args[0]))) }
  when "read_cpu_linux" then read_cpu_linux(*args)
  when "read_mem_linux" then read_mem_linux(*args)
  when "cores"
    Dir.mktmpdir do |dir|
      cgroups = args[1..].each_with_index.map { |text, i| FileUtils.mkdir_p(File.join(dir, i.to_s)).first.tap { |cg| write(cg, "cpu.max", text) } }
      show(FlowLoad.cores(nprocessors: args[0], cgroups: cgroups))
    end
  else show(FlowLoad.public_send(name, *args))
  end
rescue StandardError => e
  "raise #{e.class}"
ensure
  $stderr = old if old
end

# stat before, stat after, clock 1, clock 2, then per cgroup: cpu.max,
# cpu.stat before, cpu.stat after.
def read_cpu_linux(stat_before, stat_after, clock1, clock2, *levels)
  Dir.mktmpdir do |dir|
    stat = write(dir, "stat", stat_before)
    cgroups = levels.each_slice(3).each_with_index.map do |(cpu_max, before, _), i|
      FileUtils.mkdir_p(File.join(dir, i.to_s)).first.tap do |cg|
        write(cg, "cpu.max", cpu_max)
        write(cg, "cpu.stat", before)
      end
    end
    clock = [clock1, clock2]
    slept = 0
    sleeper = lambda do |_|
      slept += 1
      stat_after.nil? ? FileUtils.rm_f(stat) : File.binwrite(stat, stat_after)
      levels.each_slice(3).zip(cgroups) do |(_, _, after), cg|
        after.nil? ? FileUtils.rm_f(File.join(cg, "cpu.stat")) : File.binwrite(File.join(cg, "cpu.stat"), after)
      end
    end
    cpu = FlowLoad.read_cpu(platform: "x86_64-linux", sleep: sleeper, clock: -> { clock.shift }, proc_stat_path: stat, cgroups: cgroups)
    "#{show(cpu)}|slept #{slept}"
  end
end

# meminfo, /proc pressure, then per cgroup: memory.max, memory.current,
# memory.stat, memory.pressure.
def read_mem_linux(meminfo, pressure, *levels)
  Dir.mktmpdir do |dir|
    cgroups = levels.each_slice(4).each_with_index.map do |files, i|
      FileUtils.mkdir_p(File.join(dir, i.to_s)).first.tap do |cg|
        %w[memory.max memory.current memory.stat memory.pressure].zip(files) { |name, text| write(cg, name, text) }
      end
    end
    show(FlowLoad.read_mem(platform: "x86_64-linux", meminfo_path: write(dir, "meminfo", meminfo),
                           proc_pressure_path: write(dir, "pressure", pressure), cgroups: cgroups))
  end
end

File.foreach(ARGV.fetch(0), chomp: true) do |line|
  name, *args = line.split("\t", -1)
  puts call(name, args.map { |a| arg(a) })
end
