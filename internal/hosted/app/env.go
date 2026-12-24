package app

import (
	"io"
	"os"
	"slices"
)

// emptySetting is what Env returns for a strict setting that is set but empty. It holds a NUL
// byte, which no environment value can, and it is never printed.
const emptySetting = "\x00empty"

// strictSettings are the settings whose default is the open choice, so that writing one and
// leaving it empty must not mean "not set".
var strictSettings = []string{"YH_CREW_SESSION_TOKENS"}

// Env turns a lookup such as os.LookupEnv into the environment that Run and LoadConfig read.
func Env(lookup func(string) (string, bool)) func(string) string {
	return func(name string) string {
		v, ok := lookup(name)
		if ok && v == "" && slices.Contains(strictSettings, name) {
			return emptySetting
		}
		return v
	}
}

// Main is Run over the process's own environment.
func Main(args []string, stdout, stderr io.Writer) int {
	return Run(args, Env(os.LookupEnv), stdout, stderr)
}
