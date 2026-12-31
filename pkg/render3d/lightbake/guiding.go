package lightbake

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// maxGuidingProbability keeps a share of every bounce for the surface's own lobes, which alone reach every direction it reflects.
	maxGuidingProbability     = 0.95
	defaultGuidingProbability = 0.5
	// minGuidedAlpha is the GGX alpha from which a glossy lobe is broad enough to guide: a sharper one reflects next to nothing from most directions the guide would propose.
	minGuidedAlpha = 0.25
	// guideLeafRecords is how many path vertices a region holds before it is split, times the square root of the samples per pixel of the pass (Müller et al. 2017), so that both the regions and what each has learned grow with the passes.
	guideLeafRecords = 1000
	// maxGuideLeaves bounds the regions a pass can split off, and so the memory, however many vertices it traces, and maxGuideDepth how often a region is halved.
	maxGuideLeaves = 8192
	maxGuideDepth  = 48
	// A quadrant of a region's directions is divided when it holds more than guideQuadShare of the light and tells as much as guideQuadRecords equally bright records. maxGuideQuadDepth is the finest division, which single precision directions still resolve.
	guideQuadShare    = 0.01
	guideQuadRecords  = 2
	maxGuideQuadDepth = 12
	// guidePrior is how many equally bright records the evenly spread light counts as that every node starts from, and guideTrustRecords how many make a region follow half of what it learned before that could be judged.
	guidePrior        = 2.0
	guideTrustRecords = 16
	// guideBatchTiles is how many tiles are traced before their records are applied, which bounds the records held at once.
	guideBatchTiles = 256
	guideSeed       = 0x6775696465
)

// PathGuidingOptions configures path guiding in [RenderCamera] after Müller et al. 2017, "Practical Path Guiding for Efficient Light-Transport Simulation": training passes of doubling length learn how much light arrives from each direction in each region of the scene, and the image's paths then follow what was learned part of the time. It helps where light arrives indirectly through a small part of the directions, such as a room lit through a door gap, and costs time where light sampling already finds the light.
type PathGuidingOptions struct {
	// Probability is the largest chance, up to 0.95, that a bounce off a diffuse or rough surface takes a learned direction rather than one of the surface's lobes; 0 uses 0.5. Each region of the scene uses as much of it as lowered the noise in training, which may be none, and a surface that also has sharp or transmissive lobes is guided in proportion to its broad ones.
	Probability float32
	// TrainingSamples is the number of samples per pixel traced to learn from before the image and left out of it, at most MaxCameraSamples; 0 uses a quarter of Samples, at least 1.
	TrainingSamples int
	// always lets tests follow the guide in every region, whether that lowers the noise or not.
	always bool
}

// validatePathGuiding checks the path guiding settings of o, whose Samples already has its default, and fills in their defaults.
func (o *CameraRenderOptions) validatePathGuiding() error {
	if o.PathGuiding == nil {
		return nil
	}
	g := *o.PathGuiding
	if o.DirectOnly {
		return errors.New("lightbake: path guiding cannot be combined with DirectOnly, which traces no indirect light")
	}
	// Written so that NaN fails.
	if !(g.Probability >= 0 && g.Probability <= maxGuidingProbability) {
		return fmt.Errorf("lightbake: path guiding probability %v must be within 0..%v (0 uses the default)", g.Probability, maxGuidingProbability)
	}
	if g.TrainingSamples < 0 || g.TrainingSamples > MaxCameraSamples {
		return fmt.Errorf("lightbake: path guiding training samples %d must be within 0..%d (0 uses the default)", g.TrainingSamples, MaxCameraSamples)
	}
	if g.Probability == 0 {
		g.Probability = defaultGuidingProbability
	}
	if g.TrainingSamples == 0 {
		g.TrainingSamples = max(o.Samples/4, 1)
	}
	o.PathGuiding = &g
	return nil
}

// guidePasses splits n training samples per pixel into passes that double in length, the last one taking what is left over.
func guidePasses(n int) []int {
	var passes []int
	for size := 1; n > 0; size *= 2 {
		if n < 3*size {
			// Too few remain for this pass and one twice as long.
			size = n
		}
		passes = append(passes, size)
		n -= size
	}
	return passes
}

// guideQuad is a node of a quadtree over the unit square: the weight of each quadrant, and the node that divides it, or 0.
type guideQuad struct {
	sum   [4]float32
	child [4]int32
}

