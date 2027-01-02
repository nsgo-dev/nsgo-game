package lightbake

import (
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// rgbaTexture is a decoded image RenderCamera samples: linear channels, or sRGB color channels converted to linear light, with straight (unpremultiplied) alpha.
type rgbaTexture struct {
	w, h int
	pix  []math3d.Vec4
	// img is what decode still has to read pix from, its color channels as sRGB with srgb set; nil once it has.
	img  image.Image
	srgb bool
}

// undecodedTexture returns the texture of img without its pixels, or nil for a nil or empty image.
func undecodedTexture(img image.Image, srgb bool) *rgbaTexture {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}
	return &rgbaTexture{w: b.Dx(), h: b.Dy(), img: img, srgb: srgb}
}

// decode reads t's pixels, once.
func (t *rgbaTexture) decode() {
	if t == nil || t.img == nil {
		return
	}
	ensureSRGB8LUT()
	ch := func(v uint8) float32 {
		if t.srgb {
			return srgb8ToLinearLUT[v]
		}
		return float32(v) / 255
	}
	t.pix = make([]math3d.Vec4, t.w*t.h)
	parallelRows(t.h, func(y0, y1 int) {
		row := make([]byte, t.w*4)
		for y := y0; y < y1; y++ {
			straightRow(row, t.img, y)
			for x := range t.w {
				c := row[4*x : 4*x+4]
				t.pix[y*t.w+x] = math3d.Vec4{X: ch(c[0]), Y: ch(c[1]), Z: ch(c[2]), W: float32(c[3]) / 255}
			}
		}
	})
	t.img = nil
}

// decodeRGBATexture decodes img into an rgbaTexture, converting red, green and blue from sRGB when srgb is set; it returns nil for a nil or empty image.
func decodeRGBATexture(img image.Image, srgb bool) *rgbaTexture {
	t := undecodedTexture(img, srgb)
	t.decode()
	return t
}

// straightRow writes row y of img, counted from its top, to dst as 8-bit red, green, blue and straight alpha.
func straightRow(dst []byte, img image.Image, y int) {
	b := img.Bounds()
	w := b.Dx()
	switch src := img.(type) {
	case *image.NRGBA:
		copy(dst[:4*w], src.Pix[src.PixOffset(b.Min.X, b.Min.Y+y):])
		return
	case *image.RGBA:
		// A PNG without alpha decodes to this; its opaque pixels are the same premultiplied or not.
		at := src.PixOffset(b.Min.X, b.Min.Y+y)
		row := src.Pix[at : at+4*w]
		opaque := true
		for x := 3; x < len(row); x += 4 {
			opaque = opaque && row[x] == 255
		}
		if opaque {
			copy(dst, row)
			return
		}
	}
	for x := range w {
		c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
		dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = c.R, c.G, c.B, c.A
	}
}

// cameraTex is a decoded texture and the sampler RenderCamera reads it with: bilinear or nearest by the magnification filter, and repeat, clamp-to-edge or mirrored repeat per axis. Minification needs no mip chain, since the many samples per pixel average the footprint.
type cameraTex struct {
	*rgbaTexture
	nearest      bool
	wrapU, wrapV gpu.AddressMode
	// uv is where texCoord.sample reads the texture without triplanar projection.
	uv mapUV
}

// mapUV is how a texture reads a mesh's coordinates: from its first or second UV set, scaled and offset, or through rows when a rotation or a center makes that not enough.
type mapUV struct {
	second, affine bool
	scale, offset  [2]float32
	rows           [6]float32
}

func newMapUV(t render3d.TextureUV) mapUV {
	n := t.Transform.Normalized()
	m := mapUV{second: t.UVSet == 1, scale: n.Scale, offset: n.Offset}
	if n.Rotation != 0 || n.Center != (math3d.Vec2{}) {
		m.affine, m.rows = true, n.Affine2x3()
	}
	return m
}

// apply returns the coordinates the texture is read at where its UV set holds uv.
func (m *mapUV) apply(uv math3d.Vec2) math3d.Vec2 {
	if m.affine {
		r := &m.rows
		return math3d.Vec2{X: r[0]*uv.X + r[1]*uv.Y + r[2], Y: r[3]*uv.X + r[4]*uv.Y + r[5]}
	}
	return math3d.Vec2{X: uv.X*m.scale[0] + m.offset[0], Y: uv.Y*m.scale[1] + m.offset[1]}
}

// textureUV returns the UV set and transform of the map of m whose own ones are slot, as the rasterizer merges them: a slot that changes nothing takes UVTransform, and one on the first set takes UVSet.
func (m *Material) textureUV(slot render3d.TextureUV) render3d.TextureUV {
	slot = slot.Sanitized()
	if slot.Transform.IsIdentity() {
		slot.Transform = m.UVTransform.Normalized()
	}
	if slot.UVSet == 0 {
		slot.UVSet = min(m.UVSet, 1)
	}
	return slot
}

// lobeUVs returns the UV set and transform of each of m's extension textures: LobeUVs, or without them the material's own.
func (m *Material) lobeUVs() scenemodel.MaterialLobeUVs {
	if m.LobeUVs != nil {
		return *m.LobeUVs
	}
	uv := m.textureUV(render3d.TextureUV{})
	return scenemodel.MaterialLobeUVs{
		Clearcoat: uv, ClearcoatRoughness: uv, ClearcoatNormal: uv, Transmission: uv, Thickness: uv, SheenColor: uv, SheenRoughness: uv,
		Subsurface: uv, SubsurfaceColor: uv, Specular: uv, SpecularColor: uv, Iridescence: uv, IridescenceThickness: uv, Anisotropy: uv,
	}
}

// tangentUV returns the UV set and transform of the map m's tangents are for: its normal map, or without one a vector displacement map.
func (m *Material) tangentUV() render3d.TextureUV {
	if m.NormalTexture == nil && m.DisplacementTexture != nil && m.Displacement.Vector {
		return m.textureUV(m.SlotUVs.Displacement)
	}
	return m.textureUV(m.SlotUVs.Normal)
}

// newCameraTex pairs t with the sampler s describes; a nil s samples bilinearly with repeat, as the rasterizer's default material sampler does.
func newCameraTex(t *rgbaTexture, s *render3d.SamplerOptions) *cameraTex {
	if t == nil {
		return nil
	}
	ct := &cameraTex{rgbaTexture: t, wrapU: gpu.AddressRepeat, wrapV: gpu.AddressRepeat, uv: mapUV{scale: [2]float32{1, 1}}}
	if s != nil {
		ct.nearest = s.MagFilter == gpu.FilterNearest
		ct.wrapU, ct.wrapV = s.AddressU, s.AddressV
	}
	return ct
}

