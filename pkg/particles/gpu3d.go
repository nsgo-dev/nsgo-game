package particles

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Interleaved vertex and per-instance layouts for instanced 3D particle drawing on [gpu.View].
//
// Slot 0 holds the shared 4-vertex unit quad ([StepVertex]); slot 1 holds one 40-byte instance per live particle ([StepInstance]) written by [Emitter3D.AppendInstances],
// or one 56-byte flipbook instance written by [Emitter3D.AppendFlipbookInstances].
const (
	// ParticleQuadVertexStride is the byte size of one unit-quad vertex: corner (float32x2) + UV (float32x2).
	ParticleQuadVertexStride = 16
	// ParticleQuadCornerOffset is the byte offset of the float32x2 corner in [-0.5, 0.5]².
	ParticleQuadCornerOffset = 0
	// ParticleQuadUVOffset is the byte offset of the float32x2 texture coordinate in [0, 1]².
	ParticleQuadUVOffset = 8

	// ParticleInstanceStride is the byte size of one packed 3D particle instance: center (12), right (12), up (12), RGBA8 color (4).
	ParticleInstanceStride = 40
	// ParticleInstanceCenterOffset is the byte offset of the float32x3 world-space quad center.
	ParticleInstanceCenterOffset = 0
	// ParticleInstanceRightOffset is the byte offset of the float32x3 world-space quad right vector (scaled by width).
	ParticleInstanceRightOffset = 12
	// ParticleInstanceUpOffset is the byte offset of the float32x3 world-space quad up vector (scaled by height).
	ParticleInstanceUpOffset = 24
	// ParticleInstanceColorOffset is the byte offset of the unorm8x4 RGBA particle color.
	ParticleInstanceColorOffset = 36
	// ParticleHDRInstanceStride is the byte size of one packed HDR 3D particle instance: the 40-byte [ParticleInstanceStride] record followed by float32 intensity (4B).
	ParticleHDRInstanceStride = 44
	// ParticleInstanceIntensityOffset is the byte offset of the float32 intensity in [ParticleHDRInstanceStride].
	ParticleInstanceIntensityOffset = 40

	// ParticleFlipbookInstanceStride is the byte size of one packed flipbook particle instance:
	// the 40-byte [ParticleInstanceStride] record followed by uvRect (float32x4: uOffset, vOffset, uScale, vScale).
	ParticleFlipbookInstanceStride = 56
	// ParticleFlipbookUVRectOffset is the byte offset of the float32x4 flipbook UV sub-rect.
	ParticleFlipbookUVRectOffset = 40
	// ParticleFlipbookHDRInstanceStride is the byte size of one packed HDR flipbook particle instance: the 56-byte [ParticleFlipbookInstanceStride] record followed by float32 intensity (4B).
	ParticleFlipbookHDRInstanceStride = 60
	// ParticleFlipbookIntensityOffset is the byte offset of the float32 intensity in [ParticleFlipbookHDRInstanceStride].
	ParticleFlipbookIntensityOffset = 56

	// ParticleMeshVertexStride is the byte size of one interleaved mesh vertex matching render3d.MeshVertexStride:
	// position (12), normal (12), UV (8).
	ParticleMeshVertexStride = 32
	// ParticleMeshInstanceStride is the byte size of one mesh particle instance matching render3d.InstanceStride:
	// column-major Mat4 model (64), RGBA8 color (4), custom vec4 (16).
	ParticleMeshInstanceStride = 84
	// ParticleMeshHDRInstanceStride is the byte size of one HDR mesh particle instance: the 84-byte [ParticleMeshInstanceStride] record followed by float32 intensity (4B).
	ParticleMeshHDRInstanceStride = 88

	// Shader @location indices for [ParticleVertexLayouts] and [ParticleFlipbookVertexLayouts].
	ParticleCornerLocation            = 0
	ParticleUVLocation                = 1
	ParticleCenterLocation            = 2
	ParticleRightLocation             = 3
	ParticleUpLocation                = 4
	ParticleColorLocation             = 5
	ParticleFlipbookUVRectLocation    = 6
	ParticleIntensityLocation         = 6
	ParticleFlipbookIntensityLocation = 7
)

// particleColorWGSL declares the color helpers the billboard particle modules share. Instance colors arrive sRGB-encoded and sRGB textures sample as linear, so each module's particle_shade returns linear RGB with straight alpha, and particle_output writes it for the target the way render3d's billboard shader does. particle_output premultiplies after the sRGB encode, so a premultiplied particle blends in the same space as a straight-alpha one on the same target.
const particleColorWGSL = `
fn particle_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn particle_srgb_to_linear(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		particle_srgb_to_linear_ch(rgb.x),
		particle_srgb_to_linear_ch(rgb.y),
		particle_srgb_to_linear_ch(rgb.z),
	);
}

fn particle_linear_to_srgb_ch(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return 12.92 * x;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

fn particle_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		particle_linear_to_srgb_ch(rgb.x),
		particle_linear_to_srgb_ch(rgb.y),
		particle_linear_to_srgb_ch(rgb.z),
	);
}

fn particle_output(c: vec4<f32>, encode_srgb: bool, premultiply: bool) -> vec4<f32> {
	var rgb = c.rgb;
	if (encode_srgb) {
		rgb = particle_linear_to_srgb(rgb);
	}
	if (premultiply) {
		rgb = rgb * c.a;
	}
	return vec4<f32>(rgb, c.a);
}
`

// particleSolidEntriesWGSL declares the fragment entry points of the untextured billboard modules; see [ParticleWGSL].
const particleSolidEntriesWGSL = `
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), true, false);
}

@fragment
fn fs_main_linear(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), false, false);
}

@fragment
fn fs_main_premul(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), true, true);
}

@fragment
fn fs_main_premul_linear(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), false, true);
}
`

// particleTexturedEntriesWGSL declares the fragment entry points of the textured billboard modules; see [ParticleTexturedWGSL].
const particleTexturedEntriesWGSL = `
@fragment
fn fs_textured(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), true, false);
}

@fragment
fn fs_textured_linear(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), false, false);
}

@fragment
fn fs_textured_premul(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), true, true);
}

@fragment
fn fs_textured_premul_linear(in: VertexOut) -> @location(0) vec4<f32> {
	return particle_output(particle_shade(in), false, true);
}
`

// ParticleWGSL is a WGSL shader module for solid-colored instanced 3D billboard particles.
//
// Its @group(0) @binding(0) camera uniform block matches render3d.CameraWGSL (view, proj, view_proj, eye) byte for byte, so render3d.CameraBuffer binds directly to it. The instance color is sRGB-encoded with straight alpha and is shaded in linear RGB. The vertex entry point is "vs_main". The fragment entry point "fs_main" encodes its output to sRGB for a target that stores encoded values without converting (such as FormatRGBA8Unorm or FormatBGRA8Unorm), "fs_main_linear" writes linear RGB for a linear HDR target or an sRGB format, and "fs_main_premul" and "fs_main_premul_linear" do the same with RGB multiplied by alpha for [BlendPremultiplied]. [NewParticlePipeline] picks the entry point.
const ParticleWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

struct VertexIn {
	@location(0) corner: vec2<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) center: vec3<f32>,
	@location(3) right: vec3<f32>,
	@location(4) up: vec3<f32>,
	@location(5) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world_pos = in.center + in.right * in.corner.x + in.up * in.corner.y;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
	return out;
}

fn particle_shade(in: VertexOut) -> vec4<f32> {
	return vec4<f32>(particle_srgb_to_linear(in.color.rgb), in.color.a);
}
` + particleColorWGSL + particleSolidEntriesWGSL

// ParticleSoftCircleWGSL is a WGSL shader module for soft radial-falloff instanced 3D billboard particles without requiring a texture.
//
// It binds the standard camera uniform at @group(0) @binding(0) and has the entry points of [ParticleWGSL].
const ParticleSoftCircleWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

struct VertexIn {
	@location(0) corner: vec2<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) center: vec3<f32>,
	@location(3) right: vec3<f32>,
	@location(4) up: vec3<f32>,
	@location(5) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world_pos = in.center + in.right * in.corner.x + in.up * in.corner.y;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
	return out;
}

fn particle_shade(in: VertexOut) -> vec4<f32> {
	let d = in.uv * 2.0 - vec2<f32>(1.0, 1.0);
	let mask = clamp(1.0 - dot(d, d), 0.0, 1.0);
	return vec4<f32>(particle_srgb_to_linear(in.color.rgb), in.color.a * mask * mask);
}
` + particleColorWGSL + particleSolidEntriesWGSL

