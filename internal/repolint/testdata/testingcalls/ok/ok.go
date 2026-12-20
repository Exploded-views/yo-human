package ok

import "testing"

type runner struct{}

func (runner) Run() {}

func f() bool {
	var r runner
	r.Run()
	return testing.Testing()
}