// wrapTexel maps texel index i into [0, n) by mode, as a GPU sampler addresses it.
func wrapTexel(i float64, n int, mode gpu.AddressMode) int {
	switch mode {
	case gpu.AddressClampToEdge:
		return int(min(max(i, 0), float64(n-1)))
	case gpu.AddressMirrorRepeat:
		m := int(math.Mod(i, float64(2*n)))
		if m < 0 {
			m += 2 * n
		}
		if m >= n {
			m = 2*n - 1 - m
		}
		return m
	default:
		m := int(math.Mod(i, float64(n)))
		if m < 0 {
			m += n
		}
		return m
	}
}

// sample returns the texel at uv, filtered and wrapped by t's sampler, with texel centers at half-integer coordinates as GPU samplers place them.
func (t *cameraTex) sample(uv math3d.Vec2) math3d.Vec4 {
	if t.nearest {
		fx := math.Floor(float64(uv.X) * float64(t.w))
		fy := math.Floor(float64(uv.Y) * float64(t.h))
		if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fy) || math.IsInf(fy, 0) {
			return t.pix[0]
		}
		return t.pix[wrapTexel(fy, t.h, t.wrapV)*t.w+wrapTexel(fx, t.w, t.wrapU)]
	}
	fx := float64(uv.X)*float64(t.w) - 0.5
	fy := float64(uv.Y)*float64(t.h) - 0.5
	if math.IsNaN(fx) || math.IsInf(fx, 0) || math.IsNaN(fy) || math.IsInf(fy, 0) {
		return t.pix[0]
	}
	x0f, y0f := math.Floor(fx), math.Floor(fy)
	tx, ty := float32(fx-x0f), float32(fy-y0f)
	x0, y0 := wrapTexel(x0f, t.w, t.wrapU), wrapTexel(y0f, t.h, t.wrapV)
	x1, y1 := wrapTexel(x0f+1, t.w, t.wrapU), wrapTexel(y0f+1, t.h, t.wrapV)
	c00, c10 := t.pix[y0*t.w+x0], t.pix[y0*t.w+x1]
	c01, c11 := t.pix[y1*t.w+x0], t.pix[y1*t.w+x1]
	lerp := func(a, b math3d.Vec4, s float32) math3d.Vec4 {
		return math3d.Vec4{X: a.X + (b.X-a.X)*s, Y: a.Y + (b.Y-a.Y)*s, Z: a.Z + (b.Z-a.Z)*s, W: a.W + (b.W-a.W)*s}
	}
	return lerp(lerp(c00, c10, tx), lerp(c01, c11, tx), ty)
}

// cameraMaps are a material's textures beyond the base color as RenderCamera samples them, its alpha handling, and the per-vertex inputs it reads.
type cameraMaps struct {
	// uv is the material's own transform, which every map without one of its own reads UV0 through and triplanar projection scales and offsets by.
	uv                                         render3d.UVTransform
	base, mr, normal, emissive, occl, transmit *cameraTex
	// sheenColor, sheenRough, ssAmount, ssColor and thickness scale the sheen and subsurface lobes (see Material.SheenColorTexture and the textures after it).
	sheenColor, sheenRough, ssAmount, ssColor, thickness *cameraTex
	// film and filmThickness scale and pick the thin film (see Material.IridescenceTexture).
	film, filmThickness *cameraTex
	// specular and specularColor scale the specular inputs (see Material.SpecularTexture).
	specular, specularColor               *cameraTex
	normalScale, occlusionStrength        float32
	alphaMode                             render3d.AlphaMode
	alpha, alphaCutoff                    float32
	hasTextures, hasAlpha, flipsU, flipsV bool
	// secondUV is set when some map reads the mesh's second UV set.
	secondUV bool
	// effect is set for a lighter, multiply or screen blend (see Material.Blend).
	effect bool
	// vertexColors multiplies the base color and alpha by the mesh's interpolated LinearColors.
	vertexColors bool
	// triplanar samples every map by object-space box projection instead of UV0; normalMatrix takes its blended object-space normal to world space.
	triplanar    bool
	normalMatrix [9]float32
	// terrain replaces the material's colors and maps with a terrain material's (see StaticMesh.terrain).
	terrain *terrainShading
	// decals blend into the shaded surface in order (see StaticMesh.decals).
	decals []*cameraDecal
	// shaderGraph evaluates a declarative render3d.ShaderGraph on the CPU at each hit.
	shaderGraph *render3d.ShaderGraphEvaluator
	sgBounds    math3d.AABB
	sgTime      float32
	sgRandom    float32
	sgAttrIdx   map[string]int
}

