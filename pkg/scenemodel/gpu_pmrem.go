package scenemodel

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type skyPMREMUpdateKind uint8

const (
	skyPMREMUpdateNone skyPMREMUpdateKind = iota
	skyPMREMUpdateFull
	skyPMREMUpdateIncremental
)

type skyIBLFingerprint struct {
	kind         sceneformat.SkyKind
	color        string
	zenith       string
	horizon      string
	ground       string
	top          string
	horizonCurve float32
	rotation     [3]float32
	radianceSize uint32
	sunDiskScale float32
	// atmosphere is the physical sky's resolved atmosphere by value, so editing a field of SkyDoc.Atmosphere in place still changes the fingerprint; zero for other kinds and for a nil SkyDoc.Atmosphere.
	atmosphere   render3d.PhysicalSkyAtmosphere
	update       string
	iblIntensity float32
	skyCubePtr   *render3d.HDRCubemap
	hasSun       bool
	sunDir       math3d.Vec3
	sunColor     [3]float32
}

type skyPMREMState struct {
	gen                *render3d.GPUPMREMGenerator
	dstCube            *render3d.CubeRenderTarget
	fallbackSrc        *render3d.GPUCubemap
	retiredInitialIBL  *render3d.GPUCubemap
	retiredFallbacks   []*render3d.GPUCubemap
	lastFP             skyIBLFingerprint
	hasFP              bool
	seeded             bool
	frameStarted       bool
	preparedThisFrame  bool
	useFallbackSrc     bool
	pending            skyPMREMUpdateKind
	recordedThisFrame  bool
	updatesCompleted   uint64
	slicesRecorded     uint64
	prefilterFaceSize  uint32
	prefilterMipLevels uint32
}

// SkyIBLStats reports runtime GPU PMREM sky IBL update counters for a
// [Renderer] whose scene configures [sceneformat.SkyDoc.Update].
type SkyIBLStats struct {
	// Active reports whether GPU PMREM sky updating is initialized on the renderer.
	Active bool
	// Updates is the number of full GPU PMREM sweeps completed (including
	// automatic rebuilds, everyFrame updates, and completed incremental sweeps).
	Updates uint64
	// SlicesRecorded is the total number of individual (face, mip) GPU PMREM
	// render passes recorded.
	SlicesRecorded uint64
	// FaceSize is the base mip edge length in texels of the GPU-prefiltered IBL cubemap.
	FaceSize uint32
	// MipLevels is the number of roughness mip levels in the GPU-prefiltered IBL cubemap.
	MipLevels uint32
}

// SkyIBLStats returns runtime GPU PMREM sky prefiltering statistics for r.
func (r *Renderer) SkyIBLStats() SkyIBLStats {
	if r == nil || r.closed || r.skyPMREM == nil {
		return SkyIBLStats{}
	}
	return SkyIBLStats{
		Active:         r.skyPMREM.gen.Valid() && r.skyPMREM.dstCube.Valid(),
		Updates:        r.skyPMREM.updatesCompleted,
		SlicesRecorded: r.skyPMREM.slicesRecorded,
		FaceSize:       r.skyPMREM.prefilterFaceSize,
		MipLevels:      r.skyPMREM.prefilterMipLevels,
	}
}

