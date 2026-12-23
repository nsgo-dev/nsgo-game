package render3d

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Constants for 3D density-texture fog volume ray marching.
const (
	// FogVolumeDensitySteps is the fixed ray-march step count along each clipped ray segment inside a density volume.
	FogVolumeDensitySteps = 48
	// MaxFogVolumeEmissionStops is the maximum number of linear RGB stops in FogVolumeFire.EmissionRamp.
	MaxFogVolumeEmissionStops = 8
	// FogVolumeDensityFormat is the GPU 3D texture format carrying (density, temperature, lightTransmittance, 1).
	FogVolumeDensityFormat = gpu.FormatRGBA16Float
	// FogVolumeDensityUniformSize is the byte size of FogVolumeDensityData in FogVolumeDensityWGSL (two mat4x4 + three vec4 + eight vec4 = 304 bytes).
	FogVolumeDensityUniformSize = 2*64 + 3*16 + MaxFogVolumeEmissionStops*16
)

// FogVolumeFire configures temperature-driven emissive fire shading for a density-texture FogVolume.
type FogVolumeFire struct {
	// Ignition is the minimum simulated temperature that emits fire light.
	Ignition float32
	// Intensity scales the linear RGB color sampled from EmissionRamp; zero defaults to 1.
	Intensity float32
	// EmissionRamp holds 2..MaxFogVolumeEmissionStops linear RGB colors mapped across temperature above Ignition.
	EmissionRamp [][3]float32
}

// Validate checks f's ignition, intensity, and emission ramp stops.
func (f *FogVolumeFire) Validate() error {
	if f == nil {
		return nil
	}
	if !finite(f.Ignition) || f.Ignition < 0 {
		return fmt.Errorf("%w: fire ignition must be finite and non-negative", ErrInvalidFog)
	}
	if !finite(f.Intensity) || f.Intensity < 0 {
		return fmt.Errorf("%w: fire intensity must be finite and non-negative", ErrInvalidFog)
	}
	if len(f.EmissionRamp) < 2 || len(f.EmissionRamp) > MaxFogVolumeEmissionStops {
		return fmt.Errorf("%w: fire emission ramp must have 2..%d stops, got %d", ErrInvalidFog, MaxFogVolumeEmissionStops, len(f.EmissionRamp))
	}
	for i, c := range f.EmissionRamp {
		for ch := range 3 {
			if !finite(c[ch]) || c[ch] < 0 {
				return fmt.Errorf("%w: fire emission ramp[%d] must be finite and non-negative", ErrInvalidFog, i)
			}
		}
	}
	return nil
}

func (f *FogVolumeFire) effectiveIntensity() float32 {
	if f == nil || f.Intensity <= 0 {
		return 1
	}
	return f.Intensity
}

func (f *FogVolumeFire) evaluateEmission(temp float32) math3d.Vec3 {
	if f == nil || len(f.EmissionRamp) < 2 || temp <= f.Ignition {
		return math3d.Vec3{}
	}
	span := float32(1.0) - f.Ignition
	if span < 0.25 {
		span = 0.25
	}
	u := fogClamp((temp-f.Ignition)/span, 0, 1)
	scaled := u * float32(len(f.EmissionRamp)-1)
	idx := int(scaled)
	if idx >= len(f.EmissionRamp)-1 {
		c := f.EmissionRamp[len(f.EmissionRamp)-1]
		return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}.Scale(f.effectiveIntensity())
	}
	frac := scaled - float32(idx)
	c0 := f.EmissionRamp[idx]
	c1 := f.EmissionRamp[idx+1]
	rgb := math3d.Vec3{
		X: c0[0] + (c1[0]-c0[0])*frac,
		Y: c0[1] + (c1[1]-c0[1])*frac,
		Z: c0[2] + (c1[2]-c0[2])*frac,
	}
	return rgb.Scale(f.effectiveIntensity())
}

// FogVolumeDensityGrid holds CPU voxel arrays backing a density-texture FogVolume
// for pure-Go EvaluateRay evaluation and 3D texture uploads.
// Cells are indexed i + NX*(j + NY*k) covering local [-0.5, 0.5]^3 (j=0 at bottom, j=NY-1 at top).
type FogVolumeDensityGrid struct {
	NX, NY, NZ int
	// Density holds NX*NY*NZ non-negative simulated density values.
	Density []float32
	// Temperature optionally holds NX*NY*NZ non-negative simulated temperature values.
	Temperature []float32
	// LightTransmittance optionally holds NX*NY*NZ precomputed directional light transmittance values in [0, 1].
	// When empty, directional light transmittance defaults to 1.0 everywhere.
	LightTransmittance []float32
}