// newCameraMaps decodes m's textures, sharing decoded images through cache, for a mesh drawn with world whose LinearColors the material multiplies in when vertexColors is set. It reports nil when m has neither textures beyond the base color, a UV transform, alpha, vertex colors nor triplanar projection, so such a material renders as it did before they were modeled.
func newCameraMaps(m *Material, vertexColors bool, world math3d.Mat4, cache map[cameraTexKey]*rgbaTexture) *cameraMaps {
	secondUV := false
	decodeAt := func(img image.Image, srgb bool, s *render3d.SamplerOptions, slot render3d.TextureUV) *cameraTex {
		if img == nil {
			return nil
		}
		k := cameraTexKey{img: img, srgb: srgb}
		t, ok := cache[k]
		if !ok {
			t = undecodedTexture(img, srgb)
			cache[k] = t
		}
		ct := newCameraTex(t, s)
		if ct != nil {
			ct.uv = newMapUV(slot)
			secondUV = secondUV || ct.uv.second
		}
		return ct
	}
	lobes := m.lobeUVs()
	uv := m.UVTransform.Normalized()
	tangentScale := uv.Scale
	if !m.Triplanar {
		tangentScale = m.tangentUV().Transform.Scale
	}
	cm := &cameraMaps{
		uv:                uv,
		base:              decodeAt(m.BaseColorTexture, true, m.Samplers.BaseColor, m.textureUV(m.SlotUVs.BaseColor)),
		mr:                decodeAt(m.MetallicRoughnessTexture, false, m.Samplers.MetallicRoughness, m.textureUV(m.SlotUVs.MetallicRoughness)),
		emissive:          decodeAt(m.EmissiveTexture, true, m.Samplers.Emissive, m.textureUV(m.SlotUVs.Emissive)),
		alphaMode:         m.AlphaMode,
		alpha:             m.Alpha,
		alphaCutoff:       m.AlphaCutoff,
		normalScale:       m.NormalScale,
		occlusionStrength: math3d.Clamp(m.OcclusionStrength, 0, 1),
		flipsU:            tangentScale[0] < 0,
		flipsV:            tangentScale[1] < 0,
	}
	if m.NormalScale != 0 && isFinite32(m.NormalScale) {
		cm.normal = decodeAt(m.NormalTexture, false, m.Samplers.Normal, m.textureUV(m.SlotUVs.Normal))
	}
	if cm.occlusionStrength > 0 {
		cm.occl = decodeAt(m.OcclusionTexture, false, m.Samplers.Occlusion, m.textureUV(m.SlotUVs.Occlusion))
	}
	if m.Transmission > 0 && !m.Unlit {
		cm.transmit = decodeAt(m.TransmissionTexture, false, m.Samplers.Transmission, lobes.Transmission)
	}
	if c := m.Sheen.Color; nonNegativeOrZero(c[0]) > 0 || nonNegativeOrZero(c[1]) > 0 || nonNegativeOrZero(c[2]) > 0 {
		cm.sheenColor = decodeAt(m.SheenColorTexture, true, m.Samplers.SheenColor, lobes.SheenColor)
		cm.sheenRough = decodeAt(m.SheenRoughnessTexture, false, m.Samplers.SheenRoughness, lobes.SheenRoughness)
	}
	if unitOrZero(m.Subsurface.Amount) > 0 {
		cm.ssAmount = decodeAt(m.SubsurfaceTexture, false, m.Samplers.Subsurface, lobes.Subsurface)
		cm.ssColor = decodeAt(m.SubsurfaceColorTexture, true, m.Samplers.SubsurfaceColor, lobes.SubsurfaceColor)
		if nonNegativeOrZero(m.Subsurface.Radius) > 0 || materialHasExplicitSubsurfaceRadius(m) {
			cm.thickness = decodeAt(m.ThicknessTexture, false, m.Samplers.Thickness, lobes.Thickness)
		}
	}
	if m.Specular.Enabled && !m.Unlit {
		cm.specular = decodeAt(m.SpecularTexture, false, m.Samplers.Specular, lobes.Specular)
		cm.specularColor = decodeAt(m.SpecularColorTexture, true, m.Samplers.SpecularColor, lobes.SpecularColor)
	}
	if m.hasFilm() && !m.Unlit {
		cm.film = decodeAt(m.IridescenceTexture, false, m.Samplers.Iridescence, lobes.Iridescence)
		cm.filmThickness = decodeAt(m.IridescenceThicknessTexture, false, m.Samplers.IridescenceThickness, lobes.IridescenceThickness)
	}
	lobeMaps := cm.film != nil || cm.filmThickness != nil || cm.specular != nil || cm.specularColor != nil || cm.sheenColor != nil || cm.sheenRough != nil || cm.ssAmount != nil || cm.ssColor != nil || cm.thickness != nil
	cm.vertexColors = vertexColors
	cm.triplanar = m.Triplanar
	cm.secondUV = secondUV && !cm.triplanar
	if cm.triplanar {
		if nm, ok := math3d.NormalMatrix(world); ok {
			cm.normalMatrix = nm
		} else {
			cm.normalMatrix = [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1}
		}
	}
	cm.hasAlpha = m.AlphaMode == render3d.AlphaMask || m.AlphaMode == render3d.AlphaBlend
	cm.effect = m.isEffect()
	cm.shaderGraph = m.ShaderGraph
	cm.sgTime = m.ShaderGraphTime
	cm.sgRandom = m.ObjectRandom
	if cm.shaderGraph != nil {
		if attrs := cm.shaderGraph.VertexAttributes(); len(attrs) > 0 {
			cm.sgAttrIdx = make(map[string]int, len(attrs))
			for idx, name := range attrs {
				cm.sgAttrIdx[name] = idx
			}
		}
	}
	cm.hasTextures = cm.base != nil || cm.mr != nil || cm.emissive != nil || cm.normal != nil || cm.occl != nil || cm.transmit != nil || lobeMaps || cm.vertexColors || cm.triplanar || cm.shaderGraph != nil || uv != render3d.IdentityUVTransform()
	if !cm.hasTextures && !cm.hasAlpha {
		return nil
	}
	return cm
}

type cameraTexKey struct {
	img  image.Image
	srgb bool
}

// texUV returns a triplanar projection's coordinates uv0 scaled and offset by the material's UV transform, whose rotation the rasterizer leaves out too.
func (cm *cameraMaps) texUV(uv0 math3d.Vec2) math3d.Vec2 {
	return math3d.Vec2{X: uv0.X*cm.uv.Scale[0] + cm.uv.Offset[0], Y: uv0.Y*cm.uv.Scale[1] + cm.uv.Offset[1]}
}

// localCorner is a triangle corner's object-space position and normal, as the rasterizer's vertex stage passes them to triplanar projection.
type localCorner struct {
	pos, normal math3d.Vec3
}

// cameraTriData is what RenderCamera reads per triangle beyond its world geometry, indexed by the triangle's origIdx; each slice is nil when no material needs it.
type cameraTriData struct {
	// tangents are the corners' world tangents of normal-mapped triangles.
	tangents [][3]math3d.Vec4
	// secondUVs are the corners' second UVs of triangles with a map that reads them, or their first ones where the mesh has no second set.
	secondUVs [][3]math3d.Vec2
	// colors are the corners' linear RGBA vertex colors of triangles whose material multiplies them in.
	colors [][3]math3d.Vec4
	// locals are the corners' object-space positions and normals of triplanar or ShaderGraph triangles.
	locals [][3]localCorner
	// sgAttrs are the corners' named per-vertex attributes for triangles whose ShaderGraph references NodeVertexAttribute.
	sgAttrs [][][3]math3d.Vec4
	// sheets are the numbers of the sheets that blended triangles belong to, see blendedSheets.
	sheets []uint32
}

