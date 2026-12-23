package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	xdraw "golang.org/x/image/draw"
)

// MaxLitDecals is how many decals a Renderer lights in its receivers' shaders in ShadingLit: the first MaxLitDecals visible decals without DecalDoc.Unlit, in document order. Later ones are drawn as the unlit overlay, and assetcheck warns about a scene that has more.
const MaxLitDecals = 64

// Lit decals are projected per pixel inside the lit part, toon, terrain, transmissive and lightmapped shaders, which take the decal's color as the surface's base color and its normal map as the surface's normal before lighting, the clustered approach of forward renderers such as Godot 4's. The decals live in an array after the scene environment uniform and their textures in one atlas, so the shaders need a single extra binding. Only a renderer whose base Built has a lit decal compiles these shader variants; every other renderer keeps the shaders, layouts and images it had without decals.
const (
	// maxSceneDecals is how many decals the lit shaders take.
	maxSceneDecals = MaxLitDecals
	// sceneDecalStride is the byte size of one SceneDecal in sceneDecalsWGSL.
	sceneDecalStride = 128
	// sceneDecalsUniformSize is the byte size of the decal count and array that follow SceneEnvUniform's own fields.
	sceneDecalsUniformSize = 16 + maxSceneDecals*sceneDecalStride
	// sceneDecalAtlasBinding is the scene bind group binding of the decal atlas, after the cascaded shadow map's uniforms.
	sceneDecalAtlasBinding = sceneCSMBinding + 1
	// defaultDecalAtlasSide bounds the atlas when the device reports no texture size limit.
	defaultDecalAtlasSide = 4096
	// decalOwnerShift is the bit of the draw uniform's visibility.y where the receiver's decal owner tag starts, above the dither fade (bits 0-15), alpha hash (16), triplanar (17), no-receive-shadow (18), and per-material render flags (19-22); the tag fills bits 23-30 (8 bits), reserving bit 31 for InvertDither (#4290, #4269, #4262).
	decalOwnerShift = 23
	// maxDecalOwnerTag is the largest owner tag, the document index plus one of a decal the shaders take; a decal past it stays in the overlay, which excludes its own node exactly.
	maxDecalOwnerTag = 1<<(31-decalOwnerShift) - 1
	// drawVisibilityYOffset is the byte offset of visibility.y in render3d.PBRDrawUniform's encoding.
	drawVisibilityYOffset = 180
)

// sceneDecalsWGSL declares the decal atlas in the scene bind group and the decal functions, sampling with ssao_samp, which filters linearly and clamps.
var sceneDecalsWGSL = fmt.Sprintf("@group(%d) @binding(%d) var scene_decal_atlas: texture_2d<f32>;\n\n", render3d.LightGroup, sceneDecalAtlasBinding) + sceneDecalFuncsWGSL("ssao_samp", "scene_env.decal_count.x")

// sceneDecalFuncsWGSL returns scene_decals, which blends every decal whose box holds world_pos into the base color rgb and the shading normal n, in document order, and its helpers, which sample scene_decal_atlas with sampler. count is the u32 expression of how many of the environment's decals it reads, scene_env.decal_count.x for all of them. fade_n is the geometric normal the angle fade compares with the projection axis; layer and owner are the receiver's render layer and decal owner tag (the bits of visibility.y from decalOwnerShift), so a decal skips receivers outside its layer mask and the object that declares it. It samples at mip level 0 since it runs in non-uniform control flow, and clamps each lookup to its texture's rectangle.
func sceneDecalFuncsWGSL(sampler, count string) string {
	return fmt.Sprintf(`fn scene_decal_fetch(rect: vec4<f32>, uv: vec2<f32>, half_texel: vec2<f32>) -> vec4<f32> {
	return textureSampleLevel(scene_decal_atlas, %s, rect.xy + clamp(uv * rect.zw, half_texel, rect.zw - half_texel), 0.0);
}

fn scene_decal_smooth(x: f32) -> f32 {
	let t = clamp(x, 0.0, 1.0);
	return t * t * (3.0 - 2.0 * t);
}

fn scene_decal_linear(c: vec3<f32>) -> vec3<f32> {
	return select(pow((c + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4)), c / 12.92, c <= vec3<f32>(0.04045));
}

fn scene_decals(world_pos: vec3<f32>, n: vec3<f32>, fade_n: vec3<f32>, rgb: vec3<f32>, layer: u32, owner: u32) -> SceneDecalSurface {
	var s: SceneDecalSurface;
	s.rgb = rgb;
	s.n = n;
	let half_texel = vec2<f32>(0.5) / vec2<f32>(textureDimensions(scene_decal_atlas));
	let face = normalize(fade_n);
	let count = min(%s, %du);
	for (var i = 0u; i < count; i = i + 1u) {
		let d = scene_env.decals[i];
		if ((d.mask.x & layer) == 0u || d.mask.y == owner) {
			continue;
		}
		let l = vec3<f32>(dot(d.box_x.xyz, world_pos) + d.box_x.w, dot(d.box_y.xyz, world_pos) + d.box_y.w, dot(d.box_z.xyz, world_pos) + d.box_z.w);
		let c = dot(face, normalize(d.box_z.xyz));
		if (max(abs(l.x), max(abs(l.y), abs(l.z))) > 0.5 || c <= d.fade.y || c <= 1e-5) {
			continue;
		}
		var a = d.tint.a * scene_decal_smooth((c - d.fade.y) / max(d.fade.x - d.fade.y, 1e-6));
		if (d.fade.z > 0.0) {
			a = a * scene_decal_smooth((1.0 - 2.0 * abs(l.z)) / d.fade.z);
		}
		let uv = vec2<f32>(l.x + 0.5, 0.5 - l.y);
		let texel = scene_decal_fetch(d.albedo_rect, uv, half_texel);
		a = a * texel.a;
		s.rgb = mix(s.rgb, scene_decal_linear(texel.rgb) * d.tint.rgb, a);
		if (d.normal_rect.z > 0.0) {
			let t_raw = d.box_x.xyz - s.n * dot(s.n, d.box_x.xyz);
			if (dot(t_raw, t_raw) > 1e-8) {
				let t = normalize(t_raw);
				let m = scene_decal_fetch(d.normal_rect, uv, half_texel).xyz * 2.0 - vec3<f32>(1.0);
				let bumped = t * m.x + cross(s.n, t) * m.y + s.n * m.z;
				if (dot(bumped, bumped) > 1e-8) {
					s.n = normalize(mix(s.n, normalize(bumped), a));
				}
			}
		}
	}
	return s;
}

`, sampler, count, maxSceneDecals)
}

