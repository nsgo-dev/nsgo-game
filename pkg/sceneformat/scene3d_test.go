package sceneformat_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSceneV4RoundTripAndDefaults(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Lit Room",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind: sceneformat.SkyHDR,
				HDR:  "env/studio.hdr",
			},
			AmbientColor:     "#223344",
			AmbientIntensity: sceneformat.Float32(0.15),
			IBLIntensity:     sceneformat.Float32(0.8),
			Fog: &sceneformat.FogDoc{
				Mode:          sceneformat.FogExp2,
				Color:         "#445566",
				Density:       0.03,
				MaxOpacity:    sceneformat.Float32(0.9),
				HeightEnabled: true,
				HeightBase:    -1,
				HeightFalloff: 0.25,
				HeightDensity: 0.05,
			},
			Tonemapping: sceneformat.TonemapAgX,
			Exposure:    sceneformat.Float32(1.25),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "sun",
					RotX:  -0.8,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#ffeedd", Intensity: sceneformat.Float32(2.5), Shadows: true},
				},
				{
					ID:    "bulb",
					X:     1,
					Y:     2,
					PosZ:  3,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 6},
				},
				{
					ID: "spot",
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightSpot,
						Range:     10,
						InnerCone: 12,
						OuterCone: sceneformat.Float32(28),
					},
				},
				{
					ID: "cam",
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(55),
						Near:       sceneformat.Float32(0.2),
						Far:        sceneformat.Float32(250),
						ShiftX:     sceneformat.Float32(-0.15),
						ShiftY:     sceneformat.Float32(0.25),
						Current:    true,
					},
				},
			},
		}},
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.HasPrefix(encoded, []byte(sceneformat.SchemaCommentV4+"\n")) {
		t.Fatalf("encoded v4 scene does not start with SchemaCommentV4:\n%s", encoded)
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

	// Verify effective defaults on nil/empty pointers.
	var nilEnv *sceneformat.EnvironmentDoc
	if nilEnv.EffectiveAmbientColor() != "#ffffff" || nilEnv.EffectiveAmbientIntensity() != 0.25 || nilEnv.EffectiveIBLIntensity() != 0 || nilEnv.EffectiveTonemapping() != sceneformat.TonemapNone || nilEnv.EffectiveExposure() != 1 {
		t.Fatalf("unexpected nil EnvironmentDoc defaults")
	}
	hdrEnv := &sceneformat.EnvironmentDoc{Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/a.hdr"}}
	if hdrEnv.EffectiveIBLIntensity() != 1 {
		t.Fatalf("HDR sky default IBL intensity = %v, want 1", hdrEnv.EffectiveIBLIntensity())
	}
	physicalEnv := &sceneformat.EnvironmentDoc{Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyPhysical}}
	if physicalEnv.EffectiveIBLIntensity() != 1 {
		t.Fatalf("physical sky default IBL intensity = %v, want 1", physicalEnv.EffectiveIBLIntensity())
	}
	zero := float32(0)
	physicalEnv.IBLIntensity = &zero
	if physicalEnv.EffectiveIBLIntensity() != 0 {
		t.Fatalf("physical sky explicit iblIntensity 0 = %v, want 0", physicalEnv.EffectiveIBLIntensity())
	}
	var nilLight *sceneformat.LightDoc
	if nilLight.EffectiveIntensity() != 1 || nilLight.EffectiveOuterCone() != 45 || nilLight.EffectiveColor() != "#ffffff" {
		t.Fatalf("unexpected nil LightDoc defaults")
	}
	var nilCam *sceneformat.Camera3DDoc
	if nilCam.EffectiveProjection() != sceneformat.ProjectionPerspective || nilCam.EffectiveFOV() != 60 || nilCam.EffectiveOrthoHeight() != 10 || nilCam.EffectiveNear() != 0.1 || nilCam.EffectiveFar() != 1000 || nilCam.EffectiveShiftX() != 0 || nilCam.EffectiveShiftY() != 0 || nilCam.EffectiveZoom() != 1 || nilCam.EffectiveLayerMask() != scene3d.LayerAll || nilCam.HasAsymmetricOrtho() {
		t.Fatalf("unexpected nil Camera3DDoc defaults")
	}
	origCam := doc.Layers[0].Objects[3].Camera
	clonedCam := origCam.Clone()
	*clonedCam.ShiftX = 0.5
	*clonedCam.ShiftY = -0.5
	if origCam.EffectiveShiftX() != -0.15 || origCam.EffectiveShiftY() != 0.25 {
		t.Fatalf("Clone aliased ShiftX/ShiftY pointers: got (%v, %v)", origCam.EffectiveShiftX(), origCam.EffectiveShiftY())
	}
}

func TestCamera3DDocLayerMaskZoomAndAsymmetricOrtho(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "perspCam",
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(50),
						Zoom:       sceneformat.Float32(2.5),
						LayerMask:  0b1011,
						Current:    true,
					},
				},
				{
					ID: "orthoAsymCam",
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoLeft:   sceneformat.Float32(-4),
						OrthoRight:  sceneformat.Float32(8),
						OrthoBottom: sceneformat.Float32(-2),
						OrthoTop:    sceneformat.Float32(6),
						Zoom:        sceneformat.Float32(1.5),
						LayerMask:   1 << 2,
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
		t.Fatalf("round-trip changed bytes:\n%s\nvs\n%s", encoded, reencoded)
	}
	pCam := parsed.Layers[0].Objects[0].Camera
	if pCam.EffectiveZoom() != 2.5 || pCam.EffectiveLayerMask() != 0b1011 {
		t.Fatalf("perspCam parsed zoom=%v mask=%#x", pCam.EffectiveZoom(), pCam.EffectiveLayerMask())
	}
	oCam := parsed.Layers[0].Objects[1].Camera
	if !oCam.HasAsymmetricOrtho() || *oCam.OrthoLeft != -4 || *oCam.OrthoRight != 8 || *oCam.OrthoBottom != -2 || *oCam.OrthoTop != 6 || oCam.EffectiveZoom() != 1.5 || oCam.EffectiveLayerMask() != 1<<2 {
		t.Fatalf("orthoAsymCam parsed = %+v", oCam)
	}
	cloned := oCam.Clone()
	*cloned.Zoom = 9
	*cloned.OrthoLeft = -99
	if *oCam.Zoom != 1.5 || *oCam.OrthoLeft != -4 {
		t.Fatal("Clone aliased Zoom or OrthoLeft pointer")
	}

	// Validation errors for Zoom and asymmetric ortho bounds.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{"zoom_zero", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          zoom: 0\n", "camera zoom"},
		{"zoom_negative", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          zoom: -2\n", "camera zoom"},
		{"zoom_nan", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          zoom: .nan\n", "camera zoom"},
		{"persp_ortho_left", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          orthoLeft: -1\n", "perspective camera cannot set orthoLeft"},
		{"ortho_partial_bounds", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: orthographic\n          orthoLeft: -1\n          orthoRight: 1\n", "asymmetric orthographic bounds require"},
		{"ortho_height_and_asym", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: orthographic\n          orthoHeight: 10\n          orthoLeft: -1\n          orthoRight: 1\n          orthoBottom: -1\n          orthoTop: 1\n", "cannot set both orthoHeight and asymmetric orthographic bounds"},
		{"ortho_left_ge_right", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: orthographic\n          orthoLeft: 2\n          orthoRight: 2\n          orthoBottom: -1\n          orthoTop: 1\n", "orthoRight"},
		{"ortho_bottom_ge_top", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: orthographic\n          orthoLeft: -2\n          orthoRight: 2\n          orthoBottom: 3\n          orthoTop: 1\n", "orthoTop"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%s) = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestSceneV4ValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"v3_environment", "version: 3\nenvironment:\n  exposure: 1\n", "environment needs version 4"},
		{"v3_light", "version: 3\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: point\n", "light needs version 4"},
		{"v3_camera", "version: 3\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          current: true\n", "camera needs version 4"},
		{"v3_override_light", "version: 3\ninherits: base.scene.yaml\noverrides:\n  l:\n    light:\n      kind: point\n", "light needs version 4"},
		{"bad_light_kind", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: tube\n", "light kind"},
		{"bad_light_color", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: point\n          color: nope\n", "light color"},
		{"neg_light_intensity", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: point\n          intensity: -1\n", "intensity"},
		{"dir_light_range", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: directional\n          range: 5\n", "directional light cannot set range"},
		{"point_light_inner_cone", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: point\n          innerCone: 10\n", "point light cannot set innerCone"},
		{"point_light_outer_cone", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: point\n          outerCone: 30\n", "point light cannot set outerCone"},
		{"spot_inner_ge_outer", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: spot\n          innerCone: 45\n          outerCone: 45\n", "innerCone"},
		{"spot_outer_gt_90", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: l\n        light:\n          kind: spot\n          outerCone: 95\n", "outerCone"},
		{"bad_camera_projection", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: fisheye\n", "camera projection"},
		{"persp_ortho_height", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          orthoHeight: 10\n", "perspective camera cannot set orthoHeight"},
		{"ortho_fov", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          projection: orthographic\n          fov: 60\n", "orthographic camera cannot set fov"},
		{"persp_fov_180", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          fov: 180\n", "camera fov"},
		{"persp_near_zero", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          near: 0\n", "camera near"},
		{"cam_far_le_near", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          near: 10\n          far: 5\n", "camera far"},
		{"two_current_cameras", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c1\n        camera:\n          current: true\n      - id: c2\n        camera:\n          current: true\n", "second current 3D camera"},
		{"bad_sky_kind", "version: 4\nenvironment:\n  sky:\n    kind: plasma\n", "sky kind"},
		{"sky_color_on_gradient", "version: 4\nenvironment:\n  sky:\n    kind: gradient\n    color: \"#000000\"\n", "sky color is only valid"},
		{"sky_zenith_on_color", "version: 4\nenvironment:\n  sky:\n    kind: color\n    zenith: \"#000000\"\n", "sky zenith is only valid"},
		{"sky_hdr_missing_path", "version: 4\nenvironment:\n  sky:\n    kind: hdr\n", "requires hdr path"},
		{"sky_hdr_bad_ext", "version: 4\nenvironment:\n  sky:\n    kind: hdr\n    hdr: env/sky.png\n", "ending in .hdr, .pic or .exr"},
		{"sky_hdr_abs_path", "version: 4\nenvironment:\n  sky:\n    kind: hdr\n    hdr: /env/sky.hdr\n", "relative to the project root"},
		{"sky_hdr_on_color", "version: 4\nenvironment:\n  sky:\n    kind: color\n    hdr: env/sky.hdr\n", "sky hdr is only valid"},
		{"bad_fog_mode", "version: 4\nenvironment:\n  fog:\n    mode: volumetric\n", "fog mode"},
		{"linear_fog_end_le_start", "version: 4\nenvironment:\n  fog:\n    mode: linear\n    start: 20\n    end: 10\n", "greater than start"},
		{"bad_fog_max_opacity", "version: 4\nenvironment:\n  fog:\n    maxOpacity: 0\n", "maxOpacity"},
		{"bad_tonemapping", "version: 4\nenvironment:\n  tonemapping: filmic\n", "tonemapping"},
		{"neg_exposure", "version: 4\nenvironment:\n  exposure: -0.5\n", "exposure"},
		{"neg_ambient", "version: 4\nenvironment:\n  ambientIntensity: -0.1\n", "ambientIntensity"},
		{"neg_ibl", "version: 4\nenvironment:\n  iblIntensity: -0.1\n", "iblIntensity"},
		{"current_color_ambient", "version: 4\nenvironment:\n  ambientColor: currentColor\n", "ambientColor"},
		{"current_color_mix_sky", "version: 4\nenvironment:\n  sky:\n    kind: color\n    color: \"color-mix(in srgb, currentColor 50%, red)\"\n", "sky color"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}

	// Non-finite check on struct validation directly.
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	if err := sceneformat.Validate(&sceneformat.SceneDoc{Version: 4, Environment: &sceneformat.EnvironmentDoc{Exposure: &nan}}); err == nil {
		t.Fatal("Validate accepted NaN exposure")
	}
	for _, tc := range []struct {
		name     string
		cam      sceneformat.Camera3DDoc
		wantPath []string
	}{
		{"shiftX_nan", sceneformat.Camera3DDoc{ShiftX: &nan}, []string{"layers", "0", "objects", "0", "camera", "shiftX"}},
		{"shiftX_pos_inf", sceneformat.Camera3DDoc{ShiftX: &posInf}, []string{"layers", "0", "objects", "0", "camera", "shiftX"}},
		{"shiftX_neg_inf", sceneformat.Camera3DDoc{ShiftX: &negInf}, []string{"layers", "0", "objects", "0", "camera", "shiftX"}},
		{"shiftY_nan", sceneformat.Camera3DDoc{ShiftY: &nan}, []string{"layers", "0", "objects", "0", "camera", "shiftY"}},
		{"shiftY_pos_inf", sceneformat.Camera3DDoc{ShiftY: &posInf}, []string{"layers", "0", "objects", "0", "camera", "shiftY"}},
		{"shiftY_neg_inf", sceneformat.Camera3DDoc{ShiftY: &negInf}, []string{"layers", "0", "objects", "0", "camera", "shiftY"}},
		{"ortho_shiftY_nan", sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, ShiftY: &nan}, []string{"layers", "0", "objects", "0", "camera", "shiftY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "cam", Camera: &tc.cam}},
				}},
			}
			err := sceneformat.Validate(doc)
			if err == nil {
				t.Fatalf("Validate accepted %s", tc.name)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Validate(%s) error = %T (%v), want *sceneformat.FieldError", tc.name, err, err)
			}
			if fmt.Sprint(fe.Path) != fmt.Sprint(tc.wantPath) {
				t.Fatalf("Validate(%s) path = %v, want %v", tc.name, fe.Path, tc.wantPath)
			}
		})
	}

	// YAML parsing rejects .nan and .inf on shiftX/shiftY with a field error too.
	for _, tc := range []struct {
		name      string
		yaml      string
		wantField string
	}{
		{"yaml_shiftX_nan", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          shiftX: .nan\n", "layers[0].objects[0].camera.shiftX"},
		{"yaml_shiftY_inf", "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: c\n        camera:\n          shiftY: .inf\n", "layers[0].objects[0].camera.shiftY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			var fe *loaderr.Error
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) error = %T (%v), want *loaderr.Error", tc.name, err, err)
			}
			if fe.Field != tc.wantField {
				t.Fatalf("Parse(%s) field = %q, want %q", tc.name, fe.Field, tc.wantField)
			}
		})
	}
}

func TestSceneV4ResolveInheritanceAndOverrides(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Sky:         &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#112233"},
			Tonemapping: sceneformat.TonemapReinhard,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "lamp", Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 5}},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(60), Current: true}},
			},
		}},
	}
	child := &sceneformat.SceneDoc{
		Version:  4,
		Inherits: "base.scene.yaml",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:         &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient},
			Tonemapping: sceneformat.TonemapACES,
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"lamp": {Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 12, Intensity: sceneformat.Float32(4)}},
			"cam":  {Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(45), Current: true}},
		},
	}

	baseYAML, err := sceneformat.Encode(base)
	if err != nil {
		t.Fatalf("Encode base: %v", err)
	}
	resolved, err := sceneformat.Resolve(child, mapScenes{"base.scene.yaml": string(baseYAML)})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Environment == nil || resolved.Environment.Tonemapping != sceneformat.TonemapACES || resolved.Environment.Sky.Kind != sceneformat.SkyGradient {
		t.Fatalf("resolved environment = %+v", resolved.Environment)
	}
	if got := resolved.Layers[0].Objects[0].Light; got == nil || got.Range != 12 || got.EffectiveIntensity() != 4 {
		t.Fatalf("resolved lamp light = %+v", got)
	}
	if got := resolved.Layers[0].Objects[1].Camera; got == nil || got.EffectiveFOV() != 45 {
		t.Fatalf("resolved cam = %+v", got)
	}
}

func TestCSGSceneRecordRoundTrip(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: room\n        csg: {op: union, collision: true}\n        children:\n          - id: shell\n            csg: {shape: box, size: [10, 4, 8]}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Layers[0].Objects[0].CSG.Op != "union" || !doc.Layers[0].Objects[0].CSG.Collision {
		t.Fatal("CSG not decoded")
	}
	if _, err := sceneformat.Encode(doc); err != nil {
		t.Fatal(err)
	}
}

func TestCSGValidationRejectsInvalidMetadata(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{"unknown operation", "version: 4\nlayers: [{name: world, objects: [{id: x, csg: {op: xor, shape: box, size: [1, 1, 1]}}]}]"},
		{"empty combiner", "version: 4\nlayers: [{name: world, objects: [{id: x, csg: {op: union}}]}]"},
		{"primitive children", "version: 4\nlayers: [{name: world, objects: [{id: x, csg: {shape: box, size: [1, 1, 1]}, children: [{id: y}]}]}]"},
		{"zero dimensions", "version: 4\nlayers: [{name: world, objects: [{id: x, csg: {shape: box, size: [1, 0, 1]}}]}]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatal("invalid CSG metadata accepted")
			}
		})
	}
}

