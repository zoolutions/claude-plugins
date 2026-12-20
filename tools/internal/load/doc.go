// Package load is skills/follow-through/load.rb in Go: is this machine
// busy? It samples CPU use over one second, reads the memory still
// available, the memory pressure, the free disk and the load average, and
// prints one line; exit 3 is busy, 0 is ok or unknown.
//
//	cpu 57% · mem 45% free · disk 61% free · load 39.5/12 — ok
//
// Each function is the script's function of the same name, with the
// script's keyword arguments in an Env. stdout, the exit code and the
// commands it runs match the script on every input the parity job
// (tools/parity/load) tries: Ruby's Float() and Integer() are ported by
// hand (rubyish.KernelFloat, rubyish.KernelInteger), integers stay
// math/big, and a Ruby raise is an error, which a rescue turns into nil
// and main into exit 1. Where they differ:
//
//   - stderr of a raise that reaches main: Ruby prints its backtrace, the
//     port one line ("load.rb: invalid byte sequence in UTF-8
//     (ArgumentError)"). Both exit 1 with nothing on stdout.
//   - ARGV's encoding comes from the locale as rubyish.UTF8Locale reads it:
//     UTF-8, else BINARY for an argument past ASCII. A locale with another
//     codeset (ISO-8859-1, EUC-JP) is read as C, which changes how a
//     warning inspects such an argument and whether one invalid in that
//     codeset raises.
//   - Etc.nprocessors is runtime.NumCPU: both count the CPUs the process may
//     run on under Linux (sched_getaffinity); on macOS Ruby asks for the
//     online CPUs (_SC_NPROCESSORS_ONLN) and Go for hw.ncpu, the same
//     number unless a CPU is offline. Neither reads a cgroup: cores does.
//   - a command is found as os/exec finds it: with PATH unset, through a
//     relative PATH entry, or a script without "#!", the port reads that
//     signal as unknown where Ruby runs it (its default PATH, the entry,
//     /bin/sh).
//   - a NUL byte in /proc/self/cgroup's path, which the kernel never
//     writes: Ruby's File.join raises and the CPU and memory signals are
//     unknown; the port reads the cgroup files.
package load
