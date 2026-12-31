# tools

The Go source of the plugins' tools: one module, two binaries. Nothing here ships in a plugin: the
plugin cache copies only the plugin directories, so users get the binaries committed under each
plugin's `bin/` (flow's from the release its bump PR pins, machine's rebuilt by the PR that changes them).

| Path | What |
|---|---|
| `cmd/flow-tools` | the flow plugin's binary: `flow-tools <tool> [args]`, run through `plugins/flow/bin/flow-tools` |
| `cmd/machine-tools` | the machine plugin's binary: `machine-tools <command> [args]` (`report`, `reap`, `govern`, `status`, `run`, `log`, `worktrees`), committed per platform under `plugins/machine/bin` and run through its dispatcher there |
| `internal/cli` | the registry: a `Tool` per name, `--version`, `--tools`, usage and exit 2 for an unknown tool |
| `internal/sys` | `System`, everything a tool asks of the machine (commands, files, clock, environment), and `Real` |
| `internal/sys/sysfake` | `Fake`: scripted commands keyed by argv, in-memory files, a clock that moves on `Sleep`, every call recorded |
| `internal/rubyish` | the Ruby-compatible helpers a port needs for parity: OptionParser (switches with and without an argument, an Array acceptor), the json gem's strict parse, `scrub`, `strip`, `split`, `chomp`, `each_line`, `downcase`, `format("%.1f")`, `Float()` and `Integer()` as `Kernel` parses a string, `Integer#to_f`, `String#inspect`, `File.fnmatch`, `File.expand_path`, `File.join`, `Pathname#cleanpath`, `Dir.pwd`'s composed path on macOS, the locale that sets ARGV's encoding, `Time.local` with `TZ` as the C library reads it, an ordered Hash, `JSON.generate` and `pretty_generate`, `Float#to_s` and `#round` |
| `internal/rubyre` | Ruby (Onigmo) regexps translated to regexp2 with Ruby's meaning, or rejected with the construct named; the Unicode tables it needs are generated from Ruby 3.4 (`parity/gen_rubyre_classes.rb`) |
| `internal/effort` | `effort.rb` (`flow-tools effort`), and the part budget shares: the `## Estimate` table, its ranges, the hours text, `Time.iso8601` |
| `internal/effort/corpus` | effort's command-line corpus: synthetic transcript trees and the stub `git` and `gh` answers its parity job and golden replay run on |
| `internal/cleanup` | `machine-tools worktrees`: classes, tokens and removal, on top of `internal/worktrees`' verdicts. Not a port: no Ruby script, no parity |
| `internal/<tool>` | one package per ported tool |
| `parity/<tool>` | the tool against its Ruby script on the same inputs (build tag `parity`) |

## Tests

From the repository root:

```bash
(cd tools && go vet ./... && go test ./...)
sh test/launcher_test.sh                      # the launcher
sh test/tools_lock_test.sh                    # the release's tools.lock scripts
sh test/machine_dispatcher_test.sh            # plugins/machine/bin/machine-tools
sh test/machine_procname_test.sh              # ps names the binary `machine <command>`
sh tools/parity/real_test.sh                  # real.sh's own diffing, on stub tools
.github/scripts/build-machine-tools.sh --check   # the committed machine binaries equal a rebuild
```

CI runs them on ubuntu and macOS, and cross-builds `flow-tools` for windows/amd64 and linux/arm64;
a change under `tools/` also runs the release build for all nine binaries
([`RELEASING.md`](RELEASING.md)).

## Adding a tool

1. Write `internal/<tool>` test-first: table-driven tests against `sysfake.Fake`, never the real
   machine. A method `sys.System` lacks is added to the interface, `Real` and the fake, with a test.
2. Register it in `cmd/flow-tools/main.go` (`cmd/machine-tools/main.go` for the machine plugin)
   under the name the launcher uses.
3. Run it before any release carries it: `FLOW_TOOLS_DEV=1 plugins/flow/bin/flow-tools <tool> …`
   builds this module and runs a flow tool; `(cd tools && go run ./cmd/machine-tools <tool> …)`
   runs a machine tool.
4. Leave `plugins/flow/tools.lock` and `plugins/flow/bin` alone. The tools release workflow
   ([`RELEASING.md`](RELEASING.md)) pushes a bump branch that lists the tools the released binary
   registers (`flow-tools --tools`) and commits the four released binaries; until a merged bump
   names the tool, the launcher runs its Ruby script.

## Parity

