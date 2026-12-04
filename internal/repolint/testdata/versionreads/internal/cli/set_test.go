package cli

import (
	"testing"

	"example.com/m/internal/version"
)

func TestSet(t *testing.T) { version.Version = "v9" }
