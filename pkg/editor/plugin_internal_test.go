package editor

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestRegisterPluginEngineConstraintAndPluginVersion(t *testing.T) {
	ed, err := New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{
		engineModulePath:        "v0.4.2",
		"example.com/okkit":     "v1.2.3",
		"example.com/localedit": "(devel)",
		"example.com/tooold":    "v0.9.0",
	}
	ed.moduleVersionFn = func(mod string) string {
		return versions[mod]
	}

	// Satisfied engine constraint registers cleanly and reports its module version.
	if err := ed.RegisterPlugin(Plugin{
		Name:   "okkit",
		Module: "example.com/okkit",
		API:    gameplugin.APIVersion,
		Engine: ">=0.4.0 <0.5.0",
	}); err != nil {
		t.Fatalf("RegisterPlugin(okkit) = %v, want nil", err)
	}
	if got := ed.PluginVersion("okkit"); got != "v1.2.3" {
		t.Fatalf("PluginVersion(okkit) = %q, want v1.2.3", got)
	}

	// Replace directive without version reports "(devel)".
	if err := ed.RegisterPlugin(Plugin{
		Name:   "localedit",
		Module: "example.com/localedit",
		API:    gameplugin.APIVersion,
	}); err != nil {
		t.Fatalf("RegisterPlugin(localedit) = %v, want nil", err)
	}
	if got := ed.PluginVersion("localedit"); got != "(devel)" {
		t.Fatalf("PluginVersion(localedit) = %q, want (devel)", got)
	}

	// Unsatisfied engine constraint is refused with ErrPluginEngineUnsatisfied and recorded for PluginProblems.
	err = ed.RegisterPlugin(Plugin{
		Name:   "tooold",
		Module: "example.com/tooold",
		API:    gameplugin.APIVersion,
		Engine: ">=0.3.0 <0.4.0",
	})
	if !errors.Is(err, ErrPluginEngineUnsatisfied) {
		t.Fatalf("RegisterPlugin(tooold) = %v, want ErrPluginEngineUnsatisfied", err)
	}
	if err := ed.RegisterPlugin(Plugin{
		Name:   "wrongapi",
		Module: "example.com/wrongapi",
		API:    99,
	}); !errors.Is(err, ErrPluginAPIMismatch) {
		t.Fatalf("RegisterPlugin(wrongapi) = %v, want ErrPluginAPIMismatch", err)
	}

	// Open a project listing all four plus one missing plugin and verify PluginProblems & MissingPlugins.
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Test\nid: dev.example.test\nappVersion: 1.0.0\nwindow: {width: 640, height: 360}\nplugins:\n  - name: okkit\n    module: example.com/okkit\n  - name: tooold\n    module: example.com/tooold\n  - name: wrongapi\n    module: example.com/wrongapi\n  - name: absent\n    module: example.com/absent\n"
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	if got := ed.ActivePlugins(); !reflect.DeepEqual(got, []string{"okkit"}) {
		t.Fatalf("ActivePlugins = %v, want [okkit]", got)
	}
	probs := ed.PluginProblems()
	if len(probs) != 3 {
		t.Fatalf("PluginProblems = %+v, want 3 problems", probs)
	}
	if probs[0].Name != "tooold" || probs[0].Kind != PluginProblemEngineUnsatisfied || probs[0].EngineConstraint != ">=0.3.0 <0.4.0" || probs[0].EngineVersion != "v0.4.2" {
		t.Fatalf("probs[0] = %+v, want tooold EngineUnsatisfied", probs[0])
	}
	if probs[1].Name != "wrongapi" || probs[1].Kind != PluginProblemAPIMismatch || probs[1].GotAPI != 99 || probs[1].WantAPI != gameplugin.APIVersion {
		t.Fatalf("probs[1] = %+v, want wrongapi APIMismatch", probs[1])
	}
	if probs[2].Name != "absent" || probs[2].Kind != PluginProblemMissing {
		t.Fatalf("probs[2] = %+v, want absent Missing", probs[2])
	}
	if got := ed.MissingPlugins(); !reflect.DeepEqual(got, []string{"absent"}) {
		t.Fatalf("MissingPlugins = %v, want [absent]", got)
	}
	if !strings.Contains(ed.Status, "tooold") || !strings.Contains(ed.Status, "wrongapi") || !strings.Contains(ed.Status, "absent") {
		t.Fatalf("Status = %q, want all three plugin problems mentioned", ed.Status)
	}
}
