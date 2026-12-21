package sys

// Writable is true where nothing runs yet: Windows has no access(2).
func (Real) Writable(string) bool { return true }
