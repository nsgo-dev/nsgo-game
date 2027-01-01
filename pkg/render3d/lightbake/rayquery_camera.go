package lightbake

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// rqCamMaterialScalars is the vec4s of a material's record before its maps, and rqCamMaterialVec4s all of them.
	rqCamMaterialScalars = 11
	rqCamMaterialVec4s   = rqCamMaterialScalars + 2*len(rqCamMapNames)

	rqMatFlagBlend uint32 = 1 << 4

	rqCamFlagDoubleSided  uint32 = 1 << 0
	rqCamFlagFlipsU       uint32 = 1 << 1
	rqCamFlagFlipsV       uint32 = 1 << 2
	rqCamFlagNormalMap    uint32 = 1 << 3
	rqCamFlagTransmissive uint32 = 1 << 4

	rqTriFlagTangents  uint32 = 1 << 2
	rqTriFlagSecondUVs uint32 = 1 << 3
	rqTriAttrShift            = 4

	// rqMaxCameraTexturePixels is 512 MiB of RGBA8. The camera reads every map of a material, where a bake reads two.
	rqMaxCameraTexturePixels = 1 << 27

	rqCamWorkVec4s = 14

	// rqCamRays is how many rays wait at a path vertex to be traced together, in 24 bytes of workgroup memory each, and rqCamManyRays how many do where the lights may bring more. Of those that do not fit, the vertex brings the rest when it is shaded again. A Radeon RX 6900 XT, whose driver keeps the stacks of the rays it traces in the same memory, renders a simple scene at the same speed with 2 to 4 of them, some 6 % slower with 5 and a fifth slower with 6 or 8, and shading a vertex again costs more than the fifth ray. The sky can take two of them and what the turns before brought one, so there are never fewer than 3.
	rqCamRays     = 3
	rqCamManyRays = 5

	// rqCamGuideVec4s is the vec4s of a pixel's film that PassDenoise fills: diffuse light and its squared luminance, diffuse color and hits, the color of the rest and the squared luminance of its light, normal and distance.
	rqCamGuideVec4s = 4

	// A dispatch is sized to take rqCamDispatchTarget: other systems reset a GPU that one dispatch holds for about two seconds, and the desktop stutters long before that.
	rqCamDispatchTarget  = 120 * time.Millisecond
	rqCamFirstDispatch   = 1 << 16 // pixel samples
	rqCamUnknownDispatch = 1 << 20 // the most before every pixel has been traced once
)

// rqCamMapNames are the shader's names for the maps of a material's record, in the order of cameraMapSlots.
var rqCamMapNames = [...]string{
	"BASE", "EMISSIVE", "MR", "OCCLUSION", "NORMAL", "TRANSMISSION", "SHEEN_COLOR", "SHEEN_ROUGHNESS",
	"SPECULAR", "SPECULAR_COLOR", "FILM", "FILM_THICKNESS", "SUBSURFACE", "SUBSURFACE_COLOR", "THICKNESS",
}

// cameraMapSlot is one map of a material as its record holds it. used is nil where the CPU tracer does not read the map either.
type cameraMapSlot struct {
	used    *cameraTex
	img     image.Image
	sampler *render3d.SamplerOptions
}

func cameraMapSlots(m *Material, cm *cameraMaps) [len(rqCamMapNames)]cameraMapSlot {
	if cm == nil {
		return [len(rqCamMapNames)]cameraMapSlot{}
	}
	s := &m.Samplers
	return [...]cameraMapSlot{
		{cm.base, m.BaseColorTexture, s.BaseColor},
		{cm.emissive, m.EmissiveTexture, s.Emissive},
		{cm.mr, m.MetallicRoughnessTexture, s.MetallicRoughness},
		{cm.occl, m.OcclusionTexture, s.Occlusion},
		{cm.normal, m.NormalTexture, s.Normal},
		{cm.transmit, m.TransmissionTexture, s.Transmission},
		{cm.sheenColor, m.SheenColorTexture, s.SheenColor},
		{cm.sheenRough, m.SheenRoughnessTexture, s.SheenRoughness},
		{cm.specular, m.SpecularTexture, s.Specular},
		{cm.specularColor, m.SpecularColorTexture, s.SpecularColor},
		{cm.film, m.IridescenceTexture, s.Iridescence},
		{cm.filmThickness, m.IridescenceThicknessTexture, s.IridescenceThickness},
		{cm.ssAmount, m.SubsurfaceTexture, s.Subsurface},
		{cm.ssColor, m.SubsurfaceColorTexture, s.SubsurfaceColor},
		{cm.thickness, m.ThicknessTexture, s.Thickness},
	}
}

