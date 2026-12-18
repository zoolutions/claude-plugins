# frozen_string_literal: true

# The oracle for effort's pure helpers: reads one JSON case per line,
# {"fn": name, "args": [...]}, and prints the case with Ruby's answer as
# "want". The parity job (tools/parity/effort, -update) feeds it the
# generated cases and commits the result as
# tools/internal/effort/testdata/golden/helpers.jsonl, which the plain
# `go test` replays. Not shipped. A Float answer is its IEEE bits in hex;
# an exception is "raise:<its class>".
require "json"
require "time"
require_relative "../../plugins/flow/skills/effort/effort"

def bits(float)
  [float].pack("G").unpack1("H*")
end

def answer(fn, args)
  case fn
  when "range_of" then (r = FlowEffort.range_of(args[0], hours: args[1])) && r.map { |f| bits(f) }
  when "deviation" then FlowEffort.deviation(args[0], args[1])
  when "range_text" then FlowEffort.range_text(args[0], args[1])
  when "hours_text" then FlowEffort.hours_text(args[0])
  when "tokens_text" then FlowEffort.tokens_text(args[0])
  when "size_deviation" then FlowEffort.size_deviation(args[0], args[1])
  when "mentions" then FlowEffort.mentions?(args[0], args[1])
  when "waits" then args[0] =~ FlowEffort::WAIT_COMMAND ? true : false
  when "commits" then args[0] =~ FlowEffort::COMMIT_COMMAND ? true : false
  when "round2" then bits(args[0].round(2))
  when "float_to_s" then args[0].to_s
  when "json_float" then JSON.generate([args[0]])
  when "verdict" then FlowEffort.verdict(args[0])
  when "mode" then FlowEffort.mode(args[0])
  when "problem_count" then FlowEffort.problem_count(args[0])
  when "splice" then FlowEffort.splice(args[0], args[1])
  when "origin_key" then FlowEffort.origin_key(args[0])
  when "slug" then FlowEffort.slug(args[0])
  when "parse_estimate" then (e = FlowEffort.parse_estimate(args[0])) && JSON.generate(e)
  when "read_data" then (d = FlowEffort.read_data(args[0])) && JSON.generate(d)
  when "active_seconds"
    lists = args[0].map do |rows|
      rows.map do |ms, assistant, waits, id|
        FlowEffort::Row.new(time: Time.at(Rational(ms, 1000)), assistant: assistant, waits: waits, usage_id: id)
      end
    end
    before = args[1] && Time.at(Rational(args[1], 1000))
    s = FlowEffort.active_seconds(lists, before: before)
    bits(s.to_f)
  when "time_parse"
    begin
      t = Time.parse(args[0])
      "#{t.to_i} #{t.nsec}"
    rescue ArgumentError
      "error"
    end
  else raise "unknown fn #{fn}"
  end
end

$stdout.sync = true
$stdin.each_line do |line|
  c = JSON.parse(line)
  c["want"] =
    begin
      answer(c["fn"], c["args"])
    rescue StandardError => e
      "raise:#{e.class}"
    end
  puts JSON.generate(c)
end