// sceneDecalTypesWGSL declares a decal as scene_decals reads it from SceneEnvUniform, before that struct, since NSGo's WGSL needs a type declared before its use.
const sceneDecalTypesWGSL = `struct SceneDecal {
	box_x: vec4<f32>,
	box_y: vec4<f32>,
	box_z: vec4<f32>,
	albedo_rect: vec4<f32>,
	normal_rect: vec4<f32>,
	tint: vec4<f32>,
	fade: vec4<f32>,
	mask: vec4<u32>,
}

struct SceneDecalSurface {
	rgb: vec3<f32>,
	n: vec3<f32>,
}

`

// sceneDecalEnvFieldsWGSL are the fields withSceneDecalsWGSL appends to SceneEnvUniform: the decal count in x, then the decals.
var sceneDecalEnvFieldsWGSL = fmt.Sprintf("\n\tdecal_count: vec4<u32>,\n\tdecals: array<SceneDecal, %d>,", maxSceneDecals)

// sceneDecalViewDirWGSL is the line of every lit part and toon fragment stage that follows the final shading normal n; withSceneDecalsWGSL applies the decals just before it.
const sceneDecalViewDirWGSL = "\tlet view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);\n"

// sceneDecalTerrainLitWGSL is the start of the lit terrain tails' shading call, whose normal and base color withSceneDecalsTerrainWGSL replaces with the decals'.
const sceneDecalTerrainLitWGSL = "\tlet lit = shade_pbr_clustered_layered_shadows_ao(in.world_pos, n, view_dir, blend_albedo,"

// withSceneDecalEnvWGSL declares the decal types before src's SceneEnvUniform, appends the decal fields to that struct and declares the decal functions before src's fragment stage, since NSGo's WGSL resolves names in declaration order.
func withSceneDecalEnvWGSL(src string) (string, error) {
	const head = "struct SceneEnvUniform {"
	i := strings.Index(src, head)
	if i < 0 {
		return "", fmt.Errorf("scenemodel: lit decal shader: no %q", head)
	}
	end := strings.Index(src[i:], "\n}\n")
	if end < 0 {
		return "", fmt.Errorf("scenemodel: lit decal shader: %q is not closed", head)
	}
	end += i
	frag := strings.Index(src[end:], "\n@fragment")
	if frag < 0 {
		return "", fmt.Errorf("scenemodel: lit decal shader: no fragment stage after %q", head)
	}
	frag += end + 1
	return src[:i] + sceneDecalTypesWGSL + src[i:end] + sceneDecalEnvFieldsWGSL + src[end:frag] + sceneDecalsWGSL + src[frag:], nil
}

// decalOwnerShiftWGSL is decalOwnerShift as a WGSL u32 literal.
var decalOwnerShiftWGSL = fmt.Sprintf("%du", decalOwnerShift)

// withSceneDecalsWGSL turns a lit part, toon or transmissive shader into its lit decal variant: just before the fragment stage's view direction, scene_decals replaces the base color the stage lights with and its shading normal, fading on geom_n where the stage has one (the normal before normal mapping) and on n otherwise.
func withSceneDecalsWGSL(src string) (string, error) {
	i := strings.Index(src, sceneDecalViewDirWGSL)
	if i < 0 || strings.Count(src, sceneDecalViewDirWGSL) != 1 {
		return "", fmt.Errorf("scenemodel: lit decal shader: want one %q", sceneDecalViewDirWGSL)
	}
	frag := strings.LastIndex(src[:i], "@fragment")
	if frag < 0 {
		return "", fmt.Errorf("scenemodel: lit decal shader: %q is outside a fragment stage", sceneDecalViewDirWGSL)
	}
	fadeN := "n"
	if strings.Contains(src[frag:i], "geom_n") {
		fadeN = "geom_n"
	}
	call := "\tlet sd = scene_decals(in.world_pos, n, " + fadeN + ", base.rgb, pbr_draw.visibility.x, (pbr_draw.visibility.y & 0x7fffffffu) >> " + decalOwnerShiftWGSL + ");\n\tn = sd.n;\n"
	rest := src[i:]
	if !strings.Contains(rest, "base.rgb") {
		return "", fmt.Errorf("scenemodel: lit decal shader: no base.rgb after %q", sceneDecalViewDirWGSL)
	}
	return withSceneDecalEnvWGSL(src[:i] + call + strings.ReplaceAll(rest, "base.rgb", "sd.rgb"))
}

