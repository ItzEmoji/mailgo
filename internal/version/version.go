// Package version holds build information that the build script sets with
// -ldflags.
package version

import "fmt"

// These values are replaced at build time.
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

// String returns the build information in one line.
func String() string {
	return fmt.Sprintf("mailgo %s (commit %s, built %s)", Version, Commit, Date)
}
