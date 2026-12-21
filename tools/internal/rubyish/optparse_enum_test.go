package rubyish

import "testing"

// Each row is what Ruby 3.4's OptionParser did with `o.on("--branch NAME")`
// and `o.on("--tier TIER", %w[light standard critical])`: the value is
// completed against the list, case-sensitively, and stored completed.
func TestParseEnumMatchesOptionParser(t *testing.T) {
	spec := Spec{Opts: []Opt{{Name: "branch", Arg: "NAME"}, {Name: "tier", Arg: "TIER", Enum: []string{"light", "standard", "critical"}}},
		Prog: "prog", Banner: "usage: prog", UTF8: true}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--tier", "crit"}, `ok tier=critical rest=[]`},
		{[]string{"--tier", "s"}, `ok tier=standard rest=[]`},
		{[]string{"--tier", "st"}, `ok tier=standard rest=[]`},
		{[]string{"--tier", "critical"}, `ok tier=critical rest=[]`},
		{[]string{"--tier", "ST"}, `error invalid argument: --tier ST`},
		{[]string{"--tier", "CRIT"}, `error invalid argument: --tier CRIT`},
		{[]string{"--tier", ""}, `error ambiguous argument: --tier `},
		{[]string{"--tier=l"}, `ok tier=light rest=[]`},
		{[]string{"--tier=x"}, `error invalid argument: --tier=x`},
		{[]string{"--tier=crit=x"}, `error invalid argument: --tier=crit=x`},
		{[]string{"-t", "s"}, `ok tier=standard rest=[]`},
		{[]string{"-tcrit"}, `ok tier=critical rest=[]`},
		{[]string{"-t=crit"}, `error invalid argument: -t=crit`},
		{[]string{"--ti", "light"}, `ok tier=light rest=[]`},
		{[]string{"--tier", "light", "--tier", "crit"}, `ok tier=critical rest=[]`},
		{[]string{"--tier", "cr*"}, `error invalid argument: --tier cr*`},
		{[]string{"--tier", "s t"}, `error invalid argument: --tier s t`},
		{[]string{"--tier", "stand-ard"}, `error invalid argument: --tier stand-ard`},
		{[]string{"--tier", "criticalx"}, `error invalid argument: --tier criticalx`},
		{[]string{"--tier"}, `error missing argument: --tier`},
		{[]string{"--tier="}, `error ambiguous argument: --tier=`},
	} {
		if got := describe(Parse(tc.args, spec)); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.args, got, tc.want)
		}
	}
}
