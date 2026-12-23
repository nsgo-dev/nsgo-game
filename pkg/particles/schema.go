package particles

import "time"

// EmitterDoc describes the versioned YAML schema of a 2D particle emitter definition (version: 1) for JSON Schema generation.
type EmitterDoc struct {
	// Version is the schema version; it must be FormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// EmitterFieldsDoc holds the emitter fields written alongside version at the top level.
	EmitterFieldsDoc `yaml:",inline"`
}

// EmitterFieldsDoc describes the fields of a 2D particle emitter configuration (used at the top level and inside sub-emitters without version).
type EmitterFieldsDoc struct {
	// X is the emitter's default horizontal position in points.
	X float32 `yaml:"x,omitempty"`
	// Y is the emitter's default vertical position in points.
	Y float32 `yaml:"y,omitempty"`
	// Rotation is the emitter's rotation in radians, clockwise on screen.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Space controls whether particles simulate in world coordinates ("world") or emitter-local coordinates ("local").
	Space string `yaml:"space,omitempty" schema:"enum=world|local"`
	// Shape controls where new particles spawn relative to the emitter's origin.
	Shape *ShapeDoc `yaml:"shape,omitempty"`
	// Rate is how many particles emit per second during Update (0 disables continuous emission; at most 100000).
	Rate float32 `yaml:"rate,omitempty" schema:"minimum=0,maximum=100000"`
	// RateCurve optionally scales Rate over rateCurveDuration; empty leaves Rate constant.
	RateCurve []FloatStopDoc `yaml:"rateCurve,omitempty"`
	// RateCurveDuration is the elapsed duration over which rateCurve is evaluated as a Go duration string such as "1s".
	RateCurveDuration time.Duration `yaml:"rateCurveDuration,omitempty"`
	// Bursts schedules automatic bursts of particles at specific elapsed times during Update.
	Bursts []BurstDoc `yaml:"bursts,omitempty"`
	// Prewarm is how long the emitter simulates in fixed steps before the first draw as a Go duration string such as "1.5s".
	Prewarm time.Duration `yaml:"prewarm,omitempty"`
	// MaxParticles caps how many particles may be live at once (defaults to 256 when 0 or omitted; at most 100000).
	MaxParticles int `yaml:"maxParticles,omitempty" schema:"minimum=0,maximum=100000"`
	// Overflow controls what happens when emission reaches maxParticles: "drop" (default) or "killOldest".
	Overflow string `yaml:"overflow,omitempty" schema:"enum=drop|killOldest"`
	// LifetimeMin is the minimum particle lifetime as a Go duration string such as "300ms".
	LifetimeMin time.Duration `yaml:"lifetimeMin,omitempty"`
	// LifetimeMax is the maximum particle lifetime as a Go duration string such as "700ms".
	LifetimeMax time.Duration `yaml:"lifetimeMax,omitempty"`
	// SpeedMin is the minimum initial particle speed in points per second.
	SpeedMin float32 `yaml:"speedMin,omitempty"`
	// SpeedMax is the maximum initial particle speed in points per second.
	SpeedMax float32 `yaml:"speedMax,omitempty"`
	// AngleMin is the minimum initial direction of travel in radians, clockwise from +X (or an offset from the outward radial direction when angleMode is "radial").
	AngleMin float32 `yaml:"angleMin,omitempty"`
	// AngleMax is the maximum initial direction of travel in radians, clockwise from +X (or an offset from the outward radial direction when angleMode is "radial").
	AngleMax float32 `yaml:"angleMax,omitempty"`
	// AngleMode selects whether initial velocity angles use angleMin/angleMax directly ("fixed", default) or add them to the outward radial direction at the spawn position ("radial").
	AngleMode string `yaml:"angleMode,omitempty" schema:"enum=fixed|radial"`
	// GravityX is constant horizontal acceleration in points per second squared.
	GravityX float32 `yaml:"gravityX,omitempty"`
	// GravityY is constant vertical acceleration in points per second squared.
	GravityY float32 `yaml:"gravityY,omitempty"`
	// GravityScale multiplies project physics.gravity2D (or WorldGravityX/Y) and adds it to gravityX/gravityY.
	GravityScale float32 `yaml:"gravityScale,omitempty"`
	// DampingMin is the minimum of each particle's damping, picked at spawn: how much its speed drops per second, in points per second squared; zero or negative does not damp.
	DampingMin float32 `yaml:"dampingMin,omitempty"`
	// DampingMax is the maximum of each particle's damping, picked at spawn; a value not above dampingMin uses dampingMin.
	DampingMax float32 `yaml:"dampingMax,omitempty"`
	// DampingCurve optionally multiplies each particle's damping over normalized lifetime in [0, 1].
	DampingCurve []FloatStopDoc `yaml:"dampingCurve,omitempty"`
	// RadialAccelMin is the minimum of each particle's acceleration away from the emitter's position (the local origin in local space), picked at spawn, in points per second squared; negative pulls particles in.
	RadialAccelMin float32 `yaml:"radialAccelMin,omitempty"`
	// RadialAccelMax is the maximum of each particle's radial acceleration, picked at spawn; a value not above radialAccelMin uses radialAccelMin.
	RadialAccelMax float32 `yaml:"radialAccelMax,omitempty"`
	// RadialAccelCurve optionally multiplies each particle's radial acceleration over normalized lifetime in [0, 1].
	RadialAccelCurve []FloatStopDoc `yaml:"radialAccelCurve,omitempty"`
	// TangentialAccelMin is the minimum of each particle's acceleration at right angles to its radial direction, clockwise on screen when positive, picked at spawn, in points per second squared.
	TangentialAccelMin float32 `yaml:"tangentialAccelMin,omitempty"`
	// TangentialAccelMax is the maximum of each particle's tangential acceleration, picked at spawn; a value not above tangentialAccelMin uses tangentialAccelMin.
	TangentialAccelMax float32 `yaml:"tangentialAccelMax,omitempty"`
	// TangentialAccelCurve optionally multiplies each particle's tangential acceleration over normalized lifetime in [0, 1].
	TangentialAccelCurve []FloatStopDoc `yaml:"tangentialAccelCurve,omitempty"`
	// OrbitVelocityMin is the minimum per-particle orbital angular speed around the emitter origin in turns per second (clockwise when positive).
	OrbitVelocityMin float32 `yaml:"orbitVelocityMin,omitempty"`
	// OrbitVelocityMax is the maximum per-particle orbital angular speed around the emitter origin in turns per second.
	OrbitVelocityMax float32 `yaml:"orbitVelocityMax,omitempty"`
	// OrbitVelocityCurve optionally multiplies per-particle orbital speed over normalized lifetime in [0, 1] (or sets it directly in turns per second when orbitVelocityMin/Max are 0).
	OrbitVelocityCurve []FloatStopDoc `yaml:"orbitVelocityCurve,omitempty"`
	// VelocityOverLifetime adds a per-axis velocity offset evaluated over normalized lifetime in [0, 1].
	VelocityOverLifetime *VelocityOverLifetime2DDoc `yaml:"velocityOverLifetime,omitempty"`
	// SpeedCurve optionally multiplies each particle's effective movement speed over normalized lifetime in [0, 1].
	SpeedCurve []FloatStopDoc `yaml:"speedCurve,omitempty"`
	// LimitVelocity caps particle speed over normalized lifetime in [0, 1] with configurable dampen in [0, 1].
	LimitVelocity *LimitVelocityDoc `yaml:"limitVelocity,omitempty"`
	// DragQuadratic applies quadratic velocity drag dv/dt = -dragQuadratic * v^2 (>= 0).
	DragQuadratic float32 `yaml:"dragQuadratic,omitempty" schema:"minimum=0"`
	// DragMultipliedBySize scales linear damping and quadratic drag by each particle's current size when true.
	DragMultipliedBySize bool `yaml:"dragMultipliedBySize,omitempty"`
	// ScaleMin is the minimum per-particle scale multiplier applied on top of sizeCurve.
	ScaleMin float32 `yaml:"scaleMin,omitempty" schema:"minimum=0"`
	// ScaleMax is the maximum per-particle scale multiplier applied on top of sizeCurve.
	ScaleMax float32 `yaml:"scaleMax,omitempty" schema:"minimum=0"`
	// InitialRotationMin is the minimum starting particle rotation in radians.
	InitialRotationMin float32 `yaml:"initialRotationMin,omitempty"`
	// InitialRotationMax is the maximum starting particle rotation in radians.
	InitialRotationMax float32 `yaml:"initialRotationMax,omitempty"`
	// RotationSpeedMin is the minimum angular velocity in radians per second.
	RotationSpeedMin float32 `yaml:"rotationSpeedMin,omitempty"`
	// RotationSpeedMax is the maximum angular velocity in radians per second.
	RotationSpeedMax float32 `yaml:"rotationSpeedMax,omitempty"`
	// SizeCurve scales each particle over its normalized lifetime in [0, 1].
	SizeCurve []FloatStopDoc `yaml:"sizeCurve,omitempty"`
	// SizeCurveMax, when set, forms the upper curve for random per-particle interpolation with sizeCurve.
	SizeCurveMax []FloatStopDoc `yaml:"sizeCurveMax,omitempty"`
	// AlphaCurve fades each particle's opacity over its normalized lifetime in [0, 1].
	AlphaCurve []FloatStopDoc `yaml:"alphaCurve,omitempty"`
	// AlphaCurveMax, when set, forms the upper curve for random per-particle interpolation with alphaCurve.
	AlphaCurveMax []FloatStopDoc `yaml:"alphaCurveMax,omitempty"`
	// RotationCurve adds rotation in radians over a particle's normalized lifetime in [0, 1].
	RotationCurve []FloatStopDoc `yaml:"rotationCurve,omitempty"`
	// RotationCurveMax, when set, forms the upper curve for random per-particle interpolation with rotationCurve.
	RotationCurveMax []FloatStopDoc `yaml:"rotationCurveMax,omitempty"`
	// ColorCurve tints each particle over its normalized lifetime in [0, 1].
	ColorCurve []ColorStopDoc `yaml:"colorCurve,omitempty"`
	// StartColor is a gradient sampled once at a random point per particle at spawn and multiplied with colorCurve.
	StartColor []ColorStopDoc `yaml:"startColor,omitempty"`
	// Seed seeds the emitter's deterministic PCG PRNG.
	Seed uint64 `yaml:"seed,omitempty"`
	// Z sets the sprite Z draw order of emitted particles.
	Z int `yaml:"z,omitempty"`
	// DrawOrder selects whether live particles draw "oldestFirst" (default, newest on top) or "youngestFirst" (oldest on top).
	DrawOrder string `yaml:"drawOrder,omitempty" schema:"enum=oldestFirst|youngestFirst"`
	// Blend selects how particles composite onto the drawing: "alpha" (default), "additive", "multiply" or "screen".
	Blend string `yaml:"blend,omitempty" schema:"enum=alpha|additive|multiply|screen"`
	// AlignToVelocity rotates each particle along its velocity vector atan2(VY, VX).
	AlignToVelocity bool `yaml:"alignToVelocity,omitempty"`
	// VelocityStretch elongates each particle along local X by 1 + speed*velocityStretch.
	VelocityStretch float32 `yaml:"velocityStretch,omitempty" schema:"minimum=0"`
	// StretchMin clamps the velocity-stretch multiplier from below when > 0.
	StretchMin float32 `yaml:"stretchMin,omitempty" schema:"minimum=0"`
	// StretchMax clamps the velocity-stretch multiplier from above when > 0.
	StretchMax float32 `yaml:"stretchMax,omitempty" schema:"minimum=0"`
	// Flipbook configures animated sequential or grid-atlas frame playback.
	Flipbook *Flipbook2DDoc `yaml:"flipbook,omitempty"`
	// Attractors lists world-space 2D force fields (point, vortex, box wind, vector field) applied during Update.
	Attractors []Attractor2DDoc `yaml:"attractors,omitempty"`
	// Turbulence configures seeded divergence-free 2D curl-of-value-noise turbulence.
	Turbulence *Turbulence2DDoc `yaml:"turbulence,omitempty"`
	// FrameNames lists the atlas frame names particles pick from at spawn time.
	FrameNames []string `yaml:"frameNames,omitempty"`
	// Collision configures optional particle collision response.
	Collision *CollisionDoc `yaml:"collision,omitempty"`
	// Trail configures optional per-particle 2D ribbon trails.
	Trail *TrailDoc `yaml:"trail,omitempty"`
	// SubEmitters configures child bursts triggered on particle birth, death or collision.
	SubEmitters []SubEmitterDoc `yaml:"subEmitters,omitempty"`
}

