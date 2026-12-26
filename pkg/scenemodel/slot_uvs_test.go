package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// slotUVLobes names the extension maps slotUVDocument can add, in the groups one pipeline shades together.
var slotUVLobes = map[string][]string{
	"clear coat":   {"clearcoat", "clearcoat roughness", "clearcoat normal"},
	"sheen":        {"sheen color", "sheen roughness", "subsurface", "subsurface color", "thickness"},
	"specular":     {"specular", "specular color", "iridescence", "iridescence thickness"},
	"transmission": {"transmission", "thickness"},
}

// slotUVRefs returns gm's texture references by name.
func slotUVRefs(gm *gltf.Material) map[string]**gltf.TextureRef {
	refs := map[string]**gltf.TextureRef{
		"base color": &gm.BaseColorTexture, "metallic-roughness": &gm.MetallicRoughnessTexture, "normal": &gm.NormalTexture,
		"occlusion": &gm.OcclusionTexture, "emissive": &gm.EmissiveTexture,
	}
	if e := gm.Clearcoat; e != nil {
		refs["clearcoat"], refs["clearcoat roughness"], refs["clearcoat normal"] = &e.Texture, &e.RoughnessTexture, &e.NormalTexture
	}
	if e := gm.Sheen; e != nil {
		refs["sheen color"], refs["sheen roughness"] = &e.ColorTexture, &e.RoughnessTexture
	}
	if e := gm.DiffuseTransmission; e != nil {
		refs["subsurface"], refs["subsurface color"] = &e.Texture, &e.ColorTexture
	}
	if e := gm.Volume; e != nil {
		refs["thickness"] = &e.ThicknessTexture
	}
	if e := gm.Specular; e != nil {
		refs["specular"], refs["specular color"] = &e.Texture, &e.ColorTexture
	}
	if e := gm.Iridescence; e != nil {
		refs["iridescence"], refs["iridescence thickness"] = &e.Texture, &e.ThicknessTexture
	}
	if e := gm.Transmission; e != nil {
		refs["transmission"] = &e.Texture
	}
	return refs
}

// slotUVMove is where the maps of a material go: to UV set set, whose coordinates transform takes back to the first set's.
type slotUVMove struct {
	set       int
	transform *gltf.TextureTransform
}

