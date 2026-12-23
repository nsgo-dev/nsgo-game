package sound

import (
	"math"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultAcousticSmoothTime is the default exponential smoothing time constant for per-voice
	// acoustic occlusion, obstruction, low-pass cutoff, and apparent portal pan transitions.
	DefaultAcousticSmoothTime = 60 * time.Millisecond

	// DefaultAcousticSourceRadius is the default emitter radius in world units used for multi-ray
	// soft-edge occlusion sampling when SampleRays > 1.
	DefaultAcousticSourceRadius float32 = 0.35

	// DefaultThicknessAttenuation is the default transmission loss exponent per extra world unit
	// of wall thickness beyond a nominal 0.5-unit wall.
	DefaultThicknessAttenuation float32 = 0.35

	// MaxAcousticSampleRays is the upper bound on per-voice soft-edge occlusion sample rays.
	MaxAcousticSampleRays = 9

	minAcousticCutoffHz = 120.0
)

// AcousticMaterial describes how a 3D surface transmits, reflects/absorbs, and muffles sound.
type AcousticMaterial struct {
	// Transmission is the fraction of direct acoustic energy transmitted through one nominal wall
	// in [0, 1] (0 fully blocks direct sound; 1 is acoustically transparent).
	Transmission float32
	// Absorption is the fraction of incident sound energy absorbed on reflection in [0, 1]
	// (0 is a hard reflective surface such as concrete; 1 is fully anechoic).
	Absorption float32
	// LowPassHz is the low-pass cutoff frequency in hertz applied to sound transmitted through this
	// surface (<= 0 means no additional low-pass muffling).
	LowPassHz float32
}

var (
	// AcousticMaterialConcrete models dense poured concrete (heavy transmission loss, bright reflections).
	AcousticMaterialConcrete = AcousticMaterial{Transmission: 0.08, Absorption: 0.08, LowPassHz: 500}
	// AcousticMaterialBrick models masonry brick walls.
	AcousticMaterialBrick = AcousticMaterial{Transmission: 0.10, Absorption: 0.12, LowPassHz: 600}
	// AcousticMaterialWood models wooden doors and framing.
	AcousticMaterialWood = AcousticMaterial{Transmission: 0.30, Absorption: 0.20, LowPassHz: 1600}
	// AcousticMaterialGlass models window glass panes.
	AcousticMaterialGlass = AcousticMaterial{Transmission: 0.35, Absorption: 0.10, LowPassHz: 2200}
	// AcousticMaterialMetal models sheet metal / steel partitions.
	AcousticMaterialMetal = AcousticMaterial{Transmission: 0.12, Absorption: 0.05, LowPassHz: 900}
	// AcousticMaterialDrywall models interior plaster / drywall partitions (the default wall material).
	AcousticMaterialDrywall = AcousticMaterial{Transmission: 0.25, Absorption: 0.25, LowPassHz: 1400}
	// AcousticMaterialFabric models heavy curtains, carpets, and soft acoustic panels.
	AcousticMaterialFabric = AcousticMaterial{Transmission: 0.70, Absorption: 0.65, LowPassHz: 4500}
	// AcousticMaterialFoliage models hedges and dense foliage.
	AcousticMaterialFoliage = AcousticMaterial{Transmission: 0.80, Absorption: 0.50, LowPassHz: 6000}
	// AcousticMaterialAir models acoustically transparent air with zero attenuation or absorption.
	AcousticMaterialAir = AcousticMaterial{Transmission: 1.0, Absorption: 0.0, LowPassHz: 0}
)

// DefaultAcousticMaterial returns the default wall acoustic material (AcousticMaterialDrywall).
func DefaultAcousticMaterial() AcousticMaterial {
	return AcousticMaterialDrywall
}

// AcousticMaterialByName returns a built-in AcousticMaterial preset by canonical name
// ("concrete", "brick", "wood", "glass", "metal", "drywall", "fabric", "foliage", or "air").
func AcousticMaterialByName(name string) (AcousticMaterial, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "concrete":
		return AcousticMaterialConcrete, true
	case "brick":
		return AcousticMaterialBrick, true
	case "wood":
		return AcousticMaterialWood, true
	case "glass":
		return AcousticMaterialGlass, true
	case "metal":
		return AcousticMaterialMetal, true
	case "drywall":
		return AcousticMaterialDrywall, true
	case "fabric":
		return AcousticMaterialFabric, true
	case "foliage":
		return AcousticMaterialFoliage, true
	case "air":
		return AcousticMaterialAir, true
	default:
		return AcousticMaterial{}, false
	}
}

func sanitizeAcousticMaterial(m AcousticMaterial) AcousticMaterial {
	if !finite32(m.Transmission) {
		m.Transmission = 0
	} else {
		m.Transmission = min(max(m.Transmission, 0), 1)
	}
	if !finite32(m.Absorption) {
		m.Absorption = DefaultEarlyReflectionAbsorption
	} else {
		m.Absorption = min(max(m.Absorption, 0), 1)
	}
	if !finite32(m.LowPassHz) || m.LowPassHz <= 0 {
		m.LowPassHz = 0
	}
	return m
}

// OcclusionHit reports the obstacles intersected along a 3D acoustic ray segment from->to.
type OcclusionHit struct {
	// Hit is true when at least one solid occluder intersected the segment.
	Hit bool
	// HitFraction is the normalized fraction in [0, 1] along from->to to the first hit (1 when !Hit).
	HitFraction float32
	// Distance is the world-space distance from segment start to the first hit.
	Distance float32
	// Point is the world-space intersection point of the first hit.
	Point Vec3
	// Normal is the outward unit surface normal at Point.
	Normal Vec3
	// WallCount is the number of distinct solid walls/colliders crossed along from->to (>= 1 when Hit).
	WallCount int
	// Thickness is the estimated cumulative solid thickness crossed in world units (>= 0).
	Thickness float32
	// Material is the effective acoustic material of the intersected obstacle(s).
	Material AcousticMaterial
}

// AcousticOccluder is the engine-agnostic 3D geometry query interface for acoustic occlusion,
// obstruction, and ray-driven early reflections. Implementations must tolerate NaN/Inf inputs.
type AcousticOccluder interface {
	TraceOcclusion(from, to Vec3) OcclusionHit
}

// AcousticPortal defines a rectangular acoustic aperture (such as a doorway or window) connecting
// two named sound Zones. When a source is occluded by a wall between zones, sound routes through
// the shortest open portal chain, shifting apparent 3D pan and HRTF direction toward the doorway
// and scaling audibility smoothly with Openness.
type AcousticPortal struct {
	// ID identifies the portal for runtime lookup and Openness updates (such as opening a door).
	ID string
	// ZoneA and ZoneB are the names of the two Zones connected by this portal (bidirectional).
	// Empty string denotes the open/outdoor space outside every Zone.
	ZoneA string
	ZoneB string
	// Position is the world-space center of the rectangular aperture.
	Position Vec3
	// Normal is the unit normal perpendicular to the portal plane (zero or non-finite defaults to (0, 0, -1)).
	Normal Vec3
	// Up is the portal's local vertical axis along Height (zero, non-finite, or collinear defaults to (0, 1, 0)).
	Up Vec3
	// Width is the full horizontal aperture width in world units (<= 0 defaults to 2).
	Width float32
	// Height is the full vertical aperture height in world units (<= 0 defaults to 2.5).
	Height float32
	// Openness controls how open the portal is in [0, 1] (0 = closed, 1 = fully open).
	Openness float32
}

