package update

import (
	"fmt"
	"strings"
)

// Label is a version the way people read it: "0.2.1 Beta" for v0.2.1, and
// "0.2.2 Dev" for a build on the way there. Only for showing, everything else
// uses the real version.
func Label(version string) string {
	if v, ok := parseVersion(version); ok {
		number := fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
		if v[0] == 0 {
			return number + " Beta"
		}
		return number
	}
	// Between tags Go adds the time and the commit, and +dirty for changes
	// that aren't in one.
	release, _, _ := strings.Cut(version, "+")
	release, _, _ = strings.Cut(release, "-")
	if v, ok := parseVersion(release); ok && v != [3]int{} {
		return fmt.Sprintf("%d.%d.%d Dev", v[0], v[1], v[2])
	}
	return "Dev"
}
