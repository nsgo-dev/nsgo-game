package skeletal_test

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const capeRigYAML = `version: 1
name: caped_hero
bones:
  - {name: torso}
  - {name: cape1, parent: torso, y: 20, length: 20}
  - {name: cape2, parent: cape1, y: 20, length: 20}
slots:
  - {name: cape, bone: torso}
skins:
  default:
    cape:
      mesh:
        frame: cape
        uvs: [0, 0, 1, 0, 1, 1, 0, 1, 0.5, 0.5]
        vertices: [-20, 0, 20, 0, 22, 60, -22, 60, 0, 30]
        triangles: [0, 1, 4, 1, 2, 4, 2, 3, 4, 3, 0, 4]
        weights:
          - [{bone: torso, w: 1}]
          - [{bone: torso, w: 1}]
          - [{bone: cape2, w: 0.7}, {bone: cape1, w: 0.3}]
          - [{bone: cape2, w: 0.7}, {bone: cape1, w: 0.3}]
          - [{bone: cape1, w: 1}]
animations:
  bend:
    duration: 1
    bones:
      cape1:
        rotate:
          - {time: 0, angle: 0}
          - {time: 1, angle: 0.5}
      cape2:
        rotate:
          - {time: 0, angle: 0}
          - {time: 1, angle: 0.5}
  breathe:
    duration: 1
    slots:
      cape:
        deform:
          - {time: 0, offsets: []}
          - {time: 0.5, offsets: [0, 0, 0, 0, 2, 3, -2, 3, 0, 1], curve: bezier, bezier: [0.4, 0, 0.6, 1]}
          - {time: 1, offsets: [0, 0, 0, 0, 6, 9, -6, 9, 0, 3], curve: stepped}
  idle:
    duration: 0.5
    bones:
      torso:
        translate:
          - {time: 0, x: 0, y: 0}
`

func testMeshAtlas(frames map[string]sprite.Frame) *sprite.Atlas {
	return &sprite.Atlas{
		Image:  core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 256, 256)), Size: core.Size{Width: 256, Height: 256}},
		Frames: frames,
	}
}

