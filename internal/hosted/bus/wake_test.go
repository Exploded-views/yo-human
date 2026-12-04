package bus

import (
	"testing"
	"time"
)

// realTimer is otherwise reached only when a long-poll test reads before its writer commits, which
// depends on scheduling; this test reaches it every run (#114).
func TestRealTimerFiresAndStops(t *testing.T) {
	fired, stop := realTimer(time.Millisecond)
	select {
	case <-fired:
	case <-time.After(10 * time.Second):
		t.Fatal("realTimer(1ms) did not fire within 10s")
	}
	stop()

	never, stop := realTimer(time.Hour)
	stop()
	select {
	case <-never:
		t.Fatal("a stopped realTimer fired")
	default:
	}
}
