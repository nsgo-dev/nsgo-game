package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// twistSin and twistCos turn a tangent 30 degrees about the quad's +Z normal.
var (
	twistSin = float32(math.Sin(math.Pi / 6))
	twistCos = float32(math.Cos(math.Pi / 6))
)

// tangentMorphDoc returns a glTF quad facing +Z with TANGENT +X and one morph target, "twist", whose TANGENT deltas turn every tangent 30 degrees about the normal, so it shades differently only through a normal map. base replaces the base TANGENT and deltas the target's TANGENT deltas when not nil; normalMapped gives the quad a normal map tilted toward the tangent, and skinned binds it to one joint at the origin.
func tangentMorphDoc(t *testing.T, base []math3d.Vec4, deltas []math3d.Vec3, normalMapped, skinned bool) *gltf.Document {
	t.Helper()
	pos := []math3d.Vec3{{X: -0.6, Y: -0.6}, {X: 0.6, Y: -0.6}, {X: 0.6, Y: 0.6}, {X: -0.6, Y: 0.6}}
	nrm := []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}}
	uv := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	if base == nil {
		base = []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}}
	}
	if deltas == nil {
		d := math3d.Vec3{X: twistCos - 1, Y: twistSin}
		deltas = []math3d.Vec3{d, d, d, d}
	}
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Material:   -1,
		Positions:  pos,
		Normals:    nrm,
		Tangents:   base,
		TexCoords0: uv,
		Indices:    []uint32{0, 1, 2, 0, 2, 3},
		Targets:    []gltf.MorphTarget{{Tangents: deltas}},
	}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "Face", Mesh: 0, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{Name: "FaceMesh", Extras: json.RawMessage(`{"targetNames":["twist"]}`)}},
	}
	if normalMapped {
		// Every texel tilts the normal 45 degrees toward the tangent, so the tangent decides where the shaded normal points.
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 218, 128, 218, 255
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		doc.Buffers = []gltf.Buffer{{ByteLength: buf.Len(), Data: buf.Bytes()}}
		doc.BufferViews = []gltf.BufferView{{Buffer: 0, ByteLength: buf.Len()}}
		doc.Images = []gltf.Image{{MimeType: "image/png", BufferView: 0}}
		doc.Textures = []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1}}
		doc.Materials = []gltf.Material{{
			Name:            "Skin",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor: 0.6,
			NormalTexture:   &gltf.TextureRef{TextureIndex: 0, Scale: 1},
		}}
		prim.Material = 0
	}
	if skinned {
		prim.Joints0 = [][4]uint16{{}, {}, {}, {}}
		prim.Weights0 = []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}}
		doc.Nodes[0].Skin = 0
		doc.Nodes = append(doc.Nodes, gltf.Node{Name: "Joint", Mesh: -1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()})
		doc.Scenes[0].Roots = append(doc.Scenes[0].Roots, 1)
		doc.Skins = []gltf.Skin{{Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}}
	}
	doc.Meshes[0].Primitives = []gltf.Primitive{prim}
	return doc
}

