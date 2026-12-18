package anim3d

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// MorphPose holds a node's shape weights in glTF target order. Values can extend outside [0, 1].
type MorphPose struct {
	Weights []float32
	rest    []float32
}

type morphTrack struct {
	channel gltf.AnimationChannel
	rest    []float32
}

func (p *Pose) setMorph(node int, values, rest []float32) {
	if p.Morphs == nil {
		p.Morphs = make(map[int]MorphPose)
	}
	p.Morphs[node] = MorphPose{Weights: values, rest: rest}
}

func (p *Pose) copyMorphs(src Pose) {
	p.Morphs = nil
	for node, m := range src.Morphs {
		p.setMorph(node, slices.Clone(m.Weights), m.rest)
	}
}

func morphAt(weights []float32, i int) float32 {
	if i < len(weights) {
		return weights[i]
	}
	return 0
}

// A missing state contributes the model default. A missing overlay leaves the layer below untouched.
func blendMorphs(poses []Pose, weights []float32, invTotal float32) map[int]MorphPose {
	var out Pose
	for i, p := range poses {
		if weights[i] <= 0 {
			continue
		}
		for node, m := range p.Morphs {
			if _, ok := out.Morphs[node]; ok {
				continue
			}
			values := make([]float32, len(m.Weights))
			for k, q := range poses {
				if weights[k] <= 0 {
					continue
				}
				src := m.rest
				if other, ok := q.Morphs[node]; ok {
					src = other.Weights
				}
				for j := range values {
					values[j] += morphAt(src, j) * weights[k] * invTotal
				}
			}
			out.setMorph(node, values, m.rest)
		}
	}
	return out.Morphs
}

func morphDelta(target, ref Pose) map[int]MorphPose {
	var out Pose
	for node, m := range target.Morphs {
		origin := m.rest
		if r, ok := ref.Morphs[node]; ok {
			origin = r.Weights
		}
		delta := slices.Clone(m.Weights)
		for i := range delta {
			delta[i] -= morphAt(origin, i)
		}
		out.setMorph(node, delta, m.rest)
	}
	return out.Morphs
}

func layerMorphs(base, overlay Pose, strength float32, mask *BoneMask, add bool) map[int]MorphPose {
	var out Pose
	out.copyMorphs(base)
	for node, m := range overlay.Morphs {
		w := strength * mask.Weight(node)
		if w <= 0 {
			continue
		}
		below, ok := out.Morphs[node]
		if !ok {
			below = MorphPose{Weights: make([]float32, len(m.Weights)), rest: m.rest}
			copy(below.Weights, m.rest)
			out.setMorph(node, below.Weights, m.rest)
		}
		for i := range min(len(below.Weights), len(m.Weights)) {
			if add {
				below.Weights[i] += w * m.Weights[i]
			} else {
				below.Weights[i] = math3d.Lerp(below.Weights[i], m.Weights[i], w)
			}
		}
	}
	return out.Morphs
}

func (c *Clip) sampleMorphs(p *Pose, t float32) {
	for i := range c.morphs {
		tr := &c.morphs[i]
		a := gltf.Animation{Channels: []gltf.AnimationChannel{tr.channel}}
		if w, ok := gltf.SampleMorphWeights(a, tr.channel.TargetNode, t, nil); ok {
			p.setMorph(tr.channel.TargetNode, w, tr.rest)
		}
	}
}