// appendCameraMaterials appends a record per material of rt to dst, adding its maps to tex, and returns the parts of the shader they need.
func (rt *rayTracer) appendCameraMaterials(dst []byte, tex *rqTextureTable) ([]byte, rqCameraFeatures, error) {
	var f rqCameraFeatures
	u := func(vals ...uint32) {
		for _, v := range vals {
			dst = binary.LittleEndian.AppendUint32(dst, v)
		}
	}
	v4 := func(vals ...float32) {
		for _, v := range vals {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
		}
	}
	for mi := range rt.materials {
		m := &rt.materials[mi]
		cm := rt.mapsFor(mi)
		lit := !m.Unlit
		transmissive := m.Transmission > 0 && lit

		var flags uint32
		if m.DoubleSided {
			flags |= rqCamFlagDoubleSided
		}
		if transmissive {
			flags |= rqCamFlagTransmissive
			f.glass = true
		}
		if cm != nil {
			if cm.flipsU {
				flags |= rqCamFlagFlipsU
			}
			if cm.flipsV {
				flags |= rqCamFlagFlipsV
			}
			if cm.normal != nil && lit && len(rt.triData.tangents) > 0 {
				flags |= rqCamFlagNormalMap
				f.normalMaps = true
			}
			f.triplanar = f.triplanar || cm.triplanar
		}

		ior := m.IOR
		if !(ior > 0) || !isFinite32(ior) {
			ior = 0
		}
		f0 := dielectricF0(m.IOR)
		var trans float32
		if transmissive {
			trans = unitOrZero(m.Transmission)
		}
		coat := unitOrZero(m.Clearcoat)
		sheen := [3]float32{nonNegativeOrZero(m.Sheen.Color[0]), nonNegativeOrZero(m.Sheen.Color[1]), nonNegativeOrZero(m.Sheen.Color[2])}
		spec := m.Specular.orDefault()
		film := m.Iridescence
		if !m.hasFilm() {
			film = MaterialIridescence{}
		}
		ss := m.Subsurface
		amount := unitOrZero(ss.Amount)
		var absorb float32
		if m.AttenuationDistance > 0 && isFinite32(m.AttenuationDistance) && m.AttenuationColor != (math3d.Vec3{}) {
			absorb = 1 / m.AttenuationDistance
		}
		channel := func(c float32) float32 {
			if !isFinite32(c) {
				return 1
			}
			return math3d.Clamp(c, 0, 1)
		}
		if lit && (transmissive || coat > 0 || m.Anisotropy.Strength != 0 || sheen != [3]float32{} || m.Specular.active() ||
			!isNilImage(m.SpecularTexture) || !isNilImage(m.SpecularColorTexture) || film.Factor > 0 || amount > 0 || f0 != dielectricF0(0)) {
			f.layered = true
		}

		v4(trans, ior, f0)
		u(flags)
		v4(coat, m.ClearcoatRoughness, m.Anisotropy.Strength, m.Anisotropy.Rotation)
		v4(sheen[0], sheen[1], sheen[2], m.Sheen.Roughness)
		v4(spec.Color.X, spec.Color.Y, spec.Color.Z, spec.Factor)
		v4(film.Factor, film.IOR, film.ThicknessMinimum, film.ThicknessMaximum)
		v4(nonNegativeOrZero(ss.Color[0]), nonNegativeOrZero(ss.Color[1]), nonNegativeOrZero(ss.Color[2]), amount)
		v4(ss.Radius, m.NormalScale)
		present := len(dst)
		u(0, 0)
		v4(channel(m.AttenuationColor.X), channel(m.AttenuationColor.Y), channel(m.AttenuationColor.Z), absorb)
		var nm [9]float32
		if cm != nil {
			nm = cm.normalMatrix
		}
		v4(nm[0], nm[1], nm[2], 0, nm[3], nm[4], nm[5], 0, nm[6], nm[7], nm[8], 0)

		var maps uint32
		for i, slot := range cameraMapSlots(m, cm) {
			idx := int32(-1)
			if slot.used != nil {
				var ok bool
				if idx, ok = tex.addImage(slot.img); !ok {
					return nil, f, fmt.Errorf("lightbake: rayquery material %d map %s: %w", mi, rqCamMapNames[i], errRQStorageBudget)
				}
			}
			if idx < 0 {
				u(rqNoneU32, 0, 0, 0, 0, 0, 0, 0)
				continue
			}
			uv := slot.used.uv
			if cm.triplanar {
				uv = mapUV{scale: cm.uv.Scale, offset: cm.uv.Offset}
			}
			rows := uv.rows
			if !uv.affine {
				rows = [6]float32{uv.scale[0], 0, uv.offset[0], 0, uv.scale[1], uv.offset[1]}
			}
			bits := rqSamplerBits(slot.sampler)
			if uv.second {
				bits |= 1 << 8
			}
			u(uint32(idx), bits)
			v4(rows[:]...)
			maps |= 1 << i
		}
		binary.LittleEndian.PutUint32(dst[present:], maps)
	}
	return dst, f, nil
}

