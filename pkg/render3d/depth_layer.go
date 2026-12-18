package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// MaxDepthLayer is the maximum magnitude of a per-material coplanar depth layer offset accepted by [Material.Validate], [UnlitMaterial.Validate], and [StaticPaletteSlot.Validate], and clamped by [ClampDepthLayer] and [ApplyDepthLayer].
const MaxDepthLayer float32 = 16

const (
	// defaultDepthLayerTargetNDC is the nominal [0, 1] NDC depth step per unit layer (~67 ULPs in Depth24Plus and Depth32Float).
	defaultDepthLayerTargetNDC float32 = 4.0e-6
	// defaultDepthLayerMinNDC is the minimum [0, 1] NDC depth step per unit layer at extreme distance (~8.4 ULPs in Depth24Plus and Depth32Float) so distant coplanar facades remain separated even after homogeneous clip.z / clip.w division.
	defaultDepthLayerMinNDC float32 = 5.0e-7
	// defaultDepthLayerMaxWorld caps the equivalent world-space depth shift per unit layer (0.01 world units, i.e. 1 cm on meter-scale scenes) so close-up cameras do not pull layered overlays through nearby foreground geometry.
	defaultDepthLayerMaxWorld float32 = 0.01
)

// DepthCompare returns the primary depth comparison function for [0, 1] forward-Z
// ([gpu.CompareLess]) or reversed-Z ([gpu.CompareGreater]).
func DepthCompare(reversedZ bool) gpu.CompareFunc {
	if reversedZ {
		return gpu.CompareGreater
	}
	return gpu.CompareLess
}

// DepthCompareEqual returns the less/greater-or-equal depth comparison function
// for [0, 1] forward-Z ([gpu.CompareLessEqual]) or reversed-Z ([gpu.CompareGreaterEqual]).
func DepthCompareEqual(reversedZ bool) gpu.CompareFunc {
	if reversedZ {
		return gpu.CompareGreaterEqual
	}
	return gpu.CompareLessEqual
}

// ClearDepth returns the far-plane clear depth value for [0, 1] forward-Z (1.0)
// or reversed-Z (0.0).
func ClearDepth(reversedZ bool) float32 {
	if reversedZ {
		return 0
	}
	return 1
}

// DepthStencilState returns a standard depth-test state for the given format, depthWrite,
// and reversedZ mode ([DepthCompare]), or nil when format is [gpu.FormatUndefined].
func DepthStencilState(format gpu.TextureFormat, depthWrite, reversedZ bool) *gpu.DepthStencilState {
	if format == gpu.FormatUndefined {
		return nil
	}
	return &gpu.DepthStencilState{
		Format:       format,
		DepthWrite:   depthWrite,
		DepthCompare: DepthCompare(reversedZ),
	}
}

// DepthStencilEqualState returns a less/greater-or-equal depth-test state for the given format,
// depthWrite, and reversedZ mode ([DepthCompareEqual]), or nil when format is [gpu.FormatUndefined].
func DepthStencilEqualState(format gpu.TextureFormat, depthWrite, reversedZ bool) *gpu.DepthStencilState {
	if format == gpu.FormatUndefined {
		return nil
	}
	return &gpu.DepthStencilState{
		Format:       format,
		DepthWrite:   depthWrite,
		DepthCompare: DepthCompareEqual(reversedZ),
	}
}

// DepthHelpersWGSL provides zero-binding WGSL depth-buffer helpers that automatically adapt
// to both forward-Z [0, 1] and reversed-Z [1, 0] (including infinite far planes and orthographic
// projections) directly from `proj: mat4x4<f32>`.
const DepthHelpersWGSL = `fn is_reversed_z_proj(proj: mat4x4<f32>) -> bool {
	return select(proj[2][2] > 0.0, proj[3][2] > 0.0, abs(proj[2][3]) > 0.5);
}

fn far_plane_ndc_z(proj: mat4x4<f32>) -> f32 {
	return select(1.0, 0.0, is_reversed_z_proj(proj));
}

fn is_sky_depth(d: f32, proj: mat4x4<f32>) -> bool {
	return select(d >= 0.9999, d <= 1e-7, is_reversed_z_proj(proj));
}

fn depth_occludes(ray_ndc_z: f32, scene_d: f32, proj: mat4x4<f32>) -> bool {
	return select(scene_d < 0.9999 && ray_ndc_z >= scene_d, scene_d > 1e-7 && ray_ndc_z <= scene_d, is_reversed_z_proj(proj));
}

fn linear_view_depth(d: f32, proj: mat4x4<f32>) -> f32 {
	if (abs(proj[2][3]) > 0.5) {
		let denom = d + proj[2][2];
		let safe_denom = select(min(denom, -1e-6), max(denom, 1e-6), proj[3][2] > 0.0);
		return proj[3][2] / safe_denom;
	}
	let safe_a = select(min(proj[2][2], -1e-6), max(proj[2][2], 1e-6), proj[2][2] > 0.0);
	return (proj[3][2] - d) / safe_a;
}
`