func sanitizePortal(p AcousticPortal) AcousticPortal {
	if !finiteVec3(p.Position) {
		p.Position = Vec3{}
	}
	if !finite32(p.Width) || p.Width <= 0 {
		p.Width = 2
	}
	if !finite32(p.Height) || p.Height <= 0 {
		p.Height = 2.5
	}
	if !finite32(p.Openness) {
		p.Openness = 0
	} else {
		p.Openness = min(max(p.Openness, 0), 1)
	}
	return p
}

func (p AcousticPortal) basis() (right, up, normal vec3f64) {
	var ok bool
	normal, ok = norm3(float64(p.Normal.X), float64(p.Normal.Y), float64(p.Normal.Z))
	if !ok {
		normal = vec3f64{0, 0, -1}
	}
	rawUp, ok := norm3(float64(p.Up.X), float64(p.Up.Y), float64(p.Up.Z))
	if !ok {
		rawUp = vec3f64{0, 1, 0}
	}
	right, ok = normCross(normal, rawUp)
	if !ok {
		right, ok = normCross(normal, vec3f64{0, 1, 0})
		if !ok {
			right, _ = normCross(normal, vec3f64{0, 0, 1})
		}
	}
	up, _ = normCross(right, normal)
	return right, up, normal
}

// ClosestPoint returns the closest point on p's rectangular aperture to target.
func (p AcousticPortal) ClosestPoint(target Vec3) Vec3 {
	p = sanitizePortal(p)
	if !finiteVec3(target) {
		return p.Position
	}
	right, up, _ := p.basis()
	dx := float64(target.X) - float64(p.Position.X)
	dy := float64(target.Y) - float64(p.Position.Y)
	dz := float64(target.Z) - float64(p.Position.Z)
	u := clampRange(dx*right.x+dy*right.y+dz*right.z, -float64(p.Width)*0.5, float64(p.Width)*0.5)
	v := clampRange(dx*up.x+dy*up.y+dz*up.z, -float64(p.Height)*0.5, float64(p.Height)*0.5)
	return Vec3{
		X: float32(float64(p.Position.X) + right.x*u + up.x*v),
		Y: float32(float64(p.Position.Y) + right.y*u + up.y*v),
		Z: float32(float64(p.Position.Z) + right.z*u + up.z*v),
	}
}

// CrossingPoint computes where the shortest path between a and b passes through p's rectangular
// aperture: intersects segment a->b with p's plane when possible and clamps onto the rectangle.
func (p AcousticPortal) CrossingPoint(a, b Vec3) Vec3 {
	p = sanitizePortal(p)
	if !finiteVec3(a) || !finiteVec3(b) {
		return p.Position
	}
	_, _, normal := p.basis()
	ax, ay, az := float64(a.X)-float64(p.Position.X), float64(a.Y)-float64(p.Position.Y), float64(a.Z)-float64(p.Position.Z)
	bx, by, bz := float64(b.X)-float64(p.Position.X), float64(b.Y)-float64(p.Position.Y), float64(b.Z)-float64(p.Position.Z)
	da := ax*normal.x + ay*normal.y + az*normal.z
	db := bx*normal.x + by*normal.y + bz*normal.z
	denom := da - db
	if math.Abs(denom) > 1e-6 {
		t := da / denom
		if t >= 0 && t <= 1 {
			hit := Vec3{
				X: float32(float64(a.X) + t*(float64(b.X)-float64(a.X))),
				Y: float32(float64(a.Y) + t*(float64(b.Y)-float64(a.Y))),
				Z: float32(float64(a.Z) + t*(float64(b.Z)-float64(a.Z))),
			}
			return p.ClosestPoint(hit)
		}
	}
	mid := Vec3{
		X: 0.5 * (a.X + b.X),
		Y: 0.5 * (a.Y + b.Y),
		Z: 0.5 * (a.Z + b.Z),
	}
	return p.ClosestPoint(mid)
}

// AcousticConfig configures an AcousticEngine for 3D occlusion, obstruction, portal routing,
// and early reflections.
type AcousticConfig struct {
	// Occluder traces rays against 3D world geometry (for example NewPhysics3DOccluder).
	Occluder AcousticOccluder
	// UpdateInterval limits how often each voice re-traces rays; <= 0 updates on every Step.
	UpdateInterval time.Duration
	// RaycastBudget caps total occluder rays traced per Step across all voices (<= 0 means unlimited).
	RaycastBudget int
	// SampleRays is the number of soft-edge occlusion sample rays per voice in [1, MaxAcousticSampleRays]
	// (<= 0 defaults to 1; 5 or 9 with SourceRadius > 0 produces smooth transitions across wall edges).
	SampleRays int
	// SourceRadius is the emitter radius in world units for multi-ray soft-edge sampling when SampleRays > 1
	// (<= 0 defaults to DefaultAcousticSourceRadius, 0.35).
	SourceRadius float32
	// SmoothTime is the exponential time constant for smoothing per-voice direct gain, wet send gain,
	// low-pass cutoff, and apparent portal direction. Zero defaults to DefaultAcousticSmoothTime (60ms);
	// a negative duration disables smoothing and snaps immediately.
	SmoothTime time.Duration
	// ThicknessAttenuation controls extra transmission loss per extra world unit of solid wall thickness
	// beyond 0.5 units (<= 0 defaults to DefaultThicknessAttenuation, 0.35).
	ThicknessAttenuation float32
	// SpeedOfSound is the speed of sound in world units per second (<= 0 defaults to DefaultSpeedOfSound, 343).
	SpeedOfSound float32
	// EarlyReflections configures automatic early-reflection tap computation (4..8 taps).
	EarlyReflections EarlyReflectionConfig
}

// AcousticState holds the evaluated or smoothed 3D acoustic propagation state for one voice.
type AcousticState struct {
	// Occlusion is the room-to-room / full-blocking occlusion factor in [0, 1] (0 clear, 1 fully occluded).
	Occlusion float32
	// Obstruction is the same-room direct-path obstruction factor in [0, 1] (direct attenuated while wet reverb is preserved).
	Obstruction float32
	// DirectGain is the direct-path gain multiplier in [0, 1] applied to the voice.
	DirectGain float32
	// WetSendGain is the auxiliary wet/reverb send multiplier in [0, 1] (preserved near 1 under obstruction,
	// attenuated under full occlusion, and increased as connecting portals open).
	WetSendGain float32
	// CutoffHz is the acoustic low-pass cutoff frequency in hertz (0 when full bandwidth / bypassed).
	CutoffHz float32
	// ApparentPosition is the apparent 3D world position heard by the listener (shifted toward the
	// shortest open AcousticPortal when routing around a wall, or equal to the true source position).
	ApparentPosition Vec3
	// ViaPortal is true when sound is actively routing through one or more open AcousticPortals.
	ViaPortal bool
	// PortalPathLen is the total propagated acoustic distance along the winning portal path (0 when direct).
	PortalPathLen float32
	// PortalOpenness is the combined openness in [0, 1] of the winning portal path (0 when closed/direct).
	PortalOpenness float32
	// WallCount is the number of solid walls crossed on the direct listener-to-source segment.
	WallCount int
	// Thickness is the cumulative solid wall thickness crossed on the direct segment.
	Thickness float32
	// Material is the effective AcousticMaterial reported on the direct segment when occluded/obstructed.
	Material AcousticMaterial
}