// ShapeDoc describes a 2D emission shape in YAML.
type ShapeDoc struct {
	// Kind selects the shape: "point", "circle", "ring", "rect", "line", "points" or "image".
	Kind string `yaml:"kind,omitempty" schema:"enum=point|circle|ring|rect|line|points|image"`
	// Radius is the outer radius in points for "circle" and "ring" shapes.
	Radius float32 `yaml:"radius,omitempty"`
	// InnerRadius is the optional inner radius in points for annulus emission on "circle" and "ring" shapes.
	InnerRadius float32 `yaml:"innerRadius,omitempty" schema:"minimum=0"`
	// Width is the width in points for a "rect" shape.
	Width float32 `yaml:"width,omitempty"`
	// Height is the height in points for a "rect" shape.
	Height float32 `yaml:"height,omitempty"`
	// Length is the segment length in points for a "line" shape.
	Length float32 `yaml:"length,omitempty" schema:"minimum=0"`
	// EmitFrom selects the emission region for a "rect" shape: "volume" (default) or "outline".
	EmitFrom string `yaml:"emitFrom,omitempty" schema:"enum=volume|outline"`
	// Arc limits angular emission on "circle" and "ring" shapes to a sector in (0, 2π] radians measured from local +X.
	Arc *float32 `yaml:"arc,omitempty" schema:"exclusiveMinimum=0,maximum=6.2831855"`
	// Offset shifts spawn positions in emitter-local coordinates before emitter rotation and translation.
	Offset *Vec2Doc `yaml:"offset,omitempty"`
	// Rotation rotates spawn positions and shape outward directions in radians (clockwise on screen) before offset and the emitter's own transform.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Scale scales spawn positions and shape outward directions before rotation and offset (omitted or zero means 1, 1).
	Scale *Vec2Doc `yaml:"scale,omitempty"`
	// Points lists explicit local spawn positions for a "points" shape.
	Points []Vec2Doc `yaml:"points,omitempty"`
	// Normals lists optional per-point outward directions matching points in length for a "points" shape.
	Normals []Vec2Doc `yaml:"normals,omitempty"`
	// Path is the project-relative image asset path (PNG, JPEG or WebP) for an "image" mask shape.
	Path string `yaml:"path,omitempty"`
	// AlphaThreshold is the minimum normalized pixel alpha in [0, 1] for an "image" mask shape (0 defaults to 0.5).
	AlphaThreshold float32 `yaml:"alphaThreshold,omitempty" schema:"minimum=0,maximum=1"`
	// Outline restricts an "image" mask shape to boundary pixels instead of all opaque pixels.
	Outline bool `yaml:"outline,omitempty"`
}

