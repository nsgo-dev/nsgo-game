package particles

import "time"

// Emitter3DDoc describes the versioned YAML schema of a 3D particle emitter definition (version: 1) for JSON Schema generation.
type Emitter3DDoc struct {
	// Version is the schema version; it must be FormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Emitter3DFieldsDoc holds the 3D emitter fields written alongside version at the top level.
	Emitter3DFieldsDoc `yaml:",inline"`
}

// Emitter3DFieldsDoc describes the fields of a 3D particle emitter configuration (used at the top level and inside 3D sub-emitters without version).
type Emitter3DFieldsDoc struct {
	// Simulation selects the intended simulator metadata: "cpu" (default) or "gpu".
	Simulation string `yaml:"simulation,omitempty" schema:"enum=cpu|gpu"`
	// FallbackMaxParticles caps a CPU fallback when simulation is "gpu" (at most 100000).
	FallbackMaxParticles int `yaml:"fallbackMaxParticles,omitempty" schema:"minimum=0,maximum=100000"`
	// Position is the emitter's world-space origin.
	Position *Vec3Doc `yaml:"position,omitempty"`
	// Direction is the primary emission axis; defaults to +Y (0, 1, 0) when omitted.
	Direction *Vec3Doc `yaml:"direction,omitempty"`
	// DirectionMode selects whether initial velocity uses direction ("fixed", default) or the shape's outward normal/radial direction ("shapeNormal").
	DirectionMode string `yaml:"directionMode,omitempty" schema:"enum=fixed|shapeNormal"`
	// Spherize blends initial velocity direction toward the outward spherical direction from the shape center, in [0, 1].
	Spherize float32 `yaml:"spherize,omitempty" schema:"minimum=0,maximum=1"`
	// RandomizeDirection blends initial velocity direction with a uniform random 3D unit vector, in [0, 1].
	RandomizeDirection float32 `yaml:"randomizeDirection,omitempty" schema:"minimum=0,maximum=1"`
	// Up is the reference up axis used to construct the emitter's local frame.
	Up *Vec3Doc `yaml:"up,omitempty"`
	// Rotation is the emitter's orientation quaternion (x, y, z, w).
	Rotation *QuatDoc `yaml:"rotation,omitempty"`
	// Space controls whether particles simulate in world coordinates ("world") or emitter-local coordinates ("local").
	Space string `yaml:"space,omitempty" schema:"enum=world|local"`
	// Shape controls where new particles spawn relative to the emitter's Position.
	Shape *Shape3DDoc `yaml:"shape,omitempty"`
	// Billboard selects how quads face the camera: "spherical", "cylindrical", "stretched", "horizontal", "fixed" or "velocity".
	Billboard string `yaml:"billboard,omitempty" schema:"enum=spherical|cylindrical|stretched|horizontal|fixed|velocity"`
	// Blend selects GPU blending: "alpha", "additive", "premultiplied", "multiply" or "opaque".
	Blend string `yaml:"blend,omitempty" schema:"enum=alpha|additive|premultiplied|multiply|opaque"`
	// AlphaCutoff discards fragments whose final alpha is below this threshold in (0, 1]; 0 disables alpha clipping.
	AlphaCutoff float32 `yaml:"alphaCutoff,omitempty" schema:"minimum=0,maximum=1"`
	// DepthWrite controls whether particles write depth; defaults to true for opaque or alpha-clipped emitters and false otherwise.
	DepthWrite *bool `yaml:"depthWrite,omitempty"`
	// Sort selects per-particle draw order: "depth", "oldestFirst", "youngestFirst" or "none" (defaults to "depth" for alpha/premultiplied/multiply and "none" for additive/opaque).
	Sort string `yaml:"sort,omitempty" schema:"enum=depth|oldestFirst|youngestFirst|none"`
	// SortPriority biases emitter draw order in scenemodel before origin depth (higher draws later / on top).
	SortPriority int `yaml:"sortPriority,omitempty"`
	// StretchFactor scales velocity elongation in seconds for "stretched" billboards.
	StretchFactor float32 `yaml:"stretchFactor,omitempty"`
	// StretchMin clamps velocity-stretch length from below as a multiple of quad size when > 0.
	StretchMin float32 `yaml:"stretchMin,omitempty" schema:"minimum=0"`
	// StretchMax clamps velocity-stretch length from above as a multiple of quad size when > 0.
	StretchMax float32 `yaml:"stretchMax,omitempty" schema:"minimum=0"`
	// Axis is the locked world up axis for "cylindrical" billboards, plane normal for "horizontal" billboards (default +Y), or facing normal for "fixed" billboards (default +Z).
	Axis *Vec3Doc `yaml:"axis,omitempty"`
	// Rate is how many particles emit per second during Step (0 disables continuous emission; at most 100000).
	Rate float32 `yaml:"rate,omitempty" schema:"minimum=0,maximum=100000"`
	// RateCurve optionally scales Rate over rateCurveDuration; empty leaves Rate constant.
	RateCurve []FloatStopDoc `yaml:"rateCurve,omitempty"`
	// RateCurveDuration is the elapsed duration over which rateCurve is evaluated as a Go duration string such as "1s".
	RateCurveDuration time.Duration `yaml:"rateCurveDuration,omitempty"`
	// Bursts schedules automatic bursts of particles at elapsed emitter times during Step.
	Bursts []BurstDoc `yaml:"bursts,omitempty"`
	// Prewarm is how long the emitter simulates in fixed steps before the first draw as a Go duration string such as "1.5s".
	Prewarm time.Duration `yaml:"prewarm,omitempty"`
	// MaxParticles caps how many particles may be live at once (defaults to 256 when 0 or omitted; at most 100000 for CPU and 1000000 for simulation: gpu).
	MaxParticles int `yaml:"maxParticles,omitempty" schema:"minimum=0,maximum=1000000"`
	// Overflow controls what happens when emission reaches maxParticles: "drop" (default) or "killOldest".
	Overflow string `yaml:"overflow,omitempty" schema:"enum=drop|killOldest"`
	// MaxTotalParticles caps total live particles across this emitter and all nested sub-emitters (at most 100000).
	MaxTotalParticles int `yaml:"maxTotalParticles,omitempty" schema:"minimum=0,maximum=100000"`
	// LifetimeMin is the minimum particle lifetime as a Go duration string such as "300ms".
	LifetimeMin time.Duration `yaml:"lifetimeMin,omitempty"`
	// LifetimeMax is the maximum particle lifetime as a Go duration string such as "900ms".
	LifetimeMax time.Duration `yaml:"lifetimeMax,omitempty"`
	// SpeedMin is the minimum initial speed in world units per second.
	SpeedMin float32 `yaml:"speedMin,omitempty"`
	// SpeedMax is the maximum initial speed in world units per second.
	SpeedMax float32 `yaml:"speedMax,omitempty"`
	// Spread is the emission cone half-angle in radians around Direction.
	Spread float32 `yaml:"spread,omitempty" schema:"minimum=0"`
	// Drag is exponential linear velocity damping in 1/s.
	Drag float32 `yaml:"drag,omitempty" schema:"minimum=0"`
	// DragQuadratic applies quadratic velocity drag dv/dt = -dragQuadratic * v^2 (>= 0).
	DragQuadratic float32 `yaml:"dragQuadratic,omitempty" schema:"minimum=0"`
	// DragMultipliedBySize scales linear drag, damping and dragQuadratic by each particle's current size when true.
	DragMultipliedBySize bool `yaml:"dragMultipliedBySize,omitempty"`
	// Gravity is constant 3D acceleration in world units per second squared.
	Gravity *Vec3Doc `yaml:"gravity,omitempty"`
	// GravityScale multiplies project physics.gravity3D (or SetWorldGravity) and adds it to gravity.
	GravityScale float32 `yaml:"gravityScale,omitempty"`
	// GravityScaleCurve optionally scales project physics.gravity3D (or SetWorldGravity) over normalized age t in [0, 1].
	GravityScaleCurve []FloatStopDoc `yaml:"gravityScaleCurve,omitempty"`
	// VelocityOverLifetime adds a per-axis 3D velocity offset evaluated over normalized age t in [0, 1].
	VelocityOverLifetime *VelocityOverLifetime3DDoc `yaml:"velocityOverLifetime,omitempty"`
	// SpeedModifier optionally multiplies each particle's effective movement speed over normalized age t in [0, 1].
	SpeedModifier []FloatStopDoc `yaml:"speedModifier,omitempty"`
	// LimitVelocity caps particle speed over normalized age t in [0, 1] with configurable dampen in [0, 1].
	LimitVelocity *LimitVelocityDoc `yaml:"limitVelocity,omitempty"`
	// OrbitVelocity rotates particles around Direction at angular velocity (rad/s) over normalized age t in [0, 1].
	OrbitVelocity []FloatStopDoc `yaml:"orbitVelocity,omitempty"`
	// RadialAccel accelerates particles away from the emitter origin over normalized age t in [0, 1].
	RadialAccel []FloatStopDoc `yaml:"radialAccel,omitempty"`
	// TangentialAccel accelerates particles perpendicular to radial direction and Direction over normalized age t in [0, 1].
	TangentialAccel []FloatStopDoc `yaml:"tangentialAccel,omitempty"`
	// Damping lowers particle speed linearly (world units/s²) over normalized age t in [0, 1].
	Damping []FloatStopDoc `yaml:"damping,omitempty"`
	// SizeMin is the minimum base world-space particle size.
	SizeMin float32 `yaml:"sizeMin,omitempty"`
	// SizeMax is the maximum base world-space particle size.
	SizeMax float32 `yaml:"sizeMax,omitempty"`
	// SizeScaleMin is the optional per-axis minimum scale multiplier for non-square billboards and non-uniform mesh particles.
	SizeScaleMin *Vec3Doc `yaml:"sizeScaleMin,omitempty"`
	// SizeScaleMax is the optional per-axis maximum scale multiplier for non-square billboards and non-uniform mesh particles.
	SizeScaleMax *Vec3Doc `yaml:"sizeScaleMax,omitempty"`
	// InitialRotationMin is the minimum starting roll angle in radians.
	InitialRotationMin float32 `yaml:"initialRotationMin,omitempty"`
	// InitialRotationMax is the maximum starting roll angle in radians.
	InitialRotationMax float32 `yaml:"initialRotationMax,omitempty"`
	// RotationSpeedMin is the minimum roll angular velocity in radians per second.
	RotationSpeedMin float32 `yaml:"rotationSpeedMin,omitempty"`
	// RotationSpeedMax is the maximum roll angular velocity in radians per second.
	RotationSpeedMax float32 `yaml:"rotationSpeedMax,omitempty"`
	// AngularVelocityMin is the minimum 3D angular velocity in radians per second for mesh particles.
	AngularVelocityMin *Vec3Doc `yaml:"angularVelocityMin,omitempty"`
	// AngularVelocityMax is the maximum 3D angular velocity in radians per second for mesh particles.
	AngularVelocityMax *Vec3Doc `yaml:"angularVelocityMax,omitempty"`
	// AlignToVelocity aligns each mesh particle's orientation along its velocity vector.
	AlignToVelocity bool `yaml:"alignToVelocity,omitempty"`
	// SizeCurve scales each particle's base size over its normalized age in [0, 1].
	SizeCurve []FloatStopDoc `yaml:"sizeCurve,omitempty"`
	// SizeCurveMax, when set, forms the upper curve for random per-particle interpolation with sizeCurve.
	SizeCurveMax []FloatStopDoc `yaml:"sizeCurveMax,omitempty"`
	// AlphaCurve fades each particle's opacity over its normalized age in [0, 1].
	AlphaCurve []FloatStopDoc `yaml:"alphaCurve,omitempty"`
	// AlphaCurveMax, when set, forms the upper curve for random per-particle interpolation with alphaCurve.
	AlphaCurveMax []FloatStopDoc `yaml:"alphaCurveMax,omitempty"`
	// RotationCurve adds roll rotation in radians over normalized age in [0, 1].
	RotationCurve []FloatStopDoc `yaml:"rotationCurve,omitempty"`
	// RotationCurveMax, when set, forms the upper curve for random per-particle interpolation with rotationCurve.
	RotationCurveMax []FloatStopDoc `yaml:"rotationCurveMax,omitempty"`
	// ColorCurve evaluates RGBA color over normalized age in [0, 1].
	ColorCurve []ColorStopDoc `yaml:"colorCurve,omitempty"`
	// StartColor is a gradient sampled once at a random point per particle at spawn and multiplied with color or colorCurve.
	StartColor []ColorStopDoc `yaml:"startColor,omitempty"`
	// Color is the fallback solid hex color "#rrggbb" or "#rrggbbaa" when colorCurve is empty.
	Color string `yaml:"color,omitempty"`
	// Intensity scales particle RGB in the shader for HDR/emissive rendering (default 1 when omitted or 0).
	Intensity float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// IntensityCurve optionally scales Intensity over normalized particle age in [0, 1].
	IntensityCurve []FloatStopDoc `yaml:"intensityCurve,omitempty"`
	// Flipbook configures animated grid-atlas UV playback for 3D particles.
	Flipbook *Flipbook3DDoc `yaml:"flipbook,omitempty"`
	// CollisionRadius is each particle's collision sphere radius in world units.
	CollisionRadius float32 `yaml:"collisionRadius,omitempty" schema:"minimum=0"`
	// Colliders lists 3D obstacles (planes, boxes, spheres, SDFs, height fields, raycast callbacks) that particles collide against.
	Colliders []Collider3DDoc `yaml:"colliders,omitempty"`
	// Attractors lists sphere, box and vector-field attractors applied during simulation.
	Attractors []Attractor3DDoc `yaml:"attractors,omitempty"`
	// Turbulence configures seeded 3D curl-of-value-noise turbulence.
	Turbulence *Turbulence3DDoc `yaml:"turbulence,omitempty"`
	// Trail configures optional per-particle 3D ribbon or tube trails.
	Trail *Trail3DDoc `yaml:"trail,omitempty"`
	// SubEmitters configures child 3D emitters triggered on particle start, end, collision or constantly while alive.
	SubEmitters []SubEmitter3DDoc `yaml:"subEmitters,omitempty"`
	// DrawPasses optionally declares quad, mesh or trail draw passes for this 3D emitter.
	DrawPasses []DrawPass3DDoc `yaml:"drawPasses,omitempty"`
	// Bounds optionally declares a fixed emitter-local visibility bounding box used instead of dynamic per-particle bounds.
	Bounds *Bounds3DDoc `yaml:"bounds,omitempty"`
	// Seed seeds the emitter's deterministic PCG PRNG.
	Seed uint64 `yaml:"seed,omitempty"`
}