// withSceneDecalsTerrainWGSL turns a lit terrain shader into its lit decal variant: the splat-blended albedo and normal it lights with become scene_decals', with the terrain on render layer 1, as its lights take it, and owned by no object.
func withSceneDecalsTerrainWGSL(src string) (string, error) {
	if strings.Count(src, sceneDecalTerrainLitWGSL) != 1 {
		return "", fmt.Errorf("scenemodel: lit decal terrain shader: want one %q", sceneDecalTerrainLitWGSL)
	}
	src = strings.Replace(src, sceneDecalTerrainLitWGSL, "\tlet sd = scene_decals(in.world_pos, n, geom_n, blend_albedo, 1u, 0u);\n\tlet lit = shade_pbr_clustered_layered_shadows_ao(in.world_pos, sd.n, view_dir, sd.rgb,", 1)
	return withSceneDecalEnvWGSL(src)
}

// litShaderModule compiles the lit part or toon shader src, as its lit decal and advanced shadow variant when enabled on r.
func (r *Renderer) litShaderModule(src string) (*gpu.ShaderModule, error) {
	var err error
	if r.litDecals {
		if src, err = withSceneDecalsWGSL(src); err != nil {
			return nil, err
		}
	}
	if src, err = r.applySceneShadowWGSL(src, true); err != nil {
		return nil, err
	}
	return compileCachedWGSL(src)
}

// sceneDecalSlot is where one Built.Decals entry's textures sit in the decal atlas, as SceneDecal's rectangles: origin and size in atlas UV.
type sceneDecalSlot struct {
	// lit is true when the decal is lit in the shaders rather than drawn as an unlit overlay (DecalDoc.Unlit).
	lit            bool
	albedo, normal [4]float32
}

