package render3d

import (
	"bytes"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// CustomMaterialInstance is a set of uniform parameter values for a [CustomMaterial]: it draws with the material's pipeline and textures but binds its own uniform buffer, so objects that share one compiled material can each carry their own values, such as a playback offset, a dissolve amount or a team color, without a pipeline of their own.
//
// It starts with the material's values when created and keeps its own afterwards; Reset copies the material's current values again. Textures and storage buffers stay the material's: the instance follows [CustomMaterial.SetTexture] and [CustomMaterial.SetStorageBuffer] at its next Sync. Its uniform buffer and bind group belong to the scope passed to [CustomMaterial.NewInstance] and are released with it, or earlier by Close, and closing the material makes it invalid. Call Sync before drawing whenever its values or the material's textures changed.
type CustomMaterialInstance struct {
	mat   *CustomMaterial
	scope *core.Scope
	// data is the instance's CPU-side uniform block and uploaded the copy its buffer holds.
	data, uploaded []byte
	buf            *gpu.Buffer
	// group is the instance's @group(1) bind group with the material textures, samplers and storage buffers it binds.
	group  customBindGroup
	closed bool
}

// NewInstance creates an instance of m's uniform parameters with m's current values, its uniform buffer and its bind group, owned by cx. It returns an error wrapping [ErrInvalidCustomMaterial] when m is nil, closed or declares no uniform parameter, since an instance varies only those.
func (m *CustomMaterial) NewInstance(cx *core.Scope, dev *gpu.Device) (*CustomMaterialInstance, error) {
	if !m.Valid() {
		return nil, &CustomMaterialError{Message: "material is nil, closed or invalid"}
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if m.layout.UniformSize == 0 || m.matLayout == nil {
		return nil, &CustomMaterialError{Material: m.label, Message: "material declares no uniform parameter to vary per instance"}
	}
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    customMatLabel(m.label, "instance-uniforms"),
		Size:     uint64(m.layout.UniformSize),
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     slices.Clone(m.uniformData),
		Retained: m.retained,
	})
	if err != nil {
		return nil, err
	}
	bg, err := m.createBindGroupFor(dev, cx, buf, "instance")
	if err != nil {
		_ = buf.Close()
		return nil, err
	}
	return &CustomMaterialInstance{
		mat:      m,
		scope:    cx,
		data:     slices.Clone(m.uniformData),
		uploaded: slices.Clone(m.uniformData),
		buf:      buf,
		group:    customBindGroup{tex: slices.Clone(m.boundTex), samp: slices.Clone(m.boundSamp), storage: slices.Clone(m.boundStorage), bg: bg},
	}, nil
}

// check returns the error a write to a nil or closed instance reports.
func (i *CustomMaterialInstance) check() error {
	if i == nil || i.closed {
		return &CustomMaterialError{Message: "material instance is nil or closed"}
	}
	return nil
}

// SetFloat sets the instance's value of a declared [ParamFloat] parameter.
func (i *CustomMaterialInstance) SetFloat(name string, v float32) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeFloat(i.data, name, v)
	return err
}

// SetVec2 sets the instance's value of a declared [ParamVec2] parameter.
func (i *CustomMaterialInstance) SetVec2(name string, v math3d.Vec2) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeVec2(i.data, name, v)
	return err
}

// SetVec3 sets the instance's value of a declared [ParamVec3] parameter.
func (i *CustomMaterialInstance) SetVec3(name string, v math3d.Vec3) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeVec3(i.data, name, v)
	return err
}

// SetVec4 sets the instance's value of a declared [ParamVec4] or [ParamColor] parameter.
func (i *CustomMaterialInstance) SetVec4(name string, v math3d.Vec4) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeVec4(i.data, name, v)
	return err
}

// SetColor sets the instance's value of a declared [ParamColor] parameter from an sRGB [core.Color], as [CustomMaterial.SetColor] does.
func (i *CustomMaterialInstance) SetColor(name string, c core.Color) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeColor(i.data, name, c)
	return err
}

// SetInt sets the instance's value of a declared [ParamInt] parameter.
func (i *CustomMaterialInstance) SetInt(name string, v int32) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeInt(i.data, name, v)
	return err
}

// SetBool sets the instance's value of a declared [ParamBool] parameter.
func (i *CustomMaterialInstance) SetBool(name string, v bool) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeBool(i.data, name, v)
	return err
}

// SetMat3 sets the instance's value of a declared [ParamMat3] parameter.
func (i *CustomMaterialInstance) SetMat3(name string, v math3d.Mat3) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeMat3(i.data, name, v)
	return err
}

// SetMat4 sets the instance's value of a declared [ParamMat4] parameter.
func (i *CustomMaterialInstance) SetMat4(name string, v math3d.Mat4) error {
	if err := i.check(); err != nil {
		return err
	}
	_, err := i.mat.writeMat4(i.data, name, v)
	return err
}

