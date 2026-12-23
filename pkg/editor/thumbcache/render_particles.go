package thumbcache

import (
	"fmt"
	"image"
	"math"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

const particleStepDT = 16 * time.Millisecond

// MidLifetime2D computes a representative mid-lifetime timestamp for snapshotting a 2D emitter.
func MidLifetime2D(cfg particles.Config) time.Duration {
	lo := cfg.LifetimeMin
	hi := cfg.LifetimeMax
	if lo <= 0 && hi <= 0 {
		lo = time.Second
		hi = time.Second
	} else if hi < lo {
		hi = lo
	}
	mid := (lo + hi) / 2
	// Advance to ~65% of average lifetime so particles are nicely spread across the frame.
	target := time.Duration(float64(mid) * 0.65)
	if len(cfg.Bursts) > 0 && cfg.Bursts[0].Time > 0 {
		target = max(target, cfg.Bursts[0].Time+mid/3)
	}
	if target < 150*time.Millisecond {
		target = 150 * time.Millisecond
	}
	if target > 2*time.Second {
		target = 2 * time.Second
	}
	return target
}

// MidLifetime3D computes a representative mid-lifetime timestamp for snapshotting a 3D emitter.
func MidLifetime3D(cfg particles.Emitter3DConfig) time.Duration {
	lo := cfg.LifetimeMin
	hi := cfg.LifetimeMax
	if lo <= 0 && hi <= 0 {
		lo = time.Second
		hi = time.Second
	} else if hi < lo {
		hi = lo
	}
	mid := (lo + hi) / 2
	target := time.Duration(float64(mid) * 0.65)
	if target < 150*time.Millisecond {
		target = 150 * time.Millisecond
	}
	if target > 2*time.Second {
		target = 2 * time.Second
	}
	return target
}

func renderParticles2DThumbnail(data []byte, size int) (*image.RGBA, error) {
	cfg, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		return nil, fmt.Errorf("thumbcache: parse 2D particles: %w", err)
	}
	return RenderParticles2DAt(cfg, MidLifetime2D(cfg), size), nil
}

func renderParticles3DThumbnail(rootDir string, data []byte, size int) (*image.RGBA, error) {
	cfg, err := ParseParticles3D(rootDir, data)
	if err != nil {
		return nil, fmt.Errorf("thumbcache: parse 3D particles: %w", err)
	}
	return RenderParticles3DAt(cfg, MidLifetime3D(cfg), defaultOrbitYaw, defaultOrbitPitch, size), nil
}

// ParseParticles3D decodes a 3D emitter definition from a project rooted at rootDir, loading the surface of a "mesh" emission shape from the project model its meshPath names. With an empty rootDir a mesh shape fails to load.
func ParseParticles3D(rootDir string, data []byte) (particles.Emitter3DConfig, error) {
	var opts particles.Config3DOptions
	if a := buildAssetsForRoot(rootDir); a.files != nil {
		opts.ResolveMeshSurface = a.files.ParticleMeshSurface
	}
	return particles.UnmarshalConfig3DYAMLWith(data, opts)
}

// RenderParticles2DAt steps a deterministic 2D emitter to elapsed and renders a framed
// square RGBA snapshot of size pixels.
func RenderParticles2DAt(cfg particles.Config, elapsed time.Duration, size int) *image.RGBA {
	if size <= 0 {
		size = DefaultSize
	}
	if cfg.Seed == 0 {
		cfg.Seed = 1
	}
	if cfg.MaxParticles <= 0 || cfg.MaxParticles > 512 {
		cfg.MaxParticles = 256
	}
	em := particles.NewEmitter(cfg)
	if cfg.Rate <= 0 && len(cfg.Bursts) == 0 {
		em.Burst(24)
	}
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 10*time.Second {
		elapsed = 10 * time.Second
	}
	for rem := elapsed; rem > 0; {
		step := min(rem, particleStepDT)
		em.Update(step)
		rem -= step
	}
	if em.TotalCount() == 0 {
		em.Burst(16)
		em.Update(particleStepDT)
	}

	ps := appendParticles2D(nil, em)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	drawParticleBackdrop(img, false)

	if len(ps) == 0 {
		return img
	}

	minX, maxX := float64(0), float64(0)
	minY, maxY := float64(0), float64(0)
	for _, p := range ps {
		px, py := float64(p.X), float64(p.Y)
		if px < minX {
			minX = px
		}
		if px > maxX {
			maxX = px
		}
		if py < minY {
			minY = py
		}
		if py > maxY {
			maxY = py
		}
	}
	cx := (minX + maxX) * 0.5
	cy := (minY + maxY) * 0.5
	span := math.Max(maxX-minX, maxY-minY)
	if span < 24 {
		span = 24
	}
	pad := float64(size) * 0.16
	scale := (float64(size) - 2*pad) / span
	additive := cfg.Blend == core.CompositeLighter

	for _, p := range ps {
		sx := float64(size)*0.5 + (float64(p.X)-cx)*scale
		sy := float64(size)*0.5 + (float64(p.Y)-cy)*scale
		rad := math.Max(2.2, math.Min(float64(size)*0.16, float64(max(0.2, p.Size))*float64(size)*0.06))
		r, g, b, ca := unpackCoreColor(p.Color)
		alpha := clamp01(float64(p.Alpha) * ca)
		if alpha <= 0.01 {
			continue
		}
		splatSoftDisc(img, sx, sy, rad, r, g, b, alpha, additive)
	}
	return img
}