// setupLitDecals packs the textures of the base Built's lit decals into the decal atlas and sets r.litDecals when there is at least one, before the scene layout is made, since the layout binds the atlas.
func (r *Renderer) setupLitDecals(label string, retained bool) error {
	decals := r.decals
	r.decalSlots = make([]sceneDecalSlot, len(decals))
	var imgs []image.Image
	for i, d := range decals {
		if d == nil || d.Doc.Unlit || i >= maxDecalOwnerTag {
			continue
		}
		r.decalSlots[i].lit = true
		imgs = append(imgs, decalAtlasImage(d.Texture), d.Normal)
		if r.decalOwners == nil {
			r.decalOwners = make(map[string]uint32)
		}
		// Object IDs are unique within a Built, so the first decal of an object is its only one.
		if _, ok := r.decalOwners[d.Object]; !ok {
			r.decalOwners[d.Object] = uint32(i + 1)
		}
	}
	if len(imgs) == 0 {
		return nil
	}
	maxSide := int(r.dev.Limits().MaxTextureDimension2D)
	if maxSide <= 0 {
		maxSide = defaultDecalAtlasSide
	}
	atlas, rects := packDecalAtlas(imgs, maxSide)
	aw, ah := float32(atlas.Rect.Dx()), float32(atlas.Rect.Dy())
	toUV := func(rc image.Rectangle) [4]float32 {
		if rc.Empty() {
			return [4]float32{}
		}
		return [4]float32{float32(rc.Min.X) / aw, float32(rc.Min.Y) / ah, float32(rc.Dx()) / aw, float32(rc.Dy()) / ah}
	}
	k := 0
	for i := range r.decalSlots {
		if !r.decalSlots[i].lit {
			continue
		}
		r.decalSlots[i].albedo = toUV(rects[k])
		r.decalSlots[i].normal = toUV(rects[k+1])
		k += 2
	}
	tex, err := r.dev.CreateTexture(nil, gpu.TextureDesc{
		Label:    label + ".decals.atlas",
		Width:    uint32(atlas.Rect.Dx()),
		Height:   uint32(atlas.Rect.Dy()),
		Format:   gpu.FormatRGBA8Unorm,
		Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
		Retained: retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: decal atlas: %w", err)
	}
	r.dev.WriteTexture(tex, gpu.TextureCopy{Texture: tex}, atlas.Pix, gpu.DataLayout{BytesPerRow: uint32(atlas.Stride), RowsPerImage: uint32(atlas.Rect.Dy())})
	r.decalAtlas = tex
	r.litDecals = true
	r.fixedTextureBytes += uint64(len(atlas.Pix))
	return nil
}

// decalAtlasImage returns img, or a white texel for a decal without a usable texture, as the overlay draws it.
func decalAtlasImage(img image.Image) image.Image {
	if img == nil || img.Bounds().Empty() {
		white := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		white.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		return white
	}
	return img
}

// packDecalAtlas places every non-nil image of imgs on shelves of a straight-alpha atlas no wider or taller than maxSide, each with a one-texel border repeating its edge so linear filtering at its edge reads only its own texels, and returns the atlas and each image's rectangle (empty for a nil image). When they do not fit it halves every image and tries again.
func packDecalAtlas(imgs []image.Image, maxSide int) (*image.NRGBA, []image.Rectangle) {
	src := make([]*image.NRGBA, len(imgs))
	for i, img := range imgs {
		if img == nil || img.Bounds().Empty() {
			continue
		}
		b := img.Bounds()
		n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(n, n.Rect, img, b.Min, draw.Src)
		src[i] = n
	}
	order := make([]int, 0, len(src))
	for i, s := range src {
		if s != nil {
			order = append(order, i)
		}
	}
	for {
		// Tallest first, then document order, so the layout is deterministic.
		slices.SortStableFunc(order, func(a, b int) int { return src[b].Rect.Dy() - src[a].Rect.Dy() })
		area, widest := 0, 0
		for _, i := range order {
			w, h := src[i].Rect.Dx()+2, src[i].Rect.Dy()+2
			area += w * h
			widest = max(widest, w)
		}
		width := 1
		for width < widest || width*width < area {
			width *= 2
		}
		width = min(width, maxSide)
		rects := make([]image.Rectangle, len(src))
		x, y, shelf, fits := 0, 0, 0, widest <= maxSide
		for _, i := range order {
			w, h := src[i].Rect.Dx()+2, src[i].Rect.Dy()+2
			if x+w > width {
				x, y, shelf = 0, y+shelf, 0
			}
			rects[i] = image.Rect(x+1, y+1, x+w-1, y+h-1)
			x += w
			shelf = max(shelf, h)
		}
		height := max(y+shelf, 1)
		if fits && height <= maxSide {
			atlas := image.NewNRGBA(image.Rect(0, 0, width, height))
			for _, i := range order {
				blitDecalTexture(atlas, rects[i], src[i])
			}
			return atlas, rects
		}
		for _, i := range order {
			s := src[i]
			half := image.NewNRGBA(image.Rect(0, 0, max(s.Rect.Dx()/2, 1), max(s.Rect.Dy()/2, 1)))
			xdraw.ApproxBiLinear.Scale(half, half.Rect, s, s.Rect, xdraw.Src, nil)
			src[i] = half
		}
	}
}

// blitDecalTexture copies s into dst at r and repeats its outermost texels one texel beyond r.
func blitDecalTexture(dst *image.NRGBA, r image.Rectangle, s *image.NRGBA) {
	w, h := s.Rect.Dx(), s.Rect.Dy()
	for y := -1; y <= h; y++ {
		sy := min(max(y, 0), h-1)
		for x := -1; x <= w; x++ {
			sx := min(max(x, 0), w-1)
			dst.SetNRGBA(r.Min.X+x, r.Min.Y+y, s.NRGBAAt(sx, sy))
		}
	}
}

// litDecalReceiver reports whether pr's part draws with a shader that applies lit decals in ShadingLit: a custom-shader part whose shader calls scene_decals on a renderer with lit decals (bindCustomExtraGroup), and every other part but an unlit-material one. The rest receive them through the unlit overlay instead.
func (r *Renderer) litDecalReceiver(pr *partRecord) bool {
	m := &pr.part.Material
	if m.Shader != nil || m.ShaderGraph != nil {
		return int(pr.matSlot) < len(r.materials) && r.materials[pr.matSlot] != nil && r.materials[pr.matSlot].customDecals
	}
	return !m.Unlit
}

// tagDecalOwner sets the decal owner tag in the encoded draw uniform dst of a part of object in the base Built, so scene_decals skips the decal that object declares; parts of other Builts and of objects without a lit decal keep visibility.y as it was.
func (r *Renderer) tagDecalOwner(dst []byte, object string, base bool) {
	if !base {
		return
	}
	if tag := r.decalOwners[object]; tag != 0 {
		vis := binary.LittleEndian.Uint32(dst[drawVisibilityYOffset:])
		binary.LittleEndian.PutUint32(dst[drawVisibilityYOffset:], vis|tag<<decalOwnerShift)
	}
}

// writeSceneDecals, called in lit shading on a renderer with lit decals, encodes the active lit decals, up to maxSceneDecals in document order, after the environment uniform, writing the buffer only when they changed, and records which decals the shaders take in r.decalInShader.
func (r *Renderer) writeSceneDecals() {
	b := r.decalUniform[:0]
	b = append(b, make([]byte, 16)...)
	n := 0
	r.decalInShader = slices.Grow(r.decalInShader[:0], len(r.decals))[:len(r.decals)]
	for i, d := range r.decals {
		r.decalInShader[i] = false
		slot := &r.decalSlots[i]
		if !slot.lit || !r.decalKeys[i].active || n == maxSceneDecals {
			continue
		}
		v := &d.Value
		box, ok := v.WorldToBox()
		alpha := v.EffectiveOpacity()
		if !ok || !(alpha > 0) {
			continue
		}
		r.decalInShader[i] = true
		n++
		for row := range 3 {
			b = appendF32s(b, box[row], box[4+row], box[8+row], box[12+row])
		}
		region := v.EffectiveRegion()
		albedo, normal := regionRect(slot.albedo, region), regionRect(slot.normal, region)
		b = appendF32s(b, albedo[:]...)
		b = appendF32s(b, normal[:]...)
		col := v.Albedo
		if col == 0 {
			col = core.RGB(0xffffff)
		}
		rgb := colorRGB(col)
		b = appendF32s(b, render3d.SRGBToLinearChannel(rgb.X), render3d.SRGBToLinearChannel(rgb.Y), render3d.SRGBToLinearChannel(rgb.Z), alpha)
		cosStart, cosEnd := v.AngleFadeCosines()
		depthFade := v.DepthFade
		if !(depthFade > 0) || math.IsInf(float64(depthFade), 0) {
			depthFade = 0
		}
		b = appendF32s(b, cosStart, cosEnd, min(depthFade, 1), 0)
		b = binary.LittleEndian.AppendUint32(b, v.LayerMask)
		b = binary.LittleEndian.AppendUint32(b, r.decalOwners[d.Object])
		b = append(b, make([]byte, 8)...)
	}
	binary.LittleEndian.PutUint32(b[0:], uint32(n))
	r.decalUniform = b
	if r.decalUploaded && slices.Equal(b, r.decalUniformPrev) {
		return
	}
	r.decalUniformPrev = append(r.decalUniformPrev[:0], b...)
	r.decalUploaded = true
	r.dev.WriteBuffer(r.envBuf, sceneEnvUniformSize, b)
}

// regionRect returns the part region, in a texture's own coordinates, of the atlas rectangle rect that holds the texture, so scene_decal_fetch's half-texel clamp keeps linear filtering inside the region; an empty rect, a decal without that texture, stays empty.
func regionRect(rect, region [4]float32) [4]float32 {
	if rect[2] == 0 {
		return rect
	}
	return [4]float32{rect[0] + region[0]*rect[2], rect[1] + region[1]*rect[3], region[2] * rect[2], region[3] * rect[3]}
}

func appendF32s(b []byte, vs ...float32) []byte {
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// sceneDecalOverlay reports whether the overlay draws decal i onto a receiver for which inShader reports whether its shader applies lit decals: every decal outside lit shading, and in it the decals the shaders do not take (unlit ones and those past maxSceneDecals) everywhere and the rest only where the shaders do not apply them.
func (r *Renderer) sceneDecalOverlay(i int, inShader bool) bool {
	if !r.decalLitMode {
		return true
	}
	return !r.decalInShader[i] || !inShader
}

// The lit decal variant of the PBR lightmap shader keeps render3d's bind groups and adds these bindings to its render3d.PBRLightmapGroup, after the lightmap's own three, since the pipeline already uses all four bind groups.
const (
	lightmapDecalEnvBinding     = 3
	lightmapDecalAtlasBinding   = 4
	lightmapDecalSamplerBinding = 5
	lightmapDecalDrawBinding    = 6
)

// sceneDecalEnvUniformWGSL declares the environment uniform as the shaders outside the scene bind group read it: SceneEnvUniform's own fields, which they skip, then the decals.
var sceneDecalEnvUniformWGSL = fmt.Sprintf(`struct SceneDecalEnvUniform {
	env_params: vec4<f32>,
	env_extra: vec4<f32>,
	env_viewport: vec4<f32>,
	decal_count: vec4<u32>,
	decals: array<SceneDecal, %d>,
}

`, maxSceneDecals)

// lightmapDecalBindingsWGSL declares the bindings the lit decal variant of the PBR lightmap shader adds: the environment uniform for its decals, the decal atlas and its sampler, and the part's draw uniform, whose visibility holds the receiver's render layer and decal owner tag.
var lightmapDecalBindingsWGSL = sceneDecalEnvUniformWGSL + fmt.Sprintf(`struct SceneDecalDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(%d) @binding(%d) var<uniform> scene_env: SceneDecalEnvUniform;
@group(%d) @binding(%d) var scene_decal_atlas: texture_2d<f32>;
@group(%d) @binding(%d) var scene_decal_samp: sampler;
@group(%d) @binding(%d) var<uniform> scene_decal_draw: SceneDecalDrawUniform;

`, render3d.PBRLightmapGroup, lightmapDecalEnvBinding,
	render3d.PBRLightmapGroup, lightmapDecalAtlasBinding,
	render3d.PBRLightmapGroup, lightmapDecalSamplerBinding,
	render3d.PBRLightmapGroup, lightmapDecalDrawBinding)

const (
	// sceneDecalLightmapStagesWGSL starts the PBR lightmap shaders' stages, before which withSceneDecalsLightmapWGSL declares the decals.
	sceneDecalLightmapStagesWGSL = "\nstruct PBRLightmapVertexIn {"
	// sceneDecalLightmapIndirectWGSL starts the PBR lightmap fragment stage's lighting, after its final shading normal n, before which withSceneDecalsLightmapWGSL applies the decals.
	sceneDecalLightmapIndirectWGSL = "\tvar indirect_irradiance = lights.ambient.xyz;\n"
)

// withSceneDecalsLightmapWGSL turns a render3d PBR lightmap shader into its lit decal variant: before the baked and dynamic light, scene_decals replaces the base color both light and the shading normal, fading on geom_n, so the baked lightmap darkens a decal in a baked shadow as it darkens the surface.
func withSceneDecalsLightmapWGSL(src string) (string, error) {
	stages := strings.Index(src, sceneDecalLightmapStagesWGSL)
	if stages < 0 {
		return "", fmt.Errorf("scenemodel: lit decal lightmap shader: no %q", sceneDecalLightmapStagesWGSL)
	}
	i := strings.Index(src, sceneDecalLightmapIndirectWGSL)
	if i < stages || strings.Count(src, sceneDecalLightmapIndirectWGSL) != 1 {
		return "", fmt.Errorf("scenemodel: lit decal lightmap shader: want one %q in the stages", sceneDecalLightmapIndirectWGSL)
	}
	rest := src[i:]
	if !strings.Contains(rest, "base_color.rgb") {
		return "", fmt.Errorf("scenemodel: lit decal lightmap shader: no base_color.rgb after %q", sceneDecalLightmapIndirectWGSL)
	}
	call := "\tlet sd = scene_decals(in.world_pos, n, geom_n, base_color.rgb, scene_decal_draw.visibility.x, (scene_decal_draw.visibility.y & 0x7fffffffu) >> " + decalOwnerShiftWGSL + ");\n\tn = sd.n;\n"
	stages++
	return src[:stages] + sceneDecalTypesWGSL + lightmapDecalBindingsWGSL + sceneDecalFuncsWGSL("scene_decal_samp", "scene_env.decal_count.x") + src[stages:i] + call + strings.ReplaceAll(rest, "base_color.rgb", "sd.rgb"), nil
}

// ensureLightmapDecalLayout creates, on a renderer with lit decals, the render3d.PBRLightmapGroup layout of the lit decal lightmap pipelines: render3d.PBRLightmapBindGroupLayout's entries followed by the decal bindings.
func (r *Renderer) ensureLightmapDecalLayout() error {
	if !r.litDecals || r.lmDecalLayout != nil {
		return nil
	}
	layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: r.label + ".lm.decals",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: render3d.PBRLightmapUniformBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: render3d.PBRLightmapTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: render3d.PBRLightmapSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: lightmapDecalEnvBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: lightmapDecalAtlasBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: lightmapDecalSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: lightmapDecalDrawBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		return fmt.Errorf("scenemodel: lit decal lightmap layout: %w", err)
	}
	r.lmDecalLayout = layout
	return nil
}

// newLightmapPipeline creates the PBR lightmap pipeline opts describes: render3d.NewPBRLightmapPipeline's, or on a renderer with lit decals the same pipeline compiled from its lit decal variant, with r.lmDecalLayout at render3d.PBRLightmapGroup.
func (r *Renderer) newLightmapPipeline(opts render3d.PBRLightmapPipelineOptions) (*gpu.Pipeline, error) {
	if !r.litDecals {
		return render3d.NewPBRLightmapPipeline(nil, r.dev, r.cam.Layout(), r.lmLightBuf.Layout(), r.lmMatDefaults.Layout(), r.lmLayout, opts)
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = r.dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	linear := opts.LinearOutput || colorFmt.IsSRGB()
	var src string
	vertexLayout := render3d.LightmapVertexLayout()
	switch {
	case opts.VertexColors && linear:
		src = render3d.PBRLightmapColoredLinearWGSL()
		vertexLayout = render3d.ColoredLightmapVertexLayout()
	case opts.VertexColors:
		src = render3d.PBRLightmapColoredWGSL()
		vertexLayout = render3d.ColoredLightmapVertexLayout()
	case linear:
		src = render3d.PBRLightmapLinearWGSL()
	default:
		src = render3d.PBRLightmapWGSL()
	}
	src, err := withSceneDecalsLightmapWGSL(src)
	if err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: compile lit decal lightmap shader: %w", err)
	}
	target := gpu.ColorTargetState{Format: colorFmt, WriteMask: gpu.ColorWriteAll}
	if opts.AlphaMode == render3d.AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.CullFront {
		cull = gpu.CullFront
	} else if opts.DoubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if opts.Mirrored {
		frontFace = gpu.FrontCW
	}
	desc := gpu.PipelineDesc{
		Label:         opts.Label + ".decals",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{render3d.CameraGroup: r.cam.Layout(), render3d.LightGroup: r.lmLightBuf.Layout(), render3d.PBRLightmapMaterialGroup: r.lmMatDefaults.Layout(), render3d.PBRLightmapGroup: r.lmDecalLayout},
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   max(opts.SampleCount, 1),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{Format: opts.DepthFormat, DepthWrite: opts.AlphaMode != render3d.AlphaBlend, DepthCompare: gpu.CompareLess}
		if opts.DepthWrite != nil {
			desc.DepthStencil.DepthWrite = *opts.DepthWrite
		}
		if opts.NoDepthTest {
			desc.DepthStencil.DepthCompare = gpu.CompareAlways
		}
	}
	return r.dev.CreatePipeline(nil, desc)
}

// newLightmapDecalGroup creates, on a renderer with lit decals, the render3d.PBRLightmapGroup bind group the lit decal lightmap pipelines draw part pd with: lm's uniform buffer, its lightmap texture and sampler (r.lmDefaultSamp when lm has none), then the environment uniform with the decals, the decal atlas, r.lmDefaultSamp, which filters linearly and clamps, and pd's draw uniform. It returns nil without lit decals.
func (r *Renderer) newLightmapDecalGroup(label string, pd *partDraw, lm render3d.PBRLightmap) (*gpu.BindGroup, error) {
	if !r.litDecals {
		return nil, nil
	}
	samp := lm.LightmapSampler
	if samp == nil {
		samp = r.lmDefaultSamp
	}
	group, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  label + ".decals",
		Layout: r.lmDecalLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: render3d.PBRLightmapUniformBinding, Buffer: pd.lm.UniformBuffer(), Size: render3d.PBRLightmapUniformSize},
			{Binding: render3d.PBRLightmapTextureBinding, Texture: lm.Lightmap.Texture()},
			{Binding: render3d.PBRLightmapSamplerBinding, Sampler: samp.Sampler()},
			{Binding: lightmapDecalEnvBinding, Buffer: r.envBuf, Size: r.envUniformSize()},
			{Binding: lightmapDecalAtlasBinding, Texture: r.decalAtlas},
			{Binding: lightmapDecalSamplerBinding, Sampler: r.lmDefaultSamp.Sampler()},
			{Binding: lightmapDecalDrawBinding, Buffer: pd.drawBuf, Size: render3d.PBRDrawUniformSize},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: lit decal lightmap bind group: %w", err)
	}
	return group, nil
}