// BurstDoc describes one scheduled particle burst in YAML.
type BurstDoc struct {
	// Time is the elapsed emitter time when the first burst fires, as a Go duration string such as "250ms".
	Time time.Duration `yaml:"time,omitempty"`
	// Count is the minimum number of particles emitted on each firing (at most 100000).
	Count int `yaml:"count,omitempty" schema:"minimum=0,maximum=100000"`
	// CountMax, when greater than count, picks a uniform random integer count in [count, countMax] inclusive on each firing (at most 100000).
	CountMax int `yaml:"countMax,omitempty" schema:"minimum=0,maximum=100000"`
	// Cycles is how many times the burst fires (0 or 1 means once; negative repeats indefinitely every interval).
	Cycles int `yaml:"cycles,omitempty"`
	// Interval is the delay between repeated firings as a Go duration string such as "1s".
	Interval time.Duration `yaml:"interval,omitempty"`
	// Probability is the chance in (0, 1] that each firing emits particles (0 and 1 always fire; skipped firings still count toward cycles).
	Probability float32 `yaml:"probability,omitempty" schema:"minimum=0,maximum=1"`
}

// FloatStopDoc is one control point on a float curve at normalized age t in [0, 1].
type FloatStopDoc struct {
	// T is the normalized particle age in [0, 1].
	T float32 `yaml:"t"`
	// Value is the curve value at T.
	Value float32 `yaml:"value"`
	// Ease selects how the segment starting at this stop interpolates: "linear" (default), "step", "smooth", "easeIn" or "easeOut".
	Ease string `yaml:"ease,omitempty" schema:"enum=linear|step|smooth|easeIn|easeOut"`
}

