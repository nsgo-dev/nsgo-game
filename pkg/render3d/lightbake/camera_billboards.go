package lightbake

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// cameraBillboards appends to scene what Renderer draws of built's labels, sprites and fur as cam sees them: each visible label and sprite as an unlit overlay quad turned toward cam, and each visible fur as its strands' ribbons turned toward cam, shadow-only fur included. panorama is the mapping that replaces cam's projection, if any. With hair set it collects the furs in scene.furs instead, to be traced as curves.
func cameraBillboards(scene *Scene, built *scenemodel.Built, cam *scene3d.Camera, panorama CameraPanorama, hair bool, caches *cameraCaches) error {
	if cam == nil {
		return nil
	}
	for _, l := range built.Labels3D {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		lab, ok := l.Value()
		if !ok {
			continue
		}
		if sm, ok := labelOverlay(lab, panorama.facing(cam, lab.Position)); ok {
			sm.Object, sm.rays, sm.source = l.Object, l.Rays, meshSource{owner: l}
			scene.Meshes = append(scene.Meshes, sm)
		}
	}
	for _, s := range built.Sprites3D {
		if s == nil || s.Node == nil || !s.Node.EffectiveVisible() || !s.Node.EffectiveEnabled() {
			continue
		}
		spr, ok := s.ValueFor(cam)
		if !ok {
			continue
		}
		img := s.Texture.Image
		if img == nil && s.Texture.KTX2 != nil {
			if img, ok = caches.ktx2[s.Texture]; !ok {
				dec, err := ktx2.DecodeRGBA(s.Texture.KTX2.Bytes, 0)
				if err != nil {
					return fmt.Errorf("lightbake: object %q sprite3d texture %s: decode KTX2: %w", s.Object, s.Texture.Name, err)
				}
				img = dec
				caches.ktx2[s.Texture] = img
			}
		}
		if img == nil {
			continue
		}
		b := img.Bounds()
		spr.TextureWidth, spr.TextureHeight = b.Dx(), b.Dy()
		inst, ok := spr.Instance()
		if !ok {
			continue
		}
		sampler := s.Texture.Sampler
		mat := overlayMaterial(inst.Color)
		mat.BaseColorTexture = img
		mat.Samplers.BaseColor = &sampler
		u0, v0, u1, v1 := inst.UVRect[0], inst.UVRect[1], inst.UVRect[2], inst.UVRect[3]
		if u0 == 0 && v0 == 0 && u1 == 0 && v1 == 0 {
			u1, v1 = 1, 1
		}
		if inst.FlipH {
			u0, u1 = u1, u0
		}
		if inst.FlipV {
			v0, v1 = v1, v0
		}
		right, up, normal := billboardAxes(inst.Mode, inst.Center, inst.Rotation, inst.Axis, inst.Orientation, panorama.facing(cam, inst.Center))
		center := inst.Center.Sub(right.Scale(inst.Size.X * inst.Pivot.X)).Sub(up.Scale(inst.Size.Y * inst.Pivot.Y))
		mesh, ok := quadMesh(center, right.Scale(inst.Size.X), up.Scale(inst.Size.Y), normal, [4]float32{u0, v0, u1, v1})
		if !ok {
			continue
		}
		scene.Meshes = append(scene.Meshes, StaticMesh{Object: s.Object, Mesh: mesh, World: math3d.Mat4Identity(), Material: mat, rays: s.Rays, source: meshSource{owner: s}})
	}
	for _, f := range built.Furs {
		if f == nil || f.Node == nil || !f.Node.EffectiveVisible() || !f.Node.EffectiveEnabled() || f.Strands.Count() == 0 {
			continue
		}
		if hair {
			if f.Rays.ShadowCatcher {
				// A catcher is lit again in a scene of catchers alone, which only triangles can make up.
				return fmt.Errorf("lightbake: fur %q cannot be a shadow catcher when traced as hair fibers; render it without Hair", f.Object)
			}
			fur := furCurves(f)
			if caches.vertices != nil {
				// A simulated fur writes its strands in place.
				fur.strands.Points = freezeArray(caches.vertices, caches.pose, fur.strands.Points, fur.strands.Points)
			}
			scene.furs = append(scene.furs, fur)
			continue
		}
		if sm, ok := furRibbons(f, cam); ok {
			sm.source = meshSource{owner: f}
			scene.Meshes = append(scene.Meshes, sm)
		}
	}
	return nil
}