// AcousticEngine evaluates 3D acoustic propagation: raycast-based occlusion and obstruction with
// multi-ray soft-edge sampling, raycast budgeting and update cadence, zone-to-zone AcousticPortal
// shortest-path routing, per-voice exponential smoothing, and early-reflection tap generation.
type AcousticEngine struct {
	cfg        AcousticConfig
	zones      []Zone
	zoneRouter *ZoneRouter
	portals    []AcousticPortal

	// Budget and cadence tracking on the engine goroutine.
	elapsed       time.Duration
	budgetUsed    int
	voiceCursor   int
	lastERTrace   time.Duration
	erInitialized bool
	erTaps        []EarlyReflectionTap
	erWet         float32
}

// NewAcousticEngine creates a 3D acoustic propagation engine configured with cfg.
func NewAcousticEngine(cfg AcousticConfig) *AcousticEngine {
	return &AcousticEngine{cfg: cfg}
}

// Config returns e's current AcousticConfig.
func (e *AcousticEngine) Config() AcousticConfig {
	if e == nil {
		return AcousticConfig{}
	}
	return e.cfg
}

// SetConfig replaces e's AcousticConfig.
func (e *AcousticEngine) SetConfig(cfg AcousticConfig) {
	if e == nil {
		return
	}
	e.cfg = cfg
}

// Occluder returns e's configured AcousticOccluder, or nil if unset.
func (e *AcousticEngine) Occluder() AcousticOccluder {
	if e == nil {
		return nil
	}
	return e.cfg.Occluder
}

// SetOccluder updates e's AcousticOccluder.
func (e *AcousticEngine) SetOccluder(occ AcousticOccluder) {
	if e == nil {
		return
	}
	e.cfg.Occluder = occ
}

// SetZoneRouter binds a ZoneRouter so room/zone membership and shoebox early reflections read its zones.
func (e *AcousticEngine) SetZoneRouter(r *ZoneRouter) {
	if e == nil {
		return
	}
	e.zoneRouter = r
}

// SetZones configures standalone Zones on e (used when no ZoneRouter is bound).
func (e *AcousticEngine) SetZones(zones ...Zone) {
	if e == nil {
		return
	}
	e.zones = e.zones[:0]
	for _, z := range zones {
		e.zones = append(e.zones, sanitizeZone(z))
	}
}

// Zones returns a copy of e's active zones (from its bound ZoneRouter if set, else its own slice).
func (e *AcousticEngine) Zones() []Zone {
	if e == nil {
		return nil
	}
	if e.zoneRouter != nil {
		return e.zoneRouter.Zones()
	}
	if len(e.zones) == 0 {
		return nil
	}
	return slices.Clone(e.zones)
}

// AddPortal appends p to e's portal list (replacing any existing portal with the same non-empty ID).
func (e *AcousticEngine) AddPortal(p AcousticPortal) {
	if e == nil {
		return
	}
	sp := sanitizePortal(p)
	if sp.ID != "" {
		for i := range e.portals {
			if e.portals[i].ID == sp.ID {
				e.portals[i] = sp
				return
			}
		}
	}
	e.portals = append(e.portals, sp)
}

// SetPortals replaces all AcousticPortals on e.
func (e *AcousticEngine) SetPortals(portals ...AcousticPortal) {
	if e == nil {
		return
	}
	e.portals = e.portals[:0]
	for _, p := range portals {
		e.portals = append(e.portals, sanitizePortal(p))
	}
}

// Portals returns a copy of e's configured AcousticPortals.
func (e *AcousticEngine) Portals() []AcousticPortal {
	if e == nil || len(e.portals) == 0 {
		return nil
	}
	return slices.Clone(e.portals)
}

// SetPortalOpenness updates the Openness in [0, 1] of the portal with id, reporting whether one matched.
func (e *AcousticEngine) SetPortalOpenness(id string, openness float32) bool {
	if e == nil || id == "" {
		return false
	}
	if !finite32(openness) {
		openness = 0
	} else {
		openness = min(max(openness, 0), 1)
	}
	for i := range e.portals {
		if e.portals[i].ID == id {
			e.portals[i].Openness = openness
			return true
		}
	}
	return false
}

// PortalOpenness returns the current Openness of the portal with id, or (0, false) if not found.
func (e *AcousticEngine) PortalOpenness(id string) (float32, bool) {
	if e == nil || id == "" {
		return 0, false
	}
	for i := range e.portals {
		if e.portals[i].ID == id {
			return e.portals[i].Openness, true
		}
	}
	return 0, false
}

// SetPortalTransform updates Position, Normal, and Up of the portal with id, reporting whether one matched.
func (e *AcousticEngine) SetPortalTransform(id string, pos, normal, up Vec3) bool {
	if e == nil || id == "" {
		return false
	}
	for i := range e.portals {
		if e.portals[i].ID == id {
			if finiteVec3(pos) {
				e.portals[i].Position = pos
			}
			if finiteVec3(normal) {
				e.portals[i].Normal = normal
			}
			if finiteVec3(up) {
				e.portals[i].Up = up
			}
			return true
		}
	}
	return false
}

// LastRaycastCount returns the number of occluder raycasts consumed during the most recent step.
func (e *AcousticEngine) LastRaycastCount() int {
	if e == nil {
		return 0
	}
	return e.budgetUsed
}

// EarlyReflectionTaps returns a copy of the most recently computed early-reflection taps and wet gain.
func (e *AcousticEngine) EarlyReflectionTaps() (taps []EarlyReflectionTap, wet float32) {
	if e == nil {
		return nil, 0
	}
	if len(e.erTaps) == 0 {
		return nil, e.erWet
	}
	return slices.Clone(e.erTaps), e.erWet
}

func (e *AcousticEngine) effectiveSmoothTime() time.Duration {
	if e == nil {
		return DefaultAcousticSmoothTime
	}
	if e.cfg.SmoothTime < 0 {
		return 0
	}
	if e.cfg.SmoothTime == 0 {
		return DefaultAcousticSmoothTime
	}
	return e.cfg.SmoothTime
}

func (e *AcousticEngine) effectiveThicknessAttenuation() float64 {
	if e == nil || !finite32(e.cfg.ThicknessAttenuation) || e.cfg.ThicknessAttenuation <= 0 {
		return float64(DefaultThicknessAttenuation)
	}
	return float64(e.cfg.ThicknessAttenuation)
}

