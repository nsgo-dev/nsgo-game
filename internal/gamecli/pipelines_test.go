package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestCheckValidatesPipelineManifests(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"scenes/level.pipelines.yaml": "version: 1\nvariants:\n  - kind: mesh\n    shading: lit\n    cull: back\n",
	})
	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("valid manifest check exit %d, want 0 (stderr: %s)", code, stderr)
	}

	// Unknown field in *.pipelines.yaml must fail `game check` with file and line.
	writeFiles(t, dir, map[string]string{
		"scenes/bad.pipelines.yaml": "version: 1\nvariants:\n  - kind: mesh\n    unknownKey: 123\n",
	})
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 1 {
		t.Fatalf("invalid manifest check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "bad.pipelines.yaml:4:") {
		t.Fatalf("stderr = %q, want bad.pipelines.yaml:4: diagnostic", stderr)
	}
	if !strings.Contains(stderr.String(), "unknownKey") {
		t.Fatalf("stderr = %q, want unknownKey mention", stderr)
	}
}

func TestAssetsPipelinesDerivesAndChecksManifest(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml": assetsProjectHead,
		"scenes/main.scene.yaml": `version: 4
name: Main
layers:
  - name: world
    objects:
      - id: glass
        mesh: sphere
        material: materials/glass.material.yaml
      - id: title
        label3d: {text: "Hi", size: 16}
`,
		"materials/glass.material.yaml":  "type: material\nversion: 1\nname: Glass\nbaseColor: '#d0f0ff'\ntransmission: 0.9\n",
		"materials/custom.material.yaml": "version: 1\nname: CustomFX\nshader: shaders/fx.wgsl\nblend: additive\ncull: none\ndepthCompare: lessEqual\n",
	})

	outPath := filepath.Join(dir, "scenes", "main.pipelines.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath}, a); code != 0 {
		t.Fatalf("assets pipelines exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "wrote ") {
		t.Fatalf("stdout = %q, want wrote summary", stdout)
	}

	m, err := render3d.LoadPipelineManifest(outPath)
	if err != nil {
		t.Fatalf("LoadPipelineManifest: %v", err)
	}
	if m.AppKey != "0.1.0" {
		t.Fatalf("AppKey = %q, want 0.1.0", m.AppKey)
	}
	var hasTrans, hasBillboard, hasAdditive bool
	for _, v := range m.Variants {
		if v.Kind == render3d.PipelineKindTransmission {
			hasTrans = true
		}
		if v.Kind == render3d.PipelineKindBillboard {
			hasBillboard = true
		}
		if v.Kind == render3d.PipelineKindMesh && v.Blend == "additive" {
			hasAdditive = true
		}
	}
	if !hasTrans || !hasBillboard || !hasAdditive {
		t.Fatalf("derived variants missing expected entries: trans=%v billboard=%v additive=%v (variants=%+v)",
			hasTrans, hasBillboard, hasAdditive, m.Variants)
	}

	// -check passes when manifest is up to date.
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath, "-check"}, a); code != 0 {
		t.Fatalf("assets pipelines -check exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "up to date") {
		t.Fatalf("stdout = %q, want up to date", stdout)
	}

	// -check fails when manifest is stale.
	if err := os.WriteFile(outPath, []byte("version: 1\nvariants: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath, "-check"}, a); code != 1 {
		t.Fatalf("stale -check exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "out of date") {
		t.Fatalf("stderr = %q, want out of date", stderr)
	}
}

func TestCheckAndAssetsPipelinesSkipTestdataAndUnderscoreDirs(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":                         assetsProjectHead,
		"scenes/ok.pipelines.yaml":          "version: 1\nvariants:\n  - kind: mesh\n    shading: lit\n",
		"scenes/main.scene.yml":             "version: 4\nname: Main\nlayers:\n  - name: world\n    objects:\n      - id: box\n        mesh: box\n",
		"prefabs/prop.prefab.yml":           "version: 4\nname: Prop\nlayers:\n  - name: world\n    objects:\n      - id: label\n        label3d: {text: \"Hi\", size: 16}\n",
		"testdata/bad.pipelines.yaml":       "version: 99\nvariants:\n  - kind: nope\n    unknownKey: true\n",
		"_scratch/bad.pipelines.yaml":       "version: 99\nvariants:\n  - kind: nope\n",
		"testdata/broken.scene.yaml":        "version: 999\nnot: valid\n",
		"_scratch/broken.material.yaml":     "type: material\nversion: 999\n",
		"materials/custom.material.yaml":    "version: 1\nname: CustomFX\nshader: shaders/fx.wgsl\nblend: additive\ncull: back\n",
		"materials/spark.material.yaml":     "type: material\nversion: 1\nname: Spark\nbaseColor: '#ffcc44'\n",
		"particles/sparks.particles3d.yaml": "version: 1\nblend: additive\ndrawPasses:\n  - kind: quad\n    material: materials/spark.material.yaml\n",
	})

	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("check should skip testdata/ and _scratch/, got exit %d (stderr: %s)", code, stderr)
	}

	outPath := filepath.Join(dir, "scenes", "derived.pipelines.yaml")
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-mirrored", "-in", dir, "-out", outPath}, a); code != 0 {
		t.Fatalf("assets pipelines exit %d (stderr: %s)", code, stderr)
	}
	m, err := render3d.LoadPipelineManifest(outPath)
	if err != nil {
		t.Fatalf("LoadPipelineManifest: %v", err)
	}
	var hasBillboard, hasMirroredCustom, hasTexturedParticle bool
	for _, v := range m.Variants {
		if v.Kind == render3d.PipelineKindBillboard {
			hasBillboard = true
		}
		if v.Kind == render3d.PipelineKindMesh && v.Blend == "additive" && v.FrontFace == "cw" {
			hasMirroredCustom = true
		}
		if v.Kind == render3d.PipelineKindParticle && v.Blend == "additive" {
			for _, f := range v.MaterialFeatures {
				if f == "textured" {
					hasTexturedParticle = true
				}
			}
		}
	}
	if !hasBillboard || !hasMirroredCustom || !hasTexturedParticle {
		t.Fatalf("derived variants missing expected entries: billboard=%v mirroredCustom=%v texturedParticle=%v (variants=%+v)",
			hasBillboard, hasMirroredCustom, hasTexturedParticle, m.Variants)
	}

	// -check must tolerate CRLF line endings when content matches.
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	crlf := strings.ReplaceAll(string(raw), "\n", "\r\n")
	if err := os.WriteFile(outPath, []byte(crlf), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-mirrored", "-in", dir, "-out", outPath, "-check"}, a); code != 0 {
		t.Fatalf("assets pipelines -check should accept CRLF, got exit %d (stderr: %s)", code, stderr)
	}
}