func computeSkyFingerprint(env *Environment, lights []*Light, parent *scene3d.Node) skyIBLFingerprint {
	if env == nil || env.Doc.Sky == nil {
		return skyIBLFingerprint{}
	}
	sky := env.Doc.Sky
	fp := skyIBLFingerprint{
		kind:         sky.Kind,
		color:        sky.Color,
		zenith:       sky.Zenith,
		horizon:      sky.Horizon,
		ground:       sky.Ground,
		top:          sky.Top,
		horizonCurve: sky.HorizonCurve,
		rotation:     sky.Rotation,
		radianceSize: sky.RadianceSize,
		sunDiskScale: sky.SunDiskScale,
		update:       sky.Update,
		iblIntensity: env.IBLIntensity,
		skyCubePtr:   env.SkyCubemap,
	}
	if a := physicalSkyAtmosphere(sky.Atmosphere); a != nil && sky.Kind == sceneformat.SkyPhysical {
		fp.atmosphere = *a
	}
	if sky.Kind != sceneformat.SkyPhysical && !(sky.Kind == sceneformat.SkyProcedural && sky.SunDiskScale > 0) {
		return fp
	}
	parentWT := math3d.TransformIdentity()
	hasParent := parent != nil
	if hasParent {
		parentWT = parent.WorldTransform()
	}
	for _, l := range lights {
		if l == nil || l.Node == nil || l.Doc.Kind != sceneformat.LightDirectional {
			continue
		}
		if !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		wt := l.Node.WorldTransform()
		if hasParent {
			wt = parentWT.Mul(wt)
		}
		dir := wt.Rot.Norm().RotateVec3(math3d.Vec3Forward())
		if dir.LenSq() <= 1e-12 {
			dir = math3d.Vec3Forward()
		}
		col := lightLinearColor(&l.Doc).Scale(l.Doc.EffectiveIntensity())
		fp.hasSun = true
		fp.sunDir = dir
		fp.sunColor = vec3ToArray(col)
		break
	}
	return fp
}

func (r *Renderer) currentSkyFingerprint() skyIBLFingerprint {
	return computeSkyFingerprint(&r.built.Environment, r.built.Lights, nil)
}

