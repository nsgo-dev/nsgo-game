package lightbake

import (
	"fmt"
	"image"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// cachedTexture decodes img through cache; it returns nil for a nil or empty image.
func cachedTexture(img image.Image, srgb bool, cache map[cameraTexKey]*rgbaTexture) *rgbaTexture {
	if img == nil {
		return nil
	}
	k := cameraTexKey{img: img, srgb: srgb}
	t, ok := cache[k]
	if !ok {
		t = decodeRGBATexture(img, srgb)
		cache[k] = t
	}
	return t
}

// terrainShading is a terrain's splat-blended material as RenderCamera evaluates it at a hit: the terrain shader's texture samples fed to [render3d.EvaluateTerrainMaterial].
type terrainShading struct {
	mat            render3d.TerrainMaterial
	splat0, splat1 *cameraTex
	layers         []terrainLayerTex
	triplanarScale float32
	// camPos and camEye are the camera's position and homogeneous eye point (see [scene3d.Camera.Eye]), from which the macro blend distance is measured as the shader's terrain_camera_distance measures it.
	camPos math3d.Vec3
	camEye math3d.Vec4
	// macroAlbedo and macroNormal are the macro variation textures, nil when absent or macro blending is off, sampled at the terrain UV times macroVarScale.
	macroAlbedo, macroNormal *cameraTex
	macroVarScale            math3d.Vec2
}

// terrainLayerTex holds one terrain layer's textures, each nil when the layer has none, its UV and macro UV scales, and its stochastic anti-tiling cell density (0 when off).
type terrainLayerTex struct {
	albedo, normal, mr, height *cameraTex
	uvScale, macroUVScale      math3d.Vec2
	stochastic                 float32
}

// newTerrainShading decodes m's splat maps, layer textures and macro variation textures, sharing decoded images through cache, for a view from cam. Splat maps are sampled bilinearly and clamped, layer and variation textures bilinearly and repeated, as the terrain shader's samplers do.
func newTerrainShading(m render3d.TerrainMaterial, cam *scene3d.Camera, cache map[cameraTexKey]*rgbaTexture) *terrainShading {
	clamp := &render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge}
	ts := &terrainShading{
		mat:            m,
		splat0:         newCameraTex(cachedTexture(m.SplatMap0, false, cache), clamp),
		layers:         make([]terrainLayerTex, min(len(m.Layers), render3d.MaxTerrainLayers)),
		triplanarScale: m.Triplanar.Scale,
		camPos:         cam.Pos,
		camEye:         cam.Eye(),
	}
	if ts.triplanarScale == 0 {
		ts.triplanarScale = render3d.DefaultTerrainTriplanarScale
	}
	macroMult := m.Macro.UVScale
	if macroMult == 0 {
		macroMult = render3d.DefaultTerrainMacroUVScale
	}
	if m.Macro.Enabled {
		ts.macroAlbedo = newCameraTex(cachedTexture(m.Macro.VariationAlbedoImage, true, cache), nil)
		ts.macroNormal = newCameraTex(cachedTexture(m.Macro.VariationNormalImage, false, cache), nil)
		ts.macroVarScale = m.Macro.VariationUVScale
		if ts.macroVarScale.X == 0 {
			ts.macroVarScale.X = 1
		}
		if ts.macroVarScale.Y == 0 {
			ts.macroVarScale.Y = 1
		}
	}
	// The shader reads the second splat map only when there are more than four layers.
	if len(ts.layers) > 4 {
		ts.splat1 = newCameraTex(cachedTexture(m.SplatMap1, false, cache), clamp)
	}
	for i := range ts.layers {
		l := &m.Layers[i]
		lt := &ts.layers[i]
		lt.albedo = newCameraTex(cachedTexture(l.AlbedoImage, true, cache), nil)
		lt.normal = newCameraTex(cachedTexture(l.NormalImage, false, cache), nil)
		lt.mr = newCameraTex(cachedTexture(l.MetallicRoughnessImage, false, cache), nil)
		lt.height = newCameraTex(cachedTexture(l.HeightImage, false, cache), nil)
		lt.uvScale = l.UVScale
		if lt.uvScale.X == 0 {
			lt.uvScale.X = 1
		}
		if lt.uvScale.Y == 0 {
			lt.uvScale.Y = 1
		}
		lt.macroUVScale = l.MacroUVScale
		if lt.macroUVScale.X == 0 {
			lt.macroUVScale.X = lt.uvScale.X * macroMult
		}
		if lt.macroUVScale.Y == 0 {
			lt.macroUVScale.Y = lt.uvScale.Y * macroMult
		}
		if l.StochasticAntiTiling {
			lt.stochastic = l.StochasticScale
			if lt.stochastic == 0 {
				lt.stochastic = render3d.DefaultTerrainStochasticScale
			}
		}
	}
	return ts
}