// buildTangentMorph builds doc as the model of one object with the twist target at weight.
func buildTangentMorph(t *testing.T, doc *gltf.Document, weight float32) *scenemodel.Built {
	t.Helper()
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:           "face",
				Model:        "models/face.glb",
				MorphWeights: map[string]float32{"twist": weight},
			}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), mapModels{"models/face.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// faceDrawable returns the drawable of built with the morphed quad.
func faceDrawable(t *testing.T, built *scenemodel.Built) *scenemodel.Drawable {
	t.Helper()
	for _, d := range built.Drawables {
		if len(d.MorphTargetNames()) == 1 {
			return d
		}
	}
	t.Fatal("no drawable with the twist target")
	return nil
}

func wantTangents(t *testing.T, what string, got []math3d.Vec4, want math3d.Vec4) {
	t.Helper()
	if len(got) != 4 {
		t.Fatalf("%s: %d tangents, want 4", what, len(got))
	}
	for i, g := range got {
		if !(math.Abs(float64(g.X-want.X)) <= 1e-5) || !(math.Abs(float64(g.Y-want.Y)) <= 1e-5) || !(math.Abs(float64(g.Z-want.Z)) <= 1e-5) || g.W != want.W {
			t.Fatalf("%s: tangent %d = %+v, want %+v", what, i, g, want)
		}
	}
}

// TestMorphTargetTangentDeltas checks that a glTF target's TANGENT deltas load into the drawable's targets and morph the tangents a normal-mapped part is posed and built with, so a fully weighted target yields the authored tangents (#4079).
func TestMorphTargetTangentDeltas(t *testing.T) {
	twisted := math3d.Vec4{X: twistCos, Y: twistSin, W: 1}
	for _, skinned := range []bool{false, true} {
		name := "rigid"
		if skinned {
			name = "skinned"
		}
		t.Run(name, func(t *testing.T) {
			built := buildTangentMorph(t, tangentMorphDoc(t, nil, nil, true, skinned), 0)
			d := faceDrawable(t, built)
			targets := d.MorphTargets(0)
			if len(targets) != 1 || len(targets[0].Tangents) != 4 || targets[0].Tangents[0] != (math3d.Vec3{X: twistCos - 1, Y: twistSin}) {
				t.Fatalf("MorphTargets = %+v, want the twist target's tangent deltas", targets)
			}
			wantTangents(t, "rest Mesh", d.Parts[0].Mesh.Tangents, math3d.Vec4{X: 1, W: 1})
			if err := d.SetMorphWeights([]float32{1}); err != nil {
				t.Fatal(err)
			}
			posed, _ := d.PosedMesh(0)
			wantTangents(t, "PosedMesh at weight 1", posed.Tangents, twisted)

			// A model whose mesh.weights or scene weights start the target at 1 builds its Mesh with the morphed tangents.
			initial := faceDrawable(t, buildTangentMorph(t, tangentMorphDoc(t, nil, nil, true, skinned), 1))
			wantTangents(t, "Mesh built at weight 1", initial.Parts[0].Mesh.Tangents, twisted)
			// The deltas keep applying to the authored base tangents, not to the morphed ones the Mesh holds.
			if err := initial.SetMorphWeights([]float32{0.5}); err != nil {
				t.Fatal(err)
			}
			posed, _ = initial.PosedMesh(0)
			half := math3d.Vec3{X: 1 + 0.5*(twistCos-1), Y: 0.5 * twistSin}.Norm()
			wantTangents(t, "PosedMesh at weight 0.5", posed.Tangents, math3d.Vec4{X: half.X, Y: half.Y, W: 1})
		})
	}
}

// TestMorphTargetTangentDeltasRender checks that Renderer shades a normal-mapped part, unskinned and skinned, with the tangents its target's deltas morph to: after SetMorphWeights(1) the frame matches a model whose rest tangents are the twisted ones (#4079).
func TestMorphTargetTangentDeltasRender(t *testing.T) {
	twisted := math3d.Vec4{X: twistCos, Y: twistSin, W: 1}
	zero := make([]math3d.Vec3, 4)
	for _, skinned := range []bool{false, true} {
		name := "rigid"
		if skinned {
			name = "skinned"
		}
		t.Run(name, func(t *testing.T) {
			morphed := buildTangentMorph(t, tangentMorphDoc(t, nil, nil, true, skinned), 0)
			reference := buildTangentMorph(t, tangentMorphDoc(t, []math3d.Vec4{twisted, twisted, twisted, twisted}, zero, true, skinned), 0)

			render := func(built *scenemodel.Built, weight float32) []byte {
				t.Helper()
				const w, h = 48, 48
				sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
				defer sr.Close()
				r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "morph-tangents", DepthFormat: gpu.FormatDepth24Plus})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				defer func() {
					if err := r.Close(); err != nil {
						t.Errorf("Renderer.Close: %v", err)
					}
				}()
				r.SetViewport(w, h)
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 20)
				cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
				lights := render3d.LightRig{
					Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1},
					Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -1, Z: -0.4}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}},
				}
				frame := func() []byte {
					if _, err := r.Prepare(cam, lights); err != nil {
						t.Fatalf("Prepare: %v", err)
					}
					enc := sr.Device().BeginEncoder()
					pass := enc.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "morph-tangents-pass",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					sr.Device().Submit(enc.Finish())
					sr.WaitIdle()
					if err := sr.LastError(); err != nil {
						t.Fatalf("software renderer: %v", err)
					}
					return slices.Clone(sr.Image().Pix)
				}
				// The first frame uploads the rest pose; the weight then reaches the GPU through the per-frame morph update, as gameplay sets it.
				frame()
				if err := faceDrawable(t, built).SetMorphWeights([]float32{weight}); err != nil {
					t.Fatal(err)
				}
				return frame()
			}

			rest := render(morphed, 0)
			got := render(morphed, 1)
			want := render(reference, 0)
			if bytes.Equal(rest, want) {
				t.Fatal("the normal map shades the rest and twisted tangents alike; the test cannot tell them apart")
			}
			if diff := maxByteDiff(got, want); diff > 2 {
				t.Fatalf("twist at weight 1 differs from the authored twisted tangents by up to %d per channel", diff)
			}
		})
	}
}