// Vec3Doc describes a 3D vector in YAML.
type Vec3Doc struct {
	// X is the horizontal component.
	X float32 `yaml:"x,omitempty"`
	// Y is the vertical component.
	Y float32 `yaml:"y,omitempty"`
	// Z is the depth component.
	Z float32 `yaml:"z,omitempty"`
}

// QuatDoc describes a 3D orientation quaternion in YAML.
type QuatDoc struct {
	// X is the imaginary i component.
	X float32 `yaml:"x,omitempty"`
	// Y is the imaginary j component.
	Y float32 `yaml:"y,omitempty"`
	// Z is the imaginary k component.
	Z float32 `yaml:"z,omitempty"`
	// W is the real scalar component.
	W float32 `yaml:"w,omitempty"`
}

// UVDoc describes one point's texture coordinate in YAML.
type UVDoc struct {
	// U is the horizontal texture coordinate.
	U float32 `yaml:"u,omitempty"`
	// V is the vertical texture coordinate.
	V float32 `yaml:"v,omitempty"`
}

// Shape3DDoc describes a 3D emission shape in YAML.
type Shape3DDoc struct {
	// Kind selects the 3D emission shape: "point", "sphere", "hemisphere", "box", "cone", "ring", "points" or "mesh".
	Kind string `yaml:"kind,omitempty" schema:"enum=point|sphere|hemisphere|box|cone|ring|points|mesh"`
	// Radius is the radius in world units for sphere, hemisphere, ring and cone shapes.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// InnerRadius makes a ring shape emit over the annulus between innerRadius and radius (0 fills a disc); omitted, a ring emits on its circumference.
	InnerRadius float32 `yaml:"innerRadius,omitempty" schema:"minimum=0"`
	// Angle is the cone half-angle in radians for a cone shape.
	Angle float32 `yaml:"angle,omitempty" schema:"minimum=0"`
	// Length is the frustum length in world units along Direction for a cone shape.
	Length float32 `yaml:"length,omitempty" schema:"minimum=0"`
	// Width is the X extent in world units for a box shape.
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height is the Y extent in world units for a box shape.
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Depth is the Z extent in world units for a box shape.
	Depth float32 `yaml:"depth,omitempty" schema:"minimum=0"`
	// EmitFrom selects the emission region: "volume" or "shell" on sphere/hemisphere, "volume", "surface" or "edges" on box, and "base", "volume" or "surface" on cone.
	EmitFrom string `yaml:"emitFrom,omitempty" schema:"enum=volume|shell|surface|edges|base"`
	// Thickness sets the radial shell thickness fraction in [0, 1] for sphere and hemisphere shapes (0 is the outer surface shell, 1 is the full volume).
	Thickness *float32 `yaml:"thickness,omitempty" schema:"minimum=0,maximum=1"`
	// Arc limits angular emission on sphere, hemisphere, cone and ring shapes to a sector in (0, 2π] radians measured from local +X.
	Arc *float32 `yaml:"arc,omitempty" schema:"exclusiveMinimum=0,maximum=6.2831855"`
	// Offset shifts spawn positions in emitter-local coordinates before emitter rotation and position.
	Offset *Vec3Doc `yaml:"offset,omitempty"`
	// Rotation rotates spawn positions and shape outward directions before offset and the emitter's own transform.
	Rotation *QuatDoc `yaml:"rotation,omitempty"`
	// Scale scales spawn positions and shape outward directions before rotation and offset (omitted or zero means 1, 1, 1).
	Scale *Vec3Doc `yaml:"scale,omitempty"`
	// Points lists explicit local spawn positions for a "points" shape.
	Points []Vec3Doc `yaml:"points,omitempty"`
	// Normals lists optional per-point emission directions matching points in length.
	Normals []Vec3Doc `yaml:"normals,omitempty"`
	// Colors lists optional per-point hex colors "#rrggbb" or "#rrggbbaa" matching points in length; each multiplies the color and alpha of the particles spawned at its point.
	Colors []string `yaml:"colors,omitempty"`
	// UVs lists optional per-point texture coordinates matching points in length, reported on the particles spawned at each point.
	UVs []UVDoc `yaml:"uvs,omitempty"`
	// PointCache is the project-relative asset path of a Unity VFX Graph .pcache file supplying a "points" shape's positions, normals, colors and UVs, in place of inline points.
	PointCache string `yaml:"pointCache,omitempty"`
	// MeshPath is the project-relative asset path of the mesh surface for a "mesh" shape.
	MeshPath string `yaml:"meshPath,omitempty"`
}