func (r *Renderer) ensureSkyPMREM() error {
	if r.skyPMREM != nil && r.skyPMREM.gen.Valid() && r.skyPMREM.dstCube.Valid() {
		return nil
	}
	if r.dev == nil || r.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	faceSize := uint32(64)
	if r.skyCube != nil && r.skyCube.Valid() {
		s := r.skyCube.Size()
		if s > 0 {
			faceSize = min(max(s, 32), 128)
		}
	}
	maxMips := gpu.MaxMipLevels(faceSize, faceSize)
	mipLevels := min(maxMips, 5)
	colorFmt := gpu.FormatRGBA8Unorm
	if r.dev.SupportsFormat(gpu.FormatRGBA16Float) {
		colorFmt = gpu.FormatRGBA16Float
	}

	gen, err := render3d.NewGPUPMREMGenerator(r.cx, r.dev, render3d.GPUPMREMOptions{
		Label:       r.label + ".sky_pmrem",
		SampleCount: 32,
		Retained:    r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: sky GPU PMREM generator: %w", err)
	}
	dst, err := render3d.NewCubeRenderTarget(r.cx, r.dev, render3d.CubeRenderTargetOptions{
		Label:       r.label + ".sky_ibl",
		Size:        faceSize,
		ColorFormat: colorFmt,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   mipLevels,
		Retained:    r.opts.Retained,
	})
	if err != nil {
		_ = gen.Close()
		return fmt.Errorf("scenemodel: sky GPU PMREM target: %w", err)
	}

	st := &skyPMREMState{
		gen:                gen,
		dstCube:            dst,
		frameStarted:       r.batchInst.frameStarted,
		prefilterFaceSize:  faceSize,
		prefilterMipLevels: mipLevels,
	}
	if st.frameStarted {
		gen.BeginFrame()
		dst.BeginFrame()
	}
	if r.iblCube != nil {
		st.retiredInitialIBL = r.iblCube
	}
	r.iblCube = dst.GPUCubemap()
	r.skyPMREM = st
	return nil
}

func (r *Renderer) flushRetiredSkyPMREM(st *skyPMREMState) {
	if st == nil {
		return
	}
	if st.retiredInitialIBL != nil {
		_ = st.retiredInitialIBL.Close()
		st.retiredInitialIBL = nil
	}
	for i, fb := range st.retiredFallbacks {
		if fb != nil {
			_ = fb.Close()
		}
		st.retiredFallbacks[i] = nil
	}
	st.retiredFallbacks = st.retiredFallbacks[:0]
}

func (r *Renderer) beginSkyPMREMFrame() {
	if r == nil || r.closed || r.skyPMREM == nil {
		return
	}
	st := r.skyPMREM
	st.frameStarted = true
	st.preparedThisFrame = false
	st.recordedThisFrame = false
	st.gen.BeginFrame()
	st.dstCube.BeginFrame()
	r.flushRetiredSkyPMREM(st)
}

func (r *Renderer) rebakeDynamicSkySource(fp skyIBLFingerprint) (*render3d.HDRCubemap, error) {
	skyDoc := r.built.Environment.Doc.Sky
	if skyDoc == nil {
		return nil, nil
	}
	skyRotation, hasSkyRotation := SkyRotationMatrix(skyDoc.Rotation)
	targetSize := 0
	if r.skyCube != nil && r.skyCube.Valid() {
		targetSize = int(r.skyCube.Size())
	}

	switch skyDoc.Kind {
	case sceneformat.SkyColor:
		lin := parseCSSLinearRGB(skyDoc.EffectiveColor())
		r.built.Environment.SkyColor = lin
		skyTone := r.built.Environment.ToneMap
		skyTone.Adjust = render3d.ColorAdjust{}
		r.built.Environment.SkyClearColor = srgbColorFromVec3(render3d.ApplyToneMap(lin, skyTone))
		sz := targetSize
		if sz <= 0 {
			sz = 4
		}
		return solidHDRCubemap(lin, sz)

	case sceneformat.SkyGradient:
		// Environment.SetGradientSky's colors stand until the document's own zenith or horizon changes.
		r.built.Environment.syncGradientSkyColors()
		z := vec3ToArray(r.built.Environment.SkyZenith)
		h := vec3ToArray(r.built.Environment.SkyHorizon)
		g := vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveGround()))
		sz := targetSize
		if sz <= 0 {
			sz = 16
		}
		if hasSkyRotation {
			return render3d.GradientSkyHDRCubemapRotated(z, h, g, sz, skyRotation)
		}
		return render3d.GradientSkyHDRCubemap(z, h, g, sz)

	case sceneformat.SkyStudio:
		sz := targetSize
		if sz <= 0 {
			sz = defaultStudioSkyFaceSize
			if skyDoc.RadianceSize != 0 {
				sz = int(skyDoc.RadianceSize)
			}
		}
		if hasSkyRotation {
			return render3d.StudioEnvironmentHDRCubemapRotated(sz, skyRotation)
		}
		return render3d.StudioEnvironmentHDRCubemap(sz)

	case sceneformat.SkyProcedural:
		sky := render3d.ProceduralSky{
			Top:      vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveTop())),
			Horizon:  vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveHorizon())),
			Ground:   vec3ToArray(parseCSSLinearRGB(skyDoc.EffectiveGround())),
			Curve:    skyDoc.EffectiveHorizonCurve(),
			Rotation: math3d.Vec3{X: skyDoc.Rotation[0], Y: skyDoc.Rotation[1], Z: skyDoc.Rotation[2]},
		}
		if skyDoc.SunDiskScale > 0 && fp.hasSun {
			radius := float32(min(float64(math3d.DegToRad(proceduralSkyBaseSunRadiusDeg))*float64(skyDoc.SunDiskScale), math.Pi))
			sky.SunDir = fp.sunDir
			sky.SunColor = fp.sunColor
			sky.SunAngularRadius = radius
		}
		sz := targetSize
		if sz <= 0 {
			sz = defaultProceduralSkyFaceSize
			if skyDoc.RadianceSize != 0 {
				sz = int(skyDoc.RadianceSize)
			}
		}
		return render3d.ProceduralSkyHDRCubemap(sky, sz)

	case sceneformat.SkyPhysical:
		p := render3d.PhysicalSky{
			SunDirection: physicalSkyDefaultSun,
			SunColor:     [3]float32{1, 1, 1},
			SunDiskScale: skyDoc.SunDiskScale,
			Rotation:     physicalSkyRotation(skyDoc.Rotation),
			GroundColor:  physicalSkyGroundAlbedo,
			Atmosphere:   physicalSkyAtmosphere(skyDoc.Atmosphere),
		}
		if fp.hasSun {
			p.SunDirection = fp.sunDir.Scale(-1)
			p.SunColor = fp.sunColor
		}
		sz := targetSize
		if sz <= 0 {
			sz = physicalSkyDefaultFaceSize
			if skyDoc.RadianceSize != 0 {
				sz = int(skyDoc.RadianceSize)
			}
		}
		return render3d.PhysicalSkyHDRCubemap(p, sz)

	case sceneformat.SkyHDR:
		return r.built.Environment.SkyCubemap, nil
	default:
		return nil, nil
	}
}