// appendTriAttr appends v, or the zero value when has is false, to s for triangle n, allocating s (zero-filled for the n triangles before it) only once some triangle has the attribute.
func appendTriAttr[T any](s []T, n int, v T, has bool) []T {
	if !has {
		if s == nil {
			return nil
		}
		var zero T
		return append(s, zero)
	}
	if s == nil {
		s = make([]T, n, n+1)
	}
	return append(s, v)
}

// surfaceMaps collects what the tracer reads beyond world geometry, for RenderCamera and bakes alike: each mesh's cameraMaps and its triangles' tangents, vertex colors and object-space corners.
type surfaceMaps struct {
	maps              []*cameraMaps
	td                cameraTriData
	cache             map[cameraTexKey]*rgbaTexture
	anyMaps, anyAlpha bool
}

func newSurfaceMaps(meshes int) *surfaceMaps {
	return &surfaceMaps{maps: make([]*cameraMaps, meshes), cache: make(map[cameraTexKey]*rgbaTexture)}
}

// meshAttrs is what addTri reads of one mesh.
type meshAttrs struct {
	cm                                        *cameraMaps
	mesh                                      *render3d.Mesh
	world                                     math3d.Mat4
	colored, normalMapped, triplanar, normals bool
	needLocals                                bool
	secondUVs                                 []math3d.Vec2
	sgAttrs                                   []string
}

// alphaTested reports whether rays may pass through the mesh's triangles.
func (ma *meshAttrs) alphaTested() bool {
	return ma.cm != nil && ma.cm.hasAlpha
}

// addMesh collects the maps of mesh i, drawn with world, which attach decodes, and returns what addTri needs to record its triangles.
func (s *surfaceMaps) addMesh(i int, sm *StaticMesh, world math3d.Mat4) meshAttrs {
	hasColors := len(sm.Mesh.LinearColors) == len(sm.Mesh.Positions) && len(sm.Mesh.LinearColors) > 0
	colored := (sm.Material.VertexColors || sm.Material.ShaderGraph != nil) && hasColors
	cm := newCameraMaps(&sm.Material, colored, world, s.cache)
	if cm != nil && cm.shaderGraph != nil {
		cm.sgBounds = sm.Mesh.Bounds()
	}
	if sm.terrain != nil || len(sm.decals) > 0 {
		if cm == nil {
			// The material has nothing else to sample: no maps, alpha, vertex colors or UV transform.
			cm = &cameraMaps{uv: render3d.IdentityUVTransform()}
		}
		cm.terrain, cm.decals, cm.hasTextures = sm.terrain, sm.decals, true
	}
	if cm == nil && sm.Material.Anisotropy.Strength != 0 {
		cm = &cameraMaps{uv: render3d.IdentityUVTransform()}
	}
	s.maps[i] = cm
	s.anyMaps = s.anyMaps || cm != nil
	s.anyAlpha = s.anyAlpha || (cm != nil && cm.hasAlpha)
	var sgAttrs []string
	needLocals := cm != nil && cm.triplanar
	if cm != nil && cm.shaderGraph != nil {
		sgAttrs = cm.shaderGraph.VertexAttributes()
		if cm.shaderGraph.UsesObjectPosition() {
			needLocals = true
		}
	}
	var secondUVs []math3d.Vec2
	if cm != nil && cm.secondUV {
		for _, uvs := range [2][]math3d.Vec2{sm.Mesh.UV2s, sm.Mesh.UVs} {
			if len(uvs) == len(sm.Mesh.Positions) {
				secondUVs = uvs
				break
			}
		}
	}
	return meshAttrs{
		cm:           cm,
		mesh:         &sm.Mesh,
		world:        world,
		colored:      colored,
		normalMapped: cm != nil && (cm.normal != nil || sm.Material.Anisotropy.Strength != 0) && len(sm.Mesh.Tangents) == len(sm.Mesh.Positions),
		triplanar:    cm != nil && cm.triplanar,
		normals:      len(sm.Mesh.Normals) == len(sm.Mesh.Positions),
		needLocals:   needLocals,
		secondUVs:    secondUVs,
		sgAttrs:      sgAttrs,
	}
}

// addTri records the per-corner attributes of triangle n, the mesh's corners idx.
func (s *surfaceMaps) addTri(ma *meshAttrs, n int, idx [3]uint32) {
	m := ma.mesh
	var tan [3]math3d.Vec4
	if ma.normalMapped {
		tan = worldTangents(m, ma.world, ma.cm.flipsU, ma.cm.flipsV, idx)
	}
	s.td.tangents = appendTriAttr(s.td.tangents, n, tan, ma.normalMapped)
	var second [3]math3d.Vec2
	if ma.secondUVs != nil {
		second = [3]math3d.Vec2{ma.secondUVs[idx[0]], ma.secondUVs[idx[1]], ma.secondUVs[idx[2]]}
	}
	s.td.secondUVs = appendTriAttr(s.td.secondUVs, n, second, ma.secondUVs != nil)
	var col [3]math3d.Vec4
	if ma.colored {
		col = [3]math3d.Vec4{m.LinearColors[idx[0]], m.LinearColors[idx[1]], m.LinearColors[idx[2]]}
	}
	s.td.colors = appendTriAttr(s.td.colors, n, col, ma.colored)
	var loc [3]localCorner
	if ma.needLocals {
		// The rasterizer projects the vertex positions and normals the mesh is drawn with, before the world transform.
		lp := [3]math3d.Vec3{m.Positions[idx[0]], m.Positions[idx[1]], m.Positions[idx[2]]}
		for k := range 3 {
			loc[k].pos = lp[k]
			if ma.normals {
				loc[k].normal = m.Normals[idx[k]]
			} else {
				loc[k].normal = lp[1].Sub(lp[0]).Cross(lp[2].Sub(lp[0]))
			}
		}
	}
	s.td.locals = appendTriAttr(s.td.locals, n, loc, ma.needLocals)
	var sgAttrCorners [][3]math3d.Vec4
	if len(ma.sgAttrs) > 0 {
		sgAttrCorners = make([][3]math3d.Vec4, len(ma.sgAttrs))
		for ai, name := range ma.sgAttrs {
			sgAttrCorners[ai] = [3]math3d.Vec4{
				render3d.ExtractMeshVertexAttribute(m, int(idx[0]), name),
				render3d.ExtractMeshVertexAttribute(m, int(idx[1]), name),
				render3d.ExtractMeshVertexAttribute(m, int(idx[2]), name),
			}
		}
	}
	s.td.sgAttrs = appendTriAttr(s.td.sgAttrs, n, sgAttrCorners, len(ma.sgAttrs) > 0)
}

