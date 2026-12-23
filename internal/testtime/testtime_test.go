package testtime

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestScaleDefaultsToTheBuild(t *testing.T) {
	t.Setenv(EnvVar, "")
	if err := os.Unsetenv(EnvVar); err != nil {
		t.Fatal(err)
	}
	if got := Scale(); got != defaultScale {
		t.Fatalf("Scale() = %d, want the build default %d", got, defaultScale)
	}
}

func TestScaleFromEnv(t *testing.T) {
	t.Setenv(EnvVar, "3")
	if got := Scale(); got != 3 {
		t.Fatalf("Scale() = %d, want 3", got)
	}
	if got, want := D(100*time.Millisecond), 300*time.Millisecond; got != want {
		t.Fatalf("D(100ms) = %v, want %v", got, want)
	}
}

// scalePanic returns the panic message of Scale, or "" if it did not panic.
func scalePanic() (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	Scale()
	return ""
}

func TestScaleRefusesABadValue(t *testing.T) {
	for _, v := range []string{"0", "51", "-2", "x", "2.5"} {
		t.Run(v, func(t *testing.T) {
			t.Setenv(EnvVar, v)
			msg := scalePanic()
			if msg == "" {
				t.Fatalf("Scale() with %q did not panic", v)
			}
			for _, want := range []string{"YH_TEST_TIME_SCALE", "1 to 50"} {
				if !strings.Contains(msg, want) {
					t.Errorf("panic message %q lacks %q", msg, want)
				}
			}
		})
	}
}