func maxByteDiff(a, b []byte) int {
	m := 0
	for i := range min(len(a), len(b)) {
		m = max(m, int(a[i])-int(b[i]), int(b[i])-int(a[i]))
	}
	if len(a) != len(b) {
		m = 255
	}
	return m
}

// TestExportGLBMorphTargetTangents checks that ExportGLB writes a target's TANGENT deltas beside the base TANGENT they displace, whether or not the material maps tangent space, and that a model whose targets carry no tangents exports as before (#4079).
func TestExportGLBMorphTargetTangents(t *testing.T) {
	delta := math3d.Vec3{X: twistCos - 1, Y: twistSin}
	for _, normalMapped := range []bool{true, false} {
		name := "normal-mapped"
		if !normalMapped {
			name = "unmapped"
		}
		t.Run(name, func(t *testing.T) {
			built := buildTangentMorph(t, tangentMorphDoc(t, nil, nil, normalMapped, false), 0)
			loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
			if err != nil {
				t.Fatalf("gltf.Load(export): %v", err)
			}
			prim := loaded.Meshes[0].Primitives[0]
			if len(prim.Tangents) != 4 || prim.Tangents[0] != (math3d.Vec4{X: 1, W: 1}) {
				t.Fatalf("exported TANGENT = %v, want the base tangents", prim.Tangents)
			}
			if len(prim.Targets) != 1 || len(prim.Targets[0].Tangents) != 4 {
				t.Fatalf("exported targets = %+v, want one with TANGENT deltas", prim.Targets)
			}
			for i, d := range prim.Targets[0].Tangents {
				if d != delta {
					t.Fatalf("exported TANGENT delta %d = %v, want %v", i, d, delta)
				}
			}

			// Loading the export again keeps morphing the tangents.
			again := faceDrawable(t, buildTangentMorph(t, loaded, 1))
			if normalMapped {
				wantTangents(t, "re-imported Mesh at weight 1", again.Parts[0].Mesh.Tangents, math3d.Vec4{X: twistCos, Y: twistSin, W: 1})
			}
			if got := again.MorphTargets(0); len(got) != 1 || len(got[0].Tangents) != 4 {
				t.Fatalf("re-imported targets = %+v, want TANGENT deltas", got)
			}
		})
	}

	// Without target tangents nothing changes: a part with no tangent-space map keeps its authored TANGENT as written (#4101), and its targets write none.
	doc := tangentMorphDoc(t, nil, nil, false, false)
	doc.Meshes[0].Primitives[0].Targets = []gltf.MorphTarget{{Positions: []math3d.Vec3{{Z: 0.1}, {Z: 0.1}, {Z: 0.1}, {Z: 0.1}}}}
	loaded, err := gltf.Load(exportBytes(t, buildTangentMorph(t, doc, 0), scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatalf("gltf.Load(export): %v", err)
	}
	prim := loaded.Meshes[0].Primitives[0]
	if want := []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}}; !slices.Equal(prim.Tangents, want) || len(prim.Targets) != 1 || len(prim.Targets[0].Tangents) != 0 {
		t.Fatalf("export without target tangents has TANGENT %v and targets %+v, want the authored TANGENT %v and no target tangents", prim.Tangents, prim.Targets, want)
	}
}

// TestMorphTargetTangentDeltasEnvelopeSkin checks that envelope skinning, which bakes a part and its targets into world space, keeps the tangent deltas in proportion to their base tangents under the object's rotation and scale, so a fully weighted target still yields the authored tangents, turned with the object (#4079).
func TestMorphTargetTangentDeltasEnvelopeSkin(t *testing.T) {
	sceneDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 0.5
      - id: face
        model: models/face.glb
        rotZ: 1.5707963
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        morphWeights:
          twist: 0
        skin:
          joints: [hip]
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), mapModels{"models/face.glb": tangentMorphDoc(t, nil, nil, true, false)})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Skins) != 1 || !built.Skins[0].WorldSpace {
		t.Fatalf("want one world-space envelope skin, got %d", len(built.Skins))
	}
	d := built.Skins[0].Drawable
	if err := d.SetMorphWeights([]float32{1}); err != nil {
		t.Fatal(err)
	}
	posed, _ := d.PosedMesh(0)
	// rotZ turns +X to +Y, so the twisted tangent (cos, sin, 0) becomes (-sin, cos, 0).
	wantTangents(t, "envelope-skinned PosedMesh at weight 1", posed.Tangents, math3d.Vec4{X: -twistSin, Y: twistCos, W: 1})
}
