package project_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

const pluginSettingsYAML = `version: 2
name: Settings
id: dev.nsgo.settings
appVersion: 0.1.0
window: {width: 320, height: 180}
plugins:
  - name: healthkit
    module: example.com/healthkit
    settings:
      showWardOverlay: true
      maxHP: 120
      tint: "#ff4040"
      Zone: {b: 2, a: [1, 2.5, x]}
      empty: ~
  - name: paths
    module: example.com/paths
`

func TestPluginSettingsRoundTripSortedAndDeterministic(t *testing.T) {
	f, err := project.Parse([]byte(pluginSettingsYAML))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"showWardOverlay": true,
		"maxHP":           120,
		"tint":            "#ff4040",
		"Zone":            map[string]any{"b": 2, "a": []any{1, 2.5, "x"}},
		"empty":           nil,
	}
	if got := f.Plugins[0].Settings; !reflect.DeepEqual(got, want) {
		t.Fatalf("Settings = %#v, want %#v", got, want)
	}
	if f.Plugins[1].Settings != nil {
		t.Fatalf("paths settings = %#v, want nil", f.Plugins[1].Settings)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	wantBlock := `plugins:
  - name: healthkit
    module: example.com/healthkit
    settings:
      Zone:
        a:
          - 1
          - 2.5
          - x
        b: 2
      empty: null
      maxHP: 120
      showWardOverlay: true
      tint: '#ff4040'
  - name: paths
    module: example.com/paths
`
	if !strings.Contains(string(out), wantBlock) {
		t.Fatalf("Encode wrote\n%s\nwant it to hold\n%s", out, wantBlock)
	}
	again, err := project.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.Plugins, f.Plugins) {
		t.Fatalf("round trip changed plugins: %#v, want %#v", again.Plugins, f.Plugins)
	}
	out2, err := project.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if string(out2) != string(out) {
		t.Fatalf("second Encode differs:\n%s\nwant\n%s", out2, out)
	}
}

func TestPluginSettingsAccessorReturnsACopy(t *testing.T) {
	f := project.MustParse([]byte(pluginSettingsYAML))
	got := f.PluginSettings("healthkit")
	if got["maxHP"] != 120 || got["showWardOverlay"] != true {
		t.Fatalf("PluginSettings(healthkit) = %#v", got)
	}
	got["maxHP"] = 1
	got["Zone"].(map[string]any)["b"] = 99
	if f.Plugins[0].Settings["maxHP"] != 120 || f.Plugins[0].Settings["Zone"].(map[string]any)["b"] != 2 {
		t.Fatal("changing PluginSettings' result changed the project")
	}
	if got := f.PluginSettings("paths"); got != nil {
		t.Fatalf("PluginSettings of a plugin without settings = %#v, want nil", got)
	}
	if got := f.PluginSettings("absent"); got != nil {
		t.Fatalf("PluginSettings of an unlisted plugin = %#v, want nil", got)
	}

	c := f.Clone()
	c.Plugins[0].Settings["maxHP"] = 7
	c.Plugins[0].Settings["Zone"].(map[string]any)["a"].([]any)[0] = 9
	if f.Plugins[0].Settings["maxHP"] != 120 || f.Plugins[0].Settings["Zone"].(map[string]any)["a"].([]any)[0] != 1 {
		t.Fatal("Clone shares plugin settings with the original")
	}
}

func TestPluginSettingsValidation(t *testing.T) {
	bad := strings.Replace(pluginSettingsYAML, "      empty: ~\n", "      \"\": 1\n", 1)
	_, err := project.Parse([]byte(bad))
	le, ok := loaderr.As(err)
	if !ok || le.Field != "plugins[0].settings" || le.Line == 0 || !strings.Contains(le.Problem, "empty key") {
		t.Fatalf("Parse with an empty setting key = %v", err)
	}

	f := project.MustParse([]byte(pluginSettingsYAML))
	f.Plugins[0].Settings["when"] = struct{}{}
	err = project.Validate(f)
	le, ok = loaderr.As(err)
	if !ok || le.Field != "plugins[0].settings.when" || !strings.Contains(le.Problem, "unsupported setting value") {
		t.Fatalf("Validate with a struct setting = %v", err)
	}
	if _, err := project.Encode(f); err == nil {
		t.Fatal("Encode wrote a setting Validate refuses")
	}

	f = project.MustParse([]byte(pluginSettingsYAML))
	f.Plugins[0].Settings["Zone"].(map[string]any)["a"] = []any{map[any]any{1: "x"}}
	le, ok = loaderr.As(project.Validate(f))
	if !ok || le.Field != "plugins[0].settings.Zone.a[0]" {
		t.Fatalf("Validate with a non-string-keyed mapping = %v", le)
	}
}
