// Package rubyish holds the Ruby-compatible behaviour a ported tool needs for
// parity with the script it replaces: OptionParser-like flags, String#strip
// and #scrub, Float#round, the JSON gem's quirks, File.fnmatch?.
//
// It starts empty. Each port adds only the helper its tool calls, with tests
// that pin Ruby's behaviour, so no helper exists that no tool uses.
package rubyish