// appendCameraTriangle appends what the camera shader reads of triangle t besides its RQTri, its world tangents and second UVs, and returns the bits of RQTri.meta.x that say where it is.
func (rt *rayTracer) appendCameraTriangle(dst []byte, t *bvhTriangle) ([]byte, uint32) {
	at := uint32(len(dst) / 16)
	var bits uint32
	put := func(vals ...float32) {
		for _, v := range vals {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
		}
	}
	if t.origIdx < 0 {
		return dst, 0
	}
	if t.origIdx < len(rt.triData.tangents) {
		if c := &rt.triData.tangents[t.origIdx]; *c != [3]math3d.Vec4{} {
			bits |= rqTriFlagTangents
			put(c[0].X, c[0].Y, c[0].Z, c[0].W, c[1].X, c[1].Y, c[1].Z, 0, c[2].X, c[2].Y, c[2].Z, 0)
		}
	}
	if cm := rt.mapsFor(t.matIdx); cm != nil && cm.secondUV && t.origIdx < len(rt.triData.secondUVs) {
		bits |= rqTriFlagSecondUVs
		c := &rt.triData.secondUVs[t.origIdx]
		put(c[0].X, c[0].Y, c[1].X, c[1].Y, c[2].X, c[2].Y, 0, 0)
	}
	if bits != 0 {
		bits |= at << rqTriAttrShift
	}
	return dst, bits
}

