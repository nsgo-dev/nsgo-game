package lightbake

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"iter"
	"math"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	rqMaskPrimary uint8 = 0x01
	rqMaskShadow  uint8 = 0x02

	rqWorkgroupSize = 64

	rqParamsSize           = 10 * 16 // 10 vec4s (160 bytes)
	rqTriStride            = 8 * 16  // 8 vec4s (128 bytes)
	rqLightStride          = 9 * 16  // 9 vec4<f32>s (144 bytes)
	rqEmissiveStride       = 1 * 16  // 1 vec4<f32> (16 bytes)
	rqTexelWorkStride      = 3 * 16  // 3 vec4<f32>s (48 bytes)
	rqProbeWorkStride      = 1 * 16  // 1 vec4<f32> (16 bytes)
	rqCamRayStride         = 3 * 16  // 3 vec4s (48 bytes)
	rqCamHitStride         = 2 * 16  // 2 vec4<f32>s (32 bytes)
	rqMatAuxVec4s          = 6       // 6 vec4s (96 bytes) per material
	rqMaxTexturePixels     = 1 << 25 // 32M RGBA8 pixels (128 MiB)
	rqCamWavefrontMaxBatch = 65536
	rqCamFullSampleBudget  = 4 << 20 // 4M pixel-samples per compute dispatch chunk

	// rqMaxExtent bounds the lengths a light passes to the shader so that their squares stay finite in 32 bits.
	rqMaxExtent = 1e18

	rqNoneU32 uint32 = 0xffffffff

	rqMatFlagAlphaMask    uint32 = 1 << 0
	rqMatFlagVertexColors uint32 = 1 << 1
	rqMatFlagTriplanar    uint32 = 1 << 2
	rqMatFlagUnlit        uint32 = 1 << 3

	rqFlagDirectional   uint32 = 1 << 0
	rqFlagSkyEnabled    uint32 = 1 << 1
	rqFlagSkyGradient   uint32 = 1 << 2
	rqFlagSkyCubemap    uint32 = 1 << 3
	rqFlagHasAlphaMasks uint32 = 1 << 4
	rqFlagSkyBgEnabled  uint32 = 1 << 5
	rqFlagDirectOnly    uint32 = 1 << 6
)

type rqSceneMode uint8

var errRQStorageBudget = errors.New("GPU storage budget exceeded")

const (
	rqSceneBake rqSceneMode = iota
	rqSceneCameraFull
	rqSceneCameraWavefront
)

func (o Options) rayQueryDevice() (dev *gpu.Device, wait func(), lastErr func() error, ok bool) {
	dev = o.GPUDevice
	if o.GPUWaiter != nil {
		wait = o.GPUWaiter.WaitIdle
		if er, ok := o.GPUWaiter.(interface{ LastError() error }); ok {
			lastErr = er.LastError
		}
	}
	if dev == nil && o.Hardware != nil {
		dev = o.Hardware.Device()
		if wait == nil {
			wait = o.Hardware.WaitIdle
		}
		if lastErr == nil {
			lastErr = o.Hardware.LastError
		}
	}
	if dev == nil || !dev.SupportsRayQuery() || !dev.SupportsCompute() {
		return nil, nil, nil, false
	}
	if wait == nil {
		wait = dev.WaitIdle
	}
	return dev, wait, lastErr, true
}

func (o CameraRenderOptions) rayQueryDevice() (dev *gpu.Device, wait func(), lastErr func() error, ok bool) {
	dev = o.GPUDevice
	if o.GPUWaiter != nil {
		wait = o.GPUWaiter.WaitIdle
		if er, ok := o.GPUWaiter.(interface{ LastError() error }); ok {
			lastErr = er.LastError
		}
	}
	if dev == nil && o.Hardware != nil && o.HardwareRayQuery {
		dev = o.Hardware.Device()
		if wait == nil {
			wait = o.Hardware.WaitIdle
		}
		if lastErr == nil {
			lastErr = o.Hardware.LastError
		}
	}
	if dev == nil || !dev.SupportsRayQuery() || !dev.SupportsCompute() {
		return nil, nil, nil, false
	}
	if wait == nil {
		wait = dev.WaitIdle
	}
	return dev, wait, lastErr, true
}

// canUseFullRayQueryBake reports whether rt's materials and lights are fully represented by
// the GPU RayQuery lightmap/probe path-tracing compute shader. Textured diffuse/emissive
// materials (with UV transforms, wrap/filter modes, and sRGB decoding), vertex colors,
// triplanar projection, scalar/textured/vertex-colored/triplanar AlphaMask cutouts, spot
// light projector cookies, point and spot lights with a Radius, and area lights with a narrowed
// Spread all run directly on GPU RayQuery. Scenes using non-effect AlphaBlend materials, point
// light cubemap projector cookies, or textures exceeding the GPU storage budget fall back to the
// exact CPU path tracer.
func (rt *rayTracer) canUseFullRayQueryBake() bool {
	return rt.rayQueryFallbackReason() == ""
}

// rayQueryFallbackReason returns an empty string when rt can run on the GPU RayQuery bake
// shaders, or a human-readable explanation naming the material, light, or limit that forces a
// CPU fallback.
func (rt *rayTracer) rayQueryFallbackReason() string {
	if rt == nil || len(rt.tris) == 0 {
		return "no geometry"
	}
	for i, sc := range rt.spotCookies {
		if sc != nil && sc.point {
			return fmt.Sprintf("light %d: point projector cookie", i)
		}
	}
	seenImgs := make(map[image.Image]struct{})
	var totalPixels int64
	countImg := func(img image.Image) bool {
		if isNilImage(img) {
			return true
		}
		if reflect.ValueOf(img).Comparable() {
			if _, ok := seenImgs[img]; ok {
				return true
			}
			seenImgs[img] = struct{}{}
		}
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		if w <= 0 || h <= 0 {
			return true
		}
		totalPixels += int64(w) * int64(h)
		return totalPixels <= rqMaxTexturePixels
	}
	for i := range rt.materials {
		m := &rt.materials[i]
		if m.AlphaMode == render3d.AlphaBlend && !m.isEffect() {
			return fmt.Sprintf("material %d: alpha blend", i)
		}
		if _, ok := rt.mapsFor(i).rayQueryUV(rqSceneBake); !ok {
			return fmt.Sprintf("material %d: %s", i, rqMixedUVs)
		}
		if !countImg(m.BaseColorTexture) || !countImg(m.EmissiveTexture) {
			return fmt.Sprintf("material %d: textures exceed GPU RayQuery storage budget", i)
		}
	}
	for i, sc := range rt.spotCookies {
		if sc == nil || sc.point || len(sc.pixels) == 0 || sc.w <= 0 || sc.h <= 0 {
			continue
		}
		if i < len(rt.lights) && !isNilImage(rt.lights[i].Projector) {
			if !countImg(rt.lights[i].Projector) {
				return fmt.Sprintf("light %d: projector texture exceeds GPU RayQuery storage budget", i)
			}
		} else {
			totalPixels += int64(sc.w) * int64(sc.h)
			if totalPixels > rqMaxTexturePixels {
				return fmt.Sprintf("light %d: projector texture exceeds GPU RayQuery storage budget", i)
			}
		}
	}
	return ""
}

// rqMixedUVs is why the RayQuery shader, which reads every map of a triangle at one pair of UVs, cannot run.
const rqMixedUVs = "maps read at different UVs"

// rayQueryUV returns where the maps of cm that the shader reads in mode take their UVs, and false when they differ.
func (cm *cameraMaps) rayQueryUV(mode rqSceneMode) (mapUV, bool) {
	if cm == nil {
		return mapUV{scale: [2]float32{1, 1}}, true
	}
	if cm.triplanar {
		return mapUV{scale: cm.uv.Scale, offset: cm.uv.Offset}, true
	}
	maps := []*cameraTex{cm.base, cm.emissive, cm.mr, cm.occl}
	switch mode {
	case rqSceneBake:
		maps = maps[:2]
	case rqSceneCameraWavefront:
		maps = maps[:1]
	}
	var shared *mapUV
	for _, t := range maps {
		switch {
		case t == nil:
		case shared == nil:
			shared = &t.uv
		case *shared != t.uv:
			return mapUV{}, false
		}
	}
	if shared == nil {
		return mapUV{scale: [2]float32{1, 1}}, true
	}
	return *shared, true
}

// plain reports whether the shader's scale and offset of the first UV set express m.
func (m *mapUV) plain() bool {
	return !m.second && !m.affine
}

// canUseFullRayQueryCamera reports whether RenderCamera can execute the entire per-pixel
// path-tracing loop (primary rays, metallic-roughness PBR direct lighting, multi-bounce GGX/diffuse
// indirect transport, emissives, spot cookies, and sky) on the GPU RayQuery compute shader without
// host round trips. Scenes using host-only shading or camera features (normal maps, clearcoat,
// transmission, sheen, anisotropy, subsurface, specular/iridescence extensions, bevel/material AO,
// decals, terrain, AlphaBlend/effect surfaces, DoF, panorama, non-box filters, adaptive sampling,
// passes/light groups, light linking, caustics, visibility flags, or custom light paths) use the
// sharded double-buffered wavefront GPU traversal path instead.
func (rt *rayTracer) canUseFullRayQueryCamera(opts CameraRenderOptions, lens *cameraLens) bool {
	return rt.rayQueryCameraFallbackReason(opts, lens) == ""
}

func (rt *rayTracer) rayQueryCameraFallbackReason(opts CameraRenderOptions, lens *cameraLens) string {
	if rt == nil || len(rt.tris) == 0 {
		return "no geometry"
	}
	if opts.Passes != 0 || len(opts.lightGroups()) > 0 {
		return "camera passes or light groups"
	}
	if opts.AdaptiveError > 0 || opts.SamplePlan != nil {
		return "adaptive sampling or sample plan"
	}
	if opts.Sampler == CameraSamplerSobol {
		return "Sobol sampler"
	}
	if rt.environment != nil {
		return "environment sampling"
	}
	if rt.fog != nil {
		return "fog"
	}
	if opts.Panorama.Kind != PanoramaNone || (lens != nil && (lens.enabled || lens.panorama != nil)) {
		return "depth of field or panorama"
	}
	if rt.pixelFilter != nil {
		return "non-box pixel filter"
	}
	if opts.TransparentBounces > 0 && rt.bvh.alpha != nil {
		return "transparent bounce limit"
	}
	if rt.causticMap != nil {
		return "caustics"
	}
	if rt.vis != nil {
		return "ray visibility or holdout/shadow catcher"
	}
	if rt.paths != nil {
		return "custom light path settings"
	}
	if rt.links != nil {
		return "light linking"
	}
	if rt.bvh.curves != nil {
		return "hair curves"
	}
	if rt.bvh.shadowFlagged {
		return "shadow-flagged geometry"
	}
	for i, sc := range rt.spotCookies {
		if sc != nil && sc.point {
			return fmt.Sprintf("light %d: point projector cookie", i)
		}
	}
	for i := range rt.lights {
		l := &rt.lights[i]
		if l.isSphere() {
			return fmt.Sprintf("light %d: finite radius", i)
		}
		if l.narrowed() {
			return fmt.Sprintf("light %d: narrowed area spread", i)
		}
	}
	seenImgs := make(map[image.Image]struct{})
	var totalPixels int64
	countImg := func(img image.Image) bool {
		if isNilImage(img) {
			return true
		}
		if reflect.ValueOf(img).Comparable() {
			if _, ok := seenImgs[img]; ok {
				return true
			}
			seenImgs[img] = struct{}{}
		}
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		if w <= 0 || h <= 0 {
			return true
		}
		totalPixels += int64(w) * int64(h)
		return totalPixels <= rqMaxTexturePixels
	}
	for i := range rt.materials {
		m := &rt.materials[i]
		if m.AlphaMode == render3d.AlphaBlend || m.isEffect() || m.overlay || m.strand {
			return fmt.Sprintf("material %d: blend/effect/overlay/strand", i)
		}
		if m.Clearcoat != 0 || m.Transmission != 0 || m.Dispersion != 0 {
			return fmt.Sprintf("material %d: clearcoat/transmission/dispersion", i)
		}
		if m.IOR != 0 && m.IOR != render3d.DefaultMaterialIOR {
			return fmt.Sprintf("material %d: custom IOR", i)
		}
		if m.Specular.active() || m.Iridescence.active() {
			return fmt.Sprintf("material %d: specular/iridescence extension", i)
		}
		if m.Sheen.Color != ([3]float32{}) || m.Anisotropy.Strength != 0 || m.Subsurface.Amount != 0 {
			return fmt.Sprintf("material %d: sheen/anisotropy/subsurface", i)
		}
		if m.BevelRadius > 0 || m.occludesBase() {
			return fmt.Sprintf("material %d: bevel or material AO", i)
		}
		if !isNilImage(m.NormalTexture) && m.NormalScale != 0 {
			return fmt.Sprintf("material %d: normal map", i)
		}
		if cm := rt.mapsFor(i); cm != nil && (cm.terrain != nil || len(cm.decals) > 0) {
			return fmt.Sprintf("material %d: terrain or decals", i)
		}
		if _, ok := rt.mapsFor(i).rayQueryUV(rqSceneCameraFull); !ok {
			return fmt.Sprintf("material %d: %s", i, rqMixedUVs)
		}
		if !countImg(m.BaseColorTexture) || !countImg(m.EmissiveTexture) ||
			!countImg(m.MetallicRoughnessTexture) || !countImg(m.OcclusionTexture) {
			return fmt.Sprintf("material %d: textures exceed GPU RayQuery storage budget", i)
		}
	}
	for i, sc := range rt.spotCookies {
		if sc == nil || sc.point || len(sc.pixels) == 0 || sc.w <= 0 || sc.h <= 0 {
			continue
		}
		if i < len(rt.lights) && !isNilImage(rt.lights[i].Projector) {
			if !countImg(rt.lights[i].Projector) {
				return fmt.Sprintf("light %d: projector texture exceeds GPU RayQuery storage budget", i)
			}
		} else {
			totalPixels += int64(sc.w) * int64(sc.h)
			if totalPixels > rqMaxTexturePixels {
				return fmt.Sprintf("light %d: projector texture exceeds GPU RayQuery storage budget", i)
			}
		}
	}
	return ""
}

// --- Shared BLAS/TLAS + Scene Buffer Builder ---

// rqTextureTable packs straight-alpha RGBA8 textures (base color, emissive, and spot cookies)
// into a single deduplicated u32 storage buffer.
type rqTextureTable struct {
	headers     []uint32 // 4 uint32s per texture: dataOffsetWords, width, height, 0
	pixels      []uint32 // 1 uint32 per RGBA8 pixel (R | G<<8 | B<<16 | A<<24)
	imgCache    map[image.Image]int32
	cookieCache map[*byte]int32
	maxPixels   int
}

func newRQTextureTable(maxPixels int) *rqTextureTable {
	if maxPixels <= 0 {
		maxPixels = rqMaxTexturePixels
	}
	return &rqTextureTable{
		imgCache:    make(map[image.Image]int32),
		cookieCache: make(map[*byte]int32),
		maxPixels:   maxPixels,
	}
}

func (t *rqTextureTable) addImage(img image.Image) (int32, bool) {
	if isNilImage(img) {
		return -1, true
	}
	comparable := reflect.ValueOf(img).Comparable()
	if comparable {
		if idx, ok := t.imgCache[img]; ok {
			return idx, true
		}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return -1, true
	}
	totalPx := w * h
	if len(t.pixels)+totalPx > t.maxPixels {
		return -1, false
	}
	texIdx := int32(len(t.headers) / 4)
	dataWordOff := uint32(len(t.pixels))
	t.headers = append(t.headers, dataWordOff, uint32(w), uint32(h), 0)
	start := len(t.pixels)
	t.pixels = append(t.pixels, make([]uint32, totalPx)...)
	if src, ok := img.(*image.NRGBA); ok {
		for py := range h {
			rowOff := start + py*w
			for px := range w {
				off := src.PixOffset(b.Min.X+px, b.Min.Y+py)
				t.pixels[rowOff+px] = uint32(src.Pix[off]) |
					uint32(src.Pix[off+1])<<8 |
					uint32(src.Pix[off+2])<<16 |
					uint32(src.Pix[off+3])<<24
			}
		}
	} else {
		for py := range h {
			rowOff := start + py*w
			for px := range w {
				c := color.NRGBAModel.Convert(img.At(b.Min.X+px, b.Min.Y+py)).(color.NRGBA)
				t.pixels[rowOff+px] = uint32(c.R) |
					uint32(c.G)<<8 |
					uint32(c.B)<<16 |
					uint32(c.A)<<24
			}
		}
	}
	if comparable {
		t.imgCache[img] = texIdx
	}
	return texIdx, true
}

func (t *rqTextureTable) addCookie(sc *spotCookie, img image.Image) (int32, bool) {
	if sc == nil || len(sc.pixels) == 0 || sc.w <= 0 || sc.h <= 0 || len(sc.pixels) < sc.w*sc.h*4 {
		return -1, true
	}
	if !isNilImage(img) && reflect.ValueOf(img).Comparable() {
		if idx, ok := t.imgCache[img]; ok {
			return idx, true
		}
	}
	pixKey := &sc.pixels[0]
	if idx, ok := t.cookieCache[pixKey]; ok {
		return idx, true
	}
	totalPx := sc.w * sc.h
	if len(t.pixels)+totalPx > t.maxPixels {
		return -1, false
	}
	texIdx := int32(len(t.headers) / 4)
	dataWordOff := uint32(len(t.pixels))
	t.headers = append(t.headers, dataWordOff, uint32(sc.w), uint32(sc.h), 0)
	start := len(t.pixels)
	t.pixels = append(t.pixels, make([]uint32, totalPx)...)
	for i := range totalPx {
		off := i * 4
		t.pixels[start+i] = uint32(sc.pixels[off+0]) |
			uint32(sc.pixels[off+1])<<8 |
			uint32(sc.pixels[off+2])<<16 |
			uint32(sc.pixels[off+3])<<24
	}
	t.cookieCache[pixKey] = texIdx
	if !isNilImage(img) && reflect.ValueOf(img).Comparable() {
		t.imgCache[img] = texIdx
	}
	return texIdx, true
}

func rqAddressMode(a gpu.AddressMode) uint32 {
	switch a {
	case gpu.AddressClampToEdge:
		return 1
	case gpu.AddressMirrorRepeat:
		return 2
	default:
		return 0 // repeat
	}
}

func rqSamplerBits(s *render3d.SamplerOptions) uint32 {
	if s == nil {
		return 0
	}
	bits := rqAddressMode(s.AddressU) | (rqAddressMode(s.AddressV) << 2)
	if s.MagFilter == gpu.FilterNearest {
		bits |= 1 << 4
	}
	return bits
}

func (t *rqTextureTable) packBytes() []byte {
	texCount := uint32(len(t.headers) / 4)
	if texCount == 0 {
		return make([]byte, 16)
	}
	// Layout: [0] = texCount, [1..3] = pad, [4 .. 4+texCount*4) = headers (with dataOffset adjusted to absolute word index), [4+texCount*4 ..) = pixel words.
	headerStart := uint32(4)
	pixelStart := headerStart + texCount*4
	totalWords := int(pixelStart) + len(t.pixels)
	out := make([]byte, totalWords*4)
	binary.LittleEndian.PutUint32(out[0:], texCount)
	for i := range int(texCount) {
		base := (int(headerStart) + i*4) * 4
		h := t.headers[i*4 : (i+1)*4]
		binary.LittleEndian.PutUint32(out[base+0:], pixelStart+h[0])
		binary.LittleEndian.PutUint32(out[base+4:], h[1])
		binary.LittleEndian.PutUint32(out[base+8:], h[2])
		binary.LittleEndian.PutUint32(out[base+12:], h[3])
	}
	for i, w := range t.pixels {
		binary.LittleEndian.PutUint32(out[(int(pixelStart)+i)*4:], w)
	}
	return out
}

type rqScene struct {
	dev     *gpu.Device
	wait    func()
	lastErr func() error

	vertBufs []*gpu.Buffer
	blases   []*gpu.BLAS
	tlas     *gpu.TLAS

	triBuf      *gpu.Buffer
	lightBuf    *gpu.Buffer
	emissiveBuf *gpu.Buffer
	texBuf      *gpu.Buffer
	skyCubeBuf  *gpu.Buffer
	matAuxBuf   *gpu.Buffer

	// origToGPU maps original bvhTriangle index -> contiguous GPU triangle index (-1 if excluded).
	origToGPU []int32
	// gpuToOrig maps contiguous GPU triangle index -> original bvhTriangle index.
	gpuToOrig []int32

	numLights            uint32
	numEmissives         uint32
	invTotalEmissiveFlux float32
	hasAlphaMasks        bool
	skyCubeSize          uint32
}

func (s *rqScene) Close() {
	if s == nil {
		return
	}
	if s.tlas != nil {
		_ = s.tlas.Close()
		s.tlas = nil
	}
	for _, b := range s.blases {
		if b != nil {
			_ = b.Close()
		}
	}
	s.blases = nil
	for _, vb := range s.vertBufs {
		if vb != nil {
			_ = vb.Close()
		}
	}
	s.vertBufs = nil
	for _, buf := range []*gpu.Buffer{s.triBuf, s.lightBuf, s.emissiveBuf, s.texBuf, s.skyCubeBuf, s.matAuxBuf} {
		if buf != nil {
			_ = buf.Close()
		}
	}
	s.triBuf, s.lightBuf, s.emissiveBuf, s.texBuf, s.skyCubeBuf, s.matAuxBuf = nil, nil, nil, nil, nil, nil
}

type rqBucketKey struct {
	doubleSided bool
	opaque      bool
	mask        uint8
}

// buildRayQueryScene constructs BLAS + TLAS acceleration structures and read-only storage buffers
// for tris/materials/lights/emissives/sky on dev. When cameraMode is true, effect triangles are
// included on the primary mask so RenderCamera can trace and composite them on the host.
func buildRayQueryScene(dev *gpu.Device, wait func(), lastErr func() error, rt *rayTracer, cameraMode bool) (*rqScene, error) {
	mode := rqSceneBake
	if cameraMode {
		mode = rqSceneCameraWavefront
	}
	return buildRayQuerySceneWithMode(dev, wait, lastErr, rt, mode)
}

