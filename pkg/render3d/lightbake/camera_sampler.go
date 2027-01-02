package lightbake

import (
	"fmt"
	"math"
	"math/bits"
)

// CameraSampler selects the numbers [RenderCamera] samples its camera paths with.
type CameraSampler uint8

const (
	// CameraSamplerIndependent draws every number from an independent random stream per sample.
	CameraSamplerIndependent CameraSampler = iota
	// CameraSamplerSobol draws the pixel, lens, light and BSDF samples of a path's first vertices, and whether its rays pass blended surfaces there, from an Owen-scrambled Sobol sequence, which spreads a pixel's samples evenly in each of those choices and so converges faster at equal samples per pixel, best at powers of two. Every other number still comes from the independent stream.
	CameraSamplerSobol
)

// String returns the sampler's name.
func (s CameraSampler) String() string {
	switch s {
	case CameraSamplerIndependent:
		return "independent"
	case CameraSamplerSobol:
		return "sobol"
	}
	return fmt.Sprintf("CameraSampler(%d)", uint8(s))
}

func (o *CameraRenderOptions) validateSampler() error {
	if o.Sampler > CameraSamplerSobol {
		return fmt.Errorf("lightbake: unknown camera sampler %d", o.Sampler)
	}
	return nil
}

// sobolVertices is how many vertices of a camera path, effect layers and subsurface exits included, draw from the Sobol sequence. Later ones use the independent stream.
const sobolVertices = 16

// sobolBits is how many leading bits of a number come from the Sobol sequence, enough to tell MaxCameraSamples points apart; the stream supplies the rest. Three numbers fit in sobolState.masks.
const sobolBits = 21

// sampleSet names a set of up to three numbers one decision at a path vertex draws together. Each set is a separately scrambled and shuffled copy of the three-dimensional Sobol sequence, so its numbers are stratified jointly and are independent of every other set's.
type sampleSet uint32

const (
	// setPixel holds the position in the pixel. It belongs to vertex 0, the camera.
	setPixel sampleSet = iota
	// setLens holds the point on the lens, also at vertex 0.
	setLens
	// setBSDF holds the lobe choice and direction, or only a direction where there is no lobe to choose.
	setBSDF
	// setFresnel holds the choice between reflection and refraction inside a transmissive solid, made after setBSDF's microfacet.
	setFresnel
	// setGlossy holds the glossy lobe choice and direction on a normal map's microsurface, whose diffuse, glossy and facet choices are setBSDF's.
	setGlossy
	// setEmissive holds the emissive triangle and the point on it.
	setEmissive
	// setLight plus a light's index holds the point on that area light or sun disk.
	setLight
	// setLightTree holds the light-tree selection draw; kept out of the sequential iota range so setLight's value never shifts.
	setLightTree sampleSet = 1 << 30
	// setEnvironment holds the choice between the sky and its portals and the direction toward the one chosen. It lies beyond every setLight.
	setEnvironment sampleSet = 1 << 31
	// setCoverage holds, one number per side of a sheet, the choice whether a ray hits a blended triangle or passes it (see coverKey).
	setCoverage sampleSet = 1<<31 | 1<<30
	// setTime holds the moment in the shutter, also at vertex 0. It stands apart from the sets above, so having one leaves all their numbers as they were.
	setTime sampleSet = math.MaxUint32
)

// sobolState makes a texelRNG draw selected numbers from a Sobol sequence. The zero value draws none, and copying it copies the position, as copying the random stream does.
type sobolState struct {
	// masks queues, sobolBits each from the top, what turns the top bits of the stream's next outputs into the open set's numbers; zero leaves an output as it is.
	masks uint64
	// pixel is the pixel's scramble key.
	pixel uint64
	// sample is the index of the pixel's sample.
	sample uint32
	// vertex counts the path's vertices, the camera being 0.
	vertex  uint32
	enabled bool
}

// newCameraRNG returns the numbers sample s of pixel (x, y) draws, which depend on nothing else but seed.
func newCameraRNG(sampler CameraSampler, seed uint64, x, y, s int) texelRNG {
	rng := newTexelRNG(seed, uint64(x), uint64(y), uint64(s))
	if sampler == CameraSamplerSobol {
		rng.sobol = sobolState{enabled: true, pixel: newTexelRNG(seed^0x9216d5d98979fb1b, uint64(x), uint64(y), 0).state, sample: uint32(s)}
		rng.open(setPixel, 2)
	}
	return rng
}

// shutterTime returns the moment in the shutter, in [0, 1), of sample s of pixel (x, y). Both samplers spread a pixel's moments evenly by the Sobol sequence, and it draws nothing from the random stream, so a scene that stands still renders as it does without a shutter.
func shutterTime(seed uint64, x, y, s int) float32 {
	set := splitMix64(newTexelRNG(seed^0x9216d5d98979fb1b, uint64(x), uint64(y), 0).state ^ splitMix64(uint64(setTime)))
	v := owenScramble(sobol(owenScramble(uint32(s), uint32(set)), 0), uint32(splitMix64(set+1)))
	return float32(v>>8) * (1.0 / (1 << 24))
}

