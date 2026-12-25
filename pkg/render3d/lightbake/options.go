package lightbake

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// AtlasFormat selects the image format written for baked lightmap atlases.
type AtlasFormat string

const (
	// AtlasRGBM encodes HDR irradiance into standard 8-bit PNG files using render3d.LightmapRGBM.
	AtlasRGBM AtlasFormat = "rgbm"
	// AtlasHDR encodes linear HDR irradiance into Radiance RGBE (.hdr) files.
	AtlasHDR AtlasFormat = "hdr"
)

// DenoiseMode selects the post-trace noise filter applied before texel dilation.
type DenoiseMode string

const (
	// DenoiseATrous applies an edge-stopping à-trous wavelet filter guided by chart ID, normal, and world position.
	DenoiseATrous DenoiseMode = "atrous"
	// DenoiseBilateral applies a single-scale edge-stopping bilateral filter guided by chart ID, normal, and world position.
	DenoiseBilateral DenoiseMode = "bilateral"
	// DenoiseNone skips denoising and writes raw path-traced irradiance.
	DenoiseNone DenoiseMode = "none"
)

// Options configures lightmap UV2 unwrapping, path tracing, post-processing, and light probe baking.
type Options struct {
	// Resolution is the width and height in texels of each baked lightmap atlas (default 512).
	Resolution int
	// TexelsPerUnit sets the baseline lightmap texel density per world unit, multiplied by each object's texelScale (default 8).
	TexelsPerUnit float32
	// Padding is the minimum empty texel gutter preserved between UV2 charts and atlas borders (default 2).
	Padding int
	// Samples is the number of Monte Carlo path-tracing samples per covered texel (default 64).
	Samples int
	// Bounces is the number of indirect light bounces (N >= 1; default 2). Set DirectOnly to skip indirect bounces.
	Bounces int
	// DirectOnly skips indirect bounces when true, baking direct static light only.
	DirectOnly bool
	// AORadius is the ray distance for optional extra ambient occlusion darkening; 0 disables extra AO modulation.
	AORadius float32
	// AOStrength blends extra ambient occlusion into indirect lighting in [0, 1].
	AOStrength float32
	// AOSamples is the number of hemisphere AO rays per texel when AORadius > 0 and AOStrength > 0 (default 16).
	AOSamples int
	// Directional bakes companion L1 SH dominant-direction PNG atlases alongside irradiance atlases.
	Directional bool
	// ShadowmaskSamples sets the number of shadow rays per covered texel for soft directional (Angle > 0) or area mixed lights when baking shadowmask atlases; 0 defaults to min(Samples, 16). Sharp punctual mixed lights always trace 1 exact shadow ray.
	ShadowmaskSamples int
	// Format selects AtlasRGBM (default, .png) or AtlasHDR (.hdr).
	Format AtlasFormat
	// RGBMMaxRange sets the HDR peak scale for AtlasRGBM (default render3d.DefaultRGBMMaxRange = 8).
	RGBMMaxRange float32
	// Denoise selects DenoiseATrous (default), DenoiseBilateral, or DenoiseNone.
	Denoise DenoiseMode
	// DenoiseIterations sets the number of à-trous wavelet passes (default 3).
	DenoiseIterations int
	// Dilation sets the number of 8-neighbor texel dilation passes across chart seams (default 4).
	Dilation int
	// Seed is the deterministic per-texel RNG seed (default 1).
	Seed uint64
	// Workers sets the parallel worker goroutine count; <= 0 uses runtime.GOMAXPROCS(0).
	Workers int
	// ForceUnwrap regenerates UV2 charts even for meshes that already carry TEXCOORD_1.
	ForceUnwrap bool
	// IgnoreCulling traces single-sided materials from both sides: their back faces block, reflect and emit light, although the rasterizer culls them. Lightmap texels still cover front faces only, and tetrahedral probes still count the back faces as the inside of a wall.
	//
	// A BVH passed to BakeLightProbeGrid or BakeTetrahedralProbes must come from a bake with the same setting.
	IgnoreCulling bool
	// GenerateProbeGrid bakes a LightProbeGrid covering static scene bounds for dynamic objects when true (default true in DefaultOptions).
	GenerateProbeGrid bool
	// ProbeCounts sets the [nx, ny, nz] lattice dimensions of an auto-generated LightProbeGrid (default [4, 2, 4]).
	ProbeCounts [3]int
	// ProbeSamples sets the number of rays integrated per light probe (default 128).
	ProbeSamples int
	// SidecarPath overrides the default output path (<scene>.lightmaps.yaml) for BakeScene.
	SidecarPath string
	// GPUDevice optionally enables hardware/software gpu.RayQuery (BLAS/TLAS + WGSL compute shader)
	// tracing in Bake, BakeLightProbeGrid, and BakeTetrahedralProbes when GPUDevice.SupportsRayQuery()
	// and GPUDevice.SupportsCompute() are true; transparently falls back to CPU otherwise.
	GPUDevice *gpu.Device
	// GPUWaiter optionally pumps asynchronous GPU readbacks for GPUDevice (for example *gpu.SoftwareRenderer
	// or *gpu.HardwareRenderer); nil calls GPUDevice.WaitIdle().
	GPUWaiter GPUWaiter
	// Hardware optionally supplies a headless gpu.HardwareRenderer whose Device, WaitIdle, and LastError are used
	// for RayQuery baking when GPUDevice is nil.
	Hardware *gpu.HardwareRenderer
}