// rayQueryCameraFallbackReason returns why RenderCamera cannot trace whole paths on a ray-query device, or an empty string when it can.
func (rt *rayTracer) rayQueryCameraFallbackReason(opts CameraRenderOptions, lens *cameraLens) string {
	switch {
	case rt == nil || len(rt.tris) == 0:
		return "no geometry"
	case opts.Passes&^PassDenoise != 0 || len(opts.lightGroups()) > 0:
		return "camera passes or light groups"
	case rt.guide != nil:
		return "path guiding"
	case rt.fog != nil:
		return "fog"
	case rt.media != nil:
		return "volumes"
	case rt.motion != nil:
		return "motion blur"
	case opts.Panorama.Kind != PanoramaNone || (lens != nil && lens.panorama != nil):
		return "panorama"
	case rt.pixelFilter != nil:
		return "non-box pixel filter"
	case opts.TransparentBounces > 0 && rt.bvh.alpha != nil:
		return "transparent bounce limit"
	case rt.causticMap != nil:
		return "caustics"
	case rt.transmissiveShadows && rt.hasTransmissive:
		return "transmissive shadows"
	case rt.hasRandomWalkSubsurface:
		return "random-walk subsurface"
	case rt.vis != nil && (rt.vis.film || rt.vis.with != nil):
		return "holdout or shadow catcher"
	case rt.paths != nil && (rt.paths.limited || rt.paths.noReflective || rt.paths.noRefractive):
		return "bounce limits by kind or caustic switches"
	case rt.links != nil:
		return "light linking"
	case rt.bvh.curves != nil:
		return "hair curves"
	}
	for i, sc := range rt.spotCookies {
		if sc != nil && sc.point {
			return fmt.Sprintf("light %d: point projector cookie", i)
		}
	}
	for i := range rt.materials {
		m := &rt.materials[i]
		cm := rt.mapsFor(i)
		switch {
		case m.isEffect() || m.overlay || m.strand:
			return fmt.Sprintf("material %d: effect blend, overlay or strand", i)
		case m.ShaderGraph != nil:
			return fmt.Sprintf("material %d: shader graph", i)
		case m.Dispersion != 0 && m.Transmission > 0:
			return fmt.Sprintf("material %d: dispersion", i)
		case m.BevelRadius > 0 || m.occludesBase():
			return fmt.Sprintf("material %d: bevel or material AO", i)
		case cm != nil && (cm.terrain != nil || len(cm.decals) > 0):
			return fmt.Sprintf("material %d: terrain or decals", i)
		}
	}
	if rt.vis != nil {
		for i := range rt.tris {
			t := &rt.tris[i]
			if m := &rt.materials[t.matIdx]; t.hidden&scenemodel.RayPaths != 0 && m.Emissive != (math3d.Vec3{}) && !m.Unlit {
				return fmt.Sprintf("material %d: emissive and hidden from some rays", t.matIdx)
			}
		}
	}
	return ""
}

// cameraMask returns which of the camera shader's rays see t.
func (rt *rayTracer) cameraMask(t *bvhTriangle) uint8 {
	var mask uint8
	if !t.effect && !t.shadowOnly {
		for _, k := range [...]struct {
			kind scenemodel.RayKinds
			bits uint8
		}{{scenemodel.RayCamera, rqMaskPrimary}, {scenemodel.RayDiffuse, rqMaskDiffuse}, {scenemodel.RayGlossy, rqMaskGlossy}, {scenemodel.RayTransmission, rqMaskTransmission}} {
			if t.hidden&k.kind == 0 {
				mask |= k.bits
			}
		}
	}
	if !t.effect && !t.noShadow {
		mask |= rqMaskShadow
	}
	if t.noShadow && !t.effect && rt.vis != nil && rt.vis.strays {
		if m := &rt.materials[t.matIdx]; !m.Unlit && m.Emissive != (math3d.Vec3{}) {
			mask |= rqMaskStray
		}
	}
	return mask
}

// canUseFullRayQueryCamera reports whether RenderCamera can trace whole paths on a ray-query device; it traces the rest one bounce at a time, with the rays on the GPU and the shading on the CPU.
func (rt *rayTracer) canUseFullRayQueryCamera(opts CameraRenderOptions, lens *cameraLens) bool {
	return rt.rayQueryCameraFallbackReason(opts, lens) == ""
}

