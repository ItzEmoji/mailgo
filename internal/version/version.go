// Package version holds build information that the build script sets with
// -ldflags.
package version

import (
	"fmt"
	"runtime/debug"
)

// These values are replaced at build time.
var (
	Version = "dev"
	Build   = "unknown" // the number of commits
	Commit  = "unknown"
	Date    = "unknown"
)

// init finds the version of a program that was built with "go install".
func init() {
	if info, ok := debug.ReadBuildInfo(); ok && Version == "dev" && Commit == "unknown" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		Version = info.Main.Version
	}
}

// String returns the build information in one line.
func String() string {
	return fmt.Sprintf("mailgo %s (build %s, commit %s, built %s)", Version, Build, Commit, Date)
}