// ApplyMap validates and applies a batch of named uniform parameters atomically, accepting the values [CustomMaterial.ApplyMap] does. A texture or [ParamStorageBuffer] key is refused, since textures and storage buffers belong to the material; on any error no value changes.
func (i *CustomMaterialInstance) ApplyMap(values map[string]any) error {
	if err := i.check(); err != nil {
		return err
	}
	m := i.mat
	if m.closed {
		return &CustomMaterialError{Message: "material is nil or closed"}
	}
	ops, err := m.parseParamOps(values)
	if err != nil {
		return err
	}
	for _, op := range ops {
		switch {
		case op.kind.IsTexture():
			return &CustomMaterialError{Material: m.label, Param: m.params[op.idx].Name, Message: "a texture belongs to the material; set it with CustomMaterial.SetTexture"}
		case op.kind == ParamStorageBuffer:
			return &CustomMaterialError{Material: m.label, Param: m.params[op.idx].Name, Message: "a storage buffer belongs to the material; set it with CustomMaterial.SetStorageBuffer"}
		}
	}
	for _, op := range ops {
		m.writeUniformOp(i.data, op)
	}
	return nil
}

// Reset sets every value of the instance to the material's current one.
func (i *CustomMaterialInstance) Reset() {
	if i == nil || i.closed {
		return
	}
	copy(i.data, i.mat.uniformData)
}

// Material returns the material the instance belongs to.
func (i *CustomMaterialInstance) Material() *CustomMaterial {
	if i == nil {
		return nil
	}
	return i.mat
}

// UniformBytes returns a copy of the instance's CPU-side std140 uniform block, laid out as the material's.
func (i *CustomMaterialInstance) UniformBytes() []byte {
	if i == nil {
		return nil
	}
	return slices.Clone(i.data)
}

// Sync uploads the instance's values when they differ from the ones its buffer holds and, when the material's textures, samplers or storage buffers changed since the instance last bound them, rebuilds its bind group. When nothing changed it returns nil without allocating.
func (i *CustomMaterialInstance) Sync(dev *gpu.Device) error {
	if err := i.check(); err != nil {
		return err
	}
	m := i.mat
	rebind := !slices.Equal(i.group.tex, m.boundTex) || !slices.Equal(i.group.samp, m.boundSamp) || !slices.Equal(i.group.storage, m.boundStorage) || !i.group.live()
	upload := !bytes.Equal(i.data, i.uploaded)
	if !rebind && !upload {
		return nil
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if !m.Valid() || !i.buf.Valid() {
		return &CustomMaterialError{Material: m.label, Message: "material instance resources are not valid"}
	}
	if upload {
		dev.WriteBuffer(i.buf, 0, i.data)
		copy(i.uploaded, i.data)
	}
	if rebind {
		bg, err := m.createBindGroupFor(dev, i.scope, i.buf, "instance")
		if err != nil {
			return err
		}
		_ = i.group.bg.Close()
		i.group = customBindGroup{tex: slices.Clone(m.boundTex), samp: slices.Clone(m.boundSamp), storage: slices.Clone(m.boundStorage), bg: bg}
	}
	return nil
}

// Bind sets the material's pipeline and binds the instance's @group(1) bind group on pass; the caller binds the other groups, as for [CustomMaterial.Bind]. It records nothing when the instance is invalid.
func (i *CustomMaterialInstance) Bind(pass *gpu.RenderPass) {
	if pass == nil || !i.Valid() {
		return
	}
	pass.SetPipeline(i.mat.pipeline)
	pass.SetBindGroup(CustomMaterialGroup, i.group.bg)
}

// Draw binds the instance on pass and draws mesh. It records nothing if either the instance or mesh is invalid, or the material declares [CustomShaderDesc].VertexInputs, which [CustomMaterialInstance.DrawWithInputs] draws.
func (i *CustomMaterialInstance) Draw(pass *gpu.RenderPass, mesh *GPUMesh) {
	if pass == nil || !i.Valid() || !mesh.Valid() || len(i.mat.vertexInputs) > 0 {
		return
	}
	i.Bind(pass)
	mesh.Draw(pass)
}

// DrawWithInputs is [CustomMaterial.DrawWithInputs] with the instance's parameters: it binds the instance and inputs at [VertexInputSlot] and draws mesh, recording nothing when the instance, mesh or inputs is invalid or inputs do not hold the material's inputs for mesh. A material without inputs takes nil inputs and draws as Draw does.
func (i *CustomMaterialInstance) DrawWithInputs(pass *gpu.RenderPass, mesh *GPUMesh, inputs *GPUVertexInputs) {
	if pass == nil || !i.Valid() || !mesh.Valid() || !i.mat.inputsMatch(mesh, inputs) {
		return
	}
	i.Bind(pass)
	drawMeshWithInputs(pass, mesh, inputs)
}

// Valid reports whether the instance and its material are open and their GPU resources belong to a live device.
func (i *CustomMaterialInstance) Valid() bool {
	return i != nil && !i.closed && i.mat.Valid() && i.buf.Valid() && i.group.bg.Valid()
}

// ByteSize returns the GPU memory the instance owns, its uniform buffer, in bytes.
func (i *CustomMaterialInstance) ByteSize() uint64 {
	if i == nil || i.closed {
		return 0
	}
	return uint64(len(i.data))
}

// Close releases the instance's bind group and uniform buffer now rather than with the owning scope. It is safe to call on a nil receiver or more than once.
func (i *CustomMaterialInstance) Close() error {
	if i == nil || i.closed {
		return nil
	}
	i.closed = true
	err := i.group.bg.Close()
	if cerr := i.buf.Close(); err == nil {
		err = cerr
	}
	return err
}
