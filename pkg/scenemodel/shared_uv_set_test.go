package scenemodel_test

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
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

// uvSetKind says how the grid of a uvSetScene is posed.
type uvSetKind int

const (
	uvSetRigid uvSetKind = iota
	uvSetMorphed
	uvSetSkinned
	uvSetCPUSkinned
)

func (k uvSetKind) String() string {
	return [...]string{"rigid", "morphed", "skinned", "CPU skinned"}[k]
}

// uvSetScene is a bent, clear-coated grid with a box above it and a floor below it in the light of a shadowed sun, which the clear coat mirrors to the camera. The maps read the same coordinates whatever set holds them.
type uvSetScene struct {
	kind uvSetKind
	// set is the UV set the maps read; the sets below it hold other coordinates.
	set int
	// maps names the textures the grid has: b base color, m metallic-roughness, n normal, o occlusion, e emissive.
	maps      string
	mask      bool
	transform *gltf.TextureTransform
	noCoat    bool
	noBlocker bool
	noShadows bool
}

// uvSetDecoy returns coordinates that draw a different picture than uvs do.
func uvSetDecoy(uvs []math3d.Vec2) []math3d.Vec2 {
	out := make([]math3d.Vec2, len(uvs))
	for i, uv := range uvs {
		out[i] = math3d.Vec2{X: 0.3 + uv.Y*3, Y: uv.X * 0.7}
	}
	return out
}

func (s uvSetScene) document(t *testing.T) *gltf.Document {
	t.Helper()
	const cells = 8
	prim := gltf.Primitive{Mode: gltf.ModeTriangles}
	var uvs, moved []math3d.Vec2
	var lift []math3d.Vec3
	for y := range cells + 1 {
		for x := range cells + 1 {
			u, v := float32(x)/cells, float32(y)/cells
			sin, cos := math.Sincos(float64(u) * math.Pi)
			prim.Positions = append(prim.Positions, math3d.Vec3{X: 2*u - 1, Y: 0.3 * float32(sin), Z: 2*v - 1})
			prim.Normals = append(prim.Normals, math3d.Vec3{X: -0.15 * math.Pi * float32(cos), Y: 1}.Norm())
			uvs = append(uvs, math3d.Vec2{X: u * 1.5, Y: v})
			lift = append(lift, math3d.Vec3{Y: 0.4 * u * v})
			moved = append(moved, math3d.Vec2{X: 0.2 * v})
			if x < cells && y < cells {
				i := uint32(y*(cells+1) + x)
				prim.Indices = append(prim.Indices, i, i+cells+1, i+1, i+1, i+cells+1, i+cells+2)
			}
		}
	}
	for range s.set {
		prim.TexCoords = append(prim.TexCoords, uvSetDecoy(uvs))
	}
	prim.TexCoords = append(prim.TexCoords, uvs)
	prim.TexCoords0 = prim.TexCoords[0]
	if s.set > 0 {
		prim.TexCoords1 = prim.TexCoords[1]
	}

	mat := gltf.Material{BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, RoughnessFactor: 0.7, DoubleSided: true}
	if !s.noCoat {
		mat.Clearcoat = &gltf.Clearcoat{Factor: 1, RoughnessFactor: 0.4}
	}
	if s.mask {
		mat.AlphaMode, mat.AlphaCutoff = gltf.AlphaMask, 0.5
	}
	for i, m := range "bmnoe" {
		if !slices.Contains([]rune(s.maps), m) {
			continue
		}
		ref := &gltf.TextureRef{TextureIndex: i, TexCoord: s.set, Scale: 1, Strength: 1, Transform: s.transform}
		switch m {
		case 'b':
			mat.BaseColorTexture = ref
		case 'm':
			mat.MetallicRoughnessTexture, mat.MetallicFactor = ref, 1
		case 'n':
			mat.NormalTexture = ref
		case 'o':
			mat.OcclusionTexture = ref
		case 'e':
			mat.EmissiveTexture, mat.EmissiveFactor = ref, math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}
		}
	}
	node := gltf.Node{Name: "grid", Parent: -1, Skin: -1, Camera: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity(), LocalMatrix: math3d.Mat4Identity(), WorldMatrix: math3d.Mat4Identity()}
	doc := &gltf.Document{Materials: []gltf.Material{mat}, Scenes: []gltf.Scene{{Roots: []int{0}}}}
	for i := range 5 {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				c := color.NRGBA{R: uint8(40 + 12*x), G: uint8(230 - 11*y), B: uint8(60 + 60*((x/4+y/4)%3)), A: 255}
				switch {
				case i == 0 && s.mask && (x/4+y/4)%2 == 0:
					c.A = 0
				case i == 2:
					c = color.NRGBA{R: uint8(128 + 60*((x/4)%2)), G: uint8(128 - 50*((y/4)%2)), B: 230, A: 255}
				}
				img.SetNRGBA(x, y, c)
			}
		}
		doc.Images = append(doc.Images, gltf.Image{Name: fmt.Sprint("map", i), MimeType: "image/png", URI: encodePNGDataURI(t, img), BufferView: -1})
		doc.Textures = append(doc.Textures, gltf.Texture{Source: i, Sampler: -1, BasisSource: -1, WebPSource: -1})
	}
	doc.Nodes = []gltf.Node{node}
	mesh := gltf.Mesh{Name: "grid"}
	switch s.kind {
	case uvSetMorphed:
		target := gltf.MorphTarget{Positions: lift, TexCoords: make([][]math3d.Vec2, s.set+1)}
		target.TexCoords[s.set] = moved
		prim.Targets = []gltf.MorphTarget{target}
		mesh.Weights = []float32{0.5}
	case uvSetSkinned, uvSetCPUSkinned:
		joints, weights := make([][4]uint16, len(uvs)), make([]math3d.Vec4, len(uvs))
		for i, p := range prim.Positions {
			joints[i], weights[i] = [4]uint16{0, 1}, math3d.Vec4{X: (1 - p.X) / 2, Y: (1 + p.X) / 2}
		}
		prim.Joints0, prim.Weights0 = joints, weights
		prim.Joints, prim.Weights = [][][4]uint16{joints}, [][]math3d.Vec4{weights}
		still, bent := node, node
		still.Name, still.Mesh = "still", -1
		bent.Name, bent.Mesh = "bent", -1
		bent.Rotation = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.3)
		bent.LocalMatrix = bent.Rotation.ToMat4()
		bent.WorldMatrix = bent.LocalMatrix
		doc.Nodes[0].Skin = 0
		doc.Nodes = append(doc.Nodes, still, bent)
		doc.Scenes[0].Roots = []int{0, 1, 2}
		doc.Skins = []gltf.Skin{{Name: "skin", Joints: []int{1, 2}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity(), math3d.Mat4Identity()}}}
	}
	mesh.Primitives = []gltf.Primitive{prim}
	doc.Meshes = []gltf.Mesh{mesh}
	return doc
}