// slotUVDocument returns s's grid with the maps of the lobe group lobes added on the first UV set, and then the maps of moved taken to where each goes. Every map draws the same picture there, so the scene does too.
func slotUVDocument(t *testing.T, s uvSetScene, lobes string, moved map[string]slotUVMove) *gltf.Document {
	t.Helper()
	doc := s.document(t)
	gm := &doc.Materials[0]
	one := math3d.Vec3{X: 1, Y: 1, Z: 1}
	switch lobes {
	case "clear coat":
		gm.Clearcoat = &gltf.Clearcoat{Factor: 1, RoughnessFactor: 0.6}
	case "sheen":
		gm.Clearcoat, gm.MetallicFactor = nil, 0
		gm.Sheen = &gltf.Sheen{ColorFactor: one, RoughnessFactor: 0.8}
		gm.DiffuseTransmission = &gltf.DiffuseTransmission{Factor: 0.9, ColorFactor: one}
		gm.Volume = &gltf.Volume{ThicknessFactor: 2, AttenuationDistance: 1, AttenuationColor: math3d.Vec3{X: 0.9, Y: 0.5, Z: 0.4}}
	case "specular":
		gm.Clearcoat = nil
		gm.RoughnessFactor, gm.MetallicFactor = 0.3, 0
		gm.Specular = &gltf.Specular{Factor: 1, ColorFactor: math3d.Vec3{X: 4, Y: 4, Z: 4}}
		gm.Iridescence = &gltf.Iridescence{Factor: 1, IOR: 1.6, ThicknessMinimum: 100, ThicknessMaximum: 700}
	case "transmission":
		gm.Clearcoat = nil
		gm.Transmission = &gltf.Transmission{Factor: 1}
		gm.Volume = &gltf.Volume{ThicknessFactor: 1.5, AttenuationDistance: 0.4, AttenuationColor: math3d.Vec3{X: 0.9, Y: 0.3, Z: 0.2}}
	}
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			// A subsurface without thickness is thin and lets the light through, so half the blocks have none.
			g := uint8(0)
			if (x/4+y/4)%2 == 1 {
				g = uint8(255 - 17*y)
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(17 * x), G: g, B: uint8(100 + 70*((x/4+y/4)%3)), A: uint8(255 - 15*((x+2*y)%17))})
		}
	}
	doc.Images = append(doc.Images, gltf.Image{Name: "lobes", MimeType: "image/png", URI: encodePNGDataURI(t, img), BufferView: -1})
	doc.Textures = append(doc.Textures, gltf.Texture{Source: 5, Sampler: -1, BasisSource: -1, WebPSource: -1})
	refs := slotUVRefs(gm)
	for _, name := range slotUVLobes[lobes] {
		tex := 5
		if name == "clearcoat normal" {
			tex = 2
		}
		*refs[name] = &gltf.TextureRef{TextureIndex: tex, Scale: 1, Strength: 1}
	}

	prim := &doc.Meshes[0].Primitives[0]
	uvs := prim.TexCoords0
	for name, to := range moved {
		ref, ok := refs[name]
		if !ok || *ref == nil {
			t.Fatalf("the material has no %s map", name)
		}
		r := **ref
		r.TexCoord, r.Transform = to.set, to.transform
		*ref = &r
		for len(prim.TexCoords) <= to.set {
			prim.TexCoords = append(prim.TexCoords, uvSetDecoy(prim.TexCoords[len(prim.TexCoords)-1]))
		}
		m := render3d.UVTransformFromGLTF(to.transform).Affine2x3()
		det := m[0]*m[4] - m[1]*m[3]
		inverse := func(p math3d.Vec2, offset float32) math3d.Vec2 {
			x, y := p.X-m[2]*offset, p.Y-m[5]*offset
			return math3d.Vec2{X: (m[4]*x - m[1]*y) / det, Y: (m[0]*y - m[3]*x) / det}
		}
		set := make([]math3d.Vec2, len(uvs))
		for i, uv := range uvs {
			set[i] = inverse(uv, 1)
		}
		prim.TexCoords[to.set] = set
		for ti := range prim.Targets {
			target := &prim.Targets[ti]
			for len(target.TexCoords) <= to.set {
				target.TexCoords = append(target.TexCoords, nil)
			}
			deltas := make([]math3d.Vec2, len(uvs))
			for i, d := range target.TexCoords[0] {
				deltas[i] = inverse(d, 0)
			}
			target.TexCoords[to.set] = deltas
		}
	}
	prim.TexCoords0 = prim.TexCoords[0]
	if len(prim.TexCoords) > 1 {
		prim.TexCoords1 = prim.TexCoords[1]
	}
	return doc
}

var (
	slotUVScaled = &gltf.TextureTransform{Offset: [2]float32{0.2, 0.1}, Scale: [2]float32{1.5, 0.8}}
	// slotUVMirrored turns the tangent and the bitangent of the untransformed set over.
	slotUVMirrored = &gltf.TextureTransform{Offset: [2]float32{0.3, -0.2}, Scale: [2]float32{-2, 0.5}}
	slotUVTurned   = &gltf.TextureTransform{Offset: [2]float32{0.1, 0.4}, Rotation: 0.6, Scale: [2]float32{0.5, 1.25}}
)

// checkSlotUVPicture requires doc to draw want up to the rounding of coordinates that go through a transform and back.
func checkSlotUVPicture(t *testing.T, s uvSetScene, what string, want *image.RGBA, doc *gltf.Document) {
	t.Helper()
	built, _ := s.buildModel(t, doc, scenemodel.BuildOptions{})
	got := renderUVSetScene(t, built, s.kind)
	if n := pixelsDiffer(want, got, 8); n > 20 {
		t.Errorf("%s: %d pixels change", what, n)
	}
}

