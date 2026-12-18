package bad

import "testing"

func viaParam(m *testing.M) int { return m.Run() }

func viaVar() int {
	var m testing.M
	return m.Run()
}
