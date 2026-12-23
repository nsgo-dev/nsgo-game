package gpuxpbd

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// initParticleState records which particles are pinned, their own wind and damping, and the largest particle radius.
func (s *GPUSoftSim) initParticleState(sw *physics3d.SoftWorld) {
	n := s.nParticles
	s.pinned = make([]bool, n)
	s.particleWind = make([]physics3d.Vec3, n)
	s.particleDamp = make([]float32, n)
	s.maxRadius = 1e-4
	for i := range n {
		p := &sw.Particles[i]
		s.maxRadius = max(s.maxRadius, p.Radius)
		if p.IsPinned() {
			s.pinned[i] = true
			continue
		}
		s.particleWind[i] = p.Wind
		s.particleDamp[i] = p.Damping
		if p.Wind != (physics3d.Vec3{}) || p.Damping != 0 {
			s.driveActive = true
		}
	}
}

// encodeDrive packs each free particle's wind and damping. Pinned particles start with no target, so they stay put until SetPinnedPositions.
func (s *GPUSoftSim) encodeDrive() []byte {
	b := make([]byte, s.nParticles*driveStride)
	for i := range s.nParticles {
		if s.pinned[i] {
			continue
		}
		off := i * driveStride
		w := s.particleWind[i]
		putF32(b[off:], w.X)
		putF32(b[off+4:], w.Y)
		putF32(b[off+8:], w.Z)
		putF32(b[off+12:], s.particleDamp[i])
	}
	return b
}

// SetParticleWind replaces every particle's own wind acceleration, which adds to the shared SetWind acceleration like physics3d.Particle.Wind does in a SoftWorld, for gusts, turbulence or wind that varies across a flag; wind[i] is particle i's. An empty wind clears them all, and pinned particles ignore theirs.
// It returns an error wrapping ErrInvalidConfig and changes nothing when len(wind) is neither 0 nor ParticleCount or a value is not finite. Like SetSphereColliders it takes effect from the next submitted Step.
func (s *GPUSoftSim) SetParticleWind(wind []physics3d.Vec3) error {
	if s == nil || s.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpuxpbd: simulation is closed"}
	}
	if len(wind) != 0 && len(wind) != s.nParticles {
		return fmt.Errorf("%w: SetParticleWind got %d values for %d particles", ErrInvalidConfig, len(wind), s.nParticles)
	}
	for i, w := range wind {
		if !finiteVec(w) {
			return fmt.Errorf("%w: SetParticleWind value %d is not finite", ErrInvalidConfig, i)
		}
	}
	for i := range s.nParticles {
		var w physics3d.Vec3
		if len(wind) > 0 {
			w = wind[i]
		}
		if s.cpuWorld != nil {
			s.cpuWorld.Particles[i].Wind = w
		}
		if s.pinned[i] {
			continue
		}
		s.particleWind[i] = w
		if w != (physics3d.Vec3{}) {
			s.driveActive = true
		}
	}
	if !s.gpuActive || !s.driveActive {
		// An inactive drive buffer already holds zero wind and no damping for every free particle.
		return nil
	}
	// Write only runs of free particles so pin targets already queued for the next Step survive.
	data := s.encodeDrive()
	for start := 0; start < s.nParticles; {
		if s.pinned[start] {
			start++
			continue
		}
		end := start
		for end < s.nParticles && !s.pinned[end] {
			end++
		}
		s.dev.WriteBuffer(s.driveBuf, uint64(start*driveStride), data[start*driveStride:end*driveStride])
		start = end
	}
	return nil
}