// ParticleTexturedWGSL is a WGSL shader module for textured instanced 3D billboard particles.
//
// It binds the standard camera uniform at @group(0) @binding(0), the particle texture at @group(1) @binding(0), and the sampler at @group(1) @binding(1). The texture's samples are taken as linear RGB, so a color texture should use an sRGB format such as FormatRGBA8UnormSRGB. The vertex entry point is "vs_main", and the fragment entry points "fs_textured", "fs_textured_linear", "fs_textured_premul" and "fs_textured_premul_linear" write the output as [ParticleWGSL]'s "fs_main" variants do.
const ParticleTexturedWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
@group(1) @binding(0) var particle_tex: texture_2d<f32>;
@group(1) @binding(1) var particle_sampler: sampler;

struct VertexIn {
	@location(0) corner: vec2<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) center: vec3<f32>,
	@location(3) right: vec3<f32>,
	@location(4) up: vec3<f32>,
	@location(5) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world_pos = in.center + in.right * in.corner.x + in.up * in.corner.y;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
	return out;
}

fn particle_shade(in: VertexOut) -> vec4<f32> {
	let texel = textureSample(particle_tex, particle_sampler, in.uv);
	return vec4<f32>(texel.rgb * particle_srgb_to_linear(in.color.rgb), texel.a * in.color.a);
}
` + particleColorWGSL + particleTexturedEntriesWGSL

// ParticleFlipbookTexturedWGSL is a WGSL shader module for textured instanced 3D billboard particles with per-instance flipbook UV sub-rectangles.
//
// It binds the standard camera uniform at @group(0) @binding(0), the particle atlas texture at @group(1) @binding(0), and the sampler at @group(1) @binding(1), and has the entry points and texture color handling of [ParticleTexturedWGSL].
const ParticleFlipbookTexturedWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
@group(1) @binding(0) var particle_tex: texture_2d<f32>;
@group(1) @binding(1) var particle_sampler: sampler;

struct VertexIn {
	@location(0) corner: vec2<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) center: vec3<f32>,
	@location(3) right: vec3<f32>,
	@location(4) up: vec3<f32>,
	@location(5) color: vec4<f32>,
	@location(6) uv_rect: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world_pos = in.center + in.right * in.corner.x + in.up * in.corner.y;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
	out.uv = in.uv_rect.xy + in.uv * in.uv_rect.zw;
	out.color = in.color;
	return out;
}

fn particle_shade(in: VertexOut) -> vec4<f32> {
	let texel = textureSample(particle_tex, particle_sampler, in.uv);
	return vec4<f32>(texel.rgb * particle_srgb_to_linear(in.color.rgb), texel.a * in.color.a);
}
` + particleColorWGSL + particleTexturedEntriesWGSL