// Flipbook3DDoc describes grid-atlas flipbook animation settings in YAML.
type Flipbook3DDoc struct {
	// Columns is the horizontal frame count (HFrames).
	Columns int `yaml:"columns,omitempty" schema:"minimum=0"`
	// Rows is the vertical frame count (VFrames).
	Rows int `yaml:"rows,omitempty" schema:"minimum=0"`
	// FPS is the playback frame rate in frames per second (0 plays frames across each particle's lifetime).
	FPS float32 `yaml:"fps,omitempty" schema:"minimum=0"`
	// Offset is the starting frame offset.
	Offset float32 `yaml:"offset,omitempty" schema:"minimum=0"`
	// Loop wraps frames modulo columns*rows instead of clamping to the final frame.
	Loop bool `yaml:"loop,omitempty"`
	// RandomStart picks a deterministic random starting frame per particle.
	RandomStart bool `yaml:"randomStart,omitempty"`
}

// SDFGrid3DDoc describes a regular 3D signed distance grid collider in YAML.
type SDFGrid3DDoc struct {
	// Min is the minimum corner of the SDF grid bounds in the collider's grid space, which position, rotation and scale place in the world.
	Min *Vec3Doc `yaml:"min,omitempty"`
	// Max is the maximum corner of the SDF grid bounds in the collider's grid space.
	Max *Vec3Doc `yaml:"max,omitempty"`
	// SizeX is the number of grid samples along X (at least 2).
	SizeX int `yaml:"sizeX,omitempty" schema:"minimum=2"`
	// SizeY is the number of grid samples along Y (at least 2).
	SizeY int `yaml:"sizeY,omitempty" schema:"minimum=2"`
	// SizeZ is the number of grid samples along Z (at least 2).
	SizeZ int `yaml:"sizeZ,omitempty" schema:"minimum=2"`
	// File is the slash-separated path from the project root of a headerless binary file holding the SizeX*SizeY*SizeZ distances in X-major order as little-endian numbers in Encoding, used instead of Distances.
	File string `yaml:"file,omitempty"`
	// Encoding is the number format of File: "float32" (the default) or "float16".
	Encoding string `yaml:"encoding,omitempty" schema:"enum=float32|float16"`
	// Distances holds SizeX*SizeY*SizeZ signed distance samples in X-major order.
	Distances []float32 `yaml:"distances,omitempty"`
}