A port matches its Ruby script's stdout and exit code, and the arguments it gives `gh`, on every
input its parity test tries. Where it cannot, the tool's package comment names how it differs.
The parity job runs them with Ruby 3.4 and the json gem 3.3.0 (`gem install json -v 3.3.0`):

```bash
(cd tools && go test -tags parity ./parity/budget -run TestParity -v -count=1 -timeout 40m)
(cd tools && go test -tags parity ./parity/rigor -v -count=1 -timeout 40m)
(cd tools && go test -tags parity ./parity/effort -v -count=1 -timeout 40m)
(cd tools && go test -tags parity ./parity/load -v -count=1)
(cd tools && go test -tags parity ./parity/snapshot -v -count=1 -timeout 40m)
(cd tools && go test -tags parity ./parity/worktrees -v -count=1 -timeout 40m)
```

budget, effort and load print their case count and 0 mismatches; rigor, snapshot and worktrees log their case counts and fail on any difference. Ported: `budget`, `effort`, `load`, `rigor`, `snapshot`, `worktrees`.

effort's job runs both on every case of `internal/effort/corpus` with a stub `git` and `gh` on
`PATH` that log their arguments and stdin (the `--write` body included), and compares stdout, the
exit code and that log; it also runs `parity/effort_driver.rb` on over 4,000 calls of the pure
helpers. `-update` writes Ruby's answers to `internal/effort/testdata/golden`, which the plain
`go test` replays without Ruby. effort's gaps are in its package comment (`internal/effort/doc.go`).

budget differs from the script in three places:
- stderr: there is no `Did you mean?` hint after an invalid option, and a warned error names Go's
  error rather than Ruby's class.
- `--version=NAME`, where NAME is a constant Ruby has loaded (`JSON`, `Time`): Ruby prints that
  constant's version on stdout and exits 0; the port reports `no version found` and exits 1.
- A zoneless start stamp under a POSIX TZ string that is rule-less, malformed or degenerate. Other
  strings are read as each C library reads them; past that, glibc and macOS each have their own
  grammar and quirks, which the port does not chase. Examples: no rules (`XYZ5ABC`), where the C
  library borrows its `posixrules` file; half a rule (`EST5EDT,M3.2.0`); DST all year, before 1970; an
  offset of more than 24 hours; a string glibc rejects (`ABC1:`), which glibc still reads near
  the epoch.

`load` is compared at two levels. `parity/load/load_driver.rb` and its Go twin run one corpus of
calls to the script's functions (parsers, `check`, `options`, the readers over in-memory files and
scripted commands) and print one line each; on macOS the command line runs too, against stub
`sysctl`, `iostat` and `df`, and their arguments and `LC_ALL` are compared with stdout, stderr and
the exit code. On any OS, `TestCLIEncodings` runs both on the real machine under a UTF-8 and the C
locale with arguments past ASCII and compares which runs raise. It differs from the script in five places (the `load` package comment says more):
- a raise that reaches `main` (an argument that is not valid in ARGV's encoding): both exit 1 with
  nothing on stdout, and Ruby prints its backtrace where the port prints one line.
- a locale whose codeset is neither UTF-8 nor ASCII (ISO-8859-1, EUC-JP): the port reads it as C,
  which changes how a warning shows a byte past ASCII and whether such an argument raises.
- `Etc.nprocessors` is `runtime.NumCPU`: on macOS they differ only when a CPU is offline.
- a command found only through Ruby's lookup (PATH unset, a relative PATH entry, a script without
  `#!`): the port reads that signal as unknown.
- a NUL byte in `/proc/self/cgroup`'s path, which the kernel never writes.

`sh tools/parity/machine.sh` runs `machine.rb` and `machine-tools` on the same command lines against
stubbed `ps`, `lsof`, `sysctl` and friends (fixture pids from 5,000,000 up, so no signal reaches a
process), then once on the live process table, and prints `parity: identical`. `RUBY=/usr/bin/ruby`
checks it against the Ruby the machine's schedules run today.

### Real data