// ParticleMeshWGSL is a WGSL shader module for instanced 3D mesh particles using [ParticleMeshVertexLayouts] (matching render3d.MeshVertexLayout + render3d.InstancedMeshLayout).
//
// It binds the standard camera uniform at @group(0) @binding(0). Entry points are "vs_main", "fs_main", and "fs_main_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	let c0 = in.model0.xyz;
	let c1 = in.model1.xyz;
	let c2 = in.model2.xyz;
	let cof0 = cross(c1, c2);
	let cof1 = cross(c2, c0);
	let cof2 = cross(c0, c1);
	var wn = cof0 * in.normal.x + cof1 * in.normal.y + cof2 * in.normal.z;
	if (dot(c0, cof0) < 0.0) {
		wn = -wn;
	}
	let nlen = length(wn);
	if (nlen > 1e-5) {
		out.normal = wn / nlen;
	} else {
		out.normal = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

fn mesh_shade(in: VertexOut) -> vec4<f32> {
	let ldir = normalize(vec3<f32>(0.4, 0.8, 0.45));
	let ndl = max(dot(normalize(in.normal), ldir), 0.0);
	let shade = 0.35 + 0.65 * ndl;
	return vec4<f32>(in.color.rgb * shade, in.color.a);
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return mesh_shade(in);
}

@fragment
fn fs_main_premul(in: VertexOut) -> @location(0) vec4<f32> {
	let c = mesh_shade(in);
	return vec4<f32>(c.rgb * c.a, c.a);
}
`

// ParticleMeshTexturedWGSL is a WGSL shader module for textured instanced 3D mesh particles (supporting per-instance flipbook UV sub-rects in @location(8)).
//
// It binds the standard camera uniform at @group(0) @binding(0), the texture at @group(1) @binding(0), and the sampler at @group(1) @binding(1). Entry points are "vs_main", "fs_textured", and "fs_textured_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshTexturedWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
@group(1) @binding(0) var particle_tex: texture_2d<f32>;
@group(1) @binding(1) var particle_sampler: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	let c0 = in.model0.xyz;
	let c1 = in.model1.xyz;
	let c2 = in.model2.xyz;
	let cof0 = cross(c1, c2);
	let cof1 = cross(c2, c0);
	let cof2 = cross(c0, c1);
	var wn = cof0 * in.normal.x + cof1 * in.normal.y + cof2 * in.normal.z;
	if (dot(c0, cof0) < 0.0) {
		wn = -wn;
	}
	let nlen = length(wn);
	if (nlen > 1e-5) {
		out.normal = wn / nlen;
	} else {
		out.normal = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

fn mesh_shade(in: VertexOut) -> vec4<f32> {
	let tex = textureSample(particle_tex, particle_sampler, in.uv);
	let ldir = normalize(vec3<f32>(0.4, 0.8, 0.45));
	let ndl = max(dot(normalize(in.normal), ldir), 0.0);
	let shade = 0.35 + 0.65 * ndl;
	return vec4<f32>(tex.rgb * in.color.rgb * shade, tex.a * in.color.a);
}

@fragment
fn fs_textured(in: VertexOut) -> @location(0) vec4<f32> {
	return mesh_shade(in);
}

@fragment
fn fs_textured_premul(in: VertexOut) -> @location(0) vec4<f32> {
	let c = mesh_shade(in);
	return vec4<f32>(c.rgb * c.a, c.a);
}
`

// ParticleMeshUnlitWGSL is an unlit WGSL shader module for untextured instanced 3D mesh particles.
// It binds the standard camera uniform at @group(0) @binding(0). Entry points are "vs_main", "fs_main", and "fs_main_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshUnlitWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}

@fragment
fn fs_main_premul(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(in.color.rgb * in.color.a, in.color.a);
}
`

// ParticleMeshUnlitTexturedWGSL is an unlit WGSL shader module for textured instanced 3D mesh particles.
// It binds the camera uniform at @group(0) @binding(0), texture at @group(1) @binding(0), and sampler at @group(1) @binding(1). Entry points are "vs_main", "fs_textured", and "fs_textured_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshUnlitTexturedWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
@group(1) @binding(0) var particle_tex: texture_2d<f32>;
@group(1) @binding(1) var particle_sampler: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

fn mesh_shade(in: VertexOut) -> vec4<f32> {
	let tex = textureSample(particle_tex, particle_sampler, in.uv);
	return vec4<f32>(tex.rgb * in.color.rgb, tex.a * in.color.a);
}

@fragment
fn fs_textured(in: VertexOut) -> @location(0) vec4<f32> {
	return mesh_shade(in);
}

@fragment
fn fs_textured_premul(in: VertexOut) -> @location(0) vec4<f32> {
	let c = mesh_shade(in);
	return vec4<f32>(c.rgb * c.a, c.a);
}
`

const particleMeshLightBlockWGSL = `struct DirectionalLightUniform {
	to_light: vec4<f32>,
	color: vec4<f32>,
}

struct PointLightUniform {
	position_range: vec4<f32>,
	color: vec4<f32>,
}

struct SpotLightUniform {
	position_range: vec4<f32>,
	direction_scale: vec4<f32>,
	color_offset: vec4<f32>,
}

struct LightRigUniform {
	ambient: vec4<f32>,
	counts: vec4<u32>,
	directional: array<DirectionalLightUniform, 4>,
	point: array<PointLightUniform, 16>,
	spot: array<SpotLightUniform, 8>,
	dir_masks: vec4<u32>,
	point_masks: array<vec4<u32>, 4>,
	spot_masks: array<vec4<u32>, 2>,
	spot_cookie_vp: array<mat4x4<f32>, 8>,
	spot_cookie_uv: array<vec4<f32>, 8>,
	point_cookie_inv_rot: array<vec4<f32>, 16>,
	point_cookie_uv: array<vec4<f32>, 16>,
	hemi_sky: vec4<f32>,
	hemi_ground: vec4<f32>,
	hemi_up: vec4<f32>,
}

@group(1) @binding(0) var<uniform> lights: LightRigUniform;

fn particle_mesh_shade(world_pos: vec3<f32>, normal_in: vec3<f32>) -> vec3<f32> {
	let nlen = length(normal_in);
	var n = vec3<f32>(0.0, 1.0, 0.0);
	if (nlen > 1e-5) {
		n = normal_in / nlen;
	}
	var lighting = lights.ambient.rgb;
	if (lights.hemi_sky.w > 0.0) {
		let up_len2 = dot(lights.hemi_up.xyz, lights.hemi_up.xyz);
		var up = vec3<f32>(0.0, 1.0, 0.0);
		if (up_len2 > 1e-12) {
			up = lights.hemi_up.xyz / sqrt(up_len2);
		}
		let ht = clamp(0.5 * dot(n, up) + 0.5, 0.0, 1.0);
		lighting = lighting + mix(lights.hemi_ground.xyz, lights.hemi_sky.xyz, ht);
	}
	let dir_count = min(lights.counts.x, 4u);
	for (var i = 0u; i < dir_count; i = i + 1u) {
		let l = lights.directional[i].to_light.xyz;
		let llen = length(l);
		if (llen > 1e-6) {
			let ndl = max(dot(n, l / llen), 0.0);
			lighting = lighting + lights.directional[i].color.rgb * ndl;
		}
	}
	let pt_count = min(lights.counts.y, 16u);
	for (var i = 0u; i < pt_count; i = i + 1u) {
		let to_l = lights.point[i].position_range.xyz - world_pos;
		let dist_sq = dot(to_l, to_l);
		let rng = lights.point[i].position_range.w;
		if (dist_sq > 1e-6 && (rng <= 0.0 || dist_sq < rng * rng)) {
			let dist = sqrt(dist_sq);
			let l = to_l / dist;
			let ndl = max(dot(n, l), 0.0);
			var atten = 1.0 / max(dist_sq, 1e-4);
			if (rng > 0.0) {
				let ratio = dist / rng;
				let r2 = ratio * ratio;
				let win = max(1.0 - r2 * r2, 0.0);
				atten = atten * win * win;
			}
			lighting = lighting + lights.point[i].color.rgb * (ndl * atten);
		}
	}
	return lighting;
}
`

// ParticleMeshLitWGSL is a WGSL shader module for instanced 3D mesh particles lit by the scene's LightRig at @group(1) @binding(0).
// It binds the camera uniform at @group(0) @binding(0) and lights at @group(1) @binding(0). Entry points are "vs_main", "fs_main", and "fs_main_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshLitWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
` + particleMeshLightBlockWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) color: vec4<f32>,
	@location(3) world_pos: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	out.world_pos = world_pos.xyz;
	let c0 = in.model0.xyz;
	let c1 = in.model1.xyz;
	let c2 = in.model2.xyz;
	let cof0 = cross(c1, c2);
	let cof1 = cross(c2, c0);
	let cof2 = cross(c0, c1);
	var wn = cof0 * in.normal.x + cof1 * in.normal.y + cof2 * in.normal.z;
	if (dot(c0, cof0) < 0.0) {
		wn = -wn;
	}
	let nlen = length(wn);
	if (nlen > 1e-5) {
		out.normal = wn / nlen;
	} else {
		out.normal = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

fn mesh_shade(in: VertexOut) -> vec4<f32> {
	let lighting = particle_mesh_shade(in.world_pos, in.normal);
	return vec4<f32>(in.color.rgb * lighting, in.color.a);
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return mesh_shade(in);
}

@fragment
fn fs_main_premul(in: VertexOut) -> @location(0) vec4<f32> {
	let c = mesh_shade(in);
	return vec4<f32>(c.rgb * c.a, c.a);
}
`

// ParticleMeshLitTexturedWGSL is a WGSL shader module for textured instanced 3D mesh particles lit by the scene's LightRig.
// It binds camera at @group(0), lights at @group(1), and base color texture/sampler at @group(2). Entry points are "vs_main", "fs_textured", and "fs_textured_premul", which multiplies RGB by alpha for [BlendPremultiplied].
const ParticleMeshLitTexturedWGSL = `struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
` + particleMeshLightBlockWGSL + `
@group(2) @binding(0) var particle_tex: texture_2d<f32>;
@group(2) @binding(1) var particle_sampler: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) color: vec4<f32>,
	@location(3) world_pos: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	out.world_pos = world_pos.xyz;
	let c0 = in.model0.xyz;
	let c1 = in.model1.xyz;
	let c2 = in.model2.xyz;
	let cof0 = cross(c1, c2);
	let cof1 = cross(c2, c0);
	let cof2 = cross(c0, c1);
	var wn = cof0 * in.normal.x + cof1 * in.normal.y + cof2 * in.normal.z;
	if (dot(c0, cof0) < 0.0) {
		wn = -wn;
	}
	let nlen = length(wn);
	if (nlen > 1e-5) {
		out.normal = wn / nlen;
	} else {
		out.normal = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
	return out;
}

fn mesh_shade(in: VertexOut) -> vec4<f32> {
	let tex = textureSample(particle_tex, particle_sampler, in.uv);
	let lighting = particle_mesh_shade(in.world_pos, in.normal);
	return vec4<f32>(tex.rgb * in.color.rgb * lighting, tex.a * in.color.a);
}

@fragment
fn fs_textured(in: VertexOut) -> @location(0) vec4<f32> {
	return mesh_shade(in);
}

@fragment
fn fs_textured_premul(in: VertexOut) -> @location(0) vec4<f32> {
	let c = mesh_shade(in);
	return vec4<f32>(c.rgb * c.a, c.a);
}
`

// ParticleVertexLayouts returns the two vertex buffer layouts (slot 0 = unit quad per-vertex, slot 1 = packed particle per-instance) expected by [ParticleWGSL], [ParticleTexturedWGSL] and [GPUParticles3D.Draw].
func ParticleVertexLayouts() []gpu.VertexBufferLayout {
	return []gpu.VertexBufferLayout{
		{
			Stride:   ParticleQuadVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x2, Offset: ParticleQuadCornerOffset, Location: ParticleCornerLocation},
				{Format: gpu.VertexFloat32x2, Offset: ParticleQuadUVOffset, Location: ParticleUVLocation},
			},
		},
		{
			Stride:   ParticleInstanceStride,
			StepMode: gpu.StepInstance,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceCenterOffset, Location: ParticleCenterLocation},
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceRightOffset, Location: ParticleRightLocation},
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceUpOffset, Location: ParticleUpLocation},
				{Format: gpu.VertexUnorm8x4, Offset: ParticleInstanceColorOffset, Location: ParticleColorLocation},
			},
		},
	}
}

