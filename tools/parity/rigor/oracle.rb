# frozen_string_literal: true

# The Ruby side of the rigor fuzz (fuzz_test.go): one JSON request per line
# on stdin, one JSON answer per line on stdout.
#
#   {"op":"re","p":pattern,"l":[lines]}  → {"r":[bool...]} or {"e":message}
#   {"op":"fn","p":pattern,"s":[paths]}  → {"r":[bool...]} or {"e":message}
#   {"op":"cfg","t":yaml}                → {"r":{rules}} or {"e":message,"c":class,"s":syntax?}
#   {"op":"ver"}                         → {"r":"psych X, libyaml Y"}
require "json"
require_relative "../../../plugins/flow/skills/lfg/rigor"

$stdout.sync = true
$stdin.each_line do |line|
  req = JSON.parse(line)
  answer =
    begin
      case req["op"]
      when "re"
        re = Regexp.new(req["p"])
        { "r" => req["l"].map { |s| re.match?(s) } }
      when "fn"
        { "r" => req["s"].map { |s| File.fnmatch?(req["p"], s, FlowRigor::FLAGS) } }
      when "ver"
        { "r" => "psych #{Psych::VERSION}, libyaml #{Psych::LIBYAML_VERSION}" }
      when "cfg"
        rules = FlowRigor.parse_config(req["t"], "cfg.yml")
        { "r" => FlowRigor::TIERS.to_h { |tier|
          r = rules[tier]
          [tier, { "paths" => r[:paths], "labels" => r[:labels],
                   "signals" => r[:signals].map { |s| [s.source, s.scope] } }]
        }.merge("default" => rules[:default]) }
      end
    rescue StandardError => e
      { "e" => e.message, "c" => e.class.name, "s" => e.cause.is_a?(Psych::SyntaxError) }
    end
  puts(begin
    JSON.generate(answer)
  rescue StandardError => e
    JSON.generate({ "e" => "unprintable: #{e.class}", "c" => "Unprintable" })
  end)
end
