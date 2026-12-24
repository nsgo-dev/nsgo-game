package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	skirtSegments = 12
	skirtRings    = 4
	skirtRadius   = 0.3
	skirtBackstop = 0.05
)

// skirtMaxDistance is the _MAX_DISTANCE of each ring of the skirt, from the waist (ring 0, fully skinned) to the hem.
var skirtMaxDistance = [skirtRings]float32{0, 0.1, 0.2, 0.3}

// skirtGLTF returns a .gltf model of a joint "Hips" at the origin and a node "Skirt" skinned fully to it: an open tube of skirtRings rings of skirtSegments quads around Y, from the waist at y=1 down to the hem at y=0.4, with a UV seam that repeats the first column's positions, outward normals, a per-ring _MAX_DISTANCE, a constant _BACKSTOP and COLOR_0 whose red channel is the ring's max distance over 0.3, drawn with glTF material 0. A rigid node "Pair" draws two one-triangle primitives.
func skirtGLTF(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	var views, accessors []any
	add := func(data []byte, componentType, count int, typ string, minMax ...[]float32) int {
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": buf.Len(), "byteLength": len(data)})
		buf.Write(data)
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": componentType, "count": count, "type": typ}
		if len(minMax) == 2 {
			acc["min"], acc["max"] = minMax[0], minMax[1]
		}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	floats := func(vs ...float32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		return b
	}
	indices := func(is ...uint16) []byte {
		var b []byte
		for _, i := range is {
			b = binary.LittleEndian.AppendUint16(b, i)
		}
		return b
	}

	const cols = skirtSegments + 1
	var pos, nrm, uv, maxDist, backstop, color []float32
	var joints []byte
	var weights []float32
	for r := range skirtRings {
		y := 1 - 0.2*float32(r)
		for c := range cols {
			theta := 2 * math.Pi * float64(c%skirtSegments) / skirtSegments
			cs, sn := float32(math.Cos(theta)), float32(math.Sin(theta))
			pos = append(pos, skirtRadius*cs, y, skirtRadius*sn)
			nrm = append(nrm, cs, 0, sn)
			uv = append(uv, float32(c)/skirtSegments, float32(r)/(skirtRings-1))
			maxDist = append(maxDist, skirtMaxDistance[r])
			backstop = append(backstop, skirtBackstop)
			color = append(color, skirtMaxDistance[r]/0.3, 0.5, 0.5, 1)
			joints = append(joints, 0, 0, 0, 0)
			weights = append(weights, 1, 0, 0, 0)
		}
	}
	var tris []uint16
	for r := range skirtRings - 1 {
		for c := range skirtSegments {
			a := uint16(r*cols + c)
			b, d := a+1, a+cols
			tris = append(tris, a, b, d, b, d+1, d)
		}
	}
	n := len(pos) / 3
	skirt := map[string]any{
		"attributes": map[string]any{
			"POSITION":      add(floats(pos...), 5126, n, "VEC3", []float32{-skirtRadius, 0.4, -skirtRadius}, []float32{skirtRadius, 1, skirtRadius}),
			"NORMAL":        add(floats(nrm...), 5126, n, "VEC3"),
			"TEXCOORD_0":    add(floats(uv...), 5126, n, "VEC2"),
			"COLOR_0":       add(floats(color...), 5126, n, "VEC4"),
			"JOINTS_0":      add(joints, 5121, n, "VEC4"),
			"WEIGHTS_0":     add(floats(weights...), 5126, n, "VEC4"),
			"_MAX_DISTANCE": add(floats(maxDist...), 5126, n, "SCALAR"),
			"_BACKSTOP":     add(floats(backstop...), 5126, n, "SCALAR"),
		},
		"indices":  add(indices(tris...), 5123, len(tris), "SCALAR"),
		"material": 0,
	}
	tri := func(x float32) map[string]any {
		p := floats(x, 0, 0, x+1, 0, 0, x, 1, 0)
		return map[string]any{
			"attributes": map[string]any{"POSITION": add(p, 5126, 3, "VEC3", []float32{x, 0, 0}, []float32{x + 1, 1, 0})},
			"indices":    add(indices(0, 1, 2), 5123, 3, "SCALAR"),
		}
	}
	pair := []any{tri(2), tri(4)}
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"materials":   []any{map[string]any{"name": "Skirt", "pbrMetallicRoughness": map[string]any{"metallicFactor": 0}}},
		"meshes": []any{
			map[string]any{"name": "Skirt", "primitives": []any{skirt}},
			map[string]any{"name": "Pair", "primitives": pair},
		},
		"nodes": []any{
			map[string]any{"name": "Hips"},
			map[string]any{"name": "Skirt", "mesh": 0, "skin": 0},
			map[string]any{"name": "Pair", "mesh": 1},
		},
		"skins":  []any{map[string]any{"joints": []int{0}}},
		"scenes": []any{map[string]any{"nodes": []int{0, 1, 2}}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// buildSkirtScene builds a scene with the skirt model as object "hero" and the cloth3d object "skirt" whose component body is cloth (indented under cloth3d:), plus any extra objects.
func buildSkirtScene(t *testing.T, cloth, extra string) (*scenemodel.Built, error) {
	t.Helper()
	doc, err := gltf.Load(skirtGLTF(t), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	src := "version: 4\nname: Skirt\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        model: models/hero.gltf\n      - id: skirt\n        components:\n          cloth3d:\n" + cloth + extra
	scene, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "scenes/skirt.scene.yaml", Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	return scenemodel.Build(scene, scene3d.NewScene().Root(), docMapResolver{"models/hero.gltf": doc})
}

const skirtCloth = `            mesh: hero/Skirt
            mass: 0.4
            bendCompliance: 200
            maxDistanceAttribute: _MAX_DISTANCE
            backstopAttribute: _BACKSTOP
`

// skirtAnchor returns where the skirt's rest vertex at ring r, column c sits with the hips at hips: the skin is one joint with an identity inverse bind matrix.
func skirtAnchor(hips math3d.Mat4, r, c int) (math3d.Vec3, math3d.Vec3) {
	theta := 2 * math.Pi * float64(c) / skirtSegments
	cs, sn := float32(math.Cos(theta)), float32(math.Sin(theta))
	rest := math3d.Vec3{X: skirtRadius * cs, Y: 1 - 0.2*float32(r), Z: skirtRadius * sn}
	return render3d.SkinVertex(rest, math3d.Vec3{X: cs, Z: sn}, [4]uint16{}, math3d.Vec4{X: 1}, []math3d.Mat4{hips})
}

// walkSkirt walks the hips along +X at 1.5 m/s with a vertical bob and a sway about Y for frames frames at 60 Hz, simulating the cloth after each frame, and calls check after each.
func walkSkirt(built *scenemodel.Built, frames int, check func(frame int, hips math3d.Mat4)) {
	hips := built.Node("hero/Hips")
	for f := 1; f <= frames; f++ {
		s := float64(f) / 60
		tr := math3d.TransformIdentity()
		tr.Pos = math3d.Vec3{X: float32(1.5 * s), Y: float32(0.03 * math.Sin(10*s))}
		tr.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, float32(0.3*math.Sin(6*s)))
		hips.SetLocal(tr)
		// 16666667 ns rounds 1/60 s up, so frame f reaches step f.
		built.SimulateTo(time.Duration(f) * 16666667)
		if check != nil {
			check(f, hips.WorldMatrix())
		}
	}
}

// TestCloth3DSkinnedSkirtFollowsWalk is the acceptance scenario of #4099: a cloth3d pointing at a skinned skirt keeps its waist (max distance 0) on the hips while the character walks, the hem swings but stays within its max distance of its skinned position and in front of its backstop, and the output is deterministic.
func TestCloth3DSkinnedSkirtFollowsWalk(t *testing.T) {
	built, err := buildSkirtScene(t, skirtCloth, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cloth := built.Cloths["skirt"]
	if cloth == nil || len(built.ClothList) != 1 {
		t.Fatalf("Built.Cloths = %v, want the skirt cloth", built.Cloths)
	}
	skirtNode := built.Node("hero/Skirt")
	if cloth.Node != skirtNode || cloth.Drawable == nil || cloth.Drawable.Node != skirtNode {
		t.Fatal("the cloth does not draw on the Skirt node it names")
	}
	if cloth.Drawable.Skin != nil || cloth.Drawable.Parts[0].Skin != nil {
		t.Fatal("the skirt drawable is still skinned; the cloth must write its vertices")
	}
	if !cloth.Drawable.Parts[0].Material.DoubleSided || cloth.Drawable.Shadow != render3d.ShadowDoubleSided {
		t.Fatal("the skirt cloth must draw and cast shadows double-sided")
	}
	const cols = skirtSegments + 1
	sw := cloth.SoftWorld
	if len(sw.Particles) != skirtRings*skirtSegments || len(cloth.Particles) != skirtRings*cols {
		t.Fatalf("%d particles for %d vertices, want the UV seam welded: %d for %d", len(sw.Particles), len(cloth.Particles), skirtRings*skirtSegments, skirtRings*cols)
	}
	for r := range skirtRings {
		if cloth.Particles[r*cols] != cloth.Particles[r*cols+skirtSegments] {
			t.Fatalf("ring %d seam vertices map to particles %d and %d, want one", r, cloth.Particles[r*cols], cloth.Particles[r*cols+skirtSegments])
		}
	}
	if len(sw.Anchors) != len(sw.Particles) {
		t.Fatalf("%d anchors, want one per particle", len(sw.Anchors))
	}

	var maxSwing float32
	walkSkirt(built, 90, func(f int, hips math3d.Mat4) {
		for r := range skirtRings {
			for c := range skirtSegments {
				p := sw.Particles[cloth.Particles[r*cols+c]].Pos
				pos := math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z}
				anchor, normal := skirtAnchor(hips, r, c)
				d := pos.Sub(anchor)
				if r == 0 {
					if !(d.Len() <= 1e-5) {
						t.Fatalf("frame %d: waist vertex %d is %v off the hips", f, c, d.Len())
					}
					continue
				}
				if !(d.Len() <= skirtMaxDistance[r]+1e-4) {
					t.Fatalf("frame %d: ring %d vertex %d is %v from its skinned position, past max distance %v", f, r, c, d.Len(), skirtMaxDistance[r])
				}
				if back := d.Dot(normal); !(back >= -skirtBackstop-1e-4) {
					t.Fatalf("frame %d: ring %d vertex %d is %v behind its skinned position, past backstop %v", f, r, c, -back, skirtBackstop)
				}
				if r == skirtRings-1 {
					maxSwing = max(maxSwing, d.Len())
				}
			}
		}
	})
	if !(maxSwing >= 0.01) {
		t.Fatalf("hem moved at most %v from its skinned position, want it to swing", maxSwing)
	}

	// The drawn mesh follows the particles in the Skirt node's space.
	inv, _ := skirtNode.WorldMatrix().Inverse()
	mesh := cloth.Drawable.Parts[0].Mesh
	for v, pi := range cloth.Particles {
		p := sw.Particles[pi].Pos
		if want := inv.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z}); mesh.Positions[v] != want {
			t.Fatalf("mesh vertex %d at %+v, want its particle at %+v", v, mesh.Positions[v], want)
		}
	}

	// The same walk on a fresh build reaches bit-identical particles.
	again, err := buildSkirtScene(t, skirtCloth, "")
	if err != nil {
		t.Fatalf("Build again: %v", err)
	}
	walkSkirt(again, 90, nil)
	for i, p := range again.Cloths["skirt"].SoftWorld.Particles {
		if q := sw.Particles[i].Pos; math.Float32bits(p.Pos.X) != math.Float32bits(q.X) || math.Float32bits(p.Pos.Y) != math.Float32bits(q.Y) || math.Float32bits(p.Pos.Z) != math.Float32bits(q.Z) {
			t.Fatalf("particle %d at %+v on a second walk, want %+v", i, p.Pos, q)
		}
	}

	// A reset puts every particle on the current pose.
	built.SimulateTo(0)
	hips := built.Node("hero/Hips").WorldMatrix()
	for r := range skirtRings {
		for c := range skirtSegments {
			p := sw.Particles[cloth.Particles[r*cols+c]]
			anchor, _ := skirtAnchor(hips, r, c)
			if d := (math3d.Vec3{X: p.Pos.X, Y: p.Pos.Y, Z: p.Pos.Z}).Sub(anchor).Len(); !(d <= 1e-5) || p.Vel != (physics3d.Vec3{}) {
				t.Fatalf("after reset ring %d vertex %d is %v off its skinned position with velocity %+v", r, c, d, p.Vel)
			}
		}
	}
}

// TestCloth3DMeshColorChannelAndRigidSource checks a mesh cloth reading its max distances from a COLOR_0 channel, which it then does not draw, and a free mesh cloth made from a rigid built-in plane, which falls.
func TestCloth3DMeshColorChannelAndRigidSource(t *testing.T) {
	built, err := buildSkirtScene(t, "            mesh: hero/Skirt\n            maxDistanceAttribute: COLOR_0.r\n            maxDistanceScale: 0.3\n", `      - id: flag
        "y": 2
        mesh: plane
      - id: flagCloth
        components:
          cloth3d:
            mesh: flag
`)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	skirt := built.Cloths["skirt"]
	if skirt.Drawable.Parts[0].VertexColors != nil {
		t.Fatal("COLOR_0 read as max distances is still drawn")
	}
	pinned := 0
	for _, p := range skirt.SoftWorld.Particles {
		if p.Pinned {
			pinned++
		}
	}
	if pinned != skirtSegments {
		t.Fatalf("%d pinned particles, want the %d waist particles whose red channel is 0", pinned, skirtSegments)
	}
	if a := skirt.SoftWorld.Anchors; a[len(a)-1].MaxDistance != 0.3 || a[len(a)-1].Backstop {
		t.Fatalf("hem anchor = %+v, want max distance 1 × 0.3 and no backstop", a[len(a)-1])
	}

	flag := built.Cloths["flagCloth"]
	if flag.Node != built.Node("flag") || len(flag.SoftWorld.Anchors) != 0 {
		t.Fatal("the flag cloth must draw on the flag object's node with no anchors")
	}
	built.SimulateTo(time.Second)
	for i, p := range flag.SoftWorld.Particles {
		if !(p.Pos.Y <= 0) {
			t.Fatalf("free flag particle %d at y=%v after 1 s, want it to have fallen from y=2", i, p.Pos.Y)
		}
	}
}

// TestCloth3DMeshErrors checks the build errors of cloth3d mesh sources it cannot simulate.
func TestCloth3DMeshErrors(t *testing.T) {
	for _, tc := range []struct {
		name, cloth, extra, want string
	}{
		{"missing node", "            mesh: hero/Cape\n", "", `names no scene object or model node`},
		{"two primitives", "            mesh: hero/Pair\n", "", `draws 2 primitives`},
		{"missing attribute", "            mesh: hero/Skirt\n            maxDistanceAttribute: _WEIGHT\n", "", `no vertex attribute "_WEIGHT"`},
		{"missing component", "            mesh: hero/Skirt\n            backstopAttribute: _BACKSTOP.y\n", "", `has 1 components per vertex`},
		{"taken twice", "            mesh: hero/Skirt\n", "      - id: again\n        components:\n          cloth3d:\n            mesh: hero/Skirt\n", `already simulated by the cloth3d of object "skirt"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildSkirtScene(t, tc.cloth, tc.extra)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestCloth3DSkirtRenders draws the skirt with one Renderer before and after walking, checking that it accepts the taken-over drawable and redraws the cloth's vertices as they move.
func TestCloth3DSkirtRenders(t *testing.T) {
	const w, h = 96, 96
	built, err := buildSkirtScene(t, skirtCloth, `      - id: sun
        "y": 4
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
`)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skirt"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.4, Y: 1, Z: 3}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0.4, Y: 0.7}, math3d.Vec3Up())
	drawn := func(img *image.RGBA) int {
		n := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if !bytes.Equal(img.Pix[i:i+3], img.Pix[:3]) {
				n++
			}
		}
		return n
	}
	rest := renderFrameWithRenderer(t, sr, r, cam)
	walkSkirt(built, 30, nil)
	walked := renderFrameWithRenderer(t, sr, r, cam)
	if drawn(rest) == 0 || drawn(walked) == 0 {
		t.Fatalf("drew %d and %d pixels, want the skirt in both frames", drawn(rest), drawn(walked))
	}
	if bytes.Equal(rest.Pix, walked.Pix) {
		t.Fatal("the skirt drew the same after walking")
	}
}

// TestCloth3DMeshFirstStepStartsFromBuildPose checks that the first step moves a mesh cloth's anchors from the pose it was built in: a waist vertex pinned to hips that moved 0.5 m before the first step starts its last substep seven eighths of the way there instead of on the new pose.
func TestCloth3DMeshFirstStepStartsFromBuildPose(t *testing.T) {
	built, err := buildSkirtScene(t, skirtCloth, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cloth := built.Cloths["skirt"]
	sw := cloth.SoftWorld
	if sw.Substeps != 8 {
		t.Fatalf("Substeps = %d, want the default 8", sw.Substeps)
	}
	hips := built.Node("hero/Hips")
	tr := math3d.TransformIdentity()
	tr.Pos = math3d.Vec3{X: 0.5}
	hips.SetLocal(tr)
	built.SimulateTo(16666667)
	if cloth.Steps() != 1 {
		t.Fatalf("Steps = %d, want 1", cloth.Steps())
	}
	waist := sw.Particles[cloth.Particles[0]]
	rest, _ := skirtAnchor(math3d.Mat4Identity(), 0, 0)
	if got := waist.Pos.X - rest.X; !(math.Abs(float64(got)-0.5) <= 1e-5) {
		t.Fatalf("waist vertex moved %v along X, want onto the hips 0.5 m away", got)
	}
	if got := waist.PrevPos.X - rest.X; !(math.Abs(float64(got)-0.5*7/8) <= 1e-5) {
		t.Fatalf("waist vertex started its last substep %v along X, want 7/8 of the way from the build pose", got)
	}
}

// TestCloth3DMeshFloatingOriginRebase checks that a floating-origin rebase moves a mesh cloth's anchor poses with the scene: a waist vertex pinned to still hips stays on them through the shift instead of sweeping back across the delta during the next steps.
func TestCloth3DMeshFloatingOriginRebase(t *testing.T) {
	built, err := buildSkirtScene(t, skirtCloth, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skirt-rebase"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cloth := built.Cloths["skirt"]
	built.SimulateTo(16666667)

	// Shift the hero as Scene.ShiftOrigin shifts the root's children, then rebase the caches.
	delta := math3d.Vec3{X: 100}
	hero := built.Node("hero")
	tr := hero.Local
	tr.Pos = tr.Pos.Add(delta)
	hero.SetLocal(tr)
	r.RebaseOrigin(nil, delta)
	// Two steps in one call, so the first one poses the anchors halfway between the stored poses.
	built.SimulateTo(3 * 16666667)
	if cloth.Steps() != 3 {
		t.Fatalf("Steps = %d, want 3", cloth.Steps())
	}

	waist := cloth.SoftWorld.Particles[cloth.Particles[0]]
	rest, _ := skirtAnchor(math3d.Mat4Identity(), 0, 0)
	if got := waist.Pos.X - rest.X; !(math.Abs(float64(got)-100) <= 1e-3) {
		t.Fatalf("waist vertex at %v along X after the rebase, want on the hips 100 m away", got)
	}
	if got := waist.PrevPos.X - rest.X; !(math.Abs(float64(got)-100) <= 1e-3) {
		t.Fatalf("waist vertex started its last substep at %v along X, want on the rebased hips at 100", got)
	}
}

// TestCloth3DMeshKeepsGLTFMaterialPointers checks that a mesh cloth keeping its glTF material is still reached by the model's material animation pointers.
func TestCloth3DMeshKeepsGLTFMaterialPointers(t *testing.T) {
	red := []gltf.PointerSample{{Pointer: "/materials/0/pbrMetallicRoughness/baseColorFactor", Values: []float32{1, 0, 0, 1}}}
	built, err := buildSkirtScene(t, skirtCloth, "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if n := built.ApplyPointers("hero", red); n != 1 {
		t.Fatalf("ApplyPointers applied %d samples, want 1", n)
	}
	if got := built.Cloths["skirt"].Drawable.Parts[0].Material.BaseColor; got != (math3d.Vec4{X: 1, W: 1}) {
		t.Fatalf("skirt cloth base color = %+v, want the animated red", got)
	}
}

// TestCloth3DMeshAeroAndDamping checks that a mesh cloth blows its drag wind over its own triangles and keeps its damping, alone and as a contact group member.
func TestCloth3DMeshAeroAndDamping(t *testing.T) {
	built, err := buildSkirtScene(t, skirtCloth+"            wind: [3, 0, 0]\n            drag: 1.5\n            damping: 0.3\n", "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sw := built.Cloths["skirt"].SoftWorld
	if sw.Wind != (physics3d.Vec3{}) || sw.Damping != 0.3 {
		t.Fatalf("SoftWorld wind %v damping %v, want no constant wind and damping 0.3", sw.Wind, sw.Damping)
	}
	if len(sw.AeroSurfaces) != 1 || len(sw.AeroSurfaces[0].Triangles) == 0 || sw.AeroSurfaces[0].Drag != 1.5 || sw.AeroSurfaces[0].Wind != (physics3d.Vec3{X: 3}) {
		t.Fatalf("AeroSurfaces = %+v, want one drag surface over the skirt", sw.AeroSurfaces)
	}
	for _, tri := range sw.AeroSurfaces[0].Triangles {
		for _, i := range tri {
			if i < 0 || i >= len(sw.Particles) {
				t.Fatalf("aero triangle %v indexes past %d particles", tri, len(sw.Particles))
			}
		}
	}

	built, err = buildSkirtScene(t, skirtCloth+"            contactGroup: g\n            wind: [3, 0, 0]\n            damping: 0.3\n", "")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sw = built.Cloths["skirt"].SoftWorld
	if sw.Damping != 0 || len(sw.AeroSurfaces) != 0 {
		t.Fatalf("group SoftWorld damping %v aero %d, want 0 and none", sw.Damping, len(sw.AeroSurfaces))
	}
	for i, p := range sw.Particles {
		if p.Damping != 0.3 || p.Wind != (physics3d.Vec3{X: 3}) {
			t.Fatalf("group particle %d damping %v wind %v, want 0.3 and [3 0 0]", i, p.Damping, p.Wind)
		}
	}
}