// TestCSGCombinerOpIsOptional accepts a combiner without an op, which scenemodel.Build combines the same way whatever op a root combiner names.
func TestCSGCombinerOpIsOptional(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: room, csg: {collision: true}, children: [{id: shell, csg: {shape: box, size: [1, 1, 1]}}]}]}]"))
	if err != nil {
		t.Fatalf("CSG combiner without an op rejected: %v", err)
	}
	if c := doc.Layers[0].Objects[0].CSG; c == nil || c.Op != "" || c.Shape != "" {
		t.Fatalf("combiner decoded as %+v, want a combiner with no op", c)
	}
}

// TestCSGOverrideReplacesCombinerWithoutChildren overrides an inherited CSG combiner's op: an override carries no children, so the combiner-needs-children rule must not reject it.
func TestCSGOverrideReplacesCombinerWithoutChildren(t *testing.T) {
	if _, err := sceneformat.Parse([]byte("version: 4\ninherits: base.scene.yaml\noverrides:\n  room:\n    csg: {op: subtract}\n")); err != nil {
		t.Fatalf("CSG combiner override rejected: %v", err)
	}
	_, err := sceneformat.Parse([]byte("version: 4\ninherits: base.scene.yaml\noverrides:\n  room:\n    csg: {op: xor}\n"))
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !strings.Contains(err.Error(), "CSG op") {
		t.Fatalf("CSG override with an unknown op: err = %v, want a CSG op field error", err)
	}
}

// TestSceneSoundAndLightmapValidation refuses sound, sound zone and lightmap values a runtime could not use, in objects and in overrides.
func TestSceneSoundAndLightmapValidation(t *testing.T) {
	obj := "version: 4\nlayers: [{name: world, objects: [{id: x, %s}]}]"
	tests := []struct {
		name, yaml, want string
	}{
		{"empty sound", fmt.Sprintf(obj, "sound: {sound: ''}"), "slash-separated path"},
		{"absolute sound", fmt.Sprintf(obj, "sound: {sound: /sounds/a.sound.yaml}"), "slash-separated path"},
		{"negative far", fmt.Sprintf(obj, "sound: {sound: sounds/a.sound.yaml, far: -1}"), "far"},
		{"infinite cutoff", fmt.Sprintf(obj, "sound: {sound: sounds/a.sound.yaml, farCutoffHz: .inf}"), "farCutoffHz"},
		{"zone without bus", fmt.Sprintf(obj, "soundZone: {fade: 1}"), "requires a bus"},
		{"negative fade", fmt.Sprintf(obj, "soundZone: {bus: cave, fade: -0.5}"), "fade"},
		{"reverb send above 1", fmt.Sprintf(obj, "soundZone: {bus: cave, reverbSend: 1.5}"), "reverbSend"},
		{"negative texel scale", fmt.Sprintf(obj, "lightmap: {static: true, texelScale: -2}"), "texelScale"},
		{"NaN texel scale", fmt.Sprintf(obj, "lightmap: {static: true, texelScale: .nan}"), "texelScale"},
		{"override zone without bus", "version: 4\ninherits: base.scene.yaml\noverrides:\n  x:\n    soundZone: {reverbSend: 0.5}\n", "requires a bus"},
		{"v3 override terrain", "version: 3\ninherits: base.scene.yaml\noverrides:\n  x:\n    terrain: worlds/island.terrain.yaml\n", "terrain needs version 4"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
		})
	}
}

func TestSoundEmitterAndZoneRecords(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: waterfall\n        sound: {sound: sounds/water.sound.yaml, autoplay: true, loop: true, far: 300, doppler: true}\n      - id: cave\n        soundZone: {bus: cave, fade: 0.5, reverbSend: 0.8}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Layers[0].Objects[0].Sound.Sound == "" || doc.Layers[0].Objects[1].SoundZone.Bus != "cave" {
		t.Fatal("sound records not decoded")
	}
}

func TestLightmapSceneSettings(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: wall\n        lightmap: {static: true, texelScale: 2}\n      - id: sun\n        light: {kind: directional, bake: static}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Layers[0].Objects[0].Lightmap.Static || doc.Layers[0].Objects[1].Light.Bake != "static" {
		t.Fatal("lightmap fields not decoded")
	}
	if _, err := sceneformat.Encode(doc); err != nil {
		t.Fatal(err)
	}
}

func TestScene3DObjectAttachmentsRoundTrip(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        label3d: {text: Guard, size: 0.25, billboard: true, outline: '#000000'}\n      - id: path\n        path3d: {closed: true, points: [{p: [0, 0, 0], out: [1, 0, 0]}, {p: [2, 0, 0], in: [-1, 0, 0]}]}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Layers[0].Objects[0].Label3D.Text != "Guard" || !doc.Layers[0].Objects[1].Path3D.Closed {
		t.Fatal("3D attachments not decoded")
	}
	if _, err := sceneformat.Encode(doc); err != nil {
		t.Fatal(err)
	}
}

func TestScene3DAttachmentValidation(t *testing.T) {
	base := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: object\n        %s\n"
	for name, field := range map[string]string{
		"bad decal path":    "decal: {texture: ../mark.png}",
		"bad label size":    "label3d: {text: Sign, size: -1}",
		"bad sprite frames": "sprite3d: {texture: sprites/sign.png, frames: [2, 0]}",
		"bad path points":   "path3d: {points: [{p: [0, 0, 0]}]}",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(fmt.Sprintf(base, field))); err == nil {
				t.Fatal("accepted invalid 3D attachment")
			}
		})
	}
}

// TestLabel3DBoxFields checks that label3d's width, height, align, fit and lineSpacing decode, save back unchanged and in a fixed order, and are left out of a label that does not set them.
func TestLabel3DBoxFields(t *testing.T) {
	const src = "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        label3d:\n          text: Open late\n          size: 0.2\n          width: 1.5\n          height: 0.5\n          align: left\n          fit: shrink\n          lineSpacing: 1.25\n"
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := *doc.Layers[0].Objects[0].Label3D
	want := sceneformat.Label3DDoc{Text: "Open late", Size: 0.2, Width: 1.5, Height: 0.5, Align: "left", Fit: "shrink", LineSpacing: 1.25}
	if got != want {
		t.Fatalf("decoded label3d = %+v, want %+v", got, want)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("          width: 1.5\n          height: 0.5\n          align: left\n          fit: shrink\n          lineSpacing: 1.25\n")) {
		t.Errorf("encoded scene lost or reordered the box fields:\n%s", out)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if *again.Layers[0].Objects[0].Label3D != want {
		t.Errorf("round-tripped label3d = %+v, want %+v", *again.Layers[0].Objects[0].Label3D, want)
	}

	bare, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        label3d: {text: Guard}\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, err = sceneformat.Encode(bare)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"width", "height", "align", "fit", "lineSpacing"} {
		if bytes.Contains(out, []byte(key+":")) {
			t.Errorf("label without box fields encoded %s:\n%s", key, out)
		}
	}
}

// TestLabel3DBoxFieldValidation checks that a label3d's box fields are refused at their own field when out of range or inconsistent, and accepted otherwise.
func TestLabel3DBoxFieldValidation(t *testing.T) {
	base := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        label3d: {text: Sign, %s}\n"
	for _, tc := range []struct {
		fields string
		field  string
	}{
		{"width: -1", "width"},
		{"width: .nan", "width"},
		{"height: -0.5, fit: shrink", "height"},
		{"height: .inf, fit: shrink", "height"},
		{"lineSpacing: -1", "lineSpacing"},
		{"lineSpacing: .nan", "lineSpacing"},
		{"align: justify", "align"},
		{"align: Left", "align"},
		{"fit: grow", "fit"},
		{"fit: shrink", "fit"},
		{"width: 1, height: 0.5", "height"},
		{"width: 1, height: 0.5, fit: none", "height"},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(fmt.Sprintf(base, tc.fields)))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want a FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); !strings.HasSuffix(got, "label3d."+tc.field) {
				t.Errorf("error at %s (%v), want label3d.%s", got, err, tc.field)
			}
		})
	}
	for _, fields := range []string{
		"width: 1",
		"width: 1, align: right, lineSpacing: 0.8",
		"width: 1, fit: shrink",
		"height: 0.5, fit: shrink",
		"width: 1, height: 0.5, fit: shrink, align: center",
		"fit: none, align: left",
	} {
		if _, err := sceneformat.Parse([]byte(fmt.Sprintf(base, fields))); err != nil {
			t.Errorf("Parse with %s: %v", fields, err)
		}
	}
}

