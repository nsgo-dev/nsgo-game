package physics3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// AirDensity is the air density in kg/m³ that AeroSurface drag and lift use (sea level, 15 °C).
const AirDensity = 1.225

// aeroTurbulenceWaves is the number of travelling sine waves summed per gust axis.
const aeroTurbulenceWaves = 4

// AeroSurface exposes a triangle surface of a SoftWorld to a wind field w(x, t) = Wind + gust(x, t), the way flags, sails and capes move in air.
//
// When Drag or Lift is positive, Wind is an air velocity in m/s, and every triangle with area A and unit normal n is pushed by the air velocity v relative to the triangle's mean particle velocity: drag ½·AirDensity·Drag·A·|v|·(v·n)·n along the normal and lift ½·AirDensity·Lift·A·|v|·(v·n)·(n − (n·v̂)·v̂) across the flow, each split evenly between the triangle's three particles. A triangle facing the air gets the full drag, one edge-on to it gets none, and the cloth keeps responding to its own motion instead of settling under a constant push. The force a particle receives in one substep is capped so it cannot overshoot the particle's velocity relative to the air.
//
// When Drag and Lift are both zero, Wind is an acceleration in m/s² applied to every unpinned particle of the surface, like SoftWorld.Wind.
//
// Turbulence adds a smooth gust in Wind's units: per axis, the mean of aeroTurbulenceWaves sine waves travelling in seeded directions with seeded wavelengths around TurbulenceScale and frequencies around TurbulenceFrequency, so each axis stays within ±Turbulence. Gusts are sampled once per Step at each particle's position and at SoftWorld.Elapsed, so a run is reproducible for a given Seed and replays identically after restoring the particles and Elapsed.
//
// Triangles with an out-of-range or repeated particle index are skipped, negative coefficients act as zero, and a surface with a non-finite field is ignored.
type AeroSurface struct {
	// Triangles lists the surface's triangles as SoftWorld.Particles index triples (ClothGrid.Triangles for a cloth grid). Tearing does not rewrite it, so copy TearableMesh.Triangles back after TearEdge or TearBrokenConstraints.
	Triangles [][3]int
	// Wind is the mean world-space wind: an air velocity in m/s when Drag or Lift is positive, otherwise an acceleration in m/s².
	Wind Vec3
	// Drag is the dimensionless pressure coefficient normal to each triangle.
	Drag float32
	// Lift is the dimensionless coefficient of the force across the flow.
	Lift float32
	// Turbulence is the largest per-axis gust added to Wind, in Wind's units; 0 disables gusts.
	Turbulence float32
	// TurbulenceFrequency is the typical gust frequency in Hz; <= 0 uses 1.
	TurbulenceFrequency float32
	// TurbulenceScale is the typical gust wavelength in meters; <= 0 uses 1.
	TurbulenceScale float32
	// Seed selects the gust pattern.
	Seed uint64
}

type aeroWave struct {
	k     vec3d   // wave vector in radians per meter
	freq  float64 // temporal frequency in Hz
	phase float64 // initial phase in radians
}

type aeroSurfaceStep struct {
	wind        vec3d
	drag, lift  float64
	aerodynamic bool
	verts       []int      // unique particle indices in first-use order
	tris        [][3]int32 // triangles as indices into verts
	gust        []vec3d    // per verts entry; nil without turbulence
}

// aeroStep holds one Step's wind state for SoftWorld.AeroSurfaces and the per-substep accelerations it produces.
type aeroStep struct {
	surfaces       []aeroSurfaceStep
	accel          []vec3d
	force          []vec3d
	rate           []float64
	anyAerodynamic bool
}

func newAeroStep(sw *SoftWorld) *aeroStep {
	if len(sw.AeroSurfaces) == 0 {
		return nil
	}
	n := len(sw.Particles)
	var slot []int32
	st := &aeroStep{}
	t := sw.Elapsed.Seconds()
	for si := range sw.AeroSurfaces {
		s := &sw.AeroSurfaces[si]
		if !isFiniteVec(s.Wind) || !isFinite32(s.Drag) || !isFinite32(s.Lift) || !isFinite32(s.Turbulence) || !isFinite32(s.TurbulenceFrequency) || !isFinite32(s.TurbulenceScale) || len(s.Triangles) == 0 {
			continue
		}
		if slot == nil {
			slot = make([]int32, n)
			for i := range slot {
				slot[i] = -1
			}
		}
		ss := aeroSurfaceStep{
			wind: toVec3d(s.Wind),
			drag: float64(max(s.Drag, 0)),
			lift: float64(max(s.Lift, 0)),
		}
		ss.aerodynamic = ss.drag > 0 || ss.lift > 0
		for _, tri := range s.Triangles {
			a, b, c := tri[0], tri[1], tri[2]
			if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n || a == b || b == c || a == c {
				continue
			}
			var ts [3]int32
			for k, p := range tri {
				if slot[p] < 0 {
					slot[p] = int32(len(ss.verts))
					ss.verts = append(ss.verts, p)
				}
				ts[k] = slot[p]
			}
			ss.tris = append(ss.tris, ts)
		}
		for _, p := range ss.verts {
			slot[p] = -1
		}
		if len(ss.verts) == 0 {
			continue
		}
		if s.Turbulence > 0 {
			ss.gust = make([]vec3d, len(ss.verts))
			waves := aeroTurbulence(s.Seed, float64(s.TurbulenceFrequency), float64(s.TurbulenceScale))
			// Reduce each wave's temporal phase to one cycle so long runs keep full precision.
			var shift [3][aeroTurbulenceWaves]float64
			for axis := range waves {
				for k, wv := range waves[axis] {
					cycles := float64(wv.freq * t)
					cycles -= math.Floor(cycles)
					shift[axis][k] = wv.phase - float64(2*math.Pi*cycles)
				}
			}
			amp := float64(s.Turbulence) / aeroTurbulenceWaves
			for vi, p := range ss.verts {
				x := toVec3d(sw.Particles[p].Pos)
				var g [3]float64
				for axis := range waves {
					sum := 0.0
					for k, wv := range waves[axis] {
						sum += detmath.Sin(wv.k.dot(x) + shift[axis][k])
					}
					g[axis] = float64(amp * sum)
				}
				ss.gust[vi] = vec3d{g[0], g[1], g[2]}
			}
		}
		st.anyAerodynamic = st.anyAerodynamic || ss.aerodynamic
		st.surfaces = append(st.surfaces, ss)
	}
	if len(st.surfaces) == 0 {
		return nil
	}
	st.accel = make([]vec3d, n)
	if st.anyAerodynamic {
		st.force = make([]vec3d, n)
		st.rate = make([]float64, n)
	}
	return st
}