func (q *guideQuad) total() float32 { return q.sum[0] + q.sum[1] + q.sum[2] + q.sum[3] }

// guideQuads is a distribution over directions, mapped onto the unit square with equal areas by squareOf; its first node is the root, and every node comes after its parent. Only the proportions within a node matter.
type guideQuads []guideQuad

// guideTally holds what was recorded in one quadrant: the sums of the records' light and of its square.
type guideTally struct {
	light, squares float32
}

func (a *guideTally) add(b guideTally) {
	a.light += b.light
	a.squares += b.squares
}

func (a guideTally) scale(k float32) guideTally {
	return guideTally{a.light * k, a.squares * k}
}

// count returns how many equally bright records would tell as much as those tallied: a few bright ones among many dark ones say little.
func (a guideTally) count() float32 {
	if !(a.squares > 0) {
		return 0
	}
	return a.light / a.squares * a.light
}

// squareOf maps unit direction d to the unit square: the longitude and the height of its point on the sphere.
func squareOf(d math3d.Vec3) (x, y float32) {
	const below1 = 1 - 1.0/(1<<24)
	x = float32(math.Atan2(float64(d.Y), float64(d.X)) / (2 * math.Pi))
	if x < 0 {
		x++
	}
	return min(x, below1), math3d.Clamp((d.Z+1)/2, 0, below1)
}

// directionOf is the inverse of squareOf.
func directionOf(x, y float32) math3d.Vec3 {
	z := 2*float64(y) - 1
	r := math.Sqrt(max(1-z*z, 0))
	s, c := math.Sincos(2 * math.Pi * float64(x))
	return math3d.Vec3{X: float32(r * c), Y: float32(r * s), Z: float32(z)}
}

// quadrant returns the quadrant of the unit square (x, y) is in, and its position within that quadrant.
func quadrant(x, y float32) (q int, qx, qy float32) {
	x, y = 2*x, 2*y
	if x >= 1 {
		x, q = x-1, 1
	}
	if y >= 1 {
		y, q = y-1, q|2
	}
	return q, x, y
}

// quadrantAt returns the undivided quadrant (x, y) is in and the node it belongs to.
func (t guideQuads) quadrantAt(x, y float32) (node int32, q int) {
	for {
		q, x, y = quadrant(x, y)
		if t[node].child[q] == 0 {
			return node, q
		}
		node = t[node].child[q]
	}
}

// pdf returns the solid-angle density with which sample draws direction d.
func (t guideQuads) pdf(d math3d.Vec3) float32 {
	x, y := squareOf(d)
	p := float32(1 / (4 * math.Pi))
	for i := int32(0); ; {
		var q int
		q, x, y = quadrant(x, y)
		n := &t[i]
		p *= 4 * n.sum[q] / n.total()
		if n.child[q] == 0 {
			return p
		}
		i = n.child[q]
	}
}

// sample draws a direction in proportion to the light from it.
func (t guideQuads) sample(rng *texelRNG) math3d.Vec3 {
	var x, y float32
	size := float32(1)
	for i := int32(0); ; {
		n := &t[i]
		u := rng.float32() * n.total()
		pick := 0
		for q, s := range n.sum {
			if !(s > 0) {
				continue
			}
			pick = q
			if u < s {
				break
			}
			u -= s
		}
		size /= 2
		x += size * float32(pick&1)
		y += size * float32(pick>>1)
		if n.child[pick] == 0 {
			return directionOf(x+size*rng.float32(), y+size*rng.float32())
		}
		i = n.child[pick]
	}
}

// guideLesson is what is recorded in a region: the tallies of the quadrants of quads, of which the divided ones are only set by weigh.
type guideLesson struct {
	quads   guideQuads
	tallies [][4]guideTally
}

func newGuideLesson() guideLesson {
	return guideLesson{quads: guideQuads{{}}, tallies: make([][4]guideTally, 1)}
}

func (l *guideLesson) add(r *guideRecord) {
	node, q := l.quads.quadrantAt(r.x, r.y)
	l.tallies[node][q].add(guideTally{r.e, r.e * r.e})
}

