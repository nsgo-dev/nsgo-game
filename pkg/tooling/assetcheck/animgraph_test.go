package assetcheck_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// minimalSkinnedGLTF builds a tiny valid glTF 2.0 JSON document with two joints
// (Hips -> Spine), one skin, and two animations (Idle, Slash).
func minimalSkinnedGLTF(t *testing.T) []byte {
	t.Helper()
	var bin []byte
	appendFloats := func(vals ...float32) (offset, byteLen int) {
		offset = len(bin)
		for _, v := range vals {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
		return offset, len(bin) - offset
	}
	tOff, tLen := appendFloats(0, 1)
	vOff, vLen := appendFloats(0, 0, 0, 1, 0, 0)

	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"buffers": []map[string]any{
			{
				"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin),
				"byteLength": len(bin),
			},
		},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": tOff, "byteLength": tLen},
			{"buffer": 0, "byteOffset": vOff, "byteLength": vLen},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{1}},
			{"bufferView": 1, "componentType": 5126, "count": 2, "type": "VEC3"},
		},
		"nodes": []map[string]any{
			{"name": "Hips", "children": []int{1}},
			{"name": "Spine"},
		},
		"skins": []map[string]any{
			{"name": "Skin", "skeleton": 0, "joints": []int{0, 1}},
		},
		"animations": []map[string]any{
			{
				"name":     "Idle",
				"samplers": []map[string]any{{"input": 0, "output": 1, "interpolation": "LINEAR"}},
				"channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 0, "path": "translation"}}},
			},
			{
				"name":     "Slash",
				"samplers": []map[string]any{{"input": 0, "output": 1, "interpolation": "LINEAR"}},
				"channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}}},
			},
		},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCheckAnimGraphValidAndErrors(t *testing.T) {
	modelBytes := minimalSkinnedGLTF(t)
	validGraph := `type: animgraph
version: 1
model: models/hero.gltf
params:
  - name: attack
    type: trigger
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: Idle
    - name: upper
      oneShot:
        clip: Slash
        fire: attack
        fadeIn: 0.1
        fadeOut: 0.1
      mask:
        branch: Spine
        weight: 1
`
	fsys := fstest.MapFS{
		"models/hero.gltf":          {Data: modelBytes},
		"anims/hero.animgraph.yaml": {Data: []byte(validGraph)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.AnimGraphs != 1 {
		t.Fatalf("AnimGraphs = %d, want 1", rep.AnimGraphs)
	}
	if !rep.OK() {
		t.Fatalf("unexpected problems: %v", rep.Problems)
	}
	if !strings.Contains(rep.Summary(), "1 anim graph") {
		t.Fatalf("Summary() = %q, want substring %q", rep.Summary(), "1 anim graph")
	}

	// Broken clip and bone are reported with exact file and line.
	badBone := strings.Replace(validGraph, "branch: Spine", "branch: GhostBone", 1)
	fsysBad := fstest.MapFS{
		"models/hero.gltf":          {Data: modelBytes},
		"anims/hero.animgraph.yaml": {Data: []byte(badBone)},
	}
	repBad, err := assetcheck.Check(fsysBad)
	if err != nil {
		t.Fatalf("Check bad: %v", err)
	}
	if len(repBad.Problems) != 1 {
		t.Fatalf("Problems = %v, want 1", repBad.Problems)
	}
	prob := repBad.Problems[0]
	if prob.File != "anims/hero.animgraph.yaml" || prob.Line != 22 || !strings.Contains(prob.Message, "GhostBone") {
		t.Fatalf("Problem = %+v, want anims/hero.animgraph.yaml:22 mentioning GhostBone", prob)
	}

	// Path traversal on model is refused at the model line.
	traversal := strings.Replace(validGraph, "model: models/hero.gltf", "model: ../escape.gltf", 1)
	repTrav, err := assetcheck.Check(fstest.MapFS{
		"models/hero.gltf":          {Data: modelBytes},
		"anims/hero.animgraph.yaml": {Data: []byte(traversal)},
	})
	if err != nil {
		t.Fatalf("Check traversal: %v", err)
	}
	if len(repTrav.Problems) != 1 || repTrav.Problems[0].Line != 3 {
		t.Fatalf("traversal Problems = %v, want 1 problem on line 3", repTrav.Problems)
	}

	// Missing model is reported at the model line.
	repMissing, err := assetcheck.Check(fstest.MapFS{
		"anims/hero.animgraph.yaml": {Data: []byte(validGraph)},
	})
	if err != nil {
		t.Fatalf("Check missing model: %v", err)
	}
	if len(repMissing.Problems) != 1 || repMissing.Problems[0].Line != 3 || !strings.Contains(repMissing.Problems[0].Message, "not found") {
		t.Fatalf("missing model Problems = %v, want 1 not-found problem on line 3", repMissing.Problems)
	}

	// Unknown clip is reported at the clip line.
	badClip := strings.Replace(validGraph, "clip: Slash", "clip: MissingSlash", 1)
	repClip, err := assetcheck.Check(fstest.MapFS{
		"models/hero.gltf":          {Data: modelBytes},
		"anims/hero.animgraph.yaml": {Data: []byte(badClip)},
	})
	if err != nil {
		t.Fatalf("Check bad clip: %v", err)
	}
	if len(repClip.Problems) != 1 || repClip.Problems[0].Line != 17 || !strings.Contains(repClip.Problems[0].Message, "MissingSlash") {
		t.Fatalf("bad clip Problems = %v, want 1 problem on line 17 mentioning MissingSlash", repClip.Problems)
	}

	// Unknown bone inside YAML modifiers section is reported with exact file and line.
	badMod := validGraph + "modifiers:\n  - lookAt:\n      bone: MissingHead\n"
	repMod, err := assetcheck.Check(fstest.MapFS{
		"models/hero.gltf":          {Data: modelBytes},
		"anims/hero.animgraph.yaml": {Data: []byte(badMod)},
	})
	if err != nil {
		t.Fatalf("Check bad modifier: %v", err)
	}
	if len(repMod.Problems) != 1 || repMod.Problems[0].Line != 26 || !strings.Contains(repMod.Problems[0].Message, "MissingHead") {
		t.Fatalf("bad modifier Problems = %v, want 1 problem on line 26 mentioning MissingHead", repMod.Problems)
	}
}
