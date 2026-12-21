package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// MinCookieTileSize is the smallest spot light projector cookie atlas tile dimension (in texels).
	MinCookieTileSize uint32 = 16
	// DefaultCookieTileSize is the default spot light projector cookie atlas tile dimension (in texels) when CookieTileSize is zero.
	DefaultCookieTileSize uint32 = 256
	// MaxCookieTileSize is the largest spot light projector cookie atlas tile dimension (in texels).
	MaxCookieTileSize uint32 = 1024

	// cookieAtlasCols and cookieAtlasRows lay out MaxSpotLights (8) tiles in a 4x2 grid.
	cookieAtlasCols uint32 = 4
	cookieAtlasRows uint32 = 2
)

func validCookieTileSize(size uint32) bool {
	return size == 0 || (size >= MinCookieTileSize && size <= MaxCookieTileSize && size&(size-1) == 0)
}

func resolveCookieTileSize(size uint32) uint32 {
	if size == 0 {
		return DefaultCookieTileSize
	}
	return size
}

// SpotCookieViewProj returns the perspective view-projection matrix used to project a 2D cookie texture across light's cone with a square field of view of 2 * OuterConeAngle (clamped to [MaxSpotShadowConeAngle] so a 90-degree cone stays finite). When light.Up is finite and not collinear with light.Direction, it orients the projector's up axis (and Direction x Up its right axis) so rolling the light rotates its cookie; otherwise it falls back to (0, 1, 0), or (0, 0, 1) when |unitDir.Y| > 0.99, matching [SpotShadowViewProj].
func SpotCookieViewProj(light SpotLight) math3d.Mat4 {
	return spotCookieViewProjParams(light.Position, spotCookieUnitDir(light.Direction), light.Up, light.OuterConeAngle, light.Range)
}

func clusterSpotCookieViewProj(l ClusterLight) math3d.Mat4 {
	outer := float32(math.Acos(float64(math3d.Clamp(l.OuterConeCos, -1, 1))))
	return spotCookieViewProjParams(l.Position, spotCookieUnitDir(l.Direction), l.Up, outer, l.Range)
}

// spotCookieUnitDir normalizes dir in float64 (preventing float32 length-squared overflow on huge vectors) and falls back to (0, -1, 0) when dir is non-finite or degenerate.
func spotCookieUnitDir(dir math3d.Vec3) math3d.Vec3 {
	if finite3(dir) {
		dx, dy, dz := float64(dir.X), float64(dir.Y), float64(dir.Z)
		if lenSq := dx*dx + dy*dy + dz*dz; lenSq > minLightDirLenSq {
			invLen := 1.0 / math.Sqrt(lenSq)
			return math3d.Vec3{
				X: float32(dx * invLen),
				Y: float32(dy * invLen),
				Z: float32(dz * invLen),
			}
		}
	}
	return math3d.Vec3{Y: -1}
}

// spotCookieUp resolves a well-conditioned up vector for math3d.LookAt along unitDir. A finite, non-zero upHint not nearly collinear with unitDir is normalized and Gram-Schmidt projected in float64 so LookAt's right axis (unitDir x up) never degenerates; otherwise it falls back to the legacy +Y / +Z choice used by SpotShadowViewProj.
func spotCookieUp(unitDir, upHint math3d.Vec3) math3d.Vec3 {
	if finite3(upHint) {
		ux, uy, uz := float64(upHint.X), float64(upHint.Y), float64(upHint.Z)
		if lenSq := ux*ux + uy*uy + uz*uz; lenSq > minLightDirLenSq {
			invLen := 1.0 / math.Sqrt(lenSq)
			ux *= invLen
			uy *= invLen
			uz *= invLen
			dx, dy, dz := float64(unitDir.X), float64(unitDir.Y), float64(unitDir.Z)
			dot := ux*dx + uy*dy + uz*dz
			px := ux - dx*dot
			py := uy - dy*dot
			pz := uz - dz*dot
			if perpLenSq := px*px + py*py + pz*pz; perpLenSq > minLightDirLenSq {
				invPerp := 1.0 / math.Sqrt(perpLenSq)
				perp := math3d.Vec3{
					X: float32(px * invPerp),
					Y: float32(py * invPerp),
					Z: float32(pz * invPerp),
				}
				if r := unitDir.Cross(perp); finite3(r) && r.LenSq() > minLightDirLenSq {
					return perp
				}
			}
		}
	}
	if localShadowAbs(unitDir.Y) > 0.99 {
		return math3d.Vec3{Z: 1}
	}
	return math3d.Vec3Up()
}