// sample reads the layer's textures at uv, blending the three stochastic anti-tiling taps when the layer enables it, as the terrain shader's samplers do.
func (lt *terrainLayerTex) sample(uv math3d.Vec2) render3d.TerrainEvalLayerSample {
	if lt.stochastic <= 0 {
		return lt.sampleAt(uv)
	}
	var s render3d.TerrainEvalLayerSample
	var n math3d.Vec3
	for _, tk := range render3d.TerrainStochasticTaps(uv, lt.stochastic) {
		t := lt.sampleAt(tk.UV)
		w := tk.Weight
		for c := range 3 {
			s.AlbedoLinear[c] += t.AlbedoLinear[c] * w
		}
		s.RoughnessSample += t.RoughnessSample * w
		s.MetallicSample += t.MetallicSample * w
		s.HeightSample += t.HeightSample * w
		// The shader un-rotates each tap's tangent-space normal by its UV rotation before blending.
		nx, ny := tk.UnrotateNormal(t.NormalSample[0]*2-1, t.NormalSample[1]*2-1)
		n = n.Add(math3d.Vec3{X: nx, Y: ny, Z: t.NormalSample[2]*2 - 1}.Scale(w))
		s.HasAlbedo, s.HasMetallicRoughness, s.HasNormal, s.HasHeight = t.HasAlbedo, t.HasMetallicRoughness, t.HasNormal, t.HasHeight
	}
	if s.HasNormal {
		if n.LenSq() > 1e-12 {
			n = n.Norm()
		} else {
			n = math3d.Vec3{Z: 1}
		}
		s.NormalSample = [3]float32{n.X*0.5 + 0.5, n.Y*0.5 + 0.5, n.Z*0.5 + 0.5}
	}
	return s
}

// sampleAt reads the layer's textures at uv with a single tap. A missing height map reads 128/255, the value the terrain shader's packed height channel holds then; other missing maps take EvaluateTerrainMaterial's defaults, which match the shader's.
func (lt *terrainLayerTex) sampleAt(uv math3d.Vec2) render3d.TerrainEvalLayerSample {
	s := render3d.TerrainEvalLayerSample{HeightSample: 128.0 / 255, HasHeight: true}
	if lt.albedo != nil {
		c := lt.albedo.sample(uv)
		s.AlbedoLinear, s.HasAlbedo = [3]float32{c.X, c.Y, c.Z}, true
	}
	if lt.mr != nil {
		c := lt.mr.sample(uv)
		s.RoughnessSample, s.MetallicSample, s.HasMetallicRoughness = c.Y, c.Z, true
	}
	if lt.normal != nil {
		c := lt.normal.sample(uv)
		s.NormalSample, s.HasNormal = [3]float32{c.X, c.Y, c.Z}, true
	}
	if lt.height != nil {
		// The shader packs the height map's luminance.
		c := lt.height.sample(uv)
		s.HeightSample = 0.299*c.X + 0.587*c.Y + 0.114*c.Z
	}
	return s
}

