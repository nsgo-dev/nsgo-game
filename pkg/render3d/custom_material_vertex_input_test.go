package render3d_test

import (
	"bytes"
	"errors"
	"image/color"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// vinAllInputs declares every kind of vertex input, the order vinInputsWGSL reads them at.
var vinAllInputs = []render3d.VertexInput{
	{Kind: render3d.VertexInputUV1},
	{Kind: render3d.VertexInputColor0},
	{Kind: render3d.VertexInputCustom, Name: "_WIND"},
	{Kind: render3d.VertexInputJoints0},
	{Kind: render3d.VertexInputWeights0},
}

// vinInputsWGSL reads every vinAllInputs input in its vertex stage and writes a color mixed from them, so the pixel shows what reached the vertex stage.
const vinInputsWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
	@location(4) color0: vec4<f32>,
	@location(5) wind: vec4<f32>,
	@location(6) joints: vec4<u32>,
	@location(7) weights: vec4<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	let r = in.uv1.x + f32(in.joints.x) * 0.1 + in.wind.y;
	let g = in.color0.b + in.wind.x * 0.2 + (in.wind.w - 1.0);
	let b = in.weights.y + in.uv1.y * 0.5;
	out.color = vec4<f32>(r, g, b, 1.0);
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

// vinDraw clears a fresh software target, lets draw record into its pass and returns the center pixel.
func vinDraw(t *testing.T, sr *gpu.SoftwareRenderer, draw func(*gpu.RenderPass)) color.RGBA {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
	})
	draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software device: %v", err)
	}
	return sr.Image().RGBAAt(8, 8)
}

// TestCustomMaterialVertexInputsReachVertexStage draws a quad through a WGSL material declaring uv1, color0, a custom attribute, joints0 and weights0, and reads each value back from the color its vertex stage computes from them (#4247). A mesh without the attributes reads the documented defaults, Draw records nothing for a material with inputs, and DrawWithInputs records nothing for inputs that do not match.
func TestCustomMaterialVertexInputsReachVertexStage(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "vertex-inputs",
		Language:     render3d.ShaderWGSL,
		Source:       vinInputsWGSL,
		VertexInputs: vinAllInputs,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if got := mat.VertexInputs(); !slices.Equal(got, vinAllInputs) {
		t.Fatalf("VertexInputs() = %v, want %v", got, vinAllInputs)
	}

	mesh := customMatClipQuad()
	n := len(mesh.Positions)
	mesh.UV2s = make([]math3d.Vec2, n)
	mesh.LinearColors = make([]math3d.Vec4, n)
	joints := make([][4]uint16, n)
	weights := make([]math3d.Vec4, n)
	wind := render3d.VertexAttribute{Format: render3d.VertexAttributeFloat, Components: 1, Data: make([]float32, n)}
	for i := range n {
		mesh.UV2s[i] = math3d.Vec2{X: 0.25, Y: 0.75}
		mesh.LinearColors[i] = math3d.Vec4{X: 0.2, Y: 0.4, Z: 0.6, W: 1}
		joints[i] = [4]uint16{3, 9, 9, 9}
		weights[i] = math3d.Vec4{X: 0.1, Y: 0.2, Z: 0.3, W: 0.4}
		wind.Data[i] = 0.5
	}
	mesh.Custom = map[string]render3d.VertexAttribute{"_WIND": wind}

	quad, err := render3d.UploadMesh(nil, dev, mesh, render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	inputs, err := render3d.UploadVertexInputs(nil, dev, vinAllInputs, render3d.VertexInputSource{Mesh: mesh, Joints: joints, Weights: weights}, render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadVertexInputs: %v", err)
	}
	bare := customMatClipQuad()
	bareInputs, err := render3d.UploadVertexInputs(nil, dev, vinAllInputs, render3d.VertexInputSource{Mesh: bare}, render3d.MeshUpload{Label: "bare"})
	if err != nil {
		t.Fatalf("UploadVertexInputs without attributes: %v", err)
	}
	reordered, err := render3d.UploadVertexInputs(nil, dev, []render3d.VertexInput{vinAllInputs[1], vinAllInputs[0], vinAllInputs[2], vinAllInputs[3], vinAllInputs[4]}, render3d.VertexInputSource{Mesh: mesh}, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadVertexInputs reordered: %v", err)
	}
	t.Cleanup(func() {
		_ = quad.Close()
		_ = inputs.Close()
		_ = bareInputs.Close()
		_ = reordered.Close()
	})
	if want := uint64(n) * render3d.VertexInputStride(vinAllInputs); inputs.ByteSize() != want || render3d.VertexInputStride(vinAllInputs) != 72 {
		t.Fatalf("ByteSize() = %d with stride %d, want %d with stride 72", inputs.ByteSize(), render3d.VertexInputStride(vinAllInputs), want)
	}

	// r = uv1.x + joints.x * 0.1 + wind.y = 0.25 + 0.3 + 0; g = color0.b + wind.x * 0.2 + (wind.w - 1) = 0.6 + 0.1 + 0; b = weights.y + uv1.y * 0.5 = 0.2 + 0.375.
	got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, inputs) })
	wantColor := color.RGBA{R: 140, G: 179, B: 147, A: 255}
	if !customMatNearColor(got, wantColor, 2) {
		t.Errorf("pixel with every input = %v, want %v", got, wantColor)
	}
	// Without the attributes: uv1 (0, 0), color0 opaque white, the custom attribute (0, 0, 0, 1), joints and weights zeros.
	got = vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, bareInputs) })
	if want := (color.RGBA{G: 255, A: 255}); !customMatNearColor(got, want, 2) {
		t.Errorf("pixel with default inputs = %v, want %v", got, want)
	}
	black := color.RGBA{A: 255}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.Draw(p, quad) }); got != black {
		t.Errorf("Draw of a material with vertex inputs drew %v, want nothing", got)
	}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, reordered) }); got != black {
		t.Errorf("DrawWithInputs with reordered inputs drew %v, want nothing", got)
	}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, nil) }); got != black {
		t.Errorf("DrawWithInputs without inputs drew %v, want nothing", got)
	}
}