// weigh turns the tallies into the weights of quads and returns the tally of all directions. A quadrant weighs as much as its light, drawn toward the average of its node the fewer records there are, so that a direction nothing was seen from yet is still tried.
func (l *guideLesson) weigh() guideTally {
	var all guideTally
	for i := len(l.quads) - 1; i >= 0; i-- {
		n, tally := &l.quads[i], &l.tallies[i]
		all = guideTally{}
		for q, c := range n.child {
			if c != 0 {
				var sum guideTally
				for _, t := range l.tallies[c] {
					sum.add(t)
				}
				tally[q] = sum
			}
			all.add(tally[q])
		}
		count := all.count()
		for q := range n.sum {
			n.sum[q] = 1
			if count > 0 {
				n.sum[q] = count*tally[q].light/all.light + guidePrior/4
			}
		}
	}
	return all
}

// refined returns l with the quadrants divided that hold more than guideQuadShare of the weight and enough records to tell their parts apart, for the next pass to add to.
func (l *guideLesson) refined() guideLesson {
	out := newGuideLesson()
	type item struct {
		from, to int32 // from is -1 below l's own nodes, where light is taken to spread evenly
		tally    guideTally
		share    float32
		depth    int
	}
	stack := []item{{share: 1, depth: 1}}
	for len(stack) > 0 {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for q := range 4 {
			from, tally, share := int32(-1), it.tally.scale(0.25), it.share/4
			if it.from >= 0 {
				n := &l.quads[it.from]
				tally, share = l.tallies[it.from][q], it.share*n.sum[q]/n.total()
				if c := n.child[q]; c != 0 {
					from = c
				}
			}
			if share > guideQuadShare && tally.count() >= guideQuadRecords && it.depth < maxGuideQuadDepth {
				c := int32(len(out.quads))
				out.quads, out.tallies = append(out.quads, guideQuad{}), append(out.tallies, [4]guideTally{})
				out.quads[it.to].child[q] = c
				stack = append(stack, item{from, c, tally, share, it.depth + 1})
			} else {
				out.tallies[it.to][q] = tally
			}
		}
	}
	return out
}

// guideRegion is a leaf of the spatial tree: what the passes before the current one learned there, shared with the region it was split from, what is recorded for the next, and the number of the current pass's records.
type guideRegion struct {
	known guideQuads // nil until some light was recorded
	// trust is the share of the guiding probability to use here: what would have lowered the variance most in the latest pass, or a guess from the number of records while there is nothing to judge.
	trust float32
	// costs estimates the variance the current pass's records would have had for each of guideFractions of the guiding probability.
	costs   [len(guideFractions)]float64
	lesson  guideLesson
	records float64
	// halvings counts how often the region was split at the end of a pass.
	halvings int
}

// guideNode is a node of the spatial tree, which halves the scene's bounding cube along X, Y and Z in turn; region is set, and the children are not, at a leaf.
type guideNode struct {
	child  [2]int32
	region int32
}

// guideField is the learned light of a scene: the SD-tree of Müller et al. 2017. Tracing only reads it.
type guideField struct {
	probability float32
	// always makes every region trust what it learned.
	always  bool
	origin  math3d.Vec3
	scale   float32 // 1 / edge of the cube
	nodes   []guideNode
	regions []guideRegion
}

func newGuideField(bounds math3d.AABB, probability float32) *guideField {
	size := bounds.Max.Sub(bounds.Min)
	edge := max(size.X, size.Y, size.Z)
	f := &guideField{probability: probability, origin: bounds.Min, nodes: []guideNode{{}}, regions: []guideRegion{{lesson: newGuideLesson()}}}
	if edge > 0 && isFinite32(1/edge) {
		f.scale = 1 / edge
	}
	return f
}

// at returns the region pos is in.
func (f *guideField) at(pos math3d.Vec3) int32 {
	d := pos.Sub(f.origin).Scale(f.scale)
	p := [3]float32{d.X, d.Y, d.Z}
	n := &f.nodes[0]
	for axis := 0; n.child[0] != 0; axis = (axis + 1) % 3 {
		side := 0
		p[axis] *= 2
		if p[axis] >= 1 {
			p[axis]--
			side = 1
		}
		n = &f.nodes[n.child[side]]
	}
	return n.region
}

// guideRecord is light e that a path vertex in a region received from (x, y), divided by the density of its direction.
//
// known tells that the region had a distribution when the vertex was traced. Then moment is the square of the light it added to the sample, times that density; lobes and guide are the densities of its direction under the surface's lobes and that distribution, and share is the share of guided lobes, all for judging the guide.
type guideRecord struct {
	region                      int32
	x, y, e                     float32
	known                       bool
	moment, lobes, guide, share float32
}