func TestProceduralAndPhysicalSkySettings(t *testing.T) {
	data := []byte("version: 4\nenvironment: {sky: {kind: physical, rotation: [0, 1, 0], update: incremental, radianceSize: 128, sunDiskScale: 1}}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Environment.Sky.Kind != sceneformat.SkyPhysical || doc.Environment.Sky.RadianceSize != 128 {
		t.Fatal("sky settings not decoded")
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: procedural, update: never}}\n")); err == nil {
		t.Fatal("expected invalid sky update mode")
	}

	// Procedural sky accepts top, horizon and ground, defaults omitted fields, and round-trips deterministically.
	procYAML := []byte("version: 4\nenvironment:\n  sky:\n    kind: procedural\n    top: \"#2f5fa8\"\n    horizon: \"#d8c8b8\"\n    ground: \"#2c241e\"\n    horizonCurve: 0.2\n    rotation: [0, 0.5, 0]\n    radianceSize: 64\n    sunDiskScale: 1.5\n")
	procDoc, err := sceneformat.Parse(procYAML)
	if err != nil {
		t.Fatalf("Parse procedural sky with horizon/ground: %v", err)
	}
	sky := procDoc.Environment.Sky
	if sky.Top != "#2f5fa8" || sky.Horizon != "#d8c8b8" || sky.Ground != "#2c241e" || sky.HorizonCurve != 0.2 || sky.RadianceSize != 64 || sky.SunDiskScale != 1.5 {
		t.Fatalf("procedural sky fields mismatch: %+v", sky)
	}
	enc1, err := sceneformat.Encode(procDoc)
	if err != nil {
		t.Fatalf("Encode procedural sky: %v", err)
	}
	procDoc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("re-Parse procedural sky: %v", err)
	}
	enc2, err := sceneformat.Encode(procDoc2)
	if err != nil {
		t.Fatalf("re-Encode procedural sky: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("procedural sky round-trip not deterministic:\n%s\nvs\n%s", enc1, enc2)
	}

	// Procedural sky defaults when omitted.
	minProc, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: procedural}}\n"))
	if err != nil {
		t.Fatalf("Parse minimal procedural sky: %v", err)
	}
	ms := minProc.Environment.Sky
	if ms.EffectiveTop() != "#3d6194" || ms.EffectiveHorizon() != "#a8b8c7" || ms.EffectiveGround() != "#2b2b2e" || ms.EffectiveHorizonCurve() != 0.15 {
		t.Fatalf("unexpected procedural sky defaults: top=%q horizon=%q ground=%q curve=%v", ms.EffectiveTop(), ms.EffectiveHorizon(), ms.EffectiveGround(), ms.EffectiveHorizonCurve())
	}

	// Horizon and ground remain refused on color, hdr and physical; zenith remains refused on procedural.
	for name, tc := range map[string]struct{ yaml, path string }{
		"color horizon":      {"version: 4\nenvironment: {sky: {kind: color, horizon: \"#a8b8c7\"}}\n", "environment.sky.horizon"},
		"color ground":       {"version: 4\nenvironment: {sky: {kind: color, ground: \"#2b2b2e\"}}\n", "environment.sky.ground"},
		"hdr horizon":        {"version: 4\nenvironment: {sky: {kind: hdr, hdr: env/sky.hdr, horizon: \"#a8b8c7\"}}\n", "environment.sky.horizon"},
		"hdr ground":         {"version: 4\nenvironment: {sky: {kind: hdr, hdr: env/sky.hdr, ground: \"#2b2b2e\"}}\n", "environment.sky.ground"},
		"physical horizon":   {"version: 4\nenvironment: {sky: {kind: physical, horizon: \"#a8b8c7\"}}\n", "environment.sky.horizon"},
		"physical ground":    {"version: 4\nenvironment: {sky: {kind: physical, ground: \"#2b2b2e\"}}\n", "environment.sky.ground"},
		"procedural zenith":  {"version: 4\nenvironment: {sky: {kind: procedural, zenith: \"#3d6194\"}}\n", "environment.sky.zenith"},
		"procedural bad hor": {"version: 4\nenvironment: {sky: {kind: procedural, horizon: notacolor}}\n", "environment.sky.horizon"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) error = %v, want FieldError", name, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("Parse(%s) FieldError path = %s, want %s (%v)", name, got, tc.path, err)
			}
		})
	}
}

func TestPhysicalSkyAtmosphere(t *testing.T) {
	data := []byte("version: 4\nenvironment:\n  sky:\n    kind: physical\n    atmosphere:\n      planetRadius: 1000000\n      atmosphereHeight: 20000\n      observerAltitude: 50000\n      rayleighScattering: [2e-05, 1.4e-05, 6e-06]\n      rayleighScaleHeight: 11000\n      mieScattering: 0\n      mieScaleHeight: 3000\n      mieG: 0\n      ozoneAbsorption: [6.5e-07, 1.881e-06, 8.5e-08]\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	a := doc.Environment.Sky.Atmosphere
	if a == nil || *a.PlanetRadius != 1e6 || *a.ObserverAltitude != 5e4 || *a.RayleighScattering != [3]float32{2e-5, 1.4e-5, 6e-6} || *a.MieScattering != 0 || *a.MieG != 0 || a.OzoneAbsorption == nil {
		t.Fatalf("atmosphere not decoded: %+v", a)
	}
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(enc, []byte("atmosphere:")) || !bytes.Contains(enc, []byte("mieG: 0")) {
		t.Fatalf("encoded scene lost the atmosphere or its explicit zeros:\n%s", enc)
	}
	again, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatal(err)
	}
	if enc2, err := sceneformat.Encode(again); err != nil || !bytes.Equal(enc, enc2) {
		t.Fatalf("atmosphere round-trip is not lossless (%v):\n%s\nvs\n%s", err, enc, enc2)
	}
	clone := doc.Environment.Sky.Clone()
	*clone.Atmosphere.PlanetRadius = 2
	clone.Atmosphere.RayleighScattering[0] = 2
	if *a.PlanetRadius != 1e6 || a.RayleighScattering[0] != 2e-5 {
		t.Fatal("SkyDoc.Clone shares the atmosphere with the original")
	}

	partial, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: physical, atmosphere: {observerAltitude: 1200}}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if pa := partial.Environment.Sky.Atmosphere; *pa.ObserverAltitude != 1200 || pa.PlanetRadius != nil || pa.MieG != nil {
		t.Fatalf("partial atmosphere decoded as %+v", pa)
	}

	for name, tc := range map[string]struct{ atmosphere, path string }{
		"zero planet radius":         {"{planetRadius: 0}", "environment.sky.atmosphere.planetRadius"},
		"negative atmosphere height": {"{atmosphereHeight: -1}", "environment.sky.atmosphere.atmosphereHeight"},
		"zero observer altitude":     {"{observerAltitude: 0}", "environment.sky.atmosphere.observerAltitude"},
		"infinite observer altitude": {"{observerAltitude: .inf}", "environment.sky.atmosphere.observerAltitude"},
		"negative rayleigh":          {"{rayleighScattering: [1e-5, -1e-5, 1e-5]}", "environment.sky.atmosphere.rayleighScattering.1"},
		"zero rayleigh scale height": {"{rayleighScaleHeight: 0}", "environment.sky.atmosphere.rayleighScaleHeight"},
		"negative mie":               {"{mieScattering: -1e-6}", "environment.sky.atmosphere.mieScattering"},
		"zero mie scale height":      {"{mieScaleHeight: 0}", "environment.sky.atmosphere.mieScaleHeight"},
		"mie g of one":               {"{mieG: 1}", "environment.sky.atmosphere.mieG"},
		"mie g below minus one":      {"{mieG: -1.5}", "environment.sky.atmosphere.mieG"},
		"nan ozone":                  {"{ozoneAbsorption: [0, .nan, 0]}", "environment.sky.atmosphere.ozoneAbsorption.1"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: physical, atmosphere: " + tc.atmosphere + "}}\n"))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}
	for _, kind := range []string{"color", "gradient", "procedural"} {
		_, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: " + kind + ", atmosphere: {observerAltitude: 10}}}\n"))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || strings.Join(fe.Path, ".") != "environment.sky.atmosphere" {
			t.Fatalf("kind %s accepted an atmosphere or named the wrong field: %v", kind, err)
		}
	}
	for _, block := range []string{"{ozone: [0, 0, 0]}", "{rayleighScattering: [1e-5, 1e-5]}"} {
		if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: physical, atmosphere: " + block + "}}\n")); err == nil {
			t.Fatalf("Parse accepted atmosphere %s", block)
		}
	}
}

func TestColorGradingAndSSRSettings(t *testing.T) {
	data := []byte("version: 4\nenvironment: {adjustments: {brightness: 1, contrast: 1.1, saturation: 0.9, lut: textures/look.cube, lutStrength: 0.75}, autoExposure: {enabled: true, minEV: -2, maxEV: 4, speed: 2, scale: 1}, ssr: {enabled: true, maxSteps: 32, fadeIn: 0.1, fadeOut: 0.8, depthTolerance: 0.02, roughnessCutoff: 0.4}}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Environment.Adjustments == nil || doc.Environment.SSR.MaxSteps != 32 {
		t.Fatal("settings not decoded")
	}
	if doc.Environment.Adjustments.EffectiveLUTStrength() != 0.75 || !doc.Environment.AutoExposure.EffectiveEnabled() || !doc.Environment.SSR.EffectiveEnabled() || doc.Environment.SSR.EffectiveRoughnessCutoff() != 0.4 {
		t.Fatalf("unexpected effective values: adj=%+v ae=%+v ssr=%+v", doc.Environment.Adjustments, doc.Environment.AutoExposure, doc.Environment.SSR)
	}

	// Deterministic YAML round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", enc1, enc2)
	}

	// Omitting enabled defaults EffectiveEnabled() to true; explicit false disables.
	minDoc, err := sceneformat.Parse([]byte("version: 4\nenvironment: {adjustments: {lut: textures/look.png}, autoExposure: {minEV: -2, maxEV: 2}, ssr: {maxSteps: 16}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if minDoc.Environment.Adjustments.EffectiveLUTStrength() != 1 || !minDoc.Environment.AutoExposure.EffectiveEnabled() || !minDoc.Environment.SSR.EffectiveEnabled() || minDoc.Environment.SSR.EffectiveRoughnessCutoff() != 0.5 {
		t.Fatalf("unexpected default effective values: adj=%+v ae=%+v ssr=%+v", minDoc.Environment.Adjustments, minDoc.Environment.AutoExposure, minDoc.Environment.SSR)
	}
	if lo, hi := minDoc.Environment.AutoExposure.EffectiveEVRange(); lo != -2 || hi != 2 {
		t.Fatalf("EffectiveEVRange = [%v, %v], want [-2, 2]", lo, hi)
	}
	speedOnly, err := sceneformat.Parse([]byte("version: 4\nenvironment: {autoExposure: {speed: 3}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if lo, hi := speedOnly.Environment.AutoExposure.EffectiveEVRange(); lo != -4 || hi != 4 {
		t.Fatalf("omitted EV range = [%v, %v], want default [-4, 4]", lo, hi)
	}
	offDoc, err := sceneformat.Parse([]byte("version: 4\nenvironment: {autoExposure: {enabled: false, minEV: -2, maxEV: 2}, ssr: {enabled: false, maxSteps: 16}}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if offDoc.Environment.AutoExposure.EffectiveEnabled() || offDoc.Environment.SSR.EffectiveEnabled() {
		t.Fatal("explicit enabled: false was not honored")
	}

	// v1..v3 must refuse environment fields.
	for _, ver := range []int{1, 2, 3} {
		raw := fmt.Sprintf("version: %d\nenvironment: {adjustments: {brightness: 1.2}}\n", ver)
		if _, err := sceneformat.Parse([]byte(raw)); err == nil {
			t.Errorf("version %d accepted environment adjustments", ver)
		}
	}

	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {adjustments: {lut: ../bad.png}}\n")); err == nil {
		t.Fatal("expected invalid LUT path")
	}
	for name, data := range map[string]string{
		"non-finite brightness":     "version: 4\nenvironment: {adjustments: {brightness: .nan}}\n",
		"lutStrength > 1":           "version: 4\nenvironment: {adjustments: {lutStrength: 1.5}}\n",
		"lutStrength < 0":           "version: 4\nenvironment: {adjustments: {lutStrength: -0.1}}\n",
		"lutStrength nan":           "version: 4\nenvironment: {adjustments: {lutStrength: .nan}}\n",
		"non-finite exposure speed": "version: 4\nenvironment: {autoExposure: {speed: .inf}}\n",
		"minEV > maxEV":             "version: 4\nenvironment: {autoExposure: {minEV: 4, maxEV: -2}}\n",
		"negative ssr tolerance":    "version: 4\nenvironment: {ssr: {depthTolerance: -0.1}}\n",
		"ssr maxSteps below 4":      "version: 4\nenvironment: {ssr: {maxSteps: 2}}\n",
		"ssr maxSteps above 128":    "version: 4\nenvironment: {ssr: {maxSteps: 500}}\n",
		"roughnessCutoff > 1":       "version: 4\nenvironment: {ssr: {roughnessCutoff: 1.2}}\n",
		"roughnessCutoff < 0":       "version: 4\nenvironment: {ssr: {roughnessCutoff: -0.2}}\n",
		"roughnessCutoff nan":       "version: 4\nenvironment: {ssr: {roughnessCutoff: .nan}}\n",
		"unknown field in ssr":      "version: 4\nenvironment: {ssr: {unknownFlag: true}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(data)); err == nil {
				t.Fatal("accepted invalid post-processing value")
			}
		})
	}

	clone := doc.Clone()
	clone.Environment.Adjustments.Brightness = 2
	*clone.Environment.Adjustments.LUTStrength = 0.2
	*clone.Environment.AutoExposure.Enabled = false
	clone.Environment.AutoExposure.Speed = 3
	*clone.Environment.SSR.Enabled = false
	*clone.Environment.SSR.RoughnessCutoff = 0.9
	clone.Environment.SSR.MaxSteps = 64
	if doc.Environment.Adjustments.Brightness == 2 || *doc.Environment.Adjustments.LUTStrength == 0.2 ||
		!*doc.Environment.AutoExposure.Enabled || doc.Environment.AutoExposure.Speed == 3 ||
		!*doc.Environment.SSR.Enabled || *doc.Environment.SSR.RoughnessCutoff == 0.9 || doc.Environment.SSR.MaxSteps == 64 {
		t.Fatal("environment clone shares post-processing pointers")
	}

	// 3-way merge of independent fields in adjustments/autoExposure/ssr must merge cleanly.
	base := doc.Clone()
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Environment.Adjustments.Brightness = 1.25
	theirs.Environment.Adjustments.LUT = "textures/warm.cube"
	ours.Environment.AutoExposure.Speed = 3.5
	theirs.Environment.AutoExposure.MaxEV = 5.0
	ours.Environment.SSR.MaxSteps = 48
	theirs.Environment.SSR.RoughnessCutoff = sceneformat.Float32(0.35)
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Environment.Adjustments.Brightness != 1.25 || res.Doc.Environment.Adjustments.LUT != "textures/warm.cube" ||
		res.Doc.Environment.AutoExposure.Speed != 3.5 || res.Doc.Environment.AutoExposure.MaxEV != 5.0 ||
		res.Doc.Environment.SSR.MaxSteps != 48 || res.Doc.Environment.SSR.EffectiveRoughnessCutoff() != 0.35 {
		t.Fatalf("merged environment lost fields: adj=%+v ae=%+v ssr=%+v", res.Doc.Environment.Adjustments, res.Doc.Environment.AutoExposure, res.Doc.Environment.SSR)
	}
}