// renderCameraFullRayQuery traces whole paths on dev, keeping the sums of each pixel's samples there until all are taken. It returns false when the scene does not fit the device, so the caller traces it another way.
func (rt *rayTracer) renderCameraFullRayQuery(
	out *CameraImage,
	inv math3d.Mat4,
	opts CameraRenderOptions,
	lens *cameraLens,
	dev *gpu.Device,
	wait func(),
	lastErr func() error,
) (bool, error) {
	pixels := len(out.Pix)
	f := rqCameraFeatures{adaptive: opts.AdaptiveError > 0, planned: opts.AdaptiveError <= 0 && opts.SamplePlan != nil, guides: opts.Passes&PassDenoise != 0, shadowView: rt.bvh.shadowFlagged, rayFlags: rt.vis != nil, strays: rt.vis != nil && rt.vis.strays, lens: lens != nil && lens.enabled, sobol: opts.Sampler == CameraSamplerSobol}
	if e := rt.environment; e != nil {
		f.sky, f.portals = true, len(e.portals) > 0
		f.splitSky = rt.vis != nil && rt.vis.partial&reflectedRays != 0
	}
	if p := rt.paths; p != nil {
		f.clamps, f.filter = p.clampDirect > 0 || p.clampIndirect > 0, p.filterGlossy > 0
	}
	stride := f.filmStride()
	if pixels > rqMaxWorkItems(dev, 0, uint64(stride)) {
		return false, nil
	}
	sc, err := buildRayQuerySceneWithMode(dev, wait, lastErr, rt, rqSceneCameraFull)
	if err != nil {
		if errors.Is(err, errRQStorageBudget) {
			return false, nil
		}
		return false, err
	}
	if sc == nil {
		rt.readyHost()
		cpu := rt.recording()
		for y := range out.Height {
			for x := range out.Width {
				out.Pix[y*out.Width+x] = cpu.renderPixel(inv, x, y, opts, lens, nil)
			}
		}
		return true, nil
	}
	defer sc.Close()
	m := sc.camera
	f.layered, f.normalMaps, f.triplanar, f.glass, f.alphaTest = m.layered, m.normalMaps, m.triplanar, m.glass, sc.hasAlphaMasks
	rays := int(sc.numLights)
	if sc.numEmissives > 0 {
		rays++
	}
	if f.sky {
		rays++
	}
	if f.splitSky {
		rays++
	}
	f.manyRays, f.moreRays = rays > rqCamRays, rays > rqCamManyRays

	film := make([]byte, pixels*stride)
	if f.planned {
		for i, n := range opts.SamplePlan.Counts {
			binary.LittleEndian.PutUint32(film[i*stride+12:], n)
		}
	}
	run, err := sc.newCameraRun(f, film)
	if err != nil {
		return false, err
	}
	defer run.close()

	var flags uint32
	if opts.DirectOnly {
		flags |= rqFlagDirectOnly
	}
	params := packRQParams(0, uint32(opts.Samples), uint32(opts.Bounces), sc.numLights, sc.numEmissives, flags, uint32(opts.Seed)^uint32(opts.Seed>>32), 0, Options{}, rt.sky, sc.skyCubeSize)
	dev.WriteBuffer(run.params, 0, params)
	work := rt.cameraWork(inv, opts, lens, sc)

	// Each pass over the image takes a slice of every pixel's samples, in as many tiles of rows as the time a dispatch may take allows.
	budget := rqCamFirstDispatch
	w, h := out.Width, out.Height
	for first := 0; first < opts.Samples; {
		slice := min(max(budget/pixels, 1), opts.Samples-first)
		for y := 0; y < h; {
			rows := min(max(budget/(w*slice), 1), h-y)
			work.tile(0, y, w, rows)
			work.slice(first, slice)
			took, err := run.dispatch(work.data, w, rows)
			if err != nil {
				return false, err
			}
			budget = nextCameraDispatch(w*rows*slice, took)
			if first == 0 {
				budget = min(budget, rqCamUnknownDispatch)
			}
			y += rows
		}
		first += slice
		if !f.adaptive || first < 24 || first == opts.Samples {
			continue
		}
		if film, err = run.read(); err != nil {
			return false, err
		}
		out.HardwareReadbacks++
		if settledFilm(film, stride) {
			break
		}
	}
	if film, err = run.read(); err != nil {
		return false, err
	}
	out.HardwareReadbacks++
	for i := range out.Pix {
		px := film[i*stride:]
		n := uint32(opts.Samples)
		switch {
		case f.adaptive:
			n = binary.LittleEndian.Uint32(px[12:]) &^ rqCamSettled
			opts.SamplePlan.Counts[i] = n
		case f.planned:
			n = opts.SamplePlan.Counts[i]
		}
		ch := func(at int) float32 {
			return math.Float32frombits(binary.LittleEndian.Uint32(px[at:])) / float32(n)
		}
		out.Pix[i] = math3d.Vec3{X: ch(0), Y: ch(4), Z: ch(8)}
		if f.guides {
			out.Passes.Denoise.unpack(i, px[stride-16*rqCamGuideVec4s:], out.Pix[i], n)
		}
	}
	return true, nil
}