// attach hands the collected maps to b, with an alpha tester when some material lets rays through.
func (s *surfaceMaps) attach(b *BVH) {
	s.attachUndecoded(b)
	s.decode()
}

// decode decodes the textures of the maps, which tracing on the host reads.
func (s *surfaceMaps) decode() {
	for _, t := range s.cache {
		t.decode()
	}
}

// attachUndecoded is attach for a caller that calls decode before the maps are read.
func (s *surfaceMaps) attachUndecoded(b *BVH) {
	if !s.anyMaps {
		return
	}
	b.maps = s.maps
	b.triData = s.td
	if s.anyAlpha {
		b.alpha = &alphaTester{maps: b.maps, tris: &b.triData}
	}
}

// texCoord is where a hit reads its material's maps: the mesh's two UV sets, which each map takes its own coordinates from, or the rasterizer's three object-space box projections and their blend weights.
type texCoord struct {
	uv0, uv1      math3d.Vec2
	triplanar     bool
	uvX, uvY, uvZ math3d.Vec2
	weights       math3d.Vec3
	localNormal   math3d.Vec3 // normalized object-space normal, for triplanar normal maps
}

// sample reads t at tc, blending the three projections for triplanar.
func (tc *texCoord) sample(t *cameraTex) math3d.Vec4 {
	if !tc.triplanar {
		uv := tc.uv0
		if t.uv.second {
			uv = tc.uv1
		}
		return t.sample(t.uv.apply(uv))
	}
	x, y, z := t.sample(tc.uvX), t.sample(tc.uvY), t.sample(tc.uvZ)
	w := tc.weights
	return math3d.Vec4{
		X: x.X*w.X + y.X*w.Y + z.X*w.Z,
		Y: x.Y*w.X + y.Y*w.Y + z.Y*w.Z,
		Z: x.Z*w.X + y.Z*w.Y + z.Z*w.Z,
		W: x.W*w.X + y.W*w.Y + z.W*w.Z,
	}
}

// texCoordAt returns where triangle tri, at barycentrics (w, u, v) and interpolated UV0 uv0, reads cm's maps.
func (cm *cameraMaps) texCoordAt(td *cameraTriData, tri int, w, u, v float32, uv0 math3d.Vec2) texCoord {
	if !cm.triplanar || tri >= len(td.locals) {
		tc := texCoord{uv0: uv0, uv1: uv0}
		if cm.secondUV && tri < len(td.secondUVs) {
			c := &td.secondUVs[tri]
			tc.uv1 = math3d.Vec2{X: c[0].X*w + c[1].X*u + c[2].X*v, Y: c[0].Y*w + c[1].Y*u + c[2].Y*v}
		}
		return tc
	}
	lc := &td.locals[tri]
	p := lc[0].pos.Scale(w).Add(lc[1].pos.Scale(u)).Add(lc[2].pos.Scale(v))
	n := lc[0].normal.Scale(w).Add(lc[1].normal.Scale(u)).Add(lc[2].normal.Scale(v))
	return cm.triplanarCoord(p, n)
}

// triplanarCoord returns the rasterizer's triplanar projection at object-space position p with normal n (renderer.go's triplanar_sample): planes YZ, XZ and XY scaled and offset by the UV transform, weighted by |n|^4 normalized.
func (cm *cameraMaps) triplanarCoord(p, n math3d.Vec3) texCoord {
	ln := math3d.Vec3{Y: 1}
	if l2 := n.LenSq(); l2 > 1e-12 && l2 < 1e30 {
		ln = n.Scale(1 / float32(math.Sqrt(float64(l2))))
	}
	pw := func(c float32) float32 {
		a := max(float32(math.Abs(float64(c))), 1e-4)
		a *= a
		return a * a
	}
	wt := math3d.Vec3{X: pw(ln.X), Y: pw(ln.Y), Z: pw(ln.Z)}
	wt = wt.Scale(1 / max(wt.X+wt.Y+wt.Z, 1e-6))
	return texCoord{
		triplanar:   true,
		uvX:         cm.texUV(math3d.Vec2{X: p.Z, Y: -p.Y}),
		uvY:         cm.texUV(math3d.Vec2{X: p.X, Y: p.Z}),
		uvZ:         cm.texUV(math3d.Vec2{X: p.X, Y: -p.Y}),
		weights:     wt,
		localNormal: ln,
	}
}

// vertexColor returns triangle tri's interpolated vertex color at barycentrics (w, u, v), or opaque white when cm does not multiply vertex colors in.
func (cm *cameraMaps) vertexColor(td *cameraTriData, tri int, w, u, v float32) math3d.Vec4 {
	if cm == nil || !cm.vertexColors || tri >= len(td.colors) {
		return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	}
	c := &td.colors[tri]
	return math3d.Vec4{
		X: c[0].X*w + c[1].X*u + c[2].X*v,
		Y: c[0].Y*w + c[1].Y*u + c[2].Y*v,
		Z: c[0].Z*w + c[1].Z*u + c[2].Z*v,
		W: c[0].W*w + c[1].W*u + c[2].W*v,
	}
}

// opacity returns the base color alpha at tc times the vertex alpha va.
func (cm *cameraMaps) opacity(tc *texCoord, va float32) float32 {
	a := cm.alpha * va
	if cm.base != nil {
		a *= tc.sample(cm.base).W
	}
	return a
}

// passes reports whether a ray crosses a surface of this material at tc, with vertex alpha va, without hitting it: below the cutoff for a masked material, or with probability 1 - alpha, decided by the uniform number hash, for a blended one. A ray always hits an effect surface, which RenderCamera composites instead.
func (cm *cameraMaps) passes(tc *texCoord, va, hash float32) bool {
	if cm.effect {
		return false
	}
	a := cm.opacity(tc, va)
	if cm.alphaMode == render3d.AlphaMask {
		return a < cm.alphaCutoff
	}
	return hash >= a
}

// alphaTester decides for the BVH whether a ray passes through an alpha-masked or blended triangle at a hit.
type alphaTester struct {
	maps       []*cameraMaps // per material; nil entries are opaque
	tris       *cameraTriData
	camPos     math3d.Vec3
	viewMat    math3d.Mat4
	hasViewMat bool
}