// ColorStopDoc is one control point on a color curve at normalized age t in [0, 1].
type ColorStopDoc struct {
	// T is the normalized particle age in [0, 1].
	T float32 `yaml:"t"`
	// Color is a quoted hex color string "#rrggbb" or "#rrggbbaa".
	Color string `yaml:"color"`
	// Ease selects how the segment starting at this stop interpolates: "linear" (default), "step", "smooth", "easeIn" or "easeOut".
	Ease string `yaml:"ease,omitempty" schema:"enum=linear|step|smooth|easeIn|easeOut"`
}

// Collider2DDoc describes one 2D particle collider in YAML.
type Collider2DDoc struct {
	// Kind selects the obstacle shape: "plane", "rect" or "circle".
	Kind string `yaml:"kind" schema:"required,enum=plane|rect|circle"`
	// Point is a point [x, y] on the line for a "plane" collider (defaults to [0, 0]).
	Point *[2]float32 `yaml:"point,omitempty"`
	// Normal is the non-zero outward normal [nx, ny] for a "plane" collider.
	Normal *[2]float32 `yaml:"normal,omitempty"`
	// X is the left edge of a "rect" collider or center X of a "circle" collider.
	X float32 `yaml:"x,omitempty"`
	// Y is the top edge of a "rect" collider or center Y of a "circle" collider.
	Y float32 `yaml:"y,omitempty"`
	// Width is the positive width in points of a "rect" collider.
	Width float32 `yaml:"width,omitempty" schema:"exclusiveMinimum=0"`
	// Height is the positive height in points of a "rect" collider.
	Height float32 `yaml:"height,omitempty" schema:"exclusiveMinimum=0"`
	// Radius is the positive radius in points of a "circle" collider.
	Radius float32 `yaml:"radius,omitempty" schema:"exclusiveMinimum=0"`
}