// GPUWaiter is implemented by headless NSGo GPU renderers (*gpu.SoftwareRenderer, *gpu.HardwareRenderer)
// and *gpu.Device to flush pending GPU work and deliver readback callbacks.
type GPUWaiter interface {
	WaitIdle()
}

// DefaultOptions returns balanced defaults for baking a scene's lightmaps and probes.
func DefaultOptions() Options {
	return Options{
		Resolution:        512,
		TexelsPerUnit:     8,
		Padding:           2,
		Samples:           64,
		Bounces:           2,
		AOSamples:         16,
		Format:            AtlasRGBM,
		RGBMMaxRange:      render3d.DefaultRGBMMaxRange,
		Denoise:           DenoiseATrous,
		DenoiseIterations: 3,
		Dilation:          4,
		Seed:              1,
		GenerateProbeGrid: true,
		ProbeCounts:       [3]int{4, 2, 4},
		ProbeSamples:      128,
	}
}

const (
	maxBakeResolution        = 4096
	maxBakeTexelsPerUnit     = 4096
	maxBakeSamples           = 65536
	maxBakeBounces           = 16
	maxBakeAOSamples         = 4096
	maxBakeRGBMMaxRange      = 65536
	maxBakeDenoiseIterations = 8
	maxBakeDilation          = 64
	maxProbeAxisCount        = 128
	maxTotalProbes           = 65536
	maxProbeSamples          = 16384
)

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func validProjectPath(p string) bool {
	return p != "" && p != "." && fs.ValidPath(p) && !strings.ContainsRune(p, '\\')
}

func validateProbeCounts(counts [3]int) error {
	if counts[0] < 1 || counts[1] < 1 || counts[2] < 1 ||
		counts[0] > maxProbeAxisCount || counts[1] > maxProbeAxisCount || counts[2] > maxProbeAxisCount {
		return fmt.Errorf("lightbake: probeCounts %v must each be in [1, %d]", counts, maxProbeAxisCount)
	}
	total := int64(counts[0]) * int64(counts[1]) * int64(counts[2])
	if total <= 0 || total > maxTotalProbes {
		return fmt.Errorf("lightbake: probeCounts %v exceeds maximum %d probes", counts, maxTotalProbes)
	}
	return nil
}