func TestColorAdjustExtendedGradingYAML(t *testing.T) {
	raw := []byte("version: 4\nenvironment:\n  adjustments:\n    brightness: 1.05\n    contrast: 1.1\n    saturation: 0.95\n    temperature: 0.35\n    tint: -0.2\n    lift: [0.02, -0.01, 0.04]\n    gamma: [0.1, 0, -0.15]\n    gain: [0.25, 0.05, -0.1]\n    hueShift: -30\n    lut: textures/film.3dl\n    lutStrength: 0.6\n")
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse extended ColorAdjustDoc: %v", err)
	}
	adj := doc.Environment.Adjustments
	if adj == nil || adj.Temperature != 0.35 || adj.Tint != -0.2 || adj.HueShift != -30 ||
		adj.Lift != ([3]float32{0.02, -0.01, 0.04}) ||
		adj.Gamma != ([3]float32{0.1, 0, -0.15}) ||
		adj.Gain != ([3]float32{0.25, 0.05, -0.1}) ||
		adj.LUT != "textures/film.3dl" {
		t.Fatalf("unexpected decoded ColorAdjustDoc: %+v", adj)
	}

	// Deterministic round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("extended ColorAdjustDoc round-trip mismatch:\n%s\nvs\n%s", enc1, enc2)
	}

	// Zero lift/gamma/gain must be omitted on Encode.
	minimal, err := sceneformat.Parse([]byte("version: 4\nenvironment: {adjustments: {brightness: 1.2}}\n"))
	if err != nil {
		t.Fatalf("Parse minimal: %v", err)
	}
	minYAML, err := sceneformat.Encode(minimal)
	if err != nil {
		t.Fatalf("Encode minimal: %v", err)
	}
	for _, omitted := range []string{"lift:", "gamma:", "gain:", "temperature:", "tint:", "hueShift:"} {
		if strings.Contains(string(minYAML), omitted) {
			t.Errorf("minimal ColorAdjustDoc YAML unexpectedly emitted %q:\n%s", omitted, minYAML)
		}
	}

	// Clone must not alias arrays.
	cl := doc.Clone()
	cl.Environment.Adjustments.Lift[0] = 0.9
	cl.Environment.Adjustments.Gamma[1] = 0.5
	cl.Environment.Adjustments.Gain[2] = 2.0
	if doc.Environment.Adjustments.Lift[0] == 0.9 || doc.Environment.Adjustments.Gamma[1] == 0.5 || doc.Environment.Adjustments.Gain[2] == 2.0 {
		t.Fatal("Clone shared ColorAdjustDoc arrays")
	}

	// Strict range & finiteness validation with exact FieldError paths.
	invalidCases := map[string]struct {
		yaml string
		path string
	}{
		"temperature > 1":  {"version: 4\nenvironment: {adjustments: {temperature: 1.5}}\n", "environment.adjustments.temperature"},
		"temperature < -1": {"version: 4\nenvironment: {adjustments: {temperature: -1.2}}\n", "environment.adjustments.temperature"},
		"temperature nan":  {"version: 4\nenvironment: {adjustments: {temperature: .nan}}\n", "environment.adjustments.temperature"},
		"tint > 1":         {"version: 4\nenvironment: {adjustments: {tint: 1.1}}\n", "environment.adjustments.tint"},
		"tint inf":         {"version: 4\nenvironment: {adjustments: {tint: .inf}}\n", "environment.adjustments.tint"},
		"lift > 1":         {"version: 4\nenvironment: {adjustments: {lift: [0, 1.2, 0]}}\n", "environment.adjustments.lift.1"},
		"lift nan":         {"version: 4\nenvironment: {adjustments: {lift: [.nan, 0, 0]}}\n", "environment.adjustments.lift.0"},
		"gamma < -1":       {"version: 4\nenvironment: {adjustments: {gamma: [0, 0, -1.5]}}\n", "environment.adjustments.gamma.2"},
		"gain < -1":        {"version: 4\nenvironment: {adjustments: {gain: [-1.1, 0, 0]}}\n", "environment.adjustments.gain.0"},
		"gain > 4":         {"version: 4\nenvironment: {adjustments: {gain: [0, 4.5, 0]}}\n", "environment.adjustments.gain.1"},
		"hueShift > 180":   {"version: 4\nenvironment: {adjustments: {hueShift: 200}}\n", "environment.adjustments.hueShift"},
		"hueShift < -180":  {"version: 4\nenvironment: {adjustments: {hueShift: -190}}\n", "environment.adjustments.hueShift"},
		"hueShift nan":     {"version: 4\nenvironment: {adjustments: {hueShift: .nan}}\n", "environment.adjustments.hueShift"},
	}
	for name, tc := range invalidCases {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) = %v, want FieldError", name, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Errorf("Parse(%s) path = %q, want %q (%v)", name, got, tc.path, err)
			}
		})
	}

	// 3-way merge: single-sided edit preserves all 6 new grading fields.
	t.Run("merge_single_sided_and_concurrent", func(t *testing.T) {
		base := doc.Clone()
		ours := doc.Clone()
		theirs := doc.Clone()
		ours.Environment.Adjustments.Temperature = -0.25
		ours.Environment.Adjustments.Lift = [3]float32{0.05, 0.02, -0.03}
		ours.Environment.Adjustments.HueShift = 45
		theirs.Environment.Adjustments.Tint = 0.3
		theirs.Environment.Adjustments.Gamma = [3]float32{-0.1, 0.05, 0.15}
		theirs.Environment.Adjustments.Gain = [3]float32{0.4, 0.1, -0.2}

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge concurrent extended grading: %v", err)
		}
		if len(res.Conflicts) != 0 {
			t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
		}
		got := res.Doc.Environment.Adjustments
		if got.Temperature != -0.25 || got.Tint != 0.3 || got.HueShift != 45 ||
			got.Lift != ([3]float32{0.05, 0.02, -0.03}) ||
			got.Gamma != ([3]float32{-0.1, 0.05, 0.15}) ||
			got.Gain != ([3]float32{0.4, 0.1, -0.2}) {
			t.Fatalf("concurrent merge lost extended grading fields: %+v", got)
		}

		// Single-sided edit on brightness must preserve unchanged extended fields.
		ours2 := doc.Clone()
		theirs2 := doc.Clone()
		ours2.Environment.Adjustments.Brightness = 1.3
		res2, err := sceneformat.Merge(base, ours2, theirs2)
		if err != nil || len(res2.Conflicts) != 0 {
			t.Fatalf("Merge single-sided brightness: err=%v conflicts=%+v", err, res2.Conflicts)
		}
		got2 := res2.Doc.Environment.Adjustments
		if got2.Brightness != 1.3 || got2.Temperature != 0.35 || got2.Tint != -0.2 || got2.HueShift != -30 ||
			got2.Lift != ([3]float32{0.02, -0.01, 0.04}) ||
			got2.Gamma != ([3]float32{0.1, 0, -0.15}) ||
			got2.Gain != ([3]float32{0.25, 0.05, -0.1}) {
			t.Fatalf("single-sided merge dropped unchanged extended fields: %+v", got2)
		}

		// Single-sided edit on Temperature only (changing a new field alone must not be ignored by colorAdjustEqual).
		ours3 := doc.Clone()
		theirs3 := doc.Clone()
		theirs3.Environment.Adjustments.Temperature = 0.8
		res3, err := sceneformat.Merge(base, ours3, theirs3)
		if err != nil || len(res3.Conflicts) != 0 {
			t.Fatalf("Merge single-sided temperature: err=%v conflicts=%+v", err, res3.Conflicts)
		}
		if res3.Doc.Environment.Adjustments.Temperature != 0.8 {
			t.Fatalf("single-sided temperature edit lost: got %v, want 0.8", res3.Doc.Environment.Adjustments.Temperature)
		}
	})
}

func TestPostProcessSceneSettings(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: camera\n        camera: {dof: {focusDistance: 6, focusRange: 2, maxBlur: 5}}\nenvironment: {glow: {intensity: 0.8, threshold: 1, softKnee: 0.5, radius: 1, halfRes: true}, ssao: {radius: 0.5, intensity: 1, samples: 12}, antialiasing: fxaa}\n")
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Environment.Glow == nil || doc.Environment.Antialiasing != "fxaa" {
		t.Fatal("post settings not decoded")
	}
	if doc.Environment.Glow.Intensity == nil || *doc.Environment.Glow.Intensity != 0.8 ||
		doc.Environment.Glow.Threshold == nil || *doc.Environment.Glow.Threshold != 1 ||
		doc.Environment.Glow.SoftKnee == nil || *doc.Environment.Glow.SoftKnee != 0.5 ||
		doc.Environment.Glow.Radius != 1 || !doc.Environment.Glow.HalfRes {
		t.Fatalf("glow = %+v, want intensity=0.8 threshold=1 softKnee=0.5 radius=1 halfRes=true", doc.Environment.Glow)
	}
	clone := doc.Clone()
	*clone.Environment.Glow.Intensity = 2
	*clone.Environment.Glow.Threshold = 3
	*clone.Environment.Glow.SoftKnee = 0.25
	clone.Environment.SSAO.Radius = 2
	clone.Layers[0].Objects[0].Camera.DOF.MaxBlur = 9
	if *doc.Environment.Glow.Intensity == 2 || *doc.Environment.Glow.Threshold == 3 || *doc.Environment.Glow.SoftKnee == 0.25 || doc.Environment.SSAO.Radius == 2 || doc.Layers[0].Objects[0].Camera.DOF.MaxBlur == 9 {
		t.Fatal("post-processing clone shares pointers")
	}
	// Omitted glow fields stay nil; explicit 0 fields decode as non-nil zero pointers and round-trip.
	omitted, err := sceneformat.Parse([]byte("version: 4\nenvironment: {glow: {}}\n"))
	if err != nil {
		t.Fatalf("parse omitted glow: %v", err)
	}
	if omitted.Environment.Glow == nil || omitted.Environment.Glow.Intensity != nil || omitted.Environment.Glow.Threshold != nil || omitted.Environment.Glow.SoftKnee != nil {
		t.Fatalf("omitted glow = %+v, want nil optional float pointers", omitted.Environment.Glow)
	}
	explicitZero, err := sceneformat.Parse([]byte("version: 4\nenvironment: {glow: {intensity: 0, threshold: 0, softKnee: 0}}\n"))
	if err != nil {
		t.Fatalf("parse explicit zero glow: %v", err)
	}
	g := explicitZero.Environment.Glow
	if g == nil || g.Intensity == nil || *g.Intensity != 0 || g.Threshold == nil || *g.Threshold != 0 || g.SoftKnee == nil || *g.SoftKnee != 0 {
		t.Fatalf("explicit zero glow = %+v, want non-nil zero pointers", g)
	}
	enc, err := sceneformat.Encode(explicitZero)
	if err != nil {
		t.Fatalf("encode explicit zero glow: %v", err)
	}
	rt, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("re-parse explicit zero glow: %v", err)
	}
	rg := rt.Environment.Glow
	if rg == nil || rg.Intensity == nil || *rg.Intensity != 0 || rg.Threshold == nil || *rg.Threshold != 0 || rg.SoftKnee == nil || *rg.SoftKnee != 0 {
		t.Fatalf("round-trip explicit zero glow = %+v, want non-nil zero pointers", rg)
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {antialiasing: smaa}\n")); err != nil {
		t.Fatalf("parse smaa antialiasing: %v", err)
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {antialiasing: taa}\n")); err != nil {
		t.Fatalf("parse taa antialiasing: %v", err)
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {antialiasing: unknown_aa}\n")); err == nil {
		t.Fatal("expected invalid AA mode")
	}
	for name, data := range map[string]string{
		"non-finite glow intensity": "version: 4\nenvironment: {glow: {intensity: .nan}}\n",
		"negative glow intensity":   "version: 4\nenvironment: {glow: {intensity: -0.1}}\n",
		"non-finite glow threshold": "version: 4\nenvironment: {glow: {threshold: .inf}}\n",
		"negative glow threshold":   "version: 4\nenvironment: {glow: {threshold: -1}}\n",
		"non-finite glow softKnee":  "version: 4\nenvironment: {glow: {softKnee: .nan}}\n",
		"out of range softKnee":     "version: 4\nenvironment: {glow: {softKnee: 1.2}}\n",
		"negative glow radius":      "version: 4\nenvironment: {glow: {radius: -1}}\n",
		"non-finite ssao":           "version: 4\nenvironment: {ssao: {radius: .inf}}\n",
		"non-finite dof":            "version: 4\nlayers: [{name: world, objects: [{id: camera, camera: {dof: {maxBlur: .nan}}}]}]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(data)); err == nil {
				t.Fatal("accepted non-finite post-processing value")
			}
		})
	}
}