// overlayMaterial is the unlit material of a label or sprite colored c (sRGB with straight alpha), composited over what lies behind it by its alpha and casting no shadow, as the rasterizer blends billboards in its transparent pass and leaves them out of its shadow pass.
func overlayMaterial(c core.Color) Material {
	col := uint32(c)
	if col == 0 {
		col = 0xffffffff
	}
	ensureSRGB8LUT()
	return Material{
		BaseColor:   math3d.Vec3{X: srgb8ToLinearLUT[col>>24&0xff], Y: srgb8ToLinearLUT[col>>16&0xff], Z: srgb8ToLinearLUT[col>>8&0xff]},
		Alpha:       float32(col&0xff) / 255,
		AlphaMode:   render3d.AlphaBlend,
		Unlit:       true,
		DoubleSided: true,
		overlay:     true,
	}
}

// billboardAxes returns the right, up and normal axes the rasterizer's billboard vertex shader (bb_compute_axes) gives a quad of mode centered at center, rolled by rot, turning about axis when axial and held at orient when fixed, as cam sees it.
func billboardAxes(mode render3d.BillboardMode, center math3d.Vec3, rot float32, axis math3d.Vec3, orient math3d.Quat, cam *scene3d.Camera) (right, up, normal math3d.Vec3) {
	back := safeNorm(cam.Forward().Neg(), math3d.Vec3UnitZ())
	camRight := safeNorm(cam.Up().Cross(back), safeNorm(cam.Right(), math3d.Vec3Right()))
	camUp := back.Cross(camRight)
	toCam := back
	if cam.Projection.Kind != scene3d.ProjectionOrthographic {
		toCam = safeNorm(cam.Pos.Sub(center), back)
	}
	right, up, normal = camRight, camUp, back
	roll := func() {
		if rot != 0 {
			s, c := math.Sincos(float64(rot))
			sf, cf := float32(s), float32(c)
			right, up = right.Scale(cf).Add(up.Scale(sf)), up.Scale(cf).Sub(right.Scale(sf))
		}
	}
	switch mode {
	case render3d.BillboardFixed:
		q := math3d.QuatIdentity()
		if l2 := orient.LenSq(); l2 > 1e-12 {
			q = orient.Norm()
		}
		right, up, normal = q.RotateVec3(math3d.Vec3Right()), q.RotateVec3(math3d.Vec3Up()), q.RotateVec3(math3d.Vec3UnitZ())
		roll()
	case render3d.BillboardAxial:
		ax := safeNorm(axis, math3d.Vec3Up())
		for _, cand := range [...]math3d.Vec3{toCam, back, camUp, camRight} {
			if n := cand.Sub(ax.Scale(cand.Dot(ax))); n.LenSq() > 1e-12 {
				normal = n.Norm()
				up = ax
				right = ax.Cross(normal)
				break
			}
		}
	case render3d.BillboardViewPoint:
		normal = toCam
		r := camUp.Cross(normal)
		if r.LenSq() <= 1e-12 {
			r = camRight.Sub(normal.Scale(camRight.Dot(normal)))
		}
		right = safeNorm(r, camRight)
		up = normal.Cross(right)
		roll()
	default:
		roll()
	}
	return right, up, normal
}

// safeNorm returns v normalized, or fallback when v is too short to normalize.
func safeNorm(v, fallback math3d.Vec3) math3d.Vec3 {
	if v.LenSq() > 1e-12 {
		return v.Norm()
	}
	return fallback
}

