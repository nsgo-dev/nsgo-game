package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildFurObject builds a version 4 scene holding one object o and returns its only fur.
func buildFurObject(t *testing.T, o sceneformat.ObjectDoc, models scenemodel.ModelResolver) *scenemodel.Fur {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: 4, Name: "Groom", Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{o}}}}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Furs) != 1 {
		t.Fatalf("Furs len = %d, want 1", len(built.Furs))
	}
	return built.Furs[0]
}

// strandEnds returns the root and tip of strand s.
func strandEnds(f *scenemodel.Fur, s int) (root, tip math3d.Vec3) {
	n := f.Strands.Segments + 1
	return f.Strands.Points[s*n], f.Strands.Points[s*n+f.Strands.Segments]
}

// maskAssets serves the PNG encoding of img at "mask.png".
func maskAssets(t *testing.T, img image.Image) *scenemodel.Assets {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return scenemodel.NewAssets(fstest.MapFS{"mask.png": {Data: buf.Bytes()}})
}

func TestFurCombLeansEveryStrandTowardTheComb(t *testing.T) {
	fur := sceneformat.FurDoc{Count: 4000, Seed: 3, Length: 0.1, Segments: 2}
	plain := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: &fur}, nil)
	combed := fur
	combed.Comb = sceneformat.FurComb{1, 0, 0}
	got := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: &combed}, nil)
	if got.Strands.Count() != plain.Strands.Count() {
		t.Fatalf("combed count = %d, want %d", got.Strands.Count(), plain.Strands.Count())
	}
	leaned := 0
	for s := range got.Strands.Count() {
		root, tip := strandEnds(got, s)
		plainRoot, plainTip := strandEnds(plain, s)
		if root != plainRoot {
			t.Fatalf("strand %d root moved from %v to %v", s, plainRoot, root)
		}
		n := got.Strands.Normals[s]
		if math.IsNaN(float64(n.X)) || math.IsNaN(float64(n.Y)) {
			t.Fatalf("strand %d normal = %v, want finite", s, n)
		}
		dx := tip.X - root.X
		if math.Abs(float64(n.X)) < 0.99 {
			// Off the X poles the comb has a tangential part, so the tip leans further toward +X than the uncombed strand.
			if !(dx > plainTip.X-plainRoot.X+1e-4) {
				t.Fatalf("strand %d (normal %v) tip dx = %v, uncombed %v: not leaned toward +X", s, n, dx, plainTip.X-plainRoot.X)
			}
			leaned++
		}
		if l := tip.Sub(root).Len(); !(math.Abs(float64(l-0.1)) <= 1e-4) {
			t.Fatalf("strand %d length = %v, want 0.1", s, l)
		}
	}
	if leaned < got.Strands.Count()*9/10 {
		t.Fatalf("only %d of %d strands lean toward +X", leaned, got.Strands.Count())
	}
	// On top of the sphere a unit comb tilts strands 45 degrees.
	for s := range got.Strands.Count() {
		if n := got.Strands.Normals[s]; n.Y > 0.999 {
			root, tip := strandEnds(got, s)
			d := tip.Sub(root).Norm()
			if !(math.Abs(float64(d.X-d.Y)) <= 0.05) {
				t.Fatalf("strand %d at the top leans %v, want 45 degrees toward +X", s, d)
			}
		}
	}
}

func TestFurTangentCombFollowsTheUVLayout(t *testing.T) {
	for _, tc := range []struct {
		comb sceneformat.FurComb
		want math3d.Vec3
	}{
		{sceneformat.FurComb{1, 0, 0}, math3d.Vec3{X: 1}},
		{sceneformat.FurComb{0, 1, 0}, math3d.Vec3{Z: 1}},
		{sceneformat.FurComb{0, -1, 0}, math3d.Vec3{Z: -1}},
	} {
		fur := &sceneformat.FurDoc{Count: 200, Seed: 1, Length: 0.1, Segments: 1, Comb: tc.comb, CombSpace: sceneformat.FurCombSpaceTangent}
		got := buildFurObject(t, sceneformat.ObjectDoc{ID: "grass", Mesh: sceneformat.MeshPlane, Fur: fur}, nil)
		want := tc.want.Add(math3d.Vec3{Y: 1}).Norm()
		for s := range got.Strands.Count() {
			root, tip := strandEnds(got, s)
			if d := tip.Sub(root).Norm(); !(d.Sub(want).Len() <= 1e-4) {
				t.Fatalf("comb %v strand %d grows along %v, want %v", tc.comb, s, d, want)
			}
		}
	}
}