// Validate checks grid dimensions and slice lengths.
func (g *FogVolumeDensityGrid) Validate() error {
	if g == nil {
		return fmt.Errorf("%w: nil density grid", ErrInvalidFog)
	}
	if g.NX <= 0 || g.NY <= 0 || g.NZ <= 0 {
		return fmt.Errorf("%w: density grid dimensions %dx%dx%d must be positive", ErrInvalidFog, g.NX, g.NY, g.NZ)
	}
	n := g.NX * g.NY * g.NZ
	if len(g.Density) < n {
		return fmt.Errorf("%w: density grid has %d density values, need %d", ErrInvalidFog, len(g.Density), n)
	}
	if len(g.Temperature) != 0 && len(g.Temperature) < n {
		return fmt.Errorf("%w: density grid has %d temperature values, need %d", ErrInvalidFog, len(g.Temperature), n)
	}
	if len(g.LightTransmittance) != 0 && len(g.LightTransmittance) < n {
		return fmt.Errorf("%w: density grid has %d light transmittance values, need %d", ErrInvalidFog, len(g.LightTransmittance), n)
	}
	return nil
}

// sampleTrilinear samples (density, temperature, lightTransmittance) at UVW in [0, 1]^3
// using the exact texel-center convention of NSGo's 3D texture linear filter (u*dim - 0.5, clamped to edge).
func (g *FogVolumeDensityGrid) sampleTrilinear(u, v, w float32) (dens, temp, lightT float32) {
	if g == nil || g.NX <= 0 || g.NY <= 0 || g.NZ <= 0 {
		return 0, 0, 1
	}
	u = fogClamp(u, 0, 1)
	v = fogClamp(v, 0, 1)
	w = fogClamp(w, 0, 1)
	fx := u*float32(g.NX) - 0.5
	fy := v*float32(g.NY) - 0.5
	fz := w*float32(g.NZ) - 0.5

	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	z0 := int(math.Floor(float64(fz)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	tz := fz - float32(z0)

	clampAxis := func(i, n int) int {
		if i < 0 {
			return 0
		}
		if i >= n {
			return n - 1
		}
		return i
	}
	ix0, ix1 := clampAxis(x0, g.NX), clampAxis(x0+1, g.NX)
	iy0, iy1 := clampAxis(y0, g.NY), clampAxis(y0+1, g.NY)
	iz0, iz1 := clampAxis(z0, g.NZ), clampAxis(z0+1, g.NZ)

	hasTemp := len(g.Temperature) >= g.NX*g.NY*g.NZ
	hasLight := len(g.LightTransmittance) >= g.NX*g.NY*g.NZ

	readCell := func(ix, iy, iz int) (dVal, tVal, lVal float32) {
		idx := ix + g.NX*(iy+g.NY*iz)
		dVal = g.Density[idx]
		if !finite(dVal) || dVal < 0 {
			dVal = 0
		}
		if hasTemp {
			tVal = g.Temperature[idx]
			if !finite(tVal) || tVal < 0 {
				tVal = 0
			}
		}
		if hasLight {
			lVal = fogClamp(g.LightTransmittance[idx], 0, 1)
		} else {
			lVal = 1
		}
		return dVal, tVal, lVal
	}

	lerp := func(a, b, t float32) float32 { return a + (b-a)*t }

	d000, t000, l000 := readCell(ix0, iy0, iz0)
	d100, t100, l100 := readCell(ix1, iy0, iz0)
	d010, t010, l010 := readCell(ix0, iy1, iz0)
	d110, t110, l110 := readCell(ix1, iy1, iz0)
	d001, t001, l001 := readCell(ix0, iy0, iz1)
	d101, t101, l101 := readCell(ix1, iy0, iz1)
	d011, t011, l011 := readCell(ix0, iy1, iz1)
	d111, t111, l111 := readCell(ix1, iy1, iz1)

	tri := func(c000, c100, c010, c110, c001, c101, c011, c111 float32) float32 {
		c00 := lerp(c000, c100, tx)
		c10 := lerp(c010, c110, tx)
		c01 := lerp(c001, c101, tx)
		c11 := lerp(c011, c111, tx)
		return lerp(lerp(c00, c10, ty), lerp(c01, c11, ty), tz)
	}
	return tri(d000, d100, d010, d110, d001, d101, d011, d111),
		tri(t000, t100, t010, t110, t001, t101, t011, t111),
		tri(l000, l100, l010, l110, l001, l101, l011, l111)
}

// FogVolumeDensity attaches a 3D density/temperature/light-transmittance volume to a FogVolume.
// When FogVolume.DensityVolume is non-nil, FogVolumePass switches to the fixed-step ray-march pipeline variant.
type FogVolumeDensity struct {
	// Texture is the gpu.Dim3D FormatRGBA16Float volume texture (R=density, G=temperature, B=light transmittance).
	// May be nil for CPU-only EvaluateRay calls when Grid is provided.
	Texture *gpu.Texture
	// Grid is the optional CPU voxel grid used by FogVolume.EvaluateRay.
	Grid *FogVolumeDensityGrid
	// Fire optionally adds temperature-driven emissive fire shading from an emission ramp.
	Fire *FogVolumeFire
}

// Validate checks d's texture/grid presence and fire configuration.
func (d *FogVolumeDensity) Validate() error {
	if d == nil {
		return nil
	}
	if d.Texture == nil && d.Grid == nil {
		return fmt.Errorf("%w: density fog volume requires Texture or Grid", ErrInvalidFog)
	}
	if d.Texture != nil && !d.Texture.Valid() {
		return fmt.Errorf("%w: density fog volume texture is not valid", ErrInvalidFog)
	}
	if d.Grid != nil {
		if err := d.Grid.Validate(); err != nil {
			return err
		}
	}
	if d.Fire != nil {
		if err := d.Fire.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// PackFogVolumeDensityRGBA16F packs grid's (density, temperature, lightTransmittance, 1) voxels into
// tightly-packed little-endian IEEE-754 float16 RGBA bytes (NX * NY * NZ * 8 bytes) for gpu.FormatRGBA16Float.
// Reuses dst when it has sufficient capacity.
func PackFogVolumeDensityRGBA16F(dst []byte, grid *FogVolumeDensityGrid) ([]byte, error) {
	if err := grid.Validate(); err != nil {
		return nil, err
	}
	n := grid.NX * grid.NY * grid.NZ
	need := n * 8
	if cap(dst) < need {
		dst = make([]byte, need)
	} else {
		dst = dst[:need]
	}
	hasTemp := len(grid.Temperature) >= n
	hasLight := len(grid.LightTransmittance) >= n
	oneH := float32ToFloat16(1.0)
	for idx := range n {
		dVal := grid.Density[idx]
		if !finite(dVal) || dVal < 0 {
			dVal = 0
		}
		var tVal float32
		if hasTemp {
			tVal = grid.Temperature[idx]
			if !finite(tVal) || tVal < 0 {
				tVal = 0
			}
		}
		var lVal float32 = 1
		if hasLight {
			lVal = fogClamp(grid.LightTransmittance[idx], 0, 1)
		}
		off := idx * 8
		binary.LittleEndian.PutUint16(dst[off+0:], float32ToFloat16(dVal))
		binary.LittleEndian.PutUint16(dst[off+2:], float32ToFloat16(tVal))
		binary.LittleEndian.PutUint16(dst[off+4:], float32ToFloat16(lVal))
		binary.LittleEndian.PutUint16(dst[off+6:], oneH)
	}
	return dst, nil
}

// UploadFogVolumeDensityTexture allocates a gpu.Dim3D FormatRGBA16Float texture on dev and uploads grid's voxels.
// Returns gpu.ErrUnsupported when dev.SupportsTexture3D() is false.
// Close the texture with [CloseFogVolumeDensityTexture], which also untracks it from [ResourceSummary] and [Resources]; disposal of a non-nil cx untracks it too. A bare [gpu.Texture.Close] cannot decrement the registry until NSGo exposes a close hook (https://github.com/nsgo-dev/nsgo/issues/5334).
func UploadFogVolumeDensityTexture(cx *core.Scope, dev *gpu.Device, label string, grid *FogVolumeDensityGrid, retained bool) (*gpu.Texture, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !dev.SupportsTexture3D() {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: 3D textures are not supported on this device (Device.SupportsTexture3D is false)"}
	}
	packed, err := PackFogVolumeDensityRGBA16F(nil, grid)
	if err != nil {
		return nil, err
	}
	texLabel := fogLabel(label, "render3d.fog_volume.density3d")
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     texLabel,
		Dimension: gpu.Dim3D,
		Width:     uint32(grid.NX),
		Height:    uint32(grid.NY),
		Depth:     uint32(grid.NZ),
		MipLevels: 1,
		Format:    FogVolumeDensityFormat,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  retained,
	})
	if err != nil {
		return nil, err
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: tex,
		Width:   uint32(grid.NX),
		Height:  uint32(grid.NY),
		Depth:   uint32(grid.NZ),
	}, packed, gpu.DataLayout{
		BytesPerRow:  uint32(grid.NX * 8),
		RowsPerImage: uint32(grid.NY),
	})
	id := trackRawGPUResource(cx, GPUResource{
		Label:  texLabel,
		Kind:   GPUResourceTexture,
		Bytes:  uint64(grid.NX) * uint64(grid.NY) * uint64(grid.NZ) * 8,
		Format: FogVolumeDensityFormat.String(),
		Owner:  "fog_volume",
	})
	if id != 0 {
		fogDensityTrackIDs.Store(tex, id)
		if cx != nil {
			cx.Run(func() {
				cx.Cleanup(func() { fogDensityTrackIDs.Delete(tex) })
			})
		}
	}
	return tex, nil
}

// fogDensityTrackIDs maps each texture UploadFogVolumeDensityTexture returned to its resource registry entry, so CloseFogVolumeDensityTexture can untrack it: gpu.Texture has no close hook that could (https://github.com/nsgo-dev/nsgo/issues/5334); once it has one, the hook can untrack the texture and this map can go.
var fogDensityTrackIDs sync.Map

// CloseFogVolumeDensityTexture closes tex, a texture [UploadFogVolumeDensityTexture] returned, and removes it from [ResourceSummary] and [Resources]. It is a no-op for a nil tex and safe to call again after the first close.
func CloseFogVolumeDensityTexture(tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if id, ok := fogDensityTrackIDs.LoadAndDelete(tex); ok {
		untrackGPUResource(id.(uint64))
	}
	return tex.Close()
}

// WriteFogVolumeDensityTexture packs grid into scratch and uploads it into an existing Dim3D FormatRGBA16Float texture.
func WriteFogVolumeDensityTexture(dev *gpu.Device, tex *gpu.Texture, grid *FogVolumeDensityGrid, scratch []byte) ([]byte, error) {
	if dev == nil {
		return scratch, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if tex == nil || !tex.Valid() {
		return scratch, fmt.Errorf("%w: invalid 3D density texture", ErrInvalidFog)
	}
	packed, err := PackFogVolumeDensityRGBA16F(scratch, grid)
	if err != nil {
		return scratch, err
	}
	dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: tex,
		Width:   uint32(grid.NX),
		Height:  uint32(grid.NY),
		Depth:   uint32(grid.NZ),
	}, packed, gpu.DataLayout{
		BytesPerRow:  uint32(grid.NX * 8),
		RowsPerImage: uint32(grid.NY),
	})
	return packed, nil
}

