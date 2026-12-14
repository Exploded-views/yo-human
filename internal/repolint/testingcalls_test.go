package repolint

import (
	"reflect"
	"strings"
	"testing"
)

func TestTestingCallsFixtures(t *testing.T) {
	// testdata/testingcalls/bad: init.go calls testing.Init (line 5), mainstart.go calls
	// testing.MainStart (line 5), run.go calls Run on a *testing.M parameter (line 5) and on a
	// testing.M variable (line 9); x_test.go is a test file and is ignored.
	got, err := TestingCalls("testdata/testingcalls/bad")
	if err != nil {
		t.Fatalf("TestingCalls: %v", err)
	}
	wantPaths := []string{"init.go:5", "mainstart.go:5", "run.go:5", "run.go:9"}
	wantNames := []string{"testing.Init", "testing.MainStart", "testing.M", "testing.M"}
	var gotPaths []string
	for _, f := range got {
		gotPaths = append(gotPaths, f.Path)
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("TestingCalls paths = %v, want %v", gotPaths, wantPaths)
	}
	for i, f := range got {
		if !strings.Contains(f.Msg, wantNames[i]) {
			t.Errorf("%s: Msg = %q, want it to name %s", f.Path, f.Msg, wantNames[i])
		}
	}
}

func TestTestingCallsAllowed(t *testing.T) {
	// testdata/testingcalls/ok: testing.Testing(), and Run on a type of its own, are fine; a
	// _test.go file may call testing.MainStart and (*testing.M).Run.
	got, err := TestingCalls("testdata/testingcalls/ok")
	if err != nil {
		t.Fatalf("TestingCalls: %v", err)
	}
	for _, f := range got {
		t.Errorf("unexpected finding %s: %s", f.Path, f.Msg)
	}
}

func TestRepoTestingCalls(t *testing.T) {
	got, err := TestingCalls("../..")
	if err != nil {
		t.Fatalf("TestingCalls: %v", err)
	}
	for _, f := range got {
		t.Errorf("%s: %s", f.Path, f.Msg)
	}
}