func TestFurGravityBendsTowardSceneDown(t *testing.T) {
	fur := sceneformat.FurDoc{Count: 500, Seed: 9, Length: 0.2, Segments: 4}
	// The object is turned on its side, so its local -Y, which droop follows, points along the scene's +X.
	obj := sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, RotZ: math.Pi / 2}
	obj.Fur = &fur
	still := buildFurObject(t, obj, nil)
	hanging := fur
	hanging.Gravity = 0.5
	obj.Fur = &hanging
	got := buildFurObject(t, obj, nil)
	world := got.Node.WorldMatrix()
	for s := range got.Strands.Count() {
		_, tip := strandEnds(got, s)
		_, stillTip := strandEnds(still, s)
		d := world.TransformPoint(tip).Sub(world.TransformPoint(stillTip))
		if !(math.Abs(float64(d.X)) <= 1e-4) || !(math.Abs(float64(d.Z)) <= 1e-4) || !(math.Abs(float64(d.Y+0.1)) <= 1e-4) {
			t.Fatalf("strand %d tip moved by %v in the scene, want (0, -0.1, 0)", s, d)
		}
	}
}

func TestFurDensityMapGrowsNoStrandsOnItsBlackHalf(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 64, 4))
	for y := range 4 {
		for x := 32; x < 64; x++ {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	fur := &sceneformat.FurDoc{Count: 4000, Seed: 5, Length: 0.05, DensityMap: sceneformat.FurMaskDoc{Image: "mask.png"}}
	got := buildFurObject(t, sceneformat.ObjectDoc{ID: "pelt", Mesh: sceneformat.MeshPlane, Fur: fur}, maskAssets(t, img))
	// U runs along +X on the plane, so the black half is X < 0; bilinear filtering blends the half-texel next to each edge, where U wraps too.
	const edge = 1.0 / 64
	right := 0
	for s := range got.Strands.Count() {
		root, _ := strandEnds(got, s)
		if !(root.X <= -0.5+edge) && !(root.X >= -edge) {
			t.Fatalf("strand %d grows at %v on the black half", s, root)
		}
		if root.X > edge {
			right++
		}
	}
	if right < 1800 || got.Strands.Count() > 2200 {
		t.Fatalf("kept %d strands, %d on the white half; want about half of 4000, all on the white half", got.Strands.Count(), right)
	}
}

func TestFurLengthMapScalesStrandLength(t *testing.T) {
	img := image.NewGray16(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetGray16(x, y, color.Gray16{Y: 0x4000})
		}
	}
	want := float32(0x4000) / 0xffff
	fur := &sceneformat.FurDoc{Count: 300, Seed: 2, Length: 0.2, LengthMap: sceneformat.FurMaskDoc{Image: "mask.png", Channel: "g"}}
	got := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: fur}, maskAssets(t, img))
	if got.Strands.Count() != 300 {
		t.Fatalf("count = %d, want 300", got.Strands.Count())
	}
	for s := range got.Strands.Count() {
		root, tip := strandEnds(got, s)
		if l := tip.Sub(root).Len(); !(math.Abs(float64(l-0.2*want)) <= 1e-5) {
			t.Fatalf("strand %d length = %v, want %v", s, l, 0.2*want)
		}
	}
}

func TestFurMaskImageNeedsAnImageResolver(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{{
		ID: "ball", Mesh: sceneformat.MeshSphere,
		Fur: &sceneformat.FurDoc{Count: 10, Length: 0.1, DensityMap: sceneformat.FurMaskDoc{Image: "mask.png"}},
	}}}}}
	want := []string{"layers", "0", "objects", "0", "fur", "densityMap", "image"}
	for name, models := range map[string]scenemodel.ModelResolver{
		"no ImageResolver": nil,
		"missing image":    scenemodel.NewAssets(fstest.MapFS{}),
	} {
		_, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !slices.Equal(fe.Path, want) {
			t.Fatalf("%s: Build error = %v, want a FieldError at %v", name, err, want)
		}
	}
}

func TestFurClumpGathersTipsIntoTufts(t *testing.T) {
	fur := &sceneformat.FurDoc{Count: 2000, Seed: 4, Length: 0.1, Segments: 3, Clump: sceneformat.FurClumpDoc{Count: 6, Strength: 1}}
	got := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: fur}, nil)
	var guides [6]math3d.Vec3
	for g := range guides {
		_, guides[g] = strandEnds(got, g)
	}
	for s := range got.Strands.Count() {
		root, tip := strandEnds(got, s)
		nearest, best := -1, float32(math.Inf(1))
		for g := range guides {
			gRoot, _ := strandEnds(got, g)
			if d := root.Sub(gRoot).LenSq(); d < best {
				nearest, best = g, d
			}
		}
		if d := tip.Sub(guides[nearest]).Len(); !(d <= 1e-5) {
			t.Fatalf("strand %d tip %v is %v from its guide %d's tip %v, want joined at strength 1", s, tip, d, nearest, guides[nearest])
		}
	}

	half := *fur
	half.Clump.Strength = 0.5
	loose := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: &half}, nil)
	free := *fur
	free.Clump = sceneformat.FurClumpDoc{}
	unclumped := buildFurObject(t, sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: &free}, nil)
	for s := 6; s < loose.Strands.Count(); s++ {
		root, tip := strandEnds(loose, s)
		freeRoot, freeTip := strandEnds(unclumped, s)
		_, joined := strandEnds(got, s)
		if root != freeRoot {
			t.Fatalf("strand %d root moved from %v to %v", s, freeRoot, root)
		}
		mid := freeTip.Add(joined).Scale(0.5)
		if !(tip.Sub(mid).Len() <= 1e-5) {
			t.Fatalf("strand %d tip at strength 0.5 = %v, want halfway %v", s, tip, mid)
		}
	}
}

