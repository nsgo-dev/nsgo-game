package sceneformat_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestShaderParamsAreValidated(t *testing.T) {
	obj := []string{"layers", "0", "objects", "0", "shaderParams"}
	cases := []struct {
		name, yaml string
		// path is what the error's path adds after the object's shaderParams.
		path []string
		msg  string
	}{
		{"before_version_4", objectScene("3", "mesh: box", "shaderParams: {float: {gain: 1}}"), nil, "shaderParams needs version 4, not 3"},
		{"not_finite", objectScene("4", "mesh: box", "shaderParams: {float: {gain: .nan}}"), []string{"float", "gain"}, "shaderParams.float.gain must be finite"},
		{"infinite_vec3", objectScene("4", "mesh: box", "shaderParams: {vec3: {axis: [0, .inf, 0]}}"), []string{"vec3", "axis"}, "shaderParams.vec3.axis must be finite"},
		{"bad_color", objectScene("4", "mesh: box", "shaderParams: {color: {tint: nope}}"), []string{"color", "tint"}, `shaderParams.color.tint "nope"`},
		{"current_color", objectScene("4", "mesh: box", "shaderParams: {color: {tint: currentColor}}"), []string{"color", "tint"}, `shaderParams.color.tint "currentColor"`},
		{"current_color_mix", objectScene("4", "mesh: box", "shaderParams: {color: {tint: 'color-mix(in srgb, currentColor 50%, red)'}}"), []string{"color", "tint"}, "not a concrete color"},
		{"empty_name", objectScene("4", "mesh: box", "shaderParams: {vec2: {\"\": [1, 2]}}"), []string{"vec2"}, "shaderParams.vec2 contains an empty parameter name"},
		{"two_kinds", objectScene("4", "mesh: box", "shaderParams: {float: {tint: 1}, color: {tint: '#fff'}}"), []string{"color", "tint"}, "parameter already set in shaderParams.float"},
		{"unknown_kind", objectScene("4", "mesh: box", "shaderParams: {texture: {albedo: a.png}}"), nil, "texture"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.msg)
			}
			if tc.name == "unknown_kind" {
				return
			}
			want := append(slices.Clip(obj), tc.path...)
			if fe, ok := errors.AsType[*sceneformat.FieldError](err); !ok || !slices.Equal(fe.Path, want) {
				t.Fatalf("Parse error %v, want a *FieldError at %q", err, want)
			}
		})
	}
}

func TestShaderParamsRoundTrip(t *testing.T) {
	src := objectScene("4", "mesh: box", "shaderParams:",
		"  float:",
		"    dissolve: 0.5",
		"  vec2:",
		"    offset: [1, 2]",
		"  vec3:",
		"    axis: [0, 1, 0]",
		"  vec4:",
		"    rect: [0, 0, 0.5, 0.5]",
		"  color:",
		"    team: '#ff4040'",
	)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sp := doc.Layers[0].Objects[0].ShaderParams
	if sp == nil || sp.Float["dissolve"] != 0.5 || sp.Vec2["offset"] != [2]float32{1, 2} || sp.Vec3["axis"] != [3]float32{0, 1, 0} || sp.Vec4["rect"] != [4]float32{0, 0, 0.5, 0.5} || sp.Color["team"] != "#ff4040" {
		t.Fatalf("ShaderParams = %+v", sp)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reparsed, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("Parse of encoded document: %v", err)
	}
	if got := reparsed.Layers[0].Objects[0].ShaderParams; !got.Equal(sp) {
		t.Fatalf("re-parsed ShaderParams = %+v, want %+v", got, sp)
	}
	again, err := sceneformat.Encode(reparsed)
	if err != nil || string(again) != string(out) {
		t.Fatalf("second Encode differs (err %v):\n%s\nwant:\n%s", err, again, out)
	}
	clone := doc.Clone()
	clone.Layers[0].Objects[0].ShaderParams.Float["dissolve"] = 1
	if sp.Float["dissolve"] != 0.5 {
		t.Fatal("Clone shares the shaderParams maps with the original")
	}
}

func TestShaderParamsOverrideReplacesAndClears(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"unit.scene.yaml": objectScene("4", "mesh: box", "shaderParams: {float: {dissolve: 0.5}, color: {team: '#ff0000'}}"),
	})
	for _, tc := range []struct {
		name, override string
		want           *sceneformat.ShaderParamsDoc
	}{
		{"replace", "{color: {team: '#0000ff'}}", &sceneformat.ShaderParamsDoc{Color: map[string]string{"team": "#0000ff"}}},
		{"clear", "{}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "version: 4\ninherits: unit.scene.yaml\noverrides:\n  o:\n    shaderParams: " + tc.override + "\n"
			doc, err := sceneformat.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			resolved, err := sceneformat.Resolve(doc, scenes)
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got := resolved.Layers[0].Objects[0].ShaderParams; !got.Equal(tc.want) {
				t.Fatalf("resolved ShaderParams = %+v, want %+v", got, tc.want)
			}
			// An empty override survives a save, so the clear is not lost.
			out, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			reparsed, err := sceneformat.Parse(out)
			if err != nil {
				t.Fatalf("Parse of encoded override: %v", err)
			}
			if got := reparsed.Overrides["o"].ShaderParams; got == nil || !got.Equal(doc.Overrides["o"].ShaderParams) {
				t.Fatalf("re-parsed override ShaderParams = %+v, want %+v", got, doc.Overrides["o"].ShaderParams)
			}
		})
	}

	if _, err := sceneformat.Parse([]byte("version: 3\ninherits: unit.scene.yaml\noverrides:\n  o:\n    shaderParams: {}\n")); err == nil || !strings.Contains(err.Error(), "shaderParams needs version 4, not 3") {
		t.Fatalf("version 3 override with shaderParams: err = %v", err)
	}
}

func TestShaderParamsMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(objectScene("4", "mesh: box", "shaderParams: {float: {dissolve: 0}}")))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	ours := base.Clone()
	ours.Layers[0].Objects[0].ShaderParams.Float["dissolve"] = 1
	theirs := base.Clone()
	theirs.Layers[0].Objects[0].X = 20

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("Merge conflicts = %+v, want a clean merge", res.Conflicts)
	}
	got := res.Doc.Layers[0].Objects[0]
	if !maps.Equal(got.ShaderParams.Float, map[string]float32{"dissolve": 1}) || got.X != 20 {
		t.Fatalf("merged ShaderParams %+v x %v, want ours' values and theirs' x", got.ShaderParams, got.X)
	}
	got.ShaderParams.Float["dissolve"] = 2
	if ours.Layers[0].Objects[0].ShaderParams.Float["dissolve"] != 1 {
		t.Fatal("merged ShaderParams shares its maps with ours")
	}

	conflicting := base.Clone()
	conflicting.Layers[0].Objects[0].ShaderParams.Float["dissolve"] = 0.5
	res, err = sceneformat.Merge(base, ours, conflicting)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "shaderParams" {
		t.Fatalf("Merge conflicts = %+v, want one on shaderParams", res.Conflicts)
	}
}