// A custom WGSL shader takes lit decals by calling scene_decals, or scene_decals_draw, with its own position, normal and base color before its own lighting, and a Kage shader by calling the builtin sceneDecals, which render3d translates to scene_decals_draw. Only a shader whose source calls one of them is changed: on a renderer with lit decals it compiles with the decals bound at customDecalGroup, the group render3d.CustomShaderDesc leaves to the caller (ExtraLayout), and otherwise, as in Build's compile check, with a stub that returns the color and normal unchanged.
const (
	customDecalGroup          = 3
	customDecalEnvBinding     = 0
	customDecalAtlasBinding   = 1
	customDecalSamplerBinding = 2
)

// wgslCallsSceneDecals matches a call of scene_decals or scene_decals_draw in comment-stripped WGSL source.
var wgslCallsSceneDecals = regexp.MustCompile(`\bscene_decals(_draw)?\s*\(`)

// kageCallsSceneDecals matches a call of the Kage builtin sceneDecals, and kageDeclaresSceneDecals a helper function of that name, which takes its place, in comment-stripped Kage source.
var (
	kageCallsSceneDecals    = regexp.MustCompile(`\bsceneDecals\s*\(`)
	kageDeclaresSceneDecals = regexp.MustCompile(`\bfunc\s+sceneDecals\s*\(`)
)