// HeightGrid3DDoc describes a regular 3D height field collider in YAML.
type HeightGrid3DDoc struct {
	// Origin is the world-space origin of sample (0, 0).
	Origin *Vec3Doc `yaml:"origin,omitempty"`
	// CellSize is the horizontal grid spacing in world units.
	CellSize float32 `yaml:"cellSize,omitempty"`
	// HeightScale multiplies stored heights (0 defaults to 1).
	HeightScale float32 `yaml:"heightScale,omitempty"`
	// Cols is the number of height samples along X (at least 2).
	Cols int `yaml:"cols,omitempty" schema:"minimum=2"`
	// Rows is the number of height samples along Z (at least 2).
	Rows int `yaml:"rows,omitempty" schema:"minimum=2"`
	// Heights holds Cols*Rows height values in row-major order.
	Heights []float32 `yaml:"heights,omitempty"`
}

// Collider3DDoc describes one 3D particle collider in YAML.
type Collider3DDoc struct {
	// Kind selects the obstacle shape: "plane", "box", "sphere", "sdf", "heightfield" or "raycast".
	Kind string `yaml:"kind,omitempty" schema:"enum=plane|box|sphere|sdf|heightfield|raycast"`
	// Position is a point on the plane, the center of a box or sphere collider, or where an sdf collider's grid origin sits in the world.
	Position *Vec3Doc `yaml:"position,omitempty"`
	// Normal is the outward surface normal for a plane collider (defaults to +Y).
	Normal *Vec3Doc `yaml:"normal,omitempty"`
	// Size is the full width, height and depth of a box collider.
	Size *Vec3Doc `yaml:"size,omitempty"`
	// Radius is the radius of a sphere collider.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Rotation is the optional orientation quaternion of a box or sdf collider.
	Rotation *QuatDoc `yaml:"rotation,omitempty"`
	// Scale is the uniform scale of an sdf collider's grid (defaults to 1).
	Scale float32 `yaml:"scale,omitempty" schema:"minimum=0"`
	// Mode selects the impact response: "bounce" (default), "stop", "stick" or "kill".
	Mode string `yaml:"mode,omitempty" schema:"enum=bounce|stop|stick|kill"`
	// Bounce is the restitution factor applied to normal impact velocity (>= 0).
	Bounce float32 `yaml:"bounce,omitempty" schema:"minimum=0"`
	// Friction damps tangential velocity on impact, in [0, 1].
	Friction float32 `yaml:"friction,omitempty" schema:"minimum=0"`
	// Kill immediately expires particles upon impact (legacy shorthand for mode: "kill").
	Kill bool `yaml:"kill,omitempty"`
	// LifetimeLoss is the fraction of each particle's total lifetime in [0, 1] removed on each collision.
	LifetimeLoss float32 `yaml:"lifetimeLoss,omitempty" schema:"minimum=0,maximum=1"`
	// MinKillSpeed removes a particle on collision when its post-response speed is below this threshold (>= 0; 0 disables).
	MinKillSpeed float32 `yaml:"minKillSpeed,omitempty" schema:"minimum=0"`
	// SDF is an optional 3D signed distance grid for kind "sdf", inline or in a binary file.
	SDF *SDFGrid3DDoc `yaml:"sdf,omitempty"`
	// HeightGrid is an optional inline height field grid for kind "heightfield".
	HeightGrid *HeightGrid3DDoc `yaml:"heightGrid,omitempty"`
}

