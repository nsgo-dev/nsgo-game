package lightbake

import (
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// normalizeDispersion checks m's dispersion and clears it where nothing refracts or the refraction bends no light, so that it draws no random number there.
func (m *Material) normalizeDispersion() error {
	d := m.Dispersion
	if !(d >= 0 && isFinite32(d)) {
		return fmt.Errorf("dispersion %v must be finite and at least 0", d)
	}
	if d == 0 {
		return nil
	}
	if !(m.Transmission > 0) || m.Unlit {
		m.Dispersion = 0
	}
	switch ior := effectiveIOR(m.IOR); {
	case ior < 1:
		return fmt.Errorf("dispersion needs an IOR of at least 1, not %v", ior)
	case ior == 1:
		m.Dispersion = 0
	}
	return nil
}

// iorAt returns m's index of refraction at a wavelength of nm nanometers by the Cauchy fit KHR_materials_dispersion defines: IOR is the index at 587.6 nm, and 20 / Dispersion the Abbe number, which says how far the indices at 486.1 and 656.3 nm lie apart.
func (m *Material) iorAt(nm float64) float32 {
	n := float64(effectiveIOR(m.IOR))
	n += (n - 1) * float64(m.Dispersion) / 20 * (523655/(nm*nm) - 1.5168)
	return float32(min(max(n, 1), math.MaxFloat32))
}

// wavelength is the one wavelength, in nanometers, that a path carries on with once a dispersive material has refracted it. 0 marks a path that still carries all of its RGB light along one way.
type wavelength float32

// disperse returns the index of refraction with which dispersive material m refracts the path, and the color its throughput takes from it. The first such refraction draws the path's wavelength, whose color averages to white over the draws, so no light is gained, lost or tinted; every later one refracts the same wavelength and takes nothing more.
func (w *wavelength) disperse(m *Material, rng *texelRNG) (float32, math3d.Vec3) {
	tint := math3d.Vec3One()
	if *w == 0 {
		*w, tint = spectrum().sample(rng.float32())
	}
	return m.iorAt(float64(*w)), tint
}

// refractPhoton returns the index of refraction with which m refracts a photon, and the photon's flux once it takes the color of its wavelength where m is dispersive. It stays a call, for the same branch inside traceCausticPhoton moved the last bits of photons on arm64 (see photonCos).
//
//go:noinline
func (w *wavelength) refractPhoton(m *Material, flux math3d.Vec3, rng *texelRNG) (float32, math3d.Vec3) {
	if m.Dispersion == 0 {
		return effectiveIOR(m.IOR), flux
	}
	ior, tint := w.disperse(m, rng)
	return ior, mulVec3(flux, tint)
}

// sampleDispersed is ms.sample for the path at wavelength w over material mat. The microsurface decides by itself whether it refracts, so the wavelength is drawn ahead and kept only if it does.
func (ms *microsurface) sampleDispersed(w *wavelength, mat *Material, pos, fn math3d.Vec3, occlusion float32, rng *texelRNG) (Ray, math3d.Vec3, float32, bool, bool) {
	if mat.Dispersion == 0 {
		return ms.sample(pos, fn, mat.IOR, occlusion, rng)
	}
	drawn := *w
	ior, tint := drawn.disperse(mat, rng)
	next, weight, pdf, diffuse, ok := ms.sample(pos, fn, ior, occlusion, rng)
	// Only a refraction leaves on the inner side, since newMicrosurface refuses subsurface materials.
	if ok && next.Dir.Dot(ms.edge.facing(ms.ng, fn, next.Dir)) < 0 {
		*w, weight = drawn, mulVec3(weight, tint)
	}
	return next, weight, pdf, diffuse, ok
}

// scatterDispersed is rt.scatter for a path at wavelength wave, and also returns rt.rec.willRefract for the draw scatter makes, which comes after the wavelength's. scatter stays unaware of dispersion because a change to it can move the last bits of its results where the compiler fuses products into sums (arm64).
func (rt *rayTracer) scatterDispersed(s *surface, ms *microsurface, hit *Hit, mat *Material, wave wavelength, n, fn, v math3d.Vec3, occlusion float32, rng *texelRNG) (Ray, math3d.Vec3, float32, bool, bool, bool) {
	if mat.Dispersion == 0 {
		refracted := rt.rec.willRefract(s, ms, rng)
		next, weight, pdf, diffuse, ok := rt.scatter(s, ms, hit, mat, n, fn, v, occlusion, rng)
		return next, weight, pdf, diffuse, refracted, ok
	}
	bent := *mat
	var tint math3d.Vec3
	bent.IOR, tint = wave.disperse(mat, rng)
	refracted := rt.rec.willRefract(s, ms, rng)
	// Without a microsurface, scatter refracts when its first random number falls below pTrans.
	peek := *rng
	refracts := peek.float32() < s.pTrans
	next, weight, pdf, diffuse, ok := rt.scatter(s, ms, hit, &bent, n, fn, v, occlusion, rng)
	if ms != nil {
		refracts = ok && next.Dir.Dot(ms.edge.facing(ms.ng, fn, next.Dir)) < 0
	}
	if refracts {
		weight = mulVec3(weight, tint)
	}
	return next, weight, pdf, diffuse, refracted, ok
}

const (
	spectrumStart = 380 // nm
	spectrumStep  = 10  // nm between the entries of colorMatching
	spectrumBins  = (len(colorMatching) - 1) * spectrumStep
)

// colorMatching holds the CIE 1931 2-degree color matching functions x, y and z from spectrumStart on.
var colorMatching = [...][3]float64{
	{0.0014, 0.0000, 0.0065}, {0.0042, 0.0001, 0.0201}, {0.0143, 0.0004, 0.0679}, {0.0435, 0.0012, 0.2074}, {0.1344, 0.0040, 0.6456},
	{0.2839, 0.0116, 1.3856}, {0.3483, 0.0230, 1.7471}, {0.3362, 0.0380, 1.7721}, {0.2908, 0.0600, 1.6692}, {0.1954, 0.0910, 1.2876},
	{0.0956, 0.1390, 0.8130}, {0.0320, 0.2080, 0.4652}, {0.0049, 0.3230, 0.2720}, {0.0093, 0.5030, 0.1582}, {0.0633, 0.7100, 0.0782},
	{0.1655, 0.8620, 0.0422}, {0.2904, 0.9540, 0.0203}, {0.4334, 0.9950, 0.0087}, {0.5945, 0.9950, 0.0039}, {0.7621, 0.9520, 0.0021},
	{0.9163, 0.8700, 0.0017}, {1.0263, 0.7570, 0.0011}, {1.0622, 0.6310, 0.0008}, {1.0026, 0.5030, 0.0003}, {0.8544, 0.3810, 0.0002},
	{0.6424, 0.2650, 0.0000}, {0.4479, 0.1750, 0.0000}, {0.2835, 0.1070, 0.0000}, {0.1649, 0.0610, 0.0000}, {0.0874, 0.0320, 0.0000},
	{0.0468, 0.0170, 0.0000}, {0.0227, 0.0082, 0.0000}, {0.0114, 0.0041, 0.0000}, {0.0058, 0.0021, 0.0000}, {0.0029, 0.0010, 0.0000},
}

// visibleSpectrum splits white into wavelengths in bins of 1 nm.
type visibleSpectrum struct {
	// cdf is the probability of drawing a wavelength before each bin.
	cdf [spectrumBins + 1]float64
	// color is the linear RGB color of light in each bin over the probability of drawing it. Its channels average to 1 over the draws and none exceeds 3.
	color [spectrumBins]math3d.Vec3
}

// spectrum returns the spectrum paths draw their wavelength from. Single wavelengths lie outside the sRGB gamut, so the negative channels of their colors are cut off, which keeps radiance and photon flux from going negative, and each channel is then scaled so that all wavelengths together are white. A wavelength's probability is the mean of its channels, which bounds the color.
var spectrum = sync.OnceValue(func() *visibleSpectrum {
	var rgb [spectrumBins][3]float64
	var total [3]float64
	for i := range rgb {
		at := (float64(i) + 0.5) / spectrumStep
		k := int(at)
		var xyz [3]float64
		for j := range xyz {
			xyz[j] = colorMatching[k][j] + (colorMatching[k+1][j]-colorMatching[k][j])*(at-float64(k))
		}
		for j, row := range [3][3]float64{{3.2404542, -1.5371385, -0.4985314}, {-0.9692660, 1.8760108, 0.0415560}, {0.0556434, -0.2040259, 1.0572252}} {
			rgb[i][j] = max(row[0]*xyz[0]+row[1]*xyz[1]+row[2]*xyz[2], 0)
			total[j] += rgb[i][j]
		}
	}
	s := new(visibleSpectrum)
	for i, c := range rgb {
		r, g, b := c[0]/total[0], c[1]/total[1], c[2]/total[2]
		p := (r + g + b) / 3
		s.cdf[i+1] = s.cdf[i] + p
		if p > 0 {
			s.color[i] = math3d.Vec3{X: float32(r / p), Y: float32(g / p), Z: float32(b / p)}
		}
	}
	return s
})

// sample draws a wavelength with u, uniform in [0, 1), and returns it with its color.
func (s *visibleSpectrum) sample(u float32) (wavelength, math3d.Vec3) {
	// The sum may round to a little less or more than 1.
	x := float64(u) * s.cdf[spectrumBins]
	i := min(sort.Search(spectrumBins, func(i int) bool { return s.cdf[i+1] > x }), spectrumBins-1)
	return wavelength(spectrumStart + float64(i) + (x-s.cdf[i])/(s.cdf[i+1]-s.cdf[i])), s.color[i]
}
