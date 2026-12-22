package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestEnvironmentAntialiasingTAARenderImage verifies that environment.antialiasing: "taa"
// round-trips through sceneformat YAML, maps to render3d.AATAA, and runs Halton-jittered
// TAAPass cleanly on direct, HDR, and single-sampled SSR ImageRenderer paths (#4280).
func TestEnvironmentAntialiasingTAARenderImage(t *testing.T) {
	makeDoc := func(withSSR bool) *sceneformat.SceneDoc {
		env := &sceneformat.EnvironmentDoc{
			Sky:          &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#080808"},
			Antialiasing: "taa",
		}
		if withSSR {
			env.SSR = &sceneformat.SSRDoc{Enabled: sceneformat.Bool(true)}
		}
		return &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Environment: env,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
					{ID: "box", Mesh: sceneformat.MeshBox, RotZ: 0.35},
					{ID: "cam", PosZ: 3.2, Camera: &sceneformat.Camera3DDoc{Current: true}},
				},
			}},
		}
	}

	raw, err := sceneformat.Encode(makeDoc(false))
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	if parsed.Environment == nil || parsed.Environment.Antialiasing != "taa" {
		t.Fatalf("parsed antialiasing = %+v, want taa", parsed.Environment)
	}

	for _, tc := range []struct {
		name    string
		hdr     bool
		withSSR bool
	}{
		{"Direct", false, false},
		{"HDR", true, false},
		{"HDRWithSSR", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := makeDoc(tc.withSSR)
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("scenemodel.Build: %v", err)
			}
			if built.Environment.Antialiasing != render3d.AATAA {
				t.Fatalf("Environment.Antialiasing = %v, want AATAA", built.Environment.Antialiasing)
			}

			ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
				Width:  48,
				Height: 48,
				HDR:    tc.hdr,
			})
			if err != nil {
				t.Fatalf("NewImageRenderer(%s): %v", tc.name, err)
			}
			defer ir.Close()

			for frame := range 4 {
				img, err := ir.RenderSceneCamera()
				if err != nil {
					t.Fatalf("RenderSceneCamera(%s, frame %d): %v", tc.name, frame, err)
				}
				c := img.RGBAAt(24, 24)
				if c.R < 30 && c.G < 30 && c.B < 30 {
					t.Errorf("%s TAA frame %d center pixel unexpectedly dark: %+v", tc.name, frame, c)
				}
			}
		})
	}
}

// TestImageRendererHDRTAAOrderBeforeBloomAndDoF verifies that on the HDR path with Glow (Bloom)
// and camera Depth of Field enabled, TAAPass executes first (index 0) ahead of DoF, Bloom, and ToneMap.
func TestImageRendererHDRTAAOrderBeforeBloomAndDoF(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky:          &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#080808"},
			Antialiasing: "taa",
			Glow:         &sceneformat.GlowDoc{Intensity: sceneformat.Float32(0.8)},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}},
				{ID: "box", Mesh: sceneformat.MeshBox, RotZ: 0.35},
				{ID: "cam", PosZ: 3.2, Camera: &sceneformat.Camera3DDoc{Current: true, DOF: &sceneformat.DOFDoc{FocusDistance: 3.2, FocusRange: 1.5, MaxBlur: 3}}},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
		Width: 48, Height: 48, HDR: true,
	})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()

	if _, err := ir.RenderSceneCamera(); err != nil {
		t.Fatalf("RenderSceneCamera: %v", err)
	}
	passes := ir.PostTarget().Composer().Passes()
	idxTAA, idxDoF, idxBloom, idxTonemap := -1, -1, -1, -1
	for i, p := range passes {
		switch p.Name() {
		case "taa":
			idxTAA = i
		case "dof":
			idxDoF = i
		case "bloom":
			idxBloom = i
		case "tonemap":
			idxTonemap = i
		}
	}
	if idxTAA != 0 || idxDoF < 0 || idxBloom < 0 || idxTonemap < 0 || !(idxTAA < idxDoF && idxDoF < idxBloom && idxBloom < idxTonemap) {
		t.Fatalf("unexpected HDR pass order: taa=%d dof=%d bloom=%d tonemap=%d", idxTAA, idxDoF, idxBloom, idxTonemap)
	}
}