// learn adds records to their regions. Each worker takes some regions and goes through all the records in order, so the sums do not depend on the number of workers.
func (f *guideField) learn(batches [][]guideRecord, workers int) {
	workers = min(workers, len(f.regions))
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for _, b := range batches {
				for i := range b {
					if r := &b[i]; int(r.region)%workers == w {
						g := &f.regions[r.region]
						g.records++
						if r.known {
							g.judge(r, f.probability)
						}
						if r.e > 0 {
							g.lesson.add(r)
						}
					}
				}
			}
		})
	}
	wg.Wait()
}

// guideFractions are the shares of the guiding probability a region chooses from.
var guideFractions = [...]float32{0, 0.125, 0.25, 0.5, 0.75, 1}

// judge adds what r would have contributed to the variance had the guide been followed more or less often. The distribution was learned from earlier passes, so r is a fair test of it.
func (g *guideRegion) judge(r *guideRecord, probability float32) {
	for i, c := range guideFractions {
		a := c * probability * r.share
		g.costs[i] += float64(r.moment / ((1-a)*r.lobes + a*r.guide))
	}
}

// fraction returns the share of the guiding probability that would have given the least variance.
func (g *guideRegion) fraction() float32 {
	best := 0
	for i, c := range g.costs {
		if c < g.costs[best] {
			best = i
		}
	}
	return guideFractions[best]
}

// endPass makes what was recorded known and, unless the pass was the last one, splits the regions with more than limit of its records and divides their directions for the next pass, which adds to the records.
func (f *guideField) endPass(limit float64, last bool) {
	var records float64
	for i := range f.regions {
		g := &f.regions[i]
		records += g.records
		if all := g.lesson.weigh(); all.light > 0 && isFinite32(all.light) {
			g.known = g.lesson.quads
			g.trust = all.count() / (all.count() + guideTrustRecords)
			if f.always {
				g.trust = 1
			} else if g.costs != ([len(guideFractions)]float64{}) {
				g.trust = g.fraction()
			}
		}
	}
	if last {
		for i := range f.regions {
			f.regions[i].lesson = guideLesson{}
		}
		return
	}
	limit = max(limit, records/(maxGuideLeaves/2))
	var split func(node int32, depth int)
	split = func(node int32, depth int) {
		if f.nodes[node].child[0] != 0 {
			for _, c := range f.nodes[node].child {
				split(c, depth+1)
			}
			return
		}
		r := f.nodes[node].region
		if depth >= maxGuideDepth || !(f.regions[r].records > limit) {
			return
		}
		// Which half the records fell in is not known, so each is taken to hold half of them.
		f.regions[r].records /= 2
		f.regions[r].halvings++
		first := int32(len(f.nodes))
		f.nodes = append(f.nodes, guideNode{region: r}, guideNode{region: int32(len(f.regions))})
		f.regions = append(f.regions, f.regions[r])
		f.nodes[node].child = [2]int32{first, first + 1}
		split(first, depth+1)
		split(first+1, depth+1)
	}
	split(0, 0)
	for i := range f.regions {
		g := &f.regions[i]
		g.lesson = g.lesson.refined()
		for q := range g.lesson.tallies {
			for k := range g.lesson.tallies[q] {
				g.lesson.tallies[q][k] = g.lesson.tallies[q][k].scale(float32(math.Ldexp(1, -g.halvings)))
			}
		}
		g.records, g.halvings = 0, 0
		g.costs = [len(guideFractions)]float64{}
	}
}

// guideVertex is a path vertex whose incoming light finish measures: the direction the path left it in, its cosine to the normal and its density, the path's throughput after it, and the sample's radiance before light from that direction was added.
type guideVertex struct {
	region             int32
	dir                math3d.Vec3
	cos, pdf           float32
	throughput, before math3d.Vec3
	// arrived is the throughput the path reached the vertex with, and known, lobes, guide and share are those of guideRecord.
	arrived             math3d.Vec3
	known               bool
	lobes, guide, share float32
}