// RenderParticles3DAt steps a deterministic 3D emitter to elapsed, projects the live
// particles through an orbit camera at (yaw, pitch), and renders a framed square RGBA snapshot.
func RenderParticles3DAt(cfg particles.Emitter3DConfig, elapsed time.Duration, yaw, pitch float32, size int) *image.RGBA {
	if size <= 0 {
		size = DefaultSize
	}
	if cfg.Seed == 0 {
		cfg.Seed = 1
	}
	if cfg.MaxParticles <= 0 || cfg.MaxParticles > 512 {
		cfg.MaxParticles = 256
	}
	em := particles.NewEmitter3D(cfg)
	if cfg.Rate <= 0 {
		em.Burst(24)
	}
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 10*time.Second {
		elapsed = 10 * time.Second
	}
	for rem := elapsed; rem > 0; {
		step := min(rem, particleStepDT)
		em.Step(step)
		rem -= step
	}
	if em.TotalCount() == 0 {
		em.Burst(16)
		em.Step(particleStepDT)
	}

	ps := appendParticles3D(nil, em)
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	drawParticleBackdrop(img, true)
	if len(ps) == 0 {
		return img
	}

	bounds := math3d.AABB{Min: math3d.Vec3Zero(), Max: math3d.Vec3Zero()}
	for _, p := range ps {
		bounds = bounds.Union(math3d.AABB{Min: p.Position, Max: p.Position})
	}
	center := bounds.Center()
	ext := bounds.Size()
	radius := math.Max(0.5*math.Sqrt(float64(ext.X*ext.X+ext.Y*ext.Y+ext.Z*ext.Z)), 0.75)

	cp := math.Cos(float64(pitch))
	sp := math.Sin(float64(pitch))
	sy := math.Sin(float64(yaw))
	cy := math.Cos(float64(yaw))

	dist := radius / math.Sin(math.Pi/8) * 1.15
	eye := [3]float64{
		float64(center.X) + dist*cp*sy,
		float64(center.Y) + dist*sp,
		float64(center.Z) + dist*cp*cy,
	}
	// Right, up, forward camera basis.
	fwd := normalize3([3]float64{
		float64(center.X) - eye[0],
		float64(center.Y) - eye[1],
		float64(center.Z) - eye[2],
	})
	upRef := [3]float64{-sp * sy, cp, -sp * cy}
	right := normalize3(cross3(fwd, upRef))
	up := cross3(right, fwd)

	focal := float64(size) * 0.5 / math.Tan(math.Pi/8)

	type projParticle struct {
		sx, sy float64
		depth  float64
		rad    float64
		r, g   float64
		b, a   float64
	}
	projected := make([]projParticle, 0, len(ps))
	for _, p := range ps {
		rel := [3]float64{
			float64(p.Position.X) - eye[0],
			float64(p.Position.Y) - eye[1],
			float64(p.Position.Z) - eye[2],
		}
		z := dot3(rel, fwd)
		if z <= 0.05 {
			continue
		}
		x := dot3(rel, right)
		y := dot3(rel, up)
		sx := float64(size)*0.5 + (x/z)*focal
		syPos := float64(size)*0.5 - (y/z)*focal
		pSize := float64(p.Size)
		if pSize <= 0 {
			pSize = 0.25
		}
		rad := math.Max(2.2, math.Min(float64(size)*0.18, (pSize*0.5/z)*focal))
		r, g, b, ca := unpackCoreColor(p.Color)
		alpha := clamp01(float64(p.Alpha) * ca)
		if alpha <= 0.01 {
			continue
		}
		projected = append(projected, projParticle{
			sx: sx, sy: syPos, depth: z, rad: rad,
			r: r, g: g, b: b, a: alpha,
		})
	}

	sort.Slice(projected, func(i, j int) bool {
		return projected[i].depth > projected[j].depth
	})

	additive := cfg.Blend == particles.BlendAdditive
	for _, pp := range projected {
		splatSoftDisc(img, pp.sx, pp.sy, pp.rad, pp.r, pp.g, pp.b, pp.a, additive)
	}
	return img
}