// shade fills sp with the terrain material at hit on triangle tri: base color, metallic, roughness, and the blended layer normal when it faces the ray r.
func (ts *terrainShading) shade(sp *shadingPoint, hit *Hit, tri *bvhTriangle, r Ray) {
	in := render3d.TerrainEvalInput{Material: ts.mat, WorldPos: hit.Pos, Normal: hit.Normal}
	uv := hit.UV0
	s0 := ts.splat0.sample(uv)
	in.Splat0 = [4]float32{s0.X, s0.Y, s0.Z, s0.W}
	if ts.splat1 != nil {
		s1 := ts.splat1.sample(uv)
		in.Splat1 = [4]float32{s1.X, s1.Y, s1.Z, s1.W}
	}
	// The terrain shader derives its tangent frame from screen-space derivatives of the world position and UV, which within a triangle are its edges' dP/du and -dP/dv.
	du1, du2 := tri.uv1.Sub(tri.uv0), tri.uv2.Sub(tri.uv0)
	if det := du1.X*du2.Y - du1.Y*du2.X; math.Abs(float64(det)) > 1e-12 {
		inv := 1 / det
		in.Tangent = tri.e1.Scale(du2.Y).Sub(tri.e2.Scale(du1.Y)).Scale(inv)
		in.Bitangent = tri.e1.Scale(du2.X).Sub(tri.e2.Scale(du1.X)).Scale(inv)
	}
	var planar, tx, ty, tz [render3d.MaxTerrainLayers]render3d.TerrainEvalLayerSample
	n := len(ts.layers)
	// Triplanar samples only matter where the slope blends them in; elsewhere EvaluateTerrainMaterial weights them by zero.
	triplanar := render3d.EvaluateTerrainTriplanarFactor(hit.Normal, ts.mat.Triplanar) > 0
	p := hit.Pos
	for i := range ts.layers {
		lt := &ts.layers[i]
		planar[i] = lt.sample(math3d.Vec2{X: uv.X * lt.uvScale.X, Y: uv.Y * lt.uvScale.Y})
		if triplanar {
			sx, sy := lt.uvScale.X*ts.triplanarScale, lt.uvScale.Y*ts.triplanarScale
			tx[i] = lt.sample(math3d.Vec2{X: p.Z * sx, Y: -p.Y * sy})
			ty[i] = lt.sample(math3d.Vec2{X: p.X * sx, Y: p.Z * sy})
			tz[i] = lt.sample(math3d.Vec2{X: p.X * sx, Y: -p.Y * sy})
		}
	}
	in.Samples = planar[:n]
	if triplanar {
		in.TriplanarX, in.TriplanarY, in.TriplanarZ = tx[:n], ty[:n], tz[:n]
	}
	// The shader measures the macro blend distance from the camera, not from the ray's origin: the eye's distance for a perspective camera, the view depth for an orthographic one.
	if ts.camEye.W > 0.5 {
		in.CameraDistance = ts.camEye.XYZ().Sub(p).Len()
	} else {
		in.CameraDistance = max(ts.camEye.XYZ().Dot(ts.camPos.Sub(p)), 0)
	}
	// Macro samples only matter where the distance blends them in; elsewhere EvaluateTerrainMaterial weights them by zero.
	var macro [render3d.MaxTerrainLayers]render3d.TerrainEvalLayerSample
	if render3d.EvaluateTerrainMacroFactor(in.CameraDistance, ts.mat.Macro) > 0 {
		for i := range ts.layers {
			lt := &ts.layers[i]
			macro[i] = lt.sample(math3d.Vec2{X: uv.X * lt.macroUVScale.X, Y: uv.Y * lt.macroUVScale.Y})
		}
		in.MacroSamples = macro[:n]
	}
	varUV := math3d.Vec2{X: uv.X * ts.macroVarScale.X, Y: uv.Y * ts.macroVarScale.Y}
	if ts.macroAlbedo != nil {
		c := ts.macroAlbedo.sample(varUV)
		in.MacroVariationAlbedo, in.HasMacroVariationAlbedo = [3]float32{c.X, c.Y, c.Z}, true
	}
	if ts.macroNormal != nil {
		c := ts.macroNormal.sample(varUV)
		in.MacroVariationNormal, in.HasMacroVariationNormal = [3]float32{c.X, c.Y, c.Z}, true
	}
	res := render3d.EvaluateTerrainMaterial(in)
	sp.base = math3d.Vec3{X: max(res.BaseColor.X, 0), Y: max(res.BaseColor.Y, 0), Z: max(res.BaseColor.Z, 0)}
	sp.metallic, sp.roughness = res.Metallic, res.Roughness
	if res.Normal.Dot(r.Dir) < 0 {
		sp.n = res.Normal
	}
}