// customShaderCallsSceneDecals reports whether cs is a WGSL shader whose source calls scene_decals or scene_decals_draw outside comments, or a Kage shader whose source calls the builtin sceneDecals outside comments.
func customShaderCallsSceneDecals(cs *CustomShader) bool {
	if cs == nil {
		return false
	}
	switch cs.Language {
	case render3d.ShaderWGSL:
		return wgslCallsSceneDecals.MatchString(stripWGSLComments(cs.Source))
	case render3d.ShaderKage:
		src := stripWGSLComments(cs.Source)
		return kageCallsSceneDecals.MatchString(src) && !kageDeclaresSceneDecals.MatchString(src)
	}
	return false
}

// sceneDecalsDrawWGSL is scene_decals_draw, which takes the receiver's render layer and decal owner tag from visibility, the PBRDrawUniform field a custom shader declares at group 2, and fades on n.
var sceneDecalsDrawWGSL = `fn scene_decals_draw(world_pos: vec3<f32>, n: vec3<f32>, rgb: vec3<f32>, visibility: vec4<u32>) -> SceneDecalSurface {
	return scene_decals(world_pos, n, n, rgb, visibility.x, (visibility.y & 0x7fffffffu) >> ` + decalOwnerShiftWGSL + `);
}

`

// customSceneDecalsWGSL declares, for a custom shader on a renderer with lit decals, the decal types, the environment uniform, the atlas and a sampler at customDecalGroup, scene_decals and scene_decals_draw.
var customSceneDecalsWGSL = sceneDecalTypesWGSL + sceneDecalEnvUniformWGSL + fmt.Sprintf(`@group(%d) @binding(%d) var<uniform> scene_env: SceneDecalEnvUniform;
@group(%d) @binding(%d) var scene_decal_atlas: texture_2d<f32>;
@group(%d) @binding(%d) var scene_decal_samp: sampler;

`, customDecalGroup, customDecalEnvBinding,
	customDecalGroup, customDecalAtlasBinding,
	customDecalGroup, customDecalSamplerBinding) + sceneDecalFuncsWGSL("scene_decal_samp", "scene_env.decal_count.x") + sceneDecalsDrawWGSL

