package main

import "time"

// probe times a small synced write in dir; tests replace it.
var probe = diskProbe

// diskProbe is a RED stub: it does no I/O yet.
func diskProbe(dir string) (time.Duration, error) {
	return 0, nil
}
