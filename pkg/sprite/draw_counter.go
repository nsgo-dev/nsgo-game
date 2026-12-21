package sprite

// Break reason names recorded in DrawCounter.Reasons when a sprite or tile cannot join a DrawAtlas submission or a run is cut short.
const (
	// BreakTint reports a sprite or tile with a non-white tint.
	BreakTint = "tint"
	// BreakBlend reports a sprite with a non-default blend mode.
	BreakBlend = "blend"
	// BreakMask reports a sprite with an active clip mask.
	BreakMask = "mask"
	// BreakEffect reports a sprite with an active per-sprite Effect.
	BreakEffect = "effect"
	// BreakMirror reports a sprite or tile whose transform mirrors it (negative scale, flip, or diagonal flip).
	BreakMirror = "mirror"
	// BreakUnevenScale reports a sprite whose X and Y scales differ in magnitude.
	BreakUnevenScale = "unevenScale"
	// BreakSkew reports a sprite with non-zero SkewX or SkewY.
	BreakSkew = "skew"
	// BreakAlphaChange reports a run split because opacity changed (such as full vs faded sprites or differing tile opacity).
	BreakAlphaChange = "alphaChange"
	// BreakLone reports a single eligible sprite or tile that formed a run of one and drew alone.
	BreakLone = "lone"
	// BreakImageChange reports a run split because the source image or tileset changed.
	BreakImageChange = "imageChange"
	// BreakShaderChange reports a run split because the active shader or color matrix changed.
	BreakShaderChange = "shaderChange"
	// BreakFilter reports a sprite with an active per-sprite FilterStack.
	BreakFilter = "filter"
)

// DrawCounter counts the draw submissions of the batches, tilemaps, particle emitters and scenes it is attached to, and why runs left the one-call atlas path. Draw only adds to it; call Reset once per frame for per-frame figures. A nil counter costs nothing, and under -tags release every recording method compiles to a no-op.
type DrawCounter struct {
	// AtlasCalls counts Drawing.DrawAtlas submissions, and AtlasSprites the sprites or tiles in them.
	AtlasCalls, AtlasSprites int
	// MeshCalls counts Drawing.DrawVertices submissions of more than one sprite whose frame has a Mesh, and MeshSprites the sprites in them.
	MeshCalls, MeshSprites int
	// SingleCalls counts sprites or tiles drawn on their own.
	SingleCalls int
	// LayerCalls counts whole-layer single draw submissions such as cached tilemap layers and image layers.
	LayerCalls int
	// Reasons counts why sprites or tiles drew on their own or a run was cut short, keyed by the Break* constants ("tint", "blend", "mask", "effect", "filter", "mirror", "skew", "unevenScale", "alphaChange", "shaderChange", "lone" and "imageChange").
	Reasons map[string]int
}
