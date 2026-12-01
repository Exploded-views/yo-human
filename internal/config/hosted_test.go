package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/config"
	"github.com/Exploded-views/yo-human/internal/problem"
)

const hostedBody = minimal + "hosted:\n  url: https://bus.example.com\n"

func wantHostedRefused(t *testing.T, err error, label string) {
	t.Helper()
	p := wantProblem(t, err, problem.Config)
	if !strings.Contains(p.What, "hosted.url") || !strings.Contains(p.Fix, "user config") {
		t.Errorf("%s: problem %+v; want one naming hosted.url with the user-config fix", label, p)
	}
	if strings.Contains(p.What+p.Valid+p.Fix, "bus.example.com") {
		t.Errorf("%s: the problem repeats the url: %+v", label, p)
	}
}

// A project file must not point the node token at another host.
func TestProjectLayerMayNotSetTheHostedURL(t *testing.T) {
	root := canon(t, t.TempDir())
	proj := write(t, root, ".yo-human.yaml", hostedBody)
	_, err := loadProjectAt(t, root, proj)
	wantHostedRefused(t, err, "project file")
}

// Top-level keys merge whole, so a project file's empty hosted block would blank the user's url.
func TestProjectLayerMayNotSetAnyHostedKey(t *testing.T) {
	for _, block := range []string{"hosted: {}\n", "hosted:\n  url: \"\"\n"} {
		root := canon(t, t.TempDir())
		proj := write(t, root, ".yo-human.yaml", minimal+block)
		_, err := loadProjectAt(t, root, proj)
		wantHostedRefused(t, err, block)

		file := write(t, canon(t, t.TempDir()), "c.yaml", minimal+block)
		p := config.Paths{Explicit: file, Cwd: root, UserDir: filepath.Join(root, "user")}
		_, _, err = config.Load(p, registry(), truster{file: sha(t, file)})
		wantHostedRefused(t, err, "explicit outside: "+block)
	}
}

func TestExplicitFileOutsideTheUserDirMayNotSetTheHostedURL(t *testing.T) {
	dir := canon(t, t.TempDir())
	file := write(t, dir, "c.yaml", hostedBody)
	p := config.Paths{Explicit: file, Cwd: dir, UserDir: filepath.Join(dir, "user")}
	_, _, err := config.Load(p, registry(), truster{file: sha(t, file)}) // trusted, and still refused
	wantHostedRefused(t, err, "explicit file outside the user directory")
}

func TestUserSystemAndOwnExplicitLayersMaySetTheHostedURL(t *testing.T) {
	dir := canon(t, t.TempDir())
	user := filepath.Join(dir, "user")
	write(t, user, "config.yaml", hostedBody)
	for name, p := range map[string]config.Paths{
		"user":     {UserDir: user, Cwd: dir},
		"system":   {System: write(t, dir, "system.yaml", hostedBody), Cwd: dir, UserDir: filepath.Join(dir, "none")},
		"explicit": {Explicit: write(t, filepath.Join(dir, "user2"), "c.yaml", hostedBody), Cwd: dir, UserDir: filepath.Join(dir, "user2")},
	} {
		c, _, err := config.Load(p, registry(), truster{})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if c.Hosted.URL != "https://bus.example.com" {
			t.Errorf("%s: Hosted.URL = %q", name, c.Hosted.URL)
		}
	}
}

func TestNoHostedBlockLeavesTheURLEmpty(t *testing.T) {
	c, _, err := loadExplicit(t, minimal)
	if err != nil || c.Hosted.URL != "" {
		t.Errorf("Hosted.URL = %q, %v", c.Hosted.URL, err)
	}
}

func TestHostedBlockFollowsTheSchema(t *testing.T) {
	for name, block := range map[string]string{
		"url is not text":  "hosted:\n  url: 7\n",
		"unknown key":      "hosted:\n  token: abc\n",
		"not a mapping":    "hosted: https://bus.example.com\n",
		"token as a value": "hosted:\n  url: https://bus.example.com\n  token: FAKE\n",
	} {
		_, _, err := loadExplicit(t, minimal+block)
		p := wantProblem(t, err, problem.Config)
		if !strings.Contains(p.What, "hosted") {
			t.Errorf("%s: problem %+v; want one naming hosted", name, p)
		}
		if strings.Contains(p.What+p.Valid+p.Fix, "FAKE") {
			t.Errorf("%s: the problem repeats a value: %+v", name, p)
		}
	}
}