func TestAssetsPipelinesResolvesPointCachesAgainstTheProject(t *testing.T) {
	// The test runs in the package directory, so a point cache resolved against the working directory would not be found.
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":                         assetsProjectHead,
		"fx/embers.pcache":                  "pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nend_header\n0 1 0\n",
		"fx/embers.particles3d.yaml":        "version: 1\nblend: additive\nshape:\n  kind: points\n  pointCache: fx/embers.pcache\n",
		"materials/spark.material.yaml":     "type: material\nversion: 1\nname: Spark\nbaseColor: '#ffcc44'\n",
		"particles/sparks.particles3d.yaml": "version: 1\nblend: additive\ndrawPasses:\n  - kind: quad\n    material: materials/spark.material.yaml\n",
	})
	outPath := filepath.Join(dir, "derived.pipelines.yaml")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath}, a); code != 0 {
		t.Fatalf("assets pipelines exit %d (stderr: %s)", code, stderr)
	}
}

func TestAssetsPipelinesReportsResourceMaterialErrorDirectly(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":                      assetsProjectHead,
		"materials/broken.material.yaml": "type: material\nversion: 1\nname: Broken\nunknownMaterialField: 123\n",
	})
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir}, a); code != 1 {
		t.Fatalf("broken resource.Material should fail with exit 1, got %d (stderr: %s)", code, stderr)
	}
	msg := stderr.String()
	if !strings.Contains(msg, "broken.material.yaml") || !strings.Contains(msg, "unknownMaterialField") {
		t.Fatalf("stderr = %q, want broken.material.yaml and unknownMaterialField (not masked by hotreload fallback)", msg)
	}
}

// TestAssetsPipelinesLoadsParticleMeshShapeModel checks that deriving the manifest loads a 3D particle mesh shape's model from the project, and names the model when it is missing (#4135).
func TestAssetsPipelinesLoadsParticleMeshShapeModel(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"game.yaml":                       assetsProjectHead,
		"particles/rock.particles3d.yaml": "version: 1\nblend: additive\nshape:\n  kind: mesh\n  meshPath: models/tri.gltf\n",
		"models/tri.gltf": `{"asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0]}], "nodes": [{"mesh": 0}],
"meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
"accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 0, 1]}],
"bufferViews": [{"buffer": 0, "byteLength": 36}],
"buffers": [{"byteLength": 36, "uri": "data:application/octet-stream;base64,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAIA/AACAPwAAAAAAAAAA"}]}`,
	})
	outPath := filepath.Join(dir, "derived.pipelines.yaml")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath}, a); code != 0 {
		t.Fatalf("assets pipelines exit %d, want 0 (stderr: %s)", code, stderr)
	}

	if err := os.Remove(filepath.Join(dir, "models", "tri.gltf")); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"assets", "pipelines", "-in", dir, "-out", outPath}, a); code == 0 || !strings.Contains(stderr.String(), `"models/tri.gltf"`) {
		t.Fatalf("assets pipelines without the model: exit %d, stderr %q, want a failure naming models/tri.gltf", code, stderr)
	}
}