// ParticleFlipbookVertexLayouts returns the two vertex buffer layouts (slot 0 = unit quad per-vertex, slot 1 = 56-byte flipbook per-instance) expected by [ParticleFlipbookTexturedWGSL] and flipbook [GPUParticles3D.Draw].
func ParticleFlipbookVertexLayouts() []gpu.VertexBufferLayout {
	return []gpu.VertexBufferLayout{
		{
			Stride:   ParticleQuadVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x2, Offset: ParticleQuadCornerOffset, Location: ParticleCornerLocation},
				{Format: gpu.VertexFloat32x2, Offset: ParticleQuadUVOffset, Location: ParticleUVLocation},
			},
		},
		{
			Stride:   ParticleFlipbookInstanceStride,
			StepMode: gpu.StepInstance,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceCenterOffset, Location: ParticleCenterLocation},
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceRightOffset, Location: ParticleRightLocation},
				{Format: gpu.VertexFloat32x3, Offset: ParticleInstanceUpOffset, Location: ParticleUpLocation},
				{Format: gpu.VertexUnorm8x4, Offset: ParticleInstanceColorOffset, Location: ParticleColorLocation},
				{Format: gpu.VertexFloat32x4, Offset: ParticleFlipbookUVRectOffset, Location: ParticleFlipbookUVRectLocation},
			},
		},
	}
}

