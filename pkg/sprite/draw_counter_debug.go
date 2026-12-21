//go:build !release

package sprite

import "github.com/nsgo-dev/nsgo/core"

// breakReasonsCap pre-sizes Reasons to hold all known break reasons without rehashing across frames.
const breakReasonsCap = 16

// Reset zeroes every count, keeping the Reasons map for zero-allocation reuse.
func (c *DrawCounter) Reset() {
	if c == nil {
		return
	}
	c.AtlasCalls = 0
	c.SingleCalls = 0
	c.AtlasSprites = 0
	c.MeshCalls = 0
	c.MeshSprites = 0
	c.LayerCalls = 0
	clear(c.Reasons)
}

// Atlas records one Drawing.DrawAtlas submission containing n sprites or tiles.
func (c *DrawCounter) Atlas(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.AtlasCalls++
	c.AtlasSprites += n
}

// Mesh records one Drawing.DrawVertices submission containing n mesh-frame sprites.
func (c *DrawCounter) Mesh(n int) {
	if c == nil || n <= 0 {
		return
	}
	c.MeshCalls++
	c.MeshSprites += n
}

// Single records one standalone draw submission and, when reason is non-empty, adds it to Reasons.
func (c *DrawCounter) Single(reason string) {
	if c == nil {
		return
	}
	c.SingleCalls++
	if reason != "" {
		c.Break(reason)
	}
}

// Layer records one whole-layer draw submission such as a cached tilemap layer or an image layer.
func (c *DrawCounter) Layer() {
	if c == nil {
		return
	}
	c.LayerCalls++
}

// Break records a batch-break reason without adding a draw call (for example, when an opacity or image change splits two runs).
func (c *DrawCounter) Break(reason string) {
	if c == nil || reason == "" {
		return
	}
	if c.Reasons == nil {
		c.Reasons = make(map[string]int, breakReasonsCap)
	}
	c.Reasons[reason]++
}

// DrawCalls returns the total number of draw calls recorded (AtlasCalls + MeshCalls + SingleCalls + LayerCalls).
func (c *DrawCounter) DrawCalls() int {
	if c == nil {
		return 0
	}
	return c.AtlasCalls + c.MeshCalls + c.SingleCalls + c.LayerCalls
}

// Sprites returns the total number of sprites and tiles drawn (AtlasSprites + MeshSprites + SingleCalls).
func (c *DrawCounter) Sprites() int {
	if c == nil {
		return 0
	}
	return c.AtlasSprites + c.MeshSprites + c.SingleCalls
}

// Batches returns the number of batched DrawAtlas and mesh DrawVertices submissions recorded (AtlasCalls + MeshCalls).
func (c *DrawCounter) Batches() int {
	if c == nil {
		return 0
	}
	return c.AtlasCalls + c.MeshCalls
}

func (b *Batch) recordSingleBreak(s *Sprite) {
	if b.Stats != nil {
		b.Stats.Single(s.atlasBreakReason())
	}
}

func (b *Batch) recordSingleReason(reason string) {
	if b.Stats != nil {
		b.Stats.Single(reason)
	}
}

func (b *Batch) recordAlphaChange() {
	if b.Stats != nil {
		b.Stats.Break(BreakAlphaChange)
	}
}

func (b *Batch) recordShaderChange() {
	if b.Stats != nil {
		b.Stats.Break(BreakShaderChange)
	}
}

func (b *Batch) recordLone() {
	if b.Stats != nil {
		b.Stats.Single(BreakLone)
	}
}

func (b *Batch) recordAtlas(n int) {
	if b.Stats != nil {
		b.Stats.Atlas(n)
	}
}

func (b *Batch) recordMesh(n int) {
	if b.Stats != nil {
		b.Stats.Mesh(n)
	}
}

// atlasBreakReason names, for DrawCounter, the first of atlasForm's conditions that keeps the sprite out of DrawAtlas; call it only when atlasForm returned false.
func (s *Sprite) atlasBreakReason() string {
	switch {
	case s.tinted():
		return BreakTint
	case s.Blend != core.CompositeSourceOver:
		return BreakBlend
	case s.Mask != nil && s.Mask.state() == maskActive:
		return BreakMask
	case s.effectActive():
		return BreakEffect
	case s.Filters != nil && s.Filters.Active():
		return BreakFilter
	}
	if m := s.Transform(); m.A*m.D-m.B*m.C < 0 {
		return BreakMirror
	}
	if s.SkewX != 0 || s.SkewY != 0 {
		return BreakSkew
	}
	return BreakUnevenScale
}