// CollisionDoc describes particle collision settings in YAML.
type CollisionDoc struct {
	// Enabled turns particle collision checking on when colliders or a runtime Collider are attached.
	Enabled bool `yaml:"enabled,omitempty"`
	// Mode selects the impact response: "none", "stop", "bounce", "kill" or "stick".
	Mode string `yaml:"mode,omitempty" schema:"enum=none|stop|bounce|kill|stick"`
	// Bounce is the restitution factor applied to normal velocity in "bounce" mode.
	Bounce float32 `yaml:"bounce,omitempty"`
	// Friction damps tangential velocity on impact in "bounce" mode, clamped to [0, 1].
	Friction float32 `yaml:"friction,omitempty"`
	// Radius is the particle collision radius in points.
	Radius float32 `yaml:"radius,omitempty"`
	// LifetimeLoss is the fraction of each particle's total lifetime in [0, 1] removed on each collision.
	LifetimeLoss float32 `yaml:"lifetimeLoss,omitempty" schema:"minimum=0,maximum=1"`
	// MinKillSpeed removes a particle on collision when its post-response speed is below this threshold (>= 0; 0 disables).
	MinKillSpeed float32 `yaml:"minKillSpeed,omitempty" schema:"minimum=0"`
	// Colliders lists 2D obstacles (plane, rect, circle) decoded into a MultiCollider on load.
	Colliders []Collider2DDoc `yaml:"colliders,omitempty"`
}