// ParticleMeshVertexLayouts returns the two vertex buffer layouts for instanced mesh particles:
// slot 0 = 32-byte mesh vertices (matching render3d.MeshVertexLayout), slot 1 = 84-byte mesh instances (matching render3d.InstancedMeshLayout).
func ParticleMeshVertexLayouts() []gpu.VertexBufferLayout {
	return []gpu.VertexBufferLayout{
		{
			Stride:   ParticleMeshVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
				{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
				{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
			},
		},
		{
			Stride:   ParticleMeshInstanceStride,
			StepMode: gpu.StepInstance,
			Attributes: []gpu.VertexAttribute{
				{Format: gpu.VertexFloat32x4, Offset: 0, Location: 3},
				{Format: gpu.VertexFloat32x4, Offset: 16, Location: 4},
				{Format: gpu.VertexFloat32x4, Offset: 32, Location: 5},
				{Format: gpu.VertexFloat32x4, Offset: 48, Location: 6},
				{Format: gpu.VertexUnorm8x4, Offset: 64, Location: 7},
				{Format: gpu.VertexFloat32x4, Offset: 68, Location: 8},
			},
		},
	}
}

// ParticleHDRVertexLayouts returns the two vertex buffer layouts for 44-byte HDR billboard instances (40-byte instance + float32 intensity at @location(6)).
func ParticleHDRVertexLayouts() []gpu.VertexBufferLayout {
	layouts := ParticleVertexLayouts()
	layouts[1].Stride = ParticleHDRInstanceStride
	layouts[1].Attributes = append(layouts[1].Attributes, gpu.VertexAttribute{
		Format: gpu.VertexFloat32, Offset: ParticleInstanceIntensityOffset, Location: ParticleIntensityLocation,
	})
	return layouts
}

// ParticleFlipbookHDRVertexLayouts returns the two vertex buffer layouts for 60-byte HDR flipbook billboard instances (56-byte flipbook instance + float32 intensity at @location(7)).
func ParticleFlipbookHDRVertexLayouts() []gpu.VertexBufferLayout {
	layouts := ParticleFlipbookVertexLayouts()
	layouts[1].Stride = ParticleFlipbookHDRInstanceStride
	layouts[1].Attributes = append(layouts[1].Attributes, gpu.VertexAttribute{
		Format: gpu.VertexFloat32, Offset: ParticleFlipbookIntensityOffset, Location: ParticleFlipbookIntensityLocation,
	})
	return layouts
}

// ParticleMeshHDRVertexLayouts returns the two vertex buffer layouts for 88-byte HDR mesh particle instances (84-byte mesh instance + float32 intensity at @location(9)).
func ParticleMeshHDRVertexLayouts() []gpu.VertexBufferLayout {
	layouts := ParticleMeshVertexLayouts()
	layouts[1].Stride = ParticleMeshHDRInstanceStride
	layouts[1].Attributes = append(layouts[1].Attributes, gpu.VertexAttribute{
		Format: gpu.VertexFloat32, Offset: 84, Location: 9,
	})
	return layouts
}

func formatWGSLFloat32(v float32) string {
	return "f32(" + strconv.FormatFloat(float64(v), 'g', -1, 32) + ")"
}

func buildParticleWGSL(textured, flipbook, softCircle, hdr bool, alphaCutoff float32) (src, fragEntry string) {
	fragEntry = "fs_main"
	if textured {
		fragEntry = "fs_textured"
	}
	cutoff := alphaCutoff > 0 && !isBadFloat(alphaCutoff)
	if !hdr && !cutoff {
		if textured {
			if flipbook {
				return ParticleFlipbookTexturedWGSL, fragEntry
			}
			return ParticleTexturedWGSL, fragEntry
		}
		if softCircle {
			return ParticleSoftCircleWGSL, fragEntry
		}
		return ParticleWGSL, fragEntry
	}

	var b strings.Builder
	b.WriteString(`struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
`)
	if textured {
		b.WriteString("@group(1) @binding(0) var particle_tex: texture_2d<f32>;\n")
		b.WriteString("@group(1) @binding(1) var particle_sampler: sampler;\n")
	}
	b.WriteString(`
struct VertexIn {
	@location(0) corner: vec2<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) center: vec3<f32>,
	@location(3) right: vec3<f32>,
	@location(4) up: vec3<f32>,
	@location(5) color: vec4<f32>,
`)
	if textured && flipbook {
		b.WriteString("\t@location(6) uv_rect: vec4<f32>,\n")
		if hdr {
			b.WriteString("\t@location(7) intensity: f32,\n")
		}
	} else if hdr {
		b.WriteString("\t@location(6) intensity: f32,\n")
	}
	b.WriteString(`}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
`)
	if hdr {
		b.WriteString("\t@location(2) intensity: f32,\n")
	}
	b.WriteString(`}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world_pos = in.center + in.right * in.corner.x + in.up * in.corner.y;
	out.clip = camera.view_proj * vec4<f32>(world_pos, 1.0);
`)
	if textured && flipbook {
		b.WriteString("\tout.uv = in.uv_rect.xy + in.uv * in.uv_rect.zw;\n")
	} else {
		b.WriteString("\tout.uv = in.uv;\n")
	}
	b.WriteString("\tout.color = in.color;\n")
	if hdr {
		b.WriteString("\tout.intensity = in.intensity;\n")
	}
	b.WriteString("\treturn out;\n}\n\nfn particle_shade(in: VertexOut) -> vec4<f32> {\n")
	if textured {
		b.WriteString("\tlet texel = textureSample(particle_tex, particle_sampler, in.uv);\n")
		b.WriteString("\tvar col = vec4<f32>(texel.rgb * particle_srgb_to_linear(in.color.rgb), texel.a * in.color.a);\n")
	} else if softCircle {
		b.WriteString("\tlet d = in.uv * 2.0 - vec2<f32>(1.0, 1.0);\n")
		b.WriteString("\tlet mask = clamp(1.0 - dot(d, d), 0.0, 1.0);\n")
		b.WriteString("\tvar col = vec4<f32>(particle_srgb_to_linear(in.color.rgb), in.color.a * mask * mask);\n")
	} else {
		b.WriteString("\tvar col = vec4<f32>(particle_srgb_to_linear(in.color.rgb), in.color.a);\n")
	}
	if hdr {
		b.WriteString("\tcol = vec4<f32>(col.rgb * in.intensity, col.a);\n")
	}
	b.WriteString("\treturn col;\n}\n")
	b.WriteString(particleColorWGSL)
	writeFragmentEntriesWGSL(&b, fragEntry, "particle_shade", true, cutoff, alphaCutoff)
	return b.String(), fragEntry
}

func buildMeshParticleWGSL(textured, hdr bool, alphaCutoff float32) (src, fragEntry string) {
	fragEntry = "fs_main"
	if textured {
		fragEntry = "fs_textured"
	}
	cutoff := alphaCutoff > 0 && !isBadFloat(alphaCutoff)
	if !hdr && !cutoff {
		if textured {
			return ParticleMeshTexturedWGSL, fragEntry
		}
		return ParticleMeshWGSL, fragEntry
	}

	var b strings.Builder
	b.WriteString(`struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;
`)
	if textured {
		b.WriteString("@group(1) @binding(0) var particle_tex: texture_2d<f32>;\n")
		b.WriteString("@group(1) @binding(1) var particle_sampler: sampler;\n")
	}
	b.WriteString(`
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) model0: vec4<f32>,
	@location(4) model1: vec4<f32>,
	@location(5) model2: vec4<f32>,
	@location(6) model3: vec4<f32>,
	@location(7) color: vec4<f32>,
	@location(8) custom: vec4<f32>,
`)
	if hdr {
		b.WriteString("\t@location(9) intensity: f32,\n")
	}
	b.WriteString(`}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
	@location(2) color: vec4<f32>,
`)
	if hdr {
		b.WriteString("\t@location(3) intensity: f32,\n")
	}
	b.WriteString(`}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let model = mat4x4<f32>(in.model0, in.model1, in.model2, in.model3);
	let world_pos = model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world_pos;
	let nmat = mat3x3<f32>(in.model0.xyz, in.model1.xyz, in.model2.xyz);
	let wn = nmat * in.normal;
	let nlen = length(wn);
	if (nlen > 1e-5) {
		out.normal = wn / nlen;
	} else {
		out.normal = vec3<f32>(0.0, 1.0, 0.0);
	}
	out.uv = in.custom.xy + in.uv * in.custom.zw;
	out.color = in.color;
`)
	if hdr {
		b.WriteString("\tout.intensity = in.intensity;\n")
	}
	b.WriteString("\treturn out;\n}\n\nfn mesh_shade(in: VertexOut) -> vec4<f32> {\n")
	if textured {
		b.WriteString("\tlet tex = textureSample(particle_tex, particle_sampler, in.uv);\n")
	}
	b.WriteString("\tlet ldir = normalize(vec3<f32>(0.4, 0.8, 0.45));\n")
	b.WriteString("\tlet ndl = max(dot(normalize(in.normal), ldir), 0.0);\n")
	b.WriteString("\tlet shade = 0.35 + 0.65 * ndl;\n")
	if textured {
		b.WriteString("\tvar col = vec4<f32>(tex.rgb * in.color.rgb * shade, tex.a * in.color.a);\n")
	} else {
		b.WriteString("\tvar col = vec4<f32>(in.color.rgb * shade, in.color.a);\n")
	}
	if hdr {
		b.WriteString("\tcol = vec4<f32>(col.rgb * in.intensity, col.a);\n")
	}
	b.WriteString("\treturn col;\n}\n")
	writeFragmentEntriesWGSL(&b, fragEntry, "mesh_shade", false, cutoff, alphaCutoff)
	return b.String(), fragEntry
}

func buildTrail3DWGSL(hdr bool, alphaCutoff float32) string {
	cutoff := alphaCutoff > 0 && !isBadFloat(alphaCutoff)
	if !hdr && !cutoff {
		return ParticleTrail3DWGSL
	}
	var b strings.Builder
	b.WriteString(`struct Camera {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	view_proj: mat4x4<f32>,
	eye: vec4<f32>,
}

@group(0) @binding(0) var<uniform> camera: Camera;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
`)
	if hdr {
		b.WriteString("\t@location(4) intensity: f32,\n")
	}
	b.WriteString(`}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
`)
	if hdr {
		b.WriteString("\t@location(2) intensity: f32,\n")
	}
	b.WriteString(`}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	out.color = in.color;
`)
	if hdr {
		b.WriteString("\tout.intensity = in.intensity;\n")
	}
	b.WriteString(`	return out;
}

fn trail_shade(in: VertexOut) -> vec4<f32> {
	var col = in.color;
`)
	if hdr {
		b.WriteString("\tcol = vec4<f32>(col.rgb * in.intensity, col.a);\n")
	}
	b.WriteString("\treturn col;\n}\n")
	writeFragmentEntriesWGSL(&b, "fs_main", "trail_shade", false, cutoff, alphaCutoff)
	return b.String()
}

// writeFragmentEntriesWGSL writes the fragment entry points [NewParticlePipeline], [NewMeshParticlePipeline] and [NewTrail3DPipeline] select from: base, which returns the shade function's color, and base+"_premul", which multiplies RGB by alpha for [BlendPremultiplied]. A colorManaged module shades in linear RGB and gets the "_linear" and "_premul_linear" variants too, each written through particle_output like the constant billboard modules. With cutoff set, every entry discards fragments whose alpha is below alphaCutoff.
func writeFragmentEntriesWGSL(b *strings.Builder, base, shade string, colorManaged, cutoff bool, alphaCutoff float32) {
	type variant struct {
		suffix         string
		encode, premul bool
	}
	variants := []variant{{"", true, false}, {"_premul", true, true}}
	if colorManaged {
		variants = append(variants, variant{"_linear", false, false}, variant{"_premul_linear", false, true})
	}
	for _, v := range variants {
		b.WriteString("\n@fragment\nfn ")
		b.WriteString(base + v.suffix)
		b.WriteString("(in: VertexOut) -> @location(0) vec4<f32> {\n\tlet c = ")
		b.WriteString(shade)
		b.WriteString("(in);\n")
		if cutoff {
			b.WriteString("\tif (c.a < ")
			b.WriteString(formatWGSLFloat32(alphaCutoff))
			b.WriteString(") { discard; }\n")
		}
		switch {
		case colorManaged:
			b.WriteString("\treturn particle_output(c, " + strconv.FormatBool(v.encode) + ", " + strconv.FormatBool(v.premul) + ");\n")
		case v.premul:
			b.WriteString("\treturn vec4<f32>(c.rgb * c.a, c.a);\n")
		default:
			b.WriteString("\treturn c;\n")
		}
		b.WriteString("}\n")
	}
}

// BlendState returns the [gpu.BlendState] corresponding to m.
func (m ParticleBlendMode) BlendState() *gpu.BlendState {
	switch m {
	case BlendAdditive:
		return gpu.BlendAdditive()
	case BlendPremultiplied:
		return gpu.BlendPremultipliedAlpha()
	case BlendMultiply:
		return gpu.BlendMultiply()
	case BlendOpaque:
		return gpu.BlendOpaque()
	default:
		return gpu.BlendAlpha()
	}
}

// ParticlePipelineOptions configures [NewParticlePipeline].
type ParticlePipelineOptions struct {
	// Label names the pipeline in GPU capture tools.
	Label string
	// CameraLayout is the bind group layout for @group(0) (required; matches render3d.CameraBuffer.Layout()).
	CameraLayout *gpu.BindGroupLayout
	// TextureLayout is an optional bind group layout for @group(1) (texture at binding 0, sampler at binding 1). When non-nil, NewParticlePipeline compiles ParticleTexturedWGSL (or ParticleFlipbookTexturedWGSL when Flipbook is true).
	TextureLayout *gpu.BindGroupLayout
	// ColorFormat is the color target format; FormatUndefined defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when not FormatUndefined.
	DepthFormat gpu.TextureFormat
	// DepthWrite controls whether particles write to the depth buffer; false (the default) is standard for translucent particles.
	DepthWrite bool
	// Blend selects alpha, additive, premultiplied, multiply, or opaque blending; the zero value is BlendAlpha.
	Blend ParticleBlendMode
	// AlphaCutoff discards fragments whose final alpha is below this threshold in (0, 1]; 0 disables alpha clipping.
	AlphaCutoff float32
	// HDR enables per-instance intensity multiplication via [ParticleHDRVertexLayouts] or [ParticleFlipbookHDRVertexLayouts].
	HDR bool
	// LinearOutput writes linear RGB for a linear HDR target, such as the FormatRGBA16Float target of a bloom or tone-mapping pass. Without it the shader encodes its output to sRGB, unless ColorFormat is an sRGB format, which encodes on store.
	LinearOutput bool
	// SoftCircle selects [ParticleSoftCircleWGSL] (smooth radial falloff) when TextureLayout is nil.
	SoftCircle bool
	// Flipbook enables per-instance flipbook UV sub-rect sampling ([ParticleFlipbookVertexLayouts] and [ParticleFlipbookTexturedWGSL]) when TextureLayout is non-nil.
	Flipbook bool
	// SampleCount sets the MSAA sample count (0 or 1 for non-MSAA).
	SampleCount int
	// Retained opts into automatic pipeline recreation across GPU device loss.
	Retained bool
}

// NewParticlePipeline compiles the built-in 3D particle WGSL module and creates a [gpu.Pipeline] configured for [GPUParticles3D.Draw], scoped to cx.
func NewParticlePipeline(cx *core.Scope, dev *gpu.Device, opts ParticlePipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	if opts.CameraLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "particles: nil CameraLayout"}
	}

	textured := opts.TextureLayout != nil
	flipbook := textured && opts.Flipbook
	src, fragEntry := buildParticleWGSL(textured, flipbook, opts.SoftCircle, opts.HDR, opts.AlphaCutoff)
	var vbLayouts []gpu.VertexBufferLayout
	switch {
	case flipbook && opts.HDR:
		vbLayouts = ParticleFlipbookHDRVertexLayouts()
	case flipbook:
		vbLayouts = ParticleFlipbookVertexLayouts()
	case opts.HDR:
		vbLayouts = ParticleHDRVertexLayouts()
	default:
		vbLayouts = ParticleVertexLayouts()
	}
	layouts := []*gpu.BindGroupLayout{opts.CameraLayout}
	if textured {
		layouts = append(layouts, opts.TextureLayout)
	}

	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("particles: compile shader: %w", err)
	}

	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	if opts.Blend == BlendPremultiplied {
		fragEntry += "_premul"
	}
	if opts.LinearOutput || colorFmt.IsSRGB() {
		fragEntry += "_linear"
	}

	label := opts.Label
	if label == "" {
		label = "particles3d"
	}

	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       layouts,
		VertexBuffers: vbLayouts,
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    colorFmt,
			Blend:     opts.Blend.BlendState(),
			WriteMask: gpu.ColorWriteAll,
		}},
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   opts.DepthWrite,
			DepthCompare: gpu.CompareLessEqual,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// GPUParticles3DOptions configures [NewGPUParticles3D].