// SetPinnedPositions moves pinned particles kinematically, such as cloth attached to an animated body or a moving pole. Over the next Step, particle indices[k] travels in a straight line from where it is to positions[k], an equal part per substep, dragging the cloth with it; a pin given no new position stays where it is. This matches a SoftWorld whose pinned particle has an AnchorConstraint (see physics3d.SoftWorld.AddAnchor) set to the same positions.
// Every index must name a particle that was pinned when NewGPUSoftSim was called; when one is out of range or free, the lengths differ or a position is not finite, it returns an error wrapping ErrInvalidConfig and changes nothing. When an index repeats, its last position wins. Like SetSphereColliders it takes effect from the next submitted Step.
func (s *GPUSoftSim) SetPinnedPositions(indices []int, positions []physics3d.Vec3) error {
	if s == nil || s.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpuxpbd: simulation is closed"}
	}
	if len(indices) != len(positions) {
		return fmt.Errorf("%w: SetPinnedPositions got %d indices and %d positions", ErrInvalidConfig, len(indices), len(positions))
	}
	for k, i := range indices {
		if i < 0 || i >= s.nParticles {
			return fmt.Errorf("%w: SetPinnedPositions index %d is out of range [0, %d)", ErrInvalidConfig, i, s.nParticles)
		}
		if !s.pinned[i] {
			return fmt.Errorf("%w: SetPinnedPositions particle %d is not pinned", ErrInvalidConfig, i)
		}
		if !finiteVec(positions[k]) {
			return fmt.Errorf("%w: SetPinnedPositions position %d is not finite", ErrInvalidConfig, k)
		}
	}
	if len(indices) == 0 {
		return nil
	}
	if !s.gpuActive {
		s.setCPUPins(indices, positions)
		return nil
	}
	s.driveActive = true
	order := make([]int, len(indices))
	for k := range order {
		order[k] = k
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(indices[a], indices[b]) })
	substeps := float32(s.substeps)
	var run []byte
	runStart, runEnd := -1, -1
	flush := func() {
		if len(run) > 0 {
			s.dev.WriteBuffer(s.driveBuf, uint64(runStart*driveStride), run)
		}
		run = nil
	}
	for j, k := range order {
		i := indices[k]
		if j+1 < len(order) && indices[order[j+1]] == i {
			// A later occurrence of the same index wins.
			continue
		}
		if i != runEnd {
			flush()
			runStart = i
		}
		var e [driveStride]byte
		p := positions[k]
		putF32(e[0:], p.X)
		putF32(e[4:], p.Y)
		putF32(e[8:], p.Z)
		putF32(e[12:], substeps)
		run = append(run, e[:]...)
		runEnd = i + 1
	}
	flush()
	return nil
}

// setCPUPins drives the fallback's pins with one AnchorConstraint per pinned particle, which SoftWorld moves across the substeps the way the GPU predict pass does.
func (s *GPUSoftSim) setCPUPins(indices []int, positions []physics3d.Vec3) {
	w := s.cpuWorld
	if s.cpuPinAnchor == nil {
		s.cpuPinAnchor = make([]int, s.nParticles)
		for i := range s.cpuPinAnchor {
			s.cpuPinAnchor[i] = -1
		}
	}
	added := false
	for _, i := range indices {
		if s.cpuPinAnchor[i] < 0 {
			s.cpuPinAnchor[i] = w.AddAnchor(i, w.Particles[i].Pos, physics3d.Vec3{}, -1)
			added = true
		}
	}
	if added {
		// A new anchor must start where its particle is, but SnapAnchors snaps every anchor: park the others at their particles, which is where the previous Step left them, and restore their pending targets after.
		pending := make([]physics3d.Vec3, len(w.Anchors))
		for a := range w.Anchors {
			pending[a] = w.Anchors[a].Anchor
			w.Anchors[a].Anchor = w.Particles[w.Anchors[a].Particle].Pos
		}
		w.SnapAnchors()
		for a := range w.Anchors {
			w.Anchors[a].Anchor = pending[a]
		}
	}
	for k, i := range indices {
		w.Anchors[s.cpuPinAnchor[i]].Anchor = positions[k]
	}
}

// cpuPinPaths holds where each fallback anchor starts and ends a Step, for the collider loop that steps the SoftWorld one substep at a time.
type cpuPinPaths struct {
	from, to []physics3d.Vec3
}

func (s *GPUSoftSim) cpuPinPaths() cpuPinPaths {
	w := s.cpuWorld
	if len(w.Anchors) == 0 {
		return cpuPinPaths{}
	}
	p := cpuPinPaths{from: make([]physics3d.Vec3, len(w.Anchors)), to: make([]physics3d.Vec3, len(w.Anchors))}
	for a := range w.Anchors {
		p.from[a] = w.Particles[w.Anchors[a].Particle].Pos
		p.to[a] = w.Anchors[a].Anchor
	}
	return p
}

// substep points every anchor at its position after substep k of n, so the next one-substep Step moves each pin by one equal part.
func (p cpuPinPaths) substep(w *physics3d.SoftWorld, k, n int) {
	if len(p.to) == 0 {
		return
	}
	t := float32(k+1) / float32(n)
	for a := range p.to {
		if k+1 >= n {
			w.Anchors[a].Anchor = p.to[a]
			continue
		}
		w.Anchors[a].Anchor = p.from[a].Add(p.to[a].Sub(p.from[a]).Scale(t))
	}
}

func finiteVec(v physics3d.Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

func finite32(f float32) bool {
	return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0)
}