// TrailDoc describes per-particle ribbon trail settings in YAML.
type TrailDoc struct {
	// MaxPoints caps the recorded polyline vertices per trail (defaults to 64 when 0; at most 512).
	MaxPoints int `yaml:"maxPoints,omitempty" schema:"minimum=0,maximum=512"`
	// Lifetime is how long each trail vertex lives in seconds (defaults to 0.5 when 0).
	Lifetime float32 `yaml:"lifetime,omitempty"`
	// MinDistance is the minimum spacing in points between consecutive trail vertices.
	MinDistance float32 `yaml:"minDistance,omitempty"`
	// Width is the base ribbon width in points (defaults to 4 when 0).
	Width float32 `yaml:"width,omitempty"`
	// WidthCurve scales Width from head (t=0) to tail (t=1).
	WidthCurve []FloatStopDoc `yaml:"widthCurve,omitempty"`
	// ColorGradient evaluates color from head (t=0) to tail (t=1).
	ColorGradient []ColorStopDoc `yaml:"colorGradient,omitempty"`
	// Color is the fallback solid hex color "#rrggbb" or "#rrggbbaa" when colorGradient is empty.
	Color string `yaml:"color,omitempty"`
	// TextureURI is an optional image URI mapped across trail segments.
	TextureURI string `yaml:"textureURI,omitempty"`
}

// SubEmitterDoc describes one child burst rule in YAML.
type SubEmitterDoc struct {
	// Trigger selects which parent particle event fires the burst: "birth", "death" or "collision".
	Trigger string `yaml:"trigger,omitempty" schema:"enum=birth|death|collision"`
	// BurstCount is how many child particles to emit on each trigger event (at most 100000).
	BurstCount int `yaml:"burstCount,omitempty" schema:"minimum=0,maximum=100000"`
	// InheritVelocity multiplies parent velocity added to each spawned child particle.
	InheritVelocity float32 `yaml:"inheritVelocity,omitempty"`
	// Config configures the child emitter (without a version key).
	Config *EmitterFieldsDoc `yaml:"config,omitempty"`
}

// Vec2Doc describes a 2D vector in YAML.
type Vec2Doc struct {
	// X is the horizontal component.
	X float32 `yaml:"x,omitempty"`
	// Y is the vertical component.
	Y float32 `yaml:"y,omitempty"`
}

// VectorField2DDoc describes a regular 2D vector field grid in YAML.
type VectorField2DDoc struct {
	// Min is the minimum world corner of the vector field bounds.
	Min *Vec2Doc `yaml:"min,omitempty"`
	// Max is the maximum world corner of the vector field bounds.
	Max *Vec2Doc `yaml:"max,omitempty"`
	// SizeX is the number of samples along X (at least 2).
	SizeX int `yaml:"sizeX,omitempty" schema:"minimum=2"`
	// SizeY is the number of samples along Y (at least 2).
	SizeY int `yaml:"sizeY,omitempty" schema:"minimum=2"`
	// Vectors holds SizeX*SizeY acceleration vectors in row-major order (index = y*SizeX + x).
	Vectors []Vec2Doc `yaml:"vectors,omitempty"`
}

// Attractor2DDoc describes one 2D particle force field in YAML.
type Attractor2DDoc struct {
	// Kind selects the force field kind: "point", "vortex", "box" or "vectorField".
	Kind string `yaml:"kind,omitempty" schema:"enum=point|vortex|box|vectorField"`
	// X is the horizontal world-space center in points.
	X float32 `yaml:"x,omitempty"`
	// Y is the vertical world-space center in points.
	Y float32 `yaml:"y,omitempty"`
	// Rotation rotates a box wind or vector-field bounds and direction in radians, clockwise on screen.
	Rotation float32 `yaml:"rotation,omitempty"`
	// Radius is the influence radius in points for "point" and "vortex" fields.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Width is the horizontal full extent in points for "box" and optional "vectorField" bounds.
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height is the vertical full extent in points for "box" and optional "vectorField" bounds.
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Strength scales acceleration in points per second squared (point: +attracts/-repels; vortex: +clockwise/-CCW; box: wind; vectorField: scale).
	Strength float32 `yaml:"strength,omitempty"`
	// RadialStrength adds radial pull toward (x, y) for "vortex" fields (positive pulls inward).
	RadialStrength float32 `yaml:"radialStrength,omitempty"`
	// Attenuation is the falloff exponent from center to boundary (>= 0).
	Attenuation float32 `yaml:"attenuation,omitempty" schema:"minimum=0"`
	// DirectionX is the horizontal component of the directional wind or blend axis.
	DirectionX float32 `yaml:"directionX,omitempty"`
	// DirectionY is the vertical component of the directional wind or blend axis.
	DirectionY float32 `yaml:"directionY,omitempty"`
	// Directionality blends radial pull (0) with directional push (1) on "point" fields, in [0, 1].
	Directionality float32 `yaml:"directionality,omitempty" schema:"minimum=0"`
	// VectorField is an optional inline 2D vector grid for kind "vectorField".
	VectorField *VectorField2DDoc `yaml:"vectorField,omitempty"`
}