// passes reports whether ray goes through triangle t at barycentrics (u, v).
func (at *alphaTester) passes(t *bvhTriangle, ray Ray, u, v float32) bool {
	cm := at.maps[t.matIdx]
	if cm.shaderGraph != nil {
		if cm.effect {
			return false
		}
		w := 1 - u - v
		worldPos := t.v0.Add(t.e1.Scale(u)).Add(t.e2.Scale(v))
		worldNorm := t.n0.Scale(w).Add(t.n1.Scale(u)).Add(t.n2.Scale(v))
		if worldNorm.LenSq() > 1e-12 {
			worldNorm = worldNorm.Norm()
		} else {
			worldNorm = t.faceNormal
		}
		if (cm.shaderGraph.DoubleSided() || t.unculled) && t.faceNormal.Dot(ray.Dir) > 0 {
			worldNorm = worldNorm.Scale(-1)
		}
		res := evalShaderGraphAtBary(cm, at.tris, t, ray, u, v, worldPos, worldNorm, at.camPos, at.viewMat, at.hasViewMat)
		if cm.alphaMode == render3d.AlphaMask {
			return res.Opacity < cm.alphaCutoff
		}
		return ray.coverage(at.tris, t) >= res.Opacity
	}
	w := 1 - u - v
	uv0 := math3d.Vec2{X: t.uv0.X*w + t.uv1.X*u + t.uv2.X*v, Y: t.uv0.Y*w + t.uv1.Y*u + t.uv2.Y*v}
	tc := cm.texCoordAt(at.tris, t.origIdx, w, u, v, uv0)
	return cm.passes(&tc, cm.vertexColor(at.tris, t.origIdx, w, u, v).W, ray.coverage(at.tris, t))
}

// rayTriangleHash returns a uniform number in [0, 1) that depends only on ray and the triangle index, so stochastic transparency draws nothing from the path's random sequence and is the same for any worker count, while each triangle along a ray gets an independent draw.
func rayTriangleHash(ray Ray, tri int) float32 {
	h := splitMix64(uint64(math.Float32bits(ray.Origin.X)) | uint64(math.Float32bits(ray.Origin.Y))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(ray.Origin.Z)) ^ uint64(math.Float32bits(ray.Dir.X))<<32)
	h = splitMix64(h ^ uint64(math.Float32bits(ray.Dir.Y)) ^ uint64(math.Float32bits(ray.Dir.Z))<<32)
	h = splitMix64(h ^ uint64(tri))
	return float32(h>>40) / (1 << 24)
}

// worldTangents returns the world-space tangents of corners tri of m, which must have a tangent per position, with the handedness the rasterizer gives them: W negated when world mirrors and per flipped UV axis, xyz negated when U flips.
func worldTangents(m *render3d.Mesh, world math3d.Mat4, flipU, flipV bool, tri [3]uint32) [3]math3d.Vec4 {
	sign := float32(1)
	if world.Mat3().Det() < 0 {
		sign = -sign
	}
	uSign := float32(1)
	if flipU {
		uSign = -1
		sign = -sign
	}
	if flipV {
		sign = -sign
	}
	var out [3]math3d.Vec4
	for k, i := range tri {
		t := m.Tangents[i]
		d := world.TransformDir(math3d.Vec3{X: t.X * uSign, Y: t.Y * uSign, Z: t.Z * uSign})
		out[k] = math3d.Vec4{X: d.X, Y: d.Y, Z: d.Z, W: t.W * sign}
	}
	return out
}

// perturbNormal returns the shading normal n bent by the normal map at tc with the interpolated world tangent tan, as the rasterizer's normal-mapped shader does: the tangent made orthogonal to the unflipped normal, the bitangent cross(n, t) times tan.W, and for a back face hit of a double-sided surface (flipped) all three negated. It returns n unchanged when the tangent is degenerate.
func (cm *cameraMaps) perturbNormal(n math3d.Vec3, flipped bool, tan math3d.Vec4, tc *texCoord) math3d.Vec3 {
	n0 := n
	if flipped {
		n0 = n.Scale(-1)
	}
	t := math3d.Vec3{X: tan.X, Y: tan.Y, Z: tan.Z}
	t = t.Sub(n0.Scale(n0.Dot(t)))
	if t.LenSq() <= 1e-12 {
		return n
	}
	t = t.Norm()
	b := n0.Cross(t)
	if tan.W < 0 {
		b = b.Scale(-1)
	}
	if flipped {
		t, b = t.Scale(-1), b.Scale(-1)
	}
	s := tc.sample(cm.normal)
	x := (s.X*2 - 1) * cm.normalScale
	y := (s.Y*2 - 1) * cm.normalScale
	z := s.Z*2 - 1
	p := t.Scale(x).Add(b.Scale(y)).Add(n.Scale(z))
	if p.LenSq() <= 1e-12 {
		return n
	}
	return p.Norm()
}

// mapsFor returns material matIdx's camera maps, or nil when it has none.
func (rt *rayTracer) mapsFor(matIdx int) *cameraMaps {
	if matIdx < len(rt.maps) {
		return rt.maps[matIdx]
	}
	return nil
}

// emission returns material matIdx's emitted radiance at tc: Emissive times its emissive texture. tc is unused when the material has no maps.
func (rt *rayTracer) emission(matIdx int, tc *texCoord) math3d.Vec3 {
	e := rt.materials[matIdx].Emissive
	if cm := rt.mapsFor(matIdx); cm != nil && cm.emissive != nil {
		c := tc.sample(cm.emissive)
		e = math3d.Vec3{X: e.X * c.X, Y: e.Y * c.Y, Z: e.Z * c.Z}
	}
	return e
}

// emissionOn returns the radiance emitted at the point of triangle tri with barycentric weights b1 and b2 on its second and third corners.
func (rt *rayTracer) emissionOn(tri *bvhTriangle, b1, b2 float32) math3d.Vec3 {
	cm := rt.mapsFor(tri.matIdx)
	if cm == nil {
		return rt.materials[tri.matIdx].Emissive
	}
	b0 := 1 - b1 - b2
	tc := cm.texCoordAt(&rt.triData, tri.origIdx, b0, b1, b2, math3d.Vec2{X: tri.uv0.X*b0 + tri.uv1.X*b1 + tri.uv2.X*b2, Y: tri.uv0.Y*b0 + tri.uv1.Y*b1 + tri.uv2.Y*b2})
	return rt.emission(tri.matIdx, &tc)
}

