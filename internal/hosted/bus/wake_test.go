package bus

import (
	"testing"
	"time"
)

// realTimer is otherwise reached only when a long-poll test (TestAnswersLongPollWakesOnCommit and
// its neighbours in answers_poll_test.go and answers_wake_test.go) reads before its writer commits,
// which depends on scheduling; this test reaches it every run (#114).
func TestRealTimerFiresAndStops(t *testing.T) {
	fired, stop := realTimer(time.Millisecond)
	select {
	case <-fired:
	case <-time.After(10 * time.Second):
		t.Fatal("realTimer(1ms) did not fire within 10s")
	}
	stop()

	// A 1ns timer is due at once, so a stop that does nothing lets it fire within the wait below.
	// Since Go 1.23 a stopped timer never delivers, even when it was already due.
	never, stop := realTimer(time.Nanosecond)
	stop()
	select {
	case <-never:
		t.Fatal("a stopped realTimer fired")
	case <-time.After(50 * time.Millisecond):
	}
}
