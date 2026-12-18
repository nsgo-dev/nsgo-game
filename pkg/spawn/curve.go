package spawn

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// curveSpec holds precomputed tables for one Curve so AppendStep allocates nothing
// and evaluates piecewise-linear rate integrals and mixes deterministically at any step rate.
type curveSpec struct {
	curve      Curve
	cumArea    []float64
	enemies    []string
	weights    [][]float64 // weights[keyframeIdx][enemyIdx]
	budgets    []int       // budgets[enemyIdx], 0 when unbounded
	kindIdx    []int       // index into Director.liveKind for budgeted enemies, -1 otherwise
	capTimes   []float64   // keyframes with MaxLive > 0
	capValues  []float64
	hasCapKeys bool
}

func compileCurve(c Curve, kindIndex map[string]int) curveSpec {
	kfs := c.Keyframes
	cum := make([]float64, len(kfs))
	for i := 0; i+1 < len(kfs); i++ {
		span := kfs[i+1].At - kfs[i].At
		avg := float64(0.5 * (kfs[i].Rate + kfs[i+1].Rate))
		cum[i+1] = detmath.MulAdd64(avg, span, cum[i])
	}

	enemySet := make(map[string]struct{})
	for _, kf := range kfs {
		for name := range kf.Mix {
			enemySet[name] = struct{}{}
		}
	}
	enemies := make([]string, 0, len(enemySet))
	for name := range enemySet {
		enemies = append(enemies, name)
	}
	slices.Sort(enemies)

	weights := make([][]float64, len(kfs))
	for ki, kf := range kfs {
		row := make([]float64, len(enemies))
		for ei, name := range enemies {
			row[ei] = kf.Mix[name]
		}
		weights[ki] = row
	}

	budgets := make([]int, len(enemies))
	kIdx := make([]int, len(enemies))
	for ei, name := range enemies {
		if b := c.Budgets[name]; b > 0 {
			budgets[ei] = b
			kIdx[ei] = kindIndex[name]
		} else {
			kIdx[ei] = -1
		}
	}

	var capTimes, capValues []float64
	for _, kf := range kfs {
		if kf.MaxLive > 0 {
			capTimes = append(capTimes, kf.At)
			capValues = append(capValues, float64(kf.MaxLive))
		}
	}

	return curveSpec{
		curve:      c,
		cumArea:    cum,
		enemies:    enemies,
		weights:    weights,
		budgets:    budgets,
		kindIdx:    kIdx,
		capTimes:   capTimes,
		capValues:  capValues,
		hasCapKeys: len(capTimes) > 0,
	}
}

// integral returns the exact piecewise-linear integral of rate(u) from 0 to t.
func (cs *curveSpec) integral(t float64) float64 {
	kfs := cs.curve.Keyframes
	if len(kfs) == 0 || t < kfs[0].At {
		return 0
	}
	last := len(kfs) - 1
	if t >= kfs[last].At {
		return detmath.MulAdd64(kfs[last].Rate, t-kfs[last].At, cs.cumArea[last])
	}
	// Find segment i where kfs[i].At <= t < kfs[i+1].At.
	i := 0
	for i+1 < last && t >= kfs[i+1].At {
		i++
	}
	t0, t1 := kfs[i].At, kfs[i+1].At
	r0, r1 := kfs[i].Rate, kfs[i+1].Rate
	u := t - t0
	span := t1 - t0
	frac := u / span
	rt := detmath.MulAdd64(r1-r0, frac, r0)
	avg := float64(0.5 * (r0 + rt))
	return detmath.MulAdd64(avg, u, cs.cumArea[i])
}

// maxCurveDue caps float64-to-int conversions below both 2^53 (exact float64 integers)
// and math.MaxInt32 so huge finite dt values behave identically on amd64, arm64, and 32-bit targets.
const maxCurveDue = math.MaxInt32 - 1

// dueCount returns the total number of spawns due by elapsed time t.
func (cs *curveSpec) dueCount(t float64) int {
	n := cs.integral(t)
	if !(n > 0) {
		return 0
	}
	if n >= float64(maxCurveDue) {
		return maxCurveDue
	}
	return int(math.Floor(n + countEps))
}