func TestSSAOValidationAndSchema(t *testing.T) {
	for _, valid := range []string{
		"version: 4\nenvironment: {ssao: {}}\n",
		"version: 4\nenvironment: {ssao: {samples: 0}}\n",
		"version: 4\nenvironment: {ssao: {radius: 0.5, intensity: 4, samples: 4}}\n",
		"version: 4\nenvironment: {ssao: {radius: 1.2, intensity: 1.5, samples: 16}}\n",
	} {
		if _, err := sceneformat.Parse([]byte(valid)); err != nil {
			t.Fatalf("Parse valid SSAO %q: %v", valid, err)
		}
	}

	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	for _, valid := range []string{
		"version: 4\nenvironment:\n  ssao: {}\n",
		"version: 4\nenvironment:\n  ssao:\n    samples: 0\n",
		"version: 4\nenvironment:\n  ssao:\n    radius: 0.5\n    intensity: 4\n    samples: 4\n",
		"version: 4\nenvironment:\n  ssao:\n    samples: 16\n",
	} {
		if err := schema.ValidateYAML([]byte(valid)); err != nil {
			t.Fatalf("SceneSchema rejected valid SSAO %q: %v", valid, err)
		}
	}

	for _, tc := range []struct {
		name     string
		yaml     string
		wantPath string
		schema   bool
	}{
		{"negative radius", "version: 4\nenvironment: {ssao: {radius: -0.1}}\n", "environment.ssao.radius", true},
		{"nan radius", "version: 4\nenvironment: {ssao: {radius: .nan}}\n", "environment.ssao.radius", false},
		{"negative intensity", "version: 4\nenvironment: {ssao: {intensity: -0.5}}\n", "environment.ssao.intensity", true},
		{"intensity over 4", "version: 4\nenvironment: {ssao: {intensity: 4.1}}\n", "environment.ssao.intensity", true},
		{"inf intensity", "version: 4\nenvironment: {ssao: {intensity: .inf}}\n", "environment.ssao.intensity", false},
		{"negative samples", "version: 4\nenvironment: {ssao: {samples: -1}}\n", "environment.ssao.samples", true},
		{"samples 1", "version: 4\nenvironment: {ssao: {samples: 1}}\n", "environment.ssao.samples", true},
		{"samples 3", "version: 4\nenvironment: {ssao: {samples: 3}}\n", "environment.ssao.samples", true},
		{"samples 17", "version: 4\nenvironment: {ssao: {samples: 17}}\n", "environment.ssao.samples", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse accepted invalid SSAO %q", tc.yaml)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("error %T (%v) is not *FieldError", err, err)
			}
			if gotPath := strings.Join(fe.Path, "."); gotPath != tc.wantPath {
				t.Fatalf("FieldError.Path = %q, want %q (err=%v)", gotPath, tc.wantPath, err)
			}
			if tc.schema {
				if err := schema.ValidateYAML([]byte(tc.yaml)); err == nil {
					t.Fatalf("SceneSchema accepted invalid SSAO %q", tc.yaml)
				}
			}
		})
	}
}

func TestLightShadowSettingsRoundTripAndValidation(t *testing.T) {
	data := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: spot\n          shadows: true\n          shadow: {bias: 0.01, normalBias: 0.02, opacity: 0.8, softness: 2, filter: pcss, radius: 0.35, colored: true, cascades: 2, maxDistance: 80}\n          fade: {begin: 20, length: 30, shadow: 10}\n          projector: textures/window.png\n")
	scene, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	sh := scene.Layers[0].Objects[0].Light.Shadow
	if sh.Cascades != 2 || sh.Filter != sceneformat.ShadowFilterPCSS || sh.Radius != 0.35 || !sh.Colored {
		t.Fatalf("shadow fields not decoded: %+v", sh)
	}
	enc, err := sceneformat.Encode(scene)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Layers[0].Objects[0].Light.Shadow != sh {
		t.Fatalf("shadow round-trip mismatch: got %+v, want %+v", rt.Layers[0].Objects[0].Light.Shadow, sh)
	}
	for _, f := range []sceneformat.ShadowFilter{sceneformat.ShadowFilterHard, sceneformat.ShadowFilterPCF3x3, sceneformat.ShadowFilterPCFSoft, sceneformat.ShadowFilterPCSS, sceneformat.ShadowFilterVSM} {
		if _, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sun\n        light:\n          kind: directional\n          shadows: true\n          shadow: {filter: " + string(f) + "}\n")); err != nil {
			t.Fatalf("valid shadow filter %q rejected: %v", f, err)
		}
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: point\n          shadow: {opacity: 2}\n")); err == nil {
		t.Fatal("expected invalid shadow opacity")
	}

	// Point lights accept cubemap cookie images and .ies profiles and round-trip losslessly.
	for _, proj := range []string{"lights/lamp_cube.png", "lights/downlight.ies"} {
		ptData := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: point\n          projector: " + proj + "\n")
		ptScene, err := sceneformat.Parse(ptData)
		if err != nil {
			t.Fatalf("Parse point projector %q: %v", proj, err)
		}
		if got := ptScene.Layers[0].Objects[0].Light.Projector; got != proj {
			t.Fatalf("point projector = %q, want %q", got, proj)
		}
		enc, err := sceneformat.Encode(ptScene)
		if err != nil {
			t.Fatalf("Encode point projector %q: %v", proj, err)
		}
		rt, err := sceneformat.Parse(enc)
		if err != nil {
			t.Fatalf("round-trip Parse point projector %q: %v", proj, err)
		}
		if got := rt.Layers[0].Objects[0].Light.Projector; got != proj {
			t.Fatalf("round-trip point projector = %q, want %q", got, proj)
		}
	}
}

func TestScene3DSettingsRefuseNonFiniteValuesAtTheirField(t *testing.T) {
	obj := func(body string) string {
		return "version: 4\nlayers: [{name: world, objects: [{id: o, " + body + "}]}]\n"
	}
	for name, tc := range map[string]struct{ data, path string }{
		"shadow bias":          {obj("light: {kind: point, shadow: {bias: .nan}}"), "layers.0.objects.0.light.shadow.bias"},
		"shadow filter":        {obj("light: {kind: directional, shadow: {filter: bogus}}"), "layers.0.objects.0.light.shadow.filter"},
		"shadow radius":        {obj("light: {kind: spot, shadow: {radius: -0.5}}"), "layers.0.objects.0.light.shadow.radius"},
		"shadow cascades":      {obj("light: {kind: directional, shadow: {cascades: 5}}"), "layers.0.objects.0.light.shadow.cascades"},
		"fade length":          {obj("light: {kind: point, fade: {length: .inf}}"), "layers.0.objects.0.light.fade.length"},
		"fade dir begin":       {obj("light: {kind: directional, fade: {begin: 10}}"), "layers.0.objects.0.light.fade"},
		"fade dir length":      {obj("light: {kind: directional, fade: {length: 5}}"), "layers.0.objects.0.light.fade"},
		"fade dir shadow":      {obj("light: {kind: directional, fade: {shadow: 8}}"), "layers.0.objects.0.light.fade"},
		"projector path":       {obj("light: {kind: spot, projector: ../cookie.png}"), "layers.0.objects.0.light.projector"},
		"projector point path": {obj("light: {kind: point, projector: ../cookie.png}"), "layers.0.objects.0.light.projector"},
		"projector sun":        {obj("light: {kind: directional, projector: cookie.png}"), "layers.0.objects.0.light.projector"},
		"dof":                  {obj("camera: {dof: {maxBlur: .nan}}"), "layers.0.objects.0.camera.dof.maxBlur"},
		"sky rotation":         {"version: 4\nenvironment: {sky: {kind: procedural, rotation: [0, .nan, 0]}}\n", "environment.sky.rotation.1"},
		"sky horizonCurve":     {"version: 4\nenvironment: {sky: {kind: physical, horizonCurve: .nan}}\n", "environment.sky.horizonCurve"},
		"sky top color":        {"version: 4\nenvironment: {sky: {kind: procedural, top: notacolor}}\n", "environment.sky.top"},
		"sky top kind":         {"version: 4\nenvironment: {sky: {kind: color, top: \"#ffffff\"}}\n", "environment.sky.top"},
		"sky update":           {"version: 4\nenvironment: {sky: {kind: procedural, update: never}}\n", "environment.sky.update"},
		"antialiasing":         {"version: 4\nenvironment: {antialiasing: unknown_aa}\n", "environment.antialiasing"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.data))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want a FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nenvironment: {sky: {kind: procedural, top: \"#88aaff\", rotation: [0, 90, 0], sunDiskScale: 1}}\n")); err != nil {
		t.Fatalf("valid procedural sky refused: %v", err)
	}
}

func TestCSGAndDecalRecordsRefuseUnknownValues(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate collision field": "csg: {shape: box, size: [1, 1, 1], useCollision: true}",
		"subtraction spelling":      "csg: {op: subtraction, shape: box, size: [1, 1, 1]}",
		"unknown shape":             "csg: {shape: prism, radius: 1, height: 1}",
		"torus without tubeRadius":  "csg: {shape: torus, radius: 1}",
		"torus tube >= radius":      "csg: {shape: torus, radius: 1, tubeRadius: 1}",
		"polygon too few points":    "csg: {shape: polygon, points: [[0, 0], [1, 0]], depth: 1}",
		"polygon depth missing":     "csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]]}",
		"polygon spin > 360":        "csg: {shape: polygon, points: [[1, 0], [2, 0], [1, 1]], mode: spin, spinDegrees: 361}",
		"polygon path missing":      "csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]], mode: path}",
		"polygon unknown mode":      "csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]], mode: loft}",
		"polygon unknown rotation":  "csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]], mode: path, path: p, rotation: tilt}",
		"mesh missing path":         "csg: {shape: mesh}",
		"mesh bad path":             "csg: {shape: mesh, mesh: ../escape.glb}",
		"combiner without children": "csg: {op: union}",
		"negative decal layers":     "decal: {texture: decals/a.png, layers: -1}",
	} {
		t.Run(name, func(t *testing.T) {
			data := "version: 4\nlayers: [{name: world, objects: [{id: o, " + body + "}]}]\n"
			if _, err := sceneformat.Parse([]byte(data)); err == nil {
				t.Fatalf("Parse accepted %s", body)
			}
		})
	}
	if _, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: room, csg: {op: subtract, collision: true}, children: [{id: hole, csg: {shape: sphere, radius: 2}}]}]}]\n")); err != nil {
		t.Fatalf("valid CSG subtraction refused: %v", err)
	}
}

