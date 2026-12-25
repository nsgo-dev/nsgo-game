package lightbake

import "slices"

// ignoringCulling returns scene with its single-sided materials traced from both sides. solids leaves out the transmissive ones, which RenderCamera already traces from both sides to follow light through the solid they bound.
func (scene *Scene) ignoringCulling(solids bool) *Scene {
	out := *scene
	out.Meshes = slices.Clone(scene.Meshes)
	for i := range out.Meshes {
		m := &out.Meshes[i].Material
		if m.DoubleSided || (solids && m.Transmission > 0 && !m.Unlit) {
			continue
		}
		m.DoubleSided, m.unculled = true, true
	}
	return &out
}

// closed reports whether m was authored single-sided, so that its mesh can bound a solid.
func (m *Material) closed() bool { return !m.DoubleSided || m.unculled }
