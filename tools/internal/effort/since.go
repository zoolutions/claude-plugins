package effort

import (
	"regexp"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// sinceRe is the --since/--until forms the port reads: a date, or a date
// and a time (seconds and a fraction optional) after a T or a space, with a
// Z or a ±hh[[:]mm] offset or none; spaces around it.
var sinceRe = regexp.MustCompile(`(?i)\A` + rubyish.Ws + `*([0-9]{4}-[0-9]{2}-[0-9]{2})(?:[T ]([0-9]{2}:[0-9]{2})(:[0-9]{2}(?:\.[0-9]+)?)?(Z|[+-][0-9]{2}(?::?[0-9]{2})?)?)?` + rubyish.Ws + `*\z`)

// ParseTimeArg reads a --since or --until value as Ruby's Time.parse reads
// the same forms: an offset is applied field by field, a day past the
// month's end rolls over, 24:00 is the next day, a time without a zone is
// local. Every other form (`Oct 18`, `10:00`, `yesterday`), which
// Time.parse would guess at, is refused.
func ParseTimeArg(s string, local rubyish.Zone) (time.Time, bool) {
	m := sinceRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	clock, secs, zone := m[2], m[3], m[4]
	if clock == "" {
		clock = "00:00"
	}
	if secs == "" {
		secs = ":00"
	}
	return ParseISO8601(m[1]+"T"+clock+secs+zone, local)
}