func (s uvSetScene) build(t *testing.T) (*scenemodel.Built, *scenemodel.Part) {
	t.Helper()
	return s.buildModel(t, s.document(t), scenemodel.BuildOptions{})
}

// buildModel builds the scene with doc as the grid.
func (s uvSetScene) buildModel(t *testing.T, doc *gltf.Document, opts scenemodel.BuildOptions) (*scenemodel.Built, *scenemodel.Part) {
	t.Helper()
	scene := `version: 4
environment: {ambientColor: '#445566', ambientIntensity: 1}
layers:
  - name: main
    objects:
      - {id: sun, rotX: -0.82, rotY: 3.39, light: {kind: directional, color: '#ffffff', intensity: 3, shadows: ` + fmt.Sprint(!s.noShadows) + `}}
      - {id: floor, y: -0.6, scaleX: 6, scaleZ: 6, mesh: plane}
      - {id: grid, model: grid.glb}
`
	if !s.noBlocker {
		scene += "      - {id: box, x: 0.3, y: 1.2, z: -0.7, scaleX: 0.6, scaleY: 0.1, scaleZ: 0.6, mesh: box}\n"
	}
	sdoc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.BuildWith(sdoc, scene3d.NewNode("root"), staticModelResolver{doc: doc}, opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range built.Drawables {
		if d.Object == "grid" {
			return built, &d.Parts[0]
		}
	}
	t.Fatal("no grid")
	return nil, nil
}

func renderUVSetScene(t *testing.T, built *scenemodel.Built, kind uvSetKind) *image.RGBA {
	t.Helper()
	return renderUVSetFrames(t, built, kind)[0]
}

// renderUVSetFrames draws built, and then again with the same renderer after each of changes.
func renderUVSetFrames(t *testing.T, built *scenemodel.Built, kind uvSetKind, changes ...func()) []*image.RGBA {
	t.Helper()
	const width, height = 96, 72
	sr := gpu.NewSoftwareRendererFromConfig(width, height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat:        gpu.FormatRGBA8Unorm,
		DepthFormat:        gpu.FormatDepth32Float,
		ShadowResolution:   256,
		DisableGPUSkinning: kind == uvSetCPUSkinned,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.SetViewport(width, height)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.6, Y: 2.6, Z: 2.4}, math3d.DegToRad(45), float32(width)/height, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	var frames []*image.RGBA
	for i := range 1 + len(changes) {
		if i > 0 {
			changes[i-1]()
		}
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		if err := r.RecordTransmissionBackground(enc, core.RGB(clearHex), nil); err != nil {
			t.Fatal(err)
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		frames = append(frames, img)
	}
	return frames
}

func (s uvSetScene) render(t *testing.T) *image.RGBA {
	t.Helper()
	built, _ := s.build(t)
	return renderUVSetScene(t, built, s.kind)
}

// TestSharedUVSetDrawsAsFirstSet requires a material whose maps all read one UV set to draw the same picture whichever set that is, with the shadow and the clear coat it has on the first one (#5170). The rigid grid goes through every map alone; the other kinds, which only pose the vertices differently, draw their maps together.
func TestSharedUVSetDrawsAsFirstSet(t *testing.T) {
	transform := &gltf.TextureTransform{Offset: [2]float32{0.2, 0.1}, Scale: [2]float32{1.5, 0.8}}
	for _, c := range []struct {
		scene uvSetScene
		sets  []int
		// control checks that the shadow and the clear coat show in the picture.
		control bool
	}{
		{scene: uvSetScene{maps: "bmnoe"}, sets: []int{1, 2}, control: true},
		{scene: uvSetScene{maps: "b"}, sets: []int{1}},
		{scene: uvSetScene{maps: "m"}, sets: []int{1}},
		{scene: uvSetScene{maps: "n"}, sets: []int{1, 2}},
		{scene: uvSetScene{maps: "o"}, sets: []int{1}},
		{scene: uvSetScene{maps: "e"}, sets: []int{1}},
		{scene: uvSetScene{maps: "b", mask: true}, sets: []int{1}},
		{scene: uvSetScene{maps: "bmnoe", transform: transform}, sets: []int{1, 2}},
		{scene: uvSetScene{kind: uvSetMorphed, maps: "bmnoe", transform: transform}, sets: []int{1}, control: true},
		{scene: uvSetScene{kind: uvSetSkinned, maps: "bmnoe", transform: transform}, sets: []int{1}, control: true},
		// Without a base color map the loader bakes the set the other maps share.
		{scene: uvSetScene{kind: uvSetCPUSkinned, maps: "mnoe"}, sets: []int{1}, control: true},
	} {
		s := c.scene
		t.Run(fmt.Sprintf("%s, maps %s, mask %v, transform %v", s.kind, s.maps, s.mask, s.transform != nil), func(t *testing.T) {
			want := s.render(t)
			t.Logf("set 0: %x", sha256.Sum256(want.Pix))
			if c.control {
				noShadow, noCoat := s, s
				noShadow.noBlocker, noCoat.noCoat = true, true
				for name, without := range map[string]uvSetScene{"shadow": noShadow, "clear coat": noCoat} {
					n := pixelsDiffer(want, without.render(t), 8)
					t.Logf("the %s changes %d pixels", name, n)
					if n < 100 {
						t.Errorf("the %s changes %d pixels, too few to test it", name, n)
					}
				}
			}
			for _, set := range c.sets {
				s.set = set
				// A set above 1 goes through its transform when the model loads rather than in the shader, which rounds differently.
				tolerance, allowed := 0, 0
				if s.transform != nil && set == 2 {
					tolerance, allowed = 8, 20
				}
				if n := pixelsDiffer(want, s.render(t), tolerance); n > allowed {
					t.Errorf("%d pixels change when the maps move to set %d", n, set)
				}
			}
		})
	}
}

// TestMaterialOnSecondUVSetDrawsAsFirstSet does the same for a material put on the second UV set after loading, which skinned and morphed meshes upload too.
func TestMaterialOnSecondUVSetDrawsAsFirstSet(t *testing.T) {
	for _, kind := range []uvSetKind{uvSetRigid, uvSetSkinned, uvSetCPUSkinned} {
		s := uvSetScene{kind: kind, maps: "bmnoe"}
		want := s.render(t)
		built, part := s.build(t)
		part.Mesh.UV2s, part.Mesh.UVs = part.Mesh.UVs, uvSetDecoy(part.Mesh.UVs)
		part.Material.UVTexCoord = 1
		if n := pixelsDiffer(want, renderUVSetScene(t, built, kind), 0); n > 0 {
			t.Errorf("%s: %d pixels change on the second set", kind, n)
		}
	}
}

// TestSharedUVSetKeepsMeshUVSets requires a rigid part to keep its UV sets where the file has them, so an exported model does too.
func TestSharedUVSetKeepsMeshUVSets(t *testing.T) {
	s := uvSetScene{set: 1, maps: "bn"}
	_, part := s.build(t)
	prim := s.document(t).Meshes[0].Primitives[0]
	if !slices.Equal(part.Mesh.UVs, prim.TexCoords0) || !slices.Equal(part.Mesh.UV2s, prim.TexCoords1) {
		t.Error("the part's UV sets are not the primitive's")
	}
	if part.Material.SlotUVs.BaseColor != (render3d.TextureUV{UVSet: 1, Transform: part.Material.SlotUVs.BaseColor.Transform}) {
		t.Errorf("the base color map reads %+v, want set 1", part.Material.SlotUVs.BaseColor)
	}
}

// TestLiveMaterialMovesUVSet requires a part whose material changes the UV sets its maps read while the renderer draws it to look as if the material had read them from the start: from a shared second set to the first one and back, and to maps on different sets and back.
func TestLiveMaterialMovesUVSet(t *testing.T) {
	second := render3d.TextureUV{UVSet: 1}
	uvs := map[string]render3d.MaterialSlotUVs{
		"set 0": {},
		"set 1": {BaseColor: second, MetallicRoughness: second, Normal: second, Occlusion: second, Emissive: second},
		"mixed": {BaseColor: second, MetallicRoughness: second, Occlusion: second, Emissive: second},
	}
	// coarse gives the part a flattened coarser level, which it draws at every distance of the camera.
	coarse := func(b *scenemodel.Built, d *scenemodel.Drawable) {
		p := &d.Parts[0]
		level := scenemodel.PartLOD{Mesh: p.Mesh, MeshID: uint32(b.Meshes), Skin: p.Skin}
		b.Meshes++
		level.Mesh.Positions = slices.Clone(p.Mesh.Positions)
		for i := range level.Mesh.Positions {
			level.Mesh.Positions[i].Y *= 0.3
		}
		p.LODs = []scenemodel.PartLOD{{Mesh: p.Mesh, MeshID: p.MeshID, Skin: p.Skin, MaxDistance: 0.1}, level}
	}
	instanced := func(_ *scenemodel.Built, d *scenemodel.Drawable) {
		d.Instances = &scenemodel.Instances{Transforms: []math3d.Transform{
			{Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Pos: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}},
		}}
	}
	lightmapped := func(_ *scenemodel.Built, d *scenemodel.Drawable) {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		d.Parts[0].Lightmap = &scenemodel.PartLightmap{Texture: &scenemodel.LightmapTexture{Name: "lm", Image: img, Encoding: render3d.LightmapLinear}, Encoding: render3d.LightmapLinear, Intensity: 1}
	}
	colored := func(_ *scenemodel.Built, d *scenemodel.Drawable) {
		p := &d.Parts[0]
		p.VertexColors = make([]math3d.Vec4, len(p.Mesh.Positions))
		for i := range p.VertexColors {
			p.VertexColors[i] = math3d.Vec4{X: 1, Y: float32(i%5) / 4, Z: 0.5, W: 1}
		}
		p.Material.VertexColors = true
	}
	outlined := func(_ *scenemodel.Built, d *scenemodel.Drawable) {
		d.Parts[0].Material.OutlineWidth, d.Parts[0].Material.OutlineColor = 0.05, math3d.Vec4{X: 1, W: 1}
	}
	for _, c := range []struct {
		name  string
		scene uvSetScene
		setup func(*scenemodel.Built, *scenemodel.Drawable)
	}{
		{name: "rigid", scene: uvSetScene{mask: true}},
		{name: "rigid, coarser level", setup: coarse},
		{name: "rigid, vertex colors", setup: colored},
		{name: "morphed", scene: uvSetScene{kind: uvSetMorphed, set: 1}},
		{name: "morphed, outlined", scene: uvSetScene{kind: uvSetMorphed, set: 1}, setup: outlined},
		{name: "skinned", scene: uvSetScene{kind: uvSetSkinned, mask: true}},
		{name: "skinned, coarser level", scene: uvSetScene{kind: uvSetSkinned}, setup: coarse},
		{name: "skinned, outlined", scene: uvSetScene{kind: uvSetSkinned}, setup: outlined},
		{name: "CPU skinned", scene: uvSetScene{kind: uvSetCPUSkinned}},
		{name: "instanced", setup: instanced},
		{name: "lightmapped", setup: lightmapped},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := c.scene
			s.maps = "bmnoe"
			build := func(sets string) (*scenemodel.Built, *scenemodel.Part) {
				built, part := s.build(t)
				// A morphed part draws the sets of its morph base, so its model has both.
				if s.set == 0 {
					part.Mesh.UV2s = uvSetDecoy(part.Mesh.UVs)
				}
				if c.setup != nil {
					for _, d := range built.Drawables {
						if d.Object == "grid" {
							c.setup(built, d)
						}
					}
				}
				part.Material.SlotUVs = uvs[sets]
				return built, part
			}
			want := make(map[string]*image.RGBA)
			for sets := range uvs {
				built, _ := build(sets)
				want[sets] = renderUVSetScene(t, built, s.kind)
			}
			if n := pixelsDiffer(want["set 0"], want["set 1"], 8); n < 100 {
				t.Fatalf("the sets change %d pixels, too few to test them", n)
			}
			order := []string{"set 1", "set 0", "set 1", "mixed", "set 1"}
			built, part := build(order[0])
			var changes []func()
			for _, sets := range order[1:] {
				changes = append(changes, func() { part.Material.SlotUVs = uvs[sets] })
			}
			for i, got := range renderUVSetFrames(t, built, s.kind, changes...) {
				if n := pixelsDiffer(want[order[i]], got, 0); n > 0 {
					t.Errorf("frame %d: %d pixels are not those of a material that reads %s from the start", i, n, order[i])
				}
			}
		})
	}
}

