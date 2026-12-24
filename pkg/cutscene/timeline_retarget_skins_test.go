package cutscene_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// stepChannel is a STEP rotation channel of a test glTF animation: one quaternion per key time.
type stepChannel struct {
	node   int
	times  []float32
	values []math3d.Quat
}

// skeletonGLTF writes walker.glb's node hierarchy as a .gltf with no meshes, the given skins (joint lists by node index) and, when channels is set, a one-second STEP animation named "step".
func skeletonGLTF(t *testing.T, walker *gltf.Document, skins [][]int, channels []stepChannel) []byte {
	t.Helper()
	type node struct {
		Name        string     `json:"name,omitempty"`
		Children    []int      `json:"children,omitempty"`
		Translation [3]float32 `json:"translation"`
		Rotation    [4]float32 `json:"rotation"`
		Scale       [3]float32 `json:"scale"`
	}
	doc := map[string]any{"asset": map[string]any{"version": "2.0"}, "scene": 0}
	var nodes []node
	var roots []int
	for i, n := range walker.Nodes {
		nodes = append(nodes, node{Name: n.Name, Children: n.Children, Translation: [3]float32{n.Translation.X, n.Translation.Y, n.Translation.Z}, Rotation: [4]float32{n.Rotation.X, n.Rotation.Y, n.Rotation.Z, n.Rotation.W}, Scale: [3]float32{n.Scale.X, n.Scale.Y, n.Scale.Z}})
		if n.Parent < 0 {
			roots = append(roots, i)
		}
	}
	doc["nodes"] = nodes
	doc["scenes"] = []any{map[string]any{"nodes": roots}}
	var sk []any
	for _, joints := range skins {
		sk = append(sk, map[string]any{"joints": joints})
	}
	if len(sk) > 0 {
		doc["skins"] = sk
	}
	if len(channels) > 0 {
		var buf []byte
		var accessors, views, samplers, chans []any
		add := func(f []float32, typ string) int {
			off := len(buf)
			for _, v := range f {
				buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
			}
			views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": len(f) * 4})
			n := len(f)
			if typ == "VEC4" {
				n /= 4
			}
			acc := map[string]any{"bufferView": len(views) - 1, "componentType": 5126, "count": n, "type": typ}
			if typ == "SCALAR" {
				acc["min"], acc["max"] = []float32{slices.Min(f)}, []float32{slices.Max(f)}
			}
			accessors = append(accessors, acc)
			return len(accessors) - 1
		}
		for _, ch := range channels {
			var vals []float32
			for _, q := range ch.values {
				vals = append(vals, q.X, q.Y, q.Z, q.W)
			}
			in, out := add(ch.times, "SCALAR"), add(vals, "VEC4")
			samplers = append(samplers, map[string]any{"input": in, "output": out, "interpolation": "STEP"})
			chans = append(chans, map[string]any{"sampler": len(samplers) - 1, "target": map[string]any{"node": ch.node, "path": "rotation"}})
		}
		doc["buffers"] = []any{map[string]any{"byteLength": len(buf), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf)}}
		doc["bufferViews"], doc["accessors"] = views, accessors
		doc["animations"] = []any{map[string]any{"name": "step", "samplers": samplers, "channels": chans}}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// retargetFS is testdata/retarget with extra files.
func retargetFS(t *testing.T, extra map[string][]byte) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{}
	for _, name := range []string{"walker.glb", "mannequin.glb", "walker.bonemap.yaml", "mannequin.bonemap.yaml"} {
		data, err := os.ReadFile("testdata/retarget/" + name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	for name, data := range extra {
		fsys[name] = &fstest.MapFile{Data: data}
	}
	return fsys
}

func loadWalker(t *testing.T) *gltf.Document {
	t.Helper()
	doc, err := gltf.LoadModelFS(os.DirFS("testdata/retarget"), "walker.glb")
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// playRetarget builds sceneYAML and cutsceneYAML over fsys and returns the built scene and its timeline player.
func playRetarget(t *testing.T, fsys fstest.MapFS, sceneYAML, cutsceneYAML string) (*scenemodel.Built, *cutscene.TimelinePlayer) {
	t.Helper()
	sdoc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sdoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	c, err := cutscene.Parse([]byte(cutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: fsys, Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return built, tl
}

// TestGLTFClipRetargetsOntoEverySkin is #3834's two-skin acceptance test: the target's left arm is bound only by a second skin (a sleeve), and the walker's walk still drives it, as well as the head and legs the body skin holds.
func TestGLTFClipRetargetsOntoEverySkin(t *testing.T) {
	walker := loadWalker(t)
	var body, sleeve []int
	for i, n := range walker.Nodes {
		switch {
		case n.Name == "mixamorig:Spine2" || n.Name == "mixamorig:LeftShoulder":
			body, sleeve = append(body, i), append(sleeve, i)
		case strings.HasPrefix(n.Name, "mixamorig:LeftArm") || strings.HasPrefix(n.Name, "mixamorig:LeftForeArm") || strings.HasPrefix(n.Name, "mixamorig:LeftHand"):
			sleeve = append(sleeve, i)
		case strings.HasPrefix(n.Name, "mixamorig:"):
			body = append(body, i)
		}
	}
	if len(sleeve) < 3 {
		t.Fatalf("sleeve joints %v; walker.glb's left arm names changed", sleeve)
	}
	fsys := retargetFS(t, map[string][]byte{"dressed.gltf": skeletonGLTF(t, walker, [][]int{body, sleeve}, nil)})
	built, tl := playRetarget(t, fsys, "version: 4\nlayers:\n  - name: main\n    objects:\n      - {id: walker, model: walker.glb, x: -0.7}\n      - {id: dressed, model: dressed.gltf, x: 0.7}\n",
		"version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: walker\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: walk}\n  - kind: animation\n    target: dressed\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: walk, gltfSource: walker.glb, sourceBoneMap: walker.bonemap.yaml, boneMap: walker.bonemap.yaml}\n")
	dir := func(id, from, to string) math3d.Vec3 {
		return modelBone(t, built, id, to).WorldTransform().Pos.Sub(modelBone(t, built, id, from).WorldTransform().Pos).Norm()
	}
	tl.Seek(0)
	restArm, restLeg := dir("dressed", "mixamorig:LeftArm", "mixamorig:LeftForeArm"), dir("dressed", "mixamorig:LeftUpLeg", "mixamorig:LeftLeg")
	armMoved, legMoved := false, false
	for ms := 0; ms <= 1000; ms += 125 {
		tl.Seek(time.Duration(ms) * time.Millisecond)
		for _, b := range [][2]string{{"mixamorig:LeftArm", "mixamorig:LeftForeArm"}, {"mixamorig:LeftForeArm", "mixamorig:LeftHand"}, {"mixamorig:Neck", "mixamorig:Head"}, {"mixamorig:LeftUpLeg", "mixamorig:LeftLeg"}} {
			if d := dir("walker", b[0], b[1]).Sub(dir("dressed", b[0], b[1])).Len(); !(d <= 2e-3) {
				t.Errorf("%dms: dressed %s off the walker's by %v", ms, b[0], d)
			}
		}
		armMoved = armMoved || dir("dressed", "mixamorig:LeftArm", "mixamorig:LeftForeArm").Sub(restArm).Len() > 0.05
		legMoved = legMoved || dir("dressed", "mixamorig:LeftUpLeg", "mixamorig:LeftLeg").Sub(restLeg).Len() > 0.05
	}
	if !armMoved || !legMoved {
		t.Fatalf("sleeve arm moved %v, body leg moved %v; want both skins' bones driven", armMoved, legMoved)
	}
}

// TestGLTFClipRetargetHoldsStepKeys is #3834's STEP acceptance test: a STEP clip retargeted through a cutscene holds each key's pose until the next key instead of easing toward it.
func TestGLTFClipRetargetHoldsStepKeys(t *testing.T) {
	walker := loadWalker(t)
	arm := slices.IndexFunc(walker.Nodes, func(n gltf.Node) bool { return n.Name == "mixamorig:LeftArm" })
	var joints []int
	for i, n := range walker.Nodes {
		if strings.HasPrefix(n.Name, "mixamorig:") {
			joints = append(joints, i)
		}
	}
	rest := walker.Nodes[arm].Rotation
	turn := func(rad float32) math3d.Quat { return rest.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rad)) }
	step := stepChannel{node: arm, times: []float32{0, 0.5, 1}, values: []math3d.Quat{turn(0), turn(-1), turn(0.6)}}
	fsys := retargetFS(t, map[string][]byte{"stepper.gltf": skeletonGLTF(t, walker, [][]int{joints}, []stepChannel{step})})
	built, tl := playRetarget(t, fsys, "version: 4\nlayers:\n  - name: main\n    objects:\n      - {id: mannequin, model: mannequin.glb}\n",
		"version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: mannequin\n    clips:\n      - {start: 0s, duration: 1s, gltfClip: step, gltfSource: stepper.gltf, sourceBoneMap: walker.bonemap.yaml, boneMap: mannequin.bonemap.yaml}\n")
	pose := func(ms int) math3d.Quat {
		tl.Seek(time.Duration(ms) * time.Millisecond)
		return modelBone(t, built, "mannequin", "upperarm_l").WorldTransform().Rot
	}
	off := func(a, b math3d.Quat) float64 { return 1 - math.Abs(float64(a.Norm().Dot(b.Norm()))) }
	first, second := pose(0), pose(500)
	if !(off(first, second) >= 1e-3) {
		t.Fatal("the STEP keys retarget to one pose; the test needs them apart")
	}
	for _, ms := range []int{100, 250, 499} {
		if d := off(pose(ms), first); !(d <= 1e-6) {
			t.Errorf("%dms: upper arm off the first key by %v, want it held", ms, d)
		}
	}
	for _, ms := range []int{600, 750, 999} {
		if d := off(pose(ms), second); !(d <= 1e-6) {
			t.Errorf("%dms: upper arm off the second key by %v, want it held", ms, d)
		}
	}
}
