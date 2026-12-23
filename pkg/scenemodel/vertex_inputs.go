package scenemodel

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// meshVertexInputs is one custom material's vertex input buffer for a sharedMesh: parts sharing the mesh whose materials declare the same inputs, in the same order, share it.
type meshVertexInputs struct {
	inputs []render3d.VertexInput
	gpu    *render3d.GPUVertexInputs
}

// vertexInputsFor returns sm's buffer of inputs, or nil when sm has none or inputs is empty.
func (sm *sharedMesh) vertexInputsFor(inputs []render3d.VertexInput) *render3d.GPUVertexInputs {
	if sm == nil || len(inputs) == 0 {
		return nil
	}
	for _, vi := range sm.vertexInputs {
		if slices.Equal(vi.inputs, inputs) {
			return vi.gpu
		}
	}
	return nil
}

// materialVertexInputs returns the vertex inputs mat's custom shader declares, or nil.
func materialVertexInputs(mat *Material) []render3d.VertexInput {
	if mat == nil || mat.Shader == nil {
		return nil
	}
	return mat.Shader.VertexInputs
}

// attachPartVertexInputs uploads, for each mesh slot a part draws (its own and its LODs'), the vertex inputs its custom material declares, unless the slot already holds them.
func (r *Renderer) attachPartVertexInputs(obj string, p *Part, meshSlot uint32, lodSlots []uint32) error {
	inputs := materialVertexInputs(&p.Material)
	if len(inputs) == 0 {
		return nil
	}
	if err := r.attachVertexInputs(obj, meshSlot, inputs, p.Mesh, p.VertexColors, p.Skin); err != nil {
		return err
	}
	for li, slot := range lodSlots {
		if li >= len(p.LODs) {
			break
		}
		lv := &p.LODs[li]
		skin := lv.Skin
		if skin == nil && slot == meshSlot {
			skin = p.Skin
		}
		if err := r.attachVertexInputs(obj, slot, inputs, lv.Mesh, lv.VertexColors, skin); err != nil {
			return err
		}
	}
	return nil
}

// attachVertexInputs uploads inputs for mesh into the mesh slot, reading color0 from colors when mesh carries no LinearColors and joints0 and weights0 from skin. The buffer lives until the slot is released (releaseVertexInputs).
func (r *Renderer) attachVertexInputs(obj string, slot uint32, inputs []render3d.VertexInput, mesh render3d.Mesh, colors []math3d.Vec4, skin *PartSkin) error {
	if int(slot) >= len(r.meshes) {
		return nil
	}
	sm := r.meshes[slot]
	if sm == nil || sm.vertexInputsFor(inputs) != nil {
		return nil
	}
	src := render3d.VertexInputSource{Mesh: mesh}
	if len(src.Mesh.LinearColors) != len(mesh.Positions) && len(colors) == len(mesh.Positions) {
		src.Mesh.LinearColors = colors
	}
	if skin != nil {
		src.Joints, src.Weights = skin.Joints, skin.Weights
	}
	g, err := render3d.UploadVertexInputs(nil, r.dev, inputs, src, render3d.MeshUpload{
		Label:    fmt.Sprintf("%s.mesh.%d", r.label, slot),
		Retained: r.opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: object %q vertex inputs: %w", obj, err)
	}
	sm.vertexInputs = append(sm.vertexInputs, meshVertexInputs{inputs: slices.Clone(inputs), gpu: g})
	r.residentBufferBytes += g.ByteSize()
	return nil
}

// releaseVertexInputs closes every vertex input buffer sm holds.
func (r *Renderer) releaseVertexInputs(sm *sharedMesh) {
	for _, vi := range sm.vertexInputs {
		r.residentBufferBytes -= min(r.residentBufferBytes, vi.gpu.ByteSize())
		_ = vi.gpu.Close()
	}
	sm.vertexInputs = nil
}

// shadowCustomCaster returns the caster item it casts its shadow with through its custom material's shadow entry (render3d.CustomShaderDesc.ShadowEntry): the material variant and per-object parameter instance the main pass draws it with, gm, the vertex inputs of the mesh it draws and the frame block, after binding on pass the part's draw group and the material's group 3, which the entry's pipeline shares with the main pass: its decals, or for a shader calling the scene include the scene bind group without the shadow maps. ok is false, and pass is left alone, when the item's material has no shadow entry or that scene bind group cannot be built, so the item casts through the shadow map's own shader as before.
func (r *Renderer) shadowCustomCaster(pass *gpu.RenderPass, it *render3d.DrawItem, gm *render3d.GPUMesh) (c render3d.CustomCaster, ok bool) {
	if gm == nil || int(it.MaterialID) >= len(r.materials) || int(it.MeshID) >= len(r.meshes) {
		return c, false
	}
	sm := r.materials[it.MaterialID]
	if sm == nil || sm.custom == nil || sm.state != resReady || sm.custom.ShadowEntry() == "" {
		return c, false
	}
	pr := r.partRecordFor(it.ID)
	if pr == nil || pr.draw.group == nil {
		return c, false
	}
	cm, _ := r.customMaterialFor(sm, it.PipelineID&mirroredPipeline != 0, false)
	if cm == nil {
		return c, false
	}
	c = render3d.CustomCaster{Material: cm, Mesh: gm, Inputs: r.meshes[it.MeshID].vertexInputsFor(sm.customDesc.VertexInputs), Frame: r.frame}
	if pr.shaderParams {
		if c.Instance = pr.shaderInstanceFor(cm); c.Instance == nil {
			return c, false
		}
	}
	if sm.customScene {
		// The scene bind group holds the shadow maps this pass renders into, so the entry's pipeline, which shares group 3 with the main pass, gets the copy without them.
		if r.sceneCasterGroup == nil || !r.sceneCasterGroup.Valid() {
			bg, err := r.buildSceneBindGroup(nil, r.label+".scene.caster", r.ssaoWhiteTex, true)
			if err != nil {
				return c, false
			}
			if r.sceneCasterGroup != nil {
				_ = r.sceneCasterGroup.Close()
			}
			r.sceneCasterGroup = bg
		}
		pass.SetBindGroup(render3d.PBRDrawGroup, pr.draw.group)
		pass.SetBindGroup(customSceneGroup, r.sceneCasterGroup)
		return c, true
	}
	pass.SetBindGroup(render3d.PBRDrawGroup, pr.draw.group)
	r.bindCustomExtraGroup(pass, sm)
	return c, true
}
