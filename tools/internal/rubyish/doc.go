// Package rubyish holds the Ruby-compatible behaviour a ported tool needs for
// parity with the script it replaces. Each port adds only the helper its tool
// calls, with tests that pin Ruby's answers, so no helper exists that no tool
// uses.
//
// budget brought: OptionParser (Parse, Integer), the json gem 3.3's strict
// JSON.parse (ParseJSON), String#scrub, #strip and #split (Scrub, Strip,
// Split, SplitString), and Ruby's regexp classes where Go's differ (Ws for
// \s, Space for [[:space:]], AsciiWords for a Unicode-aware \b).
package rubyish
