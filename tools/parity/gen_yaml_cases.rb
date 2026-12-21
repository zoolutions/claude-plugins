# frozen_string_literal: true

# Writes tools/internal/rigor/testdata/yaml_cases.json: rigor files and what
# FlowRigor.parse_config makes of each (the rules, or the error and whether
# Psych's parser raised it). Run with Ruby 3.4 and its default gems (psych
# 5.2), as CI has them; the output is committed.
#
#   GEM_HOME=/nonexistent GEM_PATH=$(ruby -e 'print Gem.default_dir') \
#     ruby tools/parity/gen_yaml_cases.rb
require "json"
require_relative "../../plugins/flow/skills/lfg/rigor"

abort "gen_yaml_cases.rb: run it with Ruby 3.4 (the oracle the committed file was made with), not #{RUBY_VERSION}" unless RUBY_VERSION.start_with?("3.4.")
OUT = File.expand_path("../internal/rigor/testdata/yaml_cases.json", __dir__)

SCALARS = [
  "1", "1.0", "1.", ".5", "+.5", "-1", "+1", "-0", "0", "00", "010", "08", "0x1", "0x1f", "0b1", "0b1_0", "0o1",
  "1_0", "1__0", "1_", "1,000", "1,000.5", "1_0.5", "1e5", "1.5e5", "1.5e+5", "1.0e+5", "1E+5", "1.e+5", ".e+5",
  "1:30", "-1:30", "1:30.5", "1:30:15", "1:60", "99999999999999999999", "1.7976931348623157e+309",
  "12345678901234567890.5", "0.1", "1.10", "100.0", "1e16", ".", "+.", "-.", ".inf", "-.Inf", "+.INF", ".NaN",
  "yes", "Yes", "YES", "no", "No", "on", "ON", "off", "Off", "true", "True", "TRUE", "false", "y", "n", "Y", "N",
  "~", "null", "Null", "NULL", "nul", "", "''", "\"\"", "\"1\"", "'1'", "\"yes\"", ":sym", ":\"sym\"", ":",
  "2024-01-01", "2024-1-1", "2024-13-01", "2024-02-30", "2024-01-01 10:00:00", "2024-01-01T10:00:00Z",
  "light", "standard", "critical", "Light", "light ", "\"light \"", "!!str 1", "!!str light", "!!float 1",
  "!!float abc", "!!int \"2\"", "!foo bar", "!foo \"1\"", "!!binary aGk=", "!ruby/sym foo", "!ruby/regexp /a/",
  "!ruby/object:Foo {}", "!ruby/struct:S {}", "!!set {a: 1}", "!!omap [a: 1]", "!ruby/class String",
  "[light]", "{a: 1}", "[]", "{}", "*a", "&a 1", "\"a\\nb\"", "'a''b'", "|\n  light\n", ">\n  light\n",
  "@x", "`x`", "%x", "a: b", "- a", "? a", "#c", "light #c", "light#c", "\"\\u00e9\"", "é", "\"\\x00\"",
  "<<", "=", "!", "! a", "!<tag:yaml.org,2002:str> 1"
].freeze

LISTS = [
  "[\"docs/**\"]", "[\"a\", \"b\"]", "[]", "~", "\"docs/**\"", "[1]", "[\"\"]", "[docs/**]", "{}", "[\"a\", ~]",
  "[\"a\\u0000b\"]", "\n    - docs/\n    - \"**/*.md\"", "\n    - a\n    -\n", "[!!str 1]", "[\"x\", [\"y\"]]"
].freeze

SIGNALS = [
  "[\"with_lock\"]", "with_lock", "[with_lock, \"_cents\\\\b\"]", "[{pattern: x}]", "[{pattern: x, paths: [\"app/**\"]}]",
  "[{pattern: x, paths: a}]", "[{paths: 1}]", "[{pattern: \"\"}]", "[{pattern: 1}]", "[{pattern: x, other: 1}]",
  "{pattern: x}", "{}", "[[x]]", "[\"a(\"]", "[\"a++\"]", "[\"(?<n>a)\\\\k<n>\"]", "[\"[[:alpha:]]\"]", "1", "~",
  "[\"\\\\p{Lu}\"]", "[\"(?i)password\"]", "[x, ~]", "\n    - with_lock\n    - pattern: x\n      paths: [a]\n"
].freeze