// spawnTime returns the exact run time t at which the 1-based s-th spawn becomes due (integral(t) == s).
func (cs *curveSpec) spawnTime(s int) float64 {
	kfs := cs.curve.Keyframes
	last := len(kfs) - 1
	target := float64(s)
	if target > cs.cumArea[last] {
		rate := kfs[last].Rate
		if rate <= 0 {
			return kfs[last].At
		}
		return kfs[last].At + (target-cs.cumArea[last])/rate
	}
	// Find first segment i whose cumulative area reaches target.
	i := 0
	for i < last && cs.cumArea[i+1] < target {
		i++
	}
	if i >= last {
		return kfs[last].At
	}
	t0, t1 := kfs[i].At, kfs[i+1].At
	r0, r1 := kfs[i].Rate, kfs[i+1].Rate
	span := t1 - t0
	d := target - cs.cumArea[i]
	if d <= 0 {
		return t0
	}
	slope := (r1 - r0) / span
	var u float64
	if math.Abs(slope) <= 1e-15 {
		if r0 <= 0 {
			u = span
		} else {
			u = d / r0
		}
	} else {
		// Solve 0.5*slope*u^2 + r0*u - d = 0 using the cancellation-free form u = 2*d / (r0 + sqrt(r0^2 + 2*slope*d)).
		disc := detmath.MulAdd64(float64(2*slope), d, float64(r0*r0))
		if disc < 0 {
			disc = 0
		}
		denom := r0 + math.Sqrt(disc)
		if denom <= 0 {
			u = span
		} else {
			u = float64(2*d) / denom
		}
	}
	if u < 0 {
		u = 0
	} else if u > span {
		u = span
	}
	return t0 + u
}

// capAt returns the curve's own live cap at elapsed time t, or 0 when neither the curve
// nor its keyframes specify one (so the director falls back to Document.MaxLive).
func (cs *curveSpec) capAt(t float64) int {
	if !cs.hasCapKeys {
		return cs.curve.MaxLive
	}
	if len(cs.capTimes) == 1 || t <= cs.capTimes[0] {
		return int(cs.capValues[0])
	}
	last := len(cs.capTimes) - 1
	if t >= cs.capTimes[last] {
		return int(cs.capValues[last])
	}
	i := 0
	for i+1 < last && t >= cs.capTimes[i+1] {
		i++
	}
	t0, t1 := cs.capTimes[i], cs.capTimes[i+1]
	v0, v1 := cs.capValues[i], cs.capValues[i+1]
	frac := (t - t0) / (t1 - t0)
	v := detmath.MulAdd64(v1-v0, frac, v0)
	if v < 1 {
		return 1
	}
	return int(math.Floor(v + countEps))
}

func (cs *curveSpec) fillRow(row []float64, liveKind []int, scratch []float64) (rawTotal, total float64) {
	for i := range len(cs.enemies) {
		w := row[i]
		rawTotal += w
		if b := cs.budgets[i]; b > 0 && liveKind[cs.kindIdx[i]] >= b {
			w = 0
		}
		scratch[i] = w
		total += w
	}
	return rawTotal, total
}

// pickEnemy evaluates the interpolated mix at time t, filters out enemies that have
// reached their per-kind budget, and draws one enemy deterministically from s.
// It uses scratch (len >= len(cs.enemies)) to avoid heap allocations.
func (cs *curveSpec) pickEnemy(s *random.Stream, t float64, liveKind []int, scratch []float64) (string, int, bool) {
	kfs := cs.curve.Keyframes
	n := len(cs.enemies)
	if n == 0 || len(kfs) == 0 {
		return "", -1, false
	}
	last := len(kfs) - 1
	var total float64
	switch {
	case t <= kfs[0].At:
		_, total = cs.fillRow(cs.weights[0], liveKind, scratch)
	case t >= kfs[last].At:
		var rawTotal float64
		rawTotal, total = cs.fillRow(cs.weights[last], liveKind, scratch)
		if rawTotal <= 0 && last > 0 {
			_, total = cs.fillRow(cs.weights[last-1], liveKind, scratch)
		}
	default:
		i := 0
		for i+1 < last && t >= kfs[i+1].At {
			i++
		}
		frac := (t - kfs[i].At) / (kfs[i+1].At - kfs[i].At)
		if frac <= 0 {
			var rawTotal float64
			rawTotal, total = cs.fillRow(cs.weights[i], liveKind, scratch)
			if rawTotal <= 0 && i > 0 {
				_, total = cs.fillRow(cs.weights[i-1], liveKind, scratch)
			}
		} else {
			r0, r1 := cs.weights[i], cs.weights[i+1]
			for ei := range n {
				w := detmath.MulAdd64(r1[ei]-r0[ei], frac, r0[ei])
				if w < 0 {
					w = 0
				}
				if b := cs.budgets[ei]; b > 0 && liveKind[cs.kindIdx[ei]] >= b {
					w = 0
				}
				scratch[ei] = w
				total += w
			}
		}
	}
	if !(total > 0) {
		return "", -1, false
	}
	roll := s.Range(0, total)
	acc := 0.0
	chosen := -1
	for i := range n {
		w := scratch[i]
		if w <= 0 {
			continue
		}
		chosen = i
		acc += w
		if roll < acc {
			break
		}
	}
	if chosen < 0 {
		return "", -1, false
	}
	return cs.enemies[chosen], cs.kindIdx[chosen], true
}
