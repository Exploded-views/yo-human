package ok

import "testing"

func TestMain(m *testing.M) {
	testing.MainStart(nil, nil, nil, nil, nil)
	m.Run()
}