// TestMaterialVariantMovesUVSet does the same for a KHR_materials_variants switch between a material whose maps share the second UV set and one whose maps read the first, and requires the loader to keep both sets for it.
func TestMaterialVariantMovesUVSet(t *testing.T) {
	for _, kind := range []uvSetKind{uvSetRigid, uvSetMorphed, uvSetSkinned, uvSetCPUSkinned} {
		t.Run(kind.String(), func(t *testing.T) {
			// Without a base color map the loader would bake the set the other maps share.
			s := uvSetScene{kind: kind, set: 1, maps: "moe"}
			firstSet := func(m gltf.Material) gltf.Material {
				for _, ref := range []**gltf.TextureRef{&m.MetallicRoughnessTexture, &m.OcclusionTexture, &m.EmissiveTexture} {
					moved := **ref
					moved.TexCoord = 0
					*ref = &moved
				}
				return m
			}
			built, _ := s.build(t)
			second := renderUVSetScene(t, built, kind)
			doc := s.document(t)
			doc.Materials[0] = firstSet(doc.Materials[0])
			built, _ = s.buildModel(t, doc, scenemodel.BuildOptions{})
			first := renderUVSetScene(t, built, kind)
			if n := pixelsDiffer(first, second, 8); n < 100 {
				t.Fatalf("the sets change %d pixels, too few to test them", n)
			}

			doc = s.document(t)
			doc.Materials = append(doc.Materials, firstSet(doc.Materials[0]))
			doc.Variants = []gltf.MaterialVariant{{Name: "second"}, {Name: "first"}}
			doc.Meshes[0].Primitives[0].VariantMappings = map[int]int{0: 0, 1: 1}
			built, part := s.buildModel(t, doc, scenemodel.BuildOptions{MaterialVariants: true})
			if len(part.Variants) != 2 {
				t.Fatalf("%d variants, want 2", len(part.Variants))
			}
			change := func(variant int) func() {
				return func() { part.Material = part.Variants[variant].Material }
			}
			for i, got := range renderUVSetFrames(t, built, kind, change(1), change(0)) {
				want := []*image.RGBA{second, first, second}[i]
				if n := pixelsDiffer(want, got, 0); n > 0 {
					t.Errorf("frame %d: %d pixels are not those of a model with the variant's material alone", i, n)
				}
			}
		})
	}
}
