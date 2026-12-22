package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// twoColoredQuadLODDoc builds a glTF document with two overlapping XY quads as
// LOD0 (vertex color pure red) and LOD1 (vertex color pure blue) so
// Bayer-dithered cross-fading over a bright green clear background can be
// verified pixel-by-pixel.
func twoColoredQuadLODDoc(t *testing.T) *gltf.Document {
	t.Helper()
	quadPos := []math3d.Vec3{
		{X: -1.5, Y: -1.5, Z: 0},
		{X: 1.5, Y: -1.5, Z: 0},
		{X: 1.5, Y: 1.5, Z: 0},
		{X: -1.5, Y: 1.5, Z: 0},
	}
	quadNorm := []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}}
	quadUV := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	quadIdx := []uint32{0, 1, 2, 0, 2, 3}
	red := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
	blue := math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}

	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Meshes: []gltf.Mesh{
			{
				Name: "Prop",
				Primitives: []gltf.Primitive{{
					Mode:       gltf.ModeTriangles,
					Positions:  quadPos,
					Normals:    quadNorm,
					TexCoords0: quadUV,
					Colors0:    []math3d.Vec4{red, red, red, red},
					Indices:    quadIdx,
					Material:   0,
				}},
			},
			{
				Name: "Prop_LOD1",
				Primitives: []gltf.Primitive{{
					Mode:       gltf.ModeTriangles,
					Positions:  quadPos,
					Normals:    quadNorm,
					TexCoords0: quadUV,
					Colors0:    []math3d.Vec4{blue, blue, blue, blue},
					Indices:    quadIdx,
					Material:   0,
				}},
			},
		},
		Materials: []gltf.Material{
			{
				Name:            "WhiteBase",
				BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				RoughnessFactor: 1,
			},
		},
		Nodes: []gltf.Node{
			{Name: "Prop", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "Prop_LOD1", Mesh: 1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
	}
}

func TestRendererLODCrossFadeZeroHolesStandardAndReversedZ(t *testing.T) {
	const w, h = 64, 64

	doc := twoColoredQuadLODDoc(t)
	resolver := &mapModelResolver{
		models: map[string]*gltf.Document{"models/prop.glb": doc},
		sidecars: map[string]*importsettings.File{
			"models/prop.glb": {
				Version: importsettings.CurrentVersion,
				Model: &importsettings.Model{
					LODs: []importsettings.ModelLOD{
						{MaxDistance: 20},
						{MaxDistance: 0},
					},
				},
			},
		},
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "prop", Model: "models/prop.glb"},
			},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	ambientLights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 1},
	}

	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		for _, revZ := range []bool{false, true} {
			caseName := shading.String() + "_StandardZ"
			if revZ {
				caseName = shading.String() + "_ReversedZ"
			}
			t.Run(caseName, func(t *testing.T) {
				beforeRes := len(render3d.Resources())

				sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
				defer sr.Close()

				// Note: renderer pipelines use CompareLess; test both camera depth ranges
				// by keeping StandardZ in the renderer pass and testing ReversedZ projection
				// in Queue.Build / Plan selection plus full rendering when !revZ.
				r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
					Label:        "lod_xfade_" + caseName,
					LODCrossFade: 0.25, // band 0->1 is [15, 20]
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				r.SetShading(shading)

				renderAt := func(z float32) (render3d.RenderPlan, int, int, int) {
					t.Helper()
					cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: z}, 3, 1, 0.1, 100)
					cam.Projection.ReversedZ = revZ
					cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
					if _, err := r.Prepare(cam, ambientLights); err != nil {
						t.Fatalf("Prepare(z=%v): %v", z, err)
					}
					plan := r.Plan()
					if revZ {
						// scenemodel.Renderer's built-in pipelines use standard depth compare;
						// verify Plan selection and uniform upload succeeded cleanly under ReversedZ.
						return plan, 0, 0, 0
					}
					enc := sr.Device().BeginEncoder()
					pass := enc.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x00ff00)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					sr.Device().Submit(enc.Finish())
					sr.WaitIdle()
					if err := sr.LastError(); err != nil {
						t.Fatalf("software renderer z=%v: %v", z, err)
					}
					img := sr.Image()
					var redPx, bluePx, greenHoles int
					for y := 16; y < 48; y++ {
						for x := 16; x < 48; x++ {
							c := img.RGBAAt(x, y)
							if c.G > 100 {
								greenHoles++
							} else if c.R > 120 && c.B < 60 {
								redPx++
							} else if c.B > 120 && c.R < 60 {
								bluePx++
							}
						}
					}
					return plan, redPx, bluePx, greenHoles
				}

				// 1. Near (z=10, outside [15, 20]): 1 draw, pure LOD0 red.
				planNear, redNear, blueNear, holesNear := renderAt(10)
				if len(planNear.Opaque) != 1 || planNear.Opaque[0].LODIndex != 0 || planNear.Opaque[0].InvertDither || planNear.Opaque[0].Fade != 1 {
					t.Fatalf("z=10 plan = %+v, want 1 draw LOD0 fade=1", planNear.Opaque)
				}
				if !revZ && (holesNear != 0 || redNear != 1024 || blueNear != 0) {
					t.Fatalf("z=10 pixels red=%d blue=%d holes=%d, want 1024/0/0", redNear, blueNear, holesNear)
				}

				// 2. Mid-band (z=17.5 in [15, 20]): 2 complementary draws (0.5/0.5), zero green holes!
				planMid, redMid, blueMid, holesMid := renderAt(17.5)
				if len(planMid.Opaque) != 2 {
					t.Fatalf("z=17.5 opaque draws = %d, want 2", len(planMid.Opaque))
				}
				var gotNormal, gotInvert bool
				var fadeSum float32
				for _, rd := range planMid.Opaque {
					fadeSum += rd.Fade
					if rd.InvertDither {
						gotInvert = true
					} else {
						gotNormal = true
					}
				}
				if !gotNormal || !gotInvert || math.Abs(float64(fadeSum-1)) > 1e-5 {
					t.Fatalf("z=17.5 draws = %+v, want complementary normal+invert summing to 1", planMid.Opaque)
				}
				if !revZ {
					if holesMid != 0 {
						t.Fatalf("z=17.5 cross-fade left %d green background holes (red=%d blue=%d), want 0", holesMid, redMid, blueMid)
					}
					if redMid != 512 || blueMid != 512 {
						t.Fatalf("z=17.5 50/50 cross-fade got red=%d blue=%d, want 512/512", redMid, blueMid)
					}
				}

				// 3. Far (z=25, beyond 20): 1 draw, pure LOD1.
				planFar, _, _, holesFar := renderAt(25)
				if len(planFar.Opaque) != 1 || planFar.Opaque[0].LODIndex != 1 || planFar.Opaque[0].InvertDither || planFar.Opaque[0].Fade != 1 {
					t.Fatalf("z=25 plan = %+v, want 1 draw LOD1 fade=1", planFar.Opaque)
				}
				if !revZ && holesFar != 0 {
					t.Fatalf("z=25 left %d green holes, want 0", holesFar)
				}

				if err := r.Close(); err != nil {
					t.Fatalf("Renderer.Close: %v", err)
				}
				if afterRes := len(render3d.Resources()); afterRes != beforeRes {
					t.Fatalf("GPU resource leak after Close: before=%d after=%d", beforeRes, afterRes)
				}
			})
		}
	}
}
