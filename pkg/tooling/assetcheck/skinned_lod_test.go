package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestSkinnedLODWithoutSkinWarns checks that game check warns, without failing, about a coarser _LOD1 sibling of a skinned node whose mesh has joint influences but no skin, which scenemodel does not draw, and about one skinned to a joint the finest level's skin lacks or in another bind pose, and stays silent for one skinned to the same joints (#3866) and for a rigid one (#5159).
func TestSkinnedLODWithoutSkinWarns(t *testing.T) {
	scene := "version: 4\nname: Rig\nlayers:\n  - name: main\n    objects:\n      - id: body\n        model: models/rig.gltf\n"
	base := skinnedSetsGLTF([4]byte{0, 1, 0, 0}, [4]byte{0, 0, 0, 0}, [4]float32{0.5, 0.5, 0, 0}, [4]float32{0, 0, 0, 0})
	check := func(lodNode, extraSkin string) []string {
		t.Helper()
		model := strings.Replace(base, `{"name": "J5"}`, `{"name": "J5"}, `+lodNode+`, {"name": "Extra"}`, 1)
		model = strings.Replace(model, `"nodes": [0, 1, 2, 3, 4, 5, 6]`, `"nodes": [0, 1, 2, 3, 4, 5, 6, 7, 8]`, 1)
		model = strings.Replace(model, `"skins": [{"joints": [1, 2, 3, 4, 5, 6]}]`, `"skins": [{"joints": [1, 2, 3, 4, 5, 6]}, `+extraSkin+`]`, 1)
		// Mesh 1 is mesh 0 without its joint influences, and accessor 5 holds two all-zero matrices.
		model = strings.Replace(model, `"WEIGHTS_1": 4}}]}]`, `"WEIGHTS_1": 4}}]}, {"primitives": [{"attributes": {"POSITION": 0}}]}]`, 1)
		model = strings.Replace(model, "\n  ],\n  \"bufferViews\"", ", {\"componentType\": 5126, \"count\": 2, \"type\": \"MAT4\"}\n  ],\n  \"bufferViews\"", 1)
		fsys := project(t)
		fsys["scenes/rig.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		fsys["models/rig.gltf"] = &fstest.MapFile{Data: []byte(model)}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("problems:\n%s", problems(r))
		}
		var warnings []string
		for _, w := range r.Warnings {
			if w.File == "models/rig.gltf" && strings.Contains(w.Message, "LOD") {
				warnings = append(warnings, w.Message)
			}
		}
		return warnings
	}

	got := check(`{"name": "Body_LOD1", "mesh": 0}`, `{"joints": [2, 1]}`)
	if want := `node "Body_LOD1" is a coarser LOD of skinned node "Body" but has no skin`; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for a LOD with joint influences and no skin = %q, want one containing %q", got, want)
	}
	got = check(`{"name": "Body_LOD1", "mesh": 0, "skin": 1}`, `{"joints": [2, 8]}`)
	if want := `skinned to joint node 8, which the finest level's skin does not have`; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for a LOD on another joint = %q, want one containing %q", got, want)
	}
	if got := check(`{"name": "Body_LOD1", "mesh": 0, "skin": 1}`, `{"joints": [2, 1]}`); len(got) != 0 {
		t.Errorf("warnings for a LOD on the same joints = %q, want none", got)
	}
	got = check(`{"name": "Body_LOD1", "mesh": 0, "skin": 1}`, `{"joints": [2, 1], "inverseBindMatrices": 5}`)
	if want := `skinned to joint node 2 in another bind pose`; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for a LOD in another bind pose = %q, want one containing %q", got, want)
	}
	if got := check(`{"name": "Body_LOD1", "mesh": 1}`, `{"joints": [2, 1]}`); len(got) != 0 {
		t.Errorf("warnings for a rigid LOD = %q, want none", got)
	}
}