func TestFurGroomingIsDeterministic(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 17), G: uint8(255 - y*13), A: 255})
		}
	}
	assets := maskAssets(t, img)
	for _, tc := range []struct {
		name string
		fur  sceneformat.FurDoc
		// want is the SHA-256 of the strands, which must be the same on amd64 and arm64. The object is not rotated, since an Euler rotation's quaternion is not computed FMA-free.
		want string
	}{
		{"object comb, gravity and clumps", sceneformat.FurDoc{
			Count: 3000, Seed: 11, Length: 0.12, NormalJitter: 0.3, Droop: 0.2,
			Comb: sceneformat.FurComb{0.3, 0, -0.6}, Gravity: 0.4,
			Clump: sceneformat.FurClumpDoc{Count: 40, Strength: 0.7},
		}, "0e60b1658b960f5aac9ea1fcb7d43a3f82402d4680291539bc1a6ed1006405e6"},
		{"tangent comb and image masks", sceneformat.FurDoc{
			Count: 3000, Seed: 12, Length: 0.1, NormalJitter: 0.2,
			Comb: sceneformat.FurComb{0.8, -0.4, 0}, CombSpace: sceneformat.FurCombSpaceTangent,
			DensityMap: sceneformat.FurMaskDoc{Image: "mask.png", Channel: "r"},
			LengthMap:  sceneformat.FurMaskDoc{Image: "mask.png", Channel: "g"},
		}, "25736c6e8eb6e3e0b38ce77de6bbdacc14ef66378bcb30f0d398b32d159015ea"},
	} {
		obj := sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, ScaleX: sceneformat.Float32(1.5), Fur: &tc.fur}
		h1 := hashStrands(buildFurObject(t, obj, assets).Strands)
		h2 := hashStrands(buildFurObject(t, obj, assets).Strands)
		if h1 != h2 {
			t.Fatalf("%s: identical groomed builds produced different hashes: %s vs %s", tc.name, h1, h2)
		}
		if h1 != tc.want {
			t.Errorf("%s: groomed fur hash = %s, want %s", tc.name, h1, tc.want)
		}
	}
}

// furVisibilityScene is a version 4 scene with a camera dist meters in front of a furred sphere whose strands stop drawing at 5 m while the sphere keeps drawing to 50 m.
func furVisibilityScene(dist float32) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{Version: 4, Name: "FurLOD", Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
		{ID: "cam", PosZ: dist, Camera: &sceneformat.Camera3DDoc{Current: true, FOV: sceneformat.Float32(45)}},
		{
			ID: "ball", Mesh: sceneformat.MeshSphere,
			VisibilityRange: &sceneformat.VisibilityRangeDoc{End: 50},
			Fur: &sceneformat.FurDoc{
				Count: 500, Seed: 7, Length: 0.1,
				VisibilityRange: sceneformat.VisibilityRangeDoc{End: 5},
			},
		},
	}}}}
}

func TestFurVisibilityRangeCullsStrandsButNotTheMesh(t *testing.T) {
	for _, tc := range []struct {
		dist        float32
		wantStrands int
	}{
		{3, 500},
		{12, 0},
	} {
		built, err := scenemodel.Build(furVisibilityScene(tc.dist), scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		f := built.Furs[0]
		if f.VisibilityRange.End != 5 {
			t.Fatalf("fur VisibilityRange = %+v, want its own end 5", f.VisibilityRange)
		}
		for _, d := range built.Drawables {
			if d.Object == "ball" && d.VisibilityRange.End != 50 {
				t.Fatalf("ball drawable VisibilityRange = %+v, want the object's end 50", d.VisibilityRange)
			}
		}
		cam, ok := built.ActiveCamera(1)
		if !ok {
			t.Fatal("missing active camera")
		}
		_, stats := renderBuiltWithCam(t, built, cam, nil, 64, 64)
		if stats.Strands != tc.wantStrands {
			t.Fatalf("camera at %v m drew %d strands, want %d", tc.dist, stats.Strands, tc.wantStrands)
		}
		if stats.OpaqueDraws == 0 {
			t.Fatalf("camera at %v m drew no opaque mesh; the sphere must keep drawing", tc.dist)
		}
	}

	// Without a range of its own the fur takes the object's.
	doc := furVisibilityScene(3)
	doc.Layers[0].Objects[1].Fur.VisibilityRange = sceneformat.VisibilityRangeDoc{}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := built.Furs[0].VisibilityRange; got.End != 50 {
		t.Fatalf("fur without its own range has %+v, want the object's end 50", got)
	}
}