// TestCustomMaterialWithoutVertexInputsDrawsAsBefore checks that a material declaring no inputs keeps the single mesh vertex buffer, draws through Draw and through DrawWithInputs with nil inputs, and refuses an inputs buffer.
func TestCustomMaterialWithoutVertexInputsDrawsAsBefore(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	const src = `
@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(pos, 1.0);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0, 0.0, 0.0, 1.0);
}
`
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{Label: "plain", Language: render3d.ShaderWGSL, Source: src})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if mat.VertexInputs() != nil || mat.ShadowEntry() != "" {
		t.Fatalf("plain material reports inputs %v and shadow entry %q", mat.VertexInputs(), mat.ShadowEntry())
	}
	quadMesh := customMatClipQuad()
	quad, err := render3d.UploadMesh(nil, dev, quadMesh, render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	extra, err := render3d.UploadVertexInputs(nil, dev, vinAllInputs[:1], render3d.VertexInputSource{Mesh: quadMesh}, render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = quad.Close(); _ = extra.Close() })
	red := color.RGBA{R: 255, A: 255}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.Draw(p, quad) }); got != red {
		t.Errorf("Draw = %v, want %v", got, red)
	}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, nil) }); got != red {
		t.Errorf("DrawWithInputs(nil) = %v, want %v", got, red)
	}
	if got := vinDraw(t, sr, func(p *gpu.RenderPass) { mat.DrawWithInputs(p, quad, extra) }); got != (color.RGBA{A: 255}) {
		t.Errorf("DrawWithInputs with inputs the material does not declare = %v, want nothing", got)
	}
}