def hand_cases
  base = "version: 1\ndefault: light\n"
  cases = [
    "", "#only a comment\n", "---\n", "--- \n...\n", "version: 1\n", "default: light\n", base,
    "\uFEFF#{base}", base.gsub("\n", "\r\n"), "#{base}--- [b\n", "--- a\n--- [b\n", "[1, 2]\n", "light\n", "1\n",
    "#{base}light: []\n", "#{base}light: 1\n", "#{base}light: ~\n", "#{base}light: false\n", "#{base}light: true\n",
    "#{base}light:\n  other: 1\n", "#{base}light:\n  paths: [a]\n  x: 1\n  y: 2\n", "#{base}extra: 1\n",
    "#{base}~: 1\n2: x\n[a, b]: c\n{d: e}: f\n1.5: g\ntrue: h\n", "version: 2\nversion: 1\ndefault: light\n",
    "version: 1\ndefault: light\ndefault: critical\n", "base: &b {default: light}\n<<: *b\nversion: 1\n",
    "<<: {version: 1, default: light}\n", "<<: [{version: 1}, {default: light}]\n", "<<: [{version: 2}, {version: 1}]\ndefault: light\n",
    "<<: [1, 2]\nversion: 1\ndefault: light\n", "<<: 1\nversion: 1\ndefault: light\n", "!!str <<: {a: 1}\nversion: 1\ndefault: light\n",
    "\"<<\": {version: 1, default: light}\n", "version: 1\ndefault: light\n<<: {critical: {paths: [a]}}\n",
    "version: 1\ndefault: light\ncritical:\n  <<: {paths: [a]}\n", "a: *b\n", "a: &x 1\n", "a: &x 1\nb: *x\n",
    "version: 1\ndefault: [standard\n", "version: 1\ndefault: \"light\n", "version: 1\n default: light\n",
    "version: 1\ndefault:\tlight\n", "\tversion: 1\n", "version: 1\ndefault: light\nlight:\n\tpaths: []\n",
    "version: 1\ndefault: light\n...\nmore\n", "%YAML 1.1\n---\nversion: 1\ndefault: light\n",
    "%TAG !e! tag:example.com,2000:\n---\nversion: 1\ndefault: !e!foo light\n", "version: 1\ndefault: !<!> light\n",
    "? version\n: 1\n? default\n: light\n", "{version: 1, default: light}\n", "{version: 1, default: light, light: {paths: [\"**\"]}}\n",
    "version: 1\ndefault: light\ncritical:\n  paths: [\"a\\u0000b\"]\n", "version: 1\ndefault: light\nlight: {paths: [x], paths: [y]}\n",
    "version: 1\ndefault: >-\n  light\n", "version: 1\ndefault: |-\n  light\n", "version: 1\ndefault: |\n  light\n",
    "version: 1\ndefault: light\n\n\n", "version: 1\ndefault:\n  light\n", "version: 1\ndefault: li\n  ght\n",
    "version: 1\ndefault: n\n\n  no\n", "version: 1\ndefault: x\n\n  no\n", "version:\n  1\ndefault: light\n",
    "version: 1 # one\ndefault: light # tier\n", "version: '1'\ndefault: light\n", "version: \"1\"\ndefault: light\n",
    "version: 1\ndefault: 'light'\n", "version: 1\ndefault: \"light\"\n", "version: 1\ndefault: light\nlight: {}\n",
    "version: 1\ndefault: light\ncritical:\n  labels: [risk:high, \"a,b\"]\n", "version: 1\ndefault: light\ncritical:\n  labels: risk\n",
    "version: 1\ndefault: light\nstandard:\n  signals:\n", "version: 1\ndefault: light\nstandard:\n  signals: []\n",
    "version: 1\ndefault: light\nstandard:\n  signals: [\"(?i)with_lock\", \"\\\\bfoo\\\\b\"]\n",
    "version: 1\ndefault: light\nstandard:\n  signals: [\"a{,2}\", \"\\\\h+\", \"[a-z&&[^aeiou]]\"]\n",
    "version: 0x1\ndefault: light\n", "version: 1_0\ndefault: light\n", "version: +1\ndefault: light\n",
    "version: 01\ndefault: light\n", "version: 1.0e+0\ndefault: light\n", "version: 0:01\ndefault: light\n",
    "version: 1\ndefault: light\nlight: &l {paths: [a]}\n", "version: 1\ndefault: light\nlight: !!map {paths: [a]}\n",
    "version: 1\ndefault: light\nlight: !foo {paths: [a]}\n", "version: 1\ndefault: light\nlight:\n  paths: !!seq [a]\n",
    "version: 1\ndefault: light\nlight:\n  paths: !foo [a]\n", "version: 1\ndefault: light\nlight:\n  paths: !ruby/array:Foo [a]\n",
    "version: 1\ndefault: light\nlight: !ruby/hash:Foo {paths: [a]}\n", "version: 1\ndefault: light\nlight: !ruby/object {}\n",
    "version: 1\ndefault: light\nlight:\n  paths: [!!str 1, !!str 2]\n", "version: 1\ndefault: light\nlight:\n  paths: [1.5]\n",
    "version: 1\ndefault: light\nlight:\n  paths: [\"\\xC3\"]\n", "version: 1\ndefault: light\nlight:\n  paths: ['it''s']\n"
  ] + libyaml_cases
  SCALARS.each do |s|
    cases << "version: #{s}\ndefault: light\n"
    cases << "version: 1\ndefault: #{s}\n"
    cases << "version: 1\ndefault: light\n#{s}: 1\n"
  end
  LISTS.each do |l|
    cases << "version: 1\ndefault: light\nlight:\n  paths: #{l}\n"
    cases << "version: 1\ndefault: light\ncritical:\n  labels: #{l}\n"
  end
  SIGNALS.each { |s| cases << "version: 1\ndefault: light\nstandard:\n  signals: #{s}\n" }
  cases
