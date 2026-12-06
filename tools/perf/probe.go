package main

import (
	"fmt"
	"os"
	"sort"
	"time"
)

// probe times a small synced write in dir; tests replace it.
var probe = diskProbe

// diskProbe creates a file in dir, writes 4096 bytes, syncs it and removes it. It returns the time
// from just before the write to just after the sync. Removal is attempted on every path; its error
// is dropped.
func diskProbe(dir string) (time.Duration, error) {
	f, err := os.CreateTemp(dir, "perf-probe-*")
	if err != nil {
		return 0, fmt.Errorf("create: %w", err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	start := time.Now()
	_, werr := f.Write(make([]byte, 4096))
	if werr == nil {
		werr = f.Sync()
	}
	d := time.Since(start)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return 0, fmt.Errorf("write: %w", werr)
	}
	return d, nil
}

// slowest is the 3 largest samples, largest first, without reordering samples.
func slowest(samples []time.Duration) []time.Duration {
	c := append([]time.Duration(nil), samples...)
	sort.Slice(c, func(i, j int) bool { return c[i] > c[j] })
	if len(c) > 3 {
		c = c[:3]
	}
	return c
}

// probeLine runs the disk probe and returns the line to print for an over-budget measurement of
// name, and the probe's result for the step summary: its value, or "failed".
func probeLine(name string, samples []time.Duration) (line, result string) {
	head := fmt.Sprintf("%s: slowest samples %s; ", name, msList(slowest(samples)))
	d, err := probe(os.TempDir())
	if err != nil {
		return head + "disk probe failed: " + err.Error(), "failed"
	}
	return head + "disk probe (4 KiB write+fsync) " + probeMs(d), probeMs(d)
}

// probeMs formats a probe time: microseconds under 100µs, else milliseconds as ms does.
func probeMs(d time.Duration) string {
	if d < 100*time.Microsecond {
		return fmt.Sprintf("%dµs", d.Microseconds())
	}
	return ms(d)
}
