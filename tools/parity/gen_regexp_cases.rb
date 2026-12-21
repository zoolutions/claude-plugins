# frozen_string_literal: true

# Writes tools/internal/rubyre/testdata/signal_patterns.json: each pattern
# Regexp.new reads (or "error"), and whether it matches each line. Run once
# with Ruby 3.4 from the repository root; the output is committed. Removed
# with the Ruby scripts (#74); the generated file stays.
#
#   ruby tools/parity/gen_regexp_cases.rb
require "json"

abort "gen_regexp_cases.rb: run it with Ruby 3.4 (the oracle the committed file was made with), not #{RUBY_VERSION}" unless RUBY_VERSION.start_with?("3.4.")
OUT = File.expand_path("../internal/rubyre/testdata/signal_patterns.json", __dir__)

LINES = [
  "", "a", "A", "aa", "ab", "aB", "abc", "aab", "aaa", "aaaa", "b", "c", "C", "x", "xx", "with_lock", "WITH_LOCK",
  "self.with_lock do", "amount_cents = 1", "amount_cents_total", "café x", "café", "naïve", "x²", "xⅫ", "é", "É",
  "ſ", "s", "S", "ss", "SS", "ß", "ẞ", "ﬆ", "ﬅ", "ﬃ", "ﬀ", "ﬁ", "ﬂ", "st", "ffi", "fi", "k", "K", "\u212A",
  "password", "PASSWORD", "paßword", "pa\u00DFword", "İ", "i", "ı", " ", "\t", "\v", "\f", "\r", "\u00A0", "\u3000",
  "a b", "a\tb", "ab ", " ab", "0", "9", "٣", "０", "f", "F", "g", "G", "_", "-", "]", "[", "{", "}", "{,}", "a{,}",
  "a{1,2", "a{,2}", "{2}", "\\", "\"", "'", "a.b", "a-b", "a]b", "\0", "\x01", "\e", "\b", "\a", "𝒳", "😀",
  "a\u0301", "\u0915\u093F", "x\u0301", "日本", "αβγ", "ΑΒΓ", "#", "a#b", "(", ")", "|", "a|b", "^", "$", "*",
  "?", "+", "xyy", "xyx", "xx", "abe", "abcd", "bcd", "de", "aab", "ab\r", "line\r", "\u2028", "\u0085",
  "gsub(/x/, 'y')", "def call; end", "SELECT * FROM t", "rescue => e", "eval(params[:x])", "`rm -rf`",
  "ſt", "ſs", "ſa", "\u212Aa", "\u212A\u212A", "aſt", "ſé", "a\u212Aa", "ſecret_x", "paſsword =", "aſ1bcdef", "ſx", "\u212Ak", "\u212Ax",
  "\u212Aéé", "ſ😀😀", "ſt😀", "ſ😀", "\u212Aé", "ſtéé", "ſté", "\u212A😀",
  "ſecret_KEYS", "\u212Akk1ab", "ſkip CI!", "ſſ1x", "ſſk", "export API_KEY=1", "1A", "XPASSWORD", "1K", "XSS", "xſ", "xS",
  "\u212A\u212A\u212A\u212A1abc", "\u212Akk12ab", "\u212Akkxab", "AaAAA", "x \u212AEkk ", "ſtx", "API_KEY", "AWS_SECRET", "x ſecret", "ſxx", "\u212Aaa", "ſ..", "ſecret=", "ſecret =", "\u212Aey", "ſecret", "k\u212Aex", "\u212Aex\u212Aex", "xſt", "ſk_live_abc", "ſkip ci", "ſ1x", "\u212Ax", "\u212Ae", "ſk_a", "\u212A.a", "ſtx", "ſt", "ſtt", "ſxy", "\u212Axy", "ax", "xxx", "yx", "ſyt", "_ax", "_a_", "\u212Ayt", "ſtyt", "_x", "aaba", "aaaab", "aaaaa", "abab", "aab"
].freeze