func (e *AcousticEngine) effectiveSpeedOfSound(listener Listener3D) float32 {
	if e != nil && finite32(e.cfg.SpeedOfSound) && e.cfg.SpeedOfSound > 0 {
		return e.cfg.SpeedOfSound
	}
	if finite32(listener.SpeedOfSound) && listener.SpeedOfSound > 0 {
		return listener.SpeedOfSound
	}
	return DefaultSpeedOfSound
}

func (e *AcousticEngine) zoneAt3D(pos Vec3, fallback *ZoneRouter) (Zone, bool) {
	if e != nil && e.zoneRouter != nil {
		return e.zoneRouter.ZoneAt3D(pos)
	}
	if e != nil && len(e.zones) > 0 {
		best := -1
		for i, z := range e.zones {
			if z.Shape == nil || !z.Shape.Contains3D(pos) {
				continue
			}
			if best < 0 || z.Priority > e.zones[best].Priority {
				best = i
			}
		}
		if best >= 0 {
			return e.zones[best], true
		}
		return Zone{}, false
	}
	if fallback != nil {
		return fallback.ZoneAt3D(pos)
	}
	return Zone{}, false
}

func (e *AcousticEngine) hasAnyZones(fallback *ZoneRouter) bool {
	if e != nil && e.zoneRouter != nil && len(e.zoneRouter.zones) > 0 {
		return true
	}
	if e != nil && len(e.zones) > 0 {
		return true
	}
	return fallback != nil && len(fallback.zones) > 0
}

// Evaluate computes the instantaneous (unsmoothed) 3D acoustic propagation state from sourcePos
// to listener with opts against e's occluder, zones, and portals. It does not consume or enforce
// per-step RaycastBudget.
func (e *AcousticEngine) Evaluate(listener Listener3D, sourcePos Vec3, opts Spatial3DOptions) AcousticState {
	if e == nil || opts.DisableOcclusion || !finiteVec3(listener.Position) || !finiteVec3(sourcePos) {
		appPos := sourcePos
		if !finiteVec3(appPos) {
			appPos = Vec3{}
		}
		return AcousticState{
			DirectGain:       1,
			WetSendGain:      1,
			ApparentPosition: appPos,
		}
	}
	st, _ := e.evaluateInternal(listener, sourcePos, opts, nil, 0)
	return st
}

// StepListener updates e's early-reflection tap bank for listener over elapsed time dt using
// nearby ray hits (when an AcousticOccluder is configured) or the active Zone's shoebox dimensions.
func (e *AcousticEngine) StepListener(listener Listener3D, dt time.Duration) ([]EarlyReflectionTap, float32) {
	return e.stepEarlyReflections(listener, dt, nil)
}

func (e *AcousticEngine) stepEarlyReflections(listener Listener3D, dt time.Duration, fallbackZones *ZoneRouter) ([]EarlyReflectionTap, float32) {
	if e == nil || !finiteVec3(listener.Position) {
		return nil, 0
	}
	activeZone, inZone := e.zoneAt3D(listener.Position, fallbackZones)
	wantER := e.cfg.EarlyReflections.Enabled || (inZone && activeZone.EarlyReflectionGain > 0)
	if !wantER {
		e.erTaps = nil
		e.erWet = 0
		return nil, 0
	}

	// Respect UpdateInterval cadence for early reflection updates once initialized.
	if dt > 0 {
		e.lastERTrace += dt
	}
	if e.erInitialized && e.cfg.UpdateInterval > 0 && e.lastERTrace < e.cfg.UpdateInterval {
		return e.erTaps, e.erWet
	}
	e.lastERTrace = 0
	e.erInitialized = true

	sos := e.effectiveSpeedOfSound(listener)
	var taps []EarlyReflectionTap
	// Prefer Zone shoebox dimensions when inside a zone with 3D geometry and explicit absorption/ER,
	// or probe nearby walls via AcousticOccluder when available.
	if inZone && activeZone.Shape != nil && (e.cfg.Occluder == nil || activeZone.EarlyReflectionGain > 0) {
		taps = ComputeZoneEarlyReflections(activeZone, listener, sos)
	}
	if len(taps) == 0 && e.cfg.Occluder != nil {
		taps = ComputeRayEarlyReflections(
			e.cfg.Occluder,
			listener,
			e.cfg.EarlyReflections.effectiveMaxDistance(),
			e.cfg.EarlyReflections.effectiveDefaultAbsorption(),
			sos,
			e.cfg.EarlyReflections.effectiveMaxTaps(),
		)
	}
	if len(taps) == 0 && inZone {
		taps = ComputeZoneEarlyReflections(activeZone, listener, sos)
	}

	wet := sanitizeDuckAmount(e.cfg.EarlyReflections.WetGain)
	if wet <= 0 {
		if inZone && activeZone.EarlyReflectionGain > 0 {
			wet = sanitizeDuckAmount(activeZone.EarlyReflectionGain)
		} else if e.cfg.EarlyReflections.Enabled {
			wet = DefaultEarlyReflectionWet
		}
	}
	e.erTaps = taps
	e.erWet = wet
	return taps, wet
}