// TestSkinnedMSFTLODWarns checks that game check applies the same skinned-LOD compatibility warnings to MSFT_lod alternate chains (#3918).
func TestSkinnedMSFTLODWarns(t *testing.T) {
	scene := "version: 4\nname: Rig\nlayers:\n  - name: main\n    objects:\n      - id: body\n        model: models/rig.gltf\n"
	base := skinnedSetsGLTF([4]byte{0, 1, 0, 0}, [4]byte{0, 0, 0, 0}, [4]float32{0.5, 0.5, 0, 0}, [4]float32{0, 0, 0, 0})
	check := func(altNode, extraSkin string) []string {
		t.Helper()
		model := strings.Replace(base, `{"name": "Body", "mesh": 0, "skin": 0}`, `{"name": "Body", "mesh": 0, "skin": 0, "extensions": {"MSFT_lod": {"ids": [7]}}}`, 1)
		model = strings.Replace(model, `{"name": "J5"}`, `{"name": "J5"}, `+altNode+`, {"name": "Extra"}`, 1)
		model = strings.Replace(model, `"skins": [{"joints": [1, 2, 3, 4, 5, 6]}]`, `"skins": [{"joints": [1, 2, 3, 4, 5, 6]}, `+extraSkin+`]`, 1)
		fsys := project(t)
		fsys["scenes/rig.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		fsys["models/rig.gltf"] = &fstest.MapFile{Data: []byte(model)}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("problems:\n%s", problems(r))
		}
		var warnings []string
		for _, w := range r.Warnings {
			if w.File == "models/rig.gltf" && strings.Contains(w.Message, "LOD") {
				warnings = append(warnings, w.Message)
			}
		}
		return warnings
	}

	got := check(`{"name": "Body_Low", "mesh": 0}`, `{"joints": [2, 1]}`)
	if want := `node "Body_Low" is a coarser LOD of skinned node "Body" but has no skin`; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for an MSFT_lod alt with joint influences and no skin = %q, want one containing %q", got, want)
	}
	got = check(`{"name": "Body_Low", "mesh": 0, "skin": 1}`, `{"joints": [2, 8]}`)
	if want := `skinned to joint node 8, which the finest level's skin does not have`; len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("warnings for an MSFT_lod alt on another joint = %q, want one containing %q", got, want)
	}
	if got := check(`{"name": "Body_Low", "mesh": 0, "skin": 1}`, `{"joints": [2, 1]}`); len(got) != 0 {
		t.Errorf("warnings for an MSFT_lod alt on the same joints = %q, want none", got)
	}
}

// TestLODAlternateChildrenWarn checks that game check warns, without failing, about a node below an MSFT_lod alternate that scenemodel cannot draw in full, and stays silent for one it draws (#5160).
func TestLODAlternateChildrenWarn(t *testing.T) {
	scene := "version: 4\nname: Rig\nlayers:\n  - name: main\n    objects:\n      - id: body\n        model: models/rig.gltf\n"
	base := skinnedSetsGLTF([4]byte{0, 1, 0, 0}, [4]byte{0, 0, 0, 0}, [4]float32{0.5, 0.5, 0, 0}, [4]float32{0, 0, 0, 0})
	base = strings.Replace(base, `{"name": "Body", "mesh": 0, "skin": 0}`, `{"name": "Body", "mesh": 0, "skin": 0, "extensions": {"MSFT_lod": {"ids": [7]}}}`, 1)
	for _, tc := range []struct{ name, extensions, want string }{
		{name: "drawn"},
		{name: "alternates of its own", extensions: `, "extensions": {"MSFT_lod": {"ids": [9]}}`, want: `node "Decals_LOD1" below MSFT_lod alternate "Body_LOD1" of node "Body" has MSFT_lod alternates of its own`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			fsys["scenes/rig.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
			fsys["models/rig.gltf"] = &fstest.MapFile{Data: []byte(strings.Replace(base, `{"name": "J5"}`, `{"name": "J5"}, {"name": "Body_LOD1", "mesh": 0, "skin": 0, "children": [8]}, {"name": "Decals_LOD1", "mesh": 0, "skin": 0`+tc.extensions+`}, {"name": "Decals_Far", "mesh": 0, "skin": 0}`, 1))}
			r := mustCheck(t, fsys)
			if !r.OK() {
				t.Fatalf("problems:\n%s", problems(r))
			}
			var got []string
			for _, w := range r.Warnings {
				if w.File == "models/rig.gltf" && strings.Contains(w.Message, "LOD") {
					got = append(got, w.Message)
				}
			}
			if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tc.want)) {
				t.Errorf("warnings are %q, want one starting with %q or none for \"\"", got, tc.want)
			}
		})
	}
}