// VelocityOverLifetime2DDoc describes a 2D per-axis velocity-over-lifetime curve in YAML.
type VelocityOverLifetime2DDoc struct {
	// X is the horizontal velocity offset in points per second over normalized age t in [0, 1].
	X []FloatStopDoc `yaml:"x,omitempty"`
	// Y is the vertical velocity offset in points per second over normalized age t in [0, 1].
	Y []FloatStopDoc `yaml:"y,omitempty"`
	// Space selects whether the velocity offset is in world ("world", default) or emitter-local ("local") coordinates.
	Space string `yaml:"space,omitempty" schema:"enum=world|local"`
}

// LimitVelocityDoc describes a speed limit over normalized lifetime in YAML.
type LimitVelocityDoc struct {
	// Speed is the maximum particle speed curve over normalized age t in [0, 1].
	Speed []FloatStopDoc `yaml:"speed,omitempty"`
	// Dampen controls how strongly excess speed blends toward speed each step, in [0, 1] (1 clamps hard).
	Dampen float32 `yaml:"dampen,omitempty" schema:"minimum=0,maximum=1"`
}

// Turbulence2DDoc describes seeded 2D curl-of-value-noise turbulence in YAML.
type Turbulence2DDoc struct {
	// Strength scales the turbulence acceleration in points per second squared.
	Strength float32 `yaml:"strength,omitempty" schema:"minimum=0"`
	// Scale controls spatial frequency in inverse points (defaults to 1).
	Scale float32 `yaml:"scale,omitempty" schema:"minimum=0"`
	// Speed animates the turbulence field over time.
	Speed float32 `yaml:"speed,omitempty"`
	// Seed mixes into the emitter seed for deterministic turbulence variation.
	Seed uint64 `yaml:"seed,omitempty"`
	// Octaves is the number of fractal noise octaves summed (1..8; 0 or omitted uses 1).
	Octaves int `yaml:"octaves,omitempty" schema:"minimum=0,maximum=8"`
	// OctaveScale multiplies the spatial frequency of each successive octave (0 defaults to 2).
	OctaveScale float32 `yaml:"octaveScale,omitempty" schema:"minimum=0"`
	// OctaveMultiplier multiplies the amplitude of each successive octave (0 defaults to 0.5).
	OctaveMultiplier float32 `yaml:"octaveMultiplier,omitempty" schema:"minimum=0"`
	// Scroll drifts the turbulence field in points per second along (x, y).
	Scroll *Vec2Doc `yaml:"scroll,omitempty"`
}

// Flipbook2DDoc describes animated 2D frame playback in YAML.
type Flipbook2DDoc struct {
	// Enabled activates sequential playback through emitter frames when columns/rows/fps/loop/randomStart/offset are zero.
	Enabled bool `yaml:"enabled,omitempty"`
	// Columns is the horizontal grid cell count for grid-atlas flipbooks.
	Columns int `yaml:"columns,omitempty" schema:"minimum=0"`
	// Rows is the vertical grid cell count for grid-atlas flipbooks.
	Rows int `yaml:"rows,omitempty" schema:"minimum=0"`
	// FPS is the playback rate in frames per second (0 plays all frames across each particle's lifetime).
	FPS float32 `yaml:"fps,omitempty" schema:"minimum=0"`
	// Offset is the starting frame index offset (>= 0).
	Offset float32 `yaml:"offset,omitempty" schema:"minimum=0"`
	// Loop wraps frames modulo total frame count instead of clamping at the final frame.
	Loop bool `yaml:"loop,omitempty"`
	// RandomStart picks a deterministic random starting frame per particle.
	RandomStart bool `yaml:"randomStart,omitempty"`
	// FrameNames lists an explicit sequence of atlas frame names to play instead of top-level frameNames.
	FrameNames []string `yaml:"frameNames,omitempty"`
}