// quadMesh returns the quad centered at center spanning right and up, facing normal, with the rasterizer's unit-quad texture coordinates mapped into uvRect (u0, v0, u1, v1): (u0, v1) at the bottom-left corner and (u1, v0) at the top-right. It reports false when a corner is not finite.
func quadMesh(center, right, up, normal math3d.Vec3, uvRect [4]float32) (render3d.Mesh, bool) {
	hr, hu := right.Scale(0.5), up.Scale(0.5)
	pos := []math3d.Vec3{
		center.Sub(hr).Sub(hu),
		center.Add(hr).Sub(hu),
		center.Add(hr).Add(hu),
		center.Sub(hr).Add(hu),
	}
	for _, p := range pos {
		if !p.IsFinite() {
			return render3d.Mesh{}, false
		}
	}
	u0, v0, u1, v1 := uvRect[0], uvRect[1], uvRect[2], uvRect[3]
	return render3d.Mesh{
		Positions: pos,
		Normals:   []math3d.Vec3{normal, normal, normal, normal},
		UVs:       []math3d.Vec2{{X: u0, Y: v1}, {X: u1, Y: v1}, {X: u1, Y: v0}, {X: u0, Y: v0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}, true
}

// labelPixelsPerTexel is how many image pixels labelOverlay rasterizes per atlas texel a glyph covers, so the path tracer's samples resolve the glyph edges finer than the atlas does.
const labelPixelsPerTexel = 2

// maxLabelImageSize bounds each side of the image labelOverlay rasterizes a label into.
const maxLabelImageSize = 2048

// labelOverlay rasterizes lab's glyph quads, laid out facing cam, into one image with the rasterizer's distance-field shading (sdf_eval_glyph), each glyph composited over those before it, and returns the overlay quad that shows it. It reports false when lab lays out no glyphs.
func labelOverlay(lab render3d.Label3D, cam *scene3d.Camera) (StaticMesh, bool) {
	quads := lab.AppendQuads(nil, cam)
	font := lab.Font
	if len(quads) == 0 || font == nil || !(font.DistanceRange > 0) {
		return StaticMesh{}, false
	}
	mode := render3d.BillboardViewPlane
	if quads[0].Facing == text.FacingFixed {
		mode = render3d.BillboardFixed
	}
	right, up, normal := billboardAxes(mode, quads[0].Center, 0, math3d.Vec3{}, quads[0].Rot, cam)
	// Every glyph quad of a label shares its anchor and plane; find the rectangle they cover in that plane, and the atlas texels per world unit.
	x0, y0 := float32(math.Inf(1)), float32(math.Inf(1))
	x1, y1 := float32(math.Inf(-1)), float32(math.Inf(-1))
	var texelsPerUnit float32
	pages := make(map[int]*image.NRGBA)
	for _, q := range quads {
		if !(q.Size.X > 0) || !(q.Size.Y > 0) {
			continue
		}
		page, ok := pages[q.Page]
		if !ok {
			page = font.PageImage(q.Page)
			pages[q.Page] = page
		}
		if page == nil {
			continue
		}
		cx, cy := -q.Size.X*q.Pivot.X, -q.Size.Y*q.Pivot.Y
		x0, x1 = min(x0, cx-q.Size.X/2), max(x1, cx+q.Size.X/2)
		y0, y1 = min(y0, cy-q.Size.Y/2), max(y1, cy+q.Size.Y/2)
		b := page.Bounds()
		texelsPerUnit = max(texelsPerUnit, abs32(q.UVRect[2]-q.UVRect[0])*float32(b.Dx())/q.Size.X, abs32(q.UVRect[3]-q.UVRect[1])*float32(b.Dy())/q.Size.Y)
	}
	if !(x1 > x0) || !(y1 > y0) || !(texelsPerUnit > 0) {
		return StaticMesh{}, false
	}
	ppu := texelsPerUnit * labelPixelsPerTexel
	ppu = min(ppu, maxLabelImageSize/(x1-x0), maxLabelImageSize/(y1-y0))
	w, h := max(int(math.Ceil(float64((x1-x0)*ppu))), 1), max(int(math.Ceil(float64((y1-y0)*ppu))), 1)
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	ensureSRGB8LUT()
	linear := func(c core.Color) (math3d.Vec3, float32) {
		v := uint32(c)
		return math3d.Vec3{X: srgb8ToLinearLUT[v>>24&0xff], Y: srgb8ToLinearLUT[v>>16&0xff], Z: srgb8ToLinearLUT[v>>8&0xff]}, float32(v&0xff) / 255
	}
	for py := range h {
		y := y1 - (float32(py)+0.5)/ppu
		for px := range w {
			x := x0 + (float32(px)+0.5)/ppu
			var acc math3d.Vec3
			var accA float32
			for qi := range quads {
				q := &quads[qi]
				page := pages[q.Page]
				if page == nil || !(q.Size.X > 0) || !(q.Size.Y > 0) {
					continue
				}
				qx := (x+q.Size.X*q.Pivot.X)/q.Size.X + 0.5
				qy := (y+q.Size.Y*q.Pivot.Y)/q.Size.Y + 0.5
				if qx < 0 || qx > 1 || qy < 0 || qy > 1 {
					continue
				}
				uv := math3d.Vec2{X: q.UVRect[0] + (q.UVRect[2]-q.UVRect[0])*qx, Y: q.UVRect[1] + (q.UVRect[3]-q.UVRect[1])*(1-qy)}
				b := page.Bounds()
				// The atlas coordinates one image pixel spans, which the shader takes from screen-space derivatives.
				deriv := math3d.Vec2{X: max(abs32(q.UVRect[2]-q.UVRect[0])/(q.Size.X*ppu), 1e-6), Y: max(abs32(q.UVRect[3]-q.UVRect[1])/(q.Size.Y*ppu), 1e-6)}
				rgb, a := sdfGlyph(page, font, uv, deriv, float32(b.Dx()), float32(b.Dy()), q, linear)
				acc = rgb.Scale(a).Add(acc.Scale(1 - a))
				accA = a + accA*(1-a)
			}
			if accA <= 1e-5 {
				continue
			}
			c := acc.Scale(1 / accA)
			img.SetNRGBA(px, py, color.NRGBA{
				R: srgbByte(c.X), G: srgbByte(c.Y), B: srgbByte(c.Z),
				A: uint8(math.Round(float64(math3d.Clamp(accA, 0, 1) * 255))),
			})
		}
	}
	center := quads[0].Center.Add(right.Scale((x0 + x1) / 2)).Add(up.Scale((y0 + y1) / 2))
	mesh, ok := quadMesh(center, right.Scale(x1-x0), up.Scale(y1-y0), normal, [4]float32{0, 0, 1, 1})
	if !ok {
		return StaticMesh{}, false
	}
	mat := overlayMaterial(0)
	mat.BaseColorTexture = img
	mat.Samplers.BaseColor = &render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressU: gpu.AddressClampToEdge, AddressV: gpu.AddressClampToEdge}
	return StaticMesh{Mesh: mesh, World: math3d.Mat4Identity(), Material: mat}, true
}

// sdfGlyph evaluates glyph quad q at atlas coordinate uv as the rasterizer's sdf_eval_glyph does, with deriv the atlas coordinates one pixel spans: the linear fill or outline color and its coverage times alpha.
func sdfGlyph(page *image.NRGBA, font *text.SDFFont, uv, deriv math3d.Vec2, aw, ah float32, q *text.WorldQuad, linear func(core.Color) (math3d.Vec3, float32)) (math3d.Vec3, float32) {
	t := sampleNRGBABilinear(page, uv)
	edge, outer := t[0], t[0]
	switch font.Field {
	case text.FieldMTSDF:
		edge, outer = median3(t[0], t[1], t[2]), t[3]
	case text.FieldMSDF:
		edge = median3(t[0], t[1], t[2])
		outer = edge
	}
	distRange := max(font.DistanceRange, 1e-4)
	on := 0.5 - font.DistanceRangeMiddle/distRange
	unitX, unitY := distRange/max(aw, 1), distRange/max(ah, 1)
	pxRange := max(0.5*(unitX/deriv.X+unitY/deriv.Y), 1)
	fillCov := math3d.Clamp((edge-on)*pxRange+0.5, 0, 1)
	fc := q.Color
	if fc == 0 {
		fc = core.Color(0xffffffff)
	}
	fill, fa := linear(fc)
	rgb, a := fill, fa*fillCov
	if oc := q.OutlineColor; q.Outline > 0 && uint32(oc)&0xff != 0 {
		olPx := min(q.Outline*pxRange, max(on*pxRange-0.5, 0))
		if olPx > 0 {
			olCov := math3d.Clamp((outer-on)*pxRange+olPx+0.5, 0, 1)
			ol, oa := linear(oc)
			oA := oa * olCov * (1 - fillCov*fa)
			a = fa*fillCov + oA
			if a > 1e-5 {
				rgb = fill.Scale(fa * fillCov).Add(ol.Scale(oA)).Scale(1 / a)
			}
		}
	}
	return rgb, math3d.Clamp(a, 0, 1)
}

// sampleNRGBABilinear reads img's channels in [0, 1] at uv, filtered bilinearly and clamped to its edges, as the rasterizer samples a distance-field atlas.
func sampleNRGBABilinear(img *image.NRGBA, uv math3d.Vec2) [4]float32 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	fx, fy := uv.X*float32(w)-0.5, uv.Y*float32(h)-0.5
	ix, iy := int(math.Floor(float64(fx))), int(math.Floor(float64(fy)))
	tx, ty := fx-float32(ix), fy-float32(iy)
	at := func(x, y int) [4]float32 {
		x, y = min(max(x, 0), w-1), min(max(y, 0), h-1)
		o := img.PixOffset(b.Min.X+x, b.Min.Y+y)
		p := img.Pix[o : o+4 : o+4]
		return [4]float32{float32(p[0]) / 255, float32(p[1]) / 255, float32(p[2]) / 255, float32(p[3]) / 255}
	}
	c00, c10, c01, c11 := at(ix, iy), at(ix+1, iy), at(ix, iy+1), at(ix+1, iy+1)
	var out [4]float32
	for i := range out {
		top := c00[i] + (c10[i]-c00[i])*tx
		bot := c01[i] + (c11[i]-c01[i])*tx
		out[i] = top + (bot-top)*ty
	}
	return out
}

