package repolint

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeGo writes body to rel under root, creating its directories.
func writeGo(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVersionReadsAnAliasAndSortsByPath(t *testing.T) {
	root := t.TempDir()
	writeGo(t, root, "internal/z/z.go", "package z\n\nimport \"example.com/m/internal/version\"\n\nvar V = version.Version\n")
	writeGo(t, root, "internal/a/a.go", "package a\n\nimport v \"example.com/m/internal/version\"\n\nvar V = v.Version\n")
	writeGo(t, root, "internal/b/b.go", "package b\n\nimport _ \"example.com/m/internal/version\"\n\nvar version struct{ Version string }\nvar V = version.Version\n")
	got, err := VersionReads(root)
	if err != nil {
		t.Fatalf("VersionReads: %v", err)
	}
	want := []TagFinding{{"internal/a/a.go", versionReadMsg}, {"internal/z/z.go", versionReadMsg}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("VersionReads = %v, want %v", got, want)
	}
}

func TestVersionReadsAnUnparsableFileIsAnError(t *testing.T) {
	root := t.TempDir()
	writeGo(t, root, "internal/x/x.go", "package x\n\nfunc {\n")
	if _, err := VersionReads(root); err == nil {
		t.Error("VersionReads on an unparsable file returned no error")
	}
}

func TestVersionReadsAnUnreadableFileIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	root := t.TempDir()
	writeGo(t, root, "internal/x/x.go", "package x\n")
	p := filepath.Join(root, "internal/x/x.go")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	if _, err := VersionReads(root); err == nil {
		t.Error("VersionReads on an unreadable file returned no error")
	}
}

func TestVersionReadsAMissingRootIsAnError(t *testing.T) {
	if _, err := VersionReads(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Error("VersionReads on a missing root returned no error")
	}
}