func (e *AcousticEngine) evaluateInternal(listener Listener3D, sourcePos Vec3, opts Spatial3DOptions, fallbackZones *ZoneRouter, maxRays int) (AcousticState, int) {
	if !finiteVec3(listener.Position) || !finiteVec3(sourcePos) {
		appPos := sourcePos
		if !finiteVec3(appPos) {
			appPos = Vec3{}
		}
		return AcousticState{
			DirectGain:       1,
			WetSendGain:      1,
			ApparentPosition: appPos,
		}, 0
	}
	base := AcousticState{
		DirectGain:       1,
		WetSendGain:      1,
		ApparentPosition: sourcePos,
	}
	dx := float64(sourcePos.X) - float64(listener.Position.X)
	dy := float64(sourcePos.Y) - float64(listener.Position.Y)
	dz := float64(sourcePos.Z) - float64(listener.Position.Z)
	directDist, directDir, hasDir, isInf := offset3(dx, dy, dz)
	if !hasDir || isInf {
		return base, 0
	}

	lZone, hasLZone := e.zoneAt3D(listener.Position, fallbackZones)
	sZone, hasSZone := e.zoneAt3D(sourcePos, fallbackZones)
	lZoneName, sZoneName := "", ""
	if hasLZone {
		lZoneName = lZone.Name
	}
	if hasSZone {
		sZoneName = sZone.Name
	}
	sameRoom := lZoneName == sZoneName
	zoned := e.hasAnyZones(fallbackZones)

	// 1. Multi-ray direct path occlusion/obstruction sampling.
	sampleRays := opts.SampleRays
	if sampleRays <= 0 {
		sampleRays = e.cfg.SampleRays
	}
	if sampleRays <= 0 {
		sampleRays = 1
	}
	if sampleRays > MaxAcousticSampleRays {
		sampleRays = MaxAcousticSampleRays
	}
	if maxRays > 0 && sampleRays > maxRays {
		sampleRays = maxRays
	}
	radius := opts.SourceRadius
	if !finite32(radius) || radius <= 0 {
		radius = e.cfg.SourceRadius
	}
	if sampleRays > 1 && (!finite32(radius) || radius <= 0) {
		radius = DefaultAcousticSourceRadius
	}
	if radius <= 0 {
		sampleRays = 1
	}

	var (
		raysCast      int
		blockedRays   int
		transSum      float64
		logCutoffSum  float64
		maxWallCount  int
		maxThickness  float32
		primaryMat    AcousticMaterial
		hasPrimaryMat bool
	)

	if e.cfg.Occluder != nil {
		targets := buildSampleTargets(sourcePos, directDir, float64(radius), sampleRays)
		thickAtten := e.effectiveThicknessAttenuation()
		for i := range sampleRays {
			hit := e.cfg.Occluder.TraceOcclusion(listener.Position, targets[i])
			raysCast++
			if !hit.Hit {
				transSum += 1.0
				logCutoffSum += math.Log(fullBandwidthHz)
				continue
			}
			blockedRays++
			mat := hit.Material
			if mat == (AcousticMaterial{}) {
				mat = DefaultAcousticMaterial()
			} else {
				mat = sanitizeAcousticMaterial(mat)
			}
			if !hasPrimaryMat {
				primaryMat = mat
				hasPrimaryMat = true
			}
			walls := hit.WallCount
			if walls <= 0 {
				walls = 1
			}
			if walls > maxWallCount {
				maxWallCount = walls
			}
			thick := hit.Thickness
			if !finite32(thick) || thick < 0 {
				thick = 0
			}
			if thick > maxThickness {
				maxThickness = thick
			}

			// Compute effective transmission through walls and extra thickness beyond 0.5 units/wall.
			extraThick := max(0.0, float64(thick)-0.5*float64(walls))
			effWalls := float64(walls) + extraThick*thickAtten
			var rayTrans float64
			if mat.Transmission > 0 {
				rayTrans = math.Pow(float64(mat.Transmission), effWalls)
			}
			transSum += clampRange(rayTrans, 0, 1)

			rayCutoff := fullBandwidthHz
			if mat.LowPassHz > 0 {
				rayCutoff = float64(mat.LowPassHz) / math.Sqrt(max(1.0, effWalls))
				rayCutoff = clampRange(rayCutoff, minAcousticCutoffHz, fullBandwidthHz)
			}
			logCutoffSum += math.Log(rayCutoff)
		}
	} else {
		transSum = 1.0
		logCutoffSum = math.Log(fullBandwidthHz)
		sampleRays = 1
	}

	directTrans := float32(clampRange(transSum/float64(sampleRays), 0, 1))
	blockedFrac := float32(blockedRays) / float32(sampleRays)
	directCutoff := float32(math.Exp(logCutoffSum / float64(sampleRays)))
	if directCutoff >= 19900 {
		directCutoff = 0
	}

	// 2. Classify Obstruction (same room or partial edge blocking -> preserves wet reverb send)
	//    vs Occlusion (different rooms or full blocking -> attenuates both direct and wet send).
	var occlusion, obstruction, wetGain float32
	if blockedRays == 0 {
		occlusion = 0
		obstruction = 0
		wetGain = 1
	} else if (zoned && sameRoom) || blockedFrac < 1 {
		obstruction = 1 - directTrans
		occlusion = 0
		wetGain = 1
	} else {
		occlusion = 1 - directTrans
		obstruction = 0
		wetGain = directTrans
	}

	st := AcousticState{
		Occlusion:        occlusion,
		Obstruction:      obstruction,
		DirectGain:       directTrans,
		WetSendGain:      wetGain,
		CutoffHz:         directCutoff,
		ApparentPosition: sourcePos,
		WallCount:        maxWallCount,
		Thickness:        maxThickness,
		Material:         primaryMat,
	}

	// 3. AcousticPortal shortest-path routing when the direct path is blocked.
	if len(e.portals) > 0 && blockedRays > 0 {
		if path, ok := e.findShortestPortalPath(sZoneName, lZoneName, sourcePos, listener.Position); ok {
			near, far, rolloff, factor, farMode, attenOn := listener.effectiveAttenuation(opts)
			directDistGain := 1.0
			portalDistGain := 1.0
			if attenOn {
				directDistGain = acousticDistanceGain(directDist, near, far, rolloff, factor, farMode)
				portalDistGain = acousticDistanceGain(path.totalLen, near, far, rolloff, factor, farMode)
			} else if path.totalLen > directDist && directDist > 0 {
				portalDistGain = directDist / path.totalLen
			}
			var distRatio float64
			if directDistGain > 0 && portalDistGain > 0 {
				distRatio = clampRange(portalDistGain/directDistGain, 0, 1)
			}
			portalRelGain := float64(path.openness) * float64(path.diffractionGain) * distRatio
			if portalRelGain > 0 {
				// Portal weight shifts apparent pan/azimuth and cutoff toward the doorway as
				// distance-attenuated portal energy outweighs direct wall transmission.
				var portalWeight float64
				denom := portalRelGain + float64(directTrans)
				if denom > 1e-5 {
					portalWeight = portalRelGain / denom
				}
				// Scale portal directional pull by path openness so cracked doors bend smoothly and
				// fully open doors behind opaque walls pull apparent pan cleanly to the doorway.
				portalWeight = clampRange(portalWeight*math.Sqrt(float64(path.openness)), 0, 1)

				appDist := directDist
				if portalWeight > 0 {
					// Direction from listener to the doorway closest to the listener.
					px := float64(path.listenerPortalPt.X) - float64(listener.Position.X)
					py := float64(path.listenerPortalPt.Y) - float64(listener.Position.Y)
					pz := float64(path.listenerPortalPt.Z) - float64(listener.Position.Z)
					if pDir, ok := norm3(px, py, pz); ok {
						bx := directDir.x*(1-portalWeight) + pDir.x*portalWeight
						by := directDir.y*(1-portalWeight) + pDir.y*portalWeight
						bz := directDir.z*(1-portalWeight) + pDir.z*portalWeight
						appDir, okDir := norm3(bx, by, bz)
						if !okDir {
							appDir = pDir
						}
						appDist = directDist*(1-portalWeight) + path.totalLen*portalWeight
						st.ApparentPosition = Vec3{
							X: float32(float64(listener.Position.X) + appDir.x*appDist),
							Y: float32(float64(listener.Position.Y) + appDir.y*appDist),
							Z: float32(float64(listener.Position.Z) + appDir.z*appDist),
						}
					}
				}

				// Combine direct wall transmission with distance-weighted portal transmission so
				// opening a distant door never drops total audible gain below direct transmission.
				combinedDirect := float64(directTrans) + portalRelGain*(1-float64(directTrans))
				if attenOn {
					appDistGain := acousticDistanceGain(appDist, near, far, rolloff, factor, farMode)
					wantAudible := directDistGain * combinedDirect
					if appDistGain > 1e-6 {
						combinedDirect = wantAudible / appDistGain
					}
				}
				combinedDirect32 := float32(clampRange(combinedDirect, 0, 1))

				// Blend cutoff in log-frequency space between wall low-pass and doorway diffraction cutoff.
				wallHz := float64(directCutoff)
				if wallHz <= 0 {
					wallHz = fullBandwidthHz
				}
				portalHz := path.diffractionCutoffHz
				if portalHz <= 0 {
					portalHz = fullBandwidthHz
				}
				blendedHz := math.Exp(math.Log(wallHz)*(1-portalWeight) + math.Log(portalHz)*portalWeight)
				if blendedHz >= 19900 {
					st.CutoffHz = 0
				} else {
					st.CutoffHz = float32(clampRange(blendedHz, minAcousticCutoffHz, fullBandwidthHz))
				}

				st.DirectGain = combinedDirect32
				if st.WetSendGain < combinedDirect32 {
					st.WetSendGain = combinedDirect32
				}
				if occlusion > 0 {
					st.Occlusion = 1 - combinedDirect32
				}
				st.ViaPortal = true
				st.PortalPathLen = float32(path.totalLen)
				st.PortalOpenness = path.openness
			}
		}
	}

	return st, raysCast
}