// evaluateDensityRayCore is the pure-Go CPU reference matching FogVolumeDensityWGSL.
func (v FogVolume) evaluateDensityRayCore(rayOrigin, rayDir math3d.Vec3, maxDist float32, lights LightRig, constShadowVis float32, shadowGrid *ShadowDepthGrid, shadowU ShadowUniforms, shadowSamples int) FogVolumeEval {
	miss := FogVolumeEval{Transmittance: 1}
	dv := v.DensityVolume
	if dv == nil || dv.Grid == nil || !finite3(rayOrigin) || !finite3(rayDir) {
		return miss
	}
	dirLen := rayDir.Len()
	if !finite(dirLen) || dirLen <= 1e-8 || isNaN32(maxDist) || maxDist <= 0 {
		return miss
	}
	rd := rayDir.Scale(1 / dirLen)
	s := v.Sanitized()
	hasFire := dv.Fire != nil && len(dv.Fire.EmissionRamp) >= 2
	if s.Density <= 0 && !hasFire {
		return miss
	}
	_, invModel, _, ok := fogVolumeNormalizedModel(s.Transform)
	if !ok {
		return miss
	}
	o, d := fogVolumeLocalRay(invModel, rayOrigin, rd)
	tEnter, tExit, hit := fogVolumeIntersectLocal(FogBox, o, d)
	if !hit {
		return miss
	}
	t0 := tEnter
	if t0 < 0 {
		t0 = 0
	}
	t1 := tExit
	if !isInf32(maxDist) && maxDist < t1 {
		t1 = maxDist
	}
	if t1 <= t0 {
		return miss
	}

	ambientRGB := fogVolumeExtractAmbient(lights)
	dirToLight, dirCol, hasDir := fogVolumeExtractFirstDirectional(lights)
	var dirLitBase math3d.Vec3
	if hasDir {
		phase := FogVolumePhaseHG(rd.Dot(dirToLight), s.Anisotropy)
		shadowVis := constShadowVis
		if shadowGrid != nil && shadowSamples > 0 {
			shadowVis = fogVolumeSampleShadowGrid(rayOrigin, rd, t0, t1, shadowGrid, shadowU, shadowSamples)
		}
		dirLitBase = dirCol.Scale(phase * shadowVis)
	}

	ds := (t1 - t0) / float32(FogVolumeDensitySteps)
	var accum math3d.Vec3
	var transmittance float32 = 1
	var totalTau float32

	for i := range FogVolumeDensitySteps {
		if transmittance < 0.005 {
			break
		}
		t := t0 + (float32(i)+0.5)*ds
		q := o.Add(d.Scale(t))
		uvwX := q.X*0.5 + 0.5
		uvwY := q.Y*0.5 + 0.5
		uvwZ := q.Z*0.5 + 0.5
		rawD, temp, lightT := dv.Grid.sampleTrilinear(uvwX, uvwY, uvwZ)

		sigma := s.Density * rawD
		stepTau := fogClamp(sigma*ds, 0, 80)
		stepTrans := fogClamp(float32(math.Exp(float64(-stepTau))), 0, 1)
		stepAlpha := 1 - stepTrans

		lightRGB := ambientRGB
		if hasDir {
			lightRGB = lightRGB.Add(dirLitBase.Scale(lightT))
		}
		stepRad := math3d.Vec3{
			X: (s.Color[0]*lightRGB.X + s.Emission[0]) * stepAlpha,
			Y: (s.Color[1]*lightRGB.Y + s.Emission[1]) * stepAlpha,
			Z: (s.Color[2]*lightRGB.Z + s.Emission[2]) * stepAlpha,
		}
		if hasFire {
			fireRGB := dv.Fire.evaluateEmission(temp)
			if fireRGB.X > 0 || fireRGB.Y > 0 || fireRGB.Z > 0 {
				var slab float32 = 1
				if stepTau >= 1e-4 {
					slab = stepAlpha / stepTau
				}
				stepRad = stepRad.Add(fireRGB.Scale(ds * slab))
			}
		}

		accum = accum.Add(stepRad.Scale(transmittance))
		transmittance *= stepTrans
		totalTau += stepTau
	}

	return FogVolumeEval{
		Radiance:      accum,
		Transmittance: fogClamp(transmittance, 0, 1),
		OpticalDepth:  totalTau,
		TEnter:        t0,
		TExit:         t1,
	}
}

