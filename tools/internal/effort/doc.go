// Package effort is plugins/flow/skills/effort/effort.rb in Go: what a pull
// request (or a branch before it has one) cost, from Claude Code's
// transcripts on this machine and from GitHub through gh, against the
// estimate made before the work began. `flow-tools effort` runs it; budget
// shares its "## Estimate" table, ranges, hours text and ISO 8601 stamps.
//
// Its stdout, exit code and --json match the Ruby script's on every input
// the parity job (tools/parity/effort) tries, and so do the arguments and
// stdin it gives git and gh. It differs in these places:
//
//   - --since and --until read a documented set of forms, where Ruby's
//     Time.parse guesses at anything: a date (2026-10-18), or a date and a
//     time after a T or a space, seconds and a fraction optional, with a Z,
//     a ±hh:mm, ±hhmm or ±hh offset, or none (local time). Any other value
//     (`Oct 18`, `10:00`, `yesterday`) exits 1, as Ruby does on a value it
//     cannot read. Of the forms read, a fraction finer than a nanosecond is
//     cut there (Ruby keeps it exactly), and second 60 in an hour a zone
//     repeats lands in the other offset than Ruby's.
//   - stderr: its wording differs. -h prints Ruby's banner unchanged, so it
//     still says effort.rb.
//   - Ruby crashes with a backtrace on an unreadable transcript, .meta.json
//     or --estimate file, a .meta.json holding a number, true or an Array
//     (null, false and a string it reads, and so does the port), gh output
//     that is JSON but not an object (or holds a commit, comment or issue
//     reference that is neither an object nor a string), a carried estimate
//     it cannot render, a size that is not XS–XL; the port prints
//     `effort: <what>` and exits 1, after the same git and gh calls, except
//     that a PR's headRefName that is truthy but not a string stops it before
//     `git rev-parse`, where Ruby stops after. Ruby does not crash where
//     gh's value is `false` or a JSON string: it reads no PR, no issue data,
//     no issue, or an empty body.
//   - A --branch or --session id that is not ASCII crashes Ruby on the first
//     transcript holding a byte that is not ASCII; the port exits 1 there
//     too (#84).
//   - A token count that is true, false, an Array or a Hash (Ruby raises
//     NoMethodError on to_i) counts 0; one past int64 saturates. A token
//     count of 1e400 reads as an infinite Float and exits 1, as Ruby's
//     FloatDomainError does.
//   - A transcript field Claude Code writes as a string or a number (a
//     command, a model, an agent type) that holds an Array or a Hash, and a
//     Hash in a text block, is read as its JSON text, not Ruby's inspect (a
//     text block's Array is joined as Ruby joins it); token lines whose
//     models are not all strings sort by that text.
//   - Globs: a projects directory, or a --session id, containing glob
//     characters (`*`, `?`, `[`, `{`) is matched literally; Ruby expands
//     them. A projects directory written with trailing slashes is read
//     without them. `~user` in a --session path is not expanded. On a
//     case-insensitive disk, a --session id or projects
//     directory spelled otherwise than on disk keeps its typed spelling,
//     where Ruby's glob returns the on-disk one: a file found both ways is
//     then held twice or once where Ruby holds it once or twice.
//   - Under a locale that is not UTF-8, an argument that is not ASCII.
//   - With HOME unset, the home is the passwd entry; a release build (no
//     cgo) on Linux reads /etc/passwd only, so a user known only through
//     NSS (LDAP, sssd) gets "/.claude/projects" where Ruby finds the home.
package effort