func acousticDistanceGain(d, near, far float64, rolloff Rolloff, factor float64, farMode FarMode) float64 {
	switch {
	case d <= near:
		return 1
	case farMode == FarModeClamp:
		return rolloffGainClamped(d, near, far, rolloff, factor)
	case d >= far:
		return 0
	default:
		return rolloffGain(d, near, far, rolloff, factor)
	}
}

func buildSampleTargets(sourcePos Vec3, dirToSource vec3f64, radius float64, count int) [MaxAcousticSampleRays]Vec3 {
	var out [MaxAcousticSampleRays]Vec3
	out[0] = sourcePos
	if count <= 1 || radius <= 0 {
		return out
	}
	// Orthonormal basis perpendicular to the listener->source ray.
	ref := vec3f64{0, 1, 0}
	if math.Abs(dirToSource.y) > 0.95 {
		ref = vec3f64{1, 0, 0}
	}
	u, ok := normCross(dirToSource, ref)
	if !ok {
		u = vec3f64{1, 0, 0}
	}
	v, _ := normCross(u, dirToSource)

	ringCount := count - 1
	for i := range ringCount {
		ang := 2.0 * math.Pi * float64(i) / float64(ringCount)
		ca, sa := math.Cos(ang)*radius, math.Sin(ang)*radius
		out[i+1] = Vec3{
			X: float32(float64(sourcePos.X) + u.x*ca + v.x*sa),
			Y: float32(float64(sourcePos.Y) + u.y*ca + v.y*sa),
			Z: float32(float64(sourcePos.Z) + u.z*ca + v.z*sa),
		}
	}
	return out
}

type portalPathResult struct {
	listenerPortalPt    Vec3
	totalLen            float64
	openness            float32
	diffractionGain     float32
	diffractionCutoffHz float64
}

func (e *AcousticEngine) findShortestPortalPath(sourceZone, listenerZone string, sourcePos, listenerPos Vec3) (portalPathResult, bool) {
	if len(e.portals) == 0 {
		return portalPathResult{}, false
	}

	// Special fallback when neither listener nor source is in a named Zone and zone-free portals exist.
	if sourceZone == listenerZone && sourceZone == "" {
		var best portalPathResult
		bestCost := math.Inf(1)
		found := false
		for i := range e.portals {
			p := e.portals[i]
			if p.ZoneA != "" || p.ZoneB != "" || !(p.Openness > 0) {
				continue
			}
			res := evalPortalChain([]int{i}, e.portals, sourcePos, listenerPos)
			cost := res.totalLen / max(0.05, float64(res.openness))
			if cost < bestCost {
				bestCost = cost
				best = res
				found = true
			}
		}
		return best, found
	}
	if sourceZone == listenerZone {
		return portalPathResult{}, false
	}

	// Build zone adjacency over open portals and run deterministic Dijkstra from sourceZone to listenerZone.
	type edge struct {
		toZone    string
		portalIdx int
		weight    float64
	}
	adj := map[string][]edge{}
	for i := range e.portals {
		p := e.portals[i]
		if !(p.Openness > 0) || p.ZoneA == p.ZoneB {
			continue
		}
		// Weight favors wide-open portals; exact geometric length is added via portal centers.
		openPenalty := 1.0 / max(0.05, float64(p.Openness))
		adj[p.ZoneA] = append(adj[p.ZoneA], edge{toZone: p.ZoneB, portalIdx: i, weight: openPenalty})
		adj[p.ZoneB] = append(adj[p.ZoneB], edge{toZone: p.ZoneA, portalIdx: i, weight: openPenalty})
	}
	if len(adj[sourceZone]) == 0 {
		return portalPathResult{}, false
	}

	type nodeState struct {
		zone      string
		cost      float64
		pos       Vec3
		prevZone  string
		viaPortal int
	}
	dist := map[string]float64{sourceZone: 0}
	state := map[string]nodeState{
		sourceZone: {zone: sourceZone, cost: 0, pos: sourcePos, viaPortal: -1},
	}
	visited := map[string]bool{}

	for {
		var curZone string
		bestCost := math.Inf(1)
		for z, d := range dist {
			if visited[z] {
				continue
			}
			if d < bestCost || (d == bestCost && z < curZone) {
				bestCost = d
				curZone = z
			}
		}
		if math.IsInf(bestCost, 1) {
			break
		}
		if curZone == listenerZone {
			break
		}
		visited[curZone] = true
		curSt := state[curZone]

		for _, ed := range adj[curZone] {
			if visited[ed.toZone] {
				continue
			}
			p := e.portals[ed.portalIdx]
			pt := p.CrossingPoint(curSt.pos, listenerPos)
			seg := distVec3(curSt.pos, pt)
			nextCost := curSt.cost + (seg+0.01)*ed.weight
			if ed.toZone == listenerZone {
				nextCost += distVec3(pt, listenerPos) * ed.weight
			}
			if prev, ok := dist[ed.toZone]; !ok || nextCost < prev {
				dist[ed.toZone] = nextCost
				state[ed.toZone] = nodeState{
					zone:      ed.toZone,
					cost:      nextCost,
					pos:       pt,
					prevZone:  curZone,
					viaPortal: ed.portalIdx,
				}
			}
		}
	}

	endSt, ok := state[listenerZone]
	if !ok || endSt.viaPortal < 0 {
		return portalPathResult{}, false
	}
	// Reconstruct portal index chain from sourceZone to listenerZone.
	var chain []int
	for z := listenerZone; z != sourceZone; {
		st := state[z]
		if st.viaPortal < 0 {
			return portalPathResult{}, false
		}
		chain = append(chain, st.viaPortal)
		z = st.prevZone
	}
	slices.Reverse(chain)
	return evalPortalChain(chain, e.portals, sourcePos, listenerPos), true
}