// TestVertexInputParseAndValidate round-trips every input's text form and refuses malformed names, repeats, too many inputs and mismatched source data.
func TestVertexInputParseAndValidate(t *testing.T) {
	for _, s := range []string{"uv1", "color0", "joints0", "weights0", "custom:_WIND", "custom:_vat_1"} {
		in, err := render3d.ParseVertexInput(s)
		if err != nil {
			t.Errorf("ParseVertexInput(%q): %v", s, err)
			continue
		}
		if in.String() != s {
			t.Errorf("ParseVertexInput(%q).String() = %q", s, in.String())
		}
	}
	for _, s := range []string{"", "uv0", "UV1", "custom:", "custom:WIND", "custom:_", "custom:_a-b", "color1"} {
		if _, err := render3d.ParseVertexInput(s); !errors.Is(err, render3d.ErrInvalidVertexInput) {
			t.Errorf("ParseVertexInput(%q) error = %v, want ErrInvalidVertexInput", s, err)
		}
	}
	uv1 := render3d.VertexInput{Kind: render3d.VertexInputUV1}
	if err := render3d.ValidateVertexInputs([]render3d.VertexInput{uv1, uv1}); !errors.Is(err, render3d.ErrInvalidVertexInput) {
		t.Errorf("repeated input error = %v, want ErrInvalidVertexInput", err)
	}
	many := make([]render3d.VertexInput, render3d.MaxVertexInputs+1)
	for i := range many {
		many[i] = render3d.VertexInput{Kind: render3d.VertexInputCustom, Name: "_A" + string(rune('a'+i))}
	}
	if err := render3d.ValidateVertexInputs(many); !errors.Is(err, render3d.ErrInvalidVertexInput) {
		t.Errorf("%d inputs error = %v, want ErrInvalidVertexInput", len(many), err)
	}
	if err := render3d.ValidateVertexInputs(many[:render3d.MaxVertexInputs]); err != nil {
		t.Errorf("%d inputs: %v", render3d.MaxVertexInputs, err)
	}
	layout := render3d.VertexInputLayout(vinAllInputs)
	wantFormats := []gpu.VertexFormat{gpu.VertexFloat32x2, gpu.VertexFloat32x4, gpu.VertexFloat32x4, gpu.VertexUint32x4, gpu.VertexFloat32x4}
	for i, a := range layout.Attributes {
		if a.Location != uint32(render3d.VertexInputFirstLocation+i) || a.Format != wantFormats[i] {
			t.Errorf("attribute %d = location %d format %v, want location %d format %v", i, a.Location, a.Format, render3d.VertexInputFirstLocation+i, wantFormats[i])
		}
	}
	src := render3d.VertexInputSource{Mesh: customMatClipQuad(), Joints: make([][4]uint16, 2)}
	if err := src.Validate(); !errors.Is(err, render3d.ErrInvalidVertexInput) {
		t.Errorf("2 joints for 4 vertices error = %v, want ErrInvalidVertexInput", err)
	}
}

// TestCustomMaterialVertexInputAndShadowEntryErrors refuses vertex inputs and shadow entries a material cannot use, both in NewCustomMaterial and CompileCheckDesc.
func TestCustomMaterialVertexInputAndShadowEntryErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	const noCamera = `
@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(pos, 1.0);
}
@vertex
fn vs_shadow(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(pos, 1.0);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0);
}
`
	colored := render3d.ColoredVertexLayout()
	cases := []struct {
		name string
		desc render3d.CustomShaderDesc
	}{
		{"kage inputs", render3d.CustomShaderDesc{Language: render3d.ShaderKage, Source: "func Fragment(dst vec4, pos vec2) vec4 { return dst }", VertexInputs: vinAllInputs[:1]}},
		{"repeated input", render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: vinInputsWGSL, VertexInputs: []render3d.VertexInput{vinAllInputs[0], vinAllInputs[0]}}},
		{"missing shadow entry", render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: vinInputsWGSL, VertexInputs: vinAllInputs, ShadowEntry: "vs_cast"}},
		{"shadow entry without camera", render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: noCamera}},
		{"inputs with instance streams", render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: vinInputsWGSL, VertexInputs: vinAllInputs[:1], InstanceLayouts: []render3d.InstanceStreamLayout{vinInstanceStream}}},
		{"shadow entry with another vertex layout", render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: vinShadowWGSL, Params: vinShadowParams(), VertexLayout: &colored, ShadowEntry: render3d.DefaultShadowEntry}},
	}
	for _, tc := range cases {
		tc.desc.Label = tc.name
		if _, err := render3d.NewCustomMaterial(nil, dev, tc.desc); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
			t.Errorf("%s: NewCustomMaterial error = %v, want ErrInvalidCustomMaterial", tc.name, err)
		}
		if err := render3d.CompileCheckDesc(tc.desc); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
			t.Errorf("%s: CompileCheckDesc error = %v, want ErrInvalidCustomMaterial", tc.name, err)
		}
	}
	ok := render3d.CustomShaderDesc{Label: "displace", Language: render3d.ShaderWGSL, Source: vinShadowWGSL, VertexInputs: vinAllInputs[:1], Params: vinShadowParams()}
	if err := render3d.CompileCheckDesc(ok); err != nil {
		t.Errorf("CompileCheckDesc of a material with inputs and a shadow entry: %v", err)
	}
	// An instanced material keeps building as before when its source happens to define vs_shadow: the default shadow entry does not apply to it.
	inst, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{Label: "instanced", Language: render3d.ShaderWGSL, Source: render3d.CameraWGSL + noCamera, InstanceLayouts: []render3d.InstanceStreamLayout{vinInstanceStream}})
	if err != nil {
		t.Fatalf("NewCustomMaterial with InstanceLayouts and a vs_shadow entry: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if inst.ShadowEntry() != "" {
		t.Errorf("instanced material ShadowEntry() = %q, want none", inst.ShadowEntry())
	}
}

