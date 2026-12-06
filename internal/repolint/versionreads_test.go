package repolint

import (
	"reflect"
	"testing"
)

func TestVersionReadsFixtures(t *testing.T) {
	// testdata/versionreads: internal/cli/bad.go reads version.Version (the one finding);
	// internal/version/ok.go is the owning package; internal/cli/comment.go only mentions it in a
	// comment; internal/cli/set_test.go is a test, which may set it.
	got, err := VersionReads("testdata/versionreads")
	if err != nil {
		t.Fatalf("VersionReads: %v", err)
	}
	want := []TagFinding{{"internal/cli/bad.go", "uses version.Version: call version.Release() or version.Info()"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("VersionReads = %v, want %v", got, want)
	}
}

func TestRepoVersionReads(t *testing.T) {
	got, err := VersionReads("../..")
	if err != nil {
		t.Fatalf("VersionReads: %v", err)
	}
	for _, f := range got {
		t.Errorf("%s: %s", f.Path, f.Msg)
	}
}