func buildRayQuerySceneWithMode(dev *gpu.Device, wait func(), lastErr func() error, rt *rayTracer, mode rqSceneMode) (*rqScene, error) {
	if dev == nil || !dev.SupportsRayQuery() || !dev.SupportsCompute() {
		return nil, fmt.Errorf("lightbake: device does not support RayQuery compute pipelines")
	}
	if wait == nil {
		wait = dev.WaitIdle
	}
	sc := &rqScene{
		dev:       dev,
		wait:      wait,
		lastErr:   lastErr,
		origToGPU: make([]int32, len(rt.tris)),
	}
	for i := range sc.origToGPU {
		sc.origToGPU[i] = -1
	}

	lim := dev.Limits()
	maxBind := lim.MaxStorageBufferBindingSize
	if maxBind == 0 {
		maxBind = 128 << 20 // 128 MiB WebGPU baseline
	}
	if lim.MaxBufferSize > 0 && lim.MaxBufferSize < maxBind {
		maxBind = lim.MaxBufferSize
	}
	maxTexPixels := rqMaxTexturePixels
	if maxBind > 4096 {
		if devMax := int((maxBind - 4096) / 4); devMax < maxTexPixels {
			maxTexPixels = devMax
		}
	}
	texTable := newRQTextureTable(maxTexPixels)

	wavefrontMode := mode == rqSceneCameraWavefront
	fullShading := mode == rqSceneBake || mode == rqSceneCameraFull

	baseTexIdx := make([]int32, len(rt.materials))
	emissiveTexIdx := make([]int32, len(rt.materials))
	mrTexIdx := make([]int32, len(rt.materials))
	occTexIdx := make([]int32, len(rt.materials))
	matHasVColor := make([]bool, len(rt.materials))
	matHasTriplanar := make([]bool, len(rt.materials))
	matUV := make([]mapUV, len(rt.materials))
	matAuxBytes := make([]byte, 0, max(len(rt.materials), 1)*rqMatAuxVec4s*16)

	appendF32 := func(dst []byte, vals ...float32) []byte {
		for _, v := range vals {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
		}
		return dst
	}
	appendU32 := func(dst []byte, vals ...uint32) []byte {
		for _, v := range vals {
			dst = binary.LittleEndian.AppendUint32(dst, v)
		}
		return dst
	}

	for mi := range rt.materials {
		baseTexIdx[mi] = -1
		emissiveTexIdx[mi] = -1
		mrTexIdx[mi] = -1
		occTexIdx[mi] = -1
		m := &rt.materials[mi]
		cm := rt.mapsFor(mi)
		matHasVColor[mi] = cm != nil && cm.vertexColors
		matHasTriplanar[mi] = cm != nil && cm.triplanar

		if !isNilImage(m.BaseColorTexture) {
			needBase := fullShading || (m.AlphaMode == render3d.AlphaMask && m.AlphaCutoff > 0 && (m.Alpha > 0 || matHasVColor[mi]))
			if needBase {
				idx, ok := texTable.addImage(m.BaseColorTexture)
				if !ok && fullShading {
					sc.Close()
					return nil, fmt.Errorf("lightbake: rayquery material %d base texture: %w", mi, errRQStorageBudget)
				}
				if ok {
					baseTexIdx[mi] = idx
				}
			}
		}
		if fullShading && !isNilImage(m.EmissiveTexture) {
			idx, ok := texTable.addImage(m.EmissiveTexture)
			if !ok {
				sc.Close()
				return nil, fmt.Errorf("lightbake: rayquery material %d emissive texture: %w", mi, errRQStorageBudget)
			}
			emissiveTexIdx[mi] = idx
		}
		if mode == rqSceneCameraFull && !isNilImage(m.MetallicRoughnessTexture) {
			idx, ok := texTable.addImage(m.MetallicRoughnessTexture)
			if !ok {
				sc.Close()
				return nil, fmt.Errorf("lightbake: rayquery material %d metallic-roughness texture: %w", mi, errRQStorageBudget)
			}
			mrTexIdx[mi] = idx
		}
		if mode == rqSceneCameraFull && !isNilImage(m.OcclusionTexture) {
			idx, ok := texTable.addImage(m.OcclusionTexture)
			if !ok {
				sc.Close()
				return nil, fmt.Errorf("lightbake: rayquery material %d occlusion texture: %w", mi, errRQStorageBudget)
			}
			occTexIdx[mi] = idx
		}

		baseCol := math3d.Vec3{
			X: nonNegativeOrZero(m.BaseColor.X),
			Y: nonNegativeOrZero(m.BaseColor.Y),
			Z: nonNegativeOrZero(m.BaseColor.Z),
		}
		// Keep unclamped non-negative Metallic for GPU camera shading so MetallicRoughnessTexture
		// multiplies before clamping to [0, 1], matching camera_maps.go.
		metallicRaw := nonNegativeOrZero(m.Metallic)
		roughness := m.Roughness
		if !isFinite32(roughness) || roughness < 0 {
			roughness = 0
		}
		occStrength := unitOrZero(m.OcclusionStrength)
		kd := 1 - unitOrZero(m.Metallic)
		albedo := math3d.Vec3{
			X: baseCol.X * kd,
			Y: baseCol.Y * kd,
			Z: baseCol.Z * kd,
		}
		uv, ok := cm.rayQueryUV(mode)
		if !ok {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery material %d: %s", mi, rqMixedUVs)
		}
		if cm == nil {
			uv = newMapUV(m.textureUV(m.SlotUVs.BaseColor))
		}
		matUV[mi] = uv
		if !uv.plain() {
			// The triangles carry the mapped UVs.
			uv = mapUV{scale: [2]float32{1, 1}}
		}
		baseU32 := rqNoneU32
		if baseTexIdx[mi] >= 0 {
			baseU32 = uint32(baseTexIdx[mi])
		}
		emU32 := rqNoneU32
		if emissiveTexIdx[mi] >= 0 {
			emU32 = uint32(emissiveTexIdx[mi])
		}
		mrU32 := rqNoneU32
		if mrTexIdx[mi] >= 0 {
			mrU32 = uint32(mrTexIdx[mi])
		}
		occU32 := rqNoneU32
		if occTexIdx[mi] >= 0 {
			occU32 = uint32(occTexIdx[mi])
		}
		samplerBits := rqSamplerBits(m.Samplers.BaseColor) |
			(rqSamplerBits(m.Samplers.Emissive) << 8) |
			(rqSamplerBits(m.Samplers.MetallicRoughness) << 16) |
			(rqSamplerBits(m.Samplers.Occlusion) << 24)
		var matFlags uint32
		if m.AlphaMode == render3d.AlphaMask {
			matFlags |= rqMatFlagAlphaMask
		}
		if matHasVColor[mi] {
			matFlags |= rqMatFlagVertexColors
		}
		if matHasTriplanar[mi] {
			matFlags |= rqMatFlagTriplanar
		}
		if m.Unlit {
			matFlags |= rqMatFlagUnlit
		}
		matAuxBytes = appendF32(matAuxBytes,
			albedo.X, albedo.Y, albedo.Z, m.Alpha,
			m.Emissive.X, m.Emissive.Y, m.Emissive.Z, m.AlphaCutoff,
			uv.scale[0], uv.scale[1], uv.offset[0], uv.offset[1],
		)
		matAuxBytes = appendU32(matAuxBytes, baseU32, emU32, samplerBits, matFlags)
		matAuxBytes = appendF32(matAuxBytes, baseCol.X, baseCol.Y, baseCol.Z, metallicRaw)
		matAuxBytes = appendU32(matAuxBytes, math.Float32bits(roughness), math.Float32bits(occStrength), mrU32, occU32)
	}

	var cookieTexIdx []int32
	if fullShading && len(rt.spotCookies) > 0 {
		cookieTexIdx = make([]int32, len(rt.lights))
		for i := range cookieTexIdx {
			cookieTexIdx[i] = -2
		}
		for i, c := range rt.spotCookies {
			if i >= len(cookieTexIdx) || c == nil || c.point {
				continue
			}
			if len(c.pixels) == 0 || c.w <= 0 || c.h <= 0 {
				cookieTexIdx[i] = -1
				continue
			}
			var img image.Image
			if i < len(rt.lights) {
				img = rt.lights[i].Projector
			}
			idx, ok := texTable.addCookie(c, img)
			if !ok {
				sc.Close()
				return nil, fmt.Errorf("lightbake: rayquery light %d cookie: %w", i, errRQStorageBudget)
			}
			cookieTexIdx[i] = idx
		}
	}

	// Partition triangles into deterministic BLAS buckets by (doubleSided, opaque, visibilityMask).
	buckets := make(map[rqBucketKey][]int)
	var bucketOrder []rqBucketKey

	for i := range rt.tris {
		t := &rt.tris[i]
		v0 := t.v0
		v1 := v0.Add(t.e1)
		v2 := v0.Add(t.e2)
		if !isFiniteVec3(v0) || !isFiniteVec3(v1) || !isFiniteVec3(v2) {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery triangle %d has non-finite vertex", i)
		}

		// Determine visibility masks matching bvh.go's Intersect / Occluded rules.
		var mask uint8
		if !t.shadowOnly && (!t.effect || wavefrontMode) {
			mask |= rqMaskPrimary
		}
		if !t.noShadow && !t.effect {
			mask |= rqMaskShadow
		}
		if mask == 0 {
			continue
		}

		// Handle AlphaMask rejection/acceptance matching camera_maps.go (opacity = alpha * va * texAlpha < alphaCutoff).
		opaque := true
		if t.matIdx >= 0 && t.matIdx < len(rt.materials) {
			m := &rt.materials[t.matIdx]
			if m.AlphaMode == render3d.AlphaMask {
				hasVC := matHasVColor[t.matIdx] && t.origIdx >= 0 && t.origIdx < len(rt.triData.colors)
				if m.AlphaCutoff <= 0 && m.Alpha >= 0 && !hasVC {
					opaque = true
				} else if !hasVC && m.Alpha <= 0 && m.AlphaCutoff > 0 {
					continue // completely cut out
				} else if wavefrontMode && !isNilImage(m.BaseColorTexture) && baseTexIdx[t.matIdx] < 0 {
					// Texture did not fit GPU budget in camera mode: mark opaque so host retry resolves it accurately via rt.bvh.alpha.passes.
					opaque = true
				} else if baseTexIdx[t.matIdx] >= 0 || hasVC {
					opaque = false
				} else if m.Alpha < m.AlphaCutoff {
					continue // scalar cutout
				}
			}
		}

		key := rqBucketKey{
			doubleSided: t.doubleSided,
			opaque:      opaque,
			mask:        mask,
		}
		if _, exists := buckets[key]; !exists {
			bucketOrder = append(bucketOrder, key)
		}
		buckets[key] = append(buckets[key], i)
	}

	if len(bucketOrder) == 0 {
		// All geometry was culled/cut out: return (nil, nil) so callers fall through to sky-only shading.
		sc.Close()
		return nil, nil
	}

	// Build vertex buffers, BLASes, TLAS instances, and contiguous GPU triangle metadata.
	totalGPUTriCount := 0
	for _, k := range bucketOrder {
		totalGPUTriCount += len(buckets[k])
	}
	sc.gpuToOrig = make([]int32, 0, totalGPUTriCount)
	triBytes := make([]byte, 0, totalGPUTriCount*rqTriStride)
	instances := make([]gpu.TLASInstance, 0, len(bucketOrder))

	for bi, key := range bucketOrder {
		idxs := buckets[key]
		baseTriIdx := uint32(len(sc.gpuToOrig))
		vertBytes := make([]byte, 0, len(idxs)*3*12)
		for _, origIdx := range idxs {
			t := &rt.tris[origIdx]
			v0 := t.v0
			v1 := v0.Add(t.e1)
			v2 := v0.Add(t.e2)
			vertBytes = appendF32(vertBytes, v0.X, v0.Y, v0.Z, v1.X, v1.Y, v1.Z, v2.X, v2.Y, v2.Z)

			gpuIdx := int32(len(sc.gpuToOrig))
			sc.origToGPU[origIdx] = gpuIdx
			sc.gpuToOrig = append(sc.gpuToOrig, int32(origIdx))

			matIdxU32 := rqNoneU32
			vcOff := rqNoneU32
			locOff := rqNoneU32
			uvs := [3]math3d.Vec2{t.uv0, t.uv1, t.uv2}
			if t.matIdx >= 0 && t.matIdx < len(rt.materials) {
				matIdxU32 = uint32(t.matIdx)
				if m := &matUV[t.matIdx]; !m.plain() {
					if m.second && t.origIdx >= 0 && t.origIdx < len(rt.triData.secondUVs) {
						uvs = rt.triData.secondUVs[t.origIdx]
					}
					for i := range uvs {
						uvs[i] = m.apply(uvs[i])
					}
				}
				if matHasVColor[t.matIdx] && t.origIdx >= 0 && t.origIdx < len(rt.triData.colors) {
					vcOff = uint32(len(matAuxBytes) / 16)
					c := &rt.triData.colors[t.origIdx]
					matAuxBytes = appendF32(matAuxBytes,
						c[0].X, c[0].Y, c[0].Z, c[0].W,
						c[1].X, c[1].Y, c[1].Z, c[1].W,
						c[2].X, c[2].Y, c[2].Z, c[2].W,
					)
				}
				if matHasTriplanar[t.matIdx] && t.origIdx >= 0 && t.origIdx < len(rt.triData.locals) {
					locOff = uint32(len(matAuxBytes) / 16)
					lc := &rt.triData.locals[t.origIdx]
					matAuxBytes = appendF32(matAuxBytes,
						lc[0].pos.X, lc[0].pos.Y, lc[0].pos.Z, 0,
						lc[1].pos.X, lc[1].pos.Y, lc[1].pos.Z, 0,
						lc[2].pos.X, lc[2].pos.Y, lc[2].pos.Z, 0,
						lc[0].normal.X, lc[0].normal.Y, lc[0].normal.Z, 0,
						lc[1].normal.X, lc[1].normal.Y, lc[1].normal.Z, 0,
						lc[2].normal.X, lc[2].normal.Y, lc[2].normal.Z, 0,
					)
				}
			}
			var triFlags uint32
			if t.doubleSided {
				triFlags |= 1
			}
			if t.unculled {
				triFlags |= 2
			}
			if !key.opaque {
				sc.hasAlphaMasks = true
			}
			triBytes = appendF32(triBytes,
				t.v0.X, t.v0.Y, t.v0.Z, uvs[0].X,
				t.e1.X, t.e1.Y, t.e1.Z, uvs[0].Y,
				t.e2.X, t.e2.Y, t.e2.Z, t.area,
				t.n0.X, t.n0.Y, t.n0.Z, uvs[1].X,
				t.n1.X, t.n1.Y, t.n1.Z, uvs[1].Y,
				t.n2.X, t.n2.Y, t.n2.Z, uvs[2].X,
				t.faceNormal.X, t.faceNormal.Y, t.faceNormal.Z, uvs[2].Y,
			)
			triBytes = appendU32(triBytes, triFlags, matIdxU32, vcOff, locOff)
		}

		vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{
			Label: fmt.Sprintf("lightbake.rq.verts.%d", bi),
			Usage: gpu.UsageVertex,
			Data:  vertBytes,
		})
		if err != nil {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery create vertex buffer: %w", err)
		}
		sc.vertBufs = append(sc.vertBufs, vb)

		var geomFlags gpu.AccelGeometryFlags
		if key.opaque {
			geomFlags = gpu.AccelGeometryOpaque
		}
		blas, err := dev.CreateBLAS(nil, gpu.BLASDesc{
			Label: fmt.Sprintf("lightbake.rq.blas.%d", bi),
			Flags: gpu.AccelBuildPreferFastTrace,
			Geometries: []gpu.BLASTriangleGeometry{{
				VertexBuffer: vb,
				VertexCount:  uint32(len(idxs) * 3),
				VertexFormat: gpu.VertexFloat32x3,
				Flags:        geomFlags,
			}},
		})
		if err != nil {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery create BLAS: %w", err)
		}
		sc.blases = append(sc.blases, blas)

		var instFlags gpu.AccelInstanceFlags
		if key.doubleSided {
			instFlags |= gpu.AccelInstanceTriangleCullDisable
		}
		if key.opaque {
			instFlags |= gpu.AccelInstanceForceOpaque
		} else {
			instFlags |= gpu.AccelInstanceForceNonOpaque
		}
		instances = append(instances, gpu.TLASInstance{
			BLAS:        blas,
			Transform:   gpu.IdentityTransform(),
			CustomIndex: baseTriIdx,
			Mask:        key.mask,
			Flags:       instFlags,
		})
	}

	tlas, err := dev.CreateTLAS(nil, gpu.TLASDesc{
		Label:        "lightbake.rq.tlas",
		Flags:        gpu.AccelBuildPreferFastTrace,
		MaxInstances: uint32(len(instances)),
	})
	if err != nil {
		sc.Close()
		return nil, fmt.Errorf("lightbake: rayquery create TLAS: %w", err)
	}
	sc.tlas = tlas

	enc := dev.BeginEncoder()
	for _, b := range sc.blases {
		if err := enc.BuildBLAS(b); err != nil {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery BuildBLAS: %w", err)
		}
	}
	if err := enc.BuildTLAS(sc.tlas, instances); err != nil {
		sc.Close()
		return nil, fmt.Errorf("lightbake: rayquery BuildTLAS: %w", err)
	}
	dev.Submit(enc.Finish())
	wait()
	if lastErr != nil {
		if err := lastErr(); err != nil {
			sc.Close()
			return nil, fmt.Errorf("lightbake: rayquery accel build: %w", err)
		}
	}

	texBytes := texTable.packBytes()
	if uint64(len(triBytes)) > maxBind {
		sc.Close()
		return nil, fmt.Errorf("lightbake: rayquery triangle buffer (%d bytes > %d bytes): %w", len(triBytes), maxBind, errRQStorageBudget)
	}
	if uint64(len(texBytes)) > maxBind {
		sc.Close()
		return nil, fmt.Errorf("lightbake: rayquery texture buffer (%d bytes > %d bytes): %w", len(texBytes), maxBind, errRQStorageBudget)
	}
	if uint64(len(matAuxBytes)) > maxBind {
		sc.Close()
		return nil, fmt.Errorf("lightbake: rayquery material attribute buffer (%d bytes > %d bytes): %w", len(matAuxBytes), maxBind, errRQStorageBudget)
	}

	// Upload triangle metadata buffer.
	sc.triBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.tris",
		Usage: gpu.UsageStorage,
		Data:  triBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	// Upload static lights buffer.
	lightBytes := packRQLights(rt.lights, rt.spotCookies, cookieTexIdx)
	sc.numLights = uint32(len(rt.lights))
	if len(lightBytes) == 0 {
		lightBytes = make([]byte, rqLightStride)
	}
	sc.lightBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.lights",
		Usage: gpu.UsageStorage,
		Data:  lightBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	// Upload emissive triangle CDF table (remapped and renormalized over retained GPU triangles).
	emBytes, emCount, invFlux := packRQEmissives(rt.emissives, rt.tris, rt.materials, sc.origToGPU)
	sc.numEmissives = emCount
	sc.invTotalEmissiveFlux = invFlux
	if len(emBytes) == 0 {
		emBytes = make([]byte, rqEmissiveStride)
	}
	sc.emissiveBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.emissives",
		Usage: gpu.UsageStorage,
		Data:  emBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	// Upload packed RGBA8 texture table (base color, emissive, and spot cookies).
	sc.texBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.textures",
		Usage: gpu.UsageStorage,
		Data:  texBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	// Upload sky HDR cubemap (if present).
	skyBytes, skySz := packRQSkyCubemap(rt.sky)
	sc.skyCubeSize = skySz
	sc.skyCubeBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.skycube",
		Usage: gpu.UsageStorage,
		Data:  skyBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	// Upload material table + per-triangle vertex color and triplanar local corner attributes.
	if len(matAuxBytes) == 0 {
		matAuxBytes = make([]byte, 16)
	}
	sc.matAuxBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.mataux",
		Usage: gpu.UsageStorage,
		Data:  matAuxBytes,
	})
	if err != nil {
		sc.Close()
		return nil, err
	}

	return sc, nil
}