// vinInstanceStream is one per-instance vec4 at a location no test shader reads.
var vinInstanceStream = render3d.InstanceStreamLayout{Stride: 16, Attributes: []render3d.InstanceAttributeDesc{{Location: 12, Format: gpu.VertexFloat32x4}}}

// vinShadowWGSL moves every vertex by material.offset times its uv1.x in both its main and its shadow vertex stage, so the shadow entry sees the vertex inputs and the material parameters the main pass does.
const vinShadowWGSL = render3d.CameraWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}
fn displaced(in: VertexIn) -> vec4<f32> {
	return vec4<f32>(in.pos + material.offset.xyz * in.uv1.x, 1.0);
}
@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}
@vertex
fn vs_shadow(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0);
}
`

func vinShadowParams() []render3d.ShaderParamDesc {
	return []render3d.ShaderParamDesc{{Name: "offset", Kind: render3d.ParamVec4}}
}

// vinReadDepth reads a Depth32Float texture back.
func vinReadDepth(t *testing.T, dev *gpu.Device, tex *gpu.Texture) []float32 {
	t.Helper()
	return render3d.DecodeDepth32Float(vinReadTexture(t, dev, tex))
}

// vinReadTexture reads a texture's bytes back.
func vinReadTexture(t *testing.T, dev *gpu.Device, tex *gpu.Texture) []byte {
	t.Helper()
	d := tex.Desc()
	var raw []byte
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		raw = append([]byte(nil), b...)
	})
	return raw
}

// vinWritten returns the indices of the depth texels a caster wrote.
func vinWritten(depth []float32) []int {
	var out []int
	for i, d := range depth {
		if d < 1 {
			out = append(out, i)
		}
	}
	return out
}

// TestCustomMaterialShadowEntryCastsDisplacedShadow draws a plane whose material moves it sideways in its vertex stage into every shadow map type (#4247). Through DrawCustomCaster its shadow entry writes the same texels as the rest-pose DrawCaster while the offset is zero and moves them with the offset; for the directional light, a ground point under the moved plane falls into shadow and the one under its rest position comes out of it. A material without a shadow entry is refused, and opaque casters drawn afterwards still write what they did.
func TestCustomMaterialShadowEntryCastsDisplacedShadow(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "displace",
		Language:     render3d.ShaderWGSL,
		Source:       vinShadowWGSL,
		Params:       vinShadowParams(),
		VertexInputs: vinAllInputs[:1],
		DepthFormat:  gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	plain, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:    "no-shadow-entry",
		Language: render3d.ShaderWGSL,
		Source:   render3d.CameraWGSL + "@vertex\nfn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {\n\treturn camera.view_proj * vec4<f32>(pos, 1.0);\n}\n@fragment\nfn fs_main() -> @location(0) vec4<f32> {\n\treturn vec4<f32>(1.0);\n}\n",
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial without shadow entry: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close(); _ = plain.Close() })
	if mat.ShadowEntry() != render3d.DefaultShadowEntry || plain.ShadowEntry() != "" {
		t.Fatalf("ShadowEntry() = %q and %q, want %q and none", mat.ShadowEntry(), plain.ShadowEntry(), render3d.DefaultShadowEntry)
	}

	// A 1 m plane, its vertices already where it hangs: 1 m above the ground for the downward lights and 2 m above the spot and point lights at the origin.
	plane := func(y float32) render3d.Mesh {
		up := math3d.Vec3Up()
		one := math3d.Vec2{X: 1}
		return render3d.Mesh{
			Positions: []math3d.Vec3{{X: -0.5, Y: y, Z: -0.5}, {X: 0.5, Y: y, Z: -0.5}, {X: 0.5, Y: y, Z: 0.5}, {X: -0.5, Y: y, Z: 0.5}},
			Normals:   []math3d.Vec3{up, up, up, up},
			UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
			UV2s:      []math3d.Vec2{one, one, one, one},
			Indices:   []uint32{0, 2, 1, 0, 3, 2},
		}
	}
	upload := func(m render3d.Mesh) (*render3d.GPUMesh, *render3d.GPUVertexInputs) {
		g, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		in, err := render3d.UploadVertexInputs(nil, dev, vinAllInputs[:1], render3d.VertexInputSource{Mesh: m}, render3d.MeshUpload{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = g.Close(); _ = in.Close() })
		return g, in
	}
	high, highIn := upload(plane(1))
	low, lowIn := upload(plane(2))

	dir, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{Resolution: 64, CullMode: gpu.CullBack})
	if err != nil {
		t.Fatal(err)
	}
	dirCfg := render3d.DefaultDirectionalShadowConfig()
	dirCfg.Direction = math3d.Vec3{Y: -1}
	dirCfg.OrthoSize = 8
	dirCfg.Resolution = 64
	dirCfg.PCFKernel = render3d.ShadowFilterHard
	if _, err := dir.Update(dev, dirCfg); err != nil {
		t.Fatal(err)
	}
	csmCfg := render3d.DefaultCSMConfig()
	csmCfg.Resolution = 64
	csm, err := render3d.NewCascadedShadowMap(nil, dev, csmCfg)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5}, math3d.DegToRad(60), 1, 0.5, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	frame := render3d.FitCascadesFromCamera(cam, math3d.Vec3{Y: -1}, csm.Config())
	spotLight := render3d.SpotLight{Direction: math3d.Vec3{Y: 1}, Range: 10, Intensity: 1, OuterConeAngle: math3d.DegToRad(60)}
	spot, err := render3d.NewSpotShadowMap(nil, dev, render3d.SpotShadowConfig{Resolution: 64})
	if err != nil {
		t.Fatal(err)
	}
	if err := spot.Update(dev, spotLight); err != nil {
		t.Fatal(err)
	}
	atlas, err := render3d.NewSpotShadowAtlas(nil, dev, render3d.SpotShadowConfig{Resolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := atlas.Update(dev, []render3d.SpotLight{spotLight}); err != nil {
		t.Fatal(err)
	}
	point, err := render3d.NewPointShadowMap(nil, dev, render3d.PointShadowConfig{FaceResolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := point.Update(dev, render3d.PointLight{Range: 10, Intensity: 1}); err != nil {
		t.Fatal(err)
	}
	pointAtlas, err := render3d.NewPointShadowAtlas(nil, dev, render3d.PointShadowConfig{FaceResolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := pointAtlas.Update(dev, []render3d.PointLight{{Range: 10, Intensity: 1}}); err != nil {
		t.Fatal(err)
	}
	vsm, err := render3d.NewVSMShadowMap(nil, dev, render3d.VSMShadowConfig{Resolution: 64, CullMode: gpu.CullBack})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vsm.Update(dev, render3d.DirectionalLight{Direction: math3d.Vec3{Y: -1}, Intensity: 1}, dirCfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dir.Close()
		_ = csm.Close()
		_ = spot.Close()
		_ = atlas.Close()
		_ = point.Close()
		_ = pointAtlas.Close()
		_ = vsm.Close()
	})

	type caster struct {
		rest   func(*render3d.GPUMesh) bool
		custom func(render3d.CustomCaster) bool
	}
	targets := []struct {
		name   string
		mesh   *render3d.GPUMesh
		inputs *render3d.GPUVertexInputs
		shift  float32
		record func(enc *gpu.Encoder, draw func(caster))
		depth  func() []float32
		// moments reads a color target the map writes next to depth, or is nil.
		moments func() []byte
	}{
		{
			name: "directional", mesh: high, inputs: highIn, shift: 2,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				pass := dir.BeginShadowPass(dev, enc)
				draw(caster{
					rest: func(m *render3d.GPUMesh) bool {
						return dir.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
					},
					custom: func(c render3d.CustomCaster) bool {
						return dir.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
					},
				})
				pass.End()
			},
			depth: func() []float32 { return vinReadDepth(t, dev, dir.DepthTexture()) },
		},
		{
			name: "cascades", mesh: high, inputs: highIn, shift: 1,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				if err := csm.Update(dev, frame); err != nil {
					t.Fatal(err)
				}
				for i := range csm.CascadeCount() {
					pass := csm.BeginCascadePass(enc, i)
					draw(caster{
						rest: func(m *render3d.GPUMesh) bool { return csm.DrawCaster(pass, m, math3d.Mat4Identity()) },
						custom: func(c render3d.CustomCaster) bool {
							return csm.DrawCustomCaster(pass, c, render3d.ShadowOn)
						},
					})
					pass.End()
				}
			},
			depth: func() []float32 { return vinReadDepth(t, dev, csm.DepthTexture()) },
		},
		{
			name: "spot", mesh: low, inputs: lowIn, shift: 0.5,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				pass := spot.BeginShadowPass(dev, enc)
				draw(caster{
					rest: func(m *render3d.GPUMesh) bool {
						return spot.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
					},
					custom: func(c render3d.CustomCaster) bool {
						return spot.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
					},
				})
				pass.End()
			},
			depth: func() []float32 { return vinReadDepth(t, dev, spot.DepthTexture()) },
		},
		{
			name: "spot atlas", mesh: low, inputs: lowIn, shift: 0.5,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				pass := atlas.BeginTilePass(dev, enc, 0)
				draw(caster{
					rest: func(m *render3d.GPUMesh) bool {
						return atlas.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
					},
					custom: func(c render3d.CustomCaster) bool {
						return atlas.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
					},
				})
				pass.End()
			},
			depth: func() []float32 { return vinReadDepth(t, dev, atlas.DepthTexture()) },
		},
		{
			name: "point", mesh: low, inputs: lowIn, shift: 0.5,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
					pass := point.BeginFacePass(dev, enc, face)
					draw(caster{
						rest: func(m *render3d.GPUMesh) bool {
							return point.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
						},
						custom: func(c render3d.CustomCaster) bool {
							return point.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
						},
					})
					pass.End()
				}
			},
			depth: func() []float32 { return vinReadDepth(t, dev, point.DepthTexture()) },
		},
		{
			name: "point atlas", mesh: low, inputs: lowIn, shift: 0.5,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
					pass := pointAtlas.BeginTileFacePass(dev, enc, 0, face)
					draw(caster{
						rest: func(m *render3d.GPUMesh) bool {
							return pointAtlas.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
						},
						custom: func(c render3d.CustomCaster) bool {
							return pointAtlas.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
						},
					})
					pass.End()
				}
			},
			depth: func() []float32 { return vinReadDepth(t, dev, pointAtlas.DepthTexture()) },
		},
		{
			name: "variance", mesh: high, inputs: highIn, shift: 2,
			record: func(enc *gpu.Encoder, draw func(caster)) {
				pass := vsm.BeginShadowPass(dev, enc)
				draw(caster{
					rest: func(m *render3d.GPUMesh) bool {
						return vsm.DrawCasterWithMode(pass, m, math3d.Mat4Identity(), render3d.ShadowDoubleSided)
					},
					custom: func(c render3d.CustomCaster) bool {
						return vsm.DrawCustomCaster(pass, c, render3d.ShadowDoubleSided, false)
					},
				})
				pass.End()
			},
			depth:   func() []float32 { return vinReadDepth(t, dev, vsm.DepthTexture()) },
			moments: func() []byte { return vinReadTexture(t, dev, vsm.MomentTexture()) },
		},
	}

	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			// render records draw in every pass of the map, requiring each call to draw, and returns the depth texels written.
			render := func(draw func(caster) bool) []int {
				t.Helper()
				enc := dev.BeginEncoder()
				tg.record(enc, func(c caster) {
					if !draw(c) {
						t.Fatal("caster refused")
					}
				})
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				return vinWritten(tg.depth())
			}
			setOffset := func(x float32) {
				if err := mat.SetVec4("offset", math3d.Vec4{X: x}); err != nil {
					t.Fatal(err)
				}
				if err := mat.Sync(dev); err != nil {
					t.Fatal(err)
				}
			}
			rest := render(func(c caster) bool { return c.rest(tg.mesh) })
			if len(rest) < 12 {
				t.Fatalf("rest-pose plane wrote %d depth texels, want at least 12", len(rest))
			}
			var restMoments []byte
			if tg.moments != nil {
				restMoments = tg.moments()
			}
			setOffset(0)
			still := render(func(c caster) bool {
				return c.custom(render3d.CustomCaster{Material: mat, Mesh: tg.mesh, Inputs: tg.inputs})
			})
			if !slices.Equal(still, rest) {
				t.Errorf("shadow entry with zero offset wrote %d texels, not the %d the rest pose wrote", len(still), len(rest))
			}
			if tg.moments != nil && !bytes.Equal(tg.moments(), restMoments) {
				t.Error("shadow entry with zero offset wrote other depth moments than the rest pose")
			}
			setOffset(tg.shift)
			moved := render(func(c caster) bool {
				return c.custom(render3d.CustomCaster{Material: mat, Mesh: tg.mesh, Inputs: tg.inputs})
			})
			if len(moved) == 0 || slices.Equal(moved, rest) {
				t.Errorf("shadow entry with offset %g wrote %d texels, want a moved shadow", tg.shift, len(moved))
			}
			if tg.name == "directional" {
				grid := render3d.ShadowDepthGrid{Width: 64, Height: 64, Depths: tg.depth()}
				u := dir.Uniforms()
				up := math3d.Vec3Up()
				under := render3d.EvaluateDirectionalShadow(math3d.Vec3{X: tg.shift}, up, u, grid)
				vacated := render3d.EvaluateDirectionalShadow(math3d.Vec3{}, up, u, grid)
				if !(under <= 0.01) || !(vacated >= 0.99) {
					t.Errorf("ground visibility under the moved plane %g and under its rest position %g, want 0 and 1", under, vacated)
				}
			}
			// Opaque casters drawn after a custom one still use their own pipeline and slot.
			mixed := render(func(c caster) bool {
				return c.custom(render3d.CustomCaster{Material: mat, Mesh: tg.mesh, Inputs: tg.inputs}) && c.rest(tg.mesh)
			})
			if len(mixed) <= len(rest) {
				t.Errorf("rest-pose plane drawn after the moved one left %d texels written, want more than its own %d", len(mixed), len(rest))
			}
			enc := dev.BeginEncoder()
			tg.record(enc, func(c caster) {
				if c.custom(render3d.CustomCaster{Material: plain, Mesh: tg.mesh}) {
					t.Error("material without a shadow entry was drawn as a custom caster")
				}
				if c.custom(render3d.CustomCaster{Material: mat, Mesh: tg.mesh}) {
					t.Error("custom caster without the material's vertex inputs was drawn")
				}
			})
			dev.Submit(enc.Finish())
			sr.WaitIdle()
		})
	}
}

// vinFrameShadowWGSL moves every vertex by material.offset times frame.time in its shadow entry, so the shadow moves only when the caster binds the frame block and the instance's offset.
const vinFrameShadowWGSL = `
@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return camera.view_proj * vec4<f32>(pos, 1.0);
}
@vertex
fn vs_shadow(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return camera.view_proj * vec4<f32>(pos + material.offset.xyz * frame.time, 1.0);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(1.0);
}
`

// TestCustomMaterialShadowEntryReadsFrameAndInstance checks that a shadow entry of a Frame material reads the caster's frame block and, through CustomCaster.Instance, the instance's parameters rather than the material's (#4247): its shadow lands where a rest-pose caster moved by offset times time does. A Frame material without a frame buffer, and an instance of another material, are refused.
func TestCustomMaterialShadowEntryReadsFrameAndInstance(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	frameBuf, err := render3d.NewFrameBuffer(nil, dev, camBuf)
	if err != nil {
		t.Fatal(err)
	}
	frameBuf.Write(render3d.FrameUniform{Time: 2})
	desc := render3d.CustomShaderDesc{
		Label:        "frame-shadow",
		Language:     render3d.ShaderWGSL,
		Source:       vinFrameShadowWGSL,
		Params:       vinShadowParams(),
		CameraLayout: frameBuf.Layout(),
		Frame:        true,
		DepthFormat:  gpu.FormatDepth24Plus,
	}
	if err := render3d.CompileCheckDesc(desc); err != nil {
		t.Fatalf("CompileCheckDesc: %v", err)
	}
	mat, err := render3d.NewCustomMaterial(nil, dev, desc)
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	other, err := render3d.NewCustomMaterial(nil, dev, desc)
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	inst, err := mat.NewInstance(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	otherInst, err := other.NewInstance(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	// The material's own offset stays zero; only the instance moves the shadow, by 0.75 * 2 = 1.5 m.
	if err := inst.SetVec4("offset", math3d.Vec4{X: 0.75}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []interface{ Sync(*gpu.Device) error }{mat, inst, otherInst} {
		if err := s.Sync(dev); err != nil {
			t.Fatal(err)
		}
	}

	up := math3d.Vec3Up()
	plane, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.5, Y: 1, Z: -0.5}, {X: 0.5, Y: 1, Z: -0.5}, {X: 0.5, Y: 1, Z: 0.5}, {X: -0.5, Y: 1, Z: 0.5}},
		Normals:   []math3d.Vec3{up, up, up, up},
		UVs:       make([]math3d.Vec2, 4),
		Indices:   []uint32{0, 2, 1, 0, 3, 2},
	}, render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{Resolution: 64, CullMode: gpu.CullBack})
	if err != nil {
		t.Fatal(err)
	}
	cfg := render3d.DefaultDirectionalShadowConfig()
	cfg.Direction = math3d.Vec3{Y: -1}
	cfg.OrthoSize = 8
	cfg.Resolution = 64
	if _, err := dir.Update(dev, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dir.Close()
		_ = plane.Close()
		_ = inst.Close()
		_ = otherInst.Close()
		_ = mat.Close()
		_ = other.Close()
		_ = frameBuf.Close()
		_ = camBuf.Close()
	})

	render := func(draw func(*gpu.RenderPass) bool) []int {
		t.Helper()
		enc := dev.BeginEncoder()
		pass := dir.BeginShadowPass(dev, enc)
		ok := draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		if !ok {
			t.Fatal("caster refused")
		}
		return vinWritten(vinReadDepth(t, dev, dir.DepthTexture()))
	}
	want := render(func(pass *gpu.RenderPass) bool {
		return dir.DrawCasterWithMode(pass, plane, math3d.Translate(math3d.Vec3{X: 1.5}), render3d.ShadowDoubleSided)
	})
	got := render(func(pass *gpu.RenderPass) bool {
		return dir.DrawCustomCaster(pass, render3d.CustomCaster{Material: mat, Instance: inst, Mesh: plane, Frame: frameBuf}, render3d.ShadowDoubleSided, false)
	})
	if len(want) < 12 || !slices.Equal(got, want) {
		t.Errorf("shadow entry with the instance's offset at time 2 wrote %d texels, want the %d of the plane moved 1.5 m", len(got), len(want))
	}

	enc := dev.BeginEncoder()
	pass := dir.BeginShadowPass(dev, enc)
	if dir.DrawCustomCaster(pass, render3d.CustomCaster{Material: mat, Mesh: plane}, render3d.ShadowDoubleSided, false) {
		t.Error("Frame material drawn without a frame buffer")
	}
	if dir.DrawCustomCaster(pass, render3d.CustomCaster{Material: mat, Instance: otherInst, Mesh: plane, Frame: frameBuf}, render3d.ShadowDoubleSided, false) {
		t.Error("custom caster drawn with an instance of another material")
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
}
