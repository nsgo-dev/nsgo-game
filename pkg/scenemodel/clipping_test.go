package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const clipBgHex = 0x0c121a

var clipBgRGBA = color.RGBA{R: 0x0c, G: 0x12, B: 0x1a, A: 255}

func clipPassDesc() gpu.RenderPassDesc {
	return gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(clipBgHex),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	}
}

func clipIsBg(c color.RGBA) bool {
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	return diff(c.R, clipBgRGBA.R) <= 3 && diff(c.G, clipBgRGBA.G) <= 3 && diff(c.B, clipBgRGBA.B) <= 3
}

func clipBoxMesh(w, h, d float32) render3d.Mesh {
	hx, hy, hz := w*0.5, h*0.5, d*0.5
	type face struct {
		n math3d.Vec3
		p [4]math3d.Vec3
	}
	faces := []face{
		{math3d.Vec3{Z: 1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: hz}}},
		{math3d.Vec3{Z: -1}, [4]math3d.Vec3{{X: hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: -hz}}},
		{math3d.Vec3{Y: 1}, [4]math3d.Vec3{{X: -hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz}}},
		{math3d.Vec3{Y: -1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: hz}, {X: -hx, Y: -hy, Z: hz}}},
		{math3d.Vec3{X: 1}, [4]math3d.Vec3{{X: hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: hz}}},
		{math3d.Vec3{X: -1}, [4]math3d.Vec3{{X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: hz}, {X: -hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: -hz}}},
	}
	var m render3d.Mesh
	for _, f := range faces {
		base := uint32(len(m.Positions))
		m.Positions = append(m.Positions, f.p[:]...)
		m.Normals = append(m.Normals, f.n, f.n, f.n, f.n)
		m.UVs = append(m.UVs, math3d.Vec2{X: 0, Y: 1}, math3d.Vec2{X: 1, Y: 1}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 0, Y: 0})
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	return m
}

func buildSingleBoxScene(mat scenemodel.Material) (*scene3d.Scene, *scenemodel.Built) {
	sc := scene3d.NewScene()
	n := scene3d.NewNode("box")
	_ = sc.Root().AddChild(n)
	n.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 0.1}})
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Object: "box",
			Node:   n,
			Parts: []scenemodel.Part{{
				Mesh:     clipBoxMesh(2, 2, 0.2),
				Material: mat,
			}},
		}},
	}
	return sc, built
}

func renderClipFrame(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera, lights render3d.LightRig) *image.RGBA {
	t.Helper()
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, clipPassDesc())
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	src := sr.Image()
	cp := image.NewRGBA(src.Bounds())
	copy(cp.Pix, src.Pix)
	return cp
}

func TestRendererClipPlanesAPIGuardsAndSanitization(t *testing.T) {
	var nilR *scenemodel.Renderer
	nilR.SetClipPlanes(render3d.ClipPlanes{Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}}})
	if got := nilR.ClipPlanes(); len(got.Planes) != 0 {
		t.Fatalf("nil Renderer.ClipPlanes() = %+v, want empty", got)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	_, built := buildSingleBoxScene(scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 0.5})
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "clip.api"})
	if err != nil {
		t.Fatal(err)
	}

	r.SetClipPlanes(render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{
			{},
			{Normal: math3d.Vec3{X: float32(math.NaN())}},
			{Normal: math3d.Vec3{X: 2}, Distance: 0.5},
		},
		Intersection: true,
		ClipShadows:  true,
	})
	got := r.ClipPlanes()
	if len(got.Planes) != 1 || math.Abs(float64(got.Planes[0].Normal.X-1)) > 1e-6 || !got.Intersection || !got.ClipShadows {
		t.Fatalf("sanitized ClipPlanes() = %+v", got)
	}
	// Mutating returned slice must not affect renderer state.
	got.Planes[0].Normal.X = 42
	if r.ClipPlanes().Planes[0].Normal.X != 1 {
		t.Fatalf("ClipPlanes() did not return defensive clone")
	}

	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	// Post-close guards.
	r.SetClipPlanes(render3d.ClipPlanes{Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: 1}}}})
	if len(r.ClipPlanes().Planes) != 0 {
		t.Fatalf("closed Renderer.ClipPlanes() not empty")
	}
}