// cameraTerrains appends every visible, enabled terrain of built to scene at full detail, each shaded by its terrain material, and the foliage instances each draws within its draw distance of cam. Foliage is not culled to the view, so instances outside it still cast shadows and show in reflections.
func cameraTerrains(scene *Scene, built *scenemodel.Built, cam *scene3d.Camera, caches *cameraCaches) error {
	for _, t := range built.TerrainList {
		if t == nil || t.Node == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			continue
		}
		world := t.Node.WorldMatrix()
		if !mat4IsFinite(world) {
			continue
		}
		var mesh render3d.Mesh
		if tm := t.Heightmap.BuildMesh(0, 0, 0, 0); len(tm.Indices) > 0 {
			mesh = render3d.MeshFromTerrainMesh(tm)
			// The poses of a shutter share the mesh until the terrain is edited.
			if last := caches.terrains[t.Heightmap]; sameSlice(last.Positions, mesh.Positions) && sameSlice(last.Indices, mesh.Indices) {
				mesh = last
			}
			caches.terrains[t.Heightmap] = mesh
		}
		if len(mesh.Indices) > 0 {
			mat := Material{BaseColor: math3d.Vec3One(), Roughness: render3d.DefaultTerrainRoughness}
			scene.Meshes = append(scene.Meshes, StaticMesh{
				Object:   t.Object,
				Mesh:     mesh,
				World:    world,
				Material: mat,
				Layer:    t.Node.Layer,
				terrain:  newTerrainShading(t.Material, cam, caches.textures),
				rays:     t.Rays,
				source:   meshSource{owner: t},
			})
		}
		localCam := cam.Pos
		if inv, ok := world.Inverse(); ok {
			localCam = inv.TransformPoint(cam.Pos)
		}
		instances := 0
		for _, fl := range t.Foliage {
			if fl == nil || fl.Field == nil {
				continue
			}
			q := fl.Quality
			if q == (world3d.QualityProfile{}) {
				q = world3d.DefaultQualityProfile(world3d.QualityHigh)
			}
			// The zero frustum culls nothing, leaving the draw distance and density the rasterizer applies.
			insts := fl.Field.CollectVisible(localCam, math3d.Frustum{}, q, nil)
			if len(fl.Field.Layer.Instances) > 0 {
				insts = append(insts, fl.Field.Layer.ExplicitInstances(t.Heightmap)...)
			}
			firstInstance := instances + 1
			instances += len(insts)
			for pi := range fl.Parts {
				fp := &fl.Parts[pi]
				mat := partMaterial(&fp.Part)
				if err := decodeKTX2Textures(&mat, &fp.Part, caches.ktx2); err != nil {
					return fmt.Errorf("lightbake: terrain %q foliage %q part %d: %w", t.Object, fl.Name, pi, err)
				}
				for ii, inst := range insts {
					scene.Meshes = append(scene.Meshes, StaticMesh{
						Object:   t.Object,
						Part:     pi,
						Mesh:     fp.Mesh,
						World:    world.Mul(inst.Transform).Mul(fp.LocalMatrix),
						Material: mat,
						Layer:    t.Node.Layer,
						instance: firstInstance + ii,
						rays:     t.Rays,
						material: int(fp.MaterialID) + 1,
						source:   meshSource{owner: fp, inst: inst.Transform},
					})
				}
			}
		}
	}
	return nil
}

func mat4IsFinite(m math3d.Mat4) bool {
	for _, v := range m {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	return true
}

// cameraDecal is a decal as RenderCamera applies it to the receivers its box reaches.
type cameraDecal struct {
	value               scene3d.Decal
	center              math3d.Vec3
	invRot              math3d.Quat
	invSize             math3d.Vec3
	negForward, tangent math3d.Vec3
	color               math3d.Vec3
	opacity, depthFade  float32
	region              [4]float32
	tex, normal         *cameraTex
	node                *scene3d.Node
	bounds              math3d.AABB
}

// cameraDecals returns built's visible, enabled decals with a texture and some opacity, at their current world transforms.
func cameraDecals(built *scenemodel.Built, cache map[cameraTexKey]*rgbaTexture) []*cameraDecal {
	var out []*cameraDecal
	clamp := &render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge}
	for _, d := range built.Decals {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		v := d.Value
		v.Transform = d.WorldTransform()
		tex := newCameraTex(cachedTexture(d.Texture, true, cache), clamp)
		bounds := v.WorldBounds()
		opacity := v.EffectiveOpacity()
		if tex == nil || bounds.Empty() || !(opacity > 0) {
			continue
		}
		rot := v.Transform.Rot
		if rot.LenSq() < 1e-12 || !isFinite32(rot.X) || !isFinite32(rot.Y) || !isFinite32(rot.Z) || !isFinite32(rot.W) {
			rot = math3d.QuatIdentity()
		}
		rot = rot.Norm()
		he := v.HalfExtents
		if he == (math3d.Vec3{}) {
			he = math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
		}
		sc := v.Transform.Scale
		if sc == (math3d.Vec3{}) {
			sc = math3d.Vec3One()
		}
		col := uint32(v.Albedo)
		if col == 0 {
			col = 0xffffffff
		}
		ensureSRGB8LUT()
		cd := &cameraDecal{
			value:      v,
			center:     v.Transform.Pos,
			invRot:     rot.Conj(),
			invSize:    math3d.Vec3{X: 1 / (2 * he.X * sc.X), Y: 1 / (2 * he.Y * sc.Y), Z: 1 / (2 * he.Z * sc.Z)},
			negForward: rot.RotateVec3(math3d.Vec3UnitZ()).Norm(),
			tangent:    rot.RotateVec3(math3d.Vec3UnitX()).Norm(),
			color:      math3d.Vec3{X: srgb8ToLinearLUT[col>>24&0xff], Y: srgb8ToLinearLUT[col>>16&0xff], Z: srgb8ToLinearLUT[col>>8&0xff]},
			opacity:    opacity,
			depthFade:  math3d.Clamp(v.DepthFade, 0, 1),
			region:     v.EffectiveRegion(),
			tex:        tex,
			normal:     newCameraTex(cachedTexture(d.Normal, false, cache), clamp),
			node:       d.Node,
			bounds:     bounds,
		}
		if !isFinite32(cd.depthFade) {
			cd.depthFade = 0
		}
		out = append(out, cd)
	}
	return out
}