const fogVolumeDensityCoreWGSL = `
struct FogVolumeScene {
	view_proj: mat4x4<f32>,
	inv_view_proj: mat4x4<f32>,
	shadow_view_proj: mat4x4<f32>,
	viewport_inv: vec4<f32>, // x=1/w, y=1/h, z=shadow_samples, w=shadow_bias
	ambient: vec4<f32>,      // xyz=ambient_rgb, w=shadow_strength
	dir_to_light: vec4<f32>, // xyz=to_light_unit, w=has_dir
	dir_color: vec4<f32>,    // xyz=dir_color_rgb, w=unused
}

struct FogVolumeDepthMode {
	flags: vec4<f32>, // x=has_scene_depth (1.0 or 0.0)
}

struct FogVolumeDensityData {
	model: mat4x4<f32>,
	inv_model: mat4x4<f32>,
	color_density: vec4<f32>,   // xyz=linear_color, w=density_scale
	emission_params: vec4<f32>, // xyz=base_emission, w=anisotropy
	fire_params: vec4<f32>,     // x=ignition, y=intensity, z=ramp_count (0=off), w=step_count
	ramp: array<vec4<f32>, 8>,
}

@group(0) @binding(0) var<uniform> fv_scene: FogVolumeScene;
@group(0) @binding(1) var fv_depth_tex: texture_depth_2d;
@group(0) @binding(2) var fv_depth_samp: sampler;
@group(0) @binding(3) var fv_shadow_map: texture_depth_2d;
@group(0) @binding(4) var fv_shadow_samp: sampler_comparison;
@group(0) @binding(5) var<uniform> fv_depth_mode: FogVolumeDepthMode;

@group(1) @binding(0) var<uniform> fvd: FogVolumeDensityData;
@group(1) @binding(1) var fvd_tex: texture_3d<f32>;
@group(1) @binding(2) var fvd_samp: sampler;

struct FogVolVertexIn {
	@location(0) pos: vec3<f32>,
}

struct FogVolVertexOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_fog_volume_density(in: FogVolVertexIn) -> FogVolVertexOut {
	var out: FogVolVertexOut;
	var clip = fv_scene.view_proj * (fvd.model * vec4<f32>(in.pos, 1.0));
	if (fv_scene.dir_color.w > 0.5) {
		if (clip.w > 0.0 && clip.z < clip.w * 0.0001) {
			clip.z = clip.w * 0.0001;
		}
	} else if (clip.w > 0.0 && clip.z > clip.w * 0.9999) {
		clip.z = clip.w * 0.9999;
	}
	out.clip = clip;
	return out;
}

fn fvd_exp(x: f32) -> f32 {
	return pow(2.718281828, x);
}

fn fvd_phase_hg(cos_theta: f32, anisotropy: f32) -> f32 {
	let g = clamp(anisotropy, -0.95, 0.95);
	let ct = clamp(cos_theta, -1.0, 1.0);
	let g2 = g * g;
	let denom = max(1.0 + g2 - 2.0 * g * ct, 1e-4);
	return (1.0 - g2) / pow(denom, 1.5);
}

fn fvd_intersect_box(o: vec3<f32>, d: vec3<f32>) -> vec3<f32> {
	let big: f32 = 1e30;
	var t_min: f32 = -big;
	var t_max: f32 = big;
	if (abs(d.x) < 1e-8) {
		if (abs(o.x) > 1.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	} else {
		let inv_dx = 1.0 / d.x;
		let tx0 = (-1.0 - o.x) * inv_dx;
		let tx1 = (1.0 - o.x) * inv_dx;
		t_min = max(t_min, min(tx0, tx1));
		t_max = min(t_max, max(tx0, tx1));
	}
	if (abs(d.y) < 1e-8) {
		if (abs(o.y) > 1.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	} else {
		let inv_dy = 1.0 / d.y;
		let ty0 = (-1.0 - o.y) * inv_dy;
		let ty1 = (1.0 - o.y) * inv_dy;
		t_min = max(t_min, min(ty0, ty1));
		t_max = min(t_max, max(ty0, ty1));
	}
	if (abs(d.z) < 1e-8) {
		if (abs(o.z) > 1.0) {
			return vec3<f32>(0.0, 0.0, 0.0);
		}
	} else {
		let inv_dz = 1.0 / d.z;
		let tz0 = (-1.0 - o.z) * inv_dz;
		let tz1 = (1.0 - o.z) * inv_dz;
		t_min = max(t_min, min(tz0, tz1));
		t_max = min(t_max, max(tz0, tz1));
	}
	if (!(t_max > t_min)) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	return vec3<f32>(t_min, t_max, 1.0);
}

fn fvd_sample_shadow_segment(ro: vec3<f32>, rd: vec3<f32>, t0: f32, t1: f32) -> f32 {
	let n_f = fv_scene.viewport_inv.z;
	let strength = clamp(fv_scene.ambient.w, 0.0, 1.0);
	if (n_f < 0.5 || strength <= 0.0) {
		return 1.0;
	}
	let count = i32(n_f + 0.5);
	let inv_n = 1.0 / f32(count);
	let bias = fv_scene.viewport_inv.w;
	var sum: f32 = 0.0;
	for (var i: i32 = 0; i < 8; i = i + 1) {
		if (i >= count) {
			break;
		}
		let frac = (f32(i) + 0.5) * inv_n;
		let p = ro + rd * mix(t0, t1, frac);
		let lc = fv_scene.shadow_view_proj * vec4<f32>(p, 1.0);
		if (abs(lc.w) < 1e-8) {
			sum = sum + 1.0;
			continue;
		}
		let ndc = lc.xyz / lc.w;
		let suv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
		if (suv.x < 0.0 || suv.x > 1.0 || suv.y < 0.0 || suv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
			sum = sum + 1.0;
			continue;
		}
		let ref_d = clamp(ndc.z - bias, 0.0, 1.0);
		let vis = textureSampleCompareLevel(fv_shadow_map, fv_shadow_samp, suv, ref_d);
		sum = sum + mix(1.0, vis, strength);
	}
	return sum * inv_n;
}

fn fvd_eval_ramp(temp: f32) -> vec3<f32> {
	let count_f = fvd.fire_params.z;
	if (count_f < 1.5) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let ignition = fvd.fire_params.x;
	if (temp <= ignition) {
		return vec3<f32>(0.0, 0.0, 0.0);
	}
	let span = max(1.0 - ignition, 0.25);
	let u = clamp((temp - ignition) / span, 0.0, 1.0);
	let max_idx = i32(count_f + 0.5) - 1;
	let scaled = u * f32(max_idx);
	let idx = min(i32(scaled), max_idx - 1);
	let frac = clamp(scaled - f32(idx), 0.0, 1.0);
	let c0 = fvd.ramp[idx].xyz;
	let c1 = fvd.ramp[idx + 1].xyz;
	return mix(c0, c1, frac) * fvd.fire_params.y;
}

fn fvd_eval_volume(clip_xy: vec2<f32>) -> vec4<f32> {
	// Returns premultiplied linear RGB and alpha (1 - transmittance).
	let density_scale = max(fvd.color_density.w, 0.0);
	let has_fire = fvd.fire_params.z >= 1.5;
	if (density_scale <= 0.0 && !has_fire) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let uv = clip_xy * fv_scene.viewport_inv.xy;
	let ndc_xy = vec2<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0);
	let is_rev = fv_scene.dir_color.w > 0.5;
	let p_near_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, select(0.0, 1.0, is_rev), 1.0);
	let p_far_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, select(1.0, 0.5, is_rev), 1.0);
	if (abs(p_near_h.w) < 1e-8 || abs(p_far_h.w) < 1e-8) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let ro_world = p_near_h.xyz / p_near_h.w;
	let p_far = p_far_h.xyz / p_far_h.w;
	let ray_vec = p_far - ro_world;
	let ray_len = length(ray_vec);
	if (ray_len <= 1e-8) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let rd_world = ray_vec / ray_len;

	var t_scene: f32 = 1e30;
	if (fv_depth_mode.flags.x > 0.5) {
		let d_sample = textureSampleLevel(fv_depth_tex, fv_depth_samp, uv, 0);
		if (select(d_sample < 0.99999, d_sample > 1e-7, is_rev)) {
			let p_scene_h = fv_scene.inv_view_proj * vec4<f32>(ndc_xy, d_sample, 1.0);
			if (abs(p_scene_h.w) >= 1e-8) {
				let p_scene = p_scene_h.xyz / p_scene_h.w;
				t_scene = max(dot(p_scene - ro_world, rd_world), 0.0);
			}
		}
	}

	let o = (fvd.inv_model * vec4<f32>(ro_world, 1.0)).xyz * 2.0;
	let d = (fvd.inv_model * vec4<f32>(rd_world, 0.0)).xyz * 2.0;
	let hit = fvd_intersect_box(o, d);
	if (hit.z < 0.5) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	let t0 = max(hit.x, 0.0);
	let t1 = min(hit.y, t_scene);
	if (t1 <= t0) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}

	let ambient_rgb = fv_scene.ambient.xyz;
	let has_dir = fv_scene.dir_to_light.w > 0.5;
	var dir_lit_base = vec3<f32>(0.0, 0.0, 0.0);
	if (has_dir) {
		let cos_theta = dot(rd_world, fv_scene.dir_to_light.xyz);
		let phase = fvd_phase_hg(cos_theta, fvd.emission_params.w);
		let shadow_vis = fvd_sample_shadow_segment(ro_world, rd_world, t0, t1);
		dir_lit_base = fv_scene.dir_color.xyz * (phase * shadow_vis);
	}

	let steps: i32 = 48;
	let ds = (t1 - t0) / 48.0;
	var accum = vec3<f32>(0.0, 0.0, 0.0);
	var transmittance: f32 = 1.0;

	for (var i: i32 = 0; i < steps; i = i + 1) {
		if (transmittance < 0.005) {
			break;
		}
		let t = t0 + (f32(i) + 0.5) * ds;
		let q = o + d * t;
		let uvw = q * 0.5 + vec3<f32>(0.5, 0.5, 0.5);
		let sample = textureSampleLevel(fvd_tex, fvd_samp, uvw, 0.0);
		let raw_d = max(sample.x, 0.0);
		let temp = max(sample.y, 0.0);
		let light_t = clamp(sample.z, 0.0, 1.0);

		let step_tau = clamp(density_scale * raw_d * ds, 0.0, 80.0);
		let step_trans = clamp(fvd_exp(-step_tau), 0.0, 1.0);
		let step_alpha = 1.0 - step_trans;

		var light_rgb = ambient_rgb;
		if (has_dir) {
			light_rgb = light_rgb + dir_lit_base * light_t;
		}
		var step_rad = (fvd.color_density.xyz * light_rgb + fvd.emission_params.xyz) * step_alpha;
		if (has_fire) {
			let fire_rgb = fvd_eval_ramp(temp);
			var slab: f32 = 1.0;
			if (step_tau >= 1e-4) {
				slab = step_alpha / step_tau;
			}
			step_rad = step_rad + fire_rgb * (ds * slab);
		}
		accum = accum + step_rad * transmittance;
		transmittance = transmittance * step_trans;
	}

	let alpha = clamp(1.0 - transmittance, 0.0, 1.0);
	return vec4<f32>(accum, alpha);
}
`

