package repolint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
)

// versionPkgSuffix ends the import path of the package that owns Version.
const versionPkgSuffix = "/internal/version"

// versionReadMsg is the finding's message for a file that reads Version.
const versionReadMsg = "uses version.Version: call version.Release() or version.Info()"

// versionDotImportMsg is the finding's message for a file that dot-imports the version package.
const versionDotImportMsg = "dot-imports internal/version: import it by name and call version.Release() or version.Info()"

// VersionReads returns the Go files outside internal/version whose code reads version.Version,
// sorted by path. Version is the raw link-time value: on a build from a checkout or go install it
// is "dev" while Info and Release resolve the real release, so only internal/version itself may
// read it (the version commands call Info). A dot-import of that package is reported on its own,
// since a bare Version cannot be told from a local name. It skips _test.go files (a test may set
// it), testdata/, .cache/ and dist/ directories and nested modules. A file counts when its code
// selects Version from an identifier that names an import of a path ending in /internal/version,
// under that import's local name (version by default, or its alias). Comments never count.
func VersionReads(root string) ([]TagFinding, error) {
	fsys := os.DirFS(root)
	var found []TagFinding
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return skipDir(fsys, p, d)
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasPrefix(p, "internal/version/") {
			return nil
		}
		msg, err := readsVersion(fsys, p)
		if msg != "" {
			found = append(found, TagFinding{p, msg})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found, nil
}

// readsVersion returns the finding message for the file at p: versionDotImportMsg when it
// dot-imports the version package, versionReadMsg when it selects Version from it, else "".
func readsVersion(fsys fs.FS, p string) (string, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return "", err
	}
	file, err := parser.ParseFile(token.NewFileSet(), p, data, 0)
	if err != nil {
		return "", err
	}
	names, dot := versionImportNames(file)
	if dot {
		return versionDotImportMsg, nil
	}
	if len(names) == 0 {
		return "", nil
	}
	if selectsVersion(file, names) {
		return versionReadMsg, nil
	}
	return "", nil
}

// selectsVersion reports whether file selects Version from an identifier in names.
func selectsVersion(file *ast.File, names map[string]bool) bool {
	reads := false
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Version" {
			return !reads
		}
		if id, ok := sel.X.(*ast.Ident); ok && names[id.Name] {
			reads = true
		}
		return !reads
	})
	return reads
}

// versionImportNames returns the local names under which file imports the version package, and
// whether it dot-imports it.
func versionImportNames(file *ast.File) (names map[string]bool, dot bool) {
	names = map[string]bool{}
	for _, imp := range file.Imports {
		ip, err := strconv.Unquote(imp.Path.Value)
		if err != nil || !strings.HasSuffix(ip, versionPkgSuffix) {
			continue
		}
		name := "version"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch name {
		case ".":
			dot = true
		case "_":
		default:
			names[name] = true
		}
	}
	return names, dot
}