func packRQLights(lights []StaticLight, cookies []*spotCookie, cookieTexIdx []int32) []byte {
	if len(lights) == 0 {
		return nil
	}
	out := make([]byte, 0, len(lights)*rqLightStride)
	appendF32 := func(vals ...float32) {
		for _, v := range vals {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	for i := range lights {
		l := &lights[i]
		intensity := l.Intensity
		color := l.Color
		if !(intensity > 0) || !isFinite32(intensity) || !isFiniteVec3(color) {
			intensity = 0
			if !isFiniteVec3(color) {
				color = math3d.Vec3{}
			}
		}
		pos := l.Position
		posFinite := isFiniteVec3(pos)
		if !posFinite {
			pos = math3d.Vec3{}
		}
		var dir math3d.Vec3
		dirValid := false
		if isFiniteVec3(l.Direction) {
			if dl := l.Direction.Len(); dl > 1e-8 && isFinite32(dl) {
				dir = l.Direction.Scale(1 / dl)
				dirValid = true
			}
		}
		rng := l.Range
		if !isFinite32(rng) || rng < 0 {
			rng = 0
		}
		var coneScale, coneOffset, angleOrW, heightOrRadius float32
		var right math3d.Vec3
		var shape, spreadTan, spreadCos float32
		if l.isSphere() {
			heightOrRadius = min(l.Radius, rqMaxExtent)
		}
		switch l.Kind {
		case LightDirectional:
			if !dirValid {
				intensity = 0
			}
			angleOrW = l.Angle
			if !isFinite32(angleOrW) || angleOrW < 0 {
				angleOrW = 0
			}
			if angleOrW > math.Pi {
				angleOrW = math.Pi
			}
		case LightPoint:
			if !posFinite {
				intensity = 0
			}
		case LightSpot:
			outer := l.OuterConeAngle
			if !posFinite || !dirValid || !isFinite32(outer) || !(outer > 0) {
				intensity = 0
			} else {
				outer = min(outer, float32(math.Pi/2))
				inner := l.InnerConeAngle
				if !isFinite32(inner) || inner < 0 {
					inner = 0
				}
				if inner > outer {
					inner = outer
				}
				coneScale, coneOffset = render3d.SpotLight{InnerConeAngle: inner, OuterConeAngle: outer}.ConeScaleOffset()
			}
		case LightArea:
			if !posFinite || !isFinite32(l.Width) || !isFinite32(l.Height) || !(l.Width > 0) || !(l.Height > 0) {
				intensity = 0
			} else {
				rawDir := l.Direction
				if !isFiniteVec3(rawDir) {
					rawDir = math3d.Vec3{}
				}
				rawRight := l.Right
				if !isFiniteVec3(rawRight) {
					rawRight = math3d.Vec3{}
				}
				dir, right = areaLightAxes(rawDir, rawRight)
				if !isFiniteVec3(dir) || !isFiniteVec3(right) {
					intensity = 0
					dir, right = math3d.Vec3{}, math3d.Vec3{}
				} else {
					angleOrW = l.Width
					heightOrRadius = l.Height
				}
			}
			if l.Shape == render3d.AreaShapeDisk {
				shape = 1
			}
			if l.narrowed() {
				half := 0.5 * float64(l.Spread)
				spreadTan, spreadCos = float32(min(math.Tan(half), rqMaxExtent)), float32(math.Cos(half))
			}
		default:
			intensity = 0
		}
		var cookieRX, cookieRY, cookieRW [4]float32
		var cookieMeta float32 = -2
		if l.Kind == LightSpot && i < len(cookies) && cookies[i] != nil && !cookies[i].point && i < len(cookieTexIdx) {
			vp := cookies[i].vp
			cookieRX = [4]float32{vp[0], vp[4], vp[8], vp[12]}
			cookieRY = [4]float32{vp[1], vp[5], vp[9], vp[13]}
			cookieRW = [4]float32{vp[3], vp[7], vp[11], vp[15]}
			cookieMeta = float32(cookieTexIdx[i])
		}
		appendF32(
			pos.X, pos.Y, pos.Z, float32(l.Kind),
			dir.X, dir.Y, dir.Z, intensity,
			color.X, color.Y, color.Z, rng,
			coneScale, coneOffset, angleOrW, heightOrRadius,
			right.X, right.Y, right.Z, shape,
			cookieRX[0], cookieRX[1], cookieRX[2], cookieRX[3],
			cookieRY[0], cookieRY[1], cookieRY[2], cookieRY[3],
			cookieRW[0], cookieRW[1], cookieRW[2], cookieRW[3],
			cookieMeta, spreadTan, spreadCos, 0,
		)
	}
	return out
}

func packRQEmissives(emissives []emissiveTri, tris []bvhTriangle, mats []Material, origToGPU []int32) ([]byte, uint32, float32) {
	if len(emissives) == 0 {
		return nil, 0, 0
	}
	type retained struct {
		gpuIdx int32
		lum    float32
		cum    float64
	}
	kept := make([]retained, 0, len(emissives))
	var totalFlux float64
	for _, e := range emissives {
		if e.triIdx < 0 || e.triIdx >= len(origToGPU) || origToGPU[e.triIdx] < 0 {
			continue
		}
		t := &tris[e.triIdx]
		if t.matIdx < 0 || t.matIdx >= len(mats) {
			continue
		}
		lum := luminance(mats[t.matIdx].Emissive)
		if !(lum > 1e-6) || math.IsInf(float64(lum), 0) || !(t.area > 1e-8) || math.IsInf(float64(t.area), 0) {
			continue
		}
		totalFlux += float64(lum) * float64(t.area)
		kept = append(kept, retained{gpuIdx: origToGPU[e.triIdx], lum: lum, cum: totalFlux})
	}
	if len(kept) == 0 || totalFlux <= 0 {
		return nil, 0, 0
	}
	invFlux := 1.0 / totalFlux
	out := make([]byte, 0, len(kept)*rqEmissiveStride)
	for i, k := range kept {
		cdf := float32(k.cum * invFlux)
		if i == len(kept)-1 {
			cdf = 1
		}
		pdfA := float32(float64(k.lum) * invFlux)
		for _, v := range [...]float32{float32(k.gpuIdx), cdf, pdfA, 0} {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	return out, uint32(len(kept)), float32(invFlux)
}

func packRQSkyCubemap(sky *Sky) ([]byte, uint32) {
	if sky == nil || !sky.Enabled || sky.Cubemap == nil || sky.Cubemap.Size <= 0 {
		return make([]byte, 16), 0
	}
	sz := sky.Cubemap.Size
	out := make([]byte, 0, 6*sz*sz*16)
	for f := range 6 {
		for _, rgb := range sky.Cubemap.Faces[f] {
			for _, v := range [...]float32{rgb[0], rgb[1], rgb[2], 0} {
				out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
			}
		}
	}
	return out, uint32(sz)
}

func packRQParams(workCount, samples, bounces, lightCount, emissiveCount, flags, seed, strideX uint32, opts Options, sky *Sky, skyCubeSize uint32) []byte {
	out := make([]byte, 0, rqParamsSize)
	putU := func(vals ...uint32) {
		for _, v := range vals {
			out = binary.LittleEndian.AppendUint32(out, v)
		}
	}
	putF := func(vals ...float32) {
		for _, v := range vals {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	var skyScale float32
	var ambient, solidOrHorizon, zenith, ground math3d.Vec3
	rot0 := math3d.Vec3{X: 1}
	rot1 := math3d.Vec3{Y: 1}
	rot2 := math3d.Vec3{Z: 1}
	if sky != nil {
		ambient = sky.Ambient
		if sky.Enabled {
			flags |= rqFlagSkyBgEnabled
			if sky.Lighting != nil {
				skyScale = *sky.Lighting
			} else {
				skyScale = sky.Intensity
				if skyScale == 0 {
					skyScale = 1
				}
			}
			if skyScale != 0 {
				flags |= rqFlagSkyEnabled
			}
			if sky.Cubemap != nil && skyCubeSize > 0 {
				flags |= rqFlagSkyCubemap
			} else if sky.Gradient {
				flags |= rqFlagSkyGradient
				solidOrHorizon = sky.Horizon
				zenith = sky.Zenith
				ground = sky.Ground
				if sky.GradientRotation != nil {
					rt := sky.GradientRotation.Transpose()
					// Mat4 is column-major: TransformDir(d) = col0*d.x + col1*d.y + col2*d.z.
					rot0 = math3d.Vec3{X: rt[0], Y: rt[4], Z: rt[8]}
					rot1 = math3d.Vec3{X: rt[1], Y: rt[5], Z: rt[9]}
					rot2 = math3d.Vec3{X: rt[2], Y: rt[6], Z: rt[10]}
				}
			} else {
				solidOrHorizon = sky.SolidColor
			}
		}
	}
	putU(workCount, samples, bounces, lightCount)
	putU(emissiveCount, flags, seed, strideX)
	putF(opts.AORadius, opts.AOStrength, skyScale, float32(opts.AOSamples))
	putF(ambient.X, ambient.Y, ambient.Z, float32(skyCubeSize))
	putF(solidOrHorizon.X, solidOrHorizon.Y, solidOrHorizon.Z, 0)
	putF(zenith.X, zenith.Y, zenith.Z, 0)
	putF(ground.X, ground.Y, ground.Z, 0)
	putF(rot0.X, rot0.Y, rot0.Z, 0)
	putF(rot1.X, rot1.Y, rot1.Z, 0)
	putF(rot2.X, rot2.Y, rot2.Z, 0)
	return out
}

func rqDispatchDims(dev *gpu.Device, workCount uint32) (wgX, wgY, strideX uint32) {
	if workCount == 0 {
		return 0, 0, 1
	}
	totalWG := (workCount + rqWorkgroupSize - 1) / rqWorkgroupSize
	maxDim := dev.Limits().MaxComputeWorkgroupsPerDim
	if maxDim == 0 {
		maxDim = 65535
	}
	if totalWG <= maxDim {
		return totalWG, 1, totalWG * rqWorkgroupSize
	}
	wgX = maxDim
	wgY = (totalWG + wgX - 1) / wgX
	return wgX, wgY, wgX * rqWorkgroupSize
}

func rqReadBuffer(dev *gpu.Device, wait func(), lastErr func() error, buf *gpu.Buffer, size uint64) ([]byte, error) {
	var raw []byte
	var readErr error
	var done bool
	dev.ReadBuffer(buf, 0, size, func(data []byte, err error) {
		raw, readErr, done = data, err, true
	})
	if !done && wait != nil {
		wait()
	}
	if lastErr != nil {
		if err := lastErr(); err != nil {
			return nil, err
		}
	}
	if !done {
		return nil, fmt.Errorf("lightbake: rayquery ReadBuffer did not deliver callback")
	}
	if readErr != nil {
		return nil, readErr
	}
	if uint64(len(raw)) != size {
		return nil, fmt.Errorf("lightbake: rayquery ReadBuffer returned %d bytes, want %d", len(raw), size)
	}
	return raw, nil
}

// --- Shared Portable WGSL RayQuery Path-Tracing Core ---

const rqCommonWGSL = `enable wgpu_ray_query;

const RQ_PI: f32 = 3.141592653589793;
const RQ_INV_PI: f32 = 0.3183098861837907;
const RQ_NORMAL_BIAS: f32 = 0.001;
const RQ_SHADOW_TMIN: f32 = 0.0001;
const RQ_MAX_SAMPLE_CLAMP: f32 = 32.0;
const RQ_MAX_INDIRECT_CLAMP: f32 = 16.0;

struct RQParams {
	counts: vec4<u32>,     // work_count, samples, bounces, light_count
	extra: vec4<u32>,      // emissive_count, flags, seed, stride_x
	ao_sky: vec4<f32>,     // ao_radius, ao_strength, sky_scale, ao_samples
	ambient: vec4<f32>,    // ambient.xyz, sky_cube_size
	sky_solid: vec4<f32>,  // solid_or_horizon.xyz, 0
	sky_zenith: vec4<f32>, // zenith.xyz, 0
	sky_ground: vec4<f32>, // ground.xyz, 0
	sky_rot0: vec4<f32>,
	sky_rot1: vec4<f32>,
	sky_rot2: vec4<f32>,
}

struct RQTri {
	v0_u0: vec4<f32>,   // v0.xyz, uv0.x
	e1_v0: vec4<f32>,   // e1.xyz, uv0.y
	e2_area: vec4<f32>, // e2.xyz, area
	n0_u1: vec4<f32>,   // n0.xyz, uv1.x
	n1_v1: vec4<f32>,   // n1.xyz, uv1.y
	n2_u2: vec4<f32>,   // n2.xyz, uv2.x
	fn_v2: vec4<f32>,   // fn.xyz, uv2.y
	meta: vec4<u32>,    // flags (bit0=doubleSided, bit1=unculled), mat_idx, vcolor_off, local_off (0xffffffff=none)
}

struct RQLight {
	pos_kind: vec4<f32>,      // pos.xyz, kind (0=dir,1=point,2=spot,3=area)
	dir_intensity: vec4<f32>, // dir.xyz, intensity
	color_range: vec4<f32>,   // color.xyz, range
	spot_area: vec4<f32>,     // coneScale, coneOffset, angle_or_width, height (area) or radius (point, spot)
	right_shape: vec4<f32>,   // right.xyz, shape (0=rect,1=disk)
	cookie_rx: vec4<f32>,     // spot cookie VP row 0
	cookie_ry: vec4<f32>,     // spot cookie VP row 1
	cookie_rw: vec4<f32>,     // spot cookie VP row 3
	cookie_meta: vec4<f32>,   // x: -2=none, -1=frustum white, >=0=tex_idx; y, z: tangent and cosine of a narrowed area light's half spread (z=0: not narrowed)
}

@group(0) @binding(0) var rq_scene: acceleration_structure;
@group(0) @binding(1) var<uniform> params: RQParams;
@group(0) @binding(2) var<storage, read> tris: array<RQTri>;
@group(0) @binding(3) var<storage, read> lights: array<RQLight>;
@group(0) @binding(4) var<storage, read> emissives: array<vec4<f32>>;
@group(0) @binding(5) var<storage, read> work: array<vec4<f32>>;
@group(0) @binding(6) var<storage, read_write> output: array<vec4<f32>>;
@group(0) @binding(7) var<storage, read> textures: array<u32>;
@group(0) @binding(8) var<storage, read> sky_cube: array<vec4<f32>>;
@group(0) @binding(9) var<storage, read> materials_aux: array<vec4<u32>>;

const RQ_NONE_U32: u32 = 0xffffffffu;

fn safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12) {
		return v / sqrt(l2);
	}
	return fallback;
}

fn luminance3(c: vec3<f32>) -> f32 {
	return 0.2126 * c.x + 0.7152 * c.y + 0.0722 * c.z;
}

fn clamp_rad(c: vec3<f32>, limit: f32) -> vec3<f32> {
	return clamp(c, vec3<f32>(0.0), vec3<f32>(limit));
}

fn rng_init(seed: u32, a: u32, b: u32) -> u32 {
	var s = seed ^ 0x9e3779b9u;
	s = (s ^ (a * 747796405u + 2891336453u)) * 277803737u;
	s = (s ^ (b * 2246822519u + 3266489917u)) * 668265263u;
	return s ^ (s >> 16u);
}

fn rng_next(state: ptr<function, u32>) -> u32 {
	let prev = *state;
	*state = prev * 747796405u + 2891336453u;
	let word = ((*state >> ((*state >> 28u) + 4u)) ^ *state) * 277803737u;
	return (word >> 22u) ^ word;
}

fn rng_f32(state: ptr<function, u32>) -> f32 {
	return f32(rng_next(state) >> 8u) * (1.0 / 16777216.0);
}

fn wrap_texel_idx(idx_f: f32, n_u: u32, mode: u32) -> u32 {
	let n_f = f32(n_u);
	if (mode == 1u) {
		return u32(clamp(idx_f, 0.0, n_f - 1.0));
	}
	let n_i = i32(n_u);
	if (mode == 2u) {
		let p = 2.0 * n_f;
		let m = idx_f - floor(idx_f / p) * p;
		var mi = i32(m);
		if (mi < 0) {
			mi = mi + 2 * n_i;
		}
		if (mi >= n_i) {
			mi = 2 * n_i - 1 - mi;
		}
		return u32(clamp(mi, 0, n_i - 1));
	}
	let m = idx_f - floor(idx_f / n_f) * n_f;
	var mi = i32(m);
	if (mi < 0) {
		mi = mi + n_i;
	}
	return u32(clamp(mi, 0, n_i - 1));
}

fn srgb_to_linear_ch(s: f32) -> f32 {
	if (s <= 0.04045) {
		return s * (1.0 / 12.92);
	}
	return pow((s + 0.055) * (1.0 / 1.055), 2.4);
}

fn tex_fetch_srgb_rgba(data_off: u32, w: u32, px: u32, py: u32) -> vec4<f32> {
	let word = textures[data_off + py * w + px];
	let r = srgb_to_linear_ch(f32(word & 255u) * (1.0 / 255.0));
	let g = srgb_to_linear_ch(f32((word >> 8u) & 255u) * (1.0 / 255.0));
	let b = srgb_to_linear_ch(f32((word >> 16u) & 255u) * (1.0 / 255.0));
	let a = f32((word >> 24u) & 255u) * (1.0 / 255.0);
	return vec4<f32>(r, g, b, a);
}

fn tex_fetch_alpha(data_off: u32, w: u32, px: u32, py: u32) -> f32 {
	let word = textures[data_off + py * w + px];
	return f32((word >> 24u) & 255u) * (1.0 / 255.0);
}

fn sample_tex_srgb(tex_idx: u32, uv: vec2<f32>, sampler_bits: u32) -> vec4<f32> {
	let tex_count = textures[0];
	if (tex_idx >= tex_count) {
		return vec4<f32>(1.0);
	}
	let hb = 4u + tex_idx * 4u;
	let data_off = textures[hb + 0u];
	let w = textures[hb + 1u];
	let h = textures[hb + 2u];
	if (w == 0u || h == 0u) {
		return vec4<f32>(1.0);
	}
	let addr_u = sampler_bits & 3u;
	let addr_v = (sampler_bits >> 2u) & 3u;
	let nearest = (sampler_bits >> 4u) & 1u;
	if (nearest != 0u) {
		let fx = floor(uv.x * f32(w));
		let fy = floor(uv.y * f32(h));
		if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
			return tex_fetch_srgb_rgba(data_off, w, 0u, 0u);
		}
		let px = wrap_texel_idx(fx, w, addr_u);
		let py = wrap_texel_idx(fy, h, addr_v);
		return tex_fetch_srgb_rgba(data_off, w, px, py);
	}
	let fx = uv.x * f32(w) - 0.5;
	let fy = uv.y * f32(h) - 0.5;
	if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
		return tex_fetch_srgb_rgba(data_off, w, 0u, 0u);
	}
	let x0f = floor(fx);
	let y0f = floor(fy);
	let tx = fx - x0f;
	let ty = fy - y0f;
	let x0 = wrap_texel_idx(x0f, w, addr_u);
	let y0 = wrap_texel_idx(y0f, h, addr_v);
	let x1 = wrap_texel_idx(x0f + 1.0, w, addr_u);
	let y1 = wrap_texel_idx(y0f + 1.0, h, addr_v);
	let c00 = tex_fetch_srgb_rgba(data_off, w, x0, y0);
	let c10 = tex_fetch_srgb_rgba(data_off, w, x1, y0);
	let c01 = tex_fetch_srgb_rgba(data_off, w, x0, y1);
	let c11 = tex_fetch_srgb_rgba(data_off, w, x1, y1);
	return mix(mix(c00, c10, tx), mix(c01, c11, tx), ty);
}

fn sample_tex_alpha(tex_idx: u32, uv: vec2<f32>, sampler_bits: u32) -> f32 {
	let tex_count = textures[0];
	if (tex_idx >= tex_count) {
		return 1.0;
	}
	let hb = 4u + tex_idx * 4u;
	let data_off = textures[hb + 0u];
	let w = textures[hb + 1u];
	let h = textures[hb + 2u];
	if (w == 0u || h == 0u) {
		return 1.0;
	}
	let addr_u = sampler_bits & 3u;
	let addr_v = (sampler_bits >> 2u) & 3u;
	let nearest = (sampler_bits >> 4u) & 1u;
	if (nearest != 0u) {
		let fx = floor(uv.x * f32(w));
		let fy = floor(uv.y * f32(h));
		if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
			return tex_fetch_alpha(data_off, w, 0u, 0u);
		}
		let px = wrap_texel_idx(fx, w, addr_u);
		let py = wrap_texel_idx(fy, h, addr_v);
		return tex_fetch_alpha(data_off, w, px, py);
	}
	let fx = uv.x * f32(w) - 0.5;
	let fy = uv.y * f32(h) - 0.5;
	if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
		return tex_fetch_alpha(data_off, w, 0u, 0u);
	}
	let x0f = floor(fx);
	let y0f = floor(fy);
	let tx = fx - x0f;
	let ty = fy - y0f;
	let x0 = wrap_texel_idx(x0f, w, addr_u);
	let y0 = wrap_texel_idx(y0f, h, addr_v);
	let x1 = wrap_texel_idx(x0f + 1.0, w, addr_u);
	let y1 = wrap_texel_idx(y0f + 1.0, h, addr_v);
	let a00 = tex_fetch_alpha(data_off, w, x0, y0);
	let a10 = tex_fetch_alpha(data_off, w, x1, y0);
	let a01 = tex_fetch_alpha(data_off, w, x0, y1);
	let a11 = tex_fetch_alpha(data_off, w, x1, y1);
	return mix(mix(a00, a10, tx), mix(a01, a11, tx), ty);
}

fn non_neg_f32(v: f32) -> f32 {
	if (v > 0.0) {
		return v;
	}
	return 0.0;
}

fn eval_tri_vcolor(tri: RQTri, bary: vec2<f32>) -> vec4<f32> {
	let vo = tri.meta.z;
	if (vo == RQ_NONE_U32) {
		return vec4<f32>(1.0);
	}
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	let c0 = bitcast<vec4<f32>>(materials_aux[vo + 0u]);
	let c1 = bitcast<vec4<f32>>(materials_aux[vo + 1u]);
	let c2 = bitcast<vec4<f32>>(materials_aux[vo + 2u]);
	return c0 * bw + c1 * bary.x + c2 * bary.y;
}

fn sample_tri_srgb(tri: RQTri, bary: vec2<f32>, uv_tr: vec4<f32>, tex_idx: u32, sampler_bits: u32) -> vec4<f32> {
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	let lo = tri.meta.w;
	if (lo != RQ_NONE_U32) {
		let p0 = bitcast<vec4<f32>>(materials_aux[lo + 0u]).xyz;
		let p1 = bitcast<vec4<f32>>(materials_aux[lo + 1u]).xyz;
		let p2 = bitcast<vec4<f32>>(materials_aux[lo + 2u]).xyz;
		let ln0 = bitcast<vec4<f32>>(materials_aux[lo + 3u]).xyz;
		let ln1 = bitcast<vec4<f32>>(materials_aux[lo + 4u]).xyz;
		let ln2 = bitcast<vec4<f32>>(materials_aux[lo + 5u]).xyz;
		let lp = p0 * bw + p1 * bary.x + p2 * bary.y;
		let ln_raw = ln0 * bw + ln1 * bary.x + ln2 * bary.y;
		let l2 = dot(ln_raw, ln_raw);
		var ln = vec3<f32>(0.0, 1.0, 0.0);
		if (l2 > 1e-12 && l2 < 1e30) {
			ln = ln_raw / sqrt(l2);
		}
		let ax = max(abs(ln.x), 1e-4);
		let ay = max(abs(ln.y), 1e-4);
		let az = max(abs(ln.z), 1e-4);
		let ax2 = ax * ax;
		let ay2 = ay * ay;
		let az2 = az * az;
		let wx = ax2 * ax2;
		let wy = ay2 * ay2;
		let wz = az2 * az2;
		let inv_w = 1.0 / max(wx + wy + wz, 1e-6);
		let uv_x = vec2<f32>(lp.z, -lp.y) * uv_tr.xy + uv_tr.zw;
		let uv_y = vec2<f32>(lp.x, lp.z) * uv_tr.xy + uv_tr.zw;
		let uv_z = vec2<f32>(lp.x, -lp.y) * uv_tr.xy + uv_tr.zw;
		let cx = sample_tex_srgb(tex_idx, uv_x, sampler_bits);
		let cy = sample_tex_srgb(tex_idx, uv_y, sampler_bits);
		let cz = sample_tex_srgb(tex_idx, uv_z, sampler_bits);
		return cx * (wx * inv_w) + cy * (wy * inv_w) + cz * (wz * inv_w);
	}
	let uv0 = vec2<f32>(tri.v0_u0.w, tri.e1_v0.w);
	let uv1 = vec2<f32>(tri.n0_u1.w, tri.n1_v1.w);
	let uv2 = vec2<f32>(tri.n2_u2.w, tri.fn_v2.w);
	let uv = (uv0 * bw + uv1 * bary.x + uv2 * bary.y) * uv_tr.xy + uv_tr.zw;
	return sample_tex_srgb(tex_idx, uv, sampler_bits);
}

fn sample_tri_alpha(tri: RQTri, bary: vec2<f32>, uv_tr: vec4<f32>, tex_idx: u32, sampler_bits: u32) -> f32 {
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	let lo = tri.meta.w;
	if (lo != RQ_NONE_U32) {
		let p0 = bitcast<vec4<f32>>(materials_aux[lo + 0u]).xyz;
		let p1 = bitcast<vec4<f32>>(materials_aux[lo + 1u]).xyz;
		let p2 = bitcast<vec4<f32>>(materials_aux[lo + 2u]).xyz;
		let ln0 = bitcast<vec4<f32>>(materials_aux[lo + 3u]).xyz;
		let ln1 = bitcast<vec4<f32>>(materials_aux[lo + 4u]).xyz;
		let ln2 = bitcast<vec4<f32>>(materials_aux[lo + 5u]).xyz;
		let lp = p0 * bw + p1 * bary.x + p2 * bary.y;
		let ln_raw = ln0 * bw + ln1 * bary.x + ln2 * bary.y;
		let l2 = dot(ln_raw, ln_raw);
		var ln = vec3<f32>(0.0, 1.0, 0.0);
		if (l2 > 1e-12 && l2 < 1e30) {
			ln = ln_raw / sqrt(l2);
		}
		let ax = max(abs(ln.x), 1e-4);
		let ay = max(abs(ln.y), 1e-4);
		let az = max(abs(ln.z), 1e-4);
		let ax2 = ax * ax;
		let ay2 = ay * ay;
		let az2 = az * az;
		let wx = ax2 * ax2;
		let wy = ay2 * ay2;
		let wz = az2 * az2;
		let inv_w = 1.0 / max(wx + wy + wz, 1e-6);
		let uv_x = vec2<f32>(lp.z, -lp.y) * uv_tr.xy + uv_tr.zw;
		let uv_y = vec2<f32>(lp.x, lp.z) * uv_tr.xy + uv_tr.zw;
		let uv_z = vec2<f32>(lp.x, -lp.y) * uv_tr.xy + uv_tr.zw;
		let ax_v = sample_tex_alpha(tex_idx, uv_x, sampler_bits);
		let ay_v = sample_tex_alpha(tex_idx, uv_y, sampler_bits);
		let az_v = sample_tex_alpha(tex_idx, uv_z, sampler_bits);
		return ax_v * (wx * inv_w) + ay_v * (wy * inv_w) + az_v * (wz * inv_w);
	}
	let uv0 = vec2<f32>(tri.v0_u0.w, tri.e1_v0.w);
	let uv1 = vec2<f32>(tri.n0_u1.w, tri.n1_v1.w);
	let uv2 = vec2<f32>(tri.n2_u2.w, tri.fn_v2.w);
	let uv = (uv0 * bw + uv1 * bary.x + uv2 * bary.y) * uv_tr.xy + uv_tr.zw;
	return sample_tex_alpha(tex_idx, uv, sampler_bits);
}

fn tex_fetch_linear_rgba(data_off: u32, w: u32, px: u32, py: u32) -> vec4<f32> {
	let word = textures[data_off + py * w + px];
	let r = f32(word & 255u) * (1.0 / 255.0);
	let g = f32((word >> 8u) & 255u) * (1.0 / 255.0);
	let b = f32((word >> 16u) & 255u) * (1.0 / 255.0);
	let a = f32((word >> 24u) & 255u) * (1.0 / 255.0);
	return vec4<f32>(r, g, b, a);
}

fn sample_tex_linear(tex_idx: u32, uv: vec2<f32>, sampler_bits: u32) -> vec4<f32> {
	let tex_count = textures[0];
	if (tex_idx >= tex_count) {
		return vec4<f32>(1.0);
	}
	let hb = 4u + tex_idx * 4u;
	let data_off = textures[hb + 0u];
	let w = textures[hb + 1u];
	let h = textures[hb + 2u];
	if (w == 0u || h == 0u) {
		return vec4<f32>(1.0);
	}
	let addr_u = sampler_bits & 3u;
	let addr_v = (sampler_bits >> 2u) & 3u;
	let nearest = (sampler_bits >> 4u) & 1u;
	if (nearest != 0u) {
		let fx = floor(uv.x * f32(w));
		let fy = floor(uv.y * f32(h));
		if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
			return tex_fetch_linear_rgba(data_off, w, 0u, 0u);
		}
		let px = wrap_texel_idx(fx, w, addr_u);
		let py = wrap_texel_idx(fy, h, addr_v);
		return tex_fetch_linear_rgba(data_off, w, px, py);
	}
	let fx = uv.x * f32(w) - 0.5;
	let fy = uv.y * f32(h) - 0.5;
	if (!(abs(fx) < 1e30) || !(abs(fy) < 1e30)) {
		return tex_fetch_linear_rgba(data_off, w, 0u, 0u);
	}
	let x0f = floor(fx);
	let y0f = floor(fy);
	let tx = fx - x0f;
	let ty = fy - y0f;
	let x0 = wrap_texel_idx(x0f, w, addr_u);
	let y0 = wrap_texel_idx(y0f, h, addr_v);
	let x1 = wrap_texel_idx(x0f + 1.0, w, addr_u);
	let y1 = wrap_texel_idx(y0f + 1.0, h, addr_v);
	let c00 = tex_fetch_linear_rgba(data_off, w, x0, y0);
	let c10 = tex_fetch_linear_rgba(data_off, w, x1, y0);
	let c01 = tex_fetch_linear_rgba(data_off, w, x0, y1);
	let c11 = tex_fetch_linear_rgba(data_off, w, x1, y1);
	return mix(mix(c00, c10, tx), mix(c01, c11, tx), ty);
}

fn sample_tri_linear(tri: RQTri, bary: vec2<f32>, uv_tr: vec4<f32>, tex_idx: u32, sampler_bits: u32) -> vec4<f32> {
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	let lo = tri.meta.w;
	if (lo != RQ_NONE_U32) {
		let p0 = bitcast<vec4<f32>>(materials_aux[lo + 0u]).xyz;
		let p1 = bitcast<vec4<f32>>(materials_aux[lo + 1u]).xyz;
		let p2 = bitcast<vec4<f32>>(materials_aux[lo + 2u]).xyz;
		let ln0 = bitcast<vec4<f32>>(materials_aux[lo + 3u]).xyz;
		let ln1 = bitcast<vec4<f32>>(materials_aux[lo + 4u]).xyz;
		let ln2 = bitcast<vec4<f32>>(materials_aux[lo + 5u]).xyz;
		let lp = p0 * bw + p1 * bary.x + p2 * bary.y;
		let ln_raw = ln0 * bw + ln1 * bary.x + ln2 * bary.y;
		let l2 = dot(ln_raw, ln_raw);
		var ln = vec3<f32>(0.0, 1.0, 0.0);
		if (l2 > 1e-12 && l2 < 1e30) {
			ln = ln_raw / sqrt(l2);
		}
		let ax = max(abs(ln.x), 1e-4);
		let ay = max(abs(ln.y), 1e-4);
		let az = max(abs(ln.z), 1e-4);
		let ax2 = ax * ax;
		let ay2 = ay * ay;
		let az2 = az * az;
		let wx = ax2 * ax2;
		let wy = ay2 * ay2;
		let wz = az2 * az2;
		let inv_w = 1.0 / max(wx + wy + wz, 1e-6);
		let uv_x = vec2<f32>(lp.z, -lp.y) * uv_tr.xy + uv_tr.zw;
		let uv_y = vec2<f32>(lp.x, lp.z) * uv_tr.xy + uv_tr.zw;
		let uv_z = vec2<f32>(lp.x, -lp.y) * uv_tr.xy + uv_tr.zw;
		let cx = sample_tex_linear(tex_idx, uv_x, sampler_bits);
		let cy = sample_tex_linear(tex_idx, uv_y, sampler_bits);
		let cz = sample_tex_linear(tex_idx, uv_z, sampler_bits);
		return cx * (wx * inv_w) + cy * (wy * inv_w) + cz * (wz * inv_w);
	}
	let uv0 = vec2<f32>(tri.v0_u0.w, tri.e1_v0.w);
	let uv1 = vec2<f32>(tri.n0_u1.w, tri.n1_v1.w);
	let uv2 = vec2<f32>(tri.n2_u2.w, tri.fn_v2.w);
	let uv = (uv0 * bw + uv1 * bary.x + uv2 * bary.y) * uv_tr.xy + uv_tr.zw;
	return sample_tex_linear(tex_idx, uv, sampler_bits);
}

fn eval_tri_albedo(tri: RQTri, bary: vec2<f32>) -> vec3<f32> {
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return vec3<f32>(0.0);
	}
	let mb = mi * 6u;
	var col = bitcast<vec4<f32>>(materials_aux[mb + 0u]).xyz;
	let uv_tr = bitcast<vec4<f32>>(materials_aux[mb + 2u]);
	let info = materials_aux[mb + 3u];
	if (info.x != RQ_NONE_U32) {
		let s = sample_tri_srgb(tri, bary, uv_tr, info.x, info.z & 255u);
		col = col * s.xyz;
	}
	if (tri.meta.z != RQ_NONE_U32) {
		let vc = eval_tri_vcolor(tri, bary);
		col = vec3<f32>(
			non_neg_f32(col.x * non_neg_f32(vc.x)),
			non_neg_f32(col.y * non_neg_f32(vc.y)),
			non_neg_f32(col.z * non_neg_f32(vc.z)),
		);
	}
	return vec3<f32>(non_neg_f32(col.x), non_neg_f32(col.y), non_neg_f32(col.z));
}

fn eval_tri_emissive(tri: RQTri, bary: vec2<f32>) -> vec3<f32> {
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return vec3<f32>(0.0);
	}
	let mb = mi * 6u;
	var em = bitcast<vec4<f32>>(materials_aux[mb + 1u]).xyz;
	let uv_tr = bitcast<vec4<f32>>(materials_aux[mb + 2u]);
	let info = materials_aux[mb + 3u];
	if (info.y != RQ_NONE_U32) {
		let s = sample_tri_srgb(tri, bary, uv_tr, info.y, (info.z >> 8u) & 255u);
		em = em * s.xyz;
	}
	return em;
}

fn alpha_mask_passes(tri_idx: u32, bary: vec2<f32>) -> bool {
	let tri = tris[tri_idx];
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return true;
	}
	let mb = mi * 6u;
	let info = materials_aux[mb + 3u];
	if ((info.w & 1u) == 0u) {
		return true;
	}
	let base_alpha = bitcast<vec4<f32>>(materials_aux[mb + 0u]).w;
	let cutoff = bitcast<vec4<f32>>(materials_aux[mb + 1u]).w;
	let uv_tr = bitcast<vec4<f32>>(materials_aux[mb + 2u]);
	var opacity = base_alpha;
	if (tri.meta.z != RQ_NONE_U32) {
		opacity = opacity * eval_tri_vcolor(tri, bary).w;
	}
	if (info.x != RQ_NONE_U32) {
		opacity = opacity * sample_tri_alpha(tri, bary, uv_tr, info.x, info.z & 255u);
	}
	return opacity >= cutoff;
}

fn eval_spot_cookie(l: RQLight, pos: vec3<f32>) -> vec3<f32> {
	let cidx = l.cookie_meta.x;
	if (cidx < -1.5) {
		return vec3<f32>(1.0);
	}
	let p4 = vec4<f32>(pos, 1.0);
	let cw = dot(l.cookie_rw, p4);
	if (!(cw > 1e-6)) {
		return vec3<f32>(0.0);
	}
	let inv_w = 1.0 / cw;
	let u = dot(l.cookie_rx, p4) * inv_w * 0.5 + 0.5;
	let v = 0.5 - dot(l.cookie_ry, p4) * inv_w * 0.5;
	if (!(u >= 0.0 && u <= 1.0 && v >= 0.0 && v <= 1.0)) {
		return vec3<f32>(0.0);
	}
	if (cidx < -0.5) {
		return vec3<f32>(1.0);
	}
	// Bilinear clamp-to-edge (addrU=1, addrV=1, nearest=0 -> sampler_bits = 5u).
	return sample_tex_srgb(u32(cidx + 0.5), vec2<f32>(u, v), 5u).xyz;
}

fn trace_closest(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32, cull_mask: u32) -> RayIntersection {
	var q: ray_query;
	rayQueryInitialize(&q, rq_scene, RayDesc(RAY_FLAG_CULL_BACK_FACING, cull_mask, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		let c = rayQueryGetCandidateIntersection(&q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
			let ti = c.instance_custom_data + c.primitive_index;
			if (alpha_mask_passes(ti, c.barycentrics)) {
				rayQueryConfirmIntersection(&q);
			}
		}
	}
	return rayQueryGetCommittedIntersection(&q);
}

fn trace_occluded(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32) -> bool {
	var q: ray_query;
	let flags = RAY_FLAG_TERMINATE_ON_FIRST_HIT | RAY_FLAG_CULL_BACK_FACING;
	rayQueryInitialize(&q, rq_scene, RayDesc(flags, 0x02u, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		let c = rayQueryGetCandidateIntersection(&q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
			let ti = c.instance_custom_data + c.primitive_index;
			if (alpha_mask_passes(ti, c.barycentrics)) {
				rayQueryConfirmIntersection(&q);
			}
		}
	}
	let h = rayQueryGetCommittedIntersection(&q);
	return h.kind != RAY_QUERY_INTERSECTION_NONE;
}

fn sample_sky_cube(dir: vec3<f32>) -> vec3<f32> {
	let sz = u32(params.ambient.w);
	if (sz == 0u) {
		return vec3<f32>(0.0);
	}
	let ax = abs(dir.x);
	let ay = abs(dir.y);
	let az = abs(dir.z);
	var face: u32 = 0u;
	var sc: f32 = 0.0;
	var tc: f32 = 0.0;
	var ma: f32 = 0.0;
	if (ax >= ay && ax >= az) {
		ma = ax;
		if (dir.x >= 0.0) {
			face = 0u; sc = -dir.z; tc = -dir.y;
		} else {
			face = 1u; sc = dir.z; tc = -dir.y;
		}
	} else if (ay >= ax && ay >= az) {
		ma = ay;
		if (dir.y >= 0.0) {
			face = 2u; sc = dir.x; tc = dir.z;
		} else {
			face = 3u; sc = dir.x; tc = -dir.z;
		}
	} else {
		ma = az;
		if (dir.z >= 0.0) {
			face = 4u; sc = dir.x; tc = -dir.y;
		} else {
			face = 5u; sc = -dir.x; tc = -dir.y;
		}
	}
	if (ma < 1e-8) {
		return vec3<f32>(0.0);
	}
	let u = clamp(0.5 * (sc / ma) + 0.5, 0.0, 0.999999);
	let v = clamp(0.5 * (tc / ma) + 0.5, 0.0, 0.999999);
	let px = min(u32(u * f32(sz)), sz - 1u);
	let py = min(u32(v * f32(sz)), sz - 1u);
	return sky_cube[(face * sz + py) * sz + px].xyz;
}

fn eval_sky(dir: vec3<f32>) -> vec3<f32> {
	let amb = params.ambient.xyz;
	if ((params.extra.y & 2u) == 0u) {
		return amb;
	}
	var sky_col = params.sky_solid.xyz;
	if ((params.extra.y & 8u) != 0u) {
		sky_col = sample_sky_cube(dir);
	} else if ((params.extra.y & 4u) != 0u) {
		let rdir = vec3<f32>(
			dot(params.sky_rot0.xyz, dir),
			dot(params.sky_rot1.xyz, dir),
			dot(params.sky_rot2.xyz, dir),
		);
		let y = clamp(rdir.y, -1.0, 1.0);
		if (y >= 0.0) {
			let t = sqrt(y);
			sky_col = mix(params.sky_solid.xyz, params.sky_zenith.xyz, t);
		} else {
			let t = sqrt(-y);
			sky_col = mix(params.sky_solid.xyz, params.sky_ground.xyz, t);
		}
	}
	return amb + sky_col * params.ao_sky.z;
}

fn point_atten(dist_sq: f32, range: f32) -> f32 {
	let inv_d2 = 1.0 / max(dist_sq, 1e-4);
	if (range <= 0.0) {
		return inv_d2;
	}
	let r2 = dist_sq / (range * range);
	let w = clamp(1.0 - r2 * r2, 0.0, 1.0);
	return w * w * inv_d2;
}

fn build_basis(n: vec3<f32>) -> mat3x3<f32> {
	var up = vec3<f32>(0.0, 0.0, 1.0);
	if (abs(n.z) > 0.999) {
		up = vec3<f32>(1.0, 0.0, 0.0);
	}
	let t = safe_norm(cross(up, n), vec3<f32>(1.0, 0.0, 0.0));
	let b = cross(n, t);
	return mat3x3<f32>(t, b, n);
}

fn sample_cosine_hemi(n: vec3<f32>, u1: f32, u2: f32) -> vec3<f32> {
	let r = sqrt(max(u1, 0.0));
	let phi = 2.0 * RQ_PI * u2;
	let lx = r * cos(phi);
	let ly = r * sin(phi);
	let lz = sqrt(max(1.0 - u1, 0.0));
	let basis = build_basis(n);
	return safe_norm(basis[0] * lx + basis[1] * ly + basis[2] * lz, n);
}

struct DirectResult {
	rad: vec3<f32>,
	dir_sum: vec3<f32>,
	lum_sum: f32,
}

fn eval_direct_lights(pos: vec3<f32>, n: vec3<f32>, fn_v: vec3<f32>, track_dir: bool) -> DirectResult {
	var res: DirectResult;
	let n_lights = params.counts.w;
	if (n_lights == 0u) {
		return res;
	}
	let orig = pos + fn_v * RQ_NORMAL_BIAS;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind == 3u || (kind != 0u && l.spot_area.w > 0.0)) {
			continue; // area lights and lights with a radius are sampled in sample_area_lights
		}
		var to_light = vec3<f32>(0.0);
		var atten = 1.0;
		var max_t = 1e20;
		if (kind == 0u) {
			if (l.spot_area.z > 0.0) {
				continue; // soft-angle sun sampled in sample_area_lights
			}
			to_light = -l.dir_intensity.xyz;
		} else {
			let delta = l.pos_kind.xyz - pos;
			let dist_sq = dot(delta, delta);
			if (dist_sq <= 1e-12) {
				continue;
			}
			let dist = sqrt(dist_sq);
			to_light = delta / dist;
			atten = point_atten(dist_sq, l.color_range.w);
			if (kind == 2u) {
				let cd = dot(-l.dir_intensity.xyz, to_light);
				let cone = clamp(cd * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
				atten = atten * cone * cone;
			}
			if (atten <= 0.0) {
				continue;
			}
			max_t = max(dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN);
		}
		let ndotl = dot(n, to_light);
		if (ndotl <= 0.0) {
			continue;
		}
		var cookie = vec3<f32>(1.0);
		if (kind == 2u) {
			cookie = eval_spot_cookie(l, pos);
			if (!(cookie.x > 0.0 || cookie.y > 0.0 || cookie.z > 0.0)) {
				continue;
			}
		}
		if (trace_occluded(orig, to_light, RQ_SHADOW_TMIN, max_t)) {
			continue;
		}
		let c = l.color_range.xyz * cookie * (intensity * atten * ndotl * RQ_INV_PI);
		res.rad = res.rad + c;
		if (track_dir) {
			let lum = luminance3(c);
			res.dir_sum = res.dir_sum + to_light * lum;
			res.lum_sum = res.lum_sum + lum;
		}
	}
	return res;
}

// ShapedSample is a direction toward a light of finite size: the irradiance it stands for on a surface facing it is the light's color times intensity times weight.
struct ShapedSample {
	to_light: vec3<f32>,
	dist: f32,
	weight: vec3<f32>, // zero when the light gives the point nothing this way
}

fn range_window(dist: f32, range: f32) -> f32 {
	if (range <= 0.0) {
		return 1.0;
	}
	if (dist >= range) {
		return 0.0;
	}
	let ratio = dist / range;
	let r2 = ratio * ratio;
	let w = clamp(1.0 - r2 * r2, 0.0, 1.0);
	return w * w;
}

// sample_sphere_light is sampleSphereLight: a direction uniform over the cone the sphere of point or spot light l fills, or over all directions from inside it.
fn sample_sphere_light(l: RQLight, pos: vec3<f32>, rng: ptr<function, u32>) -> ShapedSample {
	var res: ShapedSample;
	let u1 = rng_f32(rng);
	let u2 = rng_f32(rng);
	let delta = l.pos_kind.xyz - pos;
	let center = length(delta);
	var axis = vec3<f32>(0.0, 1.0, 0.0);
	if (center > 0.0) {
		axis = delta / center;
	}
	var weight = vec3<f32>(range_window(center, l.color_range.w));
	if (l.pos_kind.w > 1.5) {
		let cone = clamp(dot(-l.dir_intensity.xyz, axis) * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
		weight = weight * eval_spot_cookie(l, pos) * (cone * cone);
	}
	var radius = l.spot_area.w;
	let outside = center > radius;
	var one_minus_cos = 2.0;
	if (outside) {
		// The smallest sine a sphere is sampled with, minSphereLightSine.
		let sin_max = max(radius / center, 1e-6);
		radius = sin_max * center;
		one_minus_cos = sin_max * sin_max / (1.0 + sqrt(max(1.0 - sin_max * sin_max, 0.0)));
	}
	let r2 = radius * radius;
	if (!(weight.x > 0.0 || weight.y > 0.0 || weight.z > 0.0) || !(r2 > 1e-36)) {
		return res;
	}
	// The radiance, intensity / (pi * radius^2), over the density of the direction, 1 / (2 * pi * one_minus_cos).
	res.weight = weight * (2.0 * one_minus_cos / r2);
	let delta_cos = u1 * one_minus_cos;
	let cos_t = 1.0 - delta_cos;
	let sin_t = sqrt(max(delta_cos * (2.0 - delta_cos), 0.0));
	let phi = 2.0 * RQ_PI * u2;
	let basis = build_basis(axis);
	res.to_light = safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + axis * cos_t, axis);
	// The near side of the sphere from outside it, the far side from inside.
	let miss = center * sin_t;
	let half_chord = sqrt(max(r2 - miss * miss, 0.0));
	res.dist = center * cos_t + select(half_chord, -half_chord, outside);
	return res;
}

// sample_spread_light is sampleSpreadLight: a point of area light l uniform over the part its narrowed spread lets pos see.
fn sample_spread_light(l: RQLight, pos: vec3<f32>, rng: ptr<function, u32>) -> ShapedSample {
	var res: ShapedSample;
	let u = rng_f32(rng);
	let v = rng_f32(rng);
	let w = l.spot_area.z;
	let h = l.spot_area.w;
	let dir = l.dir_intensity.xyz;
	let right = l.right_shape.xyz;
	let up = cross(right, dir);
	let rel = pos - l.pos_kind.xyz;
	let at = vec2<f32>(dot(rel, right), dot(rel, up));
	let height = dot(rel, dir);
	if (w <= 0.0 || h <= 0.0 || height <= 0.0) {
		return res;
	}
	let half_size = vec2<f32>(0.5 * w, 0.5 * h);
	let is_disk = l.right_shape.w > 0.5;
	let light_area = w * h * select(1.0, 0.25 * RQ_PI, is_disk);
	let reach = min(height * l.cookie_meta.y, 1e18);
	let lo = max(at - vec2<f32>(reach), -half_size);
	let hi = min(at + vec2<f32>(reach), half_size);
	if (!(hi.x > lo.x) || !(hi.y > lo.y)) {
		return res;
	}
	let win = range_window(length(vec3<f32>(area_closest(at, half_size, is_disk) - at, height)), l.color_range.w);
	if (win <= 0.0) {
		return res;
	}
	var region = light_area;
	var p: vec2<f32>;
	let box_area = (hi.x - lo.x) * (hi.y - lo.y);
	if (box_area < light_area) {
		region = box_area;
		p = lo + vec2<f32>(u, v) * (hi - lo);
		let q = p / half_size;
		if (is_disk && dot(q, q) > 1.0) {
			return res;
		}
	} else {
		p = area_point(2.0 * u - 1.0, 2.0 * v - 1.0, half_size, is_disk);
	}
	let delta = l.pos_kind.xyz + right * p.x + up * p.y - pos;
	let dist_sq = dot(delta, delta);
	if (dist_sq <= 1e-12) {
		return res;
	}
	res.dist = sqrt(dist_sq);
	res.to_light = delta / res.dist;
	let cos_emit = -dot(dir, res.to_light);
	if (cos_emit <= 0.0 || cos_emit < l.cookie_meta.z) {
		return res;
	}
	res.weight = vec3<f32>(win * cos_emit * (region / light_area) / max(dist_sq, 1e-4));
	return res;
}

// area_closest is areaClosest: the point of an area light's shape nearest to offsets p in its plane.
fn area_closest(p: vec2<f32>, half_size: vec2<f32>, is_disk: bool) -> vec2<f32> {
	if (!is_disk) {
		return clamp(p, -half_size, half_size);
	}
	let q = p / half_size;
	let q2 = dot(q, q);
	if (q2 > 1.0) {
		return p / sqrt(q2);
	}
	return p;
}

// area_point is areaPoint: u and v, uniform in [-1, 1], mapped uniformly over an area light's shape.
fn area_point(u: f32, v: f32, half_size: vec2<f32>, is_disk: bool) -> vec2<f32> {
	if (!is_disk || (u == 0.0 && v == 0.0)) {
		return vec2<f32>(u, v) * half_size;
	}
	if (abs(u) > abs(v)) {
		let phi = (RQ_PI * 0.25) * (v / u);
		return vec2<f32>(cos(phi), sin(phi)) * u * half_size;
	}
	let phi = (RQ_PI * 0.5) - (RQ_PI * 0.25) * (u / v);
	return vec2<f32>(cos(phi), sin(phi)) * v * half_size;
}

fn sample_area_lights(pos: vec3<f32>, n: vec3<f32>, fn_v: vec3<f32>, rng: ptr<function, u32>, track_dir: bool) -> DirectResult {
	var res: DirectResult;
	let n_lights = params.counts.w;
	let orig = pos + fn_v * RQ_NORMAL_BIAS;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind == 0u && l.spot_area.z > 0.0) {
			let u1 = rng_f32(rng);
			let u2 = rng_f32(rng);
			let axis = -l.dir_intensity.xyz;
			let cos_max = cos(0.5 * min(l.spot_area.z, RQ_PI));
			let cos_t = 1.0 - u1 * (1.0 - cos_max);
			let sin_t = sqrt(max(1.0 - cos_t * cos_t, 0.0));
			let phi = 2.0 * RQ_PI * u2;
			let basis = build_basis(axis);
			let to_light = safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + axis * cos_t, axis);
			let ndotl = dot(n, to_light);
			if (ndotl <= 0.0) {
				continue;
			}
			if (trace_occluded(orig, to_light, RQ_SHADOW_TMIN, 1e20)) {
				continue;
			}
			let c = l.color_range.xyz * (intensity * ndotl * RQ_INV_PI);
			res.rad = res.rad + c;
			if (track_dir) {
				let lum = luminance3(c);
				res.dir_sum = res.dir_sum + to_light * lum;
				res.lum_sum = res.lum_sum + lum;
			}
			continue;
		}
		let is_sphere = (kind == 1u || kind == 2u) && l.spot_area.w > 0.0;
		if (is_sphere || (kind == 3u && l.cookie_meta.z > 0.0)) {
			var s: ShapedSample;
			if (is_sphere) {
				s = sample_sphere_light(l, pos, rng);
			} else {
				s = sample_spread_light(l, pos, rng);
			}
			let cos_surf = dot(n, s.to_light);
			if (cos_surf <= 0.0 || !(s.weight.x > 0.0 || s.weight.y > 0.0 || s.weight.z > 0.0)) {
				continue;
			}
			if (trace_occluded(orig, s.to_light, RQ_SHADOW_TMIN, max(s.dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN))) {
				continue;
			}
			let c = l.color_range.xyz * s.weight * (intensity * cos_surf * RQ_INV_PI);
			res.rad = res.rad + c;
			if (track_dir) {
				let lum = luminance3(c);
				res.dir_sum = res.dir_sum + s.to_light * lum;
				res.lum_sum = res.lum_sum + lum;
			}
			continue;
		}
		if (kind != 3u) {
			continue;
		}
		let u = 2.0 * rng_f32(rng) - 1.0;
		let v = 2.0 * rng_f32(rng) - 1.0;
		let w = l.spot_area.z;
		let h = l.spot_area.w;
		if (w <= 0.0 || h <= 0.0) {
			continue;
		}
		let dir = l.dir_intensity.xyz;
		let right = l.right_shape.xyz;
		let up = cross(right, dir);
		let rel = pos - l.pos_kind.xyz;
		if (dot(rel, dir) <= 0.0) {
			continue;
		}
		let half_w = 0.5 * w;
		let half_h = 0.5 * h;
		let is_disk = l.right_shape.w > 0.5;
		var win = 1.0;
		let range = l.color_range.w;
		if (range > 0.0) {
			var ca = dot(rel, right);
			var cb = dot(rel, up);
			if (is_disk) {
				let dx = ca / half_w;
				let dy = cb / half_h;
				let q2 = dx * dx + dy * dy;
				if (q2 > 1.0) {
					let invq = 1.0 / sqrt(q2);
					ca = ca * invq;
					cb = cb * invq;
				}
			} else {
				ca = clamp(ca, -half_w, half_w);
				cb = clamp(cb, -half_h, half_h);
			}
			let closest = l.pos_kind.xyz + right * ca + up * cb;
			let d = length(closest - pos);
			let ratio = d / range;
			let r2 = ratio * ratio;
			let wf = clamp(1.0 - r2 * r2, 0.0, 1.0);
			win = wf * wf;
			if (win <= 0.0) {
				continue;
			}
		}
		var a = u * half_w;
		var b = v * half_h;
		if (is_disk && (u != 0.0 || v != 0.0)) {
			var r_d = 0.0;
			var phi_d = 0.0;
			if (abs(u) > abs(v)) {
				r_d = u;
				phi_d = (RQ_PI * 0.25) * (v / u);
			} else {
				r_d = v;
				phi_d = (RQ_PI * 0.5) - (RQ_PI * 0.25) * (u / v);
			}
			a = r_d * cos(phi_d) * half_w;
			b = r_d * sin(phi_d) * half_h;
		}
		let qpt = l.pos_kind.xyz + right * a + up * b;
		let delta = qpt - pos;
		let dist_sq = dot(delta, delta);
		if (dist_sq <= 1e-12) {
			continue;
		}
		let dist = sqrt(dist_sq);
		let to_light = delta / dist;
		let cos_emit = -dot(dir, to_light);
		let cos_surf = dot(n, to_light);
		if (cos_emit <= 0.0 || cos_surf <= 0.0) {
			continue;
		}
		if (trace_occluded(orig, to_light, RQ_SHADOW_TMIN, max(dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN))) {
			continue;
		}
		let c = l.color_range.xyz * (intensity * win * cos_surf * cos_emit / max(dist_sq, 1e-4) * RQ_INV_PI);
		res.rad = res.rad + c;
		if (track_dir) {
			let lum = luminance3(c);
			res.dir_sum = res.dir_sum + to_light * lum;
			res.lum_sum = res.lum_sum + lum;
		}
	}
	return res;
}

fn sample_direct_emissive(pos: vec3<f32>, n: vec3<f32>, fn_v: vec3<f32>, rng: ptr<function, u32>, track_dir: bool) -> DirectResult {
	var res: DirectResult;
	let em_count = params.extra.x;
	if (em_count == 0u) {
		return res;
	}
	let u = rng_f32(rng);
	var lo = 0u;
	var hi = em_count - 1u;
	while (lo < hi) {
		let mid = (lo + hi) >> 1u;
		if (emissives[mid].y < u) {
			lo = mid + 1u;
		} else {
			hi = mid;
		}
	}
	let et = emissives[lo];
	let tri = tris[u32(et.x + 0.5)];
	let su0 = sqrt(rng_f32(rng));
	let b1 = rng_f32(rng) * su0;
	let b2 = su0 - b1;
	let qpt = tri.v0_u0.xyz + tri.e1_v0.xyz * b1 + tri.e2_area.xyz * b2;
	let delta = qpt - pos;
	let dist_sq = dot(delta, delta);
	if (dist_sq < 1e-6) {
		return res;
	}
	let dist = sqrt(dist_sq);
	let ldir = delta / dist;
	let cos_surf = dot(n, ldir);
	if (cos_surf <= 0.0) {
		return res;
	}
	var cos_emit = dot(tri.fn_v2.xyz, -ldir);
	let dbl = (tri.meta.x & 1u) != 0u;
	if (dbl) {
		cos_emit = abs(cos_emit);
	}
	if (cos_emit <= 0.0) {
		return res;
	}
	let orig = pos + fn_v * RQ_NORMAL_BIAS;
	let max_t = dist - RQ_NORMAL_BIAS * 2.0;
	if (max_t > RQ_SHADOW_TMIN && trace_occluded(orig, ldir, RQ_SHADOW_TMIN, max_t)) {
		return res;
	}
	let geom = (cos_surf * cos_emit) / max(dist_sq, 1e-4);
	let weight = geom * RQ_INV_PI / max(et.z, 1e-12);
	let c = clamp_rad(eval_tri_emissive(tri, vec2<f32>(b1, b2)) * weight, RQ_MAX_SAMPLE_CLAMP);
	res.rad = c;
	if (track_dir) {
		let lum = luminance3(c);
		res.dir_sum = ldir * lum;
		res.lum_sum = lum;
	}
	return res;
}

fn hit_normals(tri: RQTri, bary: vec2<f32>, ray_dir: vec3<f32>) -> array<vec3<f32>, 2> {
	let bw = max(1.0 - bary.x - bary.y, 0.0);
	var n = safe_norm(tri.n0_u1.xyz * bw + tri.n1_v1.xyz * bary.x + tri.n2_u2.xyz * bary.y, tri.fn_v2.xyz);
	var fn_v = tri.fn_v2.xyz;
	let dbl = (tri.meta.x & 1u) != 0u;
	if (dbl && dot(fn_v, ray_dir) > 0.0) {
		n = -n;
		fn_v = -fn_v;
	}
	return array<vec3<f32>, 2>(n, fn_v);
}

fn trace_indirect_path(start_orig: vec3<f32>, start_dir: vec3<f32>, max_bounces: u32, rng: ptr<function, u32>) -> vec3<f32> {
	var total = vec3<f32>(0.0);
	var throughput = vec3<f32>(1.0);
	var orig = start_orig;
	var dir = start_dir;
	for (var b = 1u; b <= max_bounces; b = b + 1u) {
		let h = trace_closest(orig, dir, RQ_SHADOW_TMIN, 1e20, 0x01u);
		if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
			total = total + throughput * eval_sky(dir);
			break;
		}
		let tri = tris[h.instance_custom_data + h.primitive_index];
		let albedo = eval_tri_albedo(tri, h.barycentrics);
		throughput = throughput * albedo;
		if (throughput.x < 1e-4 && throughput.y < 1e-4 && throughput.z < 1e-4) {
			break;
		}
		let hit_pos = orig + dir * h.t;
		let norms = hit_normals(tri, h.barycentrics, dir);
		let hn = norms[0];
		let hfn = norms[1];

		var dl = eval_direct_lights(hit_pos, hn, hfn, false).rad;
		if (params.extra.x > 0u) {
			dl = dl + sample_direct_emissive(hit_pos, hn, hfn, rng, false).rad;
		}
		dl = dl + sample_area_lights(hit_pos, hn, hfn, rng, false).rad;
		total = total + throughput * dl;

		if (b == max_bounces) {
			break;
		}
		var next_dir = sample_cosine_hemi(hn, rng_f32(rng), rng_f32(rng));
		if (dot(next_dir, hfn) <= 0.0) {
			next_dir = sample_cosine_hemi(hfn, rng_f32(rng), rng_f32(rng));
		}
		orig = hit_pos + hfn * RQ_NORMAL_BIAS;
		dir = next_dir;
	}
	return total;
}
`

const rqLightmapWGSL = rqCommonWGSL + `
@compute @workgroup_size(64)
fn bake_lightmap(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * params.extra.w + gid.x;
	if (idx >= params.counts.x) {
		return;
	}
	let p_seed = work[idx * 3u];
	let p = p_seed.xyz;
	let n = work[idx * 3u + 1u].xyz;
	let fn_v = work[idx * 3u + 2u].xyz;
	let samples = params.counts.y;
	let bounces = params.counts.z;
	let track_dir = (params.extra.y & 1u) != 0u;

	var rng = rng_init(params.extra.z, idx, u32(p_seed.w));
	let direct = eval_direct_lights(p, n, fn_v, track_dir);

	let cp_u1 = rng_f32(&rng);
	let cp_u2 = rng_f32(&rng);

	var em_acc = vec3<f32>(0.0);
	var ind_acc = vec3<f32>(0.0);
	var ind_dir = vec3<f32>(0.0);
	var ind_lum = 0.0;

	for (var s = 0u; s < samples; s = s + 1u) {
		if (params.extra.x > 0u) {
			let er = sample_direct_emissive(p, n, fn_v, &rng, track_dir);
			em_acc = em_acc + er.rad;
			ind_dir = ind_dir + er.dir_sum;
			ind_lum = ind_lum + er.lum_sum;
		}
		let ar = sample_area_lights(p, n, fn_v, &rng, track_dir);
		em_acc = em_acc + ar.rad;
		ind_dir = ind_dir + ar.dir_sum;
		ind_lum = ind_lum + ar.lum_sum;

		if (bounces == 0u) {
			continue;
		}
		let fs = f32(s + 1u);
		let f1 = cp_u1 + fs * 0.754877666;
		let f2 = cp_u2 + fs * 0.569840291;
		let u1 = f1 - floor(f1);
		let u2 = f2 - floor(f2);
		var first_dir = sample_cosine_hemi(n, u1, u2);
		if (dot(first_dir, fn_v) <= 0.0) {
			first_dir = sample_cosine_hemi(fn_v, u1, u2);
		}
		let path_rad = clamp_rad(trace_indirect_path(p + fn_v * RQ_NORMAL_BIAS, first_dir, bounces, &rng), RQ_MAX_INDIRECT_CLAMP);
		ind_acc = ind_acc + path_rad;
		if (track_dir) {
			let pl = luminance3(path_rad);
			ind_dir = ind_dir + first_dir * pl;
			ind_lum = ind_lum + pl;
		}
	}

	let inv_s = 1.0 / f32(max(samples, 1u));
	let direct_total = direct.rad + em_acc * inv_s;
	var indirect_total = ind_acc * inv_s;

	if (params.ao_sky.x > 0.0 && params.ao_sky.y > 0.0) {
		let ao_count = u32(max(params.ao_sky.w, 1.0));
		let orig = p + fn_v * RQ_NORMAL_BIAS;
		var unocc = 0u;
		for (var k = 0u; k < ao_count; k = k + 1u) {
			var ad = sample_cosine_hemi(n, rng_f32(&rng), rng_f32(&rng));
			if (dot(ad, fn_v) <= 0.0) {
				ad = sample_cosine_hemi(fn_v, rng_f32(&rng), rng_f32(&rng));
			}
			if (!trace_occluded(orig, ad, RQ_SHADOW_TMIN, params.ao_sky.x)) {
				unocc = unocc + 1u;
			}
		}
		let ao = f32(unocc) / f32(ao_count);
		indirect_total = indirect_total * (1.0 - params.ao_sky.y * (1.0 - ao));
	}

	let irr = direct_total + indirect_total;
	var dom_dir = n;
	var coherence = 0.0;
	if (track_dir) {
		let total_dir = direct.dir_sum + ind_dir * inv_s;
		let total_lum = direct.lum_sum + ind_lum * inv_s;
		if (total_lum > 1e-6) {
			let dlen = length(total_dir);
			if (dlen > 1e-6) {
				dom_dir = total_dir / dlen;
				coherence = clamp(dlen / total_lum, 0.0, 1.0);
			}
		}
	}
	output[idx * 2u] = vec4<f32>(irr, coherence);
	output[idx * 2u + 1u] = vec4<f32>(dom_dir, 0.0);
}
`

const rqProbeSHWGSL = rqCommonWGSL + `
fn sh_add_dir(sh: ptr<function, array<vec3<f32>, 9>>, dir: vec3<f32>, rad: vec3<f32>, scale: f32) {
	let d = safe_norm(dir, vec3<f32>(0.0, 1.0, 0.0));
	let x = d.x;
	let y = d.y;
	let z = d.z;
	let c = rad * scale;
	// Cosine-convolved L2 SH constants matching render3d.ProjectDirectionIrradianceSH.
	// C0*A0 = 0.28209479 * 3.14159265 = 0.88622693
	// C1*A1 = 0.48860251 * 2.09439510 = 1.02332671
	// C2*A2 = 1.09254843 * 0.78539816 = 0.85808553
	// C3*A2 = 0.31539157 * 0.78539816 = 0.24770796
	// C4*A2 = 0.54627422 * 0.78539816 = 0.42904277
	(*sh)[0] = (*sh)[0] + c * 0.88622693;
	(*sh)[1] = (*sh)[1] + c * (1.02332671 * y);
	(*sh)[2] = (*sh)[2] + c * (1.02332671 * z);
	(*sh)[3] = (*sh)[3] + c * (1.02332671 * x);
	(*sh)[4] = (*sh)[4] + c * (0.85808553 * x * y);
	(*sh)[5] = (*sh)[5] + c * (0.85808553 * y * z);
	(*sh)[6] = (*sh)[6] + c * (0.24770796 * (3.0 * z * z - 1.0));
	(*sh)[7] = (*sh)[7] + c * (0.85808553 * x * z);
	(*sh)[8] = (*sh)[8] + c * (0.42904277 * (x * x - y * y));
}

@compute @workgroup_size(64)
fn bake_probes(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * params.extra.w + gid.x;
	if (idx >= params.counts.x) {
		return;
	}
	let pos_id = work[idx];
	let pos = pos_id.xyz;
	let probe_id = u32(pos_id.w + 0.5);
	let n_rays = params.counts.y;
	let bounces = params.counts.z;
	let n_lights = params.counts.w;
	var rng = rng_init(params.extra.z ^ 0x517cc1b7u, probe_id, 0u);

	var sh = array<vec3<f32>, 9>(
		vec3<f32>(0.0), vec3<f32>(0.0), vec3<f32>(0.0),
		vec3<f32>(0.0), vec3<f32>(0.0), vec3<f32>(0.0),
		vec3<f32>(0.0), vec3<f32>(0.0), vec3<f32>(0.0),
	);

	// 1. Direct static lights visible from probe position.
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind == 3u) {
			continue;
		}
		var to_light = vec3<f32>(0.0);
		var atten = 1.0;
		var max_t = 1e20;
		if (kind == 0u) {
			to_light = -l.dir_intensity.xyz;
		} else {
			let delta = l.pos_kind.xyz - pos;
			let dist_sq = dot(delta, delta);
			if (dist_sq <= 1e-12) {
				continue;
			}
			let dist = sqrt(dist_sq);
			to_light = delta / dist;
			atten = point_atten(max(dist_sq, 0.25), l.color_range.w);
			if (kind == 2u) {
				let cd = dot(-l.dir_intensity.xyz, to_light);
				let cone = clamp(cd * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
				atten = atten * cone * cone;
			}
			if (atten <= 0.0) {
				continue;
			}
			max_t = max(dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN);
		}
		var cookie = vec3<f32>(1.0);
		if (kind == 2u) {
			cookie = eval_spot_cookie(l, pos);
			if (!(cookie.x > 0.0 || cookie.y > 0.0 || cookie.z > 0.0)) {
				continue;
			}
		}
		if (trace_occluded(pos, to_light, RQ_SHADOW_TMIN, max_t)) {
			continue;
		}
		let e = l.color_range.xyz * cookie * (intensity * atten);
		sh_add_dir(&sh, to_light, e, 1.0);
	}

	// 2. Fibonacci sphere rays for indirect light, emissives, and sky.
	let d_omega = 4.0 * RQ_PI / f32(max(n_rays, 1u));
	let golden = 2.39996323;
	for (var i = 0u; i < n_rays; i = i + 1u) {
		let y = clamp(1.0 - (2.0 * (f32(i) + rng_f32(&rng)) / f32(max(n_rays, 1u))), -1.0, 1.0);
		let r = sqrt(max(1.0 - y * y, 0.0));
		let theta = golden * f32(i);
		let dir = vec3<f32>(cos(theta) * r, y, sin(theta) * r);

		let h = trace_closest(pos, dir, RQ_SHADOW_TMIN, 1e20, 0x01u);
		var rad = vec3<f32>(0.0);
		if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
			rad = eval_sky(dir);
		} else {
			let tri = tris[h.instance_custom_data + h.primitive_index];
			rad = eval_tri_emissive(tri, h.barycentrics);
			let albedo = eval_tri_albedo(tri, h.barycentrics);
			if (albedo.x > 1e-4 || albedo.y > 1e-4 || albedo.z > 1e-4) {
				let hit_pos = pos + dir * h.t;
				let norms = hit_normals(tri, h.barycentrics, dir);
				let hn = norms[0];
				let hfn = norms[1];
				var dl = eval_direct_lights(hit_pos, hn, hfn, false).rad;
				if (params.extra.x > 0u) {
					dl = dl + sample_direct_emissive(hit_pos, hn, hfn, &rng, false).rad;
				}
				dl = dl + sample_area_lights(hit_pos, hn, hfn, &rng, false).rad;
				rad = rad + albedo * dl;
				if (bounces > 1u) {
					var next_dir = sample_cosine_hemi(hn, rng_f32(&rng), rng_f32(&rng));
					if (dot(next_dir, hfn) <= 0.0) {
						next_dir = sample_cosine_hemi(hfn, rng_f32(&rng), rng_f32(&rng));
					}
					let ind = trace_indirect_path(hit_pos + hfn * RQ_NORMAL_BIAS, next_dir, bounces - 1u, &rng);
					rad = rad + albedo * ind;
				}
			}
		}
		rad = clamp_rad(rad, RQ_MAX_SAMPLE_CLAMP);
		sh_add_dir(&sh, dir, rad, d_omega);
	}

	let base = idx * 9u;
	for (var k = 0u; k < 9u; k = k + 1u) {
		output[base + k] = vec4<f32>(sh[k], 0.0);
	}
}
`

// rqProbeValidityWGSL casts Fibonacci sphere rays without backface culling to measure single-sided
// backface hit fraction, closest backface escape vector, and nearby wall outward normal per probe.
const rqProbeValidityWGSL = rqCommonWGSL + `
@compute @workgroup_size(64)
fn probe_validity(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * params.extra.w + gid.x;
	if (idx >= params.counts.x) {
		return;
	}
	let pos = work[idx].xyz;
	let n_rays = max(params.counts.y, 1u);
	let wall_rad = params.ao_sky.x; // reuse ao_radius slot for wallNormalRadius
	let golden = 2.39996323;

	var backface_hits = 0u;
	var min_back_t = 1e20;
	var min_back_dir = vec3<f32>(0.0);
	var back_dir_sum = vec3<f32>(0.0);
	var wall_n_sum = vec3<f32>(0.0);
	var min_front_t = 1e20;
	var min_front_n = vec3<f32>(0.0);

	for (var i = 0u; i < n_rays; i = i + 1u) {
		let y = clamp(1.0 - (2.0 * (f32(i) + 0.5) / f32(n_rays)), -1.0, 1.0);
		let r = sqrt(max(1.0 - y * y, 0.0));
		let theta = golden * f32(i);
		let dir = vec3<f32>(cos(theta) * r, y, sin(theta) * r);

		var q: ray_query;
		rayQueryInitialize(&q, rq_scene, RayDesc(RAY_FLAG_NONE, 0x01u, RQ_SHADOW_TMIN, 1e20, pos, dir));
		while (rayQueryProceed(&q)) {
			let c = rayQueryGetCandidateIntersection(&q);
			if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
				let ti = c.instance_custom_data + c.primitive_index;
				if (alpha_mask_passes(ti, c.barycentrics)) {
					rayQueryConfirmIntersection(&q);
				}
			}
		}
		let h = rayQueryGetCommittedIntersection(&q);
		if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
			continue;
		}
		let tri = tris[h.instance_custom_data + h.primitive_index];
		let dbl = (tri.meta.x & 3u) == 1u;
		if (!dbl && !h.front_face) {
			backface_hits = backface_hits + 1u;
			let w = 1.0 / max(h.t, 0.05);
			back_dir_sum = back_dir_sum + dir * w;
			if (h.t < min_back_t) {
				min_back_t = h.t;
				min_back_dir = dir;
			}
		} else {
			var fn_v = tri.fn_v2.xyz;
			if (dbl && dot(fn_v, dir) > 0.0) {
				fn_v = -fn_v;
			}
			if (h.t < min_front_t) {
				min_front_t = h.t;
				min_front_n = fn_v;
			}
			if (wall_rad > 0.0 && h.t <= wall_rad) {
				let w = 1.0 / max(h.t, 0.05);
				wall_n_sum = wall_n_sum + fn_v * w;
			}
		}
	}

	let bf_frac = f32(backface_hits) / f32(n_rays);
	// Output 3 vec4s per probe:
	// [0]: (backfaceFrac, minBackT, minFrontT, 0)
	// [1]: (minBackDir.xyz, 0)
	// [2]: (wallNormalSum.xyz, 0) — falls back to minFrontN if wall_n_sum is zero
	let base = idx * 3u;
	output[base + 0u] = vec4<f32>(bf_frac, min_back_t, min_front_t, 0.0);
	let esc_dir = select(min_back_dir, safe_norm(back_dir_sum, min_back_dir), dot(min_back_dir, min_back_dir) < 0.5);
	output[base + 1u] = vec4<f32>(esc_dir, 0.0);
	var wn = vec3<f32>(0.0);
	if (dot(wall_n_sum, wall_n_sum) > 1e-8) {
		wn = safe_norm(wall_n_sum, min_front_n);
	} else if (wall_rad > 0.0 && min_front_t <= wall_rad && dot(min_front_n, min_front_n) > 1e-8) {
		wn = safe_norm(min_front_n, vec3<f32>(0.0));
	}
	output[base + 2u] = vec4<f32>(wn, 0.0);
}
`

// rqCameraBatchWGSL traces batched rays for RenderCamera using native gpu.RayQuery (BLAS/TLAS).
const rqCameraBatchWGSL = rqCommonWGSL + `
@compute @workgroup_size(64)
fn trace_camera_rays(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * params.extra.w + gid.x;
	if (idx >= params.counts.x) {
		return;
	}
	let o_min = work[idx * 3u];
	let d_max = work[idx * 3u + 1u];
	let meta = work[idx * 3u + 2u];
	if (o_min.w < 0.0) {
		output[idx * 2u] = vec4<f32>(-1.0, 0.0, 0.0, 0.0);
		output[idx * 2u + 1u] = vec4<f32>(0.0);
		return;
	}
	let ray_flags = u32(meta.x + 0.5);
	let cull_mask = u32(meta.y + 0.5);
	var q: ray_query;
	rayQueryInitialize(&q, rq_scene, RayDesc(ray_flags, cull_mask, o_min.w, d_max.w, o_min.xyz, d_max.xyz));
	while (rayQueryProceed(&q)) {
		let c = rayQueryGetCandidateIntersection(&q);
		if (c.kind == RAY_QUERY_INTERSECTION_TRIANGLE) {
			let ti = c.instance_custom_data + c.primitive_index;
			if (alpha_mask_passes(ti, c.barycentrics)) {
				rayQueryConfirmIntersection(&q);
			}
		}
	}
	let h = rayQueryGetCommittedIntersection(&q);
	if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
		output[idx * 2u] = vec4<f32>(-1.0, 0.0, 0.0, 0.0);
		output[idx * 2u + 1u] = vec4<f32>(0.0);
		return;
	}
	let ti = h.instance_custom_data + h.primitive_index;
	output[idx * 2u] = vec4<f32>(f32(ti), h.t, h.barycentrics.x, h.barycentrics.y);
	output[idx * 2u + 1u] = vec4<f32>(select(0.0, 1.0, h.front_face), 0.0, 0.0, 0.0);
}
`

// rqCameraFullWGSL runs the complete camera path-tracing loop (primary rays, metallic-roughness
// PBR direct lighting, multi-bounce GGX/diffuse indirect transport, emissives, spot cookies, and
// sky) on the GPU in large compute dispatches with zero per-bounce host round trips.
const rqCameraFullWGSL = rqCommonWGSL + render3d.PBRReflectWGSL + `
fn cam_power_heuristic(pa: f32, pb: f32) -> f32 {
	let a2 = pa * pa;
	let d = a2 + pb * pb;
	if (!(d > 0.0)) {
		return 0.0;
	}
	return a2 / d;
}

fn cam_eval_sky_bg(dir: vec3<f32>) -> vec3<f32> {
	if ((params.extra.y & 32u) == 0u) {
		return vec3<f32>(0.0);
	}
	var sky_col = params.sky_solid.xyz;
	if ((params.extra.y & 8u) != 0u) {
		sky_col = sample_sky_cube(dir);
	} else if ((params.extra.y & 4u) != 0u) {
		let rdir = vec3<f32>(
			dot(params.sky_rot0.xyz, dir),
			dot(params.sky_rot1.xyz, dir),
			dot(params.sky_rot2.xyz, dir),
		);
		let y = clamp(rdir.y, -1.0, 1.0);
		if (y >= 0.0) {
			sky_col = mix(params.sky_solid.xyz, params.sky_zenith.xyz, sqrt(y));
		} else {
			sky_col = mix(params.sky_solid.xyz, params.sky_ground.xyz, sqrt(-y));
		}
	}
	return sky_col * work[4].w;
}

fn cam_transform_point_inv_vp(p: vec3<f32>) -> vec3<f32> {
	let c = work[0] * p.x + work[1] * p.y + work[2] * p.z + work[3];
	if (abs(c.w) > 1e-12) {
		return c.xyz / c.w;
	}
	return c.xyz;
}

fn cam_ggx_alpha(roughness: f32) -> f32 {
	let r = clamp(roughness, 0.045, 1.0);
	return r * r;
}

fn cam_ggx_reflect_pdf(ndoth: f32, ndotv: f32, alpha: f32) -> f32 {
	let a2 = alpha * alpha;
	let denom = ndoth * ndoth * (a2 - 1.0) + 1.0;
	let d = a2 / (RQ_PI * denom * denom);
	let nv = max(ndotv, 1e-4);
	let g1 = 2.0 * nv / (nv + sqrt(a2 + (1.0 - a2) * nv * nv));
	return d * g1 / (4.0 * nv);
}

fn cam_pdf_reflect(n: vec3<f32>, v: vec3<f32>, l: vec3<f32>, p_diff: f32, p_spec: f32, alpha: f32) -> f32 {
	let ndotl = dot(n, l);
	let ndotv = dot(n, v);
	if (ndotl <= 0.0 || ndotv <= 0.0) {
		return 0.0;
	}
	var pdf = p_diff * ndotl * RQ_INV_PI;
	if (p_spec > 0.0) {
		let h_raw = v + l;
		let h_len2 = dot(h_raw, h_raw);
		if (h_len2 > 1e-12) {
			let ndoth = max(dot(n, h_raw / sqrt(h_len2)), 0.0);
			pdf = pdf + p_spec * cam_ggx_reflect_pdf(ndoth, ndotv, alpha);
		}
	}
	return pdf;
}

fn cam_sample_ggx_vndf(n: vec3<f32>, v: vec3<f32>, alpha: f32, u1: f32, u2: f32) -> vec3<f32> {
	let basis = build_basis(n);
	let t = basis[0];
	let b = basis[1];
	let lv = vec3<f32>(dot(v, t), dot(v, b), dot(v, n));
	let vh = safe_norm(vec3<f32>(alpha * lv.x, alpha * lv.y, lv.z), vec3<f32>(0.0, 0.0, 1.0));
	let lensq = vh.x * vh.x + vh.y * vh.y;
	var t1 = vec3<f32>(1.0, 0.0, 0.0);
	if (lensq > 1e-12) {
		let inv_l = 1.0 / sqrt(lensq);
		t1 = vec3<f32>(-vh.y * inv_l, vh.x * inv_l, 0.0);
	}
	let t2 = cross(vh, t1);
	let r = sqrt(max(u1, 0.0));
	let phi = 2.0 * RQ_PI * u2;
	let p1 = r * cos(phi);
	var p2 = r * sin(phi);
	let s = 0.5 * (1.0 + vh.z);
	p2 = (1.0 - s) * sqrt(max(1.0 - p1 * p1, 0.0)) + s * p2;
	let nh = t1 * p1 + t2 * p2 + vh * sqrt(max(1.0 - p1 * p1 - p2 * p2, 0.0));
	let ne = safe_norm(vec3<f32>(alpha * nh.x, alpha * nh.y, max(nh.z, 1e-6)), vec3<f32>(0.0, 0.0, 1.0));
	return safe_norm(t * ne.x + b * ne.y + n * ne.z, n);
}

struct CamSurface {
	base: vec3<f32>,
	metallic: f32,
	roughness: f32,
	alpha: f32,
	occlusion: f32,
	p_diff: f32,
	p_spec: f32,
	unlit: u32,
}

fn cam_eval_surface(tri: RQTri, bary: vec2<f32>, ndotv_in: f32) -> CamSurface {
	var cs: CamSurface;
	cs.occlusion = 1.0;
	let mi = tri.meta.y;
	if (mi == RQ_NONE_U32) {
		return cs;
	}
	let mb = mi * 6u;
	let uv_tr = bitcast<vec4<f32>>(materials_aux[mb + 2u]);
	let info = materials_aux[mb + 3u];
	let base_met = bitcast<vec4<f32>>(materials_aux[mb + 4u]);
	let extra_m = materials_aux[mb + 5u];

	var base = base_met.xyz;
	if (info.x != RQ_NONE_U32) {
		let s = sample_tri_srgb(tri, bary, uv_tr, info.x, info.z & 255u);
		base = base * s.xyz;
	}
	if (tri.meta.z != RQ_NONE_U32) {
		let vc = eval_tri_vcolor(tri, bary);
		base = vec3<f32>(
			non_neg_f32(base.x * non_neg_f32(vc.x)),
			non_neg_f32(base.y * non_neg_f32(vc.y)),
			non_neg_f32(base.z * non_neg_f32(vc.z)),
		);
	}
	cs.base = vec3<f32>(non_neg_f32(base.x), non_neg_f32(base.y), non_neg_f32(base.z));
	cs.unlit = (info.w >> 3u) & 1u;

	var metallic = base_met.w;
	var roughness = bitcast<f32>(extra_m.x);
	if (extra_m.z != RQ_NONE_U32) {
		let mr = sample_tri_linear(tri, bary, uv_tr, extra_m.z, (info.z >> 16u) & 255u);
		roughness = roughness * mr.y;
		metallic = metallic * mr.z;
	}
	metallic = clamp(metallic, 0.0, 1.0);
	roughness = clamp(roughness, 0.0, 1.0);
	cs.metallic = metallic;
	cs.roughness = roughness;
	cs.alpha = cam_ggx_alpha(roughness);

	if (extra_m.w != RQ_NONE_U32) {
		let occ_str = bitcast<f32>(extra_m.y);
		if (occ_str > 0.0) {
			let occ_r = sample_tri_linear(tri, bary, uv_tr, extra_m.w, (info.z >> 24u) & 255u).x;
			cs.occlusion = 1.0 + occ_str * (occ_r - 1.0);
		}
	}

	let ndotv = clamp(ndotv_in, 1e-4, 1.0);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), cs.base, metallic);
	let t = clamp(1.0 - ndotv, 0.0, 1.0);
	let t2 = t * t;
	let fv = luminance3(f0 + (vec3<f32>(1.0) - f0) * (t2 * t2 * t));
	let base_lum = max(luminance3(cs.base), 0.0);
	let w_spec = fv;
	let w_diff = (1.0 - metallic) * base_lum * (1.0 - fv);
	let w_sum = w_spec + w_diff;
	if (w_sum > 1e-8) {
		cs.p_diff = w_diff / w_sum;
		cs.p_spec = w_spec / w_sum;
	}
	return cs;
}

fn cam_area_lights_along(orig: vec3<f32>, ray_dir: vec3<f32>, t_max: f32, bsdf_pdf: f32) -> vec3<f32> {
	var total = vec3<f32>(0.0);
	let n_lights = params.counts.w;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind != 3u) {
			continue;
		}
		let w = l.spot_area.z;
		let h = l.spot_area.w;
		if (w <= 0.0 || h <= 0.0) {
			continue;
		}
		let ldir = l.dir_intensity.xyz;
		let cos_emit = -dot(ldir, ray_dir);
		if (cos_emit <= 1e-6) {
			continue;
		}
		let t = dot(l.pos_kind.xyz - orig, ldir) / dot(ldir, ray_dir);
		if (!(t > RQ_SHADOW_TMIN) || t >= t_max) {
			continue;
		}
		let hit_p = orig + ray_dir * t;
		let rel = hit_p - l.pos_kind.xyz;
		let right = l.right_shape.xyz;
		let up = cross(right, ldir);
		let u = dot(rel, right);
		let v = dot(rel, up);
		let half_w = 0.5 * w;
		let half_h = 0.5 * h;
		let is_disk = l.right_shape.w > 0.5;
		if (is_disk) {
			let dx = u / half_w;
			let dy = v / half_h;
			if (dx * dx + dy * dy > 1.0) {
				continue;
			}
		} else if (abs(u) > half_w || abs(v) > half_h) {
			continue;
		}
		var win = 1.0;
		let range = l.color_range.w;
		if (range > 0.0) {
			let o = orig - l.pos_kind.xyz;
			var cu = dot(o, right);
			var cv = dot(o, up);
			if (is_disk) {
				let dx = cu / half_w;
				let dy = cv / half_h;
				let q2 = dx * dx + dy * dy;
				if (q2 > 1.0) {
					let invq = 1.0 / sqrt(q2);
					cu = cu * invq;
					cv = cv * invq;
				}
			} else {
				cu = clamp(cu, -half_w, half_w);
				cv = clamp(cv, -half_h, half_h);
			}
			let closest = l.pos_kind.xyz + right * cu + up * cv;
			let ratio = length(closest - orig) / range;
			let r2 = ratio * ratio;
			let wf = clamp(1.0 - r2 * r2, 0.0, 1.0);
			win = wf * wf;
		}
		let area = select(w * h, 0.25 * RQ_PI * w * h, is_disk);
		var mis_w = 1.0;
		if (bsdf_pdf > 0.0) {
			let light_pdf = (t * t) / (area * cos_emit);
			mis_w = cam_power_heuristic(bsdf_pdf, light_pdf);
		}
		total = total + l.color_range.xyz * (intensity / area * win * mis_w);
	}
	return total;
}

fn cam_direct_light(pos: vec3<f32>, n: vec3<f32>, fn_v: vec3<f32>, v: vec3<f32>, cs: CamSurface, mis: bool, rng: ptr<function, u32>) -> vec3<f32> {
	if (dot(n, v) <= 0.0) {
		return vec3<f32>(0.0);
	}
	var total = vec3<f32>(0.0);
	let orig = pos + fn_v * RQ_NORMAL_BIAS;
	let n_lights = params.counts.w;
	for (var i = 0u; i < n_lights; i = i + 1u) {
		let l = lights[i];
		let intensity = l.dir_intensity.w;
		if (intensity <= 0.0) {
			continue;
		}
		let kind = u32(l.pos_kind.w + 0.5);
		if (kind == 3u) {
			let u = 2.0 * rng_f32(rng) - 1.0;
			let vv = 2.0 * rng_f32(rng) - 1.0;
			let w = l.spot_area.z;
			let h = l.spot_area.w;
			if (w <= 0.0 || h <= 0.0) {
				continue;
			}
			let ldir = l.dir_intensity.xyz;
			let right = l.right_shape.xyz;
			let up = cross(right, ldir);
			let rel = pos - l.pos_kind.xyz;
			if (dot(rel, ldir) <= 0.0) {
				continue;
			}
			let half_w = 0.5 * w;
			let half_h = 0.5 * h;
			let is_disk = l.right_shape.w > 0.5;
			var win = 1.0;
			let range = l.color_range.w;
			if (range > 0.0) {
				var ca = dot(rel, right);
				var cb = dot(rel, up);
				if (is_disk) {
					let dx = ca / half_w;
					let dy = cb / half_h;
					let q2 = dx * dx + dy * dy;
					if (q2 > 1.0) {
						let invq = 1.0 / sqrt(q2);
						ca = ca * invq;
						cb = cb * invq;
					}
				} else {
					ca = clamp(ca, -half_w, half_w);
					cb = clamp(cb, -half_h, half_h);
				}
				let closest = l.pos_kind.xyz + right * ca + up * cb;
				let d = length(closest - pos);
				let ratio = d / range;
				let r2 = ratio * ratio;
				let wf = clamp(1.0 - r2 * r2, 0.0, 1.0);
				win = wf * wf;
				if (win <= 0.0) {
					continue;
				}
			}
			var a = u * half_w;
			var b = vv * half_h;
			if (is_disk && (u != 0.0 || vv != 0.0)) {
				var r_d = 0.0;
				var phi_d = 0.0;
				if (abs(u) > abs(vv)) {
					r_d = u;
					phi_d = (RQ_PI * 0.25) * (vv / u);
				} else {
					r_d = vv;
					phi_d = (RQ_PI * 0.5) - (RQ_PI * 0.25) * (u / vv);
				}
				a = r_d * cos(phi_d) * half_w;
				b = r_d * sin(phi_d) * half_h;
			}
			let qpt = l.pos_kind.xyz + right * a + up * b;
			let delta = qpt - pos;
			let dist_sq = dot(delta, delta);
			if (dist_sq <= 1e-12) {
				continue;
			}
			let dist = sqrt(dist_sq);
			let to_light = delta / dist;
			let cos_emit = -dot(ldir, to_light);
			let ndotl = dot(n, to_light);
			if (cos_emit <= 0.0 || ndotl <= 0.0 || dot(to_light, fn_v) <= 0.0) {
				continue;
			}
			if (trace_occluded(orig, to_light, RQ_SHADOW_TMIN, max(dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN))) {
				continue;
			}
			let area = select(w * h, 0.25 * RQ_PI * w * h, is_disk);
			let light_pdf = dist_sq / (area * cos_emit);
			var mis_w = 1.0;
			if (mis) {
				let bsdf_pdf = cam_pdf_reflect(n, v, to_light, cs.p_diff, cs.p_spec, cs.alpha);
				mis_w = cam_power_heuristic(light_pdf, bsdf_pdf);
			}
			let f = pbr_brdf(n, v, to_light, cs.base, cs.metallic, cs.roughness);
			let k = intensity * win * ndotl * cos_emit / max(dist_sq, 1e-4) * mis_w;
			total = total + f * l.color_range.xyz * k;
			continue;
		}
		var to_light = vec3<f32>(0.0);
		var atten = 1.0;
		var max_t = 1e20;
		if (kind == 0u) {
			if (l.spot_area.z > 0.0) {
				let u1 = rng_f32(rng);
				let u2 = rng_f32(rng);
				let axis = -l.dir_intensity.xyz;
				let cos_max = cos(0.5 * min(l.spot_area.z, RQ_PI));
				let cos_t = 1.0 - u1 * (1.0 - cos_max);
				let sin_t = sqrt(max(1.0 - cos_t * cos_t, 0.0));
				let phi = 2.0 * RQ_PI * u2;
				let basis = build_basis(axis);
				to_light = safe_norm(basis[0] * (sin_t * cos(phi)) + basis[1] * (sin_t * sin(phi)) + axis * cos_t, axis);
			} else {
				to_light = -l.dir_intensity.xyz;
			}
		} else {
			let delta = l.pos_kind.xyz - pos;
			let dist_sq = dot(delta, delta);
			if (dist_sq <= 1e-12) {
				continue;
			}
			let dist = sqrt(dist_sq);
			to_light = delta / dist;
			atten = point_atten(dist_sq, l.color_range.w);
			if (kind == 2u) {
				let cd = dot(-l.dir_intensity.xyz, to_light);
				let cone = clamp(cd * l.spot_area.x + l.spot_area.y, 0.0, 1.0);
				atten = atten * cone * cone;
			}
			if (atten <= 0.0) {
				continue;
			}
			max_t = max(dist - RQ_NORMAL_BIAS, RQ_SHADOW_TMIN);
		}
		let ndotl = dot(n, to_light);
		if (ndotl <= 0.0 || dot(to_light, fn_v) <= 0.0) {
			continue;
		}
		var cookie = vec3<f32>(1.0);
		if (kind == 2u) {
			cookie = eval_spot_cookie(l, pos);
			if (!(cookie.x > 0.0 || cookie.y > 0.0 || cookie.z > 0.0)) {
				continue;
			}
		}
		if (trace_occluded(orig, to_light, RQ_SHADOW_TMIN, max_t)) {
			continue;
		}
		let f = pbr_brdf(n, v, to_light, cs.base, cs.metallic, cs.roughness);
		total = total + f * l.color_range.xyz * cookie * (intensity * atten * ndotl);
	}

	let em_count = params.extra.x;
	if (em_count > 0u) {
		let u = rng_f32(rng);
		var lo = 0u;
		var hi = em_count - 1u;
		while (lo < hi) {
			let mid = (lo + hi) >> 1u;
			if (emissives[mid].y < u) {
				lo = mid + 1u;
			} else {
				hi = mid;
			}
		}
		let et = emissives[lo];
		let tri = tris[u32(et.x + 0.5)];
		let su0 = sqrt(rng_f32(rng));
		let b1 = rng_f32(rng) * su0;
		let b2 = su0 - b1;
		let qpt = tri.v0_u0.xyz + tri.e1_v0.xyz * b1 + tri.e2_area.xyz * b2;
		let delta = qpt - pos;
		let dist_sq = dot(delta, delta);
		if (dist_sq >= 1e-6) {
			let dist = sqrt(dist_sq);
			let ldir = delta / dist;
			let ndotl = dot(n, ldir);
			var cos_emit = -dot(tri.fn_v2.xyz, ldir);
			if ((tri.meta.x & 1u) != 0u) {
				cos_emit = abs(cos_emit);
			}
			if (ndotl > 0.0 && dot(ldir, fn_v) > 0.0 && cos_emit > 0.0) {
				let max_t = dist - RQ_NORMAL_BIAS * 2.0;
				var occluded = false;
				if (max_t > RQ_SHADOW_TMIN) {
					occluded = trace_occluded(orig, ldir, RQ_SHADOW_TMIN, max_t);
				}
				if (!occluded) {
					let pdf_a = max(et.z, 1e-12);
					let light_pdf = pdf_a * dist_sq / cos_emit;
					var mis_w = 1.0;
					if (mis) {
						let bsdf_pdf = cam_pdf_reflect(n, v, ldir, cs.p_diff, cs.p_spec, cs.alpha);
						mis_w = cam_power_heuristic(light_pdf, bsdf_pdf);
					}
					let f = pbr_brdf(n, v, ldir, cs.base, cs.metallic, cs.roughness);
					let k = ndotl * cos_emit / max(dist_sq, 1e-4) / pdf_a * mis_w;
					let em = eval_tri_emissive(tri, vec2<f32>(b1, b2)) * k;
					total = total + clamp_rad(f * em, RQ_MAX_SAMPLE_CLAMP);
				}
			}
		}
	}
	return total;
}

@compute @workgroup_size(64)
fn render_camera_full(@builtin(global_invocation_id) gid: vec3<u32>) {
	let idx = gid.y * params.extra.w + gid.x;
	if (idx >= params.counts.x) {
		return;
	}
	let img_w = u32(work[4].x + 0.5);
	let fw = work[4].x;
	let fh = work[4].y;
	let start_px = bitcast<u32>(work[4].z);
	let pixel = start_px + idx;
	let px = pixel % img_w;
	let py = pixel / img_w;
	let n_samples = params.counts.y;
	let max_bounces = params.counts.z;
	let direct_only = (params.extra.y & 64u) != 0u;
	let sky_lights = (params.extra.y & 2u) != 0u || params.ambient.x != 0.0 || params.ambient.y != 0.0 || params.ambient.z != 0.0;
	let inv_em_flux = work[5].x;

	var sum = vec3<f32>(0.0);
	for (var s = 0u; s < n_samples; s = s + 1u) {
		var rng = rng_init(params.extra.z, pixel, s);
		let jx = rng_f32(&rng);
		let jy = rng_f32(&rng);
		let ndc_x = 2.0 * (f32(px) + jx) / fw - 1.0;
		let ndc_y = 1.0 - 2.0 * (f32(py) + jy) / fh;
		let near_pt = cam_transform_point_inv_vp(vec3<f32>(ndc_x, ndc_y, 0.0));
		let far_pt = cam_transform_point_inv_vp(vec3<f32>(ndc_x, ndc_y, 1.0));
		let raw_dir = far_pt - near_pt;
		let d_len2 = dot(raw_dir, raw_dir);
		if (!(d_len2 > 0.0)) {
			continue;
		}
		var orig = near_pt;
		var dir = raw_dir / sqrt(d_len2);
		var radiance = vec3<f32>(0.0);
		var throughput = vec3<f32>(1.0);
		var bsdf_pdf = 0.0;
		var diffused = false;

		for (var depth = 0u; ; depth = depth + 1u) {
			let t_min = select(RQ_SHADOW_TMIN, 0.0, depth == 0u);
			let h = trace_closest(orig, dir, t_min, 1e20, 0x01u);
			if (depth > 0u) {
				let t_max = select(1e20, h.t, h.kind != RAY_QUERY_INTERSECTION_NONE);
				let area_c = cam_area_lights_along(orig, dir, t_max, bsdf_pdf);
				var ac = throughput * area_c;
				if (diffused) {
					ac = clamp_rad(ac, RQ_MAX_INDIRECT_CLAMP);
				}
				radiance = radiance + ac;
			}
			if (h.kind == RAY_QUERY_INTERSECTION_NONE) {
				if (depth == 0u) {
					radiance = cam_eval_sky_bg(dir);
				} else {
					var sc = throughput * eval_sky(dir);
					if (diffused) {
						sc = clamp_rad(sc, RQ_MAX_INDIRECT_CLAMP);
					}
					radiance = radiance + sc;
				}
				break;
			}
			let tri = tris[h.instance_custom_data + h.primitive_index];
			let hit_pos = orig + dir * h.t;
			let v = -dir;
			let norms = hit_normals(tri, h.barycentrics, dir);
			var n = norms[0];
			let fn_v = norms[1];
			if (dot(n, v) <= 0.0) {
				n = fn_v;
			}
			let cs = cam_eval_surface(tri, h.barycentrics, dot(n, v));
			if (cs.unlit != 0u) {
				if (!diffused) {
					let uc = throughput * (cs.base + eval_tri_emissive(tri, h.barycentrics));
					radiance = radiance + uc;
				}
				break;
			}
			let back_face = dot(tri.fn_v2.xyz, dir) > 0.0;
			let dbl = (tri.meta.x & 1u) != 0u;
			if (!back_face || dbl) {
				let em = eval_tri_emissive(tri, h.barycentrics);
				if (em.x > 0.0 || em.y > 0.0 || em.z > 0.0) {
					var em_c = em;
					if (depth > 0u && bsdf_pdf > 0.0 && inv_em_flux > 0.0) {
						let mi = tri.meta.y;
						let mat_em = bitcast<vec4<f32>>(materials_aux[mi * 6u + 1u]).xyz;
						let lum = luminance3(mat_em);
						let cos_e = abs(dot(tri.fn_v2.xyz, dir));
						if (lum > 1e-6 && tri.e2_area.w > 1e-8 && cos_e > 1e-6) {
							let em_pdf = lum * inv_em_flux * (h.t * h.t) / cos_e;
							em_c = em_c * cam_power_heuristic(bsdf_pdf, em_pdf);
						}
					}
					var ec = throughput * em_c;
					if (diffused) {
						ec = clamp_rad(ec, RQ_MAX_INDIRECT_CLAMP);
					}
					radiance = radiance + ec;
				}
			}

			let last = depth >= max_bounces;
			let dl = cam_direct_light(hit_pos, n, fn_v, v, cs, !last, &rng);
			var dlc = throughput * dl;
			if (diffused) {
				dlc = clamp_rad(dlc, RQ_MAX_INDIRECT_CLAMP);
			}
			radiance = radiance + dlc;

			if (last) {
				if (direct_only && sky_lights && (cs.p_diff + cs.p_spec) > 0.0) {
					let u0 = rng_f32(&rng);
					let u1 = rng_f32(&rng);
					let u2 = rng_f32(&rng);
					var next_l = vec3<f32>(0.0);
					var lobe_diff = false;
					if (u0 < cs.p_diff) {
						next_l = sample_cosine_hemi(n, u1, u2);
						lobe_diff = true;
					} else {
						let h_vec = cam_sample_ggx_vndf(n, v, cs.alpha, u1, u2);
						next_l = safe_norm(h_vec * (2.0 * dot(v, h_vec)) - v, n);
					}
					let ndotl = dot(n, next_l);
					if (ndotl > 0.0 && dot(next_l, fn_v) > 0.0) {
						let pdf = cam_pdf_reflect(n, v, next_l, cs.p_diff, cs.p_spec, cs.alpha);
						if (pdf > 0.0 && !trace_occluded(hit_pos + fn_v * RQ_NORMAL_BIAS, next_l, RQ_SHADOW_TMIN, 1e20)) {
							let f = pbr_brdf(n, v, next_l, cs.base, cs.metallic, cs.roughness);
							var sc = throughput * f * (ndotl / pdf * cs.occlusion) * eval_sky(next_l);
							if (diffused || lobe_diff) {
								sc = clamp_rad(sc, RQ_MAX_INDIRECT_CLAMP);
							}
							radiance = radiance + sc;
						}
					}
				}
				break;
			}

			if ((cs.p_diff + cs.p_spec) <= 0.0) {
				break;
			}
			let u0 = rng_f32(&rng);
			let u1 = rng_f32(&rng);
			let u2 = rng_f32(&rng);
			var next_l = vec3<f32>(0.0);
			var lobe_diff = false;
			if (u0 < cs.p_diff) {
				next_l = sample_cosine_hemi(n, u1, u2);
				lobe_diff = true;
			} else {
				let h_vec = cam_sample_ggx_vndf(n, v, cs.alpha, u1, u2);
				next_l = safe_norm(h_vec * (2.0 * dot(v, h_vec)) - v, n);
			}
			let ndotl = dot(n, next_l);
			if (ndotl <= 0.0 || dot(next_l, fn_v) <= 0.0) {
				break;
			}
			let pdf = cam_pdf_reflect(n, v, next_l, cs.p_diff, cs.p_spec, cs.alpha);
			if (!(pdf > 0.0)) {
				break;
			}
			let f = pbr_brdf(n, v, next_l, cs.base, cs.metallic, cs.roughness);
			throughput = throughput * f * (ndotl / pdf * cs.occlusion);
			diffused = diffused || lobe_diff;
			if (throughput.x < 1e-4 && throughput.y < 1e-4 && throughput.z < 1e-4) {
				break;
			}
			orig = hit_pos + fn_v * RQ_NORMAL_BIAS;
			dir = next_l;
			bsdf_pdf = pdf;
		}
		sum = sum + radiance;
	}
	let inv_s = 1.0 / f32(max(n_samples, 1u));
	output[idx] = vec4<f32>(sum * inv_s, 1.0);
}
`

// --- Compute Dispatch Helper ---

type rqDispatchSpec struct {
	label      string
	wgsl       string
	entryPoint string
	workBytes  []byte
	workCount  uint32
	outVec4s   uint32 // output vec4<f32>s per work item
	paramsData []byte
}

func (sc *rqScene) runCompute(spec rqDispatchSpec) ([]byte, error) {
	dev := sc.dev
	mod, err := gpu.CompileWGSL(spec.wgsl)
	if err != nil {
		return nil, fmt.Errorf("lightbake: rayquery compile %s: %w", spec.label, err)
	}
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
		{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
	})
	if err != nil {
		return nil, fmt.Errorf("lightbake: rayquery bind group layout %s: %w", spec.label, err)
	}
	defer func() { _ = layout.Close() }()

	pipe, err := dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Label:   "lightbake.rq." + spec.label,
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: spec.entryPoint},
		Layouts: []*gpu.BindGroupLayout{layout},
	})
	if err != nil {
		return nil, fmt.Errorf("lightbake: rayquery pipeline %s: %w", spec.label, err)
	}
	defer func() { _ = pipe.Close() }()

	paramBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.params." + spec.label,
		Usage: gpu.UsageUniform,
		Data:  spec.paramsData,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = paramBuf.Close() }()

	workBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.work." + spec.label,
		Usage: gpu.UsageStorage,
		Data:  spec.workBytes,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = workBuf.Close() }()

	outSize := uint64(spec.workCount) * uint64(spec.outVec4s) * 16
	outBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.out." + spec.label,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
		Size:  outSize,
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = outBuf.Close() }()

	bg, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
		{Binding: 0, TLAS: sc.tlas},
		{Binding: 1, Buffer: paramBuf},
		{Binding: 2, Buffer: sc.triBuf},
		{Binding: 3, Buffer: sc.lightBuf},
		{Binding: 4, Buffer: sc.emissiveBuf},
		{Binding: 5, Buffer: workBuf},
		{Binding: 6, Buffer: outBuf},
		{Binding: 7, Buffer: sc.texBuf},
		{Binding: 8, Buffer: sc.skyCubeBuf},
		{Binding: 9, Buffer: sc.matAuxBuf},
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = bg.Close() }()

	wgX, wgY, _ := rqDispatchDims(dev, spec.workCount)
	enc := dev.BeginEncoder()
	pass := enc.BeginComputePass()
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.Dispatch(wgX, wgY, 1)
	pass.End()
	dev.Submit(enc.Finish())
	return rqReadBuffer(dev, sc.wait, sc.lastErr, outBuf, outSize)
}