// FogVolumeDensityWGSL is the fixed-step 3D density-texture ray-march shader variant used by FogVolumePass
// when a FogVolume carries a DensityVolume. It outputs premultiplied linear HDR RGB and alpha.
const FogVolumeDensityWGSL = fogVolumeDensityCoreWGSL + `
@fragment
fn fs_fog_volume_density(in: FogVolVertexOut) -> @location(0) vec4<f32> {
	return fvd_eval_volume(in.clip.xy);
}
`

const fogVolumeDensitySRGBWGSL = fogVolumeDensityCoreWGSL + linearToSRGBWGSL + `
@fragment
fn fs_fog_volume_density(in: FogVolVertexOut) -> @location(0) vec4<f32> {
	let r = fvd_eval_volume(in.clip.xy);
	if (r.a > 1e-5) {
		return vec4<f32>(linear_to_srgb(r.rgb / r.a) * r.a, r.a);
	}
	return vec4<f32>(linear_to_srgb(r.rgb), 0.0);
}
`

func encodeFogVolumeDensityUniform(dst []byte, model, invModel math3d.Mat4, v FogVolume) {
	fogPutMat4(dst[0:64], model)
	fogPutMat4(dst[64:128], invModel)
	fogPutVec4(dst[128:144], [4]float32{v.Color[0], v.Color[1], v.Color[2], v.Density})
	fogPutVec4(dst[144:160], [4]float32{v.Emission[0], v.Emission[1], v.Emission[2], v.Anisotropy})
	var ignition, intensity, rampCount float32
	if v.DensityVolume != nil && v.DensityVolume.Fire != nil && len(v.DensityVolume.Fire.EmissionRamp) >= 2 {
		f := v.DensityVolume.Fire
		ignition = f.Ignition
		intensity = f.effectiveIntensity()
		n := len(f.EmissionRamp)
		if n > MaxFogVolumeEmissionStops {
			n = MaxFogVolumeEmissionStops
		}
		rampCount = float32(n)
		for i := range MaxFogVolumeEmissionStops {
			var c [3]float32
			if i < n {
				c = f.EmissionRamp[i]
			} else {
				c = f.EmissionRamp[n-1]
			}
			fogPutVec4(dst[176+i*16:192+i*16], [4]float32{c[0], c[1], c[2], 0})
		}
	} else {
		for i := range MaxFogVolumeEmissionStops {
			fogPutVec4(dst[176+i*16:192+i*16], [4]float32{})
		}
	}
	fogPutVec4(dst[160:176], [4]float32{ignition, intensity, rampCount, float32(FogVolumeDensitySteps)})
}