func spotCookieViewProjParams(pos, unitDir, upHint math3d.Vec3, outerAngle, lightRange float32) math3d.Mat4 {
	up := spotCookieUp(unitDir, upHint)
	outer := outerAngle
	if !finite(outer) || outer < 1e-3 {
		outer = 1e-3
	} else if outer > MaxSpotShadowConeAngle {
		outer = MaxSpotShadowConeAngle
	}
	near := DefaultLocalShadowNear
	far := lightRange
	if !finite(far) || far <= near {
		far = DefaultLocalShadowFar
	}
	view := math3d.LookAt(pos, pos.Add(unitDir), up)
	return math3d.Perspective(2*outer, 1.0, near, far).Mul(view)
}

// EvaluateSpotCookie returns the linear RGB cookie factor light projects onto worldPos, matching sample_spot_cookie in [LightWGSL]. When light.Projector is nil it returns (1, 1, 1). Points behind the light or outside the projected [0, 1] UV square return (0, 0, 0).
func EvaluateSpotCookie(light SpotLight, worldPos math3d.Vec3) math3d.Vec3 {
	if light.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return sampleCookieProjected(light.Projector, SpotCookieViewProj(light), worldPos)
}

func evaluateClusterSpotCookie(l ClusterLight, worldPos math3d.Vec3) math3d.Vec3 {
	if l.Kind != ClusterLightSpot || l.Projector == nil {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return sampleCookieProjected(l.Projector, clusterSpotCookieViewProj(l), worldPos)
}

func sampleCookieProjected(tex *GPUTexture, vp math3d.Mat4, worldPos math3d.Vec3) math3d.Vec3 {
	clip := vp.MulVec4(worldPos.Vec4(1))
	if !finite(clip.W) || !(clip.W > 1e-6) {
		return math3d.Vec3{}
	}
	invW := 1.0 / clip.W
	u := clip.X*invW*0.5 + 0.5
	v := 0.5 - clip.Y*invW*0.5
	if !(u >= 0 && u <= 1 && v >= 0 && v <= 1) {
		return math3d.Vec3{}
	}
	return tex.sampleLinearRGB(u, v)
}

// hasCookiePixels reports whether t keeps the base-level CPU copy the cookie atlas and [EvaluateSpotCookie] sample, which [TextureUpload].Projector requests.
func (t *GPUTexture) hasCookiePixels() bool {
	return t != nil && len(t.cpuPixels) > 0
}

// sampleLinearRGB samples t's base-level CPU pixels with bilinear clamp-to-edge filtering in linear light, matching GPU sampling of FormatRGBA8UnormSRGB (or linear formats).
func (t *GPUTexture) sampleLinearRGB(u, v float32) math3d.Vec3 {
	if t == nil || len(t.cpuPixels) == 0 || t.width == 0 || t.height == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	bpp := pixelBytesPerPixel(t.format)
	if bpp == 0 {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	w, h := int(t.width), int(t.height)
	if len(t.cpuPixels) < w*h*bpp {
		return math3d.Vec3{X: 1, Y: 1, Z: 1}
	}

	fx := float64(clamp01(u))*float64(w) - 0.5
	fy := float64(clamp01(v))*float64(h) - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1

	x0 = min(max(x0, 0), w-1)
	x1 = min(max(x1, 0), w-1)
	y0 = min(max(y0, 0), h-1)
	y1 = min(max(y1, 0), h-1)

	srgb := t.format.IsSRGB()
	if srgb && bpp == 4 {
		ensureSRGBLUTs()
	}
	read := func(x, y int) [3]float64 {
		off := (y*w + x) * bpp
		if srgb && bpp == 4 {
			return [3]float64{
				srgbToLinearLUT[t.cpuPixels[off+0]],
				srgbToLinearLUT[t.cpuPixels[off+1]],
				srgbToLinearLUT[t.cpuPixels[off+2]],
			}
		}
		switch bpp {
		case 4:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				float64(t.cpuPixels[off+2]) / 255.0,
			}
		case 2:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				float64(t.cpuPixels[off+1]) / 255.0,
				0,
			}
		default:
			return [3]float64{
				float64(t.cpuPixels[off+0]) / 255.0,
				0,
				0,
			}
		}
	}

	c00 := read(x0, y0)
	c10 := read(x1, y0)
	c01 := read(x0, y1)
	c11 := read(x1, y1)
	var out [3]float32
	for ch := range 3 {
		top := c00[ch]*(1-tx) + c10[ch]*tx
		bot := c01[ch]*(1-tx) + c11[ch]*tx
		out[ch] = float32(top*(1-ty) + bot*ty)
	}
	return math3d.Vec3{X: out[0], Y: out[1], Z: out[2]}
}