// customSceneDecalsStubWGSL declares the decal types, scene_decals and scene_decals_draw for a custom shader without lit decals: both return rgb and n unchanged.
var customSceneDecalsStubWGSL = sceneDecalTypesWGSL + `fn scene_decals(world_pos: vec3<f32>, n: vec3<f32>, fade_n: vec3<f32>, rgb: vec3<f32>, layer: u32, owner: u32) -> SceneDecalSurface {
	var s: SceneDecalSurface;
	s.rgb = rgb;
	s.n = n;
	return s;
}

` + sceneDecalsDrawWGSL

// withCustomSceneDecals adds the decal declarations to desc when its shader calls scene_decals: the real ones reading the decals through layout at customDecalGroup when layout is not nil, the stub otherwise. A WGSL shader gets them prepended to its source, and withCustomSceneDecals returns the number of lines it prepended, which customSceneDecalsErr takes off an error's line; a Kage shader gets them as its Prelude, after the declarations its translation generates, and render3d reports errors on its own lines. A shader that does not call scene_decals keeps desc unchanged.
func withCustomSceneDecals(desc *render3d.CustomShaderDesc, cs *CustomShader, layout *gpu.BindGroupLayout) int {
	if !customShaderCallsSceneDecals(cs) {
		return 0
	}
	prelude := customSceneDecalsStubWGSL
	if layout != nil {
		prelude = customSceneDecalsWGSL
		desc.ExtraLayout = layout
	}
	if cs.Language == render3d.ShaderKage {
		desc.Prelude = prelude
		return 0
	}
	desc.Source = prelude + desc.Source
	return strings.Count(prelude, "\n")
}