// nextVertex starts a new path vertex, whose sets are independent of all earlier ones, and drops what is left of the open set.
func (r *texelRNG) nextVertex() {
	r.sobol.vertex++
	r.sobol.masks = 0
}

// open makes the next n draws, at most three, come from set at the current vertex in place of the random stream's, and drops what is left of the set open before. It does nothing with the independent sampler and beyond sobolVertices. A vertex must not open one set twice for numbers whose contributions multiply.
//
//go:noinline
func (r *texelRNG) open(set sampleSet, n int) {
	s := &r.sobol
	s.masks = 0
	if !s.enabled || s.vertex > sobolVertices {
		return
	}
	seed := splitMix64(s.pixel ^ splitMix64(uint64(s.vertex)<<32|uint64(set)))
	// Shuffling the sample indices with an Owen scramble decorrelates the sets, and maps each aligned power-of-two block of samples onto another, so the prefix an adaptive render stops at stays as evenly spread as the sequence itself.
	index := owenScramble(s.sample, uint32(seed))
	stream := texelRNG{state: r.state}
	for d := range n {
		// Three numbers are a choice and then a point, which takes the sequence's best spread pair of dimensions, the first two.
		dim := d
		if n == 3 {
			dim = (d + 2) % 3
		}
		v := owenScramble(sobol(index, dim), uint32(splitMix64(seed+uint64(dim)+1)))
		s.masks |= (uint64(v)<<32 ^ stream.nextUint64()) >> (64 - sobolBits) << (64 - sobolBits*(d+1))
	}
}

// coverKey is what a path ray's choices between hitting and passing blended triangles derive from. Each side of a sheet of them (see blendedSheets) has a Sobol sequence of its own over the pixel's samples, so a surface of opacity alpha stops that share of them as nearly as their number allows, where independent choices would leave a pane as noisy as its light and the denoiser's guides with it. The ray carries the key, since the triangles it meets are not known in order.
type coverKey struct {
	// seed is the scramble key of the pixel and path vertex.
	seed uint32
	// sample is one more than the index of the pixel's sample, 0 for no key.
	sample uint32
}

// cover returns the key of the ray leaving for the current vertex: none with the independent sampler and beyond sobolVertices.
//
//go:noinline
func (r *texelRNG) cover() coverKey {
	s := &r.sobol
	if !s.enabled || s.vertex > sobolVertices {
		return coverKey{}
	}
	return coverKey{seed: uint32(splitMix64(s.pixel ^ splitMix64(uint64(s.vertex)<<32|uint64(setCoverage)))), sample: s.sample + 1}
}

// coverage returns the uniform number in [0, 1) that the opacity of blended triangle t, one of td's, must exceed to stop the ray.
func (r *Ray) coverage(td *cameraTriData, t *bvhTriangle) float32 {
	if r.cover.sample == 0 {
		return rayTriangleHash(*r, t.origIdx)
	}
	set := splitMix64(uint64(r.cover.seed)<<32 | uint64(td.coverageKey(t, r)))
	v := owenScramble(sobol(owenScramble(r.cover.sample-1, uint32(set)), 0), uint32(splitMix64(set+1)))
	return float32(v>>8) * (1.0 / (1 << 24))
}

// owenScramble permutes the binary fraction v as nested uniform scrambling does, flipping each bit by a hash of seed and the bits above it, so it maps an elementary interval onto another: Burley, "Practical Hash-based Owen Scrambling" (JCGT 2020), with Vegdahl's better mixing constants for its Laine-Karras hash.
func owenScramble(v, seed uint32) uint32 {
	v = bits.Reverse32(v)
	v ^= v * 0x3d20adea
	v += seed
	v *= seed>>16 | 1
	v ^= v * 0x05526c56
	v ^= v * 0x53a22864
	return bits.Reverse32(v)
}

// sobol returns dimension d, below 3, of point i of the Sobol sequence as a 32-bit binary fraction.
func sobol(i uint32, d int) uint32 {
	if d == 0 {
		return bits.Reverse32(i)
	}
	t := &sobolBytes[d-1]
	return t[0][i&0xff] ^ t[1][i>>8&0xff] ^ t[2][i>>16&0xff] ^ t[3][i>>24]
}

// sobolBytes tabulates, for dimensions 1 and 2, the contribution of each value of each byte of the point index.
var sobolBytes = func() (tables [2][4][256]uint32) {
	// Joe and Kuo's primitive polynomials (degree and inner coefficients) and initial direction numbers (new-joe-kuo-6.21201).
	for d, p := range [2]struct {
		coeffs uint32
		m      []uint32
	}{{0, []uint32{1}}, {1, []uint32{1, 3}}} {
		degree := len(p.m)
		var v [32]uint32
		for i := range v {
			if i < degree {
				v[i] = p.m[i] << (31 - i)
				continue
			}
			v[i] = v[i-degree] ^ v[i-degree]>>degree
			for k := 1; k < degree; k++ {
				if p.coeffs>>(degree-1-k)&1 != 0 {
					v[i] ^= v[i-k]
				}
			}
		}
		for b := range 4 {
			for x := range 256 {
				for bit := range 8 {
					if x>>bit&1 != 0 {
						tables[d][b][x] ^= v[8*b+bit]
					}
				}
			}
		}
	}
	return tables
}()
