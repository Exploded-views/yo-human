//go:build race

package testtime

// defaultScale is the factor when the environment variable is unset: the race
// detector slows a test several times over.
const defaultScale = 4