type GPUParticles3DOptions struct {
	// Label names the GPU buffers in capture tools.
	Label string
	// Capacity is the initial maximum number of particle instances the GPU buffer holds before growing; defaults to 256 when <= 0.
	Capacity int
	// Flipbook uses the 56-byte [ParticleFlipbookInstanceStride] instance layout (per-instance UV sub-rect) instead of the 40-byte [ParticleInstanceStride].
	Flipbook bool
	// HDR adds a per-instance float32 intensity attribute ([ParticleHDRInstanceStride] or [ParticleFlipbookHDRInstanceStride]).
	HDR bool
	// Retained keeps the buffers retained across GPU device loss.
	Retained bool
}

// GPUParticles3D owns the static unit-quad geometry and dynamic per-instance vertex buffer needed to draw an [Emitter3D] in a single [gpu.RenderPass.DrawIndexedInstanced] call.
//
// Its buffers belong to the [*core.Scope] passed to [NewGPUParticles3D] and are released automatically when that scope is disposed, or earlier via [GPUParticles3D.Close]. Use it on the engine goroutine, like the [gpu.Device] it came from.
type GPUParticles3D struct {
	cx       *core.Scope
	dev      *gpu.Device
	quadVB   *gpu.Buffer
	quadIB   *gpu.Buffer
	instVB   *gpu.Buffer
	capacity int
	stride   int
	flipbook bool
	hdr      bool
	count    uint32
	label    string
	retained bool
	scratch  []byte
}

// NewGPUParticles3D creates the static quad vertex/index buffers and an initial instance vertex buffer on dev, scoped to cx.
func NewGPUParticles3D(cx *core.Scope, dev *gpu.Device, opts GPUParticles3DOptions) (*GPUParticles3D, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = defaultMaxParticles
	}
	label := opts.Label
	if label == "" {
		label = "particles3d"
	}
	stride := ParticleInstanceStride
	switch {
	case opts.Flipbook && opts.HDR:
		stride = ParticleFlipbookHDRInstanceStride
	case opts.Flipbook:
		stride = ParticleFlipbookInstanceStride
	case opts.HDR:
		stride = ParticleHDRInstanceStride
	}

	quadVB, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " quad vertices",
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     unitQuadVertexBytes(),
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}

	quadIB, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " quad indices",
		Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
		Data:     unitQuadIndexBytes(),
		Retained: opts.Retained,
	})
	if err != nil {
		_ = quadVB.Close()
		return nil, err
	}

	instVB, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " instances",
		Size:     uint64(capWant) * uint64(stride),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		_ = quadIB.Close()
		_ = quadVB.Close()
		return nil, err
	}

	return &GPUParticles3D{
		cx:       cx,
		dev:      dev,
		quadVB:   quadVB,
		quadIB:   quadIB,
		instVB:   instVB,
		capacity: capWant,
		stride:   stride,
		flipbook: opts.Flipbook,
		hdr:      opts.HDR,
		label:    label,
		retained: opts.Retained,
		scratch:  make([]byte, 0, capWant*stride),
	}, nil
}

// Upload packs e's live particles (and any child sub-emitter particles) facing (camRight, camUp) into reusable scratch storage and uploads them to the GPU instance buffer.
// If e has more live particles than the current GPU buffer capacity, the instance buffer grows automatically.
func (g *GPUParticles3D) Upload(e *Emitter3D, camRight, camUp math3d.Vec3) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUParticles3D buffer is not valid"}
	}
	if e == nil || e.TotalCount() == 0 {
		g.count = 0
		return nil
	}
	switch {
	case g.flipbook && g.hdr:
		g.scratch = e.AppendFlipbookHDRInstances(g.scratch[:0], camRight, camUp)
	case g.flipbook:
		g.scratch = e.AppendFlipbookInstances(g.scratch[:0], camRight, camUp)
	case g.hdr:
		g.scratch = e.AppendHDRInstances(g.scratch[:0], camRight, camUp)
	default:
		g.scratch = e.AppendInstances(g.scratch[:0], camRight, camUp)
	}
	return g.UploadBytes(g.scratch)
}

// UploadBytes uploads pre-packed instance bytes (whose length must be a multiple of [ParticleInstanceStride], or [ParticleFlipbookInstanceStride] when constructed with Flipbook: true) to the GPU instance buffer.
// This allows packing several emitters into one byte slice and drawing them in a single instanced draw call.
func (g *GPUParticles3D) UploadBytes(data []byte) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUParticles3D buffer is not valid"}
	}
	stride := g.stride
	if stride <= 0 {
		stride = ParticleInstanceStride
	}
	if len(data)%stride != 0 {
		return fmt.Errorf("particles: instance byte length %d is not a multiple of %d", len(data), stride)
	}
	n := len(data) / stride
	if n == 0 {
		g.count = 0
		return nil
	}
	if n > g.capacity {
		newCap := max(n, g.capacity*2)
		next, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label:    g.label + " instances",
			Size:     uint64(newCap) * uint64(stride),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: g.retained,
		})
		if err != nil {
			return err
		}
		_ = g.instVB.Close()
		g.instVB = next
		g.capacity = newCap
	}
	g.dev.WriteBuffer(g.instVB, 0, data)
	g.count = uint32(n)
	return nil
}

// Draw binds the unit quad and instance buffers to pass and records one [gpu.RenderPass.DrawIndexedInstanced] call for all uploaded particles.
// The pass must already have a pipeline built with [ParticleVertexLayouts] (or [ParticleFlipbookVertexLayouts]) and its bind groups set. When g is invalid or has 0 uploaded particles, Draw records nothing.
func (g *GPUParticles3D) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() || g.count == 0 {
		return
	}
	pass.SetVertexBuffer(0, g.quadVB, 0)
	pass.SetVertexBuffer(1, g.instVB, 0)
	pass.SetIndexBuffer(g.quadIB, gpu.IndexUint16, 0)
	pass.DrawIndexedInstanced(6, g.count, 0, 0, 0)
}

// Valid reports whether all underlying GPU buffers are open and belong to a live device.
func (g *GPUParticles3D) Valid() bool {
	return g != nil && g.quadVB.Valid() && g.quadIB.Valid() && g.instVB.Valid()
}

