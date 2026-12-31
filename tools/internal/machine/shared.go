package machine

// What `machine-tools worktrees` (internal/cleanup) shares with these
// commands, so the two agree on what an agent session, an ancestor and a
// duration are.

// IsAgentCommand is whether a command line is an agent's command-line tool.
func IsAgentCommand(command string) bool { return claude.MatchString(command) }

// Ancestors is self and its parents up to (not including) PID 1.
func Ancestors(rows []Row, self int) map[int]bool { return ancestors(index(rows), self) }

// ParseDuration reads "90", "30m", "6h", "2d" as seconds.
func ParseDuration(text string) (int64, error) {
	d, err := duration(text)
	if err != nil {
		return 0, err
	}
	return bigClamp(d), nil
}

// Age is a duration in its largest whole unit: 5d, 3h, 30m, 5s.
func Age(seconds int64) string { return age(seconds) }

// ScratchRoots is clean_scratch_roots in <configDir>/machine/config.json.
func ScratchRoots(configDir string) []string {
	return configList(configDir, "clean_scratch_roots", nil)
}
