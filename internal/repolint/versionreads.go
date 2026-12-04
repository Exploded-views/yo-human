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

// versionReadMsg is the finding's message.
const versionReadMsg = "reads version.Version: use version.Release() or version.Info()"

// VersionReads returns the Go files outside internal/version whose code reads version.Version,
// sorted by path. Version is the raw link-time value: on a build from a checkout or go install it
// is "dev" while Info and Release resolve the real release, so only the version commands and
// Release itself may read it. It skips _test.go files (a test may set it), testdata/, .cache/ and
// dist/ directories and nested modules. A file counts when its code selects Version from an
// identifier that names an import of a path ending in /internal/version, under that import's local
// name (version by default, or its alias). Comments never count.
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
		reads, err := readsVersion(fsys, p)
		if reads {
			found = append(found, TagFinding{p, versionReadMsg})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found, nil
}

// readsVersion reports whether the file at p selects Version from the version package.
func readsVersion(fsys fs.FS, p string) (bool, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return false, err
	}
	file, err := parser.ParseFile(token.NewFileSet(), p, data, 0)
	if err != nil {
		return false, err
	}
	names := versionImportNames(file)
	if len(names) == 0 {
		return false, nil
	}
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
	return reads, nil
}

// versionImportNames returns the local names under which file imports the version package.
func versionImportNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, imp := range file.Imports {
		ip, err := strconv.Unquote(imp.Path.Value)
		if err != nil || !strings.HasSuffix(ip, versionPkgSuffix) {
			continue
		}
		name := "version"
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if name != "_" && name != "." {
			names[name] = true
		}
	}
	return names
}