// rqMaxWorkItems computes the maximum number of work items that fit within dev's
// MaxStorageBufferBindingSize (and MaxBufferSize) for input and output storage buffers.
func rqMaxWorkItems(dev *gpu.Device, inStride, outStride uint64) int {
	lim := dev.Limits()
	maxBind := lim.MaxStorageBufferBindingSize
	if maxBind == 0 {
		maxBind = 128 << 20 // 128 MiB WebGPU baseline
	}
	if lim.MaxBufferSize > 0 && lim.MaxBufferSize < maxBind {
		maxBind = lim.MaxBufferSize
	}
	stride := max(inStride, outStride)
	if stride == 0 {
		return 1
	}
	n := maxBind / stride
	if n == 0 {
		return 1
	}
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(n)
}

// --- 1. Lightmap Atlas GPU RayQuery Baking ---

func (rt *rayTracer) bakeAtlasRayQuery(
	sc *rqScene,
	atlasIdx int,
	gb []texelSample,
	irr []math3d.Vec3,
	dirBuf []math3d.Vec3,
	dirWeight []float32,
	valid []bool,
) error {
	covered := make([]int, 0, len(gb)/2)
	for i := range gb {
		if gb[i].priority != 0 {
			valid[i] = true
			covered = append(covered, i)
		}
	}
	if len(covered) == 0 {
		return nil
	}
	var flags uint32
	if rt.opts.Directional {
		flags |= rqFlagDirectional
	}
	if sc.hasAlphaMasks {
		flags |= rqFlagHasAlphaMasks
	}
	seed32 := uint32(rt.opts.Seed^uint64(atlasIdx)*0x9e3779b9) ^ uint32(rt.opts.Seed>>32)
	maxChunk := rqMaxWorkItems(sc.dev, rqTexelWorkStride, 2*16)

	for start := 0; start < len(covered); start += maxChunk {
		chunk := covered[start:min(start+maxChunk, len(covered))]
		workBytes := make([]byte, 0, len(chunk)*rqTexelWorkStride)
		putF := func(vals ...float32) {
			for _, v := range vals {
				workBytes = binary.LittleEndian.AppendUint32(workBytes, math.Float32bits(v))
			}
		}
		for _, idx := range chunk {
			ts := &gb[idx]
			putF(
				ts.worldPos.X, ts.worldPos.Y, ts.worldPos.Z, float32(idx),
				ts.normal.X, ts.normal.Y, ts.normal.Z, 0,
				ts.faceNormal.X, ts.faceNormal.Y, ts.faceNormal.Z, 0,
			)
		}
		workCount := uint32(len(chunk))
		_, _, strideX := rqDispatchDims(sc.dev, workCount)
		paramsData := packRQParams(
			workCount,
			uint32(rt.opts.Samples),
			uint32(rt.opts.Bounces),
			sc.numLights,
			sc.numEmissives,
			flags,
			seed32,
			strideX,
			rt.opts,
			rt.sky,
			sc.skyCubeSize,
		)
		raw, err := sc.runCompute(rqDispatchSpec{
			label:      "lightmap",
			wgsl:       rqLightmapWGSL,
			entryPoint: "bake_lightmap",
			workBytes:  workBytes,
			workCount:  workCount,
			outVec4s:   2,
			paramsData: paramsData,
		})
		if err != nil {
			return err
		}
		readF := func(off int) float32 {
			return math.Float32frombits(binary.LittleEndian.Uint32(raw[off:]))
		}
		for wi, idx := range chunk {
			base := wi * 32
			irr[idx] = math3d.Vec3{X: readF(base + 0), Y: readF(base + 4), Z: readF(base + 8)}
			if rt.opts.Directional {
				dirWeight[idx] = readF(base + 12)
				dirBuf[idx] = math3d.Vec3{X: readF(base + 16), Y: readF(base + 20), Z: readF(base + 24)}
			}
		}
	}
	return nil
}

