package scenemodel

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// rankedCaster is a shadow caster and how large a light sees it.
type rankedCaster struct {
	index int32
	size  float32
}

// crowdedOut reports which of casters to leave out of a local light's shadow pass so that the others fit into its slots: those the light, looking through vp, sees smallest. It returns nil when all of them fit. mask and culler are what the pass skips casters by, and the result is valid until the next call.
func (r *Renderer) crowdedOut(casters []resolvedShadowCaster, culler *shadowFrustumCuller, vp math3d.Mat4, mask, slots uint32) []bool {
	// Terrain and fur are drawn after the casters, from the same slots.
	room := int(slots)
	for i := range r.terrains {
		room -= len(r.terrains[i].visibleChunks)
	}
	for _, slot := range r.activeHandles {
		room -= len(r.handles[slot].furs)
	}
	room = max(room, 0)
	if len(casters) <= room {
		return nil
	}
	seen := r.shadowRanks[:0]
	for i := range casters {
		c := &casters[i]
		if mask != 0 && c.shadowLayer&mask == 0 {
			continue
		}
		size := float32(math.Inf(1))
		if !c.skipCull {
			if !culler.intersectsCenterExtents(c.cx, c.cy, c.cz, c.ex, c.ey, c.ez) {
				continue
			}
			// The perspective w is the distance along the light's view axis.
			w := vp[3]*c.cx + vp[7]*c.cy + vp[11]*c.cz + vp[15]
			size = (c.ex*c.ex + c.ey*c.ey + c.ez*c.ez) / max(w*w, 1e-6)
		}
		seen = append(seen, rankedCaster{index: int32(i), size: size})
	}
	r.shadowRanks = seen
	if len(seen) <= room {
		return nil
	}
	slices.SortFunc(seen, func(a, b rankedCaster) int {
		return cmp.Or(cmp.Compare(b.size, a.size), cmp.Compare(a.index, b.index))
	})
	out := slices.Grow(r.shadowCrowd[:0], len(casters))[:len(casters)]
	clear(out)
	for _, c := range seen[room:] {
		out[c.index] = true
	}
	r.shadowCrowd = out
	return out
}
