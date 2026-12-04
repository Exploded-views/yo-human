// Package version holds build metadata, set at link time with -ldflags -X, and falls back to the
// build info Go embeds when the linker set nothing.
package version

import "runtime/debug"

var (
	// Version is the release version, or "dev" for an unversioned build.
	Version = "dev"
	// Commit is the short git SHA the binary was built from.
	Commit = "none"
)

// noCommit is Commit's value when the linker did not set it.
const noCommit = "none"

// commitLen is how many hex digits of the revision Info reports.
const commitLen = 12

// readBuildInfo is debug.ReadBuildInfo, a seam for tests.
var readBuildInfo = debug.ReadBuildInfo

// Info returns the release and the commit to print. A build with link-time values (a release)
// returns them unchanged. Any other build reads Go's build info. With a VCS revision (a build in
// a checkout, whose Main.Version is only a pseudo-version) the release stays Version and the
// commit is the first 12 hex digits of the revision, with "-dirty" when the tree was modified.
// With no revision, a real module version (go install module@vX, which carries no VCS settings)
// is the release; otherwise nothing is known and Version and Commit stand.
func Info() (release, commit string) {
	if Commit != noCommit {
		return Version, Commit
	}
	bi, ok := readBuildInfo()
	if !ok {
		return Version, Commit
	}
	if c := vcsCommit(bi); c != noCommit {
		return Version, c
	}
	if v := bi.Main.Version; v != "" && v != "(devel)" {
		return v, Commit
	}
	return Version, Commit
}

// Release is the release Info reports. It is what every surface other than the version commands
// reports as the version (the MCP serverInfo, the channel user agent).
func Release() string {
	release, _ := Info()
	return release
}

// vcsCommit names the commit in bi, or "none" when bi records no revision.
func vcsCommit(bi *debug.BuildInfo) string {
	var rev string
	var modified bool
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if rev == "" {
		return noCommit
	}
	rev = rev[:min(len(rev), commitLen)]
	if modified {
		rev += "-dirty"
	}
	return rev
}
