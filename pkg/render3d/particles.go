package render3d

import (
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/gpu"
)

// EmitFromMesh builds an area-weighted 3D particle emission [particles.Shape3D] that spawns particles uniformly across m's triangle surfaces along their outward face normals.
// Empty or degenerate meshes safely fall back to emitting at the emitter origin.
func EmitFromMesh(m Mesh) particles.Shape3D {
	return particles.EmitFromTriangles(m.Positions, m.Indices)
}

// ParticleMeshData adapts m's positions, normals, UVs, and indices for [particles.NewGPUMeshParticles3D].
func ParticleMeshData(m Mesh) particles.MeshData3D {
	return particles.MeshData3D{
		Positions: m.Positions,
		Normals:   m.Normals,
		UVs:       m.UVs,
		Indices:   m.Indices,
	}
}

// UploadParticleInstances packs e's live particles (and any child sub-emitters) into b's reusable scratch storage and uploads them in the 84-byte [InstanceStride] layout for [GPUMesh.DrawInstanced].
func UploadParticleInstances(b *InstanceBuffer, e *particles.Emitter3D) error {
	if !b.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: instance buffer is not valid"}
	}
	if e == nil || e.TotalCount() == 0 {
		b.count = 0
		return nil
	}
	b.scratch = e.AppendMeshInstances(b.scratch[:0])
	return b.UploadBytes(b.scratch)
}

// ParticleStats returns what drawing emitters adds to a frame's [RenderStats], to combine with a plan's through [RenderStats.Add]: their live particles in Particles, those simulated in compute shaders also in GPUParticles, and for each emitter that draws, one transparent instanced draw of two triangles and four vertices per live instance it draws (via DrawIndexedIndirect on the GPU or DrawIndexedInstanced on the CPU). Nil emitters are skipped.
func ParticleStats(emitters ...*particles.SimulatedEmitter3D) RenderStats {
	var s RenderStats
	for _, e := range emitters {
		if e == nil {
			continue
		}
		n := e.Count()
		s.Particles += n
		if e.OnGPU() {
			s.GPUParticles += n
		}
		if inst := e.DrawnInstances(); inst > 0 {
			s.TransparentDraws++
			s.TotalDrawCalls++
			s.Triangles += 2 * uint64(inst)
			s.Vertices += 4 * uint64(inst)
		}
	}
	return s
}