type cookieSlot struct {
	src *GPUTexture
	gen uint64
}

// spotCookieAtlas packs up to MaxSpotLights distinct spot projector textures into one 4x2 sRGB RGBA8 atlas texture, caching packed tiles across frames so steady-state updates perform zero texture uploads and zero heap allocations.
type spotCookieAtlas struct {
	cx            *core.Scope
	label         string
	tileSize      uint32
	retained      bool
	tex           *gpu.Texture
	sampler       *gpu.Sampler
	fullAllocated bool
	epoch         uint64
	uploads       uint64
	slots         [MaxSpotLights]cookieSlot
	tileScratch   []byte
	tracked       trackedResourceSet
}

func newSpotCookieAtlas(cx *core.Scope, dev *gpu.Device, tileSize uint32, preallocate, retained bool, label string) (*spotCookieAtlas, error) {
	if !validCookieTileSize(tileSize) {
		return nil, fmt.Errorf("%w: cookie tile size %d must be 0 or a power of two in [%d, %d]", ErrInvalidLight, tileSize, MinCookieTileSize, MaxCookieTileSize)
	}
	tileSize = resolveCookieTileSize(tileSize)
	if label == "" {
		label = "render3d.spot_cookies"
	}
	samp, err := dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:         label + ".sampler",
		MinFilter:     gpu.FilterLinear,
		MagFilter:     gpu.FilterLinear,
		MipmapFilter:  gpu.FilterNearest,
		AddressU:      gpu.AddressClampToEdge,
		AddressV:      gpu.AddressClampToEdge,
		AddressW:      gpu.AddressClampToEdge,
		MinLOD:        0,
		MaxLOD:        32,
		MaxAnisotropy: 1,
		Retained:      retained,
	})
	if err != nil {
		return nil, err
	}
	a := &spotCookieAtlas{
		cx:       cx,
		label:    label,
		tileSize: tileSize,
		retained: retained,
		sampler:  samp,
		epoch:    1,
	}
	if preallocate {
		if err := a.allocateFull(dev); err != nil {
			_ = samp.Close()
			return nil, err
		}
	} else {
		tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Label:     label + ".dummy",
			Dimension: gpu.Dim2D,
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8UnormSRGB,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  retained,
		})
		if err != nil {
			_ = samp.Close()
			return nil, err
		}
		dev.WriteTextureMip(tex, 0, 0, []byte{255, 255, 255, 255}, 4)
		a.tex = tex
		a.tracked.add(cx, GPUResource{
			Label:  label + ".dummy",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatRGBA8UnormSRGB.String(),
			Owner:  "lighting",
		})
	}
	return a, nil
}