// Count returns the number of particle instances currently uploaded for drawing.
func (g *GPUParticles3D) Count() uint32 {
	if g == nil {
		return 0
	}
	return g.count
}

// Capacity returns the maximum number of particle instances the current GPU buffer holds without growing.
func (g *GPUParticles3D) Capacity() int {
	if g == nil {
		return 0
	}
	return g.capacity
}

// ByteSize returns the total GPU memory held by the quad and instance buffers.
func (g *GPUParticles3D) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	return g.quadVB.Size() + g.quadIB.Size() + g.instVB.Size()
}

// QuadVertexBuffer returns the static unit-quad vertex buffer (slot 0).
func (g *GPUParticles3D) QuadVertexBuffer() *gpu.Buffer { return g.quadVB }

// QuadIndexBuffer returns the static unit-quad uint16 index buffer.
func (g *GPUParticles3D) QuadIndexBuffer() *gpu.Buffer { return g.quadIB }

// InstanceBuffer returns the dynamic per-instance vertex buffer (slot 1).
func (g *GPUParticles3D) InstanceBuffer() *gpu.Buffer { return g.instVB }

// Close releases all GPU buffers now rather than waiting for scope disposal. Safe to call more than once.
func (g *GPUParticles3D) Close() error {
	if g == nil {
		return nil
	}
	g.count = 0
	return errors.Join(g.instVB.Close(), g.quadIB.Close(), g.quadVB.Close())
}

// MeshData3D describes CPU triangle-list mesh geometry uploaded for [GPUMeshParticles3D].
// Positions is required; Normals, UVs, and Indices are optional (matching render3d.Mesh).
type MeshData3D struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	UVs       []math3d.Vec2
	Indices   []uint32
}

// MeshParticlePipelineOptions configures [NewMeshParticlePipeline].
type MeshParticlePipelineOptions struct {
	Label         string
	CameraLayout  *gpu.BindGroupLayout
	LightLayout   *gpu.BindGroupLayout
	TextureLayout *gpu.BindGroupLayout
	Unlit         bool
	ColorFormat   gpu.TextureFormat
	DepthFormat   gpu.TextureFormat
	DepthWrite    bool
	CullMode      gpu.CullMode
	Blend         ParticleBlendMode
	// AlphaCutoff discards fragments whose final alpha is below this threshold in (0, 1]; 0 disables alpha clipping.
	AlphaCutoff float32
	// HDR enables per-instance intensity multiplication via [ParticleMeshHDRVertexLayouts].
	HDR         bool
	SampleCount int
	Retained    bool
}

// NewMeshParticlePipeline compiles the mesh particle shader matching opts (unlit when Unlit is true,
// LightRig-lit at @group(1) when LightLayout is non-nil, or the default fallback shader otherwise)
// and creates a [gpu.Pipeline] for [GPUMeshParticles3D.Draw].
func NewMeshParticlePipeline(cx *core.Scope, dev *gpu.Device, opts MeshParticlePipelineOptions) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	if opts.CameraLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "particles: nil CameraLayout"}
	}
	var src, fragEntry string
	layouts := []*gpu.BindGroupLayout{opts.CameraLayout}
	textured := opts.TextureLayout != nil
	switch {
	case opts.Unlit:
		if textured {
			src = ParticleMeshUnlitTexturedWGSL
			fragEntry = "fs_textured"
			layouts = append(layouts, opts.TextureLayout)
		} else {
			src = ParticleMeshUnlitWGSL
			fragEntry = "fs_main"
		}
	case opts.LightLayout != nil:
		layouts = append(layouts, opts.LightLayout)
		if textured {
			src = ParticleMeshLitTexturedWGSL
			fragEntry = "fs_textured"
			layouts = append(layouts, opts.TextureLayout)
		} else {
			src = ParticleMeshLitWGSL
			fragEntry = "fs_main"
		}
	default:
		src, fragEntry = buildMeshParticleWGSL(textured, opts.HDR, opts.AlphaCutoff)
		if textured {
			layouts = append(layouts, opts.TextureLayout)
		}
	}
	vbLayouts := ParticleMeshVertexLayouts()
	if opts.HDR {
		vbLayouts = ParticleMeshHDRVertexLayouts()
	}
	if opts.Blend == BlendPremultiplied {
		fragEntry += "_premul"
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("particles: compile mesh particle shader: %w", err)
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
	}
	label := opts.Label
	if label == "" {
		label = "particles3d.mesh"
	}
	desc := gpu.PipelineDesc{
		Label:         label,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: fragEntry},
		Layouts:       layouts,
		VertexBuffers: vbLayouts,
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  opts.CullMode,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    colorFmt,
			Blend:     opts.Blend.BlendState(),
			WriteMask: gpu.ColorWriteAll,
		}},
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   opts.DepthWrite,
			DepthCompare: gpu.CompareLessEqual,
		}
	}
	return dev.CreatePipeline(cx, desc)
}

// GPUMeshParticles3DOptions configures [NewGPUMeshParticles3D].
type GPUMeshParticles3DOptions struct {
	Label    string
	Capacity int
	// HDR uses the 88-byte [ParticleMeshHDRInstanceStride] layout with per-instance intensity.
	HDR      bool
	Retained bool
}

// GPUMeshParticles3D owns the static mesh geometry buffers and growable 84-byte (or 88-byte HDR) per-instance buffer needed to draw an [Emitter3D] as instanced 3D meshes in one draw call.
type GPUMeshParticles3D struct {
	cx        *core.Scope
	dev       *gpu.Device
	meshVB    *gpu.Buffer
	meshIB    *gpu.Buffer
	instVB    *gpu.Buffer
	vertCount uint32
	idxCount  uint32
	idxFmt    gpu.IndexFormat
	capacity  int
	stride    int
	hdr       bool
	count     uint32
	label     string
	retained  bool
	scratch   []byte
}