// nextCameraDispatch returns how many pixel samples the dispatch after one of n that took this long may hold. It never asks for fewer than the first dispatch did: took includes the time the GPU spent on other programs, and a render that shrank its dispatches for that would wait for them ever more often and never end.
func nextCameraDispatch(n int, took time.Duration) int {
	grow := min(max(float64(rqCamDispatchTarget)/float64(max(took, time.Microsecond)), 0.25), 4)
	return max(int(float64(n)*grow), rqCamFirstDispatch)
}

// rqCamSettled marks the sample count of a pixel adaptive sampling is done with.
const rqCamSettled uint32 = 1 << 31

func settledFilm(film []byte, stride int) bool {
	for at := 12; at < len(film); at += stride {
		if binary.LittleEndian.Uint32(film[at:])&rqCamSettled == 0 {
			return false
		}
	}
	return true
}

// rqCameraWork is the shader's work buffer; see CAM_WORK_IMAGE and the constants after it.
type rqCameraWork struct {
	data [rqCamWorkVec4s * 16]byte
}

func (w *rqCameraWork) f32(at int, vals ...float32) {
	for i, v := range vals {
		binary.LittleEndian.PutUint32(w.data[at*16+i*4:], math.Float32bits(v))
	}
}

func (w *rqCameraWork) u32(at int, vals ...int) {
	for i, v := range vals {
		binary.LittleEndian.PutUint32(w.data[at*16+i*4:], uint32(v))
	}
}

func (w *rqCameraWork) tile(x, y, width, height int) { w.u32(5, x, y, width, height) }

func (w *rqCameraWork) slice(first, n int) { w.u32(6, first, n) }

func (rt *rayTracer) cameraWork(inv math3d.Mat4, opts CameraRenderOptions, lens *cameraLens, sc *rqScene) *rqCameraWork {
	w := &rqCameraWork{}
	w.f32(0, inv[:]...)
	var sky float32
	if rt.sky != nil && rt.sky.Enabled {
		if sky = rt.sky.Intensity; sky == 0 {
			sky = 1
		}
	}
	w.f32(4, float32(opts.Width), float32(opts.Height), sky, sc.invTotalEmissiveFlux)
	w.u32(6, 0, 0, int(sc.cameraMaterials))
	binary.LittleEndian.PutUint32(w.data[6*16+12:], math.Float32bits(float32(opts.AdaptiveError)))
	if lens != nil && lens.enabled {
		p := &lens.polygon
		w.f32(7, lens.eye.X, lens.eye.Y, lens.eye.Z, lens.focus,
			lens.forward.X, lens.forward.Y, lens.forward.Z, float32(p.sides),
			lens.dx.X, lens.dx.Y, lens.dx.Z, float32(p.rotation),
			lens.dy.X, lens.dy.Y, lens.dy.Z, float32(p.apothem),
			float32(p.half))
	}
	e := sc.environment
	w.u32(12, e.size, e.rows, e.portals, e.numPortals)
	if p := rt.paths; p != nil {
		// The shader compares with the clamps, which may be infinite.
		w.f32(13, min(p.clampDirect, math.MaxFloat32), min(p.clampIndirect, math.MaxFloat32), p.filterGlossy)
	}
	return w
}