func TestCSGExtendedShapesAndSchema(t *testing.T) {
	raw := []byte(`version: 4
layers:
  - name: world
    objects:
      - id: road_curve
        path3d:
          closed: false
          points:
            - p: [0, 0, 0]
            - p: [0, 0, -10]
      - id: blockout
        csg:
          op: union
          collision: true
          collisionLayer: 2
          collisionMask: 5
        children:
          - id: ring
            csg:
              shape: torus
              radius: 2
              tubeRadius: 0.4
              segments: 24
              rings: 12
          - id: wall_poly
            csg:
              shape: polygon
              points: [[0, 0], [2, 0], [2, 1], [0, 1]]
              mode: depth
              depth: 0.5
          - id: lathe
            csg:
              shape: polygon
              points: [[1, 0], [2, 0], [2, 1], [1, 1]]
              mode: spin
              spinDegrees: 180
              spinSides: 12
          - id: road
            csg:
              shape: polygon
              points: [[-1, 0], [1, 0], [1, 0.2], [-1, 0.2]]
              mode: path
              path: road_curve
              interval: 0.5
              rotation: pathFollow
              joined: false
          - id: prop
            csg:
              op: subtract
              shape: mesh
              mesh: models/arch.glb
          - id: engraving
            csg:
              op: subtract
              shape: text
              text: "42"
              font: fonts/Title.ttf
              fontSize: 0.7
              depth: 0.2
              align: center
              lineSpacing: 0.9
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse extended CSG scene: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	encoded2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("CSG encode not lossless/deterministic:\n---1---\n%s\n---2---\n%s", encoded, encoded2)
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	if err := schema.ValidateYAML(encoded); err != nil {
		t.Fatalf("SceneSchema rejected encoded CSG YAML: %v", err)
	}
}

func TestCSGTopRadius(t *testing.T) {
	scene := func(body string) []byte {
		return []byte("version: 4\nlayers: [{name: world, objects: [{id: o, csg: {op: union}, children: [{id: c, " + body + "}]}]}]\n")
	}
	for name, body := range map[string]string{
		"cylinder frustum":       "csg: {shape: cylinder, radius: 1, topRadius: 0.5, height: 2}",
		"cone frustum":           "csg: {shape: cone, radius: 1, topRadius: 0.25, height: 2}",
		"inverted cone":          "csg: {shape: cone, radius: 0, topRadius: 1, height: 2}",
		"cylinder flared top":    "csg: {shape: cylinder, radius: 0.5, topRadius: 1.5, height: 2}",
		"cylinder without top":   "csg: {shape: cylinder, radius: 1, height: 2}",
		"cone without top":       "csg: {shape: cone, radius: 1, height: 2}",
		"cylinder zero top kept": "csg: {shape: cylinder, radius: 1, topRadius: 0, height: 2}",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := sceneformat.Parse(scene(body))
			if err != nil {
				t.Fatalf("Parse refused %s: %v", body, err)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			again, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			if got, want := again.Layers[0].Objects[0].Children[0].CSG.TopRadius, doc.Layers[0].Objects[0].Children[0].CSG.TopRadius; got != want {
				t.Fatalf("topRadius after round trip = %v, want %v", got, want)
			}
			schema, err := sceneformat.SceneSchema(nil)
			if err != nil {
				t.Fatalf("SceneSchema: %v", err)
			}
			if err := schema.ValidateYAML(encoded); err != nil {
				t.Fatalf("SceneSchema rejected %s: %v", encoded, err)
			}
		})
	}
	for name, tc := range map[string]struct{ body, path string }{
		"negative topRadius":            {"csg: {shape: cylinder, radius: 1, topRadius: -0.5, height: 2}", "layers.0.objects.0.children.0.csg.topRadius"},
		"infinite topRadius":            {"csg: {shape: cone, radius: 1, topRadius: .inf, height: 2}", "layers.0.objects.0.children.0.csg.topRadius"},
		"NaN topRadius":                 {"csg: {shape: cone, radius: 1, topRadius: .nan, height: 2}", "layers.0.objects.0.children.0.csg.topRadius"},
		"cylinder with both radii zero": {"csg: {shape: cylinder, radius: 0, topRadius: 0, height: 2}", "layers.0.objects.0.children.0.csg"},
		"cone with both radii zero":     {"csg: {shape: cone, height: 2}", "layers.0.objects.0.children.0.csg"},
		"frustum without height":        {"csg: {shape: cylinder, radius: 1, topRadius: 0.5}", "layers.0.objects.0.children.0.csg"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse(scene(tc.body))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) error = %v, want a FieldError", tc.body, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}

	// A baked lightmap goes stale when a static frustum changes its top radius, and scenes without topRadius keep their hash.
	hash := func(body string) string {
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, lightmap: {static: true}, csg: {op: union}, children: [{id: c, " + body + "}]}]}]\n"))
		if err != nil {
			t.Fatalf("Parse(%s): %v", body, err)
		}
		return sceneformat.LightmapSceneHash(doc)
	}
	plain := hash("csg: {shape: cylinder, radius: 1, height: 2}")
	if plain != hash("csg: {shape: cylinder, radius: 1, topRadius: 0, height: 2}") {
		t.Fatal("LightmapSceneHash changed for topRadius: 0, which is the same as omitting it")
	}
	half := hash("csg: {shape: cylinder, radius: 1, topRadius: 0.5, height: 2}")
	if half == plain || half == hash("csg: {shape: cylinder, radius: 1, topRadius: 0.75, height: 2}") {
		t.Fatal("LightmapSceneHash ignores csg.topRadius")
	}
}
func TestCSGBevel(t *testing.T) {
	scene := func(body string) []byte {
		return []byte("version: 4\nlayers: [{name: world, objects: [{id: o, csg: {op: union}, children: [{id: c, " + body + "}]}]}]\n")
	}
	for name, body := range map[string]string{
		"rounded box":        "csg: {shape: box, size: [1, 1, 1], bevel: 0.15, bevelSegments: 4}",
		"chamfered box":      "csg: {shape: box, size: [1, 2, 3], bevel: 0.2, bevelSegments: 1}",
		"default segments":   "csg: {shape: box, size: [1, 1, 1], bevel: 0.49}",
		"segments clamped":   "csg: {shape: box, size: [1, 1, 1], bevel: 0.1, bevelSegments: 100}",
		"zero bevel kept":    "csg: {shape: box, size: [1, 1, 1], bevel: 0}",
		"segments w/o bevel": "csg: {shape: box, size: [1, 1, 1], bevelSegments: 3}",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := sceneformat.Parse(scene(body))
			if err != nil {
				t.Fatalf("Parse refused %s: %v", body, err)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			again, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			got, want := again.Layers[0].Objects[0].Children[0].CSG, doc.Layers[0].Objects[0].Children[0].CSG
			if got.Bevel != want.Bevel || got.BevelSegments != want.BevelSegments {
				t.Fatalf("bevel after round trip = %v/%d, want %v/%d", got.Bevel, got.BevelSegments, want.Bevel, want.BevelSegments)
			}
			schema, err := sceneformat.SceneSchema(nil)
			if err != nil {
				t.Fatalf("SceneSchema: %v", err)
			}
			if err := schema.ValidateYAML(encoded); err != nil {
				t.Fatalf("SceneSchema rejected %s: %v", encoded, err)
			}
		})
	}
	const child = "layers.0.objects.0.children.0.csg"
	for name, tc := range map[string]struct{ body, path string }{
		"bevel at half the size":      {"csg: {shape: box, size: [1, 0.3, 1], bevel: 0.15}", child + ".bevel"},
		"bevel above half the size":   {"csg: {shape: box, size: [1, 1, 1], bevel: 0.6}", child + ".bevel"},
		"negative bevel":              {"csg: {shape: box, size: [1, 1, 1], bevel: -0.1}", child + ".bevel"},
		"infinite bevel":              {"csg: {shape: box, size: [1, 1, 1], bevel: .inf}", child + ".bevel"},
		"NaN bevel":                   {"csg: {shape: box, size: [1, 1, 1], bevel: .nan}", child + ".bevel"},
		"negative bevelSegments":      {"csg: {shape: box, size: [1, 1, 1], bevel: 0.1, bevelSegments: -1}", child + ".bevelSegments"},
		"bevel on plane":              {"csg: {shape: plane, size: [1, 0.1, 1], bevel: 0.01}", child + ".bevel"},
		"bevel on sphere":             {"csg: {shape: sphere, radius: 1, bevel: 0.2}", child + ".bevel"},
		"bevelSegments on cylinder":   {"csg: {shape: cylinder, radius: 1, height: 2, bevelSegments: 4}", child + ".bevelSegments"},
		"bevelSegments on polygon":    {"csg: {shape: polygon, points: [[0, 0], [1, 0], [0, 1]], depth: 1, bevelSegments: 4}", child + ".bevelSegments"},
		"bevel on torus":              {"csg: {shape: torus, radius: 1, tubeRadius: 0.2, bevel: 0.1}", child + ".bevel"},
		"bevel on capsule":            {"csg: {shape: capsule, radius: 0.5, height: 2, bevel: 0.1}", child + ".bevel"},
		"bevel on cone":               {"csg: {shape: cone, radius: 1, height: 2, bevel: 0.1}", child + ".bevel"},
		"bevel on mesh":               {"csg: {shape: mesh, mesh: models/a.glb, bevel: 0.1}", child + ".bevel"},
		"bevel on a combiner":         {"csg: {op: union, bevel: 0.1}, children: [{id: d, csg: {shape: box, size: [1, 1, 1]}}]", child + ".bevel"},
		"bevelSegments on a combiner": {"csg: {op: union, bevelSegments: 2}, children: [{id: d, csg: {shape: box, size: [1, 1, 1]}}]", child + ".bevelSegments"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse(scene(tc.body))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) error = %v, want a FieldError", tc.body, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}

	// A baked lightmap goes stale when a static box changes its bevel, and boxes without one keep their hash.
	hash := func(body string) string {
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, lightmap: {static: true}, csg: {op: union}, children: [{id: c, " + body + "}]}]}]\n"))
		if err != nil {
			t.Fatalf("Parse(%s): %v", body, err)
		}
		return sceneformat.LightmapSceneHash(doc)
	}
	plain := hash("csg: {shape: box, size: [1, 1, 1]}")
	if plain != hash("csg: {shape: box, size: [1, 1, 1], bevel: 0}") {
		t.Fatal("LightmapSceneHash changed for bevel: 0, which is the same as omitting it")
	}
	rounded := hash("csg: {shape: box, size: [1, 1, 1], bevel: 0.1}")
	if rounded == plain || rounded == hash("csg: {shape: box, size: [1, 1, 1], bevel: 0.2}") {
		t.Fatal("LightmapSceneHash ignores csg.bevel")
	}
	if rounded == hash("csg: {shape: box, size: [1, 1, 1], bevel: 0.1, bevelSegments: 2}") {
		t.Fatal("LightmapSceneHash ignores csg.bevelSegments")
	}
}

const csgTubeScene = `version: 4
layers:
  - name: world
    objects:
      - id: route
        path3d:
          points:
            - {p: [-2, 0, 0], out: [1, 1.5, 0]}
            - {p: [0, 0.5, -1], in: [-1, 0, 0.5], out: [1, 0, -0.5]}
            - {p: [2, 0, 0], in: [-1, 1.5, 0]}
      - id: pipe
        csg:
          shape: tube
          path: route
          radius: 0.15
          segments: 24
          interval: 0.05
`

func TestCSGTubeValidation(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(csgTubeScene))
	if err != nil {
		t.Fatalf("valid tube refused: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	if err := schema.ValidateYAML(encoded); err != nil {
		t.Fatalf("SceneSchema rejected a tube: %v", err)
	}

	for name, tc := range map[string]struct {
		body  string
		field string
	}{
		"missing radius":   {"csg: {shape: tube, path: p}", "radius"},
		"zero radius":      {"csg: {shape: tube, path: p, radius: 0}", "radius"},
		"missing path":     {"csg: {shape: tube, radius: 1}", "path"},
		"points":           {"csg: {shape: tube, path: p, radius: 1, points: [[0, 0], [1, 0], [0, 1]]}", "points"},
		"mode":             {"csg: {shape: tube, path: p, radius: 1, mode: path}", "mode"},
		"depth":            {"csg: {shape: tube, path: p, radius: 1, depth: 1}", "depth"},
		"spinDegrees":      {"csg: {shape: tube, path: p, radius: 1, spinDegrees: 90}", "spinDegrees"},
		"spinSides":        {"csg: {shape: tube, path: p, radius: 1, spinSides: 8}", "spinSides"},
		"size":             {"csg: {shape: tube, path: p, radius: 1, size: [1, 1, 1]}", "size"},
		"height":           {"csg: {shape: tube, path: p, radius: 1, height: 1}", "height"},
		"topRadius":        {"csg: {shape: tube, path: p, radius: 1, topRadius: 1}", "topRadius"},
		"tubeRadius":       {"csg: {shape: tube, path: p, radius: 1, tubeRadius: 0.5}", "tubeRadius"},
		"unknown rotation": {"csg: {shape: tube, path: p, radius: 1, rotation: tilt}", "rotation"},
	} {
		t.Run(name, func(t *testing.T) {
			data := "version: 4\nlayers: [{name: world, objects: [{id: o, " + tc.body + "}]}]\n"
			_, err := sceneformat.Parse([]byte(data))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%s) err = %v, want a *FieldError", tc.body, err)
			}
			want := []string{"layers", "0", "objects", "0", "csg", tc.field}
			if !slices.Equal(fe.Path, want) {
				t.Fatalf("Parse(%s) path = %v, want %v", tc.body, fe.Path, want)
			}
		})
	}
}

func TestSSAORefusesValuesOutsideTheRendererRange(t *testing.T) {
	for name, tc := range map[string]struct{ data, path string }{
		"few samples":  {"version: 4\nenvironment: {ssao: {samples: 2}}\n", "environment.ssao.samples"},
		"many samples": {"version: 4\nenvironment: {ssao: {samples: 17}}\n", "environment.ssao.samples"},
		"intensity":    {"version: 4\nenvironment: {ssao: {intensity: 5}}\n", "environment.ssao.intensity"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.data))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want a FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}
	for _, data := range []string{
		"version: 4\nenvironment: {ssao: {samples: 4, intensity: 4}}\n",
		"version: 4\nenvironment: {ssao: {samples: 16, intensity: 0}}\n",
	} {
		if _, err := sceneformat.Parse([]byte(data)); err != nil {
			t.Errorf("Parse(%q) = %v, want the boundary accepted", data, err)
		}
	}
}

func TestCSGShading(t *testing.T) {
	for name, raw := range map[string]string{
		"standalone auto":             "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: auto}}]}]\n",
		"standalone flat":             "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: cylinder, radius: 1, height: 2, segments: 6, shading: flat}}]}]\n",
		"standalone smooth default":   "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: cylinder, radius: 1, height: 2, shading: smooth}}]}]\n",
		"standalone smooth 45":        "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: cylinder, radius: 1, height: 2, shading: smooth, smoothAngle: 45}}]}]\n",
		"standalone smooth 180":       "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: 180}}]}]\n",
		"root combiner smooth":        "version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shading: smooth, smoothAngle: 60}, children: [{id: c, csg: {shape: box, size: [1, 1, 1]}}]}]}]\n",
		"standalone under plain node": "version: 4\nlayers: [{name: world, objects: [{id: g, x: 1, children: [{id: c, csg: {shape: box, size: [1, 1, 1], shading: flat}}]}]}]\n",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(raw))
			if err != nil {
				t.Fatalf("Parse refused valid scene: %v", err)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			again, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			encoded2, err := sceneformat.Encode(again)
			if err != nil {
				t.Fatalf("Encode 2: %v", err)
			}
			if string(encoded) != string(encoded2) {
				t.Fatalf("round trip changed bytes:\n---1---\n%s\n---2---\n%s", encoded, encoded2)
			}
			schema, err := sceneformat.SceneSchema(nil)
			if err != nil {
				t.Fatalf("SceneSchema: %v", err)
			}
			if err := schema.ValidateYAML(encoded); err != nil {
				t.Fatalf("SceneSchema rejected encoded YAML: %v\n%s", err, encoded)
			}
		})
	}

	// Defaults when omitted.
	var nilCSG *sceneformat.CSGDoc
	if nilCSG.EffectiveShading() != "auto" || nilCSG.EffectiveSmoothAngle() != 30 {
		t.Fatalf("nil CSGDoc defaults = (%q, %v), want (auto, 30)", nilCSG.EffectiveShading(), nilCSG.EffectiveSmoothAngle())
	}

	// Enum, range and root-only errors must report exact field paths.
	for name, tc := range map[string]struct{ raw, path string }{
		"bad enum": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: phong}}]}]\n",
			"layers.0.objects.0.csg.shading",
		},
		"zero smoothAngle": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: 0}}]}]\n",
			"layers.0.objects.0.csg.smoothAngle",
		},
		"negative smoothAngle": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: -5}}]}]\n",
			"layers.0.objects.0.csg.smoothAngle",
		},
		"above 180 smoothAngle": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: 180.5}}]}]\n",
			"layers.0.objects.0.csg.smoothAngle",
		},
		"NaN smoothAngle": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: .nan}}]}]\n",
			"layers.0.objects.0.csg.smoothAngle",
		},
		"Inf smoothAngle": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {shape: box, size: [1, 1, 1], shading: smooth, smoothAngle: .inf}}]}]\n",
			"layers.0.objects.0.csg.smoothAngle",
		},
		"shading on child primitive": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {}, children: [{id: c, csg: {shape: box, size: [1, 1, 1], shading: flat}}]}]}]\n",
			"layers.0.objects.0.children.0.csg.shading",
		},
		"shading auto on child primitive": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {}, children: [{id: c, csg: {shape: box, size: [1, 1, 1], shading: auto}}]}]}]\n",
			"layers.0.objects.0.children.0.csg.shading",
		},
		"smoothAngle on child primitive": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {}, children: [{id: c, csg: {shape: box, size: [1, 1, 1], smoothAngle: 45}}]}]}]\n",
			"layers.0.objects.0.children.0.csg.smoothAngle",
		},
		"shading on nested combiner": {
			"version: 4\nlayers: [{name: world, objects: [{id: o, csg: {}, children: [{id: inner, csg: {shading: smooth}, children: [{id: c, csg: {shape: box, size: [1, 1, 1]}}]}]}]}]\n",
			"layers.0.objects.0.children.0.csg.shading",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.raw))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want a FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}

	// Lightmap hash stays unchanged when shading is omitted or auto, and invalidates for flat/smooth/smoothAngle.
	hash := func(csgBody string) string {
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, lightmap: {static: true}, csg: {" + csgBody + "}}]}]\n"))
		if err != nil {
			t.Fatalf("Parse(%s): %v", csgBody, err)
		}
		return sceneformat.LightmapSceneHash(doc)
	}
	base := hash("shape: cylinder, radius: 1, height: 2")
	if base != hash("shape: cylinder, radius: 1, height: 2, shading: auto") {
		t.Fatal("LightmapSceneHash changed for shading: auto")
	}
	flat := hash("shape: cylinder, radius: 1, height: 2, shading: flat")
	smooth30 := hash("shape: cylinder, radius: 1, height: 2, shading: smooth")
	smooth30Exp := hash("shape: cylinder, radius: 1, height: 2, shading: smooth, smoothAngle: 30")
	smooth45 := hash("shape: cylinder, radius: 1, height: 2, shading: smooth, smoothAngle: 45")
	if flat == base || smooth30 == base || smooth30 == flat || smooth45 == smooth30 {
		t.Fatal("LightmapSceneHash did not distinguish CSG shading modes or smoothAngle")
	}
	if smooth30 != smooth30Exp {
		t.Fatal("LightmapSceneHash differed between omitted smoothAngle and explicit 30")
	}
}

func TestAreaLightValidationAndRoundTrip(t *testing.T) {
	wrap := func(lightYAML string) []byte {
		return []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: softbox\n        light:\n" + lightYAML)
	}

	validCases := []struct {
		name      string
		lightYAML string
		wantSize  [2]float32
	}{
		{
			name:      "minimal_area",
			lightYAML: "          kind: area\n          size: [2, 1]\n",
			wantSize:  [2]float32{2, 1},
		},
		{
			name:      "full_area_dynamic",
			lightYAML: "          kind: area\n          color: \"#fff4e0\"\n          temperature: 3200\n          intensity: 20\n          range: 12\n          size: [2.5, 0.75]\n          lightMask: 3\n          bake: dynamic\n",
			wantSize:  [2]float32{2.5, 0.75},
		},
		{
			name:      "area_bake_off",
			lightYAML: "          kind: area\n          size: [1, 1]\n          bake: off\n",
			wantSize:  [2]float32{1, 1},
		},
		{
			name:      "area_bake_static",
			lightYAML: "          kind: area\n          size: [1, 1]\n          bake: static\n",
			wantSize:  [2]float32{1, 1},
		},
		{
			name:      "area_shadows",
			lightYAML: "          kind: area\n          size: [2, 2]\n          intensity: 30\n          shadows: true\n",
			wantSize:  [2]float32{2, 2},
		},
		{
			name:      "area_disk",
			lightYAML: "          kind: area\n          size: [1, 1]\n          shape: disk\n",
			wantSize:  [2]float32{1, 1},
		},
		{
			name:      "area_ellipse",
			lightYAML: "          kind: area\n          size: [2, 0.5]\n          shape: disk\n          bake: static\n",
			wantSize:  [2]float32{2, 0.5},
		},
		{
			name:      "area_rect_explicit",
			lightYAML: "          kind: area\n          size: [2, 1]\n          shape: rect\n",
			wantSize:  [2]float32{2, 1},
		},
		{
			name:      "area_shadow_cone",
			lightYAML: "          kind: area\n          size: [2, 1]\n          shadows: true\n          outerCone: 75\n          shadow:\n            opacity: 0.8\n",
			wantSize:  [2]float32{2, 1},
		},
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse(wrap(tc.lightYAML))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			gotLight := doc.Layers[0].Objects[0].Light
			if gotLight == nil || gotLight.Kind != sceneformat.LightArea || gotLight.Size != tc.wantSize {
				t.Fatalf("got light %+v, want kind=area size=%v", gotLight, tc.wantSize)
			}
			encoded, err := sceneformat.Encode(doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if err := schema.ValidateYAML(encoded); err != nil {
				t.Fatalf("SceneSchema rejected encoded YAML:\n%s\nerr: %v", encoded, err)
			}
			reparsed, err := sceneformat.Parse(encoded)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			reencoded, err := sceneformat.Encode(reparsed)
			if err != nil {
				t.Fatalf("re-Encode: %v", err)
			}
			if !bytes.Equal(encoded, reencoded) {
				t.Fatalf("round-trip changed bytes:\n--- first ---\n%s\n--- second ---\n%s", encoded, reencoded)
			}
		})
	}

	invalidCases := []struct {
		name      string
		lightYAML string
		wantPath  string
		wantSub   string
	}{
		{
			name:      "missing_size",
			lightYAML: "          kind: area\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "zero_width",
			lightYAML: "          kind: area\n          size: [0, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "zero_height",
			lightYAML: "          kind: area\n          size: [2, 0]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "negative_width",
			lightYAML: "          kind: area\n          size: [-2, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "negative_height",
			lightYAML: "          kind: area\n          size: [2, -1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "nan_width",
			lightYAML: "          kind: area\n          size: [.nan, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "inf_height",
			lightYAML: "          kind: area\n          size: [2, .inf]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "finite and positive",
		},
		{
			name:      "size_on_directional",
			lightYAML: "          kind: directional\n          size: [2, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "directional light cannot set size",
		},
		{
			name:      "size_on_point",
			lightYAML: "          kind: point\n          size: [2, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "point light cannot set size",
		},
		{
			name:      "size_on_spot",
			lightYAML: "          kind: spot\n          size: [2, 1]\n",
			wantPath:  "layers.0.objects.0.light.size",
			wantSub:   "spot light cannot set size",
		},
		{
			name:      "shape_on_point",
			lightYAML: "          kind: point\n          shape: disk\n",
			wantPath:  "layers.0.objects.0.light.shape",
			wantSub:   "point light cannot set shape",
		},
		{
			name:      "unknown_shape",
			lightYAML: "          kind: area\n          size: [2, 1]\n          shape: ellipse\n",
			wantPath:  "layers.0.objects.0.light.shape",
			wantSub:   "want rect, disk, tube or sphere",
		},
		{
			name:      "inner_cone_on_area",
			lightYAML: "          kind: area\n          size: [2, 1]\n          innerCone: 10\n",
			wantPath:  "layers.0.objects.0.light.innerCone",
			wantSub:   "area light cannot set innerCone",
		},
		{
			name:      "outer_cone_on_unshadowed_area",
			lightYAML: "          kind: area\n          size: [2, 1]\n          outerCone: 30\n",
			wantPath:  "layers.0.objects.0.light.outerCone",
			wantSub:   "area light outerCone only shapes its shadow",
		},
		{
			name:      "outer_cone_on_point",
			lightYAML: "          kind: point\n          outerCone: 30\n",
			wantPath:  "layers.0.objects.0.light.outerCone",
			wantSub:   "point light cannot set outerCone",
		},
		{
			name:      "projector_on_hemisphere",
			lightYAML: "          kind: hemisphere\n          projector: tex/gobo.png\n",
			wantPath:  "layers.0.objects.0.light.projector",
			wantSub:   "hemisphere light cannot set projector",
		},
		{
			name:      "ground_color_on_point",
			lightYAML: "          kind: point\n          groundColor: \"#221100\"\n",
			wantPath:  "layers.0.objects.0.light.groundColor",
			wantSub:   "point light cannot set groundColor",
		},
		{
			name:      "two_sided_on_spot",
			lightYAML: "          kind: spot\n          twoSided: true\n",
			wantPath:  "layers.0.objects.0.light.twoSided",
			wantSub:   "spot light cannot set twoSided",
		},
		{
			name:      "shadows_on_hemisphere",
			lightYAML: "          kind: hemisphere\n          shadows: true\n",
			wantPath:  "layers.0.objects.0.light.shadows",
			wantSub:   "hemisphere light cannot cast shadows",
		},
		{
			name:      "range_on_hemisphere",
			lightYAML: "          kind: hemisphere\n          range: 10\n",
			wantPath:  "layers.0.objects.0.light.range",
			wantSub:   "hemisphere light cannot set range",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(wrap(tc.lightYAML))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want *sceneformat.FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.wantPath {
				t.Fatalf("FieldError path = %q, want %q (err: %v)", got, tc.wantPath, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q missing substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestScene3DHemisphereAndAreaUpgradesRoundTrip(t *testing.T) {
	yamlSrc := `version: 4
environment:
  hemisphere:
    skyColor: "#88bbff"
    groundColor: "#443322"
    intensity: 0.65
    up: [0, 0.8, 0.6]
layers:
  - name: world
    objects:
      - id: hemi_obj
        light:
          kind: hemisphere
          color: "#aaccff"
          groundColor: "#332211"
          intensity: 0.8
      - id: rect_panel
        light:
          kind: area
          size: [2, 1]
          shape: rect
          twoSided: true
          projector: tex/stained_glass.png
      - id: tube_lamp
        light:
          kind: area
          size: [3, 0.2]
          shape: tube
      - id: orb_lamp
        light:
          kind: area
          size: [0.5, 0.5]
          shape: sphere
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	rt, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("round-trip Parse: %v", err)
	}
	if rt.Environment == nil || rt.Environment.Hemisphere == nil {
		t.Fatal("missing environment.hemisphere after round-trip")
	}
	h := rt.Environment.Hemisphere
	if h.SkyColor != "#88bbff" || h.GroundColor != "#443322" || h.EffectiveIntensity() != 0.65 || h.Up != ([3]float32{0, 0.8, 0.6}) {
		t.Fatalf("environment.hemisphere = %+v", h)
	}
	objs := rt.Layers[0].Objects
	if objs[0].Light.Kind != sceneformat.LightHemisphere || objs[0].Light.GroundColor != "#332211" {
		t.Fatalf("hemi_obj light = %+v", objs[0].Light)
	}
	if !objs[1].Light.TwoSided || objs[1].Light.Projector != "tex/stained_glass.png" {
		t.Fatalf("rect_panel light = %+v", objs[1].Light)
	}
	if objs[2].Light.Shape != sceneformat.AreaTube || objs[3].Light.Shape != sceneformat.AreaSphere {
		t.Fatalf("shapes = %q, %q", objs[2].Light.Shape, objs[3].Light.Shape)
	}
}

