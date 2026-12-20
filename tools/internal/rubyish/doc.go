// Package rubyish holds the Ruby-compatible behaviour a ported tool needs for
// parity with the script it replaces. Each port adds only the helper its tool
// calls, with tests that pin Ruby's answers, so no helper exists that no tool
// uses.
//
// budget brought: OptionParser (Parse, Integer, with its completion and
// built-ins), the json gem 3.3's strict JSON.parse (ParseJSON), String#scrub,
// #strip, #split and #downcase (Scrub, Strip, Split, SplitString, Downcase),
// format("%.1f") as Ruby rounds it (FormatFixed), Ruby's regexp classes where
// Go's differ (Ws for \s, Space for [[:space:]], IsWord and AsciiWords for a
// Unicode-aware \b), the locale that decides ARGV's encoding (UTF8Locale),
// and Time.local with TZ as the C library reads it (LocalZone, Zone.Unix).
//
// effort brought: a Hash that keeps insertion order (Hash, NewHash) and
// JSON.parse into it (ParseJSONHash, NumberValue), JSON.generate and
// pretty_generate with the json gem 3.3's float digits (GenerateJSON,
// PrettyJSON, JSONFloat), Float#to_s and Float#round (FloatToS, Round,
// RoundToInteger), and OptionParser's flags, descriptions, per-value checks
// and repeated options (Opt.Flag, Opt.Desc, Opt.Check, Parsed.Lists).
//
// load brought: Kernel#Float and Kernel#Integer on a String (KernelFloat,
// KernelInteger), Integer#to_f (ToF), String#inspect (Inspect, with Onigmo's
// Print table in printRanges), ARGV's encoding (ArgvEncoding) and the
// composed path Dir.pwd returns on macOS (NormalizeOSPath, the one use of
// golang.org/x/text: CoreFoundation's NFC differs for Hangul, three Tibetan
// marks and the newest compositions, as ospath.go lists).
package rubyish