`sh tools/parity/real.sh` runs every Ruby script and the binaries it builds from this checkout on
this machine's own inputs: every clone under `PARITY_ROOTS` (default `~/Code`), the last 20 merged
PRs and 30 issues of this repository through `gh`, each PR's diff in a scratch clone, and the live
process table and load. It compares stdout, the exit code and the parsed JSON (stderr wording is each
port's documented gap), prints `ok` or `DIFF` per case and ends `parity: <n> cases, <m> differences`.
Fields that move between two runs are masked on both sides, and the run lists them: `age_seconds`,
`idle_seconds` (and the Active column of `worktrees --all`'s table, which takes a minute to print),
the age column of `machine report`'s text,
effort's `measured_at`, `load`'s figures, and `machine status`'s counts. A case
whose Ruby answer moves between runs is retried; one that moves on every try (`moving`) runs again
after the rest, `PARITY_SETTLE` seconds later, and is `unsettled` if it still does. A missing input is
a `skip`, and a case both sides fail with no output is `empty`: each fails the run, an unsettled one
too, unless `PARITY_ALLOW_SKIP` names a skipped tool. It is read-only and writes only under its temp
directory, apart from go's telemetry counters, which its `go env` reads may bump in the user's
config directory. `tools/parity/diff.sh` is the diff helper it shares with `machine.sh`.

`parity/rigor` runs `rigor.rb` and `flow-tools rigor` in the same git repositories (`TestParity`), and
fuzzes the two pieces Ruby lends it against a Ruby oracle (`oracle.rb`): random signal patterns on
random lines (`TestRegexpFuzz`), random globs on random paths (`TestGlobFuzz`) and random rigor files
(`TestConfigFuzz`).
`RIGOR_FUZZ_SEED`, `RIGOR_FUZZ_SCALE` and `RIGOR_FUZZ_ATOMS` widen a local run. Fixed corpora from Ruby
run in `go test ./...`: `internal/rubyre/testdata/signal_patterns.json`,
`internal/rubyish/testdata/glob_cases.json` and `internal/rigor/testdata/yaml_cases.json`, each
written by its `parity/gen_*.rb` with Ruby 3.4's default gems. Rigor differs from the script here:
- A signal pattern regexp2 cannot match as Onigmo does is rejected (`not supported: <construct>`;
  `plugins/flow/README.md` lists them), so a rigor file Ruby reads may be critical here, never the
  reverse. Matching stops after 2 s per line. A pattern Ruby crashes on (Onigmo aborts on some
  `\k<name>` after an empty branch) is rejected too.
- YAML: the rigor file goes through yaml.v3, with guards (`internal/rigor/yamlguard.go`) for what
  libyaml refuses and yaml.v3 does not, so a file Psych refuses is never loaded. A few files Psych
  loads are refused (`plugins/flow/README.md` lists them). `TestConfigFuzz` checks both directions
  and logs the libyaml version Ruby links, which can differ between machines.
- Error text: a YAML syntax error is yaml.v3's, not libyaml's, and a pattern both refuse may be worded
  differently than Onigmo words it. stderr messages start with `flow-tools rigor:`; the usage banner after a usage error is printed bare, as the script prints it.
- A non-UTF-8 locale: Ruby fails on a non-ASCII path from stdin or a non-ASCII `--config` name
  (critical); the port reads them as UTF-8 bytes and classifies them. A non-ASCII `--labels` value
  there matches the same label in the rigor file, which Ruby's differing encodings never match.
- `sort_by(&:path)` is stable here and not stable in Ruby. With `--since`, the reasons for one path
  changed in two commits may come in a different order.

`parity/snapshot` builds each repository state twice, one copy per side, with the commit dates
fixed so a snapshot recorded on either side has the same sha, and compares every command of the
scenario byte for byte (paths aside), under UTF-8, C and `POSIXLY_CORRECT`, without git and in a
removed working directory. snapshot differs from the script on stderr only: messages start with
`flow-tools snapshot:`, and where Ruby dies with a backtrace (git cannot start, the working
directory is gone, an argument or a git message invalid in the locale's encoding) the port prints
one line, both exiting 1; a locale whose codeset is neither UTF-8 nor ASCII is read as C.

`parity/worktrees` builds one root of clones, one of them with a worktree in every state (merged,
squashed, ahead, dirty, locked, prunable, mid-merge, holding an ignored `.env`, named with a space,
a glob character or a newline), dangling folders and links beside them, and runs both sides on it:
`--repo` and `--all`, text and `--json`, under ten `gh` and `lsof` answers from stubs on `PATH`
(`lsof` names its caller first), a C locale, launchers with spaces and non-ASCII bytes, and the
option parser's abbreviations and errors. Every time it shows is fixed, so idle is 0 on both sides.
worktrees differs from the script on stderr (`flow-tools worktrees:` and one line where Ruby prints
a backtrace), on the prune line when `FLOW_TOOLS_LAUNCHER` is unset, and in the cases its package
comment (`internal/worktrees/doc.go`) lists. `sys.Real.Realpath` asks the kernel on macOS
(`F_GETPATH`, from `golang.org/x/sys/unix`), so a name comes back as the disk spells it, as Ruby's
`File.realpath` gives it.