func TestRendererClipPlanesUnionAndIntersectionModes(t *testing.T) {
	const size = 40
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.4, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2},
		},
	}

	union := render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{
			{Normal: math3d.Vec3{X: 1}}, // discard x < 0
			{Normal: math3d.Vec3{Y: 1}}, // discard y < 0
		},
		Intersection: false,
	}
	inter := render3d.ClipPlanes{
		Planes:       union.Planes,
		Intersection: true,
	}

	cases := []struct {
		name    string
		mat     scenemodel.Material
		shading scenemodel.Shading
	}{
		{
			name: "PBR",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.9, Y: 0.25, Z: 0.2, W: 1},
				Roughness:   0.5,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingLit,
		},
		{
			name: "Unlit",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.2, Y: 0.85, Z: 0.3, W: 1},
				Unlit:       true,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingLit,
		},
		{
			name: "Toon",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.95, Y: 0.8, Z: 0.2, W: 1},
				Shading:     scenemodel.MaterialToon,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingLit,
		},
		{
			name: "Transmissive",
			mat: scenemodel.Material{
				BaseColor:    math3d.Vec4{X: 0.2, Y: 0.7, Z: 0.95, W: 1},
				Emissive:     math3d.Vec3{X: 0.35, Y: 0.6, Z: 0.9},
				Roughness:    0.15,
				Transmission: 0.7,
				IOR:          1.5,
				DoubleSided:  true,
			},
			shading: scenemodel.ShadingLit,
		},
		{
			name: "AuxNormal",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1},
				Roughness:   0.5,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingNormal,
		},
		{
			name: "AuxDepth",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1},
				Roughness:   0.5,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingDepth,
		},
		{
			name: "AuxObjectID",
			mat: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1},
				Roughness:   0.5,
				DoubleSided: true,
			},
			shading: scenemodel.ShadingObjectID,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			_, built := buildSingleBoxScene(tc.mat)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "clip." + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			r.SetShading(tc.shading)

			quads := func(img *image.RGBA) (tl, tr, bl, br color.RGBA) {
				return img.RGBAAt(size/3, size/3),
					img.RGBAAt(2*size/3, size/3),
					img.RGBAAt(size/3, 2*size/3),
					img.RGBAAt(2*size/3, 2*size/3)
			}

			// Union: only top-right (x > 0, y > 0) survives.
			r.SetClipPlanes(union)
			img := renderClipFrame(t, sr, r, cam, lights)
			tl, tr, bl, br := quads(img)
			if !clipIsBg(tl) || clipIsBg(tr) || !clipIsBg(bl) || !clipIsBg(br) {
				t.Fatalf("union quadrants (tl=%v tr=%v bl=%v br=%v), want only tr drawn (bg=%v)", tl, tr, bl, br, clipBgRGBA)
			}

			// Intersection: only bottom-left (x < 0 AND y < 0) is discarded.
			r.SetClipPlanes(inter)
			img = renderClipFrame(t, sr, r, cam, lights)
			tl, tr, bl, br = quads(img)
			if clipIsBg(tl) || clipIsBg(tr) || !clipIsBg(bl) || clipIsBg(br) {
				t.Fatalf("intersection quadrants (tl=%v tr=%v bl=%v br=%v), want only bl clipped (bg=%v)", tl, tr, bl, br, clipBgRGBA)
			}

			// Clear planes: all four quadrants drawn again.
			r.SetClipPlanes(render3d.ClipPlanes{})
			img = renderClipFrame(t, sr, r, cam, lights)
			tl, tr, bl, br = quads(img)
			if clipIsBg(tl) || clipIsBg(tr) || clipIsBg(bl) || clipIsBg(br) {
				t.Fatalf("cleared quadrants (tl=%v tr=%v bl=%v br=%v), want all drawn (bg=%v)", tl, tr, bl, br, clipBgRGBA)
			}
		})
	}
}