// customSceneDecalsErr makes err's shader line, when it is a *render3d.CustomMaterialError, a line of the shader's own source rather than of the source withCustomSceneDecals prepended lines to, dropping the position of an error in those lines.
func customSceneDecalsErr(err error, lines int) error {
	var ce *render3d.CustomMaterialError
	if lines == 0 || !errors.As(err, &ce) || ce.Line <= 0 {
		return err
	}
	if ce.Line > lines {
		ce.Line -= lines
	} else {
		ce.Line, ce.Column = 0, 0
	}
	return err
}

// customDecalLayoutFor returns the customDecalGroup layout a custom material compiles with: nil unless the renderer has lit decals and cs calls scene_decals. It creates the layout and its two bind groups the first time: customDecalGroup binds the environment uniform with the decals, and customDecalOffGroup a zeroed buffer of the same size, which holds no decals, for the shadings in which the overlay draws every decal.
func (r *Renderer) customDecalLayoutFor(cs *CustomShader) (*gpu.BindGroupLayout, error) {
	if !r.litDecals || !customShaderCallsSceneDecals(cs) {
		return nil, nil
	}
	if r.customDecalLayout != nil {
		return r.customDecalLayout, nil
	}
	layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: r.label + ".custom.decals",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: customDecalEnvBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: customDecalAtlasBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: customDecalSamplerBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: custom shader decal layout: %w", err)
	}
	size := r.envUniformSize()
	off, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{Label: r.label + ".custom.decals.off", Size: size, Usage: gpu.UsageUniform | gpu.UsageCopyDst, Retained: r.opts.Retained})
	if err != nil {
		_ = layout.Close()
		return nil, fmt.Errorf("scenemodel: custom shader decal buffer: %w", err)
	}
	r.dev.WriteBuffer(off, 0, make([]byte, size))
	group := func(label string, buf *gpu.Buffer) (*gpu.BindGroup, error) {
		return r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  label,
			Layout: layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: customDecalEnvBinding, Buffer: buf, Size: size},
				{Binding: customDecalAtlasBinding, Texture: r.decalAtlas},
				{Binding: customDecalSamplerBinding, Sampler: r.ssaoSampler},
			},
		})
	}
	on, err := group(r.label+".custom.decals", r.envBuf)
	if err != nil {
		_ = errors.Join(off.Close(), layout.Close())
		return nil, fmt.Errorf("scenemodel: custom shader decal group: %w", err)
	}
	offGroup, err := group(r.label+".custom.decals.off", off)
	if err != nil {
		_ = errors.Join(on.Close(), off.Close(), layout.Close())
		return nil, fmt.Errorf("scenemodel: custom shader decal group: %w", err)
	}
	r.customDecalLayout, r.customDecalGroup, r.customDecalOffGroup, r.customDecalOffBuf = layout, on, offGroup, off
	return layout, nil
}

// bindCustomExtraGroup binds, before a custom material of sm draws, its group 3: the scene bind group at customSceneGroup when sm's shader calls the scene include, which skips the decals outside ShadingLit itself; otherwise the decals at customDecalGroup when sm's shader takes them, the scene's in ShadingLit, where the shaders apply them, and none in the other shadings, where the overlay draws them.
func (r *Renderer) bindCustomExtraGroup(pass *gpu.RenderPass, sm *sharedMaterial) {
	if sm.customScene {
		pass.SetBindGroup(customSceneGroup, r.sceneGroup)
		return
	}
	if sm.customDesc.ExtraLayout == nil || r.customDecalGroup == nil {
		return
	}
	if r.decalLitMode {
		pass.SetBindGroup(customDecalGroup, r.customDecalGroup)
	} else {
		pass.SetBindGroup(customDecalGroup, r.customDecalOffGroup)
	}
}

// closeCustomDecals releases what customDecalLayoutFor created.
func (r *Renderer) closeCustomDecals() error {
	var err error
	for _, g := range []*gpu.BindGroup{r.customDecalGroup, r.customDecalOffGroup} {
		if g != nil {
			err = errors.Join(err, g.Close())
		}
	}
	if r.customDecalOffBuf != nil {
		err = errors.Join(err, r.customDecalOffBuf.Close())
	}
	if r.customDecalLayout != nil {
		err = errors.Join(err, r.customDecalLayout.Close())
	}
	r.customDecalLayout, r.customDecalGroup, r.customDecalOffGroup, r.customDecalOffBuf = nil, nil, nil, nil
	return err
}