func evalPortalChain(chain []int, portals []AcousticPortal, sourcePos, listenerPos Vec3) portalPathResult {
	pts := make([]Vec3, len(chain))
	for i, idx := range chain {
		pts[i] = portals[idx].Position
	}
	// Two string-pulling passes tighten each crossing point onto its rectangular aperture.
	for range 2 {
		for i, idx := range chain {
			prev := sourcePos
			if i > 0 {
				prev = pts[i-1]
			}
			next := listenerPos
			if i+1 < len(chain) {
				next = pts[i+1]
			}
			pts[i] = portals[idx].CrossingPoint(prev, next)
		}
	}

	openness := float64(1)
	for _, idx := range chain {
		openness *= float64(portals[idx].Openness)
	}
	totalLen := distVec3(sourcePos, pts[0])
	for i := 0; i+1 < len(pts); i++ {
		totalLen += distVec3(pts[i], pts[i+1])
	}
	totalLen += distVec3(pts[len(pts)-1], listenerPos)

	// Accumulate total diffraction bend angle across portal waypoints (0 = straight line of sight).
	var totalBend float64
	for i := range pts {
		prev := sourcePos
		if i > 0 {
			prev = pts[i-1]
		}
		next := listenerPos
		if i+1 < len(pts) {
			next = pts[i+1]
		}
		inDir, okIn := norm3(float64(pts[i].X-prev.X), float64(pts[i].Y-prev.Y), float64(pts[i].Z-prev.Z))
		outDir, okOut := norm3(float64(next.X-pts[i].X), float64(next.Y-pts[i].Y), float64(next.Z-pts[i].Z))
		if okIn && okOut {
			cosA := clampRange(inDir.dot(outDir), -1, 1)
			totalBend += math.Acos(cosA)
		}
	}
	bendNorm := clampRange(totalBend/math.Pi, 0, 1)
	diffGain := float32(1.0 - 0.35*bendNorm)
	diffCutoff := fullBandwidthHz
	if bendNorm > 0.02 {
		diffCutoff = fullBandwidthHz * math.Pow(3000.0/fullBandwidthHz, bendNorm)
	}

	return portalPathResult{
		listenerPortalPt:    pts[len(pts)-1],
		totalLen:            totalLen,
		openness:            float32(clampRange(openness, 0, 1)),
		diffractionGain:     diffGain,
		diffractionCutoffHz: diffCutoff,
	}
}

func distVec3(a, b Vec3) float64 {
	d, _, _, isInf := offset3(float64(b.X)-float64(a.X), float64(b.Y)-float64(a.Y), float64(b.Z)-float64(a.Z))
	if isInf || math.IsNaN(d) {
		return 0
	}
	return d
}

// acousticVoiceState holds per-Playback3D target and exponentially smoothed acoustic parameters.
type acousticVoiceState struct {
	initialized bool
	sinceTrace  time.Duration

	target AcousticState
	cur    AcousticState

	// Smoothed offset from true sourcePos to apparentPos so moving unobstructed voices never lag.
	targetOffset Vec3
	curOffset    Vec3
}

func (a *acousticVoiceState) reset() {
	a.initialized = false
	a.sinceTrace = 0
	a.target = AcousticState{DirectGain: 1, WetSendGain: 1}
	a.cur = AcousticState{DirectGain: 1, WetSendGain: 1}
	a.targetOffset = Vec3{}
	a.curOffset = Vec3{}
}

func (a *acousticVoiceState) snap(st AcousticState, sourcePos Vec3) {
	a.initialized = true
	a.target = st
	a.cur = st
	off := Vec3{
		X: st.ApparentPosition.X - sourcePos.X,
		Y: st.ApparentPosition.Y - sourcePos.Y,
		Z: st.ApparentPosition.Z - sourcePos.Z,
	}
	if !finiteVec3(off) {
		off = Vec3{}
	}
	a.targetOffset = off
	a.curOffset = off
}

func (a *acousticVoiceState) setTarget(st AcousticState, sourcePos Vec3) {
	a.target = st
	off := Vec3{
		X: st.ApparentPosition.X - sourcePos.X,
		Y: st.ApparentPosition.Y - sourcePos.Y,
		Z: st.ApparentPosition.Z - sourcePos.Z,
	}
	if !finiteVec3(off) {
		off = Vec3{}
	}
	a.targetOffset = off
	a.cur.ViaPortal = st.ViaPortal
	a.cur.PortalPathLen = st.PortalPathLen
	a.cur.PortalOpenness = st.PortalOpenness
	a.cur.WallCount = st.WallCount
	a.cur.Thickness = st.Thickness
	a.cur.Material = st.Material
}

func (a *acousticVoiceState) advanceSmooth(sourcePos Vec3, dt, smoothTime time.Duration) {
	if !a.initialized {
		a.snap(a.target, sourcePos)
		return
	}
	if smoothTime <= 0 {
		a.snap(a.target, sourcePos)
		return
	}
	if dt <= 0 {
		a.cur.ApparentPosition = Vec3{
			X: sourcePos.X + a.curOffset.X,
			Y: sourcePos.Y + a.curOffset.Y,
			Z: sourcePos.Z + a.curOffset.Z,
		}
		return
	}
	alpha := 1.0 - math.Exp(-dt.Seconds()/smoothTime.Seconds())
	if alpha >= 0.9999 || math.IsNaN(alpha) {
		a.snap(a.target, sourcePos)
		return
	}
	af := float32(alpha)

	a.cur.DirectGain = lerpFloat32(a.cur.DirectGain, a.target.DirectGain, af)
	a.cur.WetSendGain = lerpFloat32(a.cur.WetSendGain, a.target.WetSendGain, af)
	a.cur.Occlusion = lerpFloat32(a.cur.Occlusion, a.target.Occlusion, af)
	a.cur.Obstruction = lerpFloat32(a.cur.Obstruction, a.target.Obstruction, af)
	a.curOffset.X = lerpFloat32(a.curOffset.X, a.targetOffset.X, af)
	a.curOffset.Y = lerpFloat32(a.curOffset.Y, a.targetOffset.Y, af)
	a.curOffset.Z = lerpFloat32(a.curOffset.Z, a.targetOffset.Z, af)
	a.cur.ApparentPosition = Vec3{
		X: sourcePos.X + a.curOffset.X,
		Y: sourcePos.Y + a.curOffset.Y,
		Z: sourcePos.Z + a.curOffset.Z,
	}

	// Smooth cutoff in log-frequency space (0 maps to fullBandwidthHz = 20 kHz).
	curHz := float64(a.cur.CutoffHz)
	if curHz <= 0 {
		curHz = fullBandwidthHz
	}
	tgtHz := float64(a.target.CutoffHz)
	if tgtHz <= 0 {
		tgtHz = fullBandwidthHz
	}
	nextHz := math.Exp(math.Log(curHz)*(1-alpha) + math.Log(tgtHz)*alpha)
	if a.target.CutoffHz <= 0 && nextHz >= 19800 {
		a.cur.CutoffHz = 0
	} else {
		a.cur.CutoffHz = float32(clampRange(nextHz, minAcousticCutoffHz, fullBandwidthHz))
	}
}