// decalsOn returns the decals of decals that project onto d's parts, as Renderer picks receivers: d is not the decal's own node, its layer matches the decal's layer mask, and its world bounds overlap the decal's box.
func decalsOn(decals []*cameraDecal, d *scenemodel.Drawable) []*cameraDecal {
	var out []*cameraDecal
	for _, cd := range decals {
		if d.Node == cd.node || d.Node.Layer&cd.value.LayerMask == 0 || !cd.bounds.Intersects(d.Node.WorldBounds()) {
			continue
		}
		out = append(out, cd)
	}
	return out
}

// apply blends the decal into sp at hit on triangle tri when the hit lies in its box on a face turned toward it: the base color toward the decal's color, and the shading normal toward its normal map's, both weighted by the decal's alpha there (texture alpha times opacity, angle fade and depth fade).
func (cd *cameraDecal) apply(sp *shadingPoint, hit *Hit, tri *bvhTriangle) {
	l := cd.invRot.RotateVec3(hit.Pos.Sub(cd.center))
	l = math3d.Vec3{X: l.X * cd.invSize.X, Y: l.Y * cd.invSize.Y, Z: l.Z * cd.invSize.Z}
	if !(abs32(l.X) <= 0.5 && abs32(l.Y) <= 0.5 && abs32(l.Z) <= 0.5) || tri.faceNormal.Dot(cd.negForward) <= 1e-5 {
		return
	}
	uv := math3d.Vec2{X: math3d.Clamp(l.X+0.5, 0, 1), Y: math3d.Clamp(0.5-l.Y, 0, 1)}
	c := cd.tex.sample(cd.regionUV(uv, cd.tex))
	a := c.W * cd.opacity * cd.value.AngleFade(hit.Normal) * decalDepthFade(l.Z, cd.depthFade)
	// The rasterizer discards fragments this faint.
	if a <= 0.001 {
		return
	}
	col := math3d.Vec3{X: c.X * cd.color.X, Y: c.Y * cd.color.Y, Z: c.Z * cd.color.Z}
	sp.base = sp.base.Add(col.Sub(sp.base).Scale(a))
	if cd.normal == nil {
		return
	}
	n := sp.n
	t := cd.tangent.Sub(n.Scale(n.Dot(cd.tangent)))
	if t.LenSq() < 1e-8 {
		return
	}
	t = t.Norm()
	b := n.Cross(t)
	s := cd.normal.sample(cd.regionUV(uv, cd.normal))
	bumped := t.Scale(s.X*2 - 1).Add(b.Scale(s.Y*2 - 1)).Add(n.Scale(s.Z*2 - 1))
	if bumped.LenSq() < 1e-8 {
		return
	}
	if blended := n.Add(bumped.Norm().Sub(n).Scale(a)); blended.LenSq() > 1e-12 {
		sp.n = blended.Norm()
	}
}

// regionUV maps uv, over the whole box, into the decal's texture region of t, clamped half a texel inside it so bilinear filtering reads only the region's texels, as the lit shaders' scene_decal_fetch does.
func (cd *cameraDecal) regionUV(uv math3d.Vec2, t *cameraTex) math3d.Vec2 {
	r := cd.region
	if r == ([4]float32{0, 0, 1, 1}) {
		return uv
	}
	hx, hy := 0.5/float32(t.w), 0.5/float32(t.h)
	return math3d.Vec2{
		X: r[0] + min(max(uv.X*r[2], hx), r[2]-hx),
		Y: r[1] + min(max(uv.Y*r[3], hy), r[3]-hy),
	}
}

// decalDepthFade fades a decal toward the front and back of its box over depthFade of its half depth, as scene3d's projection does.
func decalDepthFade(localZ, depthFade float32) float32 {
	if depthFade <= 0 {
		return 1
	}
	edge := 1 - 2*abs32(localZ)
	if edge <= 0 {
		return 0
	}
	if edge >= depthFade {
		return 1
	}
	t := math3d.Clamp(edge/depthFade, 0, 1)
	return t * t * (3 - 2*t)
}

func abs32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}