// pathGuide guides the paths of one goroutine. A tracer without path guiding has none (nil), and its callers test for that, so such a render runs the code it always did.
//
// At a guided vertex the direction comes from the region's distribution with probability chance and from the surface's lobes otherwise. Both weigh it by the density of the mixture, as light sampling does (see mixed), so any distribution gives the same mean. The guide then picks the lobe a direction counts as in proportion to the density each lobe would have drawn it with, so bounce limits, clamps, ray visibility and passes treat it as they would without guiding.
type pathGuide struct {
	field *guideField
	// learning makes the paths leave records.
	learning bool
	records  []guideRecord
	path     []guideVertex
	// lift is how many times larger the path's throughput would be had the lobes alone drawn its directions; see spent.
	lift float32

	// The current vertex: whether its direction is worth recording, its region, the probability of following the guide, whether the path does, and the density of its direction under the surface's lobes alone.
	broad    bool
	region   int32
	chance   float32
	followed bool
	lobes    float32
	share    float32
	arrived  math3d.Vec3
}

// forPaths returns a guide with the state for another goroutine, or for another path traced at the same time.
func (g *pathGuide) forPaths() *pathGuide {
	if g == nil {
		return nil
	}
	return newPathGuide(g.field, g.learning)
}

func newPathGuide(field *guideField, learning bool) *pathGuide {
	return &pathGuide{field: field, learning: learning, lift: 1}
}

// spent reports whether a path is too dim to go on. A direction the guide favors has a high density and so leaves a small throughput however much light comes from it, which would end the very paths the guide is for; judged by the throughput the lobes alone would have left, paths end where they do without guiding.
//
//go:noinline
func (g *pathGuide) spent(throughput math3d.Vec3) bool {
	t := throughput.Scale(g.lift)
	return !(t.X >= 1e-4 || t.Y >= 1e-4 || t.Z >= 1e-4)
}

// broadShare returns the probability that a path leaves a surface through its diffuse, subsurface and rough glossy lobes, those worth guiding. A random walk under the surface is not: its exit has its own position and lobe.
func broadShare(s *surface, ms *microsurface) float32 {
	rough := func(s *surface) (p float32) {
		if s.alpha >= minGuidedAlpha {
			p += s.pSpec
		}
		if s.ccAlpha >= minGuidedAlpha {
			p += s.pCoat
		}
		return p
	}
	if ms != nil {
		p := ms.pDiffuse
		if all := ms.sp.glossyShare(); all > 0 {
			p += (1 - ms.pDiffuse) * rough(&ms.sp) / all
		}
		return min(p, 1)
	}
	p := s.pDiffuse + rough(s)
	if !s.randomWalkSub {
		p += s.pSub
	}
	return min(p, 1)
}

// arrive starts the vertex at pos, before its light sampling. The path ends at a last one.
//
//go:noinline
func (g *pathGuide) arrive(pos math3d.Vec3, s *surface, ms *microsurface, last bool) {
	g.broad, g.followed, g.chance, g.lobes = false, false, 0, 0
	if last {
		return
	}
	share := broadShare(s, ms)
	if !(share > 0) {
		return
	}
	g.broad, g.share, g.region = true, share, g.field.at(pos)
	if r := &g.field.regions[g.region]; r.known != nil {
		g.chance = g.field.probability * share * r.trust
	}
}

// mixed returns the density with which the path leaves the current vertex along l, given pdf, the density its lobes alone draw l with. A direction they never draw is never taken.
//
//go:noinline
func (g *pathGuide) mixed(pdf float32, l math3d.Vec3) float32 {
	if !(g.chance > 0) || !(pdf > 0) {
		return pdf
	}
	return (1-g.chance)*pdf + g.chance*g.field.regions[g.region].known.pdf(l)
}

// follows decides whether the path takes a learned direction; it draws a random number only where there is one to take.
//
//go:noinline
func (g *pathGuide) follows(throughput math3d.Vec3, rng *texelRNG) bool {
	g.arrived = throughput
	g.followed = false
	if g.chance > 0 {
		// The well spread numbers of the set opened for the direction are left to the direction: the choice comes from the independent stream, and the set, of which nothing was drawn yet, is opened again after it.
		rng.open(setBSDF, 0)
		g.followed = rng.float32() < g.chance
		rng.open(setBSDF, 3)
	}
	return g.followed
}