func TestRendererClipPlanesGlobalAndPerMaterial(t *testing.T) {
	const w, h = 64, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)

	sc := scene3d.NewScene()
	leftNode := scene3d.NewNode("left")
	_ = sc.Root().AddChild(leftNode)
	leftNode.SetPosition(math3d.Vec3{X: -1.2})
	leftNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.8, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 0.8, Y: 1, Z: 0.1}})

	rightNode := scene3d.NewNode("right")
	_ = sc.Root().AddChild(rightNode)
	rightNode.SetPosition(math3d.Vec3{X: 1.2})
	rightNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -0.8, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 0.8, Y: 1, Z: 0.1}})

	// Local clip plane on the right box only: discard y < 0 (bottom half).
	localClip := &render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: 1}}},
	}

	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{
				Object: "left",
				Node:   leftNode,
				Parts: []scenemodel.Part{{
					Mesh: clipBoxMesh(1.6, 2, 0.2),
					Material: scenemodel.Material{
						BaseColor: math3d.Vec4{X: 0.9, Y: 0.25, Z: 0.25, W: 1},
						Unlit:     true,
					},
				}},
			},
			{
				Object: "right",
				Node:   rightNode,
				Parts: []scenemodel.Part{{
					Mesh: clipBoxMesh(1.6, 2, 0.2),
					Material: scenemodel.Material{
						BaseColor:  math3d.Vec4{X: 0.25, Y: 0.85, Z: 0.35, W: 1},
						Unlit:      true,
						ClipPlanes: localClip,
					},
				}},
			},
		},
	}

	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "clip.global_local"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.4, 2, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{}

	// 1. Only local clip active: left box intact (top & bottom drawn), right box top drawn & bottom clipped.
	img := renderClipFrame(t, sr, r, cam, lights)
	leftTop, leftBot := img.RGBAAt(w/4, h/3), img.RGBAAt(w/4, 2*h/3)
	rightTop, rightBot := img.RGBAAt(3*w/4, h/3), img.RGBAAt(3*w/4, 2*h/3)
	if clipIsBg(leftTop) || clipIsBg(leftBot) {
		t.Fatalf("left box unexpectedly clipped by right local plane: top=%v bot=%v", leftTop, leftBot)
	}
	if clipIsBg(rightTop) || !clipIsBg(rightBot) {
		t.Fatalf("right box local clip failed: top=%v bot=%v", rightTop, rightBot)
	}

	// 2. Add global clip plane discarding x < 0 (entire left box clipped) while right box STILL honors its local y >= 0 clip.
	r.SetClipPlanes(render3d.ClipPlanes{
		Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}},
	})
	img = renderClipFrame(t, sr, r, cam, lights)
	leftTop, leftBot = img.RGBAAt(w/4, h/3), img.RGBAAt(w/4, 2*h/3)
	rightTop, rightBot = img.RGBAAt(3*w/4, h/3), img.RGBAAt(3*w/4, 2*h/3)
	if !clipIsBg(leftTop) || !clipIsBg(leftBot) {
		t.Fatalf("global clip failed to clip left box: top=%v bot=%v", leftTop, leftBot)
	}
	if clipIsBg(rightTop) || !clipIsBg(rightBot) {
		t.Fatalf("combined global+local clip failed on right box: top=%v bot=%v", rightTop, rightBot)
	}
}

