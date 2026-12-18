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

// TestingCalls returns the calls in non-test Go files under root that start Go test machinery:
// testing.Init, testing.MainStart, and Run on a value declared as testing.M or *testing.M. A
// finding's Path is "file:line" and its Msg names the call. It skips _test.go files, testdata/,
// .cache/ and dist/ directories and nested modules. The check is syntactic: it follows a
// declaration (a parameter, result, var or field of type testing.M or *testing.M) by name within
// the same file, not an alias import, a composite literal or a value that reaches the call
// through another function. Names are collected per file, not per scope: a name declared as
// testing.M anywhere in a file makes X.Run on any identifier of that name in the file a finding.
// A call through a field (s.m.Run()) is not caught: only an identifier before .Run is checked.
func TestingCalls(root string) ([]TagFinding, error) {
	fsys := os.DirFS(root)
	var found []TagFinding
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return skipDir(fsys, p, d)
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, p, data, 0)
		if err != nil {
			return err
		}
		found = append(found, testingCallsIn(fset, file, p)...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Path < found[j].Path })
	return found, nil
}

func testingCallsIn(fset *token.FileSet, file *ast.File, p string) []TagFinding {
	ms := testingMNames(file)
	var found []TagFinding
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if msg := forbiddenCall(call, ms); msg != "" {
			found = append(found, TagFinding{p + ":" + strconv.Itoa(fset.Position(call.Pos()).Line), msg})
		}
		return true
	})
	return found
}

// forbiddenCall returns the finding message for call, or "" when it is allowed.
func forbiddenCall(call *ast.CallExpr, ms map[string]bool) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	x, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	switch {
	case x.Name == "testing" && (sel.Sel.Name == "Init" || sel.Sel.Name == "MainStart"):
		return "calls testing." + sel.Sel.Name + ": shipped code must not start Go test machinery"
	case sel.Sel.Name == "Run" && ms[x.Name]:
		return "calls (*testing.M).Run on " + x.Name + ": shipped code must not run Go test machinery"
	}
	return ""
}

// testingMNames returns the names declared in file with type testing.M or *testing.M.
func testingMNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	add := func(typ ast.Expr, ids []*ast.Ident) {
		if !isTestingM(typ) {
			return
		}
		for _, id := range ids {
			names[id.Name] = true
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			add(n.Type, n.Names)
		case *ast.ValueSpec:
			add(n.Type, n.Names)
		}
		return true
	})
	return names
}

func isTestingM(t ast.Expr) bool {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	sel, ok := t.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "testing" && sel.Sel.Name == "M"
}