func (r *Renderer) uploadDynamicSkySource(src *render3d.HDRCubemap) error {
	if src == nil {
		return nil
	}
	if r.skyCube != nil && r.skyCube.Valid() && int(r.skyCube.Size()) == src.Size {
		if r.skyPMREM != nil {
			r.skyPMREM.useFallbackSrc = false
		}
		return render3d.UpdateGPUCubemapHDR(r.dev, r.skyCube, src)
	}
	if r.skyPMREM == nil {
		return nil
	}
	if r.skyPMREM.fallbackSrc != nil && r.skyPMREM.fallbackSrc.Valid() && int(r.skyPMREM.fallbackSrc.Size()) == src.Size {
		r.skyPMREM.useFallbackSrc = true
		return render3d.UpdateGPUCubemapHDR(r.dev, r.skyPMREM.fallbackSrc, src)
	}
	uploaded, err := render3d.UploadCubemapHDR(r.cx, r.dev, src, render3d.CubemapUpload{
		Label:        r.label + ".sky_pmrem_src",
		GenerateMips: true,
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return err
	}
	if r.skyPMREM.fallbackSrc != nil {
		r.skyPMREM.retiredFallbacks = append(r.skyPMREM.retiredFallbacks, r.skyPMREM.fallbackSrc)
	}
	r.skyPMREM.fallbackSrc = uploaded
	r.skyPMREM.useFallbackSrc = true
	return nil
}

// prepareSkyIBL is called from Renderer.prepare before binding r.iblCube and
// encoding per-part ProbeIBLUniforms, so dynamic SkyDoc.Update modes
// ("automatic", "incremental", "everyFrame") refresh the source sky, update
// L2 SH irradiance synchronously with zero GPU readback stalls, and schedule
// GPU PMREM prefiltering for RecordSkyIBL / RecordScene.
func (r *Renderer) prepareSkyIBL(writeGPU bool) {
	if !writeGPU || r == nil || r.closed || r.built == nil || r.dev == nil || r.dev.IsLost() {
		return
	}
	skyDoc := r.built.Environment.Doc.Sky
	if skyDoc == nil || skyDoc.Update == "" {
		return
	}
	if r.built.Environment.IBLIntensity <= 0 {
		return
	}
	if err := r.ensureSkyPMREM(); err != nil {
		return
	}

	st := r.skyPMREM
	if st.frameStarted {
		if st.preparedThisFrame || st.recordedThisFrame {
			return
		}
		st.preparedThisFrame = true
	} else {
		st.recordedThisFrame = false
	}

	fp := r.currentSkyFingerprint()
	var changed bool
	if !st.hasFP {
		if r.built.Environment.hasBakedSkyFP {
			changed = fp != r.built.Environment.bakedSkyFP
		} else {
			changed = true
		}
	} else {
		changed = fp != st.lastFP
	}
	st.lastFP = fp
	st.hasFP = true

	// Re-bake the source sky cubemap and update L2 SH irradiance synchronously
	// (no GPU ReadTexture stall) whenever the sky parameters, sun, or HDR
	// cubemap changed since Build or the previous frame.
	if changed {
		if src, err := r.rebakeDynamicSkySource(fp); err == nil && src != nil {
			if skyDoc.Kind != sceneformat.SkyColor {
				r.built.Environment.SkyCubemap = src
				st.lastFP.skyCubePtr = src
			}
			if sh, shErr := render3d.ComputeIrradianceSHHDR(src); shErr == nil {
				r.built.Environment.IBLIrradiance = sh
			}
			_ = r.uploadDynamicSkySource(src)
		}
	} else if !st.seeded && r.skyCube == nil && r.built.Environment.SkyCubemap != nil {
		_ = r.uploadDynamicSkySource(r.built.Environment.SkyCubemap)
	} else if !st.seeded && r.skyCube == nil && skyDoc.Kind == sceneformat.SkyColor {
		if src, err := r.rebakeDynamicSkySource(fp); err == nil && src != nil {
			_ = r.uploadDynamicSkySource(src)
		}
	}

	switch skyDoc.Update {
	case "everyFrame":
		st.pending = skyPMREMUpdateFull
	case "incremental":
		if !st.seeded {
			st.pending = skyPMREMUpdateFull
		} else {
			if changed {
				st.gen.ResetIncremental()
			}
			st.pending = skyPMREMUpdateIncremental
		}
	case "automatic":
		if !st.seeded || changed {
			st.pending = skyPMREMUpdateFull
		} else {
			st.pending = skyPMREMUpdateNone
		}
	default:
		st.pending = skyPMREMUpdateNone
	}
}

// RecordSkyIBL records any pending GPU PMREM specular prefilter passes for the
// scene's sky into target (a *gpu.Encoder or *gpu.Frame) according to
// [sceneformat.SkyDoc.Update]:
//
//   - "everyFrame": prefilters all 6 faces x all roughness mips every frame.
//   - "incremental": seeds the full mip chain on the first frame, then
//     amortizes 1 (face, mip) slice per frame thereafter.
//   - "automatic": prefilters once initially and whenever the sky or sun light
//     changes.
//
// [Renderer.RecordScene] calls RecordSkyIBL automatically before the main
// scene pass; callers managing their own render passes via [Renderer.DrawSky]
// and [Renderer.Draw] can call RecordSkyIBL directly before BeginRenderPass.
// Calling it more than once in the same prepared frame is a safe no-op.
// RecordSkyIBL never calls dev.Submit or dev.ReadTexture.
func (r *Renderer) RecordSkyIBL(target render3d.RenderPassTarget) error {
	if r == nil || r.closed || target == nil || r.skyPMREM == nil {
		return nil
	}
	st := r.skyPMREM
	if st.recordedThisFrame {
		return nil
	}
	st.recordedThisFrame = true

	if !st.frameStarted {
		st.gen.BeginFrame()
		st.dstCube.BeginFrame()
		r.flushRetiredSkyPMREM(st)
	}

	if st.pending == skyPMREMUpdateNone {
		return nil
	}
	var src *render3d.GPUCubemap
	if st.useFallbackSrc && st.fallbackSrc != nil && st.fallbackSrc.Valid() {
		src = st.fallbackSrc
	} else if r.skyCube != nil && r.skyCube.Valid() {
		src = r.skyCube
	} else {
		src = st.fallbackSrc
	}
	if src == nil || !src.Valid() {
		return nil
	}

	mode := st.pending
	st.pending = skyPMREMUpdateNone

	switch mode {
	case skyPMREMUpdateFull:
		if err := st.gen.Prefilter(r.dev, target, src, st.dstCube); err != nil {
			return err
		}
		st.seeded = true
		st.updatesCompleted++
		st.slicesRecorded += uint64(st.dstCube.MipLevels()) * render3d.ProbeCubeFaceCount
		return nil

	case skyPMREMUpdateIncremental:
		done, processed, err := st.gen.PrefilterNext(r.dev, target, src, st.dstCube, 1)
		if err != nil {
			return err
		}
		st.slicesRecorded += uint64(processed)
		if done {
			st.updatesCompleted++
		}
		return nil
	}
	return nil
}

func (r *Renderer) closeSkyPMREM() error {
	if r == nil || r.skyPMREM == nil {
		return nil
	}
	st := r.skyPMREM
	r.skyPMREM = nil
	var err error
	if st.retiredInitialIBL != nil {
		err = errors.Join(err, st.retiredInitialIBL.Close())
	}
	for _, fb := range st.retiredFallbacks {
		if fb != nil {
			err = errors.Join(err, fb.Close())
		}
	}
	if st.fallbackSrc != nil {
		err = errors.Join(err, st.fallbackSrc.Close())
	}
	if st.gen != nil {
		err = errors.Join(err, st.gen.Close())
	}
	if st.dstCube != nil {
		err = errors.Join(err, st.dstCube.Close())
	}
	return err
}
