package scenemodel

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	xdraw "golang.org/x/image/draw"
)

// Lit decals are projected per pixel inside the lit part, toon and terrain shaders, which take the decal's color as the surface's base color and its normal map as the surface's normal before lighting, the clustered approach of forward renderers such as Godot 4's. The decals live in an array after the scene environment uniform and their textures in one atlas, so the shaders need a single extra binding. Only a renderer whose base Built has a lit decal compiles these shader variants; every other renderer keeps the shaders, layouts and images it had without decals.
const (
	// maxSceneDecals is how many decals the lit shaders take; later decals in document order fall back to the unlit overlay.
	maxSceneDecals = 64
	// sceneDecalStride is the byte size of one SceneDecal in sceneDecalsWGSL.
	sceneDecalStride = 128
	// sceneDecalsUniformSize is the byte size of the decal count and array that follow SceneEnvUniform's own fields.
	sceneDecalsUniformSize = 16 + maxSceneDecals*sceneDecalStride
	// sceneDecalAtlasBinding is the scene bind group binding of the decal atlas, after the cascaded shadow map's uniforms.
	sceneDecalAtlasBinding = sceneCSMBinding + 1
	// defaultDecalAtlasSide bounds the atlas when the device reports no texture size limit.
	defaultDecalAtlasSide = 4096
)

// sceneDecalsWGSL declares the decal atlas and scene_decals, which blends every decal whose box holds world_pos into the base color rgb and the shading normal n, in document order. fade_n is the geometric normal the angle fade compares with the projection axis; layer and owner are the receiver's render layer and objectIDHash, so a decal skips receivers outside its layer mask and the object that declares it. It samples the atlas with ssao_samp, which filters linearly and clamps, at mip level 0 since it runs in non-uniform control flow, and clamps each lookup to its texture's rectangle.
var sceneDecalsWGSL = fmt.Sprintf(`@group(%d) @binding(%d) var scene_decal_atlas: texture_2d<f32>;

fn scene_decal_fetch(rect: vec4<f32>, uv: vec2<f32>, half_texel: vec2<f32>) -> vec4<f32> {
	return textureSampleLevel(scene_decal_atlas, ssao_samp, rect.xy + clamp(uv * rect.zw, half_texel, rect.zw - half_texel), 0.0);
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
	let count = min(scene_env.decal_count.x, %du);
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

`, render3d.LightGroup, sceneDecalAtlasBinding, maxSceneDecals)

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
const sceneDecalTerrainLitWGSL = "\tlet lit = shade_pbr_clustered_layered_spots_ao(in.world_pos, n, view_dir, blend_albedo,"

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

// withSceneDecalsWGSL turns a lit part or toon shader into its lit decal variant: just before the fragment stage's view direction, scene_decals replaces the base color the stage lights with and its shading normal, fading on geom_n where the stage has one (the normal before normal mapping) and on n otherwise.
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
	call := "\tlet sd = scene_decals(in.world_pos, n, " + fadeN + ", base.rgb, pbr_draw.visibility.x, pbr_draw.visibility.z);\n\tn = sd.n;\n"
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
	src = strings.Replace(src, sceneDecalTerrainLitWGSL, "\tlet sd = scene_decals(in.world_pos, n, geom_n, blend_albedo, 1u, 0u);\n\tlet lit = shade_pbr_clustered_layered_spots_ao(in.world_pos, sd.n, view_dir, sd.rgb,", 1)
	return withSceneDecalEnvWGSL(src)
}

// litShaderModule compiles the lit part or toon shader src, as its lit decal variant when the renderer has lit decals.
func (r *Renderer) litShaderModule(src string) (*gpu.ShaderModule, error) {
	if r.litDecals {
		var err error
		if src, err = withSceneDecalsWGSL(src); err != nil {
			return nil, err
		}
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
	decals := r.built.Decals
	r.decalSlots = make([]sceneDecalSlot, len(decals))
	var imgs []image.Image
	for i, d := range decals {
		if d == nil || d.Doc.Unlit {
			continue
		}
		r.decalSlots[i].lit = true
		imgs = append(imgs, decalAtlasImage(d.Texture), d.Normal)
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

// litDecalReceiver reports whether pr's part draws with a shader that applies lit decals in ShadingLit; a lightmapped, custom-shader, unlit-material or transmissive part receives them through the unlit overlay instead.
func (r *Renderer) litDecalReceiver(pr *partRecord) bool {
	m := &pr.part.Material
	if m.Unlit || m.Shader != nil || pr.trans {
		return false
	}
	return pr.draw.lm == nil || pr.lmMesh == nil || pr.lmMat == nil
}

// writeSceneDecals, called in lit shading on a renderer with lit decals, encodes the active lit decals, up to maxSceneDecals in document order, after the environment uniform, writing the buffer only when they changed, and records which decals the shaders take in r.decalInShader.
func (r *Renderer) writeSceneDecals() {
	b := r.decalUniform[:0]
	b = append(b, make([]byte, 16)...)
	n := 0
	r.decalInShader = slices.Grow(r.decalInShader[:0], len(r.built.Decals))[:len(r.built.Decals)]
	for i, d := range r.built.Decals {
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
		b = appendF32s(b, slot.albedo[:]...)
		b = appendF32s(b, slot.normal[:]...)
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
		b = binary.LittleEndian.AppendUint32(b, objectIDHash(d.Object))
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
