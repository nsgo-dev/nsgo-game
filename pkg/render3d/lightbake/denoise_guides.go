package lightbake

import (
	"encoding/binary"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// guideSmoothAlpha is the largest GGX alpha, and guideSmoothDiffuse the largest share of diffuse light, of a surface that PassDenoise looks through or past: a mirror or clear glass shows the detail of what it reflects, which its own color and normal say nothing about.
	guideSmoothAlpha   = 0.05
	guideSmoothDiffuse = 0.05
)

// CameraDenoiseGuides holds what [PassDenoise] records for a denoiser, each buffer in the order of [CameraImage].Pix and averaged over the same samples and with the same lens and motion blur.
//
// The guides describe the first surface of each camera path that is not a smooth mirror or clear glass, and the light is split there: a path that is reflected or refracted by smooth surfaces goes on to what they show, and their tint multiplies the colors found there. A path that ends in the sky or in a light on the way has that light among the rest.
type CameraDenoiseGuides struct {
	// Diffuse is the light that the diffuse, sheen and subsurface lobes of the guide surface send toward the camera; what is missing from Pix is the rest, reflected, refracted, emitted or seen in the sky.
	Diffuse []math3d.Vec3
	// DiffuseVariance and RestVariance estimate the variance of the luminance of a pixel's Diffuse and of its rest, that is of their averages and not of one sample. With a single sample they are the squared luminance.
	DiffuseVariance, RestVariance []float32
	// Albedo is the color of the diffuse, sheen and subsurface lobes. Reflectance is that of the others, Fresnel included, and holds the color of emitted light and white for the sky, up to 1.
	Albedo, Reflectance []math3d.Vec3
	// Normal is the shading normal, normal map included, and Distance the length of the path to the surface, both averaged over the samples that reached one, whose share is Coverage. They are 0 where none did.
	Normal             []math3d.Vec3
	Distance, Coverage []float32
}

func newDenoiseGuides(n int) *CameraDenoiseGuides {
	return &CameraDenoiseGuides{
		Diffuse: make([]math3d.Vec3, n), DiffuseVariance: make([]float32, n), RestVariance: make([]float32, n),
		Albedo: make([]math3d.Vec3, n), Reflectance: make([]math3d.Vec3, n),
		Normal: make([]math3d.Vec3, n), Distance: make([]float32, n), Coverage: make([]float32, n),
	}
}

// guideSums are the sums over a pixel's samples that its guides come from.
type guideSums struct {
	diffuse, albedo, reflectance, normal rgbSum
	diffuse2, rest2, distance            float64
	hits                                 float64
}

// store writes the guides of pixel, which took n samples of mean color pix.
func (g *CameraDenoiseGuides) store(pixel int, s *guideSums, pix math3d.Vec3, n float64) {
	d := s.diffuse.mean(n)
	g.Diffuse[pixel] = d
	rest := pix.Sub(d)
	g.DiffuseVariance[pixel] = meanVariance(s.diffuse2, float64(luminance(d)), n)
	g.RestVariance[pixel] = meanVariance(s.rest2, float64(luminance(math3d.Vec3{X: max(rest.X, 0), Y: max(rest.Y, 0), Z: max(rest.Z, 0)})), n)
	g.Albedo[pixel], g.Reflectance[pixel] = s.albedo.mean(n), s.reflectance.mean(n)
	g.Coverage[pixel] = float32(s.hits / n)
	if s.hits > 0 {
		g.Normal[pixel], g.Distance[pixel] = s.normal.mean(s.hits), float32(s.distance/s.hits)
	}
}

// meanVariance returns the variance of the mean of n samples whose squares add up to squares.
func meanVariance(squares, mean, n float64) float32 {
	if n < 2 {
		return float32(squares)
	}
	return float32(max(squares/n-mean*mean, 0) / (n - 1))
}

// unpack stores the guides of pixel from what the camera shader left in px, its last rqCamGuideVec4s vectors.
func (g *CameraDenoiseGuides) unpack(pixel int, px []byte, pix math3d.Vec3, n uint32) {
	var v [4 * rqCamGuideVec4s]float64
	for i := range v {
		v[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(px[4*i:])))
	}
	g.store(pixel, &guideSums{
		diffuse: rgbSum(v[0:3]), diffuse2: v[3],
		albedo: rgbSum(v[4:7]), hits: v[7],
		reflectance: rgbSum(v[8:11]), rest2: v[11],
		normal: rgbSum(v[12:15]), distance: v[15],
	}, pix, float64(n))
}

