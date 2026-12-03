// Package version holds build metadata, set at link time with -ldflags -X.
package version

import "runtime/debug"

var (
	// Version is the release version, or "dev" for an unversioned build.
	Version = "dev"
	// Commit is the short git SHA the binary was built from.
	Commit = "none"
)

// readBuildInfo is debug.ReadBuildInfo, a seam for tests.
var readBuildInfo = debug.ReadBuildInfo

// Info returns the release and the commit. Stub for the RED commit (#98).
func Info() (release, commit string) {
	return Version, Commit
}
