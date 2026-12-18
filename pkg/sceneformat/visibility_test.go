package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestVisibilityAndLightMaskRoundTripV4(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Visibility Test",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:              "caster",
					Mesh:            "box",
					CastShadow:      sceneformat.CastShadowOnly,
					Layers:          (1 << 1) | (1 << 2),
					SkipOcclusion:   true,
					ExtraCullMargin: 1.5,
					VisibilityRange: &sceneformat.VisibilityRangeDoc{
						Begin:       2,
						End:         40,
						BeginMargin: 0.5,
						EndMargin:   4,
						Fade:        sceneformat.VisibilityFadeSelf,
					},
				},
				{
					ID:         "sheet",
					Mesh:       "plane",
					CastShadow: sceneformat.CastShadowDoubleSided,
				},
				{
					ID:         "ghost",
					Mesh:       "sphere",
					CastShadow: sceneformat.CastShadowOff,
					VisibilityRange: &sceneformat.VisibilityRangeDoc{
						End:       25,
						EndMargin: 3,
						Fade:      sceneformat.VisibilityFadeDependencies,
					},
				},
				{
					ID: "key_light",
					Light: &sceneformat.LightDoc{
						Kind:       sceneformat.LightDirectional,
						Shadows:    true,
						LightMask:  (1 << 0) | (1 << 1),
						ShadowMask: 1 << 1,
					},
				},
			},
		}},
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	reencoded, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(encoded, reencoded) {
		t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", encoded, reencoded)
	}

	objs := parsed.Layers[0].Objects
	if objs[0].CastShadow != sceneformat.CastShadowOnly || objs[0].EffectiveCastShadow() != sceneformat.CastShadowOnly {
		t.Errorf("caster castShadow = %q", objs[0].CastShadow)
	}
	if objs[0].Layers != ((1 << 1) | (1 << 2)) {
		t.Errorf("caster layers = %#x", objs[0].Layers)
	}
	if !objs[0].SkipOcclusion || objs[0].ExtraCullMargin != 1.5 {
		t.Errorf("caster skipOcclusion=%v extraCullMargin=%v", objs[0].SkipOcclusion, objs[0].ExtraCullMargin)
	}
	if objs[0].VisibilityRange == nil || objs[0].VisibilityRange.End != 40 || objs[0].VisibilityRange.Fade != sceneformat.VisibilityFadeSelf {
		t.Errorf("caster visibilityRange = %+v", objs[0].VisibilityRange)
	}
	if objs[3].Light.LightMask != ((1<<0)|(1<<1)) || objs[3].Light.ShadowMask != (1<<1) {
		t.Errorf("light masks = (%#x, %#x)", objs[3].Light.LightMask, objs[3].Light.ShadowMask)
	}

	// Default zero values must omit all new YAML keys cleanly.
	plain := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Defaults",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "box", Mesh: "box"},
				{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}},
			},
		}},
	}
	plainYAML, err := sceneformat.Encode(plain)
	if err != nil {
		t.Fatalf("Encode plain: %v", err)
	}
	for _, key := range []string{"castShadow", "visibilityRange", "skipOcclusion", "extraCullMargin", "lightMask", "shadowMask"} {
		if strings.Contains(string(plainYAML), key) {
			t.Errorf("default v4 YAML unexpectedly contains %q:\n%s", key, plainYAML)
		}
	}
	if plain.Layers[0].Objects[0].EffectiveCastShadow() != sceneformat.CastShadowOn {
		t.Errorf("EffectiveCastShadow default = %q, want on", plain.Layers[0].Objects[0].EffectiveCastShadow())
	}
	if plain.Layers[0].Objects[1].Light.EffectiveLightMask() != scene3d.LayerAll || plain.Layers[0].Objects[1].Light.EffectiveShadowMask() != scene3d.LayerAll {
		t.Errorf("default light/shadow masks must be LayerAll")
	}
}

