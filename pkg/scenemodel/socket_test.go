package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
)

// socketRigModelGLTF builds a glTF document with:
//   - Armature (node 0)
//   - Body (node 1, drawable mesh 0)
//   - Hips (node 2, joint 0)
//   - Arm (node 3, joint 1, translated +1 Y, animated +90° about +Z over 1s)
//   - Socket_HandR (node 4, parented to Arm, offset +0.5 X, mesh 0 debug gizmo + child node 5 DebugArrow mesh 0)
//   - Turret (node 6, rigid node translated (0, 0, -1))
//   - Muzzle-socket (node 7, parented to Turret, offset (0, 0, -0.5))
//   - RootMount (node 8, extras.socket referencing bone "Arm" without hierarchy parenting)
//   - Root-socket (node 9, root-level socket with extras.socket.offset)
func socketRigModelGLTF(t *testing.T) []byte {
	t.Helper()
	data := cupModelGLTF(t, []any{
		map[string]any{"name": "Armature", "children": []int{1, 2, 6, 8, 9}},
		map[string]any{"name": "Body", "mesh": 0},
		map[string]any{"name": "Hips", "children": []int{3}},
		map[string]any{"name": "Arm", "translation": []float64{0, 1, 0}, "children": []int{4}},
		map[string]any{
			"name":        "Socket_HandR",
			"mesh":        0, // debug gizmo directly on socket node; must be excluded from Drawables
			"translation": []float64{0.5, 0, 0},
			"children":    []int{5},
			"extras":      map[string]any{"socket": map[string]any{"tags": []string{"weapon", "right_hand"}}},
		},
		map[string]any{
			"name": "DebugArrow",
			"mesh": 0, // debug helper mesh under socket node; must also be excluded from Drawables
		},
		map[string]any{"name": "Turret", "translation": []float64{0, 0, -1}, "children": []int{7}},
		map[string]any{
			"name":        "Muzzle-socket",
			"translation": []float64{0, 0, -0.5},
			"extras":      map[string]any{"socket": map[string]any{"tags": []string{"vfx", "weapon"}}},
		},
		map[string]any{
			"name":        "ExtraBoneSocket",
			"translation": []float64{0, 0.25, 0},
			"extras":      map[string]any{"socket": map[string]any{"name": "ShoulderMount", "bone": "Arm", "tags": []string{"armor"}}},
		},
		map[string]any{
			"name":        "Anchor-socket",
			"translation": []float64{1, 0, 0},
			"extras":      map[string]any{"socket": map[string]any{"offset": []float64{0, 0.5, 0}, "tags": []string{"vfx"}}},
		},
	})

	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["scenes"] = []any{map[string]any{"nodes": []int{0}}}
	doc["skins"] = []any{map[string]any{"name": "Rig", "joints": []int{2, 3}}}

	// Add animation "Raise" rotating node 3 (Arm) +90 deg about +Z from t=0 to t=1,
	// plus extras.events matching the Blender add-on's Pose Marker export format.
	var bin bytes.Buffer
	s45 := float32(math.Sqrt2 / 2)
	for _, v := range []float32{0, 1, 0, 0, 0, 1, 0, 0, s45, s45} {
		if err := binary.Write(&bin, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	buffers := doc["buffers"].([]any)
	buf := len(buffers)
	doc["buffers"] = append(buffers, map[string]any{
		"byteLength": bin.Len(),
		"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes()),
	})
	views := doc["bufferViews"].([]any)
	doc["bufferViews"] = append(views,
		map[string]any{"buffer": buf, "byteOffset": 0, "byteLength": 8},
		map[string]any{"buffer": buf, "byteOffset": 8, "byteLength": 32},
	)
	accessors := doc["accessors"].([]any)
	doc["accessors"] = append(doc["accessors"].([]any),
		map[string]any{"bufferView": len(views), "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float64{0}, "max": []float64{1}},
		map[string]any{"bufferView": len(views) + 1, "componentType": 5126, "count": 2, "type": "VEC4"},
	)
	doc["animations"] = []any{map[string]any{
		"name":     "Raise",
		"samplers": []any{map[string]any{"input": len(accessors), "output": len(accessors) + 1}},
		"channels": []any{map[string]any{"sampler": 0, "target": map[string]any{"node": 3, "path": "rotation"}}},
		"extras": map[string]any{
			"events": []any{
				map[string]any{"time": 0.0, "name": "raise_start"},
				map[string]any{"time": 1.0, "name": "raise_end"},
			},
		},
	}}

	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertSocketVec3Near(t *testing.T, label string, got, want math3d.Vec3, eps float32) {
	t.Helper()
	if !(math.Abs(float64(got.X-want.X)) <= float64(eps)) ||
		!(math.Abs(float64(got.Y-want.Y)) <= float64(eps)) ||
		!(math.Abs(float64(got.Z-want.Z)) <= float64(eps)) {
		t.Fatalf("%s = %v, want %v (eps=%v)", label, got, want, eps)
	}
}

func TestBuildSocketsExclusionAndAnimatedTransforms(t *testing.T) {
	sceneDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: hero
        model: models/rig.gltf
`))
	if err != nil {
		t.Fatal(err)
	}
	rawModel := socketRigModelGLTF(t)
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/rig.gltf": &fstest.MapFile{Data: rawModel},
	}))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	// Only Body should be drawable; Socket_HandR (with mesh) and its child DebugArrow must be excluded.
	if len(built.Drawables) != 1 || built.Drawables[0].Node.Name != "Body" {
		names := make([]string, len(built.Drawables))
		for i, d := range built.Drawables {
			names[i] = d.Node.Name
		}
		t.Fatalf("Drawables = %v, want only [Body]", names)
	}

	if len(built.Sockets) != 4 {
		t.Fatalf("len(Built.Sockets) = %d, want 4", len(built.Sockets))
	}

	// Lookup by normalized name and qualified "<object>/<name>".
	hand, ok := built.Socket("HandR")
	if !ok || hand.BoneName != "Arm" || hand.BoneIndex != 3 || hand.SkinIndex != 0 {
		t.Fatalf("Socket(HandR) = %+v, ok=%v", hand, ok)
	}
	if qualified, ok := built.Socket("hero/HandR"); !ok || qualified.NodeIndex != hand.NodeIndex {
		t.Fatalf("Socket(hero/HandR) = %+v, ok=%v", qualified, ok)
	}

	// Tag lookup returns deterministic order and defensively clones Tags slices.
	weapons := built.SocketsByTag("weapon")
	if len(weapons) != 2 || weapons[0].Name != "HandR" || weapons[1].Name != "Muzzle" {
		t.Fatalf("SocketsByTag(weapon) = %+v, want [HandR, Muzzle]", weapons)
	}
	weapons[0].Tags[0] = "mutated"
	if handAgain, ok := built.Socket("HandR"); !ok || handAgain.Tags[0] == "mutated" {
		t.Fatalf("mutating SocketsByTag result leaked into Built.Sockets: %+v", handAgain)
	}

	// Non-finite modelWorld must be rejected cleanly.
	nanWorld := math3d.Mat4Identity()
	nanWorld[12] = float32(math.NaN())
	if _, ok := built.SocketWorldTransform("HandR", nanWorld); ok {
		t.Fatal("expected SocketWorldTransform with NaN modelWorld to return false")
	}

	// BindWorldMatrix for extras.socket.bone socket matches ModelTransform() at rest.
	shoulderSock, ok := built.Socket("ShoulderMount")
	if !ok {
		t.Fatal("Socket(ShoulderMount) not found")
	}
	assertSocketVec3Near(t, "ShoulderMount BindWorldMatrix vs ModelTransform", shoulderSock.BindWorldMatrix.TransformPoint(math3d.Vec3{}), shoulderSock.ModelTransform().TransformPoint(math3d.Vec3{}), 1e-4)
	vfx := built.SocketsByTag("vfx")
	if len(vfx) != 2 || vfx[0].Name != "Muzzle" || vfx[1].Name != "Anchor" {
		t.Fatalf("SocketsByTag(vfx) = %+v, want [Muzzle, Anchor]", vfx)
	}

	modelWorld := math3d.Translate(math3d.Vec3{X: 10, Y: 0, Z: 0})

	// Bind pose checks before animation:
	// HandR is at Arm (0,1,0) + (0.5,0,0) = (0.5,1,0); with modelWorld (+10,0,0) => (10.5, 1, 0).
	bindHand, ok := built.SocketWorldTransform("HandR", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(HandR) failed")
	}
	assertSocketVec3Near(t, "bind HandR pos", bindHand.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 10.5, Y: 1.0, Z: 0}, 1e-4)

	// ShoulderMount is bound to Arm via extras.socket.bone with local (0, 0.25, 0) => (10, 1.25, 0).
	bindShoulder, ok := built.SocketWorldTransform("ShoulderMount", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(ShoulderMount) failed")
	}
	assertSocketVec3Near(t, "bind ShoulderMount pos", bindShoulder.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 10.0, Y: 1.25, Z: 0}, 1e-4)

	// Root Anchor socket has node translation (1,0,0) + extras.socket.offset (0,0.5,0) => (11, 0.5, 0).
	anchorMat, ok := built.SocketWorldTransform("Anchor", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(Anchor) failed")
	}
	assertSocketVec3Near(t, "Anchor pos", anchorMat.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 11.0, Y: 0.5, Z: 0}, 1e-4)

	// Animate the skeleton to t=1.0 (Arm rotated +90 deg about +Z) via anim3d.Player!
	model := built.Models["hero"]
	player, err := anim3d.NewPlayer(model.Doc)
	if err != nil {
		t.Fatalf("anim3d.NewPlayer: %v", err)
	}
	if err := player.Play(0); err != nil {
		t.Fatalf("player.Play: %v", err)
	}
	player.SetLoop(false)
	player.Seek(time.Second)
	player.ApplyToNodes(model.Nodes)

	// After +90 deg rotation around +Z on Arm at (0,1,0):
	// HandR local (+0.5, 0, 0) rotates to (0, +0.5, 0) -> model space (0, 1.5, 0) -> world (10, 1.5, 0)!
	animHand, ok := built.SocketWorldTransform("HandR", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(HandR) after animation failed")
	}
	assertSocketVec3Near(t, "animated HandR pos", animHand.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 10.0, Y: 1.5, Z: 0}, 1e-3)

	// ShoulderMount (bound via extras.socket.bone="Arm", local (0, 0.25, 0)):
	// +90 deg about +Z rotates (0, 0.25, 0) to (-0.25, 0, 0) -> model space (-0.25, 1.0, 0) -> world (9.75, 1.0, 0)!
	animShoulder, ok := built.SocketWorldTransform("ShoulderMount", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(ShoulderMount) after animation failed")
	}
	assertSocketVec3Near(t, "animated ShoulderMount pos", animShoulder.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 9.75, Y: 1.0, Z: 0}, 1e-3)

	// Rigid node-parented socket: rotate Turret (node 6) by +90 deg around +Y.
	turret := model.Nodes[6]
	turret.SetLocal(math3d.Transform{
		Pos:   turret.Local.Pos,
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2),
		Scale: math3d.Vec3One(),
	})
	// Muzzle local (0, 0, -0.5) rotated +90 deg about +Y becomes (-0.5, 0, 0).
	// Turret at (0, 0, -1) -> model space (-0.5, 0, -1) -> world (9.5, 0, -1).
	animMuzzle, ok := built.SocketWorldTransform("Muzzle", modelWorld)
	if !ok {
		t.Fatal("SocketWorldTransform(Muzzle) after turret rotation failed")
	}
	assertSocketVec3Near(t, "animated Muzzle pos", animMuzzle.TransformPoint(math3d.Vec3{}), math3d.Vec3{X: 9.5, Y: 0, Z: -1.0}, 1e-3)

	// Verify anim3d.LoadClip / gltf.Load also read the animation events cleanly.
	docLoaded, err := gltf.Load(rawModel, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(docLoaded.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(docLoaded.Animations))
	}
	clip, err := anim3d.ClipFromGLTF(docLoaded, 0)
	if err != nil {
		t.Fatalf("anim3d.ClipFromGLTF: %v", err)
	}
	if len(clip.Events) != 2 || clip.Events[0].Name != "raise_start" || clip.Events[1].Name != "raise_end" {
		t.Fatalf("clip.Events = %+v, want [raise_start, raise_end]", clip.Events)
	}
}

// TestBlenderBridgeGeneratedSidecarsAndGLTF executes the shipped Python add-on
// modules under tools/blender/nsgo_bridge to emit .material.yaml, .import.yaml,
// and glTF metadata (extras.events, extras.collider, MSFT_lod, extras.socket)
// and verifies they parse cleanly through hotreload.ParseMaterial,
// importsettings.Parse, gltf.Load, anim3d.ClipFromGLTF, and scenemodel.Build.
func TestBlenderBridgeGeneratedSidecarsAndGLTF(t *testing.T) {
	pyBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	blenderToolsDir, err := filepath.Abs(filepath.Join("..", "..", "tools", "blender"))
	if err != nil {
		t.Fatal(err)
	}

	pyScript := `
import json, sys
sys.path.insert(0, sys.argv[1])
from nsgo_bridge.material_yaml import ImportSidecarSpec, MaterialSpec, ModelLODSpec, render_import_yaml, render_material_yaml
from nsgo_bridge.preflight import (
    build_collider_extras,
    build_collider_name,
    build_lod_name,
    build_msft_lod_metadata,
    build_socket_extras,
    build_socket_name,
    pose_markers_to_events,
)

mat_yaml = render_material_yaml(MaterialSpec(
    name="HeroArmor",
    base_color=(0.6, 0.3, 0.2, 1.0),
    metallic=0.8,
    roughness=0.25,
    emissive=(0.1, 0.4, 0.9),
    emissive_strength=2.0,
    normal_scale=1.1,
    alpha_mode="MASK",
    alpha_cutoff=0.45,
    double_sided=True,
    textures={
        "baseColor": "textures/hero_albedo.png",
        "normal": "textures/hero_normal.png",
        "metallicRoughness": "textures/hero_orm.png",
    },
))
imp_yaml = render_import_yaml(ImportSidecarSpec(
    scale=1.0,
    animations=True,
    fps=30.0,
    lod_hysteresis=0.05,
    lods=[
        ModelLODSpec(node=build_lod_name("Hero", 0), min_screen_ratio=0.5),
        ModelLODSpec(node=build_lod_name("Hero", 1), min_screen_ratio=0.15),
    ],
    materials={"HeroArmor": "materials/heroarmor.material.yaml"},
))
msft_ext, msft_extras = build_msft_lod_metadata([1], [0.5, 0.15])
payload = {
    "material_yaml": mat_yaml,
    "import_yaml": imp_yaml,
    "lod0_name": build_lod_name("Hero", 0),
    "lod1_name": build_lod_name("Hero", 1),
    "msft_ext": msft_ext,
    "msft_extras": msft_extras,
    "collider_name": build_collider_name("HeroBounds", "box", draw=False),
    "collider_extras": {"collider": build_collider_extras("box", draw=False, friction=0.6, restitution=0.1)},
    "socket_name": build_socket_name("WeaponR", style="prefix"),
    "socket_extras": {"socket": build_socket_extras("WeaponR", bone="Hand.R", tags=["weapon", "right_hand"], tags_as_csv=True, offset=[0.0, 0.1, 0.0])},
    "events": pose_markers_to_events([(0, "swing_start"), (15, "swing_hit"), (30, "swing_end")], fps=30.0),
    "special_materials": [
        render_material_yaml(MaterialSpec(name=nm))
        for nm in ("Armor:", "Helper:", "...", ".inf", "Line\u2028Break")
    ],
    "special_import": render_import_yaml(ImportSidecarSpec(
        animations=True,
        materials={"Armor:": "materials/armor.material.yaml"},
        skip_nodes=["Helper:", "...", ".inf", "Line\u2028Break"],
    )),
}
print(json.dumps(payload))
`
	out, err := exec.Command(pyBin, "-c", pyScript, blenderToolsDir).CombinedOutput()
	if err != nil {
		t.Fatalf("python3 bridge generator failed: %v\n%s", err, string(out))
	}

	var generated struct {
		MaterialYAML     string         `json:"material_yaml"`
		ImportYAML       string         `json:"import_yaml"`
		LOD0Name         string         `json:"lod0_name"`
		LOD1Name         string         `json:"lod1_name"`
		MSFTExt          map[string]any `json:"msft_ext"`
		MSFTExtras       map[string]any `json:"msft_extras"`
		ColliderName     string         `json:"collider_name"`
		ColliderExtras   map[string]any `json:"collider_extras"`
		SocketName       string         `json:"socket_name"`
		SocketExtras     map[string]any `json:"socket_extras"`
		Events           []any          `json:"events"`
		SpecialMaterials []string       `json:"special_materials"`
		SpecialImport    string         `json:"special_import"`
	}
	if err := json.Unmarshal(out, &generated); err != nil {
		t.Fatalf("unmarshal python output: %v", err)
	}

	// Verify special YAML names round-trip cleanly through hotreload.ParseMaterial & importsettings.Parse.
	wantSpecialNames := []string{"Armor:", "Helper:", "...", ".inf", "Line\u2028Break"}
	for i, rawYAML := range generated.SpecialMaterials {
		md, err := hotreload.ParseMaterial([]byte(rawYAML))
		if err != nil {
			t.Fatalf("hotreload.ParseMaterial(special[%d]) failed: %v\n%s", i, err, rawYAML)
		}
		if md.Name != wantSpecialNames[i] {
			t.Fatalf("special[%d].Name = %q, want %q", i, md.Name, wantSpecialNames[i])
		}
	}
	specialImp, err := importsettings.Parse([]byte(generated.SpecialImport))
	if err != nil {
		t.Fatalf("importsettings.Parse(special_import) failed: %v\n%s", err, generated.SpecialImport)
	}
	if specialImp.Model == nil || specialImp.Model.Materials["Armor:"] != "materials/armor.material.yaml" || len(specialImp.Model.SkipNodes) != 4 {
		t.Fatalf("unexpected special import sidecar: %+v", specialImp.Model)
	}

	// 1. Verify .material.yaml parses cleanly through hotreload.ParseMaterial with KnownFields(true).
	matDef, err := hotreload.ParseMaterial([]byte(generated.MaterialYAML))
	if err != nil {
		t.Fatalf("hotreload.ParseMaterial failed: %v\nYAML:\n%s", err, generated.MaterialYAML)
	}
	if matDef.Version != hotreload.MaterialVersion || matDef.Name != "HeroArmor" || matDef.Cull != "none" || matDef.Blend != "opaque" {
		t.Fatalf("unexpected MaterialDef: %+v", matDef)
	}
	if matDef.Scalars["metallic"] != 0.8 || matDef.Scalars["roughness"] != 0.25 || matDef.Scalars["alphaCutoff"] != 0.45 {
		t.Fatalf("unexpected scalars: %+v", matDef.Scalars)
	}
	if matDef.Textures["baseColor"] != "textures/hero_albedo.png" {
		t.Fatalf("unexpected textures: %+v", matDef.Textures)
	}
	if _, err := hotreload.EncodeMaterial(matDef); err != nil {
		t.Fatalf("hotreload.EncodeMaterial round-trip failed: %v", err)
	}

	// 2. Verify .import.yaml parses cleanly through importsettings.Parse with KnownFields(true).
	impFile, err := importsettings.Parse([]byte(generated.ImportYAML))
	if err != nil {
		t.Fatalf("importsettings.Parse failed: %v\nYAML:\n%s", err, generated.ImportYAML)
	}
	if impFile.Model == nil || impFile.Model.FPS != 30 || len(impFile.Model.LODs) != 2 {
		t.Fatalf("unexpected importsettings.File: %+v", impFile)
	}

	// 3. Build a glTF document using the add-on's exact metadata payloads and verify gltf.Load + scenemodel.Build.
	baseGLTF := cupModelGLTF(t, []any{
		map[string]any{
			"name":       generated.LOD0Name,
			"mesh":       0,
			"extensions": generated.MSFTExt,
			"extras":     generated.MSFTExtras,
		},
		map[string]any{
			"name": generated.LOD1Name,
			"mesh": 0,
		},
		map[string]any{
			"name":   generated.ColliderName,
			"mesh":   0,
			"extras": generated.ColliderExtras,
		},
		map[string]any{
			"name":     "Hand.R",
			"children": []int{4},
		},
		map[string]any{
			"name":   generated.SocketName,
			"mesh":   0,
			"extras": generated.SocketExtras,
		},
	})
	var rawDoc map[string]any
	if err := json.Unmarshal(baseGLTF, &rawDoc); err != nil {
		t.Fatal(err)
	}
	rawDoc["extensionsUsed"] = []string{gltf.ExtMSFTLOD}
	rawDoc["scenes"] = []any{map[string]any{"nodes": []int{0, 2, 3}}}
	rawDoc["skins"] = []any{map[string]any{"name": "HeroSkin", "joints": []int{3}}}

	var bin bytes.Buffer
	for _, v := range []float32{0, 1, 0, 0, 0, 0, 0, 0} {
		if err := binary.Write(&bin, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	buffers := rawDoc["buffers"].([]any)
	bufIdx := len(buffers)
	rawDoc["buffers"] = append(buffers, map[string]any{
		"byteLength": bin.Len(),
		"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes()),
	})
	views := rawDoc["bufferViews"].([]any)
	rawDoc["bufferViews"] = append(views,
		map[string]any{"buffer": bufIdx, "byteOffset": 0, "byteLength": 8},
		map[string]any{"buffer": bufIdx, "byteOffset": 8, "byteLength": 24},
	)
	accessors := rawDoc["accessors"].([]any)
	rawDoc["accessors"] = append(accessors,
		map[string]any{"bufferView": len(views), "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float64{0}, "max": []float64{1}},
		map[string]any{"bufferView": len(views) + 1, "componentType": 5126, "count": 2, "type": "VEC3"},
	)
	rawDoc["animations"] = []any{map[string]any{
		"name":     "Swing",
		"samplers": []any{map[string]any{"input": len(accessors), "output": len(accessors) + 1}},
		"channels": []any{map[string]any{"sampler": 0, "target": map[string]any{"node": 3, "path": "translation"}}},
		"extras":   map[string]any{"events": generated.Events},
	}}
	modelBytes, err := json.Marshal(rawDoc)
	if err != nil {
		t.Fatal(err)
	}

	loaded, err := gltf.Load(modelBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Nodes[0].LODs) != 1 || loaded.Nodes[0].LODs[0] != 1 {
		t.Fatalf("MSFT_lod = %v, want [1]", loaded.Nodes[0].LODs)
	}
	cols, err := loaded.ColliderNodes()
	if err != nil || len(cols) != 1 || cols[0].Kind != gltf.ColliderBox || cols[0].Draw {
		t.Fatalf("ColliderNodes = %+v, err=%v", cols, err)
	}
	socks := loaded.SocketNodes()
	if len(socks) != 1 || socks[0].Name != "WeaponR" || socks[0].BoneName != "Hand.R" {
		t.Fatalf("SocketNodes = %+v", socks)
	}
	clip, err := anim3d.ClipFromGLTF(loaded, 0)
	if err != nil || len(clip.Events) != 3 || clip.Events[1].Name != "swing_hit" {
		t.Fatalf("ClipFromGLTF events = %+v, err=%v", clip.Events, err)
	}

	sceneDoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: l\n    objects:\n      - id: hero\n        model: models/hero.gltf\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/hero.gltf": &fstest.MapFile{Data: modelBytes},
	}))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.Drawables) != 1 || built.Drawables[0].Node.Name != "Hero_LOD0" {
		t.Fatalf("Drawables = %d (want only Hero_LOD0; collider and socket excluded)", len(built.Drawables))
	}
	if s, ok := built.Socket("WeaponR"); !ok || s.BoneName != "Hand.R" {
		t.Fatalf("Built.Socket(WeaponR) = %+v, ok=%v", s, ok)
	}
}
