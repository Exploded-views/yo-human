package repolint

// TestingCalls returns the calls in non-test Go files under root that start Go test machinery:
// testing.Init, testing.MainStart, and Run on a value declared as testing.M or *testing.M. A
// finding's Path is "file:line" and its Msg names the call. It skips _test.go files, testdata/,
// .cache/ and dist/ directories and nested modules. The check is syntactic: it follows a
// declaration (a parameter, var or field of type testing.M or *testing.M) in the same file, not
// an alias import or a value that reaches the call through another function.
//
// STUB (RED): reports nothing.
func TestingCalls(root string) ([]TagFinding, error) {
	return nil, nil
}
