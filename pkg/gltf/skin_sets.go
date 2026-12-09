package gltf

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
)

// maxSkinSets bounds how many JOINTS_n/WEIGHTS_n pairs a primitive may carry, so a crafted file cannot make the decoder probe attribute names without end.
const maxSkinSets = 16

// decodeExtraSkinSets decodes the JOINTS_n and WEIGHTS_n pairs after set 0 into prim.JointSets and prim.WeightSets, charging their decoded bytes like set 0. Every set past 0 must come as a pair, with one entry per position; the sets end at the first n that has neither attribute.
func (d *Document) decodeExtraSkinSets(prim *Primitive, attrs map[string]int, mi, pi int, decodedBytes *uint64) error {
	if prim.Joints0 == nil || prim.Weights0 == nil {
		for name := range attrs {
			var n int
			if (sscanSet(name, "JOINTS_", &n) || sscanSet(name, "WEIGHTS_", &n)) && n > 0 {
				return fmt.Errorf("gltf: mesh %d primitive %d has %s without the JOINTS_0 and WEIGHTS_0 pair", mi, pi, name)
			}
		}
		return nil
	}
	prim.JointSets = [][][4]uint16{prim.Joints0}
	prim.WeightSets = [][]math3d.Vec4{prim.Weights0}
	for n := 1; ; n++ {
		jn, wn := fmt.Sprintf("JOINTS_%d", n), fmt.Sprintf("WEIGHTS_%d", n)
		jIdx, hasJ := attrs[jn]
		wIdx, hasW := attrs[wn]
		if !hasJ && !hasW {
			return nil
		}
		if !hasJ {
			return fmt.Errorf("gltf: mesh %d primitive %d has %s without %s", mi, pi, wn, jn)
		}
		if !hasW {
			return fmt.Errorf("gltf: mesh %d primitive %d has %s without %s", mi, pi, jn, wn)
		}
		if n >= maxSkinSets {
			return fmt.Errorf("gltf: mesh %d primitive %d has more than %d JOINTS_n/WEIGHTS_n sets", mi, pi, maxSkinSets)
		}
		if jIdx < 0 || jIdx >= len(d.Accessors) || wIdx < 0 || wIdx >= len(d.Accessors) {
			return fmt.Errorf("gltf: mesh %d primitive %d %s or %s accessor is out of range", mi, pi, jn, wn)
		}
		if err := d.chargeDecodedBytes(decodedBytes, uint64(d.Accessors[jIdx].Count)*8); err != nil {
			return err
		}
		joints, err := d.ReadJoints(jIdx)
		if err != nil {
			return fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, jn, err)
		}
		if err := d.chargeDecodedBytes(decodedBytes, uint64(d.Accessors[wIdx].Count)*16); err != nil {
			return err
		}
		weights, err := d.ReadWeights(wIdx)
		if err != nil {
			return fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, wn, err)
		}
		if len(joints) != len(prim.Joints0) || len(weights) != len(prim.Weights0) {
			return fmt.Errorf("gltf: mesh %d primitive %d %s/%s have %d/%d entries, JOINTS_0/WEIGHTS_0 %d/%d", mi, pi, jn, wn, len(joints), len(weights), len(prim.Joints0), len(prim.Weights0))
		}
		prim.JointSets = append(prim.JointSets, joints)
		prim.WeightSets = append(prim.WeightSets, weights)
	}
}

// sscanSet reports whether name is prefix followed by a decimal set number, stored in n.
func sscanSet(name, prefix string, n *int) bool {
	if len(name) <= len(prefix) || name[:len(prefix)] != prefix {
		return false
	}
	v := 0
	for _, c := range name[len(prefix):] {
		if c < '0' || c > '9' || v > 1<<20 {
			return false
		}
		v = v*10 + int(c-'0')
	}
	*n = v
	return true
}

// Influences returns vertex v's four strongest joint influences across every JOINTS_n/WEIGHTS_n set, and the share of the vertex's total weight the other influences carried, which a four-influence skin cannot use.
//
// With one set, or when every set past 0 holds only zero weights for v, it returns JOINTS_0 and WEIGHTS_0 unchanged and 0. Otherwise it adds up the weights of a joint named more than once, keeps the four largest (a tie keeps the influence from the lower set and slot), and returns them largest first with zero weights after them. Weights stay as authored, not normalized; weights that are not positive count as zero. v must be below len(p.Joints0) and len(p.Weights0).
func (p *Primitive) Influences(v int) (joints [4]uint16, weights math3d.Vec4, dropped float32) {
	joints, weights = p.Joints0[v], p.Weights0[v]
	extra := false
	for n := 1; n < len(p.WeightSets) && n < len(p.JointSets); n++ {
		if v >= len(p.WeightSets[n]) || v >= len(p.JointSets[n]) {
			continue
		}
		if w := p.WeightSets[n][v]; w.X > 0 || w.Y > 0 || w.Z > 0 || w.W > 0 {
			extra = true
			break
		}
	}
	if !extra {
		return joints, weights, 0
	}
	type influence struct {
		joint  uint16
		weight float32
	}
	var all []influence
	var total float32
	for n := 0; n < len(p.WeightSets) && n < len(p.JointSets); n++ {
		if v >= len(p.WeightSets[n]) || v >= len(p.JointSets[n]) {
			continue
		}
		js, w := p.JointSets[n][v], p.WeightSets[n][v]
		for i, wi := range [4]float32{w.X, w.Y, w.Z, w.W} {
			if !(wi > 0) {
				continue
			}
			total += wi
			if k := slices.IndexFunc(all, func(in influence) bool { return in.joint == js[i] }); k >= 0 {
				all[k].weight += wi
				continue
			}
			all = append(all, influence{js[i], wi})
		}
	}
	slices.SortStableFunc(all, func(a, b influence) int {
		switch {
		case a.weight > b.weight:
			return -1
		case a.weight < b.weight:
			return 1
		}
		return 0
	})
	var ws [4]float32
	for i := 0; i < len(all) && i < 4; i++ {
		joints[i], ws[i] = all[i].joint, all[i].weight
	}
	for i := len(all); i < 4; i++ {
		joints[i], ws[i] = 0, 0
	}
	var lost float32
	for i := 4; i < len(all); i++ {
		lost += all[i].weight
	}
	if total > 0 {
		dropped = lost / total
	}
	return joints, math3d.Vec4{X: ws[0], Y: ws[1], Z: ws[2], W: ws[3]}, dropped
}

// InfluenceLoss sums up what keeping four influences per vertex drops from a primitive or model with more than four.
type InfluenceLoss struct {
	// Vertices counts the vertices whose influences past the strongest four carry weight.
	Vertices int
	// MaxDropped is the largest share of one vertex's total weight dropped, from 0 to 1.
	MaxDropped float32
}

// Add folds o into l.
func (l *InfluenceLoss) Add(o InfluenceLoss) {
	l.Vertices += o.Vertices
	l.MaxDropped = max(l.MaxDropped, o.MaxDropped)
}

// InfluenceLoss reports the vertices whose influences past the four Influences keeps carry weight, which is never the case with a single JOINTS_0/WEIGHTS_0 set.
func (p *Primitive) InfluenceLoss() InfluenceLoss {
	var l InfluenceLoss
	if len(p.WeightSets) < 2 {
		return l
	}
	n := min(len(p.Joints0), len(p.Weights0))
	for v := range n {
		if _, _, d := p.Influences(v); d > 0 {
			l.Vertices++
			l.MaxDropped = max(l.MaxDropped, d)
		}
	}
	return l
}