// --- 2. Probe SH9 GPU RayQuery Baking ---

func (rt *rayTracer) bakeProbesRayQuery(sc *rqScene, positions []math3d.Vec3) ([]render3d.IrradianceSH, error) {
	if len(positions) == 0 {
		return nil, nil
	}
	var flags uint32
	if sc.hasAlphaMasks {
		flags |= rqFlagHasAlphaMasks
	}
	seed32 := uint32(rt.opts.Seed) ^ uint32(rt.opts.Seed>>32)
	maxChunk := rqMaxWorkItems(sc.dev, rqProbeWorkStride, 9*16)
	out := make([]render3d.IrradianceSH, len(positions))

	for start := 0; start < len(positions); start += maxChunk {
		end := min(start+maxChunk, len(positions))
		chunk := positions[start:end]
		workBytes := make([]byte, 0, len(chunk)*rqProbeWorkStride)
		for ci, pos := range chunk {
			for _, v := range [...]float32{pos.X, pos.Y, pos.Z, float32(start + ci)} {
				workBytes = binary.LittleEndian.AppendUint32(workBytes, math.Float32bits(v))
			}
		}
		workCount := uint32(len(chunk))
		_, _, strideX := rqDispatchDims(sc.dev, workCount)
		paramsData := packRQParams(
			workCount,
			uint32(rt.opts.ProbeSamples),
			uint32(rt.opts.Bounces),
			sc.numLights,
			sc.numEmissives,
			flags,
			seed32,
			strideX,
			rt.opts,
			rt.sky,
			sc.skyCubeSize,
		)
		raw, err := sc.runCompute(rqDispatchSpec{
			label:      "probes",
			wgsl:       rqProbeSHWGSL,
			entryPoint: "bake_probes",
			workBytes:  workBytes,
			workCount:  workCount,
			outVec4s:   9,
			paramsData: paramsData,
		})
		if err != nil {
			return nil, err
		}
		readF := func(off int) float32 {
			return math.Float32frombits(binary.LittleEndian.Uint32(raw[off:]))
		}
		for ci := range chunk {
			base := ci * 9 * 16
			var sh render3d.IrradianceSH
			for k := range 9 {
				kOff := base + k*16
				sh.Coeff[k] = [3]float32{readF(kOff + 0), readF(kOff + 4), readF(kOff + 8)}
			}
			out[start+ci] = sh
		}
	}
	return out, nil
}

