package cleanup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var tokenPattern = regexp.MustCompile(`\A[0-9a-f]{12}\z`)

// tokenOf binds a confirmation to what was shown: any change to the path,
// HEAD, branch, class, reasons or ignored files makes another token.
func tokenOf(real, head, branch, class string, reasons []string, ignored []ignoredFile) string {
	sorted := slices.Sorted(slices.Values(reasons))
	var b strings.Builder
	fmt.Fprintf(&b, "%q %q %q %q %q\n", real, head, branch, class, sorted)
	b.WriteString(fingerprint(ignored))
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])[:12]
}

// fingerprint is each ignored file's name, size and times. The change time
// tells an edit that kept the size and set the mtime back.
func fingerprint(files []ignoredFile) string {
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "%q %d %d %d\n", f.Path, f.Size, f.Mtime.UnixNano(), f.Changed.UnixNano())
	}
	return b.String()
}
