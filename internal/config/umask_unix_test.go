//go:build unix

package config_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// init pins the umask before any TestMain or test runs, so the host's umask
// cannot make the project files these tests write group-writable (private.go
// would then ignore them). It also clears the group and other write bits on
// the checked-in testdata, which a loose umask at checkout left set. It is an
// init and not a TestMain because a package may have only one TestMain, and
// the cli package's belongs to the test-time work; config matches it.
func init() {
	syscall.Umask(0o022)
	if err := privateTestdata(); err != nil {
		fmt.Fprintf(os.Stderr, "%v; clear the bits by hand: chmod -R go-w internal/config/testdata\n", err)
		os.Exit(2)
	}
}

// privateTestdata clears the group and other write bits under testdata. A
// checkout made under a loose umask leaves these files group-writable, git
// does not record that bit, so the tests clear it themselves; only group and
// other write are cleared, nothing is added.
func privateTestdata() error {
	return filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		if perm := info.Mode().Perm(); perm&0o022 != 0 {
			return os.Chmod(path, perm&^0o022)
		}
		return nil
	})
}

// The host umask must not decide whether the config files these tests write count as private.
func TestTheTestsRunUnderUmask022(t *testing.T) {
	old := syscall.Umask(0o022)
	syscall.Umask(old)
	if old != 0o022 {
		t.Fatalf("umask = %#o; want 0o022: this file's init must pin it, or tests that write project files fail on a host whose umask lets the group write (private.go refuses those files)", old)
	}
}

// A checkout made under a loose umask leaves testdata group-writable, and git does not record that bit.
func TestTheTestdataIsNotWritableByOthers(t *testing.T) {
	got, err := othersCanWrite("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range got {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("%s is %v: the group or others can write it, so private.go would ignore it; this file's init must clear those bits", path, info.Mode().Perm())
	}
}

// othersCanWrite returns the paths under root, root included, whose mode lets the group or others write.
func othersCanWrite(root string) ([]string, error) {
	var got []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil
		}
		if info.Mode().Perm()&0o022 != 0 {
			got = append(got, path)
		}
		return nil
	})
	return got, err
}

func TestOthersCanWriteSkipsSymlinks(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "f")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	got, err := othersCanWrite(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("othersCanWrite = %q; want none: a symlink's own mode is not the file's, and privateTestdata leaves symlinks alone", got)
	}
}
