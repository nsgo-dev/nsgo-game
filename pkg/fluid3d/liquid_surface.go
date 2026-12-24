package fluid3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

// SurfaceSDF writes the liquid surface as a signed distance in meters at the NX*NY*NZ cell centers (indexed i + NX*(j + NY*k)) into dst, growing it when short, and returns it. It follows Zhu and Bridson's particle surface: each cell measures its distance to the kernel-weighted average of the particles within 2*radius, minus radius. Values are negative inside the liquid and accurate near the zero level set only; cells with no particle in reach hold 2*radius. A radius of zero or less defaults to the seeding spacing (the smallest cell size h over ParticlesPerAxis), and at least h/2. Once dst and the domain's buckets have grown, a call allocates nothing.
func (d *LiquidDomain) SurfaceSDF(dst []float32, radius float32) []float32 {
	if !(radius > 0) || !isFinite32(radius) {
		radius = max(d.minH/float32(d.cfg.ParticlesPerAxis), float32(d.minH*0.5))
	}
	if cap(dst) < d.n {
		dst = make([]float32, d.n)
	}
	dst = dst[:d.n]
	d.bucketParticles()
	reach := float32(2 * radius)
	p := &d.sdfPass
	*p = surfaceSDFPass{d: d, dst: dst, radius: radius, reach: reach, invReach2: 1 / float32(reach*reach)}
	for a := range 3 {
		p.span[a] = int(math.Ceil(float64(reach * d.invH[a])))
	}
	if workers := d.activeWorkers(); workers > 1 && d.nz > 1 {
		p.chunks = min(workers, d.nz)
		workpool.Run(workers, p.chunks, p)
	} else {
		p.slices(0, d.nz)
	}
	*p = surfaceSDFPass{}
	return dst
}

// surfaceSDFPass carries one SurfaceSDF call to the workers. It lives in the domain because a closure capturing the call's parameters would escape through workpool.Run and cost a heap allocation on every call, even single-threaded.
type surfaceSDFPass struct {
	d                        *LiquidDomain
	dst                      []float32
	radius, reach, invReach2 float32
	span                     [3]int
	// chunks is how many contiguous Z ranges the parallel run splits the grid into.
	chunks int
}

// RunTask computes the Z slices of chunk task.
func (p *surfaceSDFPass) RunTask(task int) {
	p.slices(liquidChunkRange(p.d.nz, p.chunks, task))
}

// slices computes the signed distance of every cell in Z slices [k0, k1).
func (p *surfaceSDFPass) slices(k0, k1 int) {
	d, dst, span, reach, invReach2, radius := p.d, p.dst, p.span, p.reach, p.invReach2, p.radius
	for k := k0; k < k1; k++ {
		for j := range d.ny {
			for i := range d.nx {
				x := [3]float32{
					float32((float32(i)+0.5)*d.h[0]) - d.half[0],
					float32((float32(j)+0.5)*d.h[1]) - d.half[1],
					float32((float32(k)+0.5)*d.h[2]) - d.half[2],
				}
				var sumW float32
				var sumP [3]float32
				for kk := max(k-span[2], 0); kk <= min(k+span[2], d.nz-1); kk++ {
					for jj := max(j-span[1], 0); jj <= min(j+span[1], d.ny-1); jj++ {
						for ii := max(i-span[0], 0); ii <= min(i+span[0], d.nx-1); ii++ {
							c := d.cellIdx(ii, jj, kk)
							for _, pi := range d.bucketItems[d.bucketStart[c]:d.bucketStart[c+1]] {
								p := d.pos[pi]
								dx, dy, dz := p[0]-x[0], p[1]-x[1], p[2]-x[2]
								s := float32(float32(float32(float32(dx*dx)+float32(dy*dy))+float32(dz*dz)) * invReach2)
								if s >= 1 {
									continue
								}
								t := 1 - s
								w := float32(float32(t*t) * t)
								sumW += w
								for a := range 3 {
									sumP[a] += float32(w * p[a])
								}
							}
						}
					}
				}
				phi := reach
				if sumW > 0 {
					dx := x[0] - sumP[0]/sumW
					dy := x[1] - sumP[1]/sumW
					dz := x[2] - sumP[2]/sumW
					phi = min(sqrt32(float32(float32(dx*dx)+float32(dy*dy))+float32(dz*dz))-radius, reach)
				}
				dst[d.cellIdx(i, j, k)] = phi
			}
		}
	}
}

// SurfaceVolume returns the liquid volume in cubic meters enclosed by a SurfaceSDF grid. Each cell counts the fraction clamp(1/2 - 2*phi/h, 0, 1) of its volume, with h the smallest cell size, so the surface is resolved below one cell and particle jitter inside the liquid does not leak volume; a SurfaceSDF radius under h/4 undercounts the interior.
func (d *LiquidDomain) SurfaceVolume(sdf []float32) float64 {
	var cells float64
	for _, v := range sdf[:min(len(sdf), d.n)] {
		cells += float64(clamp32(0.5-float32(2*v)/d.minH, 0, 1))
	}
	return cells * float64(d.h[0]) * float64(d.h[1]) * float64(d.h[2])
}

// bucketParticles sorts particle indices by cell with a counting sort, keeping index order inside each cell.
func (d *LiquidDomain) bucketParticles() {
	d.countParticles()
	start := d.bucketStart
	start[0] = 0
	for c := range d.n {
		start[c+1] = start[c] + d.count[c]
	}
	if cap(d.bucketItems) < len(d.pos) {
		d.bucketItems = make([]int32, len(d.pos))
	}
	d.bucketItems = d.bucketItems[:len(d.pos)]
	fill := d.count
	clear(fill)
	for i := range d.pos {
		c := d.cellOf(d.gridCoord(d.pos[i]))
		d.bucketItems[start[c]+fill[c]] = int32(i)
		fill[c]++
	}
}