// sample draws a learned direction at the current vertex. It returns what microsurface.sample does, for the lobes of s, or of ms when that is not nil.
//
//go:noinline
func (g *pathGuide) sample(pos, n, fn, v math3d.Vec3, s *surface, ms *microsurface, occlusion float32, rng *texelRNG) (Ray, math3d.Vec3, float32, bool, bool) {
	l := g.field.regions[g.region].known.sample(rng)
	f, pdf, diffuse := guidedLobe(n, fn, v, l, s, ms, rng)
	mix := g.mixed(pdf, l)
	if f == (math3d.Vec3{}) || !(pdf > 0) || !isFinite32(mix) {
		return Ray{}, math3d.Vec3{}, 0, false, false
	}
	g.lobes = pdf
	return Ray{Origin: offsetToward(pos, fn, l, s.bias), Dir: l, start: closeBias(s.bias)}, f.Scale(occlusion / mix), mix, diffuse, true
}

// guidedLobe returns the light a surface scatters toward v from l, cosine included, the density its lobes draw l with, and whether l counts as sampled by a diffuse lobe, which it decides by chance as often as that lobe would have been the one to draw l. A microsurface's sample weighs only the lobe it picked, so the light is that lobe's, divided by its probability.
func guidedLobe(n, fn, v, l math3d.Vec3, s *surface, ms *microsurface, rng *texelRNG) (f math3d.Vec3, pdf float32, diffuse bool) {
	if ms != nil {
		if !ms.edge.over(ms.ng, fn, l) {
			return f, 0, false
		}
		pdf = ms.pdf(l)
		c := ms.diffuseCos(l)
		matte := ms.pDiffuse * c * invPi
		glossy := max(pdf-matte, 0)
		if l.Dot(ms.ng) <= 0 {
			glossy = 0
		}
		if !(matte+glossy > 0) {
			return f, 0, false
		}
		share := matte / (matte + glossy)
		var d math3d.Vec3
		if c > 0 {
			d, _ = ms.sp.lobes(ms.nd, ms.v, l)
			d = d.Scale(c)
		}
		if rng.float32() < share {
			return d.Scale(1 / share), pdf, true
		}
		rest := ms.evalCos(l).Sub(d)
		return math3d.Vec3{X: max(rest.X, 0), Y: max(rest.Y, 0), Z: max(rest.Z, 0)}.Scale(1 / (1 - share)), pdf, false
	}
	c := n.Dot(l)
	matte := s.pDiffuse * max(c, 0) * invPi
	if s.pSub > 0 && !s.randomWalkSub {
		f, pdf = s.evalCos(n, fn, v, l), s.pdf(n, v, l)
		matte += s.pSub * subsurfaceTerm(c, s.ssWrap) * invPi
	} else if c > 0 && s.edge.over(n, fn, l) {
		f, pdf = s.evalReflect(n, v, l).Scale(c), s.pdfReflect(n, v, l)
	}
	return f, pdf, rng.float32()*pdf < matte
}

// walks returns the path's throughput for a random walk under the surface, which only the lobes start and which leaves the surface elsewhere, unguided.
//
//go:noinline
func (g *pathGuide) walks(throughput math3d.Vec3) math3d.Vec3 {
	throughput = throughput.Scale(1 / (1 - g.chance))
	g.lift *= 1 - g.chance
	g.chance, g.broad = 0, false
	return throughput
}

// leaves ends the vertex when the path goes on along l with density pdf, 0 for one light sampling cannot draw, and the given throughput; radiance is what the sample has gathered so far. It returns the throughput and density that account for the guide when the direction came from the lobes, whose weights know nothing of it.
//
//go:noinline
func (g *pathGuide) leaves(l, n math3d.Vec3, pdf float32, throughput, radiance math3d.Vec3) (math3d.Vec3, float32) {
	if !g.followed {
		g.lobes = pdf
		if g.chance > 0 {
			if pdf > 0 {
				mix := g.mixed(pdf, l)
				throughput, pdf = throughput.Scale(pdf/mix), mix
			} else {
				throughput = throughput.Scale(1 / (1 - g.chance))
				g.lift *= 1 - g.chance
			}
		}
	}
	if g.chance > 0 && pdf > 0 {
		g.lift *= pdf / g.lobes
	}
	if g.learning && g.broad && pdf > 0 {
		p := guideVertex{region: g.region, dir: l, cos: float32(math.Abs(float64(n.Dot(l)))), pdf: pdf, throughput: throughput, before: radiance, arrived: g.arrived, lobes: g.lobes, share: g.share}
		if known := g.field.regions[g.region].known; known != nil {
			p.known, p.guide = true, known.pdf(l)
		}
		g.path = append(g.path, p)
	}
	return throughput, pdf
}

