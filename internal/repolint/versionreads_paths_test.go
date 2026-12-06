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

// A dot-import of internal/version is reported whether or not the file then names Version: a bare
// Version is a read the selector check cannot see, so the import itself is the finding.
func TestVersionReadsADotImport(t *testing.T) {
	root := t.TempDir()
	writeGo(t, root, "internal/d/d.go", "package d\n\nimport . \"example.com/m/internal/version\"\n\nvar V = Version\n")
	writeGo(t, root, "internal/e/e.go", "package e\n\nimport . \"example.com/m/internal/version\"\n\nvar R = Release()\n")
	writeGo(t, root, "internal/f/f.go", "package f\n\nimport . \"example.com/m/internal/other\"\n\nvar V = Version\n")
	got, err := VersionReads(root)
	if err != nil {
		t.Fatalf("VersionReads: %v", err)
	}
	const msg = "dot-imports internal/version: import it by name and call version.Release() or version.Info()"
	want := []TagFinding{{"internal/d/d.go", msg}, {"internal/e/e.go", msg}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("VersionReads = %v, want %v", got, want)
	}
}

// A file that both dot-imports the package and selects Version through a named import of it is
// reported once, with the dot-import message.
func TestVersionReadsOneFindingPerFile(t *testing.T) {
	root := t.TempDir()
	writeGo(t, root, "internal/g/g.go", "package g\n\nimport (\n\t. \"example.com/m/internal/version\"\n\tv \"example.com/m/internal/version\"\n)\n\nvar A, B = Version, v.Version\n")
	got, err := VersionReads(root)
	if err != nil {
		t.Fatalf("VersionReads: %v", err)
	}
	want := []TagFinding{{"internal/g/g.go", "dot-imports internal/version: import it by name and call version.Release() or version.Info()"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("VersionReads = %v, want %v", got, want)
	}
}