func TestLightmapSceneHashHemisphereAndAreaUpgrades(t *testing.T) {
	baseYAML := `version: 4
environment:
  ambientIntensity: 0.2
layers:
  - name: world
    objects:
      - id: panel
        light:
          kind: area
          size: [2, 1]
          shape: rect
`
	baseDoc, err := sceneformat.Parse([]byte(baseYAML))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	hBase := sceneformat.LightmapSceneHash(baseDoc)

	// Unset shape vs explicit "rect" must produce the exact same digest.
	unsetDoc := baseDoc.Clone()
	unsetDoc.Layers[0].Objects[0].Light.Shape = ""
	if got := sceneformat.LightmapSceneHash(unsetDoc); got != hBase {
		t.Errorf("empty shape digest %q != explicit rect %q", got, hBase)
	}

	// Each new lighting property must invalidate the digest.
	withHemi := baseDoc.Clone()
	withHemi.Environment.Hemisphere = &sceneformat.HemisphereDoc{SkyColor: "#88bbff", GroundColor: "#221100"}
	if got := sceneformat.LightmapSceneHash(withHemi); got == hBase {
		t.Error("adding environment.hemisphere did not change LightmapSceneHash")
	}

	withTwoSided := baseDoc.Clone()
	withTwoSided.Layers[0].Objects[0].Light.TwoSided = true
	if got := sceneformat.LightmapSceneHash(withTwoSided); got == hBase {
		t.Error("setting area light twoSided did not change LightmapSceneHash")
	}

	withTube := baseDoc.Clone()
	withTube.Layers[0].Objects[0].Light.Shape = sceneformat.AreaTube
	if got := sceneformat.LightmapSceneHash(withTube); got == hBase {
		t.Error("changing area light shape to tube did not change LightmapSceneHash")
	}

	withSphere := baseDoc.Clone()
	withSphere.Layers[0].Objects[0].Light.Shape = sceneformat.AreaSphere
	if got := sceneformat.LightmapSceneHash(withSphere); got == hBase || got == sceneformat.LightmapSceneHash(withTube) {
		t.Error("changing area light shape to sphere did not produce distinct LightmapSceneHash")
	}

	hemiObj := baseDoc.Clone()
	hemiObj.Layers[0].Objects = append(hemiObj.Layers[0].Objects, sceneformat.ObjectDoc{
		ID:    "hemi",
		Light: &sceneformat.LightDoc{Kind: sceneformat.LightHemisphere, Color: "#aaccff", GroundColor: "#221100"},
	})
	hHemi1 := sceneformat.LightmapSceneHash(hemiObj)
	hemiObj2 := hemiObj.Clone()
	hemiObj2.Layers[0].Objects[1].Light.GroundColor = "#443322"
	if hHemi2 := sceneformat.LightmapSceneHash(hemiObj2); hHemi2 == hHemi1 {
		t.Error("changing hemisphere light groundColor did not change LightmapSceneHash")
	}
}

