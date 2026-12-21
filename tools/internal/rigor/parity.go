package rigor

// Syntax reports whether the YAML parser raised the error (Psych::SyntaxError
// in Ruby), whose wording is yaml.v3's here.
func (e *ConfigError) Syntax() bool { return e.syntax }

// ConfigRules is parse_config's result in the shape the parity oracle prints
// it: per tier its paths, labels and [pattern, paths] signals, plus default.
func ConfigRules(text, path string) (map[string]any, error) {
	rs, err := parseConfig(text, path)
	if err != nil {
		return nil, err
	}
	got := map[string]any{"default": rs.def}
	for _, tier := range Tiers {
		sec := rs.tiers[tier]
		signals := [][]any{}
		for _, s := range sec.signals {
			signals = append(signals, []any{s.source, orEmpty(s.scope)})
		}
		got[tier] = map[string]any{"paths": orEmpty(sec.paths), "labels": orEmpty(sec.labels), "signals": signals}
	}
	return got, nil
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