// finish records the light each vertex of a path received, now that the sample's radiance is known, and starts the next path. The light is weighed by its cosine to the surface, which most of a guided surface's lobes follow.
func (g *pathGuide) finish(radiance math3d.Vec3) {
	over := func(c, t float32) float32 {
		if !(t > 0) {
			return 0
		}
		return c / t
	}
	for i := range g.path {
		p := &g.path[i]
		light, t := radiance.Sub(p.before), p.throughput
		e := luminance(math3d.Vec3{X: over(light.X, t.X), Y: over(light.Y, t.Y), Z: over(light.Z, t.Z)}) * p.cos / p.pdf
		if !(e > 0) || !isFinite32(e) {
			e = 0
		}
		x, y := squareOf(p.dir)
		r := guideRecord{region: p.region, x: x, y: y, e: e, lobes: p.lobes, guide: p.guide, share: p.share}
		t = p.arrived
		if d := luminance(math3d.Vec3{X: over(light.X, t.X), Y: over(light.Y, t.Y), Z: over(light.Z, t.Z)}); p.known && isFinite32(d*d*p.pdf) {
			r.known, r.moment = true, d*d*p.pdf
		}
		g.records = append(g.records, r)
	}
	g.path, g.lift = g.path[:0], 1
}

// learnGuide traces the training passes of opts on the CPU and returns the guide for the image's paths, nil for an empty scene. A pass follows what the passes before it learned, and its samples have random streams of their own, so the guide depends on the scene, the camera and the options but not on Workers.
func (rt *rayTracer) learnGuide(inv math3d.Mat4, opts CameraRenderOptions, lens *cameraLens) *pathGuide {
	bounds, ok := rt.sceneBounds()
	if !ok {
		return nil
	}
	guide := newPathGuide(newGuideField(bounds, opts.PathGuiding.Probability), false)
	guide.field.always = opts.PathGuiding.always
	learner := *rt
	learner.passes, learner.rec = nil, nil
	learner.guide = guide.forPaths()
	learner.guide.learning = true
	o := opts
	o.Samples, o.SamplePlan, o.AdaptiveError, o.HardwareShadows = 1, nil, 0, false
	tilesX, tilesY := (o.Width+cameraTileSize-1)/cameraTileSize, (o.Height+cameraTileSize-1)/cameraTileSize
	tiles := tilesX * tilesY
	batches := make([][]guideRecord, min(tiles, guideBatchTiles))
	passes := guidePasses(opts.PathGuiding.TrainingSamples)
	sample := uint64(0)
	for i, samples := range passes {
		for range samples {
			stream := newTexelRNG(opts.Seed, guideSeed, sample, 0)
			o.Seed = stream.nextUint64()
			sample++
			for first := 0; first < tiles; first += len(batches) {
				batch := batches[:min(len(batches), tiles-first)]
				learner.traceGuideTiles(inv, o, lens, first, tilesX, batch)
				guide.field.learn(batch, o.Workers)
			}
		}
		guide.field.endPass(guideLeafRecords*math.Sqrt(float64(samples)), i == len(passes)-1)
	}
	return guide
}

// traceGuideTiles traces a sample per pixel of the tiles from first on and stores the records of each in its batch.
func (rt *rayTracer) traceGuideTiles(inv math3d.Mat4, o CameraRenderOptions, lens *cameraLens, first, tilesX int, batches [][]guideRecord) {
	next := make(chan int, len(batches))
	for i := range batches {
		next <- i
	}
	close(next)
	var wg sync.WaitGroup
	for range min(o.Workers, len(batches)) {
		wg.Go(func() {
			rt := rt.forWorker().recording()
			for i := range next {
				rt.guide.records = batches[i][:0]
				x0, y0 := (first+i)%tilesX*cameraTileSize, (first+i)/tilesX*cameraTileSize
				for y := y0; y < min(y0+cameraTileSize, o.Height); y++ {
					for x := x0; x < min(x0+cameraTileSize, o.Width); x++ {
						rt.renderPixel(inv, x, y, o, lens, nil)
					}
				}
				batches[i] = rt.guide.records
			}
		})
	}
	wg.Wait()
}