end

# Where yaml.v3 and libyaml part ways: ":" before a flow indicator, "?" in a
# flow scalar, tabs before a comment, tags glued to a flow indicator,
# directives, escapes and later documents.
def libyaml_cases
  base = "version: 1\ndefault: light\n"
  values = ["[x:]", "[risk:, high]", "[a:b]", "[a::]", "{x:}", "[!!str a:]", "[a\n    b:]", "[\"a\":]", "['a':, b]",
            "[a:?]", "[a:[b]]", "[a:{b: c}]", "[a:#]", "[:]", "[a, :x]", "[app/pay?.rb]", "[colou?r]", "[? a]", "[a ?b]",
            "[a?]", "[a, \n%1]", "[\"a\\/b\"]", "[\"a\\_b\", \"\\N\", \"\\e\", \"\\L\", \"\\P\", \"\\ \"]",
            "![a]", "!!str {paths: [a]}", "!!str {}", "!!str {str: a}", "!a{paths: [a]}", "[!a]", "[!!str]", "[!a,b]",
            "[!t, b !t, !t ,]", "!t,b x", "&a !t\n  [b]", "[a,\n\tb]", "[\"a\\'b\"]", "!!str \"a\\'b\"", "&x \"\\'\"", "[\"a\\\"\\'\"]", "\"a\n  \\'b\"", "\"\\\\'\""]
  cases = values.flat_map { |v| ["#{base}light:\n  paths: #{v}\n", "#{base}light: #{v}\n"] }
  cases + [
    "#{base}light:\n  signals:\n  # was:\n\t# - with_lock\n", "#{base}\t# c\n", "#{base}# a\n\t# c\n",
    "#{base}light:\n\t# c\n  paths: [a]\n", "#{base}light:\n  paths:\n  # c\n\t# d\n    - a\n",
    "version: 1\t# c\ndefault: light\n", "#{base}  \t# c\n", "#{base}\t\n", "#{base}light:\n  paths:\n    -\ta\n",
    "#{base}light:\n  paths: |\n    \ta\n", "#{base}light:\t{paths: [a]}\n", "#{base}light:\n  paths: [a]\t\n",
    "%YAML 1.2\n---\n#{base}", "%YAML 1.0\n---\n#{base}", "%YAML 1.3\n---\n#{base}", "%YAML 2.0\n---\n#{base}",
    "%YAML 1.02\n---\n#{base}", "%YAML 1.1\n%YAML 1.1\n---\n#{base}", "%YAML  1.2 # c\n---\n#{base}",
    "%YAML\t1.2\n---\n#{base}", "%FOO bar\n---\n#{base}", "# c\n%YAML 1.2\n\n---\n#{base}", "%YAML 1.2\n#{base}",
    "...\n%YAML 1.2\n---\n#{base}", "%YAML 1.2\n--- #{base}", "\uFEFF%YAML 1.2\n---\n#{base}",
    "#{base}---\n**\\/\n", "#{base}...\n'\n", "#{base}---\n\t#!a\n", "#{base}---\n\"\n", "---\n#{base}---\n[\n",
    "--- #{base}--- [b\n", "#{base}...\n...\n[\n", "---\n---\n[\n", "#{base}---x\n", "#{base}--- \n[\n",
    "#{base}---\t\n[\n", "#{base}light: \"a\n---\n\"\n", "#{base}light: |\n  a\n---\n[\n", "\uFEFF---\n#{base}",
    "\uFEFF#{base}---\n[\n", "#{base}...x\n", "#{base}light: [a,\n...\n]\n"
  ] + line_break_cases + tag_cases