// TestMapsOnOtherUVSetsDrawTheSame requires a material to draw the same picture when some of its maps read their coordinates from another UV set or through a transform of their own, with the shadow and the lobes it has when they share one (#5170).
func TestMapsOnOtherUVSetsDrawTheSame(t *testing.T) {
	core := []string{"base color", "metallic-roughness", "normal", "occlusion", "emissive"}
	for _, lobes := range []string{"", "clear coat", "sheen", "specular", "transmission"} {
		t.Run("lobes "+lobes, func(t *testing.T) {
			s := uvSetScene{maps: "bmnoe"}
			if lobes == "transmission" {
				// The transmissive pipeline has no normal map.
				s.maps = "bmoe"
			}
			build := func(moved map[string]slotUVMove) *gltf.Document { return slotUVDocument(t, s, lobes, moved) }
			draw := func(doc *gltf.Document) *image.RGBA {
				built, _ := s.buildModel(t, doc, scenemodel.BuildOptions{})
				return renderUVSetScene(t, built, s.kind)
			}
			want := draw(build(nil))
			names := slotUVLobes[lobes]
			if lobes == "" {
				names = core
			}
			together := map[string]slotUVMove{}
			for i, name := range names {
				// The map must show, or moving it would prove nothing: at the other set's coordinates untransformed it draws another picture.
				doc := build(map[string]slotUVMove{name: {set: 1, transform: slotUVMirrored}})
				ref := *slotUVRefs(&doc.Materials[0])[name]
				ref.Transform = nil
				if n := pixelsDiffer(want, draw(doc), 2); n < 60 {
					t.Errorf("%s changes %d pixels, too few to test it", name, n)
				}
				for what, to := range map[string]slotUVMove{
					"set 1":           {set: 1, transform: slotUVScaled},
					"set 1, mirrored": {set: 1, transform: slotUVMirrored},
					"set 1, turned":   {set: 1, transform: slotUVTurned},
					"set 2":           {set: 2, transform: slotUVScaled},
				} {
					// A map in tangent space turns with its coordinates.
					if to.transform == slotUVTurned && (name == "normal" || name == "clearcoat normal") {
						continue
					}
					checkSlotUVPicture(t, s, name+" on "+what, want, build(map[string]slotUVMove{name: to}))
				}
				// Two maps of one layer on different sets, and maps of one set through different transforms.
				together[name] = [...]slotUVMove{{set: 1, transform: slotUVScaled}, {set: 0}, {set: 1, transform: slotUVScaled}}[i%3]
			}
			checkSlotUVPicture(t, s, "every other map on set 1", want, build(together))
			if lobes == "" {
				return
			}
			all := map[string]slotUVMove{}
			for _, name := range names {
				all[name] = slotUVMove{set: 1, transform: slotUVScaled}
			}
			checkSlotUVPicture(t, s, "every lobe map on set 1", want, build(all))
			for name, ref := range slotUVRefs(&build(nil).Materials[0]) {
				if *ref != nil {
					all[name] = slotUVMove{set: 2, transform: slotUVScaled}
				}
			}
			checkSlotUVPicture(t, s, "every map on set 2", want, build(all))
			for _, name := range names {
				all[name] = slotUVMove{set: 1, transform: slotUVScaled}
			}
			checkSlotUVPicture(t, s, "the lobe maps on set 1 and the others on set 2", want, build(all))
		})
	}
}

// TestPosedMapsOnOtherUVSetsDrawTheSame does the same for a morphed and a skinned mesh, with vertex colors, and with an alpha mask, whose cutouts the shadow has too.
func TestPosedMapsOnOtherUVSetsDrawTheSame(t *testing.T) {
	for _, kind := range []uvSetKind{uvSetRigid, uvSetMorphed, uvSetSkinned, uvSetCPUSkinned} {
		for _, mask := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, mask %v", kind, mask), func(t *testing.T) {
				s := uvSetScene{kind: kind, maps: "bmnoe", mask: mask}
				built, _ := s.buildModel(t, slotUVDocument(t, s, "clear coat", nil), scenemodel.BuildOptions{})
				want := renderUVSetScene(t, built, kind)
				for _, set := range []int{1, 2} {
					others := map[string]slotUVMove{}
					for _, name := range []string{"metallic-roughness", "normal", "emissive", "clearcoat roughness", "clearcoat normal"} {
						others[name] = slotUVMove{set: set, transform: slotUVMirrored}
					}
					checkSlotUVPicture(t, s, fmt.Sprintf("maps besides the base color's on set %d", set), want, slotUVDocument(t, s, "clear coat", others))
					checkSlotUVPicture(t, s, fmt.Sprintf("the base color map on set %d", set), want, slotUVDocument(t, s, "clear coat", map[string]slotUVMove{"base color": {set: set, transform: slotUVTurned}}))
				}
			})
		}
	}
}