// VectorField3DDoc describes a regular 3D vector field grid in YAML.
type VectorField3DDoc struct {
	// Min is the minimum world corner of the vector field bounds.
	Min *Vec3Doc `yaml:"min,omitempty"`
	// Max is the maximum world corner of the vector field bounds.
	Max *Vec3Doc `yaml:"max,omitempty"`
	// SizeX is the number of samples along X (at least 2).
	SizeX int `yaml:"sizeX,omitempty" schema:"minimum=2"`
	// SizeY is the number of samples along Y (at least 2).
	SizeY int `yaml:"sizeY,omitempty" schema:"minimum=2"`
	// SizeZ is the number of samples along Z (at least 2).
	SizeZ int `yaml:"sizeZ,omitempty" schema:"minimum=2"`
	// File is the slash-separated path from the project root of a headerless binary file holding the SizeX*SizeY*SizeZ vectors in X-major order as little-endian X, Y, Z numbers in Encoding, used instead of Vectors.
	File string `yaml:"file,omitempty"`
	// Encoding is the number format of File: "float32" (the default) or "float16".
	Encoding string `yaml:"encoding,omitempty" schema:"enum=float32|float16"`
	// Vectors holds SizeX*SizeY*SizeZ acceleration direction vectors in X-major order.
	Vectors []Vec3Doc `yaml:"vectors,omitempty"`
}