end

# Line breaks libyaml counts besides "\n", and characters its reader refuses
# anywhere in the file, the later documents included.
def line_break_cases
  base = "version: 1\ndefault: light\n"
  breaks = ["\r", "\r\n", "\u0085", "\u2028", "\u2029"]
  cases = breaks.flat_map do |br|
    ["#{base}# a#{br}\t# b\n", "version: 1#{br}default: light#{br}critical:#{br}  labels: [\"it\\'s\"]#{br}",
     "#{base}light:#{br}  paths: [a]#{br}\t# c\n", "version: 1#{br}default: light#{br}light:#{br}  paths: [\"a\"]#{br}",
     "%YAML 1.2#{br}---#{br}#{base}", "#{base}light:#{br}  paths: [x:]#{br}", "#{base}light: {paths: [\"a\",#{br}  \"b\\'\"]}\n"]
  end
  controls = ["\f", "\u0000", "\e", "\u007F", "\u0080", "\u009F", "\uFFFE", "\uFFFF", "\v", "\b", "\uFEFF", "\u00A0", "\uD7FF", "\uE000"]
  cases + controls.flat_map do |c|
    ["#{base}---\n#{c}\n", "#{base}...\n#{c}\n", "#{base}# #{c}\n", "#{base}light:\n  paths: [\"#{c}\"]\n"]
  end
end