func median3(a, b, c float32) float32 {
	return max(min(a, b), min(max(a, b), c))
}

// srgbByte encodes linear channel c as an 8-bit sRGB value.
func srgbByte(c float32) uint8 {
	return uint8(math.Round(float64(math3d.Clamp(render3d.LinearToSRGBChannel(math3d.Clamp(c, 0, 1)), 0, 1) * 255)))
}

// furRibbons returns f's strands as the camera-facing ribbons Renderer draws for cam (render3d.AppendTransformedStrandRibbons), in world space, lit with roughness 0.9 and no metal, shaded and lit only through each strand's root normal from either side, colored from f.RootColor at the root to f.TipColor at the tip and multiplied by the object's color, and casting shadows as f.Shadow says: none when off, and seen by shadow rays alone when only, as Renderer draws such fur into its shadow passes and not its main pass.
func furRibbons(f *scenemodel.Fur, cam *scene3d.Camera) (StaticMesh, bool) {
	world := f.Node.WorldMatrix()
	camPos := cam.Pos
	if cam.Projection.Kind == scene3d.ProjectionOrthographic {
		camPos = f.LocalBounds.Transform(world).Center().Add(cam.Forward().Neg().Scale(1e4))
	}
	verts := render3d.AppendTransformedStrandRibbons(nil, f.Strands, world, camPos, cam.Right(), cam.Up())
	n := len(verts) / render3d.MeshVertexStride
	if n == 0 {
		return StaticMesh{}, false
	}
	mesh := render3d.Mesh{
		Positions:    make([]math3d.Vec3, n),
		Normals:      make([]math3d.Vec3, n),
		UVs:          make([]math3d.Vec2, n),
		LinearColors: make([]math3d.Vec4, n),
		Indices:      render3d.AppendStrandRibbonIndices(nil, f.Strands.Count(), f.Strands.Segments),
	}
	fl := func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	for i := range n {
		v := verts[i*render3d.MeshVertexStride:]
		mesh.Positions[i] = math3d.Vec3{X: fl(v[0:]), Y: fl(v[4:]), Z: fl(v[8:])}
		mesh.Normals[i] = math3d.Vec3{X: fl(v[12:]), Y: fl(v[16:]), Z: fl(v[20:])}
		t := fl(v[24:])
		mesh.UVs[i] = math3d.Vec2{X: t, Y: fl(v[28:])}
		c := f.RootColor.Add(f.TipColor.Sub(f.RootColor).Scale(t))
		mesh.LinearColors[i] = math3d.Vec4{X: c.X, Y: c.Y, Z: c.Z, W: 1}
	}
	mat := Material{BaseColor: math3d.Vec3One(), Roughness: 0.9, DoubleSided: true, VertexColors: true, strand: true, shadow: f.Shadow}
	if c, ok := f.ObjectColor(); ok {
		mat.BaseColor = c
	}
	return StaticMesh{Object: f.Object, Mesh: mesh, World: math3d.Mat4Identity(), Material: mat, Layer: f.Node.Layer, rays: f.Rays}, true
}