// --- 3. Probe Wall-Backface Validity Query on GPU RayQuery ---

type probeValidityResult struct {
	backfaceFraction float32
	minBackT         float32
	minFrontT        float32
	escapeDir        math3d.Vec3
	wallNormal       math3d.Vec3
}

func probeValidityRayQuery(sc *rqScene, positions []math3d.Vec3, nRays int, wallNormalRadius float32) ([]probeValidityResult, error) {
	if len(positions) == 0 {
		return nil, nil
	}
	var flags uint32
	if sc.hasAlphaMasks {
		flags |= rqFlagHasAlphaMasks
	}
	opts := Options{AORadius: wallNormalRadius}
	maxChunk := rqMaxWorkItems(sc.dev, rqProbeWorkStride, 3*16)
	out := make([]probeValidityResult, len(positions))

	for start := 0; start < len(positions); start += maxChunk {
		end := min(start+maxChunk, len(positions))
		chunk := positions[start:end]
		workBytes := make([]byte, 0, len(chunk)*rqProbeWorkStride)
		for _, pos := range chunk {
			for _, v := range [...]float32{pos.X, pos.Y, pos.Z, 0} {
				workBytes = binary.LittleEndian.AppendUint32(workBytes, math.Float32bits(v))
			}
		}
		workCount := uint32(len(chunk))
		_, _, strideX := rqDispatchDims(sc.dev, workCount)
		paramsData := packRQParams(
			workCount,
			uint32(max(nRays, 1)),
			0,
			0,
			0,
			flags,
			1,
			strideX,
			opts,
			nil,
			0,
		)
		raw, err := sc.runCompute(rqDispatchSpec{
			label:      "probe_validity",
			wgsl:       rqProbeValidityWGSL,
			entryPoint: "probe_validity",
			workBytes:  workBytes,
			workCount:  workCount,
			outVec4s:   3,
			paramsData: paramsData,
		})
		if err != nil {
			return nil, err
		}
		readF := func(off int) float32 {
			return math.Float32frombits(binary.LittleEndian.Uint32(raw[off:]))
		}
		for ci := range chunk {
			base := ci * 3 * 16
			out[start+ci] = probeValidityResult{
				backfaceFraction: readF(base + 0),
				minBackT:         readF(base + 4),
				minFrontT:        readF(base + 8),
				escapeDir:        math3d.Vec3{X: readF(base + 16), Y: readF(base + 20), Z: readF(base + 24)},
				wallNormal:       math3d.Vec3{X: readF(base + 32), Y: readF(base + 36), Z: readF(base + 40)},
			}
		}
	}
	return out, nil
}