# Tags through %TAG handles, and the non-specific "!" on quoted scalars.
def tag_cases
  base = "version: 1\ndefault: light\n"
  ["%TAG !e! tag:x,1:\n---\n#{base}light: !e!a,b\n  paths: [x]\n", "%TAG ! tag:x,1:\n---\n#{base}light: !a,b\n  paths: [x]\n",
   "%TAG !! tag:x,1:\n---\n#{base}light: !!a,b\n  paths: [x]\n", "%TAG !e! tag:x,1:\n---\n#{base}light: !e!a\n  paths: [x]\n",
   "%TAG !e! tag:x,1:\n---\n#{base}light:\n  paths: [!e!a,b]\n", "%TAG !e! tag:x,1:\n---\n#{base}light:\n  paths: [!e!a[b]]\n",
   "#{base}critical:\n  labels: [! \"1\"]\n", "#{base}light:\n  paths: [! 'true']\n", "version: ! '1'\ndefault: light\n",
   "version: 1\ndefault: ! \"light\"\n", "version: 1\ndefault: ! light\n", "#{base}critical:\n  labels: [! \"a\"]\n",
   "#{base}critical:\n  labels: [&x ! \"1\"]\n", "#{base}critical:\n  labels: [! &x \"1\"]\n", "#{base}critical:\n  labels:\n    - !\n      \"1\"\n",
   "#{base}critical:\n  labels: [! \"~\"]\n", "#{base}critical:\n  labels: [! '']\n", "#{base}light: ! {paths: [a]}\n",
   "#{base}light:\n  paths: ! [a]\n", "#{base}light: !<!> {paths: [a]}\n", "#{base}light:\n  paths: [!<!> \"1\"]\n",
   "#{base}light:\n  paths: [!<tag:yaml.org,2002:str> 1]\n", "#{base}light:\n  paths: [!<a,b> x]\n", "#{base}light:\n  paths: [!<a> x]\n",
   "#{base}light:\n  paths: [!a!b x]\n", "#{base}light:\n  paths: [! a]\n", "#{base}light:\n  paths: [!\"a\"]\n",
   "#{base}critical:\n  labels:\n    - &a # c\n      \"it\\'s\"\n", "#{base}critical:\n  labels:\n    - !!str # c\n      \"it\\'s\"\n",
   "#{base}critical:\n  labels:\n    - &a\n      # c\n      \"it\\'s\"\n", "#{base}critical:\n  labels: [&a #c\n   \"it\\'s\"]\n",
   "#{base}critical:\n  labels: [!!str &a # c\n    \"it\\'s\"]\n", "#{base}critical:\n  labels:\n    - &a # c\n      \"ok\"\n",
   "#{base}critical:\n  labels: [!<%21> \"1\"]\n", "#{base}light:\n  paths: [!<%21> 'true']\n", "version: !<%21> '1'\ndefault: light\n",
   "#{base}critical:\n  labels: [!<%21%21> \"1\"]\n", "#{base}critical:\n  labels: [!%21 \"1\"]\n", "#{base}critical:\n  labels: [!<%2> \"1\"]\n",
   "#{base}critical:\n  labels: [!<tag:yaml.org,2002:%73tr> 1]\n", "#{base}critical:\n  labels: [!!%73tr 1]\n",
   "#{base}critical:\n  labels: [&a, ! \"1\"]\n", "#{base}critical:\n  labels: [!, \"1\"]\n"]
end

def random_cases(count)
  rng = Random.new(69)
  keys = %w[version default light standard critical paths labels signals pattern extra << ~ 1]
  Array.new(count) do
    lines = []
    rng.rand(1..4).times do
      key = keys.sample(random: rng)
      value =
        case rng.rand(4)
        when 0 then SCALARS.sample(random: rng)
        when 1 then LISTS.sample(random: rng)
        when 2 then SIGNALS.sample(random: rng)
        else "\n  #{keys.sample(random: rng)}: #{(SCALARS + LISTS).sample(random: rng)}"
        end
      lines << "#{key}: #{value}"
    end
    head = rng.rand(3).zero? ? "" : "version: 1\ndefault: #{%w[light standard critical].sample(random: rng)}\n"
    head + lines.join("\n") + "\n"
  end
end

results = (hand_cases + random_cases(600)).uniq.map do |text|
  rules = FlowRigor.parse_config(text, "cfg.yml")
  { "yaml" => text, "rules" => FlowRigor::TIERS.to_h { |tier|
    r = rules[tier]
    [tier, { "paths" => r[:paths], "labels" => r[:labels], "signals" => r[:signals].map { |s| [s.source, s.scope] } }]
  }.merge("default" => rules[:default]) }
rescue StandardError => e
  syntax = e.cause.is_a?(Psych::SyntaxError) || e.is_a?(Psych::SyntaxError)
  { "yaml" => text, "error" => e.message.scrub, "syntax" => syntax }
end
File.write(OUT, "#{JSON.pretty_generate(results)}\n")
puts "#{results.size} rigor files (#{results.count { |r| r['error'] }} errors) → #{OUT}"