// DepthLayerWGSL declares `apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32>`, matching CPU [ApplyDepthLayer] for both forward [0, 1] and reversed [1, 0] clip-space projections ([math3d.Perspective], [math3d.PerspectiveReversedZO], [math3d.PerspectiveOffCenter], [math3d.PerspectiveOffCenterReversedZO], [math3d.Ortho], and [math3d.OrthoReversedZO]). Positive layers pull coplanar overlays (decals, road markings, window mullions, architectural cladding) slightly toward the camera in clip.z without altering clip.xy or depending on vertex normal orientation; negative layers push backing surfaces slightly away; layer 0, clip.w <= 0, or a vertex outside [0, clip.w] in depth returns clip unchanged so near- and far-plane clipping are preserved.
const DepthLayerWGSL = `fn apply_depth_layer(clip: vec4<f32>, proj: mat4x4<f32>, layer: f32) -> vec4<f32> {
	if (layer == 0.0 || clip.w <= 0.0 || clip.z < 0.0 || clip.z > clip.w) {
		return clip;
	}
	let clamped = clamp(layer, -16.0, 16.0);
	var dir = -1.0;
	var dz_dd = abs(proj[2][2]);
	if (abs(proj[2][3]) > 0.5) {
		dz_dd = abs(proj[3][2]) / max(clip.w * clip.w, 1e-6);
		if (proj[3][2] > 0.0) {
			dir = 1.0;
		}
	} else if (proj[2][2] > 0.0) {
		dir = 1.0;
	}
	let min_step = select(5.0e-7, max(2.0e-6 * (clip.z / clip.w), 1.0e-9), dir > 0.0);
	let step = min(4.0e-6, max(0.01 * dz_dd, min_step));
	var out = clip;
	out.z = clamp(clip.z + dir * clamped * step * clip.w, 0.0, clip.w);
	return out;
}
`

// ClampDepthLayer normalizes non-finite or signed-zero layer values to +0 and clamps finite values into [-MaxDepthLayer, MaxDepthLayer].
func ClampDepthLayer(layer float32) float32 {
	if !finite(layer) || layer == 0 {
		return 0
	}
	if layer < -MaxDepthLayer {
		return -MaxDepthLayer
	}
	if layer > MaxDepthLayer {
		return MaxDepthLayer
	}
	return layer
}

// ApplyDepthLayer applies a screen-invariant [0, 1] clip-space depth bias for layer using the camera's projection matrix proj, matching WGSL `apply_depth_layer` in [DepthLayerWGSL]. Clip X, Y, and W are preserved so screen-space raster positions never shift or crack at corners; layer 0, clip.W <= 0, or a vertex outside the depth range (clip.Z < 0 in front of the near plane or clip.Z > clip.W past the far plane) returns clip unchanged so near- and far-plane clipping behave exactly as for unlayered geometry.
func ApplyDepthLayer(clip math3d.Vec4, proj math3d.Mat4, layer float32) math3d.Vec4 {
	clamped := ClampDepthLayer(layer)
	if clamped == 0 || !finite(clip.W) || clip.W <= 0 || !finite(clip.Z) || clip.Z < 0 || clip.Z > clip.W {
		return clip
	}
	dir := float32(-1.0)
	dzDD := float32(math.Abs(float64(proj[10])))
	if float32(math.Abs(float64(proj[11]))) > 0.5 {
		denom := max(clip.W*clip.W, 1e-6)
		dzDD = float32(math.Abs(float64(proj[14]))) / denom
		if proj[14] > 0 {
			dir = 1.0
		}
	} else if proj[10] > 0 {
		dir = 1.0
	}
	minStep := defaultDepthLayerMinNDC
	if dir > 0 {
		minStep = max(2.0e-6*(clip.Z/clip.W), 1.0e-9)
	}
	step := min(defaultDepthLayerTargetNDC, max(defaultDepthLayerMaxWorld*dzDD, minStep))
	clip.Z = min(max(clip.Z+dir*clamped*step*clip.W, 0), clip.W)
	return clip
}