func lerpFloat32(a, b, t float32) float32 {
	v := a + (b-a)*t
	if math.Abs(float64(b-v)) < 1e-4 {
		return b
	}
	return v
}

func minPositiveCutoff(a, b float32) float32 {
	aValid := finite32(a) && a > 0
	bValid := finite32(b) && b > 0
	switch {
	case aValid && bValid:
		return min(a, b)
	case aValid:
		return a
	case bValid:
		return b
	default:
		return 0
	}
}

// SetAcoustics installs an AcousticEngine on m to evaluate 3D occlusion, obstruction,
// AcousticPortal routing, and early reflections for live Playback3D voices. Passing nil clears
// acoustic propagation and resets active voices to direct unobstructed playback.
func (m *Mixer) SetAcoustics(eng *AcousticEngine) {
	if m == nil {
		return
	}
	m.acoustics = eng
	if eng == nil {
		if m.rt != nil && m.rt.earlyRef != nil {
			m.rt.earlyRef.Configure(0, nil)
		}
		for s := range m.sounds {
			for _, p := range s.live {
				if p.spatial != nil {
					p.spatial.acoustic.reset()
					p.spatial.refresh()
				}
			}
		}
		for _, f := range m.fading {
			if f.spatial != nil {
				f.spatial.acoustic.reset()
				f.spatial.refresh()
			}
		}
		return
	}
	if eng.zoneRouter == nil && len(eng.zones) == 0 && m.zoneRouter != nil {
		eng.SetZoneRouter(m.zoneRouter)
	}
	if m.rt != nil && m.rt.earlyRef != nil {
		taps, wet := eng.EarlyReflectionTaps()
		m.rt.earlyRef.Configure(wet, taps)
	}
}

// Acoustics returns the AcousticEngine installed on m via SetAcoustics, or nil if none is set.
func (m *Mixer) Acoustics() *AcousticEngine {
	if m == nil {
		return nil
	}
	return m.acoustics
}

// SetEarlyReflections configures live early-reflection taps (up to MaxEarlyReflectionTaps) and wet
// gain in [0, 1] on m's real-time software output lock-free (0 allocations on the audio thread).
func (m *Mixer) SetEarlyReflections(wet float32, taps ...EarlyReflectionTap) {
	if m == nil {
		return
	}
	if m.rt != nil && m.rt.earlyRef != nil {
		m.rt.earlyRef.Configure(wet, taps)
	}
}

// StepAcoustics advances m's AcousticEngine by dt: re-traces occluder rays for live Playback3D
// voices within UpdateInterval and RaycastBudget (rotating fairly round-robin across steps),
// smoothly interpolates direct gain, wet reverb send, low-pass cutoff, and apparent portal pan,
// and updates live early-reflection taps on m's real-time software output.
func (m *Mixer) StepAcoustics(dt time.Duration) {
	if m == nil || m.acoustics == nil {
		return
	}
	eng := m.acoustics
	if dt < 0 {
		dt = 0
	}
	eng.elapsed += dt
	eng.budgetUsed = 0

	// Collect all live and fading Playback3D voices in deterministic sequence order.
	type trackedVoice struct {
		seq uint64
		pb  *Playback3D
	}
	var voices []trackedVoice
	for s := range m.sounds {
		if s.prune() == 0 {
			delete(m.sounds, s)
			continue
		}
		for _, p := range s.live {
			if p.spatial != nil {
				voices = append(voices, trackedVoice{seq: p.seq, pb: p.spatial})
			}
		}
	}
	for _, f := range m.fading {
		if f.spatial != nil && !ended(m.cx, f.playback) {
			voices = append(voices, trackedVoice{seq: ^uint64(0), pb: f.spatial})
		}
	}
	if len(voices) > 1 {
		slices.SortStableFunc(voices, func(a, b trackedVoice) int {
			if a.seq < b.seq {
				return -1
			}
			if a.seq > b.seq {
				return 1
			}
			return 0
		})
	}

	budget := eng.cfg.RaycastBudget
	smoothTime := eng.effectiveSmoothTime()
	n := len(voices)
	if n > 0 {
		start := eng.voiceCursor % n
		if start < 0 {
			start = 0
		}
		lastTracedIdx := -1
		for offset := range n {
			idx := (start + offset) % n
			pb := voices[idx].pb
			if pb.opts.DisableOcclusion {
				if pb.acoustic.initialized {
					pb.acoustic.reset()
					pb.refresh()
				}
				continue
			}
			pb.acoustic.sinceTrace += dt
			due := !pb.acoustic.initialized || eng.cfg.UpdateInterval <= 0 || pb.acoustic.sinceTrace >= eng.cfg.UpdateInterval
			if due && (budget <= 0 || eng.budgetUsed < budget) {
				rem := 0
				if budget > 0 {
					rem = budget - eng.budgetUsed
				}
				st, rays := eng.evaluateInternal(m.listener3D, pb.pos, pb.opts, m.zoneRouter, rem)
				eng.budgetUsed += rays
				pb.acoustic.sinceTrace = 0
				if !pb.acoustic.initialized {
					pb.acoustic.snap(st, pb.pos)
				} else {
					pb.acoustic.setTarget(st, pb.pos)
				}
				lastTracedIdx = idx
			}
			pb.acoustic.advanceSmooth(pb.pos, dt, smoothTime)
			pb.refresh()
		}
		if lastTracedIdx >= 0 {
			eng.voiceCursor = (lastTracedIdx + 1) % n
		}
	}

	// Update listener early reflections and publish lock-free to the real-time software output.
	taps, wet := eng.stepEarlyReflections(m.listener3D, dt, m.zoneRouter)
	if m.rt != nil && m.rt.earlyRef != nil {
		m.rt.earlyRef.Configure(wet, taps)
	}
}

// primaryReverbSend returns the primary auxiliary send bus and level configured for bus on m
// (checking explicit SetBusSend first, then zone default sends), used to preserve wet reverb
// send under same-room acoustic obstruction.
func (m *Mixer) primaryReverbSend(bus string) (string, float32) {
	if m == nil {
		return "", 0
	}
	if sends := m.busSends[bus]; len(sends) > 0 {
		// Prefer DefaultReverbSendBus ("reverb") if present, else first configured send.
		for _, s := range sends {
			if s.target == DefaultReverbSendBus && s.amount > 0 {
				return s.target, s.amount
			}
		}
		for _, s := range sends {
			if s.target != "" && s.amount > 0 {
				return s.target, s.amount
			}
		}
	}
	if len(m.zoneSends) > 0 {
		if amt := m.zoneSends[DefaultReverbSendBus]; amt > 0 {
			return DefaultReverbSendBus, amt
		}
		var bestBus string
		var bestAmt float32
		for k, v := range m.zoneSends {
			if k != "" && v > 0 && (bestBus == "" || k < bestBus) {
				bestBus = k
				bestAmt = v
			}
		}
		return bestBus, bestAmt
	}
	return "", 0
}