// --- 4. RenderCamera GPU RayQuery (Full Compute Fast Path + Sharded Double-Buffered Wavefront) ---

func (rt *rayTracer) renderCameraRayQuery(
	out *CameraImage,
	inv math3d.Mat4,
	opts CameraRenderOptions,
	lens *cameraLens,
	dev *gpu.Device,
	wait func(),
	lastErr func() error,
) error {
	// The CPU fallbacks below render one pixel at a time on this goroutine, so one recorder serves them; each lane below records with its own, as lanes interleave pixels.
	cpu := rt.recording()
	if len(rt.tris) == 0 {
		// Empty geometry: shade sky directly on CPU without constructing an empty BLAS.
		for y := range out.Height {
			for x := range out.Width {
				out.Pix[y*out.Width+x] = cpu.renderPixel(inv, x, y, opts, lens, nil)
			}
		}
		return nil
	}
	if len(out.Pix) == 0 {
		return nil
	}
	if rt.canUseFullRayQueryCamera(opts, lens) {
		used, err := rt.renderCameraFullRayQuery(out, inv, opts, lens, dev, wait, lastErr)
		if err != nil {
			return err
		}
		if used {
			return nil
		}
	}
	return rt.renderCameraWavefrontRayQuery(out, inv, opts, lens, dev, wait, lastErr)
}