func (a *spotCookieAtlas) allocateFull(dev *gpu.Device) error {
	atlasW := cookieAtlasCols * a.tileSize
	atlasH := cookieAtlasRows * a.tileSize
	tex, err := dev.CreateTexture(a.cx, gpu.TextureDesc{
		Label:     a.label + ".atlas",
		Dimension: gpu.Dim2D,
		Width:     atlasW,
		Height:    atlasH,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8UnormSRGB,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  a.retained,
	})
	if err != nil {
		return err
	}
	old := a.tex
	a.tex = tex
	a.fullAllocated = true
	a.epoch++
	a.slots = [MaxSpotLights]cookieSlot{}
	need := int(a.tileSize) * int(a.tileSize) * 4
	if cap(a.tileScratch) < need {
		a.tileScratch = make([]byte, need)
	} else {
		a.tileScratch = a.tileScratch[:need]
	}
	a.tracked.release()
	a.tracked.add(a.cx, GPUResource{
		Label:  a.label + ".atlas",
		Kind:   GPUResourceTexture,
		Bytes:  uint64(atlasW) * uint64(atlasH) * 4,
		Format: gpu.FormatRGBA8UnormSRGB.String(),
		Owner:  "lighting",
	})
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// pack ensures every distinct projector across rigSpots (up to MaxSpotLights) and localLights has a cached tile in a's atlas and returns the atlas UV rects for rigSpots. More than MaxSpotLights distinct projectors return an error wrapping [ErrInvalidLight] rather than shading some spots without their cookie, which the CPU reference would still apply. Steady-state calls with unchanged textures perform zero GPU writes and zero allocations.
func (a *spotCookieAtlas) pack(dev *gpu.Device, rigSpots []SpotLight, localLights []ClusterLight) (spotUVs [MaxSpotLights]math3d.Vec4, upgraded bool, err error) {
	if a == nil {
		return spotUVs, false, nil
	}
	var want [MaxSpotLights]*GPUTexture
	wantCount := 0
	overflow := false
	addWant := func(t *GPUTexture) {
		if t == nil {
			return
		}
		for i := range wantCount {
			if want[i] == t {
				return
			}
		}
		if wantCount >= MaxSpotLights {
			overflow = true
			return
		}
		want[wantCount] = t
		wantCount++
	}
	nSpot := min(len(rigSpots), MaxSpotLights)
	for i := range nSpot {
		addWant(rigSpots[i].Projector)
	}
	for i := range localLights {
		if localLights[i].Kind == ClusterLightSpot {
			addWant(localLights[i].Projector)
		}
	}
	if overflow {
		return spotUVs, false, fmt.Errorf("%w: more than %d distinct spot light projector textures are active in one update, and the cookie atlas holds %d", ErrInvalidLight, MaxSpotLights, MaxSpotLights)
	}
	if wantCount == 0 {
		return spotUVs, false, nil
	}
	if dev == nil {
		return spotUVs, false, nil
	}
	if !a.fullAllocated {
		if err := a.allocateFull(dev); err != nil {
			return spotUVs, false, err
		}
		upgraded = true
	}

	var keep [MaxSpotLights]bool
	var matched [MaxSpotLights]bool
	for wi := range wantCount {
		t := want[wi]
		for si := range MaxSpotLights {
			if a.slots[si].src == t {
				keep[si] = true
				matched[wi] = true
				if a.slots[si].gen != t.cpuGen {
					a.packTile(dev, si, t)
					a.slots[si].gen = t.cpuGen
				}
				break
			}
		}
	}
	for wi := range wantCount {
		if matched[wi] {
			continue
		}
		t := want[wi]
		for si := range MaxSpotLights {
			if !keep[si] {
				keep[si] = true
				a.packTile(dev, si, t)
				a.slots[si] = cookieSlot{src: t, gen: t.cpuGen}
				break
			}
		}
	}
	for i := range nSpot {
		if rigSpots[i].Projector != nil {
			spotUVs[i] = a.uvRectFor(rigSpots[i].Projector)
		}
	}
	return spotUVs, upgraded, nil
}

func (a *spotCookieAtlas) packTile(dev *gpu.Device, slot int, src *GPUTexture) {
	ts := int(a.tileSize)
	need := ts * ts * 4
	if cap(a.tileScratch) < need {
		a.tileScratch = make([]byte, need)
	} else {
		a.tileScratch = a.tileScratch[:need]
	}
	resampleCookieToTile(a.tileScratch, ts, src)

	col := uint32(slot) % cookieAtlasCols
	row := uint32(slot) / cookieAtlasCols
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: a.tex,
		OriginX: col * a.tileSize,
		OriginY: row * a.tileSize,
		Width:   a.tileSize,
		Height:  a.tileSize,
	}, a.tileScratch, gpu.DataLayout{
		BytesPerRow:  a.tileSize * 4,
		RowsPerImage: a.tileSize,
	})
	a.uploads++
}

