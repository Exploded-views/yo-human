package cli

import "example.com/m/internal/version"

func name() string { return "yo-human/" + version.Version }