// aeroTurbulence derives each gust axis's waves from seed with splitmix64, with wavelengths in [scale/1.5, scale/0.5) and frequencies in [freq/2, 1.5·freq).
func aeroTurbulence(seed uint64, freq, scale float64) [3][aeroTurbulenceWaves]aeroWave {
	if !(freq > 0) {
		freq = 1
	}
	if !(scale > 0) {
		scale = 1
	}
	state := seed
	next := func() float64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z ^= z >> 31
		return float64(float64(z>>11) * (1.0 / (1 << 53)))
	}
	var waves [3][aeroTurbulenceWaves]aeroWave
	for axis := range waves {
		for k := range waves[axis] {
			var dir vec3d
			for {
				dir = vec3d{float64(2*next()) - 1, float64(2*next()) - 1, float64(2*next()) - 1}
				if l2 := dir.lenSq(); l2 > 1e-4 && l2 <= 1 {
					dir = dir.scale(1 / math.Sqrt(l2))
					break
				}
			}
			waveNumber := 2 * math.Pi * (0.5 + next()) / scale
			waves[axis][k] = aeroWave{
				k:     dir.scale(waveNumber),
				freq:  freq * (0.5 + next()),
				phase: 2 * math.Pi * next(),
			}
		}
	}
	return waves
}

// accumulate fills st.accel with every surface's acceleration on each particle for the substep starting at pos and vel.
func (st *aeroStep) accumulate(sw *SoftWorld, pos, vel []vec3d, h float64) {
	clear(st.accel)
	if st.anyAerodynamic {
		clear(st.force)
		clear(st.rate)
	}
	const halfRho = 0.5 * AirDensity
	for si := range st.surfaces {
		ss := &st.surfaces[si]
		if !ss.aerodynamic {
			for vi, p := range ss.verts {
				a := ss.wind
				if ss.gust != nil {
					a = a.add(ss.gust[vi])
				}
				st.accel[p] = st.accel[p].add(a)
			}
			continue
		}
		coef := ss.drag + ss.lift
		for _, ts := range ss.tris {
			a, b, c := ss.verts[ts[0]], ss.verts[ts[1]], ss.verts[ts[2]]
			cr := pos[b].sub(pos[a]).cross(pos[c].sub(pos[a]))
			l2 := cr.lenSq()
			if !(l2 > 1e-30) || math.IsInf(l2, 0) {
				continue
			}
			l := math.Sqrt(l2)
			normal := cr.scale(1 / l)
			air := ss.wind
			if ss.gust != nil {
				air = air.add(ss.gust[ts[0]].add(ss.gust[ts[1]]).add(ss.gust[ts[2]]).scale(1.0 / 3))
			}
			rel := air.sub(vel[a].add(vel[b]).add(vel[c]).scale(1.0 / 3))
			s2 := rel.lenSq()
			if !(s2 > 0) || math.IsInf(s2, 0) {
				continue
			}
			k := float64(float64(halfRho*0.5*l) * math.Sqrt(s2))
			kvn := float64(k * rel.dot(normal))
			// F = k·(v·n)·((Drag+Lift)·n − Lift·(v·n)/|v|²·v), where the second term removes lift's component along the flow.
			f := normal.scale(float64(kvn * coef)).sub(rel.scale(float64(float64(kvn*ss.lift)*rel.dot(normal)) / s2)).scale(1.0 / 3)
			r := float64(k*coef) / 3
			for _, p := range [3]int{a, b, c} {
				st.force[p] = st.force[p].add(f)
				st.rate[p] += r
			}
		}
	}
	if !st.anyAerodynamic {
		return
	}
	for i := range st.force {
		if st.rate[i] == 0 {
			continue
		}
		w := sw.Particles[i].effectiveInvMass()
		if w == 0 {
			continue
		}
		a := st.force[i].scale(w)
		// rate·w is how fast the air would drive this particle to its own speed; past one substep the explicit push would overshoot.
		if s := float64(float64(st.rate[i]*w) * h); s > 1 {
			a = a.scale(1 / s)
		}
		st.accel[i] = st.accel[i].add(a)
	}
}