func resampleCookieToTile(dst []byte, tileSize int, src *GPUTexture) {
	if src == nil || len(src.cpuPixels) == 0 || src.width == 0 || src.height == 0 {
		for i := range dst {
			dst[i] = 255
		}
		return
	}
	srcW, srcH := int(src.width), int(src.height)
	if srcW == tileSize && srcH == tileSize && src.format == gpu.FormatRGBA8UnormSRGB && len(src.cpuPixels) >= tileSize*tileSize*4 {
		copy(dst, src.cpuPixels[:tileSize*tileSize*4])
		return
	}
	if srcW > tileSize || srcH > tileSize {
		bpp := pixelBytesPerPixel(src.format)
		if bpp == 4 {
			if src.format == gpu.FormatRGBA8UnormSRGB {
				box := downsamplePixelsBox(src.cpuPixels, srcW, srcH, tileSize, tileSize, 4, true)
				copy(dst, box)
				return
			}
			// Convert linear RGBA8 via box downsample then sRGB-encode so the sRGB atlas decodes back to the linear values.
			box := downsamplePixelsBox(src.cpuPixels, srcW, srcH, tileSize, tileSize, 4, false)
			for i := 0; i < len(dst); i += 4 {
				dst[i+0] = linearToSRGBByte(float64(box[i+0]) / 255.0)
				dst[i+1] = linearToSRGBByte(float64(box[i+1]) / 255.0)
				dst[i+2] = linearToSRGBByte(float64(box[i+2]) / 255.0)
				dst[i+3] = 255
			}
			return
		}
	}
	invDenom := float32(1)
	if tileSize > 1 {
		invDenom = 1.0 / float32(tileSize-1)
	}
	for dy := range tileSize {
		v := float32(dy) * invDenom
		rowOff := dy * tileSize * 4
		for dx := range tileSize {
			u := float32(dx) * invDenom
			c := src.sampleLinearRGB(u, v)
			off := rowOff + dx*4
			dst[off+0] = linearToSRGBByte(float64(c.X))
			dst[off+1] = linearToSRGBByte(float64(c.Y))
			dst[off+2] = linearToSRGBByte(float64(c.Z))
			dst[off+3] = 255
		}
	}
}

func (a *spotCookieAtlas) uvRectFor(tex *GPUTexture) math3d.Vec4 {
	if a == nil || tex == nil || !a.fullAllocated {
		return math3d.Vec4{}
	}
	for si := range MaxSpotLights {
		if a.slots[si].src == tex {
			col := uint32(si) % cookieAtlasCols
			row := uint32(si) / cookieAtlasCols
			atlasW := float32(cookieAtlasCols * a.tileSize)
			atlasH := float32(cookieAtlasRows * a.tileSize)
			ox := float32(col * a.tileSize)
			oy := float32(row * a.tileSize)
			return math3d.Vec4{
				X: (ox + 0.5) / atlasW,
				Y: (oy + 0.5) / atlasH,
				Z: float32(a.tileSize-1) / atlasW,
				W: float32(a.tileSize-1) / atlasH,
			}
		}
	}
	return math3d.Vec4{}
}

func (a *spotCookieAtlas) texture() *gpu.Texture {
	if a == nil {
		return nil
	}
	return a.tex
}

func (a *spotCookieAtlas) samplerHandle() *gpu.Sampler {
	if a == nil {
		return nil
	}
	return a.sampler
}

func (a *spotCookieAtlas) valid() bool {
	return a != nil && a.tex.Valid() && a.sampler.Valid()
}

func (a *spotCookieAtlas) byteSize() uint64 {
	if a == nil || a.tex == nil {
		return 0
	}
	if !a.fullAllocated {
		return 4
	}
	return uint64(cookieAtlasCols*a.tileSize) * uint64(cookieAtlasRows*a.tileSize) * 4
}

func (a *spotCookieAtlas) close() error {
	if a == nil {
		return nil
	}
	a.tracked.release()
	var err error
	if a.tex != nil {
		err = errors.Join(err, a.tex.Close())
		a.tex = nil
	}
	if a.sampler != nil {
		err = errors.Join(err, a.sampler.Close())
		a.sampler = nil
	}
	return err
}