// Attractor3DDoc describes one 3D particle attractor in YAML.
type Attractor3DDoc struct {
	// Kind selects the attractor volume: "sphere", "box" or "vectorField".
	Kind string `yaml:"kind,omitempty" schema:"enum=sphere|box|vectorField"`
	// Position is the world-space center of the attractor.
	Position *Vec3Doc `yaml:"position,omitempty"`
	// Rotation is the optional orientation quaternion of a box or vector-field attractor.
	Rotation *QuatDoc `yaml:"rotation,omitempty"`
	// Radius is the influence radius of a sphere attractor.
	Radius float32 `yaml:"radius,omitempty" schema:"minimum=0"`
	// Size is the full width, height and depth of a box or vector-field attractor.
	Size *Vec3Doc `yaml:"size,omitempty"`
	// Strength is the acceleration magnitude (positive attracts, negative repels).
	Strength float32 `yaml:"strength,omitempty"`
	// Attenuation is the falloff exponent from center to boundary (>= 0).
	Attenuation float32 `yaml:"attenuation,omitempty" schema:"minimum=0"`
	// Directionality blends radial pull (0) with directional push along Direction (1).
	Directionality float32 `yaml:"directionality,omitempty" schema:"minimum=0"`
	// Direction is the optional directional axis used when directionality > 0 (defaults to -Z).
	Direction *Vec3Doc `yaml:"direction,omitempty"`
	// Tightness, in [0, 1], makes a vectorField attractor pull particle velocity toward the field velocity (the sample times strength) instead of accelerating: the fraction of the gap closed every 1/60 s, so 1 locks particles to the field.
	Tightness float32 `yaml:"tightness,omitempty" schema:"minimum=0,maximum=1"`
	// VectorField is an optional 3D vector grid for kind "vectorField", inline or in a binary file.
	VectorField *VectorField3DDoc `yaml:"vectorField,omitempty"`
}