// NewGPUMeshParticles3D uploads mesh and creates a growable per-instance vertex buffer on dev, scoped to cx.
func NewGPUMeshParticles3D(cx *core.Scope, dev *gpu.Device, mesh MeshData3D, opts GPUMeshParticles3DOptions) (*GPUMeshParticles3D, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	nVerts := len(mesh.Positions)
	if nVerts == 0 {
		return nil, errors.New("particles: mesh has no positions")
	}
	if len(mesh.Normals) != 0 && len(mesh.Normals) != nVerts {
		return nil, fmt.Errorf("particles: mesh has %d normals for %d positions", len(mesh.Normals), nVerts)
	}
	if len(mesh.UVs) != 0 && len(mesh.UVs) != nVerts {
		return nil, fmt.Errorf("particles: mesh has %d UVs for %d positions", len(mesh.UVs), nVerts)
	}
	if len(mesh.Indices) == 0 {
		if nVerts%3 != 0 {
			return nil, fmt.Errorf("particles: non-indexed mesh has %d vertices (must be a multiple of 3)", nVerts)
		}
	} else {
		if len(mesh.Indices)%3 != 0 {
			return nil, fmt.Errorf("particles: indexed mesh has %d indices (must be a multiple of 3)", len(mesh.Indices))
		}
		for i, idx := range mesh.Indices {
			if uint64(idx) >= uint64(nVerts) {
				return nil, fmt.Errorf("particles: mesh index %d (%d) out of range for %d vertices", i, idx, nVerts)
			}
		}
	}

	vData := make([]byte, nVerts*ParticleMeshVertexStride)
	hasNormals := len(mesh.Normals) == nVerts
	hasUVs := len(mesh.UVs) == nVerts
	for i, p := range mesh.Positions {
		if !p.IsFinite() {
			return nil, fmt.Errorf("particles: mesh position %d is not finite", i)
		}
		v := vData[i*ParticleMeshVertexStride : (i+1)*ParticleMeshVertexStride]
		binary.LittleEndian.PutUint32(v[0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(v[4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(v[8:], math.Float32bits(p.Z))
		if hasNormals {
			n := mesh.Normals[i]
			if !n.IsFinite() {
				return nil, fmt.Errorf("particles: mesh normal %d is not finite", i)
			}
			binary.LittleEndian.PutUint32(v[12:], math.Float32bits(n.X))
			binary.LittleEndian.PutUint32(v[16:], math.Float32bits(n.Y))
			binary.LittleEndian.PutUint32(v[20:], math.Float32bits(n.Z))
		} else {
			binary.LittleEndian.PutUint32(v[16:], math.Float32bits(1))
		}
		if hasUVs {
			uv := mesh.UVs[i]
			if isBadFloat(uv.X) || isBadFloat(uv.Y) {
				return nil, fmt.Errorf("particles: mesh UV %d is not finite", i)
			}
			binary.LittleEndian.PutUint32(v[24:], math.Float32bits(uv.X))
			binary.LittleEndian.PutUint32(v[28:], math.Float32bits(uv.Y))
		}
	}

	capWant := opts.Capacity
	if capWant <= 0 {
		capWant = defaultMaxParticles
	}
	label := opts.Label
	if label == "" {
		label = "particles3d.mesh"
	}

	meshVB, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " vertices",
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     vData,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}

	var meshIB *gpu.Buffer
	var idxFmt gpu.IndexFormat
	if len(mesh.Indices) > 0 {
		var iData []byte
		if nVerts <= math.MaxUint16 {
			idxFmt = gpu.IndexUint16
			iData = make([]byte, (len(mesh.Indices)*2+3)&^3)
			for i, idx := range mesh.Indices {
				binary.LittleEndian.PutUint16(iData[i*2:], uint16(idx))
			}
		} else {
			idxFmt = gpu.IndexUint32
			iData = make([]byte, len(mesh.Indices)*4)
			for i, idx := range mesh.Indices {
				binary.LittleEndian.PutUint32(iData[i*4:], idx)
			}
		}
		meshIB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + " indices",
			Usage:    gpu.UsageIndex | gpu.UsageCopyDst,
			Data:     iData,
			Retained: opts.Retained,
		})
		if err != nil {
			_ = meshVB.Close()
			return nil, err
		}
	}

	stride := ParticleMeshInstanceStride
	if opts.HDR {
		stride = ParticleMeshHDRInstanceStride
	}
	instVB, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + " instances",
		Size:     uint64(capWant) * uint64(stride),
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Retained: opts.Retained,
	})
	if err != nil {
		if meshIB != nil {
			_ = meshIB.Close()
		}
		_ = meshVB.Close()
		return nil, err
	}

	return &GPUMeshParticles3D{
		cx:        cx,
		dev:       dev,
		meshVB:    meshVB,
		meshIB:    meshIB,
		instVB:    instVB,
		vertCount: uint32(nVerts),
		idxCount:  uint32(len(mesh.Indices)),
		idxFmt:    idxFmt,
		capacity:  capWant,
		stride:    stride,
		hdr:       opts.HDR,
		label:     label,
		retained:  opts.Retained,
		scratch:   make([]byte, 0, capWant*stride),
	}, nil
}

// Upload packs e's live particles (and any sub-emitter particles) as 84-byte (or 88-byte HDR) mesh instances and uploads them to the GPU buffer.
func (g *GPUMeshParticles3D) Upload(e *Emitter3D) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUMeshParticles3D buffer is not valid"}
	}
	if e == nil || e.TotalCount() == 0 {
		g.count = 0
		return nil
	}
	if g.hdr {
		g.scratch = e.AppendMeshHDRInstances(g.scratch[:0])
	} else {
		g.scratch = e.AppendMeshInstances(g.scratch[:0])
	}
	return g.UploadBytes(g.scratch)
}

// UploadBytes uploads pre-packed [ParticleMeshInstanceStride] (or [ParticleMeshHDRInstanceStride] when HDR is enabled) mesh instance bytes to the GPU instance buffer.
func (g *GPUMeshParticles3D) UploadBytes(data []byte) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUMeshParticles3D buffer is not valid"}
	}
	stride := g.stride
	if stride <= 0 {
		stride = ParticleMeshInstanceStride
	}
	if len(data)%stride != 0 {
		return fmt.Errorf("particles: mesh instance byte length %d is not a multiple of %d", len(data), stride)
	}
	n := len(data) / stride
	if n == 0 {
		g.count = 0
		return nil
	}
	if n > g.capacity {
		newCap := max(n, g.capacity*2)
		next, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label:    g.label + " instances",
			Size:     uint64(newCap) * uint64(stride),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Retained: g.retained,
		})
		if err != nil {
			return err
		}
		_ = g.instVB.Close()
		g.instVB = next
		g.capacity = newCap
	}
	g.dev.WriteBuffer(g.instVB, 0, data)
	g.count = uint32(n)
	return nil
}

// Draw binds the mesh and instance buffers to pass and records one instanced draw call for all uploaded particles.
func (g *GPUMeshParticles3D) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() || g.count == 0 {
		return
	}
	pass.SetVertexBuffer(0, g.meshVB, 0)
	pass.SetVertexBuffer(1, g.instVB, 0)
	if g.meshIB != nil {
		pass.SetIndexBuffer(g.meshIB, g.idxFmt, 0)
		pass.DrawIndexedInstanced(g.idxCount, g.count, 0, 0, 0)
		return
	}
	pass.DrawInstanced(g.vertCount, g.count, 0, 0)
}

// Valid reports whether all underlying GPU buffers are open and belong to a live device.
func (g *GPUMeshParticles3D) Valid() bool {
	if g == nil || !g.meshVB.Valid() || !g.instVB.Valid() {
		return false
	}
	return g.meshIB == nil || g.meshIB.Valid()
}

// Count returns the number of mesh particle instances currently uploaded.
func (g *GPUMeshParticles3D) Count() uint32 {
	if g == nil {
		return 0
	}
	return g.count
}

// TriangleCount returns the number of triangles in a single instance of the uploaded mesh.
func (g *GPUMeshParticles3D) TriangleCount() uint64 {
	if g == nil {
		return 0
	}
	if g.meshIB != nil {
		return uint64(g.idxCount) / 3
	}
	return uint64(g.vertCount) / 3
}

// VertexCount returns the number of vertices in a single instance of the uploaded mesh.
func (g *GPUMeshParticles3D) VertexCount() uint64 {
	if g == nil {
		return 0
	}
	return uint64(g.vertCount)
}

// Capacity returns the maximum number of instances held before growing.
func (g *GPUMeshParticles3D) Capacity() int {
	if g == nil {
		return 0
	}
	return g.capacity
}

// ByteSize returns the total GPU memory held by the mesh and instance buffers.
func (g *GPUMeshParticles3D) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	var sz uint64
	if g.meshVB != nil {
		sz += g.meshVB.Size()
	}
	if g.meshIB != nil {
		sz += g.meshIB.Size()
	}
	if g.instVB != nil {
		sz += g.instVB.Size()
	}
	return sz
}

// Close releases all GPU buffers now. Safe to call more than once.
func (g *GPUMeshParticles3D) Close() error {
	if g == nil {
		return nil
	}
	g.count = 0
	var ibErr error
	if g.meshIB != nil {
		ibErr = g.meshIB.Close()
	}
	return errors.Join(g.instVB.Close(), ibErr, g.meshVB.Close())
}

func unitQuadVertexBytes() []byte {
	// Counter-clockwise corners: BL, BR, TR, TL; UV (0,0) top-left, (0,1) bottom-left.
	verts := [4][4]float32{
		{-0.5, -0.5, 0, 1},
		{0.5, -0.5, 1, 1},
		{0.5, 0.5, 1, 0},
		{-0.5, 0.5, 0, 0},
	}
	out := make([]byte, 4*ParticleQuadVertexStride)
	off := 0
	for _, v := range verts {
		for _, f := range v {
			binary.LittleEndian.PutUint32(out[off:], math.Float32bits(f))
			off += 4
		}
	}
	return out
}

func unitQuadIndexBytes() []byte {
	idx := [6]uint16{0, 1, 2, 0, 2, 3}
	out := make([]byte, len(idx)*2)
	for i, v := range idx {
		binary.LittleEndian.PutUint16(out[i*2:], v)
	}
	return out
}