// renderCameraFullRayQuery runs the entire per-pixel path-tracing loop on the GPU compute
// shader with zero per-bounce host round trips. It returns (false, nil) if scene buffers exceed
// device storage limits so the caller can fall back to renderCameraWavefrontRayQuery.
func (rt *rayTracer) renderCameraFullRayQuery(
	out *CameraImage,
	inv math3d.Mat4,
	opts CameraRenderOptions,
	lens *cameraLens,
	dev *gpu.Device,
	wait func(),
	lastErr func() error,
) (bool, error) {
	sc, err := buildRayQuerySceneWithMode(dev, wait, lastErr, rt, rqSceneCameraFull)
	if err != nil {
		if errors.Is(err, errRQStorageBudget) {
			return false, nil
		}
		return false, err
	}
	if sc == nil {
		cpu := rt.recording()
		for y := range out.Height {
			for x := range out.Width {
				out.Pix[y*out.Width+x] = cpu.renderPixel(inv, x, y, opts, lens, nil)
			}
		}
		return true, nil
	}
	defer sc.Close()

	mod, err := gpu.CompileWGSL(rqCameraFullWGSL)
	if err != nil {
		return false, fmt.Errorf("lightbake: rayquery full camera shader: %w", err)
	}
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
		{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = layout.Close() }()

	pipe, err := dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Label:   "lightbake.rq.camera.full",
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: "render_camera_full"},
		Layouts: []*gpu.BindGroupLayout{layout},
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = pipe.Close() }()

	totalPixels := len(out.Pix)
	maxItems := rqMaxWorkItems(dev, 16, 16)
	sampleChunk := max(rqCamFullSampleBudget/max(opts.Samples, 1), rqWorkgroupSize)
	chunkCap := min(totalPixels, maxItems, sampleChunk)
	if chunkCap <= 0 {
		chunkCap = 1
	}

	paramBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.camera.full.params",
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Size:  rqParamsSize,
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = paramBuf.Close() }()

	const camWorkSize = 6 * 16 // invVP (4 vec4s) + dims/start/skyBgScale + invEmFlux
	workBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.camera.full.work",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Size:  camWorkSize,
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = workBuf.Close() }()

	outBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "lightbake.rq.camera.full.out",
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
		Size:  uint64(chunkCap) * 16,
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = outBuf.Close() }()

	bg, err := dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
		{Binding: 0, TLAS: sc.tlas},
		{Binding: 1, Buffer: paramBuf},
		{Binding: 2, Buffer: sc.triBuf},
		{Binding: 3, Buffer: sc.lightBuf},
		{Binding: 4, Buffer: sc.emissiveBuf},
		{Binding: 5, Buffer: workBuf},
		{Binding: 6, Buffer: outBuf},
		{Binding: 7, Buffer: sc.texBuf},
		{Binding: 8, Buffer: sc.skyCubeBuf},
		{Binding: 9, Buffer: sc.matAuxBuf},
	})
	if err != nil {
		return false, err
	}
	defer func() { _ = bg.Close() }()

	var flags uint32
	if sc.hasAlphaMasks {
		flags |= rqFlagHasAlphaMasks
	}
	if opts.DirectOnly {
		flags |= rqFlagDirectOnly
	}
	skyBgScale := float32(0)
	if rt.sky != nil && rt.sky.Enabled {
		skyBgScale = rt.sky.Intensity
		if skyBgScale == 0 {
			skyBgScale = 1
		}
	}
	seed32 := uint32(opts.Seed) ^ uint32(opts.Seed>>32)

	workData := make([]byte, camWorkSize)
	putF := func(off int, v float32) {
		binary.LittleEndian.PutUint32(workData[off:], math.Float32bits(v))
	}
	// Columns 0..3 of invVP (column-major Mat4).
	for i := range 16 {
		putF(i*4, inv[i])
	}
	putF(64, float32(out.Width))
	putF(68, float32(out.Height))
	putF(76, skyBgScale)
	putF(80, sc.invTotalEmissiveFlux)

	for start := 0; start < totalPixels; start += chunkCap {
		count := min(chunkCap, totalPixels-start)
		binary.LittleEndian.PutUint32(workData[72:], uint32(start))
		wgX, wgY, strideX := rqDispatchDims(dev, uint32(count))
		paramsData := packRQParams(
			uint32(count),
			uint32(opts.Samples),
			uint32(opts.Bounces),
			sc.numLights,
			sc.numEmissives,
			flags,
			seed32,
			strideX,
			Options{},
			rt.sky,
			sc.skyCubeSize,
		)
		dev.WriteBuffer(paramBuf, 0, paramsData)
		dev.WriteBuffer(workBuf, 0, workData)

		enc := dev.BeginEncoder()
		pass := enc.BeginComputePass()
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, bg)
		pass.Dispatch(wgX, wgY, 1)
		pass.End()
		dev.Submit(enc.Finish())

		readSize := uint64(count) * 16
		raw, err := rqReadBuffer(dev, wait, lastErr, outBuf, readSize)
		if err != nil {
			return false, err
		}
		out.HardwareReadbacks++
		for i := range count {
			base := i * 16
			out.Pix[start+i] = math3d.Vec3{
				X: math.Float32frombits(binary.LittleEndian.Uint32(raw[base+0:])),
				Y: math.Float32frombits(binary.LittleEndian.Uint32(raw[base+4:])),
				Z: math.Float32frombits(binary.LittleEndian.Uint32(raw[base+8:])),
			}
		}
	}
	return true, nil
}

// rqWavefrontSlot holds one double-buffered GPU submission slot and its worker-sharded path lanes.
type rqWavefrontSlot struct {
	batch    int
	wgX, wgY uint32
	paramBuf *gpu.Buffer
	rayBuf   *gpu.Buffer
	hitBuf   *gpu.Buffer
	bg       *gpu.BindGroup
	lanes    []pathLane
	input    []byte
	shards   []rqWavefrontShard

	inFlight bool
	done     atomic.Bool
	raw      []byte
	readErr  error
}

type rqWavefrontShard struct {
	laneStart, laneEnd int
}

func (s *rqWavefrontSlot) closeLanes() {
	for i := range s.lanes {
		if s.lanes[i].stop != nil {
			s.lanes[i].stop()
			s.lanes[i].stop = nil
		}
	}
}

func (s *rqWavefrontSlot) closeGPU() {
	if s.bg != nil {
		_ = s.bg.Close()
		s.bg = nil
	}
	if s.hitBuf != nil {
		_ = s.hitBuf.Close()
		s.hitBuf = nil
	}
	if s.rayBuf != nil {
		_ = s.rayBuf.Close()
		s.rayBuf = nil
	}
	if s.paramBuf != nil {
		_ = s.paramBuf.Close()
		s.paramBuf = nil
	}
}

// renderCameraWavefrontRayQuery runs high-throughput sharded, double-buffered GPU ray traversal
// for scenes that use host-only shading or camera features. Lanes are sharded across opts.Workers,
// batched up to 64k rays per GPU dispatch, and double-buffered across two submission slots so the
// GPU traces batch N+1 while parallel host workers shade batch N.
func (rt *rayTracer) renderCameraWavefrontRayQuery(
	out *CameraImage,
	inv math3d.Mat4,
	opts CameraRenderOptions,
	lens *cameraLens,
	dev *gpu.Device,
	wait func(),
	lastErr func() error,
) error {
	sc, err := buildRayQuerySceneWithMode(dev, wait, lastErr, rt, rqSceneCameraWavefront)
	if err != nil {
		return err
	}
	if sc == nil {
		cpu := rt.recording()
		for y := range out.Height {
			for x := range out.Width {
				out.Pix[y*out.Width+x] = cpu.renderPixel(inv, x, y, opts, lens, nil)
			}
		}
		return nil
	}
	defer sc.Close()

	mod, err := gpu.CompileWGSL(rqCameraBatchWGSL)
	if err != nil {
		return fmt.Errorf("lightbake: rayquery camera shader: %w", err)
	}
	layout, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
		{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
	})
	if err != nil {
		return err
	}
	defer func() { _ = layout.Close() }()

	pipe, err := dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Label:   "lightbake.rq.camera",
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: "trace_camera_rays"},
		Layouts: []*gpu.BindGroupLayout{layout},
	})
	if err != nil {
		return err
	}
	defer func() { _ = pipe.Close() }()

	totalPixels := len(out.Pix)
	maxItems := rqMaxWorkItems(dev, rqCamRayStride, rqCamHitStride)
	numSlots := 1
	if totalPixels > 2048 {
		numSlots = 2
	}

	// Enable shadow ray queries on GPU too whenever HardwareShadows is set or GPUDevice is driving the render.
	optsForPixel := opts
	if opts.GPUDevice != nil || opts.HardwareRayQuery {
		optsForPixel.HardwareShadows = true
	}
	workers := max(opts.Workers, 1)

	slots := make([]rqWavefrontSlot, numSlots)
	defer func() {
		// Drain any in-flight GPU work before closing slot buffers on error paths.
		anyInFlight := false
		for i := range slots {
			if slots[i].inFlight {
				anyInFlight = true
				break
			}
		}
		if anyInFlight && wait != nil {
			wait()
		}
		for i := range slots {
			slots[i].closeLanes()
			slots[i].closeGPU()
		}
	}()

	for s := range numSlots {
		pxStart := s * totalPixels / numSlots
		pxEnd := (s + 1) * totalPixels / numSlots
		slotPixels := pxEnd - pxStart
		batch := min(rqCamWavefrontMaxBatch, maxItems, slotPixels)
		if batch <= 0 {
			continue
		}
		sl := &slots[s]
		sl.batch = batch
		wgX, wgY, strideX := rqDispatchDims(dev, uint32(batch))
		sl.wgX, sl.wgY = wgX, wgY
		paramsData := packRQParams(uint32(batch), 0, 0, 0, 0, 0, 1, strideX, Options{}, nil, 0)
		sl.paramBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
			Label: fmt.Sprintf("lightbake.rq.camera.params.%d", s),
			Usage: gpu.UsageUniform,
			Data:  paramsData,
		})
		if err != nil {
			return err
		}
		sl.rayBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
			Label: fmt.Sprintf("lightbake.rq.camera.rays.%d", s),
			Usage: gpu.UsageStorage | gpu.UsageCopyDst,
			Size:  uint64(batch * rqCamRayStride),
		})
		if err != nil {
			return err
		}
		sl.hitBuf, err = dev.CreateBuffer(nil, gpu.BufferDesc{
			Label: fmt.Sprintf("lightbake.rq.camera.hits.%d", s),
			Usage: gpu.UsageStorage | gpu.UsageCopySrc,
			Size:  uint64(batch * rqCamHitStride),
		})
		if err != nil {
			return err
		}
		sl.bg, err = dev.CreateBindGroup(nil, layout, []gpu.BindGroupEntry{
			{Binding: 0, TLAS: sc.tlas},
			{Binding: 1, Buffer: sl.paramBuf},
			{Binding: 2, Buffer: sc.triBuf},
			{Binding: 3, Buffer: sc.lightBuf},
			{Binding: 4, Buffer: sc.emissiveBuf},
			{Binding: 5, Buffer: sl.rayBuf},
			{Binding: 6, Buffer: sl.hitBuf},
			{Binding: 7, Buffer: sc.texBuf},
			{Binding: 8, Buffer: sc.skyCubeBuf},
			{Binding: 9, Buffer: sc.matAuxBuf},
		})
		if err != nil {
			return err
		}
		sl.lanes = make([]pathLane, batch)
		sl.input = make([]byte, batch*rqCamRayStride)

		shardCount := min(workers, batch)
		sl.shards = make([]rqWavefrontShard, shardCount)
		for w := range shardCount {
			lStart := w * batch / shardCount
			lEnd := (w + 1) * batch / shardCount
			wPxStart := pxStart + w*slotPixels/shardCount
			wPxEnd := pxStart + (w+1)*slotPixels/shardCount
			sl.shards[w] = rqWavefrontShard{laneStart: lStart, laneEnd: lEnd}

			nextPixel := wPxStart
			for i := lStart; i < lEnd; i++ {
				lane := &sl.lanes[i]
				lane.next, lane.stop = iter.Pull(func(yield func(Ray) bool) {
					stopped := false
					localRT := rt.recording()
					var query rayQuery
					query.trace = func(r Ray, minT, maxT float32, kind rayKind) (Hit, bool) {
						lane.minT, lane.maxT, lane.kind = minT, maxT, kind
						if stopped || !yield(r) {
							stopped = true
							return Hit{}, false
						}
						return lane.hit, lane.ok
					}
					for !stopped && nextPixel < wPxEnd {
						pixel := nextPixel
						nextPixel++
						out.Pix[pixel] = localRT.renderPixel(inv, pixel%out.Width, pixel/out.Width, optsForPixel, lens, &query)
					}
				})
			}
		}
	}

	const (
		wgslRayFlagCullBack    uint32 = 0x10
		wgslRayFlagTermOnFirst uint32 = 0x04
	)

	stepSlot := func(sl *rqWavefrontSlot, raw []byte) (bool, error) {
		if sl.batch == 0 {
			return false, nil
		}
		shardCount := len(sl.shards)
		shardActive := make([]bool, shardCount)
		shardErr := make([]error, shardCount)

		runShard := func(w int) {
			sh := sl.shards[w]
			input := sl.input
			putF := func(off int, v float32) {
				binary.LittleEndian.PutUint32(input[off:], math.Float32bits(v))
			}
			active := false
			for i := sh.laneStart; i < sh.laneEnd; i++ {
				lane := &sl.lanes[i]
				if raw != nil && lane.next != nil {
					hBase := i * rqCamHitStride
					gpuTriF := math.Float32frombits(binary.LittleEndian.Uint32(raw[hBase+0:]))
					if gpuTriF < 0 {
						lane.ok = false
					} else {
						gpuTri := int(gpuTriF + 0.5)
						if gpuTri < 0 || gpuTri >= len(sc.gpuToOrig) {
							shardErr[w] = fmt.Errorf("lightbake: rayquery invalid GPU triangle index %d", gpuTri)
							return
						}
						origIdx := int(sc.gpuToOrig[gpuTri])
						t := &rt.tris[origIdx]
						r := lane.ray
						d := math.Float32frombits(binary.LittleEndian.Uint32(raw[hBase+4:]))
						u := math.Float32frombits(binary.LittleEndian.Uint32(raw[hBase+8:]))
						v := math.Float32frombits(binary.LittleEndian.Uint32(raw[hBase+12:]))
						if t.alphaTested && rt.bvh.alpha != nil && rt.bvh.alpha.passes(t, r, u, v) {
							switch lane.kind {
							case visibilityRay:
								lane.ok = rt.bvh.Occluded(r, lane.minT, lane.maxT)
							case emitterRay:
								lane.hit, lane.ok = rt.bvh.intersectShadow(r, lane.minT, lane.maxT)
							default:
								lane.hit, lane.ok = rt.bvh.Intersect(r, lane.minT, lane.maxT)
							}
						} else {
							lane.ok = true
							if lane.kind != visibilityRay {
								lane.hit = t.surfaceHit(r, d, u, v)
							}
						}
					}
				}
				base := i * rqCamRayStride
				if lane.next == nil {
					putF(base+12, -1)
					continue
				}
				ray, ok := lane.next()
				if !ok {
					lane.next = nil
					putF(base+12, -1)
					continue
				}
				active = true
				lane.ray = ray
				rayFlags := wgslRayFlagCullBack
				cullMask := float32(rqMaskPrimary)
				maxT := lane.maxT
				if math.IsInf(float64(maxT), 0) || maxT > 1e20 {
					maxT = 1e20
				}
				switch lane.kind {
				case visibilityRay:
					rayFlags = wgslRayFlagCullBack | wgslRayFlagTermOnFirst
					cullMask = float32(rqMaskShadow)
				case emitterRay:
					cullMask = float32(rqMaskShadow)
				}
				putF(base+0, ray.Origin.X)
				putF(base+4, ray.Origin.Y)
				putF(base+8, ray.Origin.Z)
				putF(base+12, lane.minT)
				putF(base+16, ray.Dir.X)
				putF(base+20, ray.Dir.Y)
				putF(base+24, ray.Dir.Z)
				putF(base+28, maxT)
				putF(base+32, float32(rayFlags))
				putF(base+36, cullMask)
				putF(base+40, float32(lane.kind))
				putF(base+44, 0)
			}
			shardActive[w] = active
		}

		if shardCount == 1 {
			runShard(0)
		} else {
			var wg sync.WaitGroup
			wg.Add(shardCount)
			for w := range shardCount {
				go func(w int) {
					defer wg.Done()
					runShard(w)
				}(w)
			}
			wg.Wait()
		}
		anyActive := false
		for w := range shardCount {
			if shardErr[w] != nil {
				return false, shardErr[w]
			}
			if shardActive[w] {
				anyActive = true
			}
		}
		return anyActive, nil
	}

	submitSlot := func(sl *rqWavefrontSlot) {
		sl.done.Store(false)
		sl.raw = nil
		sl.readErr = nil
		dev.WriteBuffer(sl.rayBuf, 0, sl.input)
		enc := dev.BeginEncoder()
		pass := enc.BeginComputePass()
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, sl.bg)
		pass.Dispatch(sl.wgX, sl.wgY, 1)
		pass.End()
		dev.Submit(enc.Finish())
		hitSize := uint64(sl.batch * rqCamHitStride)
		dev.ReadBuffer(sl.hitBuf, 0, hitSize, func(data []byte, err error) {
			sl.raw = data
			sl.readErr = err
			sl.done.Store(true)
		})
		sl.inFlight = true
	}

	// Prime all slots so slot 1 is packed while slot 0 executes on the GPU.
	for s := range numSlots {
		active, err := stepSlot(&slots[s], nil)
		if err != nil {
			return err
		}
		if active {
			submitSlot(&slots[s])
		}
	}

	cur := 0
	for {
		anyInFlight := false
		for s := range numSlots {
			if slots[s].inFlight {
				anyInFlight = true
				break
			}
		}
		if !anyInFlight {
			return nil
		}
		sl := &slots[cur]
		if !sl.inFlight {
			cur = (cur + 1) % numSlots
			continue
		}
		if !sl.done.Load() && wait != nil {
			wait()
		}
		sl.inFlight = false
		if lastErr != nil {
			if err := lastErr(); err != nil {
				return err
			}
		}
		if !sl.done.Load() {
			return fmt.Errorf("lightbake: rayquery ReadBuffer did not deliver callback")
		}
		if sl.readErr != nil {
			return sl.readErr
		}
		wantSize := sl.batch * rqCamHitStride
		if len(sl.raw) != wantSize {
			return fmt.Errorf("lightbake: rayquery ReadBuffer returned %d bytes, want %d", len(sl.raw), wantSize)
		}
		out.HardwareReadbacks++

		// Shade this slot's hits in parallel across opts.Workers while the other slot traces on GPU.
		active, err := stepSlot(sl, sl.raw)
		if err != nil {
			return err
		}
		if active {
			submitSlot(sl)
		}
		cur = (cur + 1) % numSlots
	}
}