func TestSoftBody3DRoundTripValidationAndMerge(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "SoftBody3D Scene",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "ball",
					Mesh: "sphere",
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:               sceneformat.SoftBody3DPressure,
						Mass:               sceneformat.Float32(1.2),
						ParticleRadius:     0.05,
						Pressure:           sceneformat.Float32(1.3),
						PressureCompliance: 1e-5,
						StretchCompliance:  1e-4,
						BendCompliance:     sceneformat.Float32(0.02),
						Friction:           sceneformat.Float32(0.5),
						Restitution:        0.35,
						SelfContact:        true,
						Substeps:           10,
						Iterations:         8,
					},
				},
				{
					ID:   "jelly",
					Mesh: "box",
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:            sceneformat.SoftBody3DShapeMatching,
						Stiffness:       sceneformat.Float32(0.4),
						ShapeCompliance: 1e-4,
					},
				},
				{
					ID:   "tet_cube",
					Mesh: "box",
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:             sceneformat.SoftBody3DTetMesh,
						VolumeCompliance: 1e-5,
					},
				},
				{
					ID:   "banner",
					Mesh: "plane",
					SoftBody3D: &sceneformat.SoftBody3DDoc{
						Mode:            sceneformat.SoftBody3DCloth,
						Cols:            6,
						Rows:            6,
						BreakStretch:    1.3,
						MaxForce:        80,
						Pins:            []string{"topLeft", "topRight"},
						MeshSelfContact: true,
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
		t.Fatalf("round-trip bytes differ:\n%s\n---\n%s", encoded, reencoded)
	}

	// Verify effective defaults on nil.
	var nilSB *sceneformat.SoftBody3DDoc
	if nilSB.EffectiveMode() != sceneformat.SoftBody3DPressure ||
		nilSB.EffectiveMass() != 1 ||
		nilSB.EffectivePressure() != 1 ||
		nilSB.EffectiveStiffness() != 0.5 ||
		nilSB.EffectiveCols() != 8 ||
		nilSB.EffectiveRows() != 8 ||
		nilSB.EffectiveSubsteps() != 8 ||
		nilSB.EffectiveIterations() != 6 {
		t.Fatal("unexpected SoftBody3DDoc defaults on nil")
	}

	// Verify CheckObjectSoftBody3D accepts valid objects.
	for i := range parsed.Layers[0].Objects {
		if err := sceneformat.CheckObjectSoftBody3D(&parsed.Layers[0].Objects[i]); err != nil {
			t.Fatalf("CheckObjectSoftBody3D(%q): %v", parsed.Layers[0].Objects[i].ID, err)
		}
	}

	// Verify Merge cleanly merges independent edits to SoftBody3D.
	ours := parsed.Clone()
	ours.Layers[0].Objects[0].SoftBody3D.Pressure = sceneformat.Float32(1.5)
	theirs := parsed.Clone()
	theirs.Layers[0].Objects[0].SoftBody3D.Restitution = 0.6
	merged, err := sceneformat.Merge(parsed, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	gotSB := merged.Doc.Layers[0].Objects[0].SoftBody3D
	if gotSB.EffectivePressure() != 1.5 || gotSB.Restitution != 0.6 {
		t.Fatalf("merged SoftBody3D = %+v, want pressure=1.5 restitution=0.6", gotSB)
	}

	// Verify strict validation errors.
	wrap := func(version int, sbYAML string) []byte {
		return []byte(fmt.Sprintf("version: %d\nlayers:\n  - name: main\n    objects:\n      - id: sb\n        mesh: sphere\n        softBody3d:\n%s", version, sbYAML))
	}
	invalidCases := []struct {
		name     string
		version  int
		yamlBody string
		wantPath string
		wantSub  string
	}{
		{
			name:     "v3_rejected",
			version:  3,
			yamlBody: "          mode: pressure\n",
			wantPath: "layers.0.objects.0.softBody3d",
			wantSub:  "needs version 4",
		},
		{
			name:     "invalid_mode",
			version:  4,
			yamlBody: "          mode: sponge\n",
			wantPath: "layers.0.objects.0.softBody3d.mode",
			wantSub:  "is invalid",
		},
		{
			name:     "pressure_on_shapeMatching",
			version:  4,
			yamlBody: "          mode: shapeMatching\n          pressure: 1.2\n",
			wantPath: "layers.0.objects.0.softBody3d.pressure",
			wantSub:  "only valid for mode",
		},
		{
			name:     "stiffness_on_pressure",
			version:  4,
			yamlBody: "          mode: pressure\n          stiffness: 0.5\n",
			wantPath: "layers.0.objects.0.softBody3d.stiffness",
			wantSub:  "only valid for mode",
		},
		{
			name:     "volumeCompliance_on_cloth",
			version:  4,
			yamlBody: "          mode: cloth\n          volumeCompliance: 0.01\n",
			wantPath: "layers.0.objects.0.softBody3d.volumeCompliance",
			wantSub:  "only valid for mode",
		},
		{
			name:     "bendCompliance_on_shapeMatching",
			version:  4,
			yamlBody: "          mode: shapeMatching\n          bendCompliance: 0.02\n",
			wantPath: "layers.0.objects.0.softBody3d.bendCompliance",
			wantSub:  "only valid for modes",
		},
		{
			name:     "disableBending_on_tetMesh",
			version:  4,
			yamlBody: "          mode: tetMesh\n          disableBending: true\n",
			wantPath: "layers.0.objects.0.softBody3d.disableBending",
			wantSub:  "only valid for modes",
		},
		{
			name:     "pins_on_pressure",
			version:  4,
			yamlBody: "          mode: pressure\n          pins: [top]\n",
			wantPath: "layers.0.objects.0.softBody3d.pins",
			wantSub:  "only valid for mode",
		},
		{
			name:     "bad_pin_name",
			version:  4,
			yamlBody: "          mode: cloth\n          pins: [center]\n",
			wantPath: "layers.0.objects.0.softBody3d.pins.0",
			wantSub:  "is invalid",
		},
		{
			name:     "breakStretch_leq_1",
			version:  4,
			yamlBody: "          mode: cloth\n          breakStretch: 0.9\n",
			wantPath: "layers.0.objects.0.softBody3d.breakStretch",
			wantSub:  "must be 0 or > 1",
		},
		{
			name:     "restitution_out_of_range",
			version:  4,
			yamlBody: "          mode: pressure\n          restitution: 1.5\n",
			wantPath: "layers.0.objects.0.softBody3d.restitution",
			wantSub:  "in [0, 1]",
		},
		{
			name:     "unknown_field_refused",
			version:  4,
			yamlBody: "          mode: pressure\n          bogusField: 1\n",
			wantPath: "",
			wantSub:  "bogusField",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse(wrap(tc.version, tc.yamlBody))
			if err == nil {
				t.Fatalf("expected Parse error for %s", tc.name)
			}
			if tc.wantPath != "" {
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("Parse error = %v, want *sceneformat.FieldError", err)
				}
				if got := strings.Join(fe.Path, "."); got != tc.wantPath {
					t.Fatalf("FieldError path = %q, want %q (err: %v)", got, tc.wantPath, err)
				}
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q missing substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

// TestDecalLookFieldsRoundTripAndValidate checks #4219's decal angle fade, opacity, tint and texture region: they decode, encode back to the same text, deep-copy through Resolve, and refuse values outside their ranges at the field at fault.
func TestDecalLookFieldsRoundTripAndValidate(t *testing.T) {
	const src = "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: grime\n        decal:\n          texture: fx/sheet.png\n          angleFade: [60, 80]\n          opacity: 0.5\n          tint: '#ff0000'\n          region: [0.5, 0, 0.5, 0.5]\n"
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	d := doc.Layers[0].Objects[0].Decal
	if d.AngleFade == nil || *d.AngleFade != [2]float32{60, 80} || d.Opacity == nil || *d.Opacity != 0.5 || d.Tint != "#ff0000" || d.Region == nil || *d.Region != [4]float32{0.5, 0, 0.5, 0.5} {
		t.Fatalf("decal decoded as %+v", d)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	if out2, err := sceneformat.Encode(again); err != nil || !bytes.Equal(out, out2) {
		t.Fatalf("second encode differs (err %v):\n%s\n---\n%s", err, out, out2)
	}
	for _, key := range []string{"angleFade: [60, 80]", "opacity: 0.5", "tint: '#ff0000'", "region: [0.5, 0, 0.5, 0.5]"} {
		if !bytes.Contains(out, []byte(key)) {
			t.Errorf("encoded scene lacks %s:\n%s", key, out)
		}
	}
	// A record without them encodes none of them, and opacity 0 is kept apart from an omitted opacity.
	plain, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, decal: {texture: fx/a.png}}, {id: hidden, decal: {texture: fx/a.png, opacity: 0}}]}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if o := plain.Layers[0].Objects[1].Decal.Opacity; o == nil || *o != 0 {
		t.Errorf("opacity 0 decoded as %v, want a pointer to 0", o)
	}
	enc, err := sceneformat.Encode(plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"angleFade", "tint", "region"} {
		if bytes.Contains(enc, []byte(key)) {
			t.Errorf("plain decal encodes %s:\n%s", key, enc)
		}
	}
	if !bytes.Contains(enc, []byte("opacity: 0")) {
		t.Errorf("opacity 0 was dropped:\n%s", enc)
	}

	resolved, err := sceneformat.Resolve(doc, nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	rd := resolved.Layers[0].Objects[0].Decal
	*rd.Opacity, rd.AngleFade[0], rd.Region[0] = 0.25, 10, 0.25
	if *d.Opacity != 0.5 || d.AngleFade[0] != 60 || d.Region[0] != 0.5 {
		t.Error("the resolved scene's decal opacity, angle fade or region aliases the source document's")
	}

	for _, tc := range []struct{ field, body string }{
		{"angleFade", "angleFade: [80, 60]"},
		{"angleFade", "angleFade: [-1, 60]"},
		{"angleFade", "angleFade: [60, 91]"},
		{"angleFade", "angleFade: [0, 0]"},
		{"opacity", "opacity: 1.5"},
		{"opacity", "opacity: -0.1"},
		{"tint", "tint: notacolor"},
		{"tint", "tint: currentColor"},
		{"region", "region: [0.5, 0, 0, 0.5]"},
		{"region", "region: [0.6, 0, 0.5, 0.5]"},
		{"region", "region: [-0.1, 0, 0.5, 0.5]"},
		{"region", "region: [0, 0.75, 0.5, 0.5]"},
		{"region", "region: [0, 0, 0, 0]"},
	} {
		data := "version: 4\nlayers: [{name: world, objects: [{id: o, decal: {texture: fx/a.png, " + tc.body + "}}]}]\n"
		_, err := sceneformat.Parse([]byte(data))
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Errorf("Parse(%s) = %v, want a *sceneformat.FieldError", tc.body, err)
			continue
		}
		if got := strings.Join(fe.Path, "."); !strings.HasSuffix(got, "decal."+tc.field) {
			t.Errorf("Parse(%s) error path %q, want it to end in decal.%s", tc.body, got, tc.field)
		}
	}
	for _, body := range []string{"angleFade: [0, 90]", "angleFade: [0, 1]", "angleFade: [70, 70]", "opacity: 1", "tint: 'rgba(255, 64, 64, 0.5)'", "region: [0, 0, 1, 1]", "region: [0.3, 0.3, 0.7, 0.7]"} {
		data := "version: 4\nlayers: [{name: world, objects: [{id: o, decal: {texture: fx/a.png, " + body + "}}]}]\n"
		if _, err := sceneformat.Parse([]byte(data)); err != nil {
			t.Errorf("Parse(%s): %v", body, err)
		}
	}
}