// rqCameraRun is the pipeline and the buffers of one image.
type rqCameraRun struct {
	sc                 *rqScene
	layout             *gpu.BindGroupLayout
	pipe               *gpu.ComputePipeline
	group              *gpu.BindGroup
	params, work, film *gpu.Buffer
	filmSize           uint64
}

func (r *rqCameraRun) close() {
	if r.group != nil {
		_ = r.group.Close()
	}
	for _, b := range []*gpu.Buffer{r.params, r.work, r.film} {
		if b != nil {
			_ = b.Close()
		}
	}
	if r.pipe != nil {
		_ = r.pipe.Close()
	}
	if r.layout != nil {
		_ = r.layout.Close()
	}
}

func (sc *rqScene) newCameraRun(f rqCameraFeatures, film []byte) (_ *rqCameraRun, err error) {
	dev := sc.dev
	r := &rqCameraRun{sc: sc, filmSize: uint64(len(film))}
	defer func() {
		if err != nil {
			r.close()
		}
	}()
	mod, err := gpu.CompileWGSL(f.wgsl())
	if err != nil {
		return nil, fmt.Errorf("lightbake: rayquery full camera shader: %w", err)
	}
	if r.layout, err = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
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
	}); err != nil {
		return nil, err
	}
	if r.pipe, err = dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Label:   "lightbake.rq.camera.full",
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: "render_camera_full"},
		Layouts: []*gpu.BindGroupLayout{r.layout},
	}); err != nil {
		return nil, err
	}
	if r.params, err = dev.CreateBuffer(nil, gpu.BufferDesc{Label: "lightbake.rq.camera.full.params", Usage: gpu.UsageUniform | gpu.UsageCopyDst, Size: rqParamsSize}); err != nil {
		return nil, err
	}
	if r.work, err = dev.CreateBuffer(nil, gpu.BufferDesc{Label: "lightbake.rq.camera.full.work", Usage: gpu.UsageStorage | gpu.UsageCopyDst, Size: rqCamWorkVec4s * 16}); err != nil {
		return nil, err
	}
	if r.film, err = dev.CreateBuffer(nil, gpu.BufferDesc{Label: "lightbake.rq.camera.full.film", Usage: gpu.UsageStorage | gpu.UsageCopySrc, Data: film}); err != nil {
		return nil, err
	}
	r.group, err = dev.CreateBindGroup(nil, r.layout, []gpu.BindGroupEntry{
		{Binding: 0, TLAS: sc.tlas},
		{Binding: 1, Buffer: r.params},
		{Binding: 2, Buffer: sc.triBuf},
		{Binding: 3, Buffer: sc.lightBuf},
		{Binding: 4, Buffer: sc.emissiveBuf},
		{Binding: 5, Buffer: r.work},
		{Binding: 6, Buffer: r.film},
		{Binding: 7, Buffer: sc.texBuf},
		{Binding: 8, Buffer: sc.skyCubeBuf},
		{Binding: 9, Buffer: sc.matAuxBuf},
	})
	if err != nil {
		return nil, err
	}
	return r, nil
}

// dispatch traces the tile and samples work names and returns how long the GPU took.
func (r *rqCameraRun) dispatch(work [rqCamWorkVec4s * 16]byte, w, h int) (time.Duration, error) {
	dev := r.sc.dev
	dev.WriteBuffer(r.work, 0, work[:])
	enc := dev.BeginEncoder()
	pass := enc.BeginComputePass()
	pass.SetPipeline(r.pipe)
	pass.SetBindGroup(0, r.group)
	pass.Dispatch(uint32(w+7)/8, uint32(h+7)/8, 1)
	pass.End()
	start := time.Now()
	dev.Submit(enc.Finish())
	r.sc.wait()
	if r.sc.lastErr != nil {
		if err := r.sc.lastErr(); err != nil {
			return 0, err
		}
	}
	return time.Since(start), nil
}

func (r *rqCameraRun) read() ([]byte, error) {
	return rqReadBuffer(r.sc.dev, r.sc.wait, r.sc.lastErr, r.film, r.filmSize)
}