func drawParticleBackdrop(img *image.RGBA, is3D bool) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	cx, cy := w*0.5, h*0.5
	maxR := math.Hypot(cx, cy)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dy := float64(y) - cy
		for x := b.Min.X; x < b.Max.X; x++ {
			dx := float64(x) - cx
			t := clamp01(math.Hypot(dx, dy) / maxR)
			// Subtle deep radial vignette so bright and soft particles both read clearly.
			r := uint8(24 - 10*t)
			g := uint8(27 - 11*t)
			bl := uint8(36 - 14*t)
			if is3D && y > int(h*0.72) && (x%12 == 0 || y%12 == 0) {
				r += 6
				g += 8
				bl += 12
			}
			off := (y-b.Min.Y)*img.Stride + (x-b.Min.X)*4
			img.Pix[off] = r
			img.Pix[off+1] = g
			img.Pix[off+2] = bl
			img.Pix[off+3] = 255
		}
	}
}

func splatSoftDisc(img *image.RGBA, cx, cy, radius, r, g, b, alpha float64, additive bool) {
	bounds := img.Bounds()
	minX := max(bounds.Min.X, int(math.Floor(cx-radius)))
	maxX := min(bounds.Max.X-1, int(math.Ceil(cx+radius)))
	minY := max(bounds.Min.Y, int(math.Floor(cy-radius)))
	maxY := min(bounds.Max.Y-1, int(math.Ceil(cy+radius)))
	invR := 1.0 / math.Max(radius, 1e-3)

	for y := minY; y <= maxY; y++ {
		dy := (float64(y) + 0.5 - cy) * invR
		dy2 := dy * dy
		row := (y - bounds.Min.Y) * img.Stride
		for x := minX; x <= maxX; x++ {
			dx := (float64(x) + 0.5 - cx) * invR
			d2 := dx*dx + dy2
			if d2 >= 1.0 {
				continue
			}
			falloff := 1.0 - d2
			falloff *= falloff
			a := alpha * falloff
			if a <= 0.002 {
				continue
			}
			off := row + (x-bounds.Min.X)*4
			if additive {
				nr := float64(img.Pix[off]) + r*255.0*a
				ng := float64(img.Pix[off+1]) + g*255.0*a
				nb := float64(img.Pix[off+2]) + b*255.0*a
				img.Pix[off] = clampU8(nr)
				img.Pix[off+1] = clampU8(ng)
				img.Pix[off+2] = clampU8(nb)
				img.Pix[off+3] = 255
			} else {
				inv := 1.0 - a
				nr := r*255.0*a + float64(img.Pix[off])*inv
				ng := g*255.0*a + float64(img.Pix[off+1])*inv
				nb := b*255.0*a + float64(img.Pix[off+2])*inv
				img.Pix[off] = clampU8(nr)
				img.Pix[off+1] = clampU8(ng)
				img.Pix[off+2] = clampU8(nb)
				img.Pix[off+3] = 255
			}
		}
	}
}

func unpackCoreColor(c core.Color) (r, g, b, a float64) {
	if c == 0 {
		return 1, 0.85, 0.45, 1
	}
	v := uint32(c)
	r = float64((v>>24)&0xff) / 255.0
	g = float64((v>>16)&0xff) / 255.0
	b = float64((v>>8)&0xff) / 255.0
	a = float64(v&0xff) / 255.0
	return r, g, b, a
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func dot3(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func normalize3(v [3]float64) [3]float64 {
	l := math.Sqrt(dot3(v, v))
	if l < 1e-9 {
		return [3]float64{0, 1, 0}
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}
}

// appendParticles2D appends the live particles of em and of its sub-emitters, recursively, so effects whose visible part comes from sub-emitters still frame and draw.
func appendParticles2D(dst []particles.Particle, em *particles.Emitter) []particles.Particle {
	dst = append(dst, em.Particles()...)
	for _, ch := range em.Children() {
		if ch != nil {
			dst = appendParticles2D(dst, ch)
		}
	}
	return dst
}

// appendParticles3D appends the live particles of em and of its sub-emitters, recursively, so effects whose visible part comes from sub-emitters still frame and draw.
func appendParticles3D(dst []particles.Particle3D, em *particles.Emitter3D) []particles.Particle3D {
	dst = em.AppendParticles(dst)
	for _, ch := range em.Children() {
		if ch != nil {
			dst = appendParticles3D(dst, ch)
		}
	}
	return dst
}
