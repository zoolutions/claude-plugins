# frozen_string_literal: true

# Writes tools/internal/rubyish/testdata/glob_cases.json: {pattern, path,
# expected} triples, where expected is what Ruby's
# File.fnmatch?(pattern, path, FNM_PATHNAME | FNM_EXTGLOB | FNM_DOTMATCH)
# answers. Run once with Ruby 3.4 from the repository root; the output is
# committed. Removed with the Ruby scripts (#74); the generated file stays.
#
#   ruby tools/parity/gen_glob_cases.rb
require "json"

FLAGS = File::FNM_PATHNAME | File::FNM_EXTGLOB | File::FNM_DOTMATCH
abort "gen_glob_cases.rb: run it with Ruby 3.4 (the oracle the committed file was made with), not #{RUBY_VERSION}" unless RUBY_VERSION.start_with?("3.4.")
OUT = File.expand_path("../internal/rubyish/testdata/glob_cases.json", __dir__)

hand = [
  ["docs/**/*", "docs/a/b.md"], ["docs/**/*", "docs/b.md"], ["docs/**/*", "docsx/b.md"],
  ["**/*.md", "README.md"], ["**/*.md", "app/models/MEMORY.md"], ["**/*", "a"], ["**/*", ".a/b"],
  ["app/models/{account,posting}.rb", "app/models/posting.rb"], ["app/models/{account,posting}.rb", "app/models/user.rb"],
  [".i18n-state/**/*", ".i18n-state/a/b.json"], ["config/deploy*.yml", "config/deploy.ma-staging.yml"],
  ["config/*.yml", "config/locales/en.yml"], ["app/models/account.rb", "app/models/account.rb"],
  ["{a,b", "{a,b"], ["{a,b", "a"], ["a}", "a}"], ["{a,{b,c}}", "c"], ["{a,{b,c}}", "{b,c}"], ["{}", ""], ["{}", "{}"],
  ["{,a}", ""], ["{,a}", "a"], ["{a,}b", "b"], ["\\{a}", "{a}"], ["\\{a,b}", "a"], ["{a\\,b,c}", "a,b"], ["{a\\}b,c}", "a}b"],
  ["[a-c]", "b"], ["[c-a]", "b"], ["[c-a]", "c"], ["[!a]", "b"], ["[^a]", "a"], ["[]a]", "]"], ["[a", "a"], ["[a", "[a"],
  ["[\\]]", "]"], ["[a-]", "-"], ["[-a]", "-"], ["[/]", "/"], ["a[/]b", "a/b"], ["*", ".a"], ["*", "a/b"], ["?", "/"],
  ["a/*", "a/"], ["a/", "a/"], ["a/**", "a/b"], ["**", "a/b"], ["**/", "a/"], ["***/a", "x/a"], ["**/**/a", "a"],
  ["a/**/b", "a/b"], ["a/**/b", "a/x/y/b"], ["a**/b", "ax/b"], ["a**/b", "a/x/b"], ["**a/b", "xa/b"], ["\\*", "*"],
  ["\\*", "a"], ["a\\", "a"], ["a\\", "a\\"], ["\\", "\\"], ["é", "é"], ["?", "é"], ["[é]", "é"], ["[a-é]", "b"],
  ["[a-é]", "ü"], ["*.{md,MD}", "x.MD"], ["*.md", "X.MD"], ["a//b", "a//b"], ["a//b", "a/b"], ["a/*/b", "a//b"],
  ["", ""], ["", "a"], ["*", ""], ["**/*", ""], ["/a", "/a"], ["/**/a", "/a"], ["a/.", "a/."], ["./a", "a"],
]

atoms = ["*", "**", "**/", "?", "[a-c]", "[!a]", "[^b]", "[]a]", "{a,b}", "{a,{b,c}}", "{,x}", "\\*", "\\?", "\\[", ".",
         "/", "a", "b", "c", "x", ".md", "docs", "{", "}", ",", "[", "]", "-", "é", "\\", "**/*", "{a,b/c}", "[/]"]
segments = ["a", "b", "c", "x", ".a", "docs", "x.md", "é", "*", "{a}", "[", "a]b", "-", "ab", "abc", "a.md", "b.MD", ",", ""]
rng = Random.new(69)
random = Array.new(560) do
  pattern = Array.new(1 + rng.rand(5)) { atoms.sample(random: rng) }.join
  path = Array.new(1 + rng.rand(4)) { segments.sample(random: rng) }.join("/")
  [pattern, path]
end
# Keep each random pattern's best case: half of them matching, when Ruby
# finds a path that does.
matching = Array.new(120) do
  pattern = Array.new(1 + rng.rand(4)) { atoms.sample(random: rng) }.join
  path = (0...200).lazy.map { Array.new(1 + rng.rand(3)) { segments.sample(random: rng) }.join("/") }
                  .find { |candidate| File.fnmatch?(pattern, candidate, FLAGS) }
  path && [pattern, path]
end.compact

cases = (hand + random + matching).uniq.map do |pattern, path|
  { "pattern" => pattern, "path" => path, "expected" => File.fnmatch?(pattern, path, FLAGS) }
end
File.write(OUT, "#{JSON.pretty_generate(cases)}\n")
puts "#{cases.size} cases (#{cases.count { |c| c['expected'] }} matching) → #{OUT}"