func TestMeshBindPoseRendersAtBindPositions(t *testing.T) {
	data, err := skeletal.Load([]byte(capeRigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	atlas := testMeshAtlas(map[string]sprite.Frame{
		"cape": {Name: "cape", X: 10, Y: 20, W: 40, H: 60, Width: 40, Height: 60},
	})
	skel := skeletal.NewSkeleton(data, atlas)

	want := []float32{-20, 0, 20, 0, 22, 60, -22, 60, 0, 30}
	got, tris, ok := skel.DeformedMesh("cape", nil)
	if !ok {
		t.Fatal("DeformedMesh returned ok=false")
	}
	if len(tris) != 12 {
		t.Fatalf("len(tris) = %d, want 12", len(tris))
	}
	for i := range want {
		if !near(got[i], want[i], 1e-4) {
			t.Fatalf("bind pose vertex float %d = %v, want %v (full=%v)", i, got[i], want[i], got)
		}
	}

	// Root offset moves every bind vertex uniformly.
	skel.X, skel.Y = 100, 50
	d := core.NewDrawing(nil)
	skel.Draw(d)
	if len(d.Ops) != 1 || d.Ops[0].Kind != core.DrawVertices || len(d.MeshVertices(&d.Ops[0])) == 0 {
		t.Fatalf("ops = %+v", d.Ops)
	}
	verts := d.MeshVertices(&d.Ops[0])
	if len(verts) != 12 {
		t.Fatalf("len(verts) = %d, want 12", len(verts))
	}
	for vi, triIdx := range tris {
		wx := want[2*triIdx] + 100
		wy := want[2*triIdx+1] + 50
		if !near(float32(verts[vi].Position.X), wx, 1e-4) || !near(float32(verts[vi].Position.Y), wy, 1e-4) {
			t.Fatalf("draw vertex %d (idx %d) = (%v,%v), want (%v,%v)", vi, triIdx, verts[vi].Position.X, verts[vi].Position.Y, wx, wy)
		}
	}
}

func TestMeshRotatedBoneMovesWeightedVerticesProportionally(t *testing.T) {
	data, err := skeletal.Load([]byte(capeRigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	skel := skeletal.NewSkeleton(data, nil)
	if err := skel.Play("bend", false); err != nil {
		t.Fatal(err)
	}
	// Advance to t=1s: cape1 rotated by 0.5 rad around (0,20); cape2 rotated by 0.5 rad relative to cape1 (total 1.0 rad).
	skel.Update(time.Second)

	got, _, ok := skel.DeformedMesh("cape", nil)
	if !ok {
		t.Fatal("DeformedMesh returned ok=false")
	}

	// Vertices 0 and 1 are weighted 100% to torso (unmoved).
	if !near(got[0], -20, 1e-4) || !near(got[1], 0, 1e-4) {
		t.Fatalf("v0 = (%v,%v), want (-20,0)", got[0], got[1])
	}
	if !near(got[2], 20, 1e-4) || !near(got[3], 0, 1e-4) {
		t.Fatalf("v1 = (%v,%v), want (20,0)", got[2], got[3])
	}

	// Compute expected transform of point p under a bone with bind origin (0, by) and world transform wb.
	xformByBone := func(wb skeletal.BoneTransform, bindY, px, py float32) (float32, float32) {
		lx, ly := px, py-bindY
		sn, cs := math.Sincos(float64(wb.Rotation))
		return wb.X + float32(cs)*lx - float32(sn)*ly, wb.Y + float32(sn)*lx + float32(cs)*ly
	}
	wCape1, _ := skel.WorldBone("cape1")
	wCape2, _ := skel.WorldBone("cape2")

	// Vertex 4 (0, 30) is 100% cape1.
	want4x, want4y := xformByBone(wCape1, 20, 0, 30)
	if !near(got[8], want4x, 1e-4) || !near(got[9], want4y, 1e-4) {
		t.Fatalf("v4 = (%v,%v), want (%v,%v)", got[8], got[9], want4x, want4y)
	}

	// Vertex 2 (22, 60) is 0.7*cape2 + 0.3*cape1.
	c1x, c1y := xformByBone(wCape1, 20, 22, 60)
	c2x, c2y := xformByBone(wCape2, 40, 22, 60)
	want2x := 0.7*c2x + 0.3*c1x
	want2y := 0.7*c2y + 0.3*c1y
	if !near(got[4], want2x, 1e-4) || !near(got[5], want2y, 1e-4) {
		t.Fatalf("v2 = (%v,%v), want (%v,%v)", got[4], got[5], want2x, want2y)
	}
}

func TestMeshDeformKeysInterpolateAndCrossfade(t *testing.T) {
	data, err := skeletal.Load([]byte(capeRigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	skel := skeletal.NewSkeleton(data, nil)
	if err := skel.Play("breathe", false); err != nil {
		t.Fatal(err)
	}

	// At t=0: offsets: [] -> bind pose.
	v0, _, _ := skel.DeformedMesh("cape", nil)
	if !near(v0[4], 22, 1e-4) || !near(v0[5], 60, 1e-4) {
		t.Fatalf("t=0 v2 = (%v,%v), want (22,60)", v0[4], v0[5])
	}

	// At t=0.25s: linear interpolation halfway between [] and [0,0, 0,0, 2,3, -2,3, 0,1].
	skel.Update(250 * time.Millisecond)
	vQuarter, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vQuarter[4], 23, 1e-4) || !near(vQuarter[5], 61.5, 1e-4) || !near(vQuarter[6], -23, 1e-4) || !near(vQuarter[9], 30.5, 1e-4) {
		t.Fatalf("t=0.25s verts = %v", vQuarter)
	}

	// At t=0.5s: exact second keyframe.
	skel.Update(250 * time.Millisecond)
	vHalf, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vHalf[4], 24, 1e-4) || !near(vHalf[5], 63, 1e-4) || !near(vHalf[6], -24, 1e-4) || !near(vHalf[9], 31, 1e-4) {
		t.Fatalf("t=0.5s verts = %v", vHalf)
	}

	// At t=0.75s: bezier(0.4, 0, 0.6, 1) is symmetric at x=0.5 -> y=0.5, halfway from (2,3) to (6,9) = (4,6).
	skel.Update(250 * time.Millisecond)
	vThreeQuarter, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vThreeQuarter[4], 26, 1e-3) || !near(vThreeQuarter[5], 66, 1e-3) || !near(vThreeQuarter[9], 32, 1e-3) {
		t.Fatalf("t=0.75s bezier verts = %v", vThreeQuarter)
	}

	// At t=1.0s: third keyframe (6,9).
	skel.Update(250 * time.Millisecond)
	vEnd, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vEnd[4], 28, 1e-4) || !near(vEnd[5], 69, 1e-4) {
		t.Fatalf("t=1.0s verts = %v", vEnd)
	}

	// Crossfade from breathe (offset +6, +9 on v2) into idle (no deform -> offset 0, 0) over 200ms.
	if err := skel.Crossfade("idle", 200*time.Millisecond, false); err != nil {
		t.Fatal(err)
	}
	skel.Update(100 * time.Millisecond) // 50% blend
	vBlend, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vBlend[4], 25, 1e-3) || !near(vBlend[5], 64.5, 1e-3) {
		t.Fatalf("crossfade 50%% v2 = (%v,%v), want (25,64.5)", vBlend[4], vBlend[5])
	}
	skel.Update(100 * time.Millisecond) // 100% blend -> back to bind pose
	vIdle, _, _ := skel.DeformedMesh("cape", nil)
	if !near(vIdle[4], 22, 1e-4) || !near(vIdle[5], 60, 1e-4) {
		t.Fatalf("post-crossfade v2 = (%v,%v), want (22,60)", vIdle[4], vIdle[5])
	}
}

func TestMeshDrawVerticesTrianglesUVsTrimmedDrawOrderAndAlpha(t *testing.T) {
	// Interleaved slots: rigid back -> mesh cape -> rigid front.
	rigYAML := `version: 1
bones:
  - {name: torso}
  - {name: cape1, parent: torso, y: 20}
slots:
  - {name: back, bone: torso}
  - {name: cape, bone: torso, alpha: 0.5}
  - {name: front, bone: torso}
skins:
  default:
    back: {frame: back}
    cape:
      mesh:
        frame: cape_trimmed
        uvs: [0, 0, 0.25, 0.125, 0.75, 0.875, 0.5, 0.5]
        vertices: [-10, 0, 10, 0, 10, 40, 0, 20]
        triangles: [0, 1, 3, 1, 2, 3]
        weights:
          - [{bone: torso, w: 1}]
          - [{bone: torso, w: 1}]
          - [{bone: cape1, w: 1}]
          - [{bone: cape1, w: 1}]
    front: {frame: front}
animations:
  wave:
    duration: 1
    bones:
      cape1:
        rotate: [{time: 0, angle: 0}, {time: 1, angle: 1.5707964}]
    slots:
      cape:
        deform: [{time: 0, offsets: []}, {time: 1, offsets: [0, 0, 0, 0, 4, -2, 0, 0]}]
`
	data, err := skeletal.Load([]byte(rigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// Trimmed frame: untrimmed 40x80, trimmed rect 20x60 at OffsetX=10, OffsetY=10, packed at (100, 200).
	atlas := testMeshAtlas(map[string]sprite.Frame{
		"back":         {Name: "back", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"cape_trimmed": {Name: "cape_trimmed", X: 100, Y: 200, W: 20, H: 60, OffsetX: 10, OffsetY: 10, Width: 40, Height: 80},
		"front":        {Name: "front", X: 20, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	})
	skel := skeletal.NewSkeleton(data, atlas)
	skel.Tint = core.RGB(0x80a0c0)
	if err := skel.Play("wave", false); err != nil {
		t.Fatal(err)
	}
	skel.Update(time.Second)

	d := core.NewDrawing(nil)
	skel.Draw(d)

	// Verify exact slot draw order: rigid back -> DrawVertices cape -> rigid front.
	var meshOpIdx = -1
	var rigidIndices []int
	for idx, op := range d.Ops {
		switch op.Kind {
		case core.DrawVertices:
			meshOpIdx = idx
		case core.DrawImage, core.DrawAtlas:
			rigidIndices = append(rigidIndices, idx)
		}
	}
	if len(rigidIndices) != 2 || meshOpIdx <= rigidIndices[0] || meshOpIdx >= rigidIndices[1] {
		t.Fatalf("draw order broken: rigid=%v mesh=%d ops=%+v", rigidIndices, meshOpIdx, d.Ops)
	}

	verts := d.MeshVertices(&d.Ops[meshOpIdx])
	if len(verts) != 6 {
		t.Fatalf("len(verts) = %d, want 6", len(verts))
	}

	// Check trimmed UV remapping:
	// v0: u=0, v=0 -> u*40-10=-10 clamped to 0 -> tx=100; v*80-10=-10 clamped to 0 -> ty=200.
	// v1: u=0.25, v=0.125 -> 10-10=0 -> tx=100; 10-10=0 -> ty=200.
	// v2: u=0.75, v=0.875 -> 30-10=20 -> tx=120; 70-10=60 -> ty=260.
	// v3: u=0.5, v=0.5 -> 20-10=10 -> tx=110; 40-10=30 -> ty=230.
	wantUV := [6][2]float32{
		{100, 200}, {100, 200}, {110, 230}, // tri 0, 1, 3
		{100, 200}, {120, 260}, {110, 230}, // tri 1, 2, 3
	}
	for i, w := range wantUV {
		if !near(float32(verts[i].TexCoord.X), w[0], 1e-4) || !near(float32(verts[i].TexCoord.Y), w[1], 1e-4) {
			t.Fatalf("vertex %d TexCoord = (%v,%v), want (%v,%v)", i, verts[i].TexCoord.X, verts[i].TexCoord.Y, w[0], w[1])
		}
	}

	// Check vertex color reflects Tint (0x80a0c0) faded by slot alpha 0.5.
	wantColor := core.RGB(0x80a0c0).Faded(0.5)
	if verts[0].Color != wantColor {
		t.Fatalf("vertex Color = %#x, want %#x", uint32(verts[0].Color), uint32(wantColor))
	}

	// Check deformed vertex 2 position (index 4 in tri list):
	// bind (10, 40) + deform (4, -2) = (14, 38). Relative to cape1 (0, 20) -> (14, 18).
	// Rotated +90 deg clockwise -> (-18, 14) + (0, 20) = (-18, 34).
	if !near(float32(verts[4].Position.X), -18, 1e-3) || !near(float32(verts[4].Position.Y), 34, 1e-3) {
		t.Fatalf("deformed v2 = (%v,%v), want (-18,34)", verts[4].Position.X, verts[4].Position.Y)
	}

	// Hiding the mesh slot via SetAttachment(slot, "") hides it.
	skel.SetAttachment("cape", "")
	d.Reset()
	skel.Draw(d)
	for _, op := range d.Ops {
		if op.Kind == core.DrawVertices {
			t.Fatal("hidden mesh slot still drew vertices")
		}
	}
}

func TestMeshBoundsAndHitTestUseDeformedVertices(t *testing.T) {
	data, err := skeletal.Load([]byte(capeRigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	skel := skeletal.NewSkeleton(data, nil)

	// Bind pose bounds: x in [-22, 22], y in [0, 60].
	b := skel.Bounds()
	if !near(b.X, -22, 1e-4) || !near(b.Y, 0, 1e-4) || !near(b.W, 44, 1e-4) || !near(b.H, 60, 1e-4) {
		t.Fatalf("bind Bounds = %+v, want {-22 0 44 60}", b)
	}
	if slot, hit := skel.HitTest(0, 50); !hit || slot != "cape" {
		t.Fatalf("bind HitTest(0,50) = (%q, %v), want (cape, true)", slot, hit)
	}
	if _, hit := skel.HitTest(40, 50); hit {
		t.Fatal("bind HitTest(40,50) should miss")
	}

	// Apply deform key at t=1s (+6,+9 on v2; -6,+9 on v3) -> x in [-28, 28], y in [0, 69].
	if err := skel.Play("breathe", false); err != nil {
		t.Fatal(err)
	}
	skel.Update(time.Second)
	bd := skel.Bounds()
	if !near(bd.X, -28, 1e-4) || !near(bd.Y, 0, 1e-4) || !near(bd.W, 56, 1e-4) || !near(bd.H, 69, 1e-4) {
		t.Fatalf("deformed Bounds = %+v, want {-28 0 56 69}", bd)
	}
	if slot, hit := skel.HitTest(0, 65); !hit || slot != "cape" {
		t.Fatalf("deformed HitTest(0,65) = (%q, %v), want (cape, true)", slot, hit)
	}

	// Bend the cape far to the left: old bottom-right point (20, 55) should now miss while bent position hits.
	if err := skel.Play("bend", false); err != nil {
		t.Fatal(err)
	}
	skel.Update(time.Second)
	bentVerts, _, _ := skel.DeformedMesh("cape", nil)
	// Centroid of triangle (2, 3, 4) in bent pose must hit.
	cx := (bentVerts[4] + bentVerts[6] + bentVerts[8]) / 3
	cy := (bentVerts[5] + bentVerts[7] + bentVerts[9]) / 3
	if slot, hit := skel.HitTest(cx, cy); !hit || slot != "cape" {
		t.Fatalf("bent HitTest(%v,%v) = (%q, %v), want (cape, true)", cx, cy, slot, hit)
	}
	if _, hit := skel.HitTest(20, 58); hit {
		t.Fatal("bent HitTest(20,58) should miss after cape bent away")
	}

	// Mirrored skeleton (FlipX) flips triangle winding; HitTest must still work.
	skel.ResetToBindPose()
	skel.FlipX = true
	if slot, hit := skel.HitTest(0, 30); !hit || slot != "cape" {
		t.Fatalf("flipped HitTest(0,30) = (%q, %v), want (cape, true)", slot, hit)
	}
	if _, hit := skel.HitTest(float32(math.NaN()), 0); hit {
		t.Fatal("NaN HitTest should return false")
	}
}

func TestMeshAndDeformValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "triangle index out of range",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 5]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n",
			want: "out of range",
		},
		{
			name: "weights do not sum to 1",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 0.5}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n",
			want: "sum to 1",
		},
		{
			name: "more than 4 bones per vertex",
			yaml: "version: 1\nbones: [{name: b1}, {name: b2}, {name: b3}, {name: b4}, {name: b5}]\nslots: [{name: s, bone: b1}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights:\n          - [{bone: b1, w: 0.2}, {bone: b2, w: 0.2}, {bone: b3, w: 0.2}, {bone: b4, w: 0.2}, {bone: b5, w: 0.2}]\n          - [{bone: b1, w: 1}]\n          - [{bone: b1, w: 1}]\n",
			want: "one to four weights",
		},
		{
			name: "unknown bone in weights",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: ghost, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n",
			want: "invalid mesh weight",
		},
		{
			name: "deform offsets mismatch vertex count",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\nanimations:\n  a:\n    slots:\n      s:\n        deform: [{time: 0, offsets: [1, 2]}]\n",
			want: "one x/y pair per vertex",
		},
		{
			name: "deform offsets mismatch another skin's mesh",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\n  red:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1, 1,1]\n        vertices: [0,0, 1,0, 0,1, 1,1]\n        triangles: [0, 1, 2, 1, 3, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\nanimations:\n  a:\n    slots:\n      s:\n        deform: [{time: 0, offsets: [0, 0, 1, 0, 0, 1]}]\n",
			want: `skin "red"`,
		},
		{
			name: "deform offsets odd count",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\nanimations:\n  a:\n    slots:\n      s:\n        deform: [{time: 0, offsets: [1]}]\n",
			want: "odd offset count",
		},
		{
			name: "deform offsets non-finite",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s:\n      mesh:\n        frame: f\n        uvs: [0,0, 1,0, 0,1]\n        vertices: [0,0, 1,0, 0,1]\n        triangles: [0, 1, 2]\n        weights: [[{bone: r, w: 1}], [{bone: r, w: 1}], [{bone: r, w: 1}]]\nanimations:\n  a:\n    slots:\n      s:\n        deform: [{time: 0, offsets: [.nan, 0, 0, 0, 0, 0]}]\n",
			want: "not finite",
		},
		{
			name: "deform track on slot without mesh",
			yaml: "version: 1\nbones: [{name: r}]\nslots: [{name: s, bone: r}]\nskins:\n  default:\n    s: {frame: f}\nanimations:\n  a:\n    slots:\n      s:\n        deform: [{time: 0, offsets: []}]\n",
			want: "no mesh attachment",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := skeletal.Load([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestMeshCanonicalEncodingRoundTrip(t *testing.T) {
	data, err := skeletal.Load([]byte(capeRigYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	encoded, err := skeletal.Encode(data)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(string(encoded), `frame: ""`) {
		t.Fatalf("mesh attachment should not emit empty top-level frame:\n%s", encoded)
	}
	for _, want := range []string{
		"mesh:",
		"frame: cape",
		"uvs: [0, 0, 1, 0, 1, 1, 0, 1, 0.5, 0.5]",
		"- [{bone: cape2, w: 0.7}, {bone: cape1, w: 0.3}]",
		"deform:",
		"- {time: 0, offsets: []}",
		"- {time: 0.5, offsets: [0, 0, 0, 0, 2, 3, -2, 3, 0, 1], curve: bezier, bezier: [0.4, 0, 0.6, 1]}",
	} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("canonical output missing %q:\n%s", want, encoded)
		}
	}
	reloaded, err := skeletal.Load(encoded)
	if err != nil {
		t.Fatalf("Load(Encode): %v", err)
	}
	sameRig(t, reloaded, data)
	again, err := skeletal.Encode(reloaded)
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(again, encoded) {
		t.Fatalf("canonical encode is not a fixed point:\nfirst:\n%s\nsecond:\n%s", encoded, again)
	}
}

// makeBenchMeshRig builds a rig with numMeshes weighted mesh attachments of 50 vertices (5x10 grid = 72 triangles) each,
// driven by a 3-bone chain and a deform animation.
func makeBenchMeshRig(numMeshes int) (*skeletal.SkeletonData, *sprite.Atlas) {
	const cols, rows = 5, 10 // 50 vertices
	makeMesh := func(frame string) *skeletal.MeshAttachment {
		uvs := make([]float32, 0, cols*rows*2)
		verts := make([]float32, 0, cols*rows*2)
		weights := make([][]skeletal.MeshWeight, 0, cols*rows)
		for r := range rows {
			v := float32(r) / float32(rows-1)
			for c := range cols {
				u := float32(c) / float32(cols-1)
				uvs = append(uvs, u, v)
				verts = append(verts, (u-0.5)*40, v*60)
				switch {
				case r < 3:
					weights = append(weights, []skeletal.MeshWeight{{Bone: "torso", Weight: 1}})
				case r < 7:
					w1 := float32(r-2) / 5
					weights = append(weights, []skeletal.MeshWeight{{Bone: "torso", Weight: 1 - w1}, {Bone: "cape1", Weight: w1}})
				default:
					w2 := float32(r-6) / 4
					weights = append(weights, []skeletal.MeshWeight{{Bone: "cape1", Weight: 1 - w2}, {Bone: "cape2", Weight: w2}})
				}
			}
		}
		tris := make([]uint16, 0, (cols-1)*(rows-1)*6)
		for r := range rows - 1 {
			for c := range cols - 1 {
				i0 := uint16(r*cols + c)
				i1 := i0 + 1
				i2 := i0 + cols
				i3 := i2 + 1
				tris = append(tris, i0, i1, i3, i0, i3, i2)
			}
		}
		return &skeletal.MeshAttachment{
			Frame:     frame,
			UVs:       uvs,
			Vertices:  verts,
			Triangles: tris,
			Weights:   weights,
		}
	}

	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Name:    "bench_rig",
		Bones: []skeletal.BoneData{
			{Name: "torso", ScaleX: 1, ScaleY: 1},
			{Name: "cape1", Parent: "torso", Y: 20, ScaleX: 1, ScaleY: 1},
			{Name: "cape2", Parent: "cape1", Y: 20, ScaleX: 1, ScaleY: 1},
		},
		Skins: map[string]skeletal.Skin{"default": {}},
	}
	slotTimelines := make(map[string]skeletal.SlotTimeline, numMeshes)
	frames := make(map[string]sprite.Frame, numMeshes)
	deformPeak := make([]float32, cols*rows*2)
	for i := range cols * rows {
		deformPeak[2*i] = float32(i%cols) * 0.4
		deformPeak[2*i+1] = float32(i/cols) * 0.25
	}
	for m := range numMeshes {
		name := fmt.Sprintf("mesh_%d", m)
		sd.Slots = append(sd.Slots, skeletal.SlotData{Name: name, Bone: "torso", Alpha: 1})
		sd.Skins["default"][name] = skeletal.Attachment{ScaleX: 1, ScaleY: 1, Mesh: makeMesh(name)}
		slotTimelines[name] = skeletal.SlotTimeline{
			Deform: []skeletal.DeformKeyframe{
				{Time: 0},
				{Time: 500 * time.Millisecond, Offsets: deformPeak},
				{Time: time.Second},
			},
		}
		frames[name] = sprite.Frame{Name: name, X: float32(m * 48), Y: 0, W: 40, H: 60, Width: 40, Height: 60}
	}
	sd.Animations = map[string]*skeletal.Animation{
		"sway": {
			Name:     "sway",
			Duration: time.Second,
			Loop:     true,
			Bones: map[string]skeletal.BoneTimeline{
				"cape1": {Rotate: []skeletal.FloatKeyframe{{Time: 0, Value: -0.2}, {Time: 500 * time.Millisecond, Value: 0.3}, {Time: time.Second, Value: -0.2}}},
				"cape2": {Rotate: []skeletal.FloatKeyframe{{Time: 0, Value: -0.3}, {Time: 500 * time.Millisecond, Value: 0.4}, {Time: time.Second, Value: -0.3}}},
			},
			Slots: slotTimelines,
		},
	}
	if err := sd.Compile(); err != nil {
		panic(err)
	}
	return sd, testMeshAtlas(frames)
}

func TestSkeletonMeshZeroAllocs(t *testing.T) {
	sd, atlas := makeBenchMeshRig(3)
	rigs := make([]*skeletal.Skeleton, 10)
	for i := range rigs {
		rigs[i] = skeletal.NewSkeleton(sd, atlas)
		if err := rigs[i].Play("sway", true); err != nil {
			t.Fatal(err)
		}
	}

	// Verify Update + CPU skinning (DeformedMesh) + Bounds + HitTest allocate 0 per frame across 10 rigs x 3 meshes x 50 verts.
	scratch := make([]float32, 100)
	slotNames := []string{"mesh_0", "mesh_1", "mesh_2"}
	skinAllocs := testing.AllocsPerRun(50, func() {
		for _, r := range rigs {
			r.Update(16 * time.Millisecond)
			for _, name := range slotNames {
				_, _, ok := r.DeformedMesh(name, scratch)
				if !ok {
					t.Fatal("DeformedMesh failed")
				}
			}
			_ = r.Bounds()
			_, _ = r.HitTest(0, 30)
		}
	})
	if skinAllocs != 0 {
		t.Fatalf("10 rigs x 3 meshes x 50 verts Update+Skin+Bounds+HitTest allocs = %v, want 0", skinAllocs)
	}

	// Verify DeformMeshInto allocates 0 when reusing dst.
	mesh := *sd.Skins["default"]["mesh_0"].Mesh
	bones := map[string]skeletal.BoneTransform{
		"torso": {ScaleX: 1, ScaleY: 1},
		"cape1": {Y: 20, Rotation: 0.2, ScaleX: 1, ScaleY: 1},
		"cape2": {Y: 40, Rotation: 0.4, ScaleX: 1, ScaleY: 1},
	}
	intoAllocs := testing.AllocsPerRun(50, func() {
		if _, err := skeletal.DeformMeshInto(scratch, mesh, bones, nil); err != nil {
			t.Fatal(err)
		}
	})
	if intoAllocs != 0 {
		t.Fatalf("DeformMeshInto allocs = %v, want 0", intoAllocs)
	}

	// Verify Draw adds 0 allocations beyond core.Drawing.DrawVertices itself (1 batched DrawVertices call per rig).
	d1 := core.NewDrawing(nil)
	d2 := core.NewDrawing(nil)
	rigs[0].Draw(d1)
	if len(d1.Ops) != 1 || d1.Ops[0].Kind != core.DrawVertices {
		t.Fatalf("expected 1 batched DrawVertices op for 3 consecutive meshes, got %d ops", len(d1.Ops))
	}
	// Cloned: d1.Reset reuses the drawing's vertex buffer that MeshVertices points into.
	sampleVerts := slices.Clone(d1.MeshVertices(&d1.Ops[0]))
	bareAllocs := testing.AllocsPerRun(50, func() {
		d1.Reset()
		for range rigs {
			d1.DrawVertices(atlas.Image, sampleVerts)
		}
	})
	drawAllocs := testing.AllocsPerRun(50, func() {
		d2.Reset()
		for _, r := range rigs {
			r.Update(16 * time.Millisecond)
			r.Draw(d2)
		}
	})
	if !(drawAllocs <= bareAllocs) {
		t.Fatalf("10 rigs Draw allocs = %v > bare DrawVertices allocs = %v", drawAllocs, bareAllocs)
	}
}

func BenchmarkSkeletonMeshSkinning10Rigs3Meshes50Verts(b *testing.B) {
	sd, atlas := makeBenchMeshRig(3)
	rigs := make([]*skeletal.Skeleton, 10)
	for i := range rigs {
		rigs[i] = skeletal.NewSkeleton(sd, atlas)
		_ = rigs[i].Play("sway", true)
	}
	scratch := make([]float32, 100)
	slotNames := []string{"mesh_0", "mesh_1", "mesh_2"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		for _, r := range rigs {
			r.Update(16 * time.Millisecond)
			for _, name := range slotNames {
				_, _, _ = r.DeformedMesh(name, scratch)
			}
		}
	}
}

func BenchmarkSkeletonMeshDraw10Rigs3Meshes50Verts(b *testing.B) {
	sd, atlas := makeBenchMeshRig(3)
	rigs := make([]*skeletal.Skeleton, 10)
	for i := range rigs {
		rigs[i] = skeletal.NewSkeleton(sd, atlas)
		_ = rigs[i].Play("sway", true)
	}
	d := core.NewDrawing(nil)
	// Warm up Drawing's internal op/image slices.
	for _, r := range rigs {
		r.Draw(d)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.Reset()
		for _, r := range rigs {
			r.Update(16 * time.Millisecond)
			r.Draw(d)
		}
	}
}