// guidePixel records the guides of one pixel at a time for passPixel, which reports to it. Its methods do nothing on a nil receiver.
type guidePixel struct {
	sums guideSums
	pix  rgbSum

	// diffuse and total are the light of the current path.
	diffuse, total math3d.Vec3
	// left tells that the path has left its guide surface, and share how much of what it brings back from there is diffuse light.
	left  bool
	share math3d.Vec3
	// through is what the smooth surfaces before the guide surface let through, and travelled the length of the path.
	through   math3d.Vec3
	travelled float64
	// smooth tells that the surface the path is at is such a one, of the given color and metalness.
	smooth   bool
	color    math3d.Vec3
	metallic float32
}

// restart adds the path that ended to its pixel and begins a new one.
func (g *guidePixel) restart() {
	if g == nil {
		return
	}
	g.flush()
	g.left, g.smooth = false, false
	g.through, g.travelled = math3d.Vec3One(), 0
}

func (g *guidePixel) flush() {
	if isFiniteVec3(g.total) {
		g.pix.add(g.total)
		g.sums.diffuse.add(g.diffuse)
		rest := g.total.Sub(g.diffuse)
		d, r := float64(luminance(g.diffuse)), float64(luminance(math3d.Vec3{X: max(rest.X, 0), Y: max(rest.Y, 0), Z: max(rest.Z, 0)}))
		g.sums.diffuse2 += d * d
		g.sums.rest2 += r * r
	}
	g.diffuse, g.total = math3d.Vec3{}, math3d.Vec3{}
}

func (g *guidePixel) resolve(out *CameraDenoiseGuides, pixel, samples int) {
	if g == nil {
		return
	}
	g.flush()
	out.store(pixel, &g.sums, g.pix.mean(float64(samples)), float64(samples))
	*g = guidePixel{}
}

// add splits c, light the path just added to its sample from the given lobes, or from behind the guide surface.
func (g *guidePixel) add(c math3d.Vec3, kinds *[passKinds]math3d.Vec3) {
	if g == nil {
		return
	}
	g.total = g.total.Add(c)
	if g.left {
		g.diffuse = g.diffuse.Add(mulVec3(c, g.share))
		return
	}
	var sum math3d.Vec3
	for _, k := range kinds {
		sum = sum.Add(k)
	}
	g.diffuse = g.diffuse.Add(mulVec3(c, proportion(kinds[diffusePass], sum, false)))
}

// glows reports that the path runs into light of color c before it leaves its guide surface.
func (g *guidePixel) glows(c math3d.Vec3) {
	if g != nil && !g.left {
		g.sums.reflectance.add(mulVec3(g.through, math3d.Vec3{X: min(c.X, 1), Y: min(c.Y, 1), Z: min(c.Z, 1)}))
	}
}

// surface reports the lit surface the path is at; last tells that the path ends there.
func (g *guidePixel) surface(hit *Hit, sp *shadingPoint, s *surface, ndotv float32, last bool) {
	if g == nil || g.left {
		return
	}
	g.travelled += float64(hit.T)
	g.color, g.metallic = sp.base, s.pbr.Metallic
	g.smooth = !last && s.alpha <= guideSmoothAlpha && (1-s.pbr.Metallic)*(1-s.pbr.Transmission) < guideSmoothDiffuse
	if g.smooth {
		return
	}
	c := s.lobeColors(ndotv)
	g.sums.albedo.add(mulVec3(g.through, c[diffusePass]))
	g.sums.reflectance.add(mulVec3(g.through, c[glossyPass].Add(c[transmissionPass])))
	g.reached(sp.n)
}

func (g *guidePixel) reached(n math3d.Vec3) {
	g.sums.normal.add(n)
	g.sums.distance += g.travelled
	g.sums.hits++
}

// unlit is surface for one that shows the color c.
func (g *guidePixel) unlit(hit *Hit, c math3d.Vec3) {
	if g != nil && !g.left {
		g.travelled += float64(hit.T)
		g.glows(c)
		g.reached(hit.Normal)
	}
}

// inside reports that the path is at the inner side of a transmissive solid of material m.
func (g *guidePixel) inside(hit *Hit, m *Material) {
	if g != nil && !g.left {
		g.travelled += float64(hit.T)
		g.through = mulVec3(g.through, volumeAbsorption(m, hit.T))
		// The surface took its tint where the path went in.
		g.smooth, g.color, g.metallic = true, math3d.Vec3One(), 0
	}
}

// leaves reports that the path leaves the surface it is at, from which share of the light it brings back is diffuse; below tells that it goes to the other side.
func (g *guidePixel) leaves(share math3d.Vec3, below bool) {
	switch {
	case g == nil || g.left:
	case !g.smooth:
		g.left, g.share = true, share
	case below:
		g.through = mulVec3(g.through, g.color)
	default:
		g.through = mulVec3(g.through, math3d.Vec3One().Lerp(g.color, g.metallic))
	}
}
