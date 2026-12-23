package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// animChannelSceneYAML is a plane that draws and a pivot that only animates, so the goldens stay small and every transform is exact on every architecture.
const animChannelSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: panel
        mesh: plane
      - id: pivot
        x: 2
`

func buildAnimChannelScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(animChannelSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

var (
	animFrameTimes = []float32{0, 0.25, 0.5, 0.75, 1}
	// animQuats are unit quaternions with exact components, so normalizing them is exact on every architecture.
	animQuats = []math3d.Quat{{W: 1}, {X: 0.5, Y: 0.5, Z: 0.5, W: 0.5}, {Y: 1}, {X: 0.5, Y: 0.5, Z: 0.5, W: 0.5}, {W: 1}}
)

// sharedTimesClip uses only the fields that predate per-channel times and interpolation: one shared Times and LINEAR samplers.
func sharedTimesClip(built *scenemodel.Built) scenemodel.GLBAnimation {
	pivot := built.Objects["pivot"]
	return scenemodel.GLBAnimation{
		Name:  "shared",
		Times: animFrameTimes,
		Channels: []scenemodel.GLBChannel{
			{NodeName: "panel", Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {Y: 1}, {Y: 2}, {Y: 1}, {}}},
			{Node: pivot, Path: scenemodel.GLBPathRotation, Rotations: animQuats},
			{Node: pivot, Path: scenemodel.GLBPathScale, Scales: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 2, Y: 2, Z: 2}, {X: 2, Y: 2, Z: 2}, {X: 2, Y: 2, Z: 2}, {X: 1, Y: 1, Z: 1}}},
		},
		Pointers: []scenemodel.GLBPointerChannel{
			{Pointer: "/materials/0/pbrMetallicRoughness/roughnessFactor", Values: []float32{1, 0.75, 0.5, 0.25, 0}},
		},
	}
}

// checkAnimGolden compares data with the golden testdata/export/<name>, whose entry in validator_report.json must match its hash and record no Khronos glTF-Validator errors or warnings. UPDATE_GOLDEN=1 rewrites the golden.
func checkAnimGolden(t *testing.T, name string, data []byte) {
	t.Helper()
	p := filepath.Join("testdata", "export", name)
	if gametest.ShouldUpdateGolden() {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v (UPDATE_GOLDEN=1 writes it)", p, err)
	}
	if !bytes.Equal(data, want) {
		t.Fatalf("%s differs from exported bytes (got sha256=%s, want sha256=%s)", name, sha256Hex(data), sha256Hex(want))
	}
	raw, err := os.ReadFile(filepath.Join("testdata", "export", "validator_report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report gltfValidatorReportFile
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	entry, ok := report.Files[name]
	if !ok || entry.SHA256 != sha256Hex(data) || entry.ByteLength != len(data) {
		t.Fatalf("validator_report.json entry for %s = %+v, want sha256=%s len=%d; re-run Khronos gltf-validator", name, entry, sha256Hex(data), len(data))
	}
	if entry.NumErrors != 0 || entry.NumWarnings != 0 {
		t.Fatalf("Khronos gltf-validator reported errors=%d warnings=%d for %s", entry.NumErrors, entry.NumWarnings, name)
	}
}

// TestExportGLBSharedTimesGolden pins the bytes of a clip with one shared Times and LINEAR channels and pointers, so leaving the per-channel Times and Interpolation fields unset writes what ExportGLB wrote before they existed (#4969).
func TestExportGLBSharedTimesGolden(t *testing.T) {
	built := buildAnimChannelScene(t)
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{sharedTimesClip(built)}})
	if _, err := gltf.Load(data, nil); err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	checkAnimGolden(t, "anim_shared.glb", data)
}