// hitTexCoord returns where hit, on triangle tri, reads its material's maps; it is the zero texCoord when the material has none.
func (rt *rayTracer) hitTexCoord(hit *Hit, tri *bvhTriangle) texCoord {
	cm := rt.mapsFor(hit.MatIdx)
	if cm == nil {
		return texCoord{}
	}
	return cm.texCoordAt(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V, hit.UV0)
}

// unlitRadiance returns what an unlit surface shows at hit, as the rasterizer's unlit shader draws it: base color times its texture and vertex color, plus emission.
func (rt *rayTracer) unlitRadiance(hit *Hit, tri *bvhTriangle) math3d.Vec3 {
	tc := rt.hitTexCoord(hit, tri)
	return rt.texturedBase(hit, tri, &tc).Add(rt.emission(hit.MatIdx, &tc))
}

// texturedBase returns material hit.MatIdx's linear base color at hit: BaseColor times its base color texture at tc, straight alpha, and the interpolated vertex color.
func (rt *rayTracer) texturedBase(hit *Hit, tri *bvhTriangle, tc *texCoord) math3d.Vec3 {
	cm := rt.mapsFor(hit.MatIdx)
	base := rt.materials[hit.MatIdx].BaseColor
	if cm != nil && cm.base != nil {
		c := tc.sample(cm.base)
		base = math3d.Vec3{X: base.X * c.X, Y: base.Y * c.Y, Z: base.Z * c.Z}
	}
	base = math3d.Vec3{X: nonNegativeOrZero(base.X), Y: nonNegativeOrZero(base.Y), Z: nonNegativeOrZero(base.Z)}
	if cm != nil && cm.vertexColors {
		vc := cm.vertexColor(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V)
		base = math3d.Vec3{X: nonNegativeOrZero(base.X * nonNegativeOrZero(vc.X)), Y: nonNegativeOrZero(base.Y * nonNegativeOrZero(vc.Y)), Z: nonNegativeOrZero(base.Z * nonNegativeOrZero(vc.Z))}
	}
	return base
}

// solidCurvature returns tri's curvature for a solid subsurface ss (Amount and Radius above 0), and 0 otherwise, where the wrap does not depend on it.
func solidCurvature(ss render3d.SubsurfaceFeature, tri *bvhTriangle) float32 {
	if ss.Amount > 0 && ss.Radius > 0 {
		return tri.curvature()
	}
	return 0
}

// shadingPoint is what a camera path vertex reads from its material's textures.
type shadingPoint struct {
	n                             math3d.Vec3 // shading normal, normal map applied
	base                          math3d.Vec3
	metallic, roughness           float32
	clearcoat, clearcoatRoughness float32
	emissive                      math3d.Vec3
	hasEmissive                   bool
	transmission                  float32
	occlusion                     float32
	specular                      MaterialSpecular
	iridescence                   MaterialIridescence
	sheen                         render3d.SheenFeature
	subsurface                    render3d.SubsurfaceFeature
	thicknessScale                float32 // ThicknessTexture sample multiplier (1 when untextured)
	curvature                     float32 // of the triangle's vertex normals, set for a solid subsurface only
	tc                            texCoord
}

// shade returns the textured shading inputs of hit, whose interpolated normal facing the viewer is n, on the triangle tri the ray r reached.
func (rt *rayTracer) shade(hit *Hit, tri *bvhTriangle, r Ray, n math3d.Vec3) shadingPoint {
	mat := &rt.materials[hit.MatIdx]
	sp := shadingPoint{n: n, metallic: mat.Metallic, roughness: mat.Roughness, clearcoat: mat.Clearcoat, clearcoatRoughness: mat.ClearcoatRoughness, transmission: mat.Transmission, occlusion: 1, specular: mat.Specular, iridescence: mat.Iridescence, sheen: mat.Sheen, subsurface: mat.Subsurface, thicknessScale: 1}
	cm := rt.mapsFor(hit.MatIdx)
	if cm == nil || !cm.hasTextures {
		sp.base = rt.texturedBase(hit, tri, &sp.tc)
		sp.curvature = solidCurvature(sp.subsurface, tri)
		return sp
	}
	if cm.shaderGraph != nil {
		res := rt.evalShaderGraph(hit, tri, r)
		sp.base = math3d.Vec3{
			X: math3d.Clamp(res.Albedo.X, 0, 1),
			Y: math3d.Clamp(res.Albedo.Y, 0, 1),
			Z: math3d.Clamp(res.Albedo.Z, 0, 1),
		}
		sp.metallic = res.Metallic
		sp.roughness = res.Roughness
		sp.clearcoat = res.Clearcoat
		sp.clearcoatRoughness = res.ClearcoatRoughness
		sp.occlusion = res.AO
		sp.emissive = res.Emissive
		sp.hasEmissive = true
		if res.NormalConnected && res.Normal.Dot(r.Dir) < 0 {
			sp.n = res.Normal
		}
		sp.curvature = solidCurvature(sp.subsurface, tri)
		return sp
	}
	if cm.terrain != nil {
		cm.terrain.shade(&sp, hit, tri, r)
		sp.curvature = solidCurvature(sp.subsurface, tri)
		return sp
	}
	sp.tc = rt.hitTexCoord(hit, tri)
	tc := &sp.tc
	sp.base = rt.texturedBase(hit, tri, tc)
	if cm.mr != nil {
		s := tc.sample(cm.mr)
		sp.roughness *= s.Y
		sp.metallic *= s.Z
	}
	if cm.occl != nil {
		sp.occlusion = 1 + cm.occlusionStrength*(tc.sample(cm.occl).X-1)
	}
	if cm.transmit != nil {
		sp.transmission *= tc.sample(cm.transmit).X
	}
	sp.specular = cm.scaleSpecular(sp.specular, tc)
	sp.iridescence = cm.scaleIridescence(sp.iridescence, tc)
	if cm.sheenColor != nil {
		c := tc.sample(cm.sheenColor)
		sp.sheen.Color = [3]float32{sp.sheen.Color[0] * c.X, sp.sheen.Color[1] * c.Y, sp.sheen.Color[2] * c.Z}
	}
	if cm.sheenRough != nil {
		sp.sheen.Roughness *= tc.sample(cm.sheenRough).W
	}
	if cm.ssAmount != nil {
		sp.subsurface.Amount *= tc.sample(cm.ssAmount).W
	}
	if cm.ssColor != nil {
		c := tc.sample(cm.ssColor)
		sp.subsurface.Color = [3]float32{sp.subsurface.Color[0] * c.X, sp.subsurface.Color[1] * c.Y, sp.subsurface.Color[2] * c.Z}
	}
	if cm.thickness != nil {
		ts := tc.sample(cm.thickness).Y
		sp.thicknessScale = ts
		sp.subsurface.Radius *= ts
	}
	sp.curvature = solidCurvature(sp.subsurface, tri)
	if cm.normal != nil && hit.TriIdx < len(rt.triData.tangents) {
		flipped := tri.doubleSided && tri.faceNormal.Dot(r.Dir) > 0
		var p math3d.Vec3
		if tc.triplanar {
			p = cm.triplanarNormal(hit.Normal, flipped, tc)
		} else {
			ts := rt.cornerTangents(hit.TriIdx)
			w := 1 - hit.U - hit.V
			tan := math3d.Vec4{
				X: ts[0].X*w + ts[1].X*hit.U + ts[2].X*hit.V,
				Y: ts[0].Y*w + ts[1].Y*hit.U + ts[2].Y*hit.V,
				Z: ts[0].Z*w + ts[1].Z*hit.U + ts[2].Z*hit.V,
				W: ts[0].W,
			}
			p = cm.perturbNormal(hit.Normal, flipped, tan, tc)
		}
		if p.Dot(r.Dir) < 0 {
			sp.n = p
		}
	}
	for _, d := range cm.decals {
		d.apply(&sp, hit, tri)
	}
	return sp
}