// TestMorphMovesSecondUVSet requires the maps of a second UV set to follow the morph weights a renderer animates.
func TestMorphMovesSecondUVSet(t *testing.T) {
	s := uvSetScene{kind: uvSetMorphed, maps: "bme"}
	frames := func(moved map[string]slotUVMove) []*image.RGBA {
		built, _ := s.buildModel(t, slotUVDocument(t, s, "", moved), scenemodel.BuildOptions{})
		var grid *scenemodel.Drawable
		for _, d := range built.Drawables {
			if d.Object == "grid" {
				grid = d
			}
		}
		weigh := func(w float32) func() { return func() { grid.SetMorphWeights([]float32{w}) } }
		return renderUVSetFrames(t, built, s.kind, weigh(1), weigh(0))
	}
	want := frames(nil)
	got := frames(map[string]slotUVMove{"metallic-roughness": {set: 1, transform: slotUVScaled}, "emissive": {set: 1, transform: slotUVScaled}})
	for i := range want {
		if n := pixelsDiffer(want[i], got[i], 8); n > 20 {
			t.Errorf("frame %d: %d pixels change", i, n)
		}
		if n := pixelsDiffer(want[i], want[(i+1)%3], 8); n < 100 {
			t.Errorf("the weights of frame %d change %d pixels, too few to test them", i, n)
		}
	}
}

// TestTurnedCutoutCastsTurnedShadow requires the shadow of an alpha-masked map to turn with its transform.
func TestTurnedCutoutCastsTurnedShadow(t *testing.T) {
	for _, kind := range []uvSetKind{uvSetRigid, uvSetSkinned} {
		s := uvSetScene{kind: kind, maps: "be", mask: true, noBlocker: true}
		built, part := s.build(t)
		want := renderUVSetScene(t, built, kind)
		built, part = s.build(t)
		// The coordinates turn back by as much as the material turns them.
		turn := render3d.UVTransform{Rotation: 0.7, Offset: [2]float32{0.25, 0.1}}
		sin, cos := math.Sincos(-0.7)
		uvs := slices.Clone(part.Mesh.UVs)
		for i, uv := range uvs {
			x, y := float64(uv.X-turn.Offset[0]), float64(uv.Y-turn.Offset[1])
			uvs[i] = math3d.Vec2{X: float32(cos*x + sin*y), Y: float32(-sin*x + cos*y)}
		}
		part.Mesh.UVs = uvs
		part.Material.UVTransform = render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: turn.Offset}
		part.Material.UVRotation = turn.Rotation
		if n := pixelsDiffer(want, renderUVSetScene(t, built, kind), 8); n > 20 {
			t.Errorf("%s: %d pixels change", kind, n)
		}
	}
}

// TestLobeUVsSurviveExport requires an exported model to keep the UV set and transform of each of its maps.
func TestLobeUVsSurviveExport(t *testing.T) {
	for _, lobes := range []string{"clear coat", "sheen", "specular", "transmission"} {
		s := uvSetScene{maps: "bmoe"}
		moved := map[string]slotUVMove{"emissive": {set: 1, transform: slotUVTurned}}
		for i, name := range slotUVLobes[lobes] {
			if i%2 == 0 {
				moved[name] = slotUVMove{set: 1, transform: slotUVTurned}
			} else {
				moved[name] = slotUVMove{set: 0, transform: &gltf.TextureTransform{Scale: [2]float32{1, 1}}}
			}
		}
		built, part := s.buildModel(t, slotUVDocument(t, s, lobes, moved), scenemodel.BuildOptions{})
		if part.Material.LobeUVs == nil {
			t.Fatalf("%s: the material has no LobeUVs", lobes)
		}
		var buf bytes.Buffer
		if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{}); err != nil {
			t.Fatal(err)
		}
		doc, err := gltf.Load(buf.Bytes(), nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for mi := range doc.Materials {
			refs := slotUVRefs(&doc.Materials[mi])
			if ref, ok := refs[slotUVLobes[lobes][0]]; !ok || *ref == nil {
				continue
			}
			found = true
			for name, to := range moved {
				ref := *refs[name]
				if ref == nil {
					t.Errorf("%s: the %s map is gone", lobes, name)
					continue
				}
				got, want := render3d.UVTransformFromGLTF(ref.Transform).Normalized(), render3d.UVTransformFromGLTF(to.transform).Normalized()
				if ref.EffectiveTexCoord() != to.set || got != want {
					t.Errorf("%s: the %s map reads set %d through %+v, want %d through %+v", lobes, name, ref.EffectiveTexCoord(), got, to.set, want)
				}
			}
		}
		if !found {
			t.Errorf("%s: no exported material has the lobe", lobes)
		}
	}
}