PATTERNS = [
  # rigor's own and typical signals
  "with_lock", "_cents\\b", "(?i)password", "eval\\(", "\\bSELECT\\b", "rescue\\s*=>", "`.*`", "\\.(gsub|sub)\\(",
  # anchors and boundaries
  "^a", "a$", "\\Aa", "a\\z", "a\\Z", "\\ba", "a\\b", "\\Ba", "caf\\b", "x\\b", "\\B", "\\b", "^$", "\\A\\z", "^", "$",
  # character classes
  "\\w", "\\W", "\\d", "\\D", "\\s", "\\S", "\\h", "\\H", "[\\w]", "[^\\w]", "[\\W]", "[\\s]", "[\\h-]", "[\\H]",
  "\\A\\w+\\z", "\\A\\s\\z", "\\A[[:space:]]\\z", "[[:alpha:]]", "[[:digit:]]", "[[:alnum:]]", "[[:upper:]]",
  "[[:lower:]]", "[[:punct:]]", "[[:xdigit:]]", "[[:word:]]", "[[:^alpha:]]", "[[:blank:]]", "[[:cntrl:]]",
  "\\p{L}", "\\p{Lu}", "\\p{Ll}", "\\p{N}", "\\p{Nd}", "\\p{P}", "\\p{S}", "\\p{M}", "\\p{Z}", "\\p{^L}", "\\P{L}",
  "\\P{^L}", "\\p{Alpha}", "\\p{Word}", "\\p{alpha}", "\\p{Greek}", "\\pL", "[a-c]", "[^a-c]", "[]a]", "[^]a]",
  "[a-]", "[-a]", "[--a]", "[a-b-c]", "[\\w-a]", "[a-\\w]", "[z-a]", "[]", "[", "[a", "[[:foo:]]", "[[:alpha:]",
  "[[:alpha:]-z]", "[a[bc]]", "[^a[b]]", "[a[^b]]", "[a&&b]", "[a-z&&[^aeiou]]", "[\\b]", "[\\A]", "[\\n]", "[\\.]",
  "[\\]]", "[\\\\]", "[.]", "[$]", "[\\x41-\\x5a]", "[\\u0041-Z]", "[é]", "[^é]", "[α-ω]", ".", "\\A.\\z", "(?m).",
  "\\A(?m:.)\\z", "\\A..\\z",
  # quantifiers
  "a*", "a+", "a?", "\\Aa?\\z", "a{2}", "\\Aa{2}\\z", "a{2,}", "a{,2}", "\\Aa{,2}\\z", "a{1,2}", "a{,}", "\\Aa{,}\\z",
  "a{1,2", "{2}", "{,}", "x{2}", "a{3,1}", "a{100001}", "a{100000}", "a{01}", "a*?", "a+?", "a??", "a???", "a*??",
  "a++", "a*+", "a?+", "a+*", "a?*", "a**", "a{2}+", "\\Aa{2}+\\z", "\\Aa{2}?\\z", "\\Aa{2}??\\z", "\\Aa{2,2}?\\z",
  "\\Aa{2,3}?\\z", "a{2}{3}", "\\Aa{2}{3}\\z", "*a", "+a", "?a", "a|*b", "(*a)", "^*", "\\b+", "(?=a)*", "$?",
  # groups
  "(a)", "(?:a)", "(a)|b", "a|b", "a|", "|a", "(a|b)c", "()", "(?:)", "(", ")", "a)", "(a", "(?>a+)b", "(?>a*)a",
  "(?=a)", "(?!a)", "(?<=a)b", "(?<!a)b", "(?<=a|bc)d", "(?<=a(?:b|cd))e", "(?<=a{2})b", "(?<=a{1,2})b",
  "(?<=a+)b", "(?<=(a))b", "(?<!(a))b", "(?<=(?:ab|cd))e", "(?<=^a)b", "(?<=\\ba)b", "(?<=(?=a)a)b", "(?<=(?>a))b",
  "(?#comment)a", "a(?#x)b", "(?#x", "(?#a\\)b)", "(?~abc)", "(?(1)a|b)", "(?<n>a)\\k<n>", "(?'n'a)\\k'n'",
  "(?<n>x)(y)\\k<n>", "(?<n>x)\\1", "(?<n>x)\\k<1>", "(x)\\k<1>", "(x)\\k<-1>", "(?<a>x)(?<a>y)\\k<a>",
  "(?<é>x)", "(?<1a>x)", "(?<>x)", "\\k<n>(?<n>x)", "(?<n>x\\k<n>)",
  # backreferences and octal
  "(a)\\1", "(a)(b)\\2", "(a)\\2", "\\1(a)", "(a\\1)", "\\8", "\\10", "(a)\\10", "\\0", "\\012", "(?i)(a)\\1",
  # options
  "(?i)a", "(?i:a)b", "(?i)a(?-i)b", "(?i:a)(?-i)b", "a(?i)b|c", "(a(?i)b|c)d", "(?i)", "(?-i)a", "(?-)a", "(?)a",
  "(?i-:a)", "(?a)a", "(?u)\\w", "(?d)a", "(?--i)a", "(?q)a", "(?im)a.b", "(?x) a b ", "(?x)a\\ b", "(?x)a#c",
  "(?x)a#c\nb", "(?x)[ ]", "(?x)[a b]", "(?x)a\u00A0b", "(?x)a\vb", "(?x)a\tb", "(?x)a +", "(?x)a{1, 2}", "(?x)a{",
  "(?x: a ) b", "(?x)a(?-x) b", "(?x)a(?#c)b",
  # case folding
  "(?i)s", "(?i)k", "(?i)ss", "(?i)SS", "(?i)sS", "(?i)st", "(?i)ff", "(?i)fi", "(?i)fl", "(?i)ffi", "(?i)ffl",
  "(?i)sss", "(?i)\\Ass\\z", "(?i)s(?:s)", "(?i)s\\x73", "(?i)s\\u0073", "(?i)s(?#c)s", "(?i)s+s", "(?i)s{1}s",
  "(?i)[s]s", "(?i)s[s]", "(?i)[sS]s", "(?i:s)s", "(?i)s(?-i)s", "(?i)(?>ss)", "(?i)[a-z]", "(?i)[A-Z]", "(?i)[k]",
  "(?i)[^k]", "(?i)[^s]", "(?i)[^a-z]", "(?i)[\\x00-\\x7f]", "(?i)[^\\x00-\\x7f]", "(?i)\\w", "(?i)[\\w]",
  "(?i)\\W", "(?i)[\\W]", "(?i)\\S", "(?i)\\h", "(?i)[\\h]", "(?i)\\x41", "(?i)\\u004b", "(?i)i", "(?i)[i]",
  "(?i)é", "(?i)[é]", "(?i)ß", "(?i)\\p{Lu}", "(?i)[[:upper:]]", "(?i)a\\x73s", "(?i)\\bss\\b", "(?i)(?<=ss)b",
  "(?i)with_lock", "(?i)\\.save!",
  "(?i)[s][s]", "(?i)[s][s]s", "(?i)s[s]s", "(?i)f[f]i", "(?i)[f]fi", "(?i)[f]i", "(?i)s[t]", "(?i)[s]t",
  "(?i)[ss]s", "(?i)\\w{2}", "(?i)[a-z]{2}", "(?i)[st]{2}", "(?i)[sS]{2}", "(?i)[s]{2}", "(?i)(?:[s]){2}",
  "(?i)\\w+", "(?i)[a-z]{2,}", "(?i)\\w{2}s", "(?i)s{0}", "(?i)ss{0}s", "(?i)s{0}ss", "(?i)ss{1}", "(?i)s{1}",
  "(?i:s)t", "(?i:as)t", "(?i:s)[a-z]", "(?i:s).", "(?i)s(?-i)\\d", "(?i:s)(?:t)", "(?i:s)(?i:t)", "(?i)(?:a|s)t",
  "(?i)(?:s|a)t", "(?i)(?:s|a)+t", "(?i)(?:secret|token)_x", "(?i)(?:secret|token)", "(?i)password\\s*=",
  "(?i)pass(word)?", "(?i)as\\d+bcdef", "[a-z](?-i)(?i:k)a", "(?i:$\\d|S)é", "(?i)(?:[k]|a)k", "(?i:\\w)t",
  "(?i)s(?-i)t", "(?i:k)a", "(?i)ka", "(?i)(?:x|y)st", "x(?i:s)t", "(?i)[a-z]t", "(?i)s\\bxx", "(?i:s)tt",
  "(?i)\\x73x|y", "(?i)\\x73x|\\s", "(?i)sx|y", "(?i)\\x73+x|y", "(?i)\\x6bx|y", "(?i:\\x73)[s](?-i)", "(?i:k)[k]",
  "(?i)a|\\x73\\d", "(?i)\\x73x",
  "(?i)st{1,2}|K", "(?i)sx{1,2}|y", "(?i)sx{2}|y", "(?i)st?|y", "(?i)st+|y", "(?i)s\\x74|y", "(?i)s\\x78|y", "(?i)kt{1,2}|y",
  "(?i)st{1,2}", "(?i:s)x|k", "(?i)(?:password|secret)", "(?i)a(?:s|b)t", "(?i:as)x|k",
  "\\b(?i:k)é{2}", "(?i)[s](?-i)😀{2}", "(?i)st(?-i)😀", "(?i)s(?-i)😀", "(?i)k(?-i)é", "(?i)st(?-i)éé", "(?i:s)é", "(?i)st(?-i)é{2}", "(?i)s(?-i)(?:é){2}", "(?i)st(?-i)😀{1,2}",
  "(?i:secret)[_-](?-i:KEYS)", "(?i:kkk)\\dab", "(?i)kkkk[0-9](?-i:abc)", "(?i:skip)[ -]CI!", "(?i:kkk)(?:\\d|x)ab",
  "(?i:kkk)[0-9]{2}ab", "(?i)ss\\dx", "(?i)ssK{1,2}", "[A-Z_]+(?i:key)", "[^a]*(?i:a)", "[A-Z]+(?i:password)", "[^a]*(?i)a",
  "[^k]*(?i:k)", "\\d*(?i:a)", "(?i)[^a]*a", "[^a]*?(?i:a)", "[^a]{0,5}(?i:a)", "[A-Z]+(?i:ß)", "[^s]+(?i:s)", "[A-Z]+(?i:K)",
  "(?i:kkkk)\\dab", "(?i:secretkey)[_-]KEYS", "(?i:s)(?:é|😀)", "(?i)[s](?-i)$é|😀", "(?i:s)(?:é|x)", "(?i:s)[é😀]", "(?i)secret[_-]key", "(?i)s(?=t)", "a\\p{Upper}{1,}*(?i)\\x61\\S", "(?i)[k](?i)ekk $", "(?i)s[t]x", "(?i)\\x73tx",
  "[A-Z_]+(?=(?i:key))", "[A-Z_]*(?=(?i:secret))", "[A-Z]+(?i:(?=a))", "(?:[A-Z_]+)?(?i:key)", "(?:[A-Z]+){1}(?i:k)",
  "(?:[^a]*)?(?i:a)", "(?i)\\W+secret", "(?i)\\W*k", "(?i)password\\W+secret", "(?i)sx{2,}", "(?i)ka{2,}", "(?i)s\\.{2,}",
  "(?i)s(ecret\\s*=)", "(?i)(s)(ecret\\b)", "(?i)k(ey\\b)", "(?i)s(?i)ecret$", "(?i)s(?m)ecret\\b", "(?i)secret\\s*=", "(?i)(?=[k](e)[x])", "(?i)(?:[k]ex){1,2}", "(?i)(?:[k]ex)+", "(?i)(?=sx)", "(?i)x(?=[s]t)",
  "(?i:sk)(?:_live_\\w+|_test_\\w+)", "(?i:skip)(?: ci\\b.*| ci$)", "(?i)s(?:x{2,}|x{2,}y)", "(?i:s)(xa*|x)", "(?i:s)(?:x+|y+)",
  "(?=(?i:s)t)", "(?=(?i)s\\dx)", "(?=(?i)sx{2,})", "(?=(?i)k[x])", "\\b(?=(?i:k)e)",
  "(?i:sk)(?:_\\w+){1,3}", "(?i:k)(?:\\.\\w+){1,2}", "(?i:s)(?:tx+){1}", "(?i:s)(tx*){1,2}", "(?i)s(?:t{2,}){1}", "(?i)[s](?:tx+){1,3}",
  "(?=(?i:s)(?:tx+){1})", "(?i:s)(?:tx+)?", "(?i)(?<=sx)y", "(?<=(?i:s)t)x", "(?<=(?i)k[x])y", "(?<=(?i)s\\d)x",
  "(?i:s)(?:)*t", "(?i:s)(?:\\B)+t", "(?i:s)(?:(?=t))+t", "(?i:s)()*t", "(?i:s)(?:x{0})*t", "(?i:s)(?:(?:\\B)*){1,2}t",
  "(?:\\B|x){3}$", "(?:\\B|[xy]){2}$", "(?:(?=x)|x){3}$", "(?:()|x){3}$", "(?:x?){2}$", "(?:x?){3}", "(?:\\B|x)+{2}$", "(?i:s)(?:x*){0}t", "(?i:s)x*{0}t", "(?i:s)(?:\\w+){0}t", "(?i:s)(?:x*){0}yt", "\\Bx{0}.+x", "\\B(?:)*.+x", "\\B(?:\\B)+.+x", "\\B(?:x*){0}.+x", "(?:\\B)*\\B.+x", "\\Bx{0}.+_", "(?i:k)(?:(?:\\B)*t)?yt", "(?i:s)(?:(?:(?=.))*t)?yt", "\\B(?:.?)*x", "\\B(?:.{1})*x", "\\B(.?)*x", "(?m)\\z(?:.?)*", "\\B(?:.?){2,}x", "(?:\\B){0}.+x", "\\B{0}.+x", "(?=a){0}.+x", "(?:\\B){0}(?:\\B){0}.+x",
  "^(?>(?:(?:a|ab)+){2,}b?)$", "(?>(?:[ab]{2,4})+)b", "(?>(?<n>[ab]{2,4})+)b", "(?>(?:[ab]{2,4}){1,2})a", "(?>(?:(?:a|ab){2,4})+)a",
  "(?>(?:(?:a|ab)+){2})b", "(?>(?:(?:a|ab)+?){2,}?)b", "(?>((?:a|ab)+){2,})b", "(?>(?:a?)*)b", "(?>(?:(?:a|ab)?)+)b", "(?>(?:(?:)(?:a|ab)+){2})b", "(?>(?:(?:a|ab)+(?:)){2})b", "(?>(?:x{0}(?:a|ab)+){2})b", "(?>(?:(?:a|ab)+x{0}){2})b", "^(?>(?:(?:)(?:a|ab)+){2,}b?)$",
  # escapes
  "\\t", "\\n", "\\r", "\\f", "\\v", "\\a", "\\e", "\\x41", "\\x7", "\\x", "\\xff", "\\x{41}", "\\u00e9", "\\u0041",
  "\\ud800", "\\u{41}", "\\u{41 42}", "\\u12", "\\cA", "\\C-a", "\\M-a", "\\G", "\\K", "\\R", "\\X", "\\N", "\\O",
  "\\g<1>", "\\é", "\\y", "\\q", "\\o", "\\i", "\\.", "\\-", "\\ ", "\\#", "\\/", "\\\\", "a\\", "\\", "\\_",
  # literals
  "{", "}", "]", "a{", "a{b}", "a{1,2,3}", "é", "😀", "日本", "a\u0301", "x²", "\0",
  # backtracking
  "^(a+)+$", "(a|aa)+b", "(?=(a+))a*b\\1",
  # quirks the fuzz found (tools/parity/rigor/fuzz_test.go)
  "a(?#c)?b", "a(?#c){2}", "(?#c)?a", "(?<=\\z)a", "(?<!\\Z)a", "(?<=(?<=a)b)c", "(?<=(?=a)a)b", "(?<=(?>a))b",
  "(?i)s\\z", "(?i)[k]\\Z", "(?i)s{2}", "(?i)(?:as){2}", "(?i)ss{1}", "\\B.+_", "(?m)\\z.*", "\\b.*a",
  "(?:a(?x) )b", "[[a]-z]", "[[a]-\\w]", "\\s()\\1\\B", "(a)\\1", "\\k<n>(?<n>a)",
  "((?#c)?a)", "a{1,2}(?#c)?b", "a*(?#c)+a", "[a[x]-z]", "[x[a]-z]", "[a-c[x]-z]", "[\\w[x]-z]", "[a[x]--]", "\\k", "\\kx", "a\\k", "[\\k]", "\\k<", "\\k<a", "[a-&&b]", "[\\w-&&b]", "[a-&&]", "[^]\\Wa.-&&:]",
  "[^]\\p{^Lu}-&&]z", "[.-&&a]", "[[a]-&&b]", "[[:alpha:]-&&a]", "[]", "[]a", "[^]", "a[", "[", "[^", "x,>[", "[a&&", "(?<a-b>x)", "(?<1a>x)", "(?<a.b>x)", "(?<a)b>x)", "(?<a(b>x)",
  "(?< a>x)", "(?<-a>x)", "(?<a\\b>x)", "(?<)a>x)", "(?<a)", "(?<", "(?<1", "(?'a)b'x)", "(?'a>b'x)", "(?<>x)", "\\k<>", "[]]", "[]\\]", "[^]]", "?\\", "(\\", "(?", "(?i", "(?i-", "(?-", "(?i:", "(?#", "(?x", "(?z", "(?iz", "a(?", "(?i)(?", "(?'", "\\\\\\", "\\\\",
]

results = PATTERNS.map do |pattern|
  re = Regexp.new(pattern)
  { "pattern" => pattern, "ruby" => LINES.map { |line| re.match?(line) } }
rescue RegexpError => e
  { "pattern" => pattern, "ruby" => "error", "message" => e.message }
end
File.write(OUT, "#{JSON.pretty_generate({ 'lines' => LINES, 'patterns' => results })}\n")
puts "#{results.size} patterns × #{LINES.size} lines (#{results.count { |r| r['ruby'] == 'error' }} errors) → #{OUT}"