// triplanarNormal returns the shading normal for a triplanar normal map at tc, as the rasterizer's normal-mapped shader builds it: each projection's tangent-space normal Whiteout-blended with the object-space normal, the blend weighted like the color projections and taken to world space, and negated for a back face hit of a double-sided surface (flipped). n is the world normal the hit reports, returned when the result is degenerate.
func (cm *cameraMaps) triplanarNormal(n math3d.Vec3, flipped bool, tc *texCoord) math3d.Vec3 {
	ln := tc.localNormal
	uSign, vSign := float32(1), float32(1)
	if cm.flipsU {
		uSign = -1
	}
	if cm.flipsV {
		vSign = -1
	}
	tangentNormal := func(uv math3d.Vec2) math3d.Vec3 {
		s := cm.normal.sample(uv)
		return math3d.Vec3{X: (s.X*2 - 1) * cm.normalScale, Y: (s.Y*2 - 1) * cm.normalScale, Z: s.Z*2 - 1}
	}
	tx, ty, tz := tangentNormal(tc.uvX), tangentNormal(tc.uvY), tangentNormal(tc.uvZ)
	nx := math3d.Vec3{X: tx.Z * ln.X, Y: ln.Y + tx.Y*vSign, Z: ln.Z + tx.X*uSign}
	ny := math3d.Vec3{X: ln.X + ty.X*uSign, Y: ty.Z * ln.Y, Z: ln.Z - ty.Y*vSign}
	nz := math3d.Vec3{X: ln.X + tz.X*uSign, Y: ln.Y + tz.Y*vSign, Z: tz.Z * ln.Z}
	w := tc.weights
	o := nx.Scale(w.X).Add(ny.Scale(w.Y)).Add(nz.Scale(w.Z))
	nm := &cm.normalMatrix
	wn := math3d.Vec3{
		X: nm[0]*o.X + nm[3]*o.Y + nm[6]*o.Z,
		Y: nm[1]*o.X + nm[4]*o.Y + nm[7]*o.Z,
		Z: nm[2]*o.X + nm[5]*o.Y + nm[8]*o.Z,
	}
	if wn.LenSq() <= 1e-12 {
		return n
	}
	wn = wn.Norm()
	if flipped {
		wn = wn.Scale(-1)
	}
	return wn
}

// ensureValidReflection bends the shading normal n toward the geometric normal ng, in the plane they span, just enough that the mirror reflection of the view direction v about it leaves the surface at least as steeply as min(0.9 v·ng, 0.01), so a normal map cannot reflect the path below the triangle. It is Cycles' ensure_valid_reflection; n is returned unchanged when its reflection already clears the surface, and ng when no bent normal can, or when v does not see the front of ng.
func ensureValidReflection(ng, v, n math3d.Vec3) math3d.Vec3 {
	iz := v.Dot(ng)
	if iz <= 0 {
		return n
	}
	threshold := min(0.9*iz, 0.01)
	if r := n.Scale(2 * n.Dot(v)).Sub(v); r.Dot(ng) >= threshold {
		return n
	}
	// In a basis with ng as z and x along n's component orthogonal to ng, solve for the unit normal (nx, nz) whose reflection of v has z equal to threshold: a quadratic in nz².
	x := n.Sub(ng.Scale(n.Dot(ng)))
	xl := x.Len()
	if xl < 1e-7 {
		return ng
	}
	x = x.Scale(1 / xl)
	ix := v.Dot(x)
	a := ix*ix + iz*iz
	b := float32(math.Sqrt(math.Max(float64(ix*ix*(a-threshold*threshold)), 0)))
	c := iz*threshold + a
	// Squaring admits a spurious root; keep the one whose reflection lands at the threshold. Cycles keeps the shallower of two upward reflections instead, which can pick the spurious root when v is nearly in the plane orthogonal to x.
	nx, nz, best := float32(0), float32(0), float32(math.Inf(1))
	for _, z := range [2]float32{0.5 * (c + b) / a, 0.5 * (c - b) / a} {
		if !(z > 1e-5 && z <= 1+1e-5) {
			continue
		}
		cx, cz := float32(math.Sqrt(math.Max(float64(1-z), 0))), float32(math.Sqrt(float64(z)))
		if d := float32(math.Abs(float64(2*(cx*ix+cz*iz)*cz - iz - threshold))); d < best {
			nx, nz, best = cx, cz, d
		}
	}
	if math.IsInf(float64(best), 1) {
		return ng
	}
	return x.Scale(nx).Add(ng.Scale(nz))
}

func (rt *rayTracer) hitTangent(h *Hit) math3d.Vec3 {
	if h.TriIdx >= len(rt.triData.tangents) {
		return math3d.Vec3{}
	}
	t := rt.cornerTangents(h.TriIdx)
	w := 1 - h.U - h.V
	return math3d.Vec3{X: t[0].X*w + t[1].X*h.U + t[2].X*h.V, Y: t[0].Y*w + t[1].Y*h.U + t[2].Y*h.V, Z: t[0].Z*w + t[1].Z*h.U + t[2].Z*h.V}
}
