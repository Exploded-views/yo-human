// Package testtime scales the real-time windows of tests.
//
// A test that waits on a real timer (a send that must finish within 50ms, a
// deadline that must fire after 100ms) gets too little time on a busy host and
// under -race, and then fails at random. Scale reads the factor to multiply
// those windows by, and D applies it to one duration.
//
// The rule: scale every real-time window of a test with D, all of them, so the
// ratios between them stay the same. A test that checks only the order of
// events should use the fake clock instead and needs no scaling.
//
// Only _test.go files import this package.
package testtime

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// EnvVar names the environment variable that sets the factor, a whole number
// from 1 to 50. Unset, the build default applies: 1, or 4 under -race.
const EnvVar = "YH_TEST_TIME_SCALE"

// Scale returns the factor to multiply real-time windows by.
// A set but invalid value panics, so a typo is never silently ignored.
func Scale() int {
	v, ok := os.LookupEnv(EnvVar)
	if !ok {
		return defaultScale
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 50 {
		panic(fmt.Sprintf("%s=%q: want a whole number from 1 to 50", EnvVar, v))
	}
	return n
}

// D returns d multiplied by Scale.
func D(d time.Duration) time.Duration {
	return d * time.Duration(Scale())
}