func (o Options) normalized() (Options, error) {
	if o.Resolution == 0 {
		o.Resolution = 512
	}
	if o.Resolution < 8 || o.Resolution > maxBakeResolution {
		return o, fmt.Errorf("lightbake: resolution %d must be in [8, %d]", o.Resolution, maxBakeResolution)
	}
	if !isFinite32(o.TexelsPerUnit) || o.TexelsPerUnit < 0 || o.TexelsPerUnit > maxBakeTexelsPerUnit {
		return o, fmt.Errorf("lightbake: texelsPerUnit %v must be finite and in (0, %d]", o.TexelsPerUnit, maxBakeTexelsPerUnit)
	}
	if o.TexelsPerUnit == 0 {
		o.TexelsPerUnit = 8
	}
	if o.Padding < 0 {
		return o, fmt.Errorf("lightbake: padding %d must be non-negative", o.Padding)
	}
	if o.Padding == 0 {
		o.Padding = 2
	}
	if o.Padding*2 >= o.Resolution {
		return o, fmt.Errorf("lightbake: padding %d is too large for resolution %d", o.Padding, o.Resolution)
	}
	if o.Samples == 0 {
		o.Samples = 64
	}
	if o.Samples < 1 || o.Samples > maxBakeSamples {
		return o, fmt.Errorf("lightbake: samples %d must be in [1, %d]", o.Samples, maxBakeSamples)
	}
	if o.ShadowmaskSamples < 0 || o.ShadowmaskSamples > maxBakeSamples {
		return o, fmt.Errorf("lightbake: shadowmaskSamples %d must be in [0, %d]", o.ShadowmaskSamples, maxBakeSamples)
	}
	if !o.DirectOnly && o.Bounces == 0 {
		o.Bounces = 2
	}
	if o.Bounces < 0 || o.Bounces > maxBakeBounces {
		return o, fmt.Errorf("lightbake: bounces %d must be in [0, %d]", o.Bounces, maxBakeBounces)
	}
	if o.DirectOnly {
		o.Bounces = 0
	}
	if !isFinite32(o.AORadius) || o.AORadius < 0 || !isFinite32(o.AOStrength) || o.AOStrength < 0 || o.AOStrength > 1 {
		return o, fmt.Errorf("lightbake: invalid AO settings radius=%v strength=%v", o.AORadius, o.AOStrength)
	}
	if o.AOSamples == 0 {
		o.AOSamples = 16
	}
	if o.AOSamples < 1 || o.AOSamples > maxBakeAOSamples {
		return o, fmt.Errorf("lightbake: aoSamples %d must be in [1, %d]", o.AOSamples, maxBakeAOSamples)
	}
	if o.Format == "" {
		o.Format = AtlasRGBM
	}
	if o.Format != AtlasRGBM && o.Format != AtlasHDR {
		return o, fmt.Errorf("lightbake: unknown atlas format %q (want rgbm or hdr)", o.Format)
	}
	if !isFinite32(o.RGBMMaxRange) || o.RGBMMaxRange < 0 || o.RGBMMaxRange > maxBakeRGBMMaxRange {
		return o, fmt.Errorf("lightbake: rgbmMaxRange %v must be finite and in (0, %d]", o.RGBMMaxRange, maxBakeRGBMMaxRange)
	}
	if o.RGBMMaxRange == 0 {
		o.RGBMMaxRange = render3d.DefaultRGBMMaxRange
	}
	if o.Denoise == "" {
		o.Denoise = DenoiseATrous
	}
	if o.Denoise != DenoiseATrous && o.Denoise != DenoiseBilateral && o.Denoise != DenoiseNone {
		return o, fmt.Errorf("lightbake: unknown denoise mode %q (want atrous, bilateral, or none)", o.Denoise)
	}
	if o.DenoiseIterations == 0 {
		o.DenoiseIterations = 3
	}
	if o.DenoiseIterations < 1 || o.DenoiseIterations > maxBakeDenoiseIterations {
		return o, fmt.Errorf("lightbake: denoiseIterations %d must be in [1, %d]", o.DenoiseIterations, maxBakeDenoiseIterations)
	}
	if o.Dilation < 0 || o.Dilation > maxBakeDilation {
		return o, fmt.Errorf("lightbake: dilation %d must be in [0, %d]", o.Dilation, maxBakeDilation)
	}
	if o.Seed == 0 {
		o.Seed = 1
	}
	if o.Workers <= 0 {
		o.Workers = max(1, runtime.GOMAXPROCS(0))
	}
	if o.ProbeCounts == ([3]int{}) {
		o.ProbeCounts = [3]int{4, 2, 4}
	}
	if err := validateProbeCounts(o.ProbeCounts); err != nil {
		return o, err
	}
	if o.ProbeSamples == 0 {
		o.ProbeSamples = 128
	}
	if o.ProbeSamples < 1 || o.ProbeSamples > maxProbeSamples {
		return o, fmt.Errorf("lightbake: probeSamples %d must be in [1, %d]", o.ProbeSamples, maxProbeSamples)
	}
	return o, nil
}

// Stats summarizes the work performed by one lightmap bake.
type Stats struct {
	Atlases         int
	Objects         int
	StaticTriangles int
	CoveredTexels   int
	Probes          int
	// Device names the tracing backend that ran the bake ("gpu-rayquery" or "cpu").
	Device string
	// FallbackReason explains why a bake that supplied GPUDevice or Hardware ran on the CPU instead, or is empty when it ran on GPU or no GPU device was requested.
	FallbackReason string
}

// BakeResult holds the encoded files and metadata produced by [BakeScene].
type BakeResult struct {
	// SidecarPath is the slash-separated project path of the written *.lightmaps.yaml sidecar.
	SidecarPath string
	// Sidecar is the validated sidecar document.
	Sidecar *render3d.LightmapSidecarDoc
	// ProbeGrid is the baked light probe grid for dynamic objects, or nil if none was baked.
	ProbeGrid *render3d.LightProbeGrid
	// Files maps every output project-relative slash path (sidecar YAML, atlas PNG/HDR, optional directional PNG, optional shadowmask PNG, optional UV2 .bin, optional .probes.yaml) to its deterministic byte contents.
	Files map[string][]byte
	// Stats reports counts of baked atlases, objects, triangles, texels, and probes.
	Stats Stats
}

// WriteToRoot atomically writes every file in r.Files inside root in sorted path order.
func (r *BakeResult) WriteToRoot(root *os.Root) error {
	if r == nil || root == nil {
		return errors.New("lightbake: nil BakeResult or os.Root")
	}
	paths := make([]string, 0, len(r.Files))
	for p := range r.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, rel := range paths {
		if err := writeRootFileAtomic(root, rel, r.Files[rel], 0o644); err != nil {
			return fmt.Errorf("lightbake: write %s: %w", rel, err)
		}
	}
	return nil
}

func writeRootFileAtomic(root *os.Root, rel string, data []byte, perm os.FileMode) (err error) {
	if !validProjectPath(rel) {
		return fmt.Errorf("invalid project path %q", rel)
	}
	dir := path.Dir(rel)
	if dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmpRel := path.Join(dir, "."+path.Base(rel)+".tmp-"+hex.EncodeToString(suffix[:]))
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Remove(tmpRel))
		}
	}()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return errors.Join(werr, cerr)
	}
	return root.Rename(tmpRel, rel)
}
