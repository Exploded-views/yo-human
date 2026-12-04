package version

import (
	"runtime/debug"
	"testing"
)

// seam swaps the package vars and the build-info seam, restoring them when the test ends.
func seam(t *testing.T, ver, commit string, fn func() (*debug.BuildInfo, bool)) {
	t.Helper()
	ov, oc, or := Version, Commit, readBuildInfo
	t.Cleanup(func() { Version, Commit, readBuildInfo = ov, oc, or })
	Version, Commit, readBuildInfo = ver, commit, fn
}

func info(mainVersion string, settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
	return func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Main: debug.Module{Version: mainVersion}, Settings: settings}, true
	}
}

func set(k, v string) debug.BuildSetting { return debug.BuildSetting{Key: k, Value: v} }

const rev = "0123456789abcdef0123456789abcdef01234567"

func TestInfoKeepsLinkerValuesWithoutReadingBuildInfo(t *testing.T) {
	called := false
	seam(t, "v1.2.3", "abc123def456", func() (*debug.BuildInfo, bool) { called = true; return nil, false })
	r, c := Info()
	if r != "v1.2.3" || c != "abc123def456" || called {
		t.Fatalf("Info() = %q, %q, read build info %v; want v1.2.3, abc123def456, false", r, c, called)
	}
}

func TestReleaseIsInfosRelease(t *testing.T) {
	cases := []struct {
		name, ver, commit, want string
		fn                      func() (*debug.BuildInfo, bool)
	}{
		{"link-time values", "v1.2.3", "abc123def456", "v1.2.3", info("(devel)")},
		{"checkout with vcs revision", "dev", "none", "dev", info("(devel)", set("vcs.revision", rev))},
		{"go install module version", "dev", "none", "v1.2.3", info("v1.2.3")},
		{"no build info", "dev", "none", "dev", func() (*debug.BuildInfo, bool) { return nil, false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seam(t, tc.ver, tc.commit, tc.fn)
			wantRelease, _ := Info()
			if wantRelease != tc.want {
				t.Fatalf("test table: Info() release = %q, want %q", wantRelease, tc.want)
			}
			if got := Release(); got != wantRelease {
				t.Fatalf("Release() = %q; want Info's release %q", got, wantRelease)
			}
		})
	}
}

func TestInfoFromBuildInfo(t *testing.T) {
	cases := []struct {
		name, release, commit string
		fn                    func() (*debug.BuildInfo, bool)
	}{
		{"clean vcs build", "dev", "0123456789ab", info("(devel)", set("vcs.revision", rev), set("vcs.modified", "false"))},
		{"modified build", "dev", "0123456789ab-dirty", info("(devel)", set("vcs.revision", rev), set("vcs.modified", "true"))},
		{"short revision kept whole", "dev", "abc123", info("(devel)", set("vcs.revision", "abc123"))},
		{"module version wins without a revision", "v0.4.0", "none", info("v0.4.0")},
		{"pseudo main version with a revision stays dev", "dev", "bcfb11ff7c5a-dirty",
			info("v0.3.1-0.20261203175334-bcfb11ff7c5a+dirty", set("vcs.revision", "bcfb11ff7c5a0123456789abcdef0123456789ab"), set("vcs.modified", "true"))},
		{"devel stays dev", "dev", "none", info("(devel)")},
		{"empty main version stays dev", "dev", "none", info("")},
		{"no revision", "dev", "none", info("(devel)", set("vcs.modified", "true"))},
		{"no build info", "dev", "none", func() (*debug.BuildInfo, bool) { return nil, false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seam(t, "dev", "none", tc.fn)
			r, c := Info()
			if r != tc.release || c != tc.commit {
				t.Fatalf("Info() = %q, %q; want %q, %q", r, c, tc.release, tc.commit)
			}
		})
	}
}