// VelocityOverLifetime3DDoc describes a 3D per-axis velocity-over-lifetime curve in YAML.
type VelocityOverLifetime3DDoc struct {
	// X is the X velocity offset in world units per second over normalized age t in [0, 1].
	X []FloatStopDoc `yaml:"x,omitempty"`
	// Y is the Y velocity offset in world units per second over normalized age t in [0, 1].
	Y []FloatStopDoc `yaml:"y,omitempty"`
	// Z is the Z velocity offset in world units per second over normalized age t in [0, 1].
	Z []FloatStopDoc `yaml:"z,omitempty"`
	// Space selects whether the velocity offset is in world ("world", default) or emitter-local ("local") coordinates.
	Space string `yaml:"space,omitempty" schema:"enum=world|local"`
}

// Turbulence3DDoc describes seeded 3D curl-of-value-noise turbulence in YAML.
type Turbulence3DDoc struct {
	// Strength scales the turbulence acceleration in world units per second squared.
	Strength float32 `yaml:"strength,omitempty" schema:"minimum=0"`
	// Scale sets the spatial frequency in inverse world units (defaults to 1).
	Scale float32 `yaml:"scale,omitempty" schema:"minimum=0"`
	// Speed animates the turbulence noise field over time.
	Speed float32 `yaml:"speed,omitempty"`
	// Seed mixes into the emitter seed for deterministic turbulence variation.
	Seed uint64 `yaml:"seed,omitempty"`
	// Octaves is the number of fractal noise octaves summed (1..8; 0 or omitted uses 1).
	Octaves int `yaml:"octaves,omitempty" schema:"minimum=0,maximum=8"`
	// OctaveScale multiplies the spatial frequency of each successive octave (0 defaults to 2).
	OctaveScale float32 `yaml:"octaveScale,omitempty" schema:"minimum=0"`
	// OctaveMultiplier multiplies the amplitude of each successive octave (0 defaults to 0.5).
	OctaveMultiplier float32 `yaml:"octaveMultiplier,omitempty" schema:"minimum=0"`
	// Scroll drifts the turbulence field in world units per second along (x, y, z), replacing the fixed phase direction when set.
	Scroll *Vec3Doc `yaml:"scroll,omitempty"`
}