func TestVisibilityAndLightMaskValidation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name string
		obj  sceneformat.ObjectDoc
		want string
	}{
		{
			name: "invalid castShadow",
			obj:  sceneformat.ObjectDoc{ID: "a", CastShadow: "shadow_bogus"},
			want: "castShadow",
		},
		{
			name: "negative extraCullMargin",
			obj:  sceneformat.ObjectDoc{ID: "a", ExtraCullMargin: -0.5},
			want: "extraCullMargin",
		},
		{
			name: "NaN extraCullMargin",
			obj:  sceneformat.ObjectDoc{ID: "a", ExtraCullMargin: nan},
			want: "extraCullMargin",
		},
		{
			name: "negative visibilityRange begin",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{Begin: -1}},
			want: "visibilityRange begin",
		},
		{
			name: "Inf visibilityRange end",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{End: inf}},
			want: "visibilityRange end",
		},
		{
			name: "end less than begin",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{Begin: 10, End: 5}},
			want: "visibilityRange end",
		},
		{
			name: "negative beginMargin",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{Begin: 5, BeginMargin: -1}},
			want: "visibilityRange beginMargin",
		},
		{
			name: "negative endMargin",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{End: 20, EndMargin: -2}},
			want: "visibilityRange endMargin",
		},
		{
			name: "unknown fade mode",
			obj:  sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{End: 20, Fade: "alpha"}},
			want: "visibilityRange fade",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{tc.obj}}},
			}
			err := sceneformat.Validate(doc)
			if err == nil {
				t.Fatalf("expected error mentioning %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestVisibilityV3VersionGatingAndStrictYAML(t *testing.T) {
	v3Docs := []struct {
		name string
		obj  sceneformat.ObjectDoc
		want string
	}{
		{"castShadow", sceneformat.ObjectDoc{ID: "a", CastShadow: sceneformat.CastShadowOff}, "castShadow"},
		{"layers", sceneformat.ObjectDoc{ID: "a", Layers: 2}, "layers"},
		{"visibilityRange", sceneformat.ObjectDoc{ID: "a", VisibilityRange: &sceneformat.VisibilityRangeDoc{End: 10}}, "visibilityRange"},
		{"skipOcclusion", sceneformat.ObjectDoc{ID: "a", SkipOcclusion: true}, "skipOcclusion"},
		{"extraCullMargin", sceneformat.ObjectDoc{ID: "a", ExtraCullMargin: 1}, "extraCullMargin"},
	}
	for _, tc := range v3Docs {
		t.Run("v3/"+tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 3,
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{tc.obj}}},
			}
			err := sceneformat.Validate(doc)
			if err == nil || !strings.Contains(err.Error(), "version 4") {
				t.Fatalf("expected version 4 gating error for %s, got %v", tc.name, err)
			}
		})
	}

	// Explicit zero-valued v4 fields on ObjectOverride must also be refused in v2/v3.
	emptyCast := sceneformat.CastShadowMode("")
	zeroLayer := uint32(0)
	falseSkip := false
	zeroMargin := float32(0)
	v3Overrides := []struct {
		name string
		ov   sceneformat.ObjectOverride
	}{
		{"castShadow", sceneformat.ObjectOverride{CastShadow: &emptyCast}},
		{"layers", sceneformat.ObjectOverride{Layers: &zeroLayer}},
		{"visibilityRange", sceneformat.ObjectOverride{VisibilityRange: &sceneformat.VisibilityRangeDoc{}}},
		{"skipOcclusion", sceneformat.ObjectOverride{SkipOcclusion: &falseSkip}},
		{"extraCullMargin", sceneformat.ObjectOverride{ExtraCullMargin: &zeroMargin}},
	}
	for _, tc := range v3Overrides {
		t.Run("v3/override/"+tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 3,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID:        "inst",
						Scene:     "prefab.scene.yaml",
						Overrides: map[string]sceneformat.ObjectOverride{"prop": tc.ov},
					}},
				}},
			}
			err := sceneformat.Validate(doc)
			if err == nil || !strings.Contains(err.Error(), "version 4") {
				t.Fatalf("expected version 4 gating error for v3 override %s, got %v", tc.name, err)
			}
		})
	}

	// v3 light with lightMask/shadowMask must also be refused (Light is v4-gated).
	v3Light := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "sun",
				Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, LightMask: 1, ShadowMask: 2},
			}},
		}},
	}
	if err := sceneformat.Validate(v3Light); err == nil || !strings.Contains(err.Error(), "version 4") {
		t.Fatalf("expected version 4 gating error for v3 light with masks, got %v", err)
	}

	// Unknown field inside visibilityRange must be rejected by strict KnownFields(true).
	badYAML := `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
        visibilityRange:
          end: 20
          bogusKey: 1
`
	if _, err := sceneformat.Parse([]byte(badYAML)); err == nil {
		t.Fatal("Parse accepted unknown field inside visibilityRange")
	}
}

func TestVisibilityOverridesCloneMergeAndBuildNodes3D(t *testing.T) {
	prefab := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:         "prop",
				Mesh:       "box",
				CastShadow: sceneformat.CastShadowOn,
				Layers:     scene3d.LayerDefault,
			}},
		}},
	}
	prefabBytes, err := sceneformat.Encode(prefab)
	if err != nil {
		t.Fatalf("Encode prefab: %v", err)
	}
	castOff := sceneformat.CastShadowOff
	layer2 := uint32(1 << 2)
	skipOcc := true
	margin := float32(2.25)
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "inst",
				Scene: "prefab.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{
					"prop": {
						CastShadow:      &castOff,
						Layers:          &layer2,
						SkipOcclusion:   &skipOcc,
						ExtraCullMargin: &margin,
						VisibilityRange: &sceneformat.VisibilityRangeDoc{Begin: 1, End: 30, EndMargin: 5, Fade: sceneformat.VisibilityFadeSelf},
					},
				},
			}},
		}},
	}

	resolved, err := sceneformat.Resolve(scene, newMemScenes(map[string]string{"prefab.scene.yaml": string(prefabBytes)}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	prop := resolved.Layers[0].Objects[0].Children[0]
	if prop.CastShadow != sceneformat.CastShadowOff || prop.Layers != (1<<2) || !prop.SkipOcclusion || prop.ExtraCullMargin != 2.25 {
		t.Fatalf("override not applied: %+v", prop)
	}
	if prop.VisibilityRange == nil || prop.VisibilityRange.End != 30 || prop.VisibilityRange.Fade != sceneformat.VisibilityFadeSelf {
		t.Fatalf("visibilityRange override not applied: %+v", prop.VisibilityRange)
	}

	root := scene3d.NewNode("root")
	nodes, err := sceneformat.BuildNodes3D(resolved, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	if got := nodes.Objects["inst/prop"].Layer; got != (1 << 2) {
		t.Fatalf("BuildNodes3D Layer = %#x, want %#x", got, uint32(1<<2))
	}
}