func TestRendererClipPlanesShadowClipping(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)

	sc := scene3d.NewScene()
	floorNode := scene3d.NewNode("floor")
	_ = sc.Root().AddChild(floorNode)
	floorNode.SetPosition(math3d.Vec3{Y: -0.1})
	floorNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -4, Y: -0.1, Z: -4}, Max: math3d.Vec3{X: 4, Y: 0.1, Z: 4}})

	// Wide occluder slab hovering above the floor at y = 2.0 (x in [-2, 2], z in [-2, 2]).
	casterNode := scene3d.NewNode("caster")
	_ = sc.Root().AddChild(casterNode)
	casterNode.SetPosition(math3d.Vec3{Y: 2.0})
	casterNode.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -2, Y: -0.1, Z: -2}, Max: math3d.Vec3{X: 2, Y: 0.1, Z: 2}})

	sunNode := scene3d.NewNode("sun")
	_ = sc.Root().AddChild(sunNode)
	// Rotate forward -Z to point straight down -Y.
	sunNode.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -math.Pi/2))
	sunIntensity := float32(3.0)

	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{
				Object: "floor",
				Node:   floorNode,
				Parts: []scenemodel.Part{{
					Mesh: clipBoxMesh(8, 0.2, 8),
					Material: scenemodel.Material{
						BaseColor: math3d.Vec4{X: 0.9, Y: 0.9, Z: 0.9, W: 1},
						Roughness: 0.9,
					},
				}},
			},
			{
				Object: "caster",
				Node:   casterNode,
				Parts: []scenemodel.Part{{
					Mesh: clipBoxMesh(4, 0.2, 4),
					Material: scenemodel.Material{
						BaseColor:   math3d.Vec4{X: 0.2, Y: 0.2, Z: 0.8, W: 1},
						Roughness:   0.8,
						DoubleSided: true,
					},
				}},
			},
		},
		Lights: []*scenemodel.Light{{
			Node:   sunNode,
			Object: "sun",
			Doc: sceneformat.LightDoc{
				Kind:      sceneformat.LightDirectional,
				Color:     "#ffffff",
				Intensity: &sunIntensity,
				Shadows:   true,
			},
		}},
		Environment: scenemodel.Environment{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1.0},
			ToneMap: render3d.ToneMapOptions{Exposure: 1},
		},
	}

	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:            "clip.shadow",
		ShadowResolution: 128,
		DisableProbes:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	// Camera sits under the caster height (y = 1.0) looking slightly downward at the floor (y = 0)
	// so the floor directly beneath both halves of the caster (x = -1 and x = +1) is clearly visible.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.2, Z: 4.5}, math3d.DegToRad(50), 1, 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	renderShadowScene := func() *image.RGBA {
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordScene(enc, clipPassDesc())
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		src := sr.Image()
		cp := image.NewRGBA(src.Bounds())
		copy(cp.Pix, src.Pix)
		return cp
	}

	// Slice away x < 0 on the caster ONLY via per-material clipping planes (so the floor at x < 0 stays intact!).
	casterMat := &built.Drawables[1].Parts[0].Material

	// 1. ClipShadows: false -> sliced-off half (x < 0) STILL casts a shadow on the left side of the floor!
	casterMat.ClipPlanes = &render3d.ClipPlanes{
		Planes:      []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}},
		ClipShadows: false,
	}
	imgFullShadow := renderShadowScene()
	leftShadowed := imgFullShadow.RGBAAt(size/3, 3*size/5)
	rightShadowed := imgFullShadow.RGBAAt(2*size/3, 3*size/5)

	// 2. ClipShadows: true -> sliced-off half (x < 0) stops casting a shadow, so left side of the floor is lit!
	casterMat.ClipPlanes = &render3d.ClipPlanes{
		Planes:      []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}},
		ClipShadows: true,
	}
	imgClippedShadow := renderShadowScene()
	leftLit := imgClippedShadow.RGBAAt(size/3, 3*size/5)
	rightStillShadowed := imgClippedShadow.RGBAAt(2*size/3, 3*size/5)

	if int(leftLit.R)-int(leftShadowed.R) < 40 {
		t.Fatalf("expected ClipShadows:true to illuminate floor under clipped half: ClipShadows=false left=%v, ClipShadows=true left=%v", leftShadowed, leftLit)
	}
	if int(leftLit.R)-int(rightStillShadowed.R) < 40 {
		t.Fatalf("expected unclipped right half to remain shadowed: left=%v right=%v", leftLit, rightStillShadowed)
	}
	if math.Abs(float64(int(rightStillShadowed.R)-int(rightShadowed.R))) > 12 {
		t.Fatalf("unclipped right half shadow changed unexpectedly: false=%v true=%v", rightShadowed, rightStillShadowed)
	}

	// 3. Global clipping plane discarding y > 1.5 (clips the entire caster at y = 2.0 while keeping floor at y = 0).
	casterMat.ClipPlanes = nil
	r.SetClipPlanes(render3d.ClipPlanes{
		Planes:      []render3d.ClipPlane{{Normal: math3d.Vec3{Y: -1}, Distance: 1.5}},
		ClipShadows: false,
	})
	imgGlobalFull := renderShadowScene()
	gCenterShadowed := imgGlobalFull.RGBAAt(size/2, 3*size/5)

	r.SetClipPlanes(render3d.ClipPlanes{
		Planes:      []render3d.ClipPlane{{Normal: math3d.Vec3{Y: -1}, Distance: 1.5}},
		ClipShadows: true,
	})
	imgGlobalClipped := renderShadowScene()
	gCenterLit := imgGlobalClipped.RGBAAt(size/2, 3*size/5)
	if int(gCenterLit.R)-int(gCenterShadowed.R) < 40 {
		t.Fatalf("expected global ClipShadows:true to illuminate floor under clipped caster: false=%v true=%v", gCenterShadowed, gCenterLit)
	}
}

func TestRendererClipPlanesDynamicAddRemoveBeginFrameAndNoLeaks(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	before := render3d.ResourceSummary()

	sc := scene3d.NewScene()
	built := &scenemodel.Built{}
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "clip.dynamic"})
	if err != nil {
		t.Fatal(err)
	}
	r.SetClipPlanes(render3d.ClipPlanes{
		Planes:      []render3d.ClipPlane{{Normal: math3d.Vec3{X: 1}}},
		ClipShadows: true,
	})

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Intensity: 1},
	}

	for frame := range 4 {
		n := scene3d.NewNode("dyn")
		_ = sc.Root().AddChild(n)
		n.SetLocalBounds(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -0.1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 0.1}})
		h, err := r.Add(&scenemodel.Built{
			Drawables: []*scenemodel.Drawable{{
				Object: "dyn",
				Node:   n,
				Parts: []scenemodel.Part{{
					Mesh: clipBoxMesh(2, 2, 0.2),
					Material: scenemodel.Material{
						BaseColor: math3d.Vec4{X: 0.8, Y: 0.4, Z: 0.2, W: 1},
						Roughness: 0.5,
						ClipPlanes: &render3d.ClipPlanes{
							Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: 1}}},
						},
					},
				}},
			}},
		})
		if err != nil {
			t.Fatalf("frame %d Add: %v", frame, err)
		}
		_ = renderClipFrame(t, sr, r, cam, lights)
		r.Remove(h)
		sc.Root().RemoveChild(n)
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if after := render3d.ResourceSummary(); after != before {
		t.Fatalf("GPU resource leak after Close: before=%+v after=%+v", before, after)
	}
}
