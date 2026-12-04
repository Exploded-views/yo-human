package cli

import "example.com/m/internal/version"

// release avoids version.Version on purpose.
func release() string { return version.Release() } // not version.Version
