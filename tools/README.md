# tools

The Go source of the plugins' tools: one module, two binaries. Nothing here ships in a plugin: the
plugin cache copies only the plugin directories, so users get the released binaries.

| Path | What |
|---|---|
| `cmd/flow-tools` | the flow plugin's binary: `flow-tools <tool> [args]`, run through `plugins/flow/bin/flow-tools` |
| `cmd/machine-tools` | the machine plugin's binary: `machine-tools <command> [args]` (`report`, `reap`, `govern`, `status`, `run`, `log`), committed per platform under `plugins/machine/bin` and run through its dispatcher there |
| `internal/cli` | the registry: a `Tool` per name, `--version`, `--tools`, usage and exit 2 for an unknown tool |
| `internal/sys` | `System`, everything a tool asks of the machine (commands, files, clock, environment), and `Real` |
| `internal/sys/sysfake` | `Fake`: scripted commands keyed by argv, in-memory files, a clock that moves on `Sleep`, every call recorded |
| `internal/rubyish` | the Ruby-compatible helpers a port needs for parity; empty until a port adds one |
| `internal/<tool>` | one package per ported tool |

## Tests

From the repository root:

```bash
(cd tools && go vet ./... && go test ./...)
sh test/launcher_test.sh                      # the launcher
sh test/tools_lock_test.sh                    # the release's tools.lock scripts
sh test/machine_dispatcher_test.sh            # plugins/machine/bin/machine-tools
sh test/machine_procname_test.sh              # ps names the binary `machine <command>`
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
4. Leave `plugins/flow/tools.lock` alone. The tools release workflow ([`RELEASING.md`](RELEASING.md))
   opens a bump PR that lists the tools the released binary registers (`flow-tools --tools`);
   until a merged bump names the tool, the launcher runs its Ruby script.

## Parity

`sh tools/parity/machine.sh` runs `machine.rb` and `machine-tools` on the same command lines against
stubbed `ps`, `lsof`, `sysctl` and friends (fixture pids from 5,000,000 up, so no signal reaches a
process), then once on the live process table, and prints `parity: identical`. `RUBY=/usr/bin/ruby`
checks it against the Ruby the machine's schedules run today.