// Trail3DDoc describes per-particle 3D ribbon or tube trail settings in YAML.
type Trail3DDoc struct {
	// Mode selects the trail geometry: "ribbon" (camera-facing strip) or "tube" (cylindrical mesh).
	Mode string `yaml:"mode,omitempty" schema:"enum=ribbon|tube"`
	// MaxPoints caps the recorded polyline vertices per particle trail (defaults to 32; at most 512).
	MaxPoints int `yaml:"maxPoints,omitempty" schema:"minimum=0,maximum=512"`
	// Lifetime is how long each trail vertex lives as a Go duration string such as "500ms".
	Lifetime time.Duration `yaml:"lifetime,omitempty"`
	// MinDistance is the minimum world distance between consecutive trail points.
	MinDistance float32 `yaml:"minDistance,omitempty" schema:"minimum=0"`
	// Width is the base ribbon width or tube diameter in world units (defaults to 0.2).
	Width float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// RadialSegments is the cross-section side count in "tube" mode (defaults to 6).
	RadialSegments int `yaml:"radialSegments,omitempty" schema:"minimum=0"`
	// WidthCurve scales Width from head (t=0) to tail (t=1).
	WidthCurve []FloatStopDoc `yaml:"widthCurve,omitempty"`
	// ColorCurve evaluates RGBA color from head (t=0) to tail (t=1).
	ColorCurve []ColorStopDoc `yaml:"colorCurve,omitempty"`
	// Color is the fallback solid hex color "#rrggbb" or "#rrggbbaa" when colorCurve is empty.
	Color string `yaml:"color,omitempty"`
	// Intensity scales trail RGB in the shader for HDR/emissive rendering (default 1 when omitted or 0).
	Intensity float32 `yaml:"intensity,omitempty" schema:"minimum=0"`
	// IntensityCurve optionally scales Intensity from head (t=0) to tail (t=1).
	IntensityCurve []FloatStopDoc `yaml:"intensityCurve,omitempty"`
}

// SubEmitter3DDoc describes one 3D child sub-emitter rule in YAML.
type SubEmitter3DDoc struct {
	// Mode selects when child particles emit: "atStart", "atEnd", "atCollision" or "constant".
	Mode string `yaml:"mode,omitempty" schema:"enum=atStart|atEnd|atCollision|constant"`
	// Amount is how many child particles emit per trigger or constant tick (defaults to 1; at most 100000).
	Amount int `yaml:"amount,omitempty" schema:"minimum=0,maximum=100000"`
	// Frequency is the emission rate in Hz per live parent particle when mode is "constant" (at most 100000).
	Frequency float32 `yaml:"frequency,omitempty" schema:"minimum=0,maximum=100000"`
	// InheritVelocity multiplies parent world velocity added to each spawned child particle.
	InheritVelocity float32 `yaml:"inheritVelocity,omitempty"`
	// Config configures the child 3D emitter (without a version key).
	Config *Emitter3DFieldsDoc `yaml:"config,omitempty"`
}

// DrawPass3DDoc describes one 3D rendering pass in YAML.
type DrawPass3DDoc struct {
	// Kind selects how particles render in this pass: "quad", "mesh" or "trail".
	Kind string `yaml:"kind,omitempty" schema:"enum=quad|mesh|trail"`
	// MeshPath is the project-relative mesh asset path when kind is "mesh" and a single mesh is used.
	MeshPath string `yaml:"meshPath,omitempty"`
	// MeshPaths lists project-relative mesh asset paths when kind is "mesh" and each particle chooses a variant from the emitter's seeded RNG; mutually exclusive with meshPath.
	MeshPaths []string `yaml:"meshPaths,omitempty"`
	// MeshWeights optionally weights the per-particle selection across meshPaths; when set, its length must match meshPaths with non-negative finite weights summing to > 0.
	MeshWeights []float32 `yaml:"meshWeights,omitempty"`
	// Material is an optional project-relative material asset path for this pass.
	Material string `yaml:"material,omitempty"`
}

// Bounds3DDoc describes a fixed emitter-local visibility bounding box in YAML.
type Bounds3DDoc struct {
	// Center is the emitter-local center of the bounding box.
	Center *Vec3Doc `yaml:"center,omitempty"`
	// Size is the full width, height and depth of the bounding box (each component >= 0).
	Size *Vec3Doc `yaml:"size,omitempty"`
}
