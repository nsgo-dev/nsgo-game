package sound

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// DefaultReverbSendBus is the auxiliary send bus name driven by Zone.ReverbSend when Zone.SendBus is empty.
const DefaultReverbSendBus = "reverb"

// ZoneShape tests whether a 2D or 3D listener position lies inside a sound Zone.
type ZoneShape interface {
	Contains2D(pos math2d.Vec2) bool
	Contains3D(pos Vec3) bool
}

// RectZone is an axis-aligned 2D rectangle [X, X+Width] x [Y, Y+Height].
// Contains3D tests X and Y against the rectangle, ignoring Z.
type RectZone struct {
	X, Y, Width, Height float32
}

// Contains2D reports whether pos lies inside r (inclusive of edges). Non-finite values or non-positive dimensions return false.
func (r RectZone) Contains2D(pos math2d.Vec2) bool {
	if !finite32(pos.X) || !finite32(pos.Y) ||
		!finite32(r.X) || !finite32(r.Y) || !finite32(r.Width) || !finite32(r.Height) ||
		r.Width <= 0 || r.Height <= 0 {
		return false
	}
	return pos.X >= r.X && pos.X <= r.X+r.Width && pos.Y >= r.Y && pos.Y <= r.Y+r.Height
}

// Contains3D reports whether pos's X and Y lie inside r.
func (r RectZone) Contains3D(pos Vec3) bool {
	if !finite32(pos.Z) {
		return false
	}
	return r.Contains2D(math2d.V2(pos.X, pos.Y))
}

// CircleZone is a 2D circular zone centered at Center with Radius.
type CircleZone struct {
	Center math2d.Vec2
	Radius float32
}

// Contains2D reports whether pos lies within c.Radius of c.Center (inclusive).
func (c CircleZone) Contains2D(pos math2d.Vec2) bool {
	if !finite32(pos.X) || !finite32(pos.Y) ||
		!finite32(c.Center.X) || !finite32(c.Center.Y) || !finite32(c.Radius) || c.Radius <= 0 {
		return false
	}
	dx := float64(pos.X) - float64(c.Center.X)
	dy := float64(pos.Y) - float64(c.Center.Y)
	return math.Hypot(dx, dy) <= float64(c.Radius)
}

// Contains3D reports whether pos's X and Y lie within c.
func (c CircleZone) Contains3D(pos Vec3) bool {
	if !finite32(pos.Z) {
		return false
	}
	return c.Contains2D(math2d.V2(pos.X, pos.Y))
}

// BoxZone is an axis-aligned 3D box from Min to Max (inclusive).
type BoxZone struct {
	Min, Max Vec3
}

// BoxZoneFromCenterSize builds a BoxZone centered at center with full extents size.
func BoxZoneFromCenterSize(center, size Vec3) BoxZone {
	hx, hy, hz := size.X*0.5, size.Y*0.5, size.Z*0.5
	return BoxZone{
		Min: Vec3{X: center.X - hx, Y: center.Y - hy, Z: center.Z - hz},
		Max: Vec3{X: center.X + hx, Y: center.Y + hy, Z: center.Z + hz},
	}
}

// Contains3D reports whether pos lies inside b (inclusive). Non-finite coordinates or inverted bounds return false.
func (b BoxZone) Contains3D(pos Vec3) bool {
	if !finiteVec3(pos) || !finiteVec3(b.Min) || !finiteVec3(b.Max) {
		return false
	}
	if b.Max.X <= b.Min.X || b.Max.Y <= b.Min.Y || b.Max.Z <= b.Min.Z {
		return false
	}
	return pos.X >= b.Min.X && pos.X <= b.Max.X &&
		pos.Y >= b.Min.Y && pos.Y <= b.Max.Y &&
		pos.Z >= b.Min.Z && pos.Z <= b.Max.Z
}

// Contains2D reports whether pos lies within b's X and Y bounds.
func (b BoxZone) Contains2D(pos math2d.Vec2) bool {
	if !finite32(pos.X) || !finite32(pos.Y) ||
		!finite32(b.Min.X) || !finite32(b.Min.Y) || !finite32(b.Max.X) || !finite32(b.Max.Y) {
		return false
	}
	if b.Max.X <= b.Min.X || b.Max.Y <= b.Min.Y {
		return false
	}
	return pos.X >= b.Min.X && pos.X <= b.Max.X && pos.Y >= b.Min.Y && pos.Y <= b.Max.Y
}

// SphereZone is a 3D spherical zone centered at Center with Radius.
type SphereZone struct {
	Center Vec3
	Radius float32
}

// Contains3D reports whether pos lies within s.Radius of s.Center (inclusive).
func (s SphereZone) Contains3D(pos Vec3) bool {
	if !finiteVec3(pos) || !finiteVec3(s.Center) || !finite32(s.Radius) || s.Radius <= 0 {
		return false
	}
	dx := float64(pos.X) - float64(s.Center.X)
	dy := float64(pos.Y) - float64(s.Center.Y)
	dz := float64(pos.Z) - float64(s.Center.Z)
	d, _, _, isInf := offset3(dx, dy, dz)
	return !isInf && d <= float64(s.Radius)
}

// Contains2D reports whether pos lies within s's horizontal projection in X and Y.
func (s SphereZone) Contains2D(pos math2d.Vec2) bool {
	if !finite32(pos.X) || !finite32(pos.Y) || !finiteVec3(s.Center) || !finite32(s.Radius) || s.Radius <= 0 {
		return false
	}
	dx := float64(pos.X) - float64(s.Center.X)
	dy := float64(pos.Y) - float64(s.Center.Y)
	return math.Hypot(dx, dy) <= float64(s.Radius)
}

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func finiteVec3(v Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

// Zone defines a 2D or 3D spatial region that activates Bus and/or drives an auxiliary reverb send
// while the listener is inside Shape.
type Zone struct {
	// Name optionally identifies the zone for debugging.
	Name string
	// Shape tests whether the listener position is inside the zone.
	Shape ZoneShape
	// Bus is the mixer bus (group) activated while the listener is inside the zone.
	Bus string
	// ReverbSend is the target auxiliary reverb send level in [0, 1] while inside the zone.
	ReverbSend float32
	// SendBus names the auxiliary send bus on a SoftwareMixer; empty defaults to DefaultReverbSendBus ("reverb").
	SendBus string
	// Fade is the crossfade duration when entering or leaving the zone; <= 0 switches immediately.
	Fade time.Duration
	// Priority resolves overlapping zones: higher Priority wins, ties broken by registration order.
	Priority int
	// Absorption is the average wall absorption coefficient in [0, 1] used when computing
	// shoebox early-reflection taps for this zone (<= 0 defaults to DefaultEarlyReflectionAbsorption).
	Absorption float32
	// EarlyReflectionGain is the target wet early-reflection mix level in [0, 1] while the listener
	// is inside this zone (<= 0 disables automatic zone early reflections unless configured on AcousticEngine).
	EarlyReflectionGain float32
}

func (z Zone) effectiveSendBus() string {
	if z.SendBus != "" {
		return z.SendBus
	}
	return DefaultReverbSendBus
}

func sanitizeZone(z Zone) Zone {
	z.ReverbSend = sanitizeDuckAmount(z.ReverbSend)
	z.Fade = sanitizeDuration(z.Fade)
	z.Absorption = sanitizeDuckAmount(z.Absorption)
	z.EarlyReflectionGain = sanitizeDuckAmount(z.EarlyReflectionGain)
	return z
}

// ZoneRouter evaluates a list of spatial Zones against the listener's 2D or 3D position and
// smoothly crossfades bus gains and auxiliary reverb send levels over each zone's Fade duration.
//
// Exactly one bus is at full weight at a time: the active zone's Bus inside a zone, and the default bus outside every zone. Every other tracked bus fades to weight 0, so a zone's Bus is silent wherever the listener is outside every zone unless it is also the default bus. To keep the bus sounds play on audible (dry) outside every zone while zones on it add reverb sends, make that bus the default bus; it then stays at weight 1 inside and outside the zones and only the sends fade.
//
// Stepping is deterministic on fixed dt and safe against NaN positions or non-positive durations.
type ZoneRouter struct {
	defaultBus     string
	zones          []Zone
	activeIdx      int
	transitionFade time.Duration
	busWeights     map[string]float32
	sendLevels     map[string]float32
	sendDeltas     map[string]float32
}

// NewZoneRouter creates a ZoneRouter with defaultBus active outside all zones and the given zones. defaultBus starts at weight 1 (the listener starts outside every zone), even when a zone uses the same bus; an empty defaultBus leaves every zone bus silent outside the zones.
func NewZoneRouter(defaultBus string, zones ...Zone) *ZoneRouter {
	r := &ZoneRouter{
		defaultBus: defaultBus,
		activeIdx:  -1,
		busWeights: map[string]float32{},
		sendLevels: map[string]float32{},
		sendDeltas: map[string]float32{},
	}
	r.SetZones(zones...)
	return r
}

// DefaultBus returns the bus active when the listener is outside every zone.
func (r *ZoneRouter) DefaultBus() string {
	if r == nil {
		return ""
	}
	return r.defaultBus
}

// SetDefaultBus changes the bus active outside every zone.
func (r *ZoneRouter) SetDefaultBus(bus string) {
	if r == nil {
		return
	}
	prev := r.defaultBus
	r.defaultBus = bus
	if r.busWeights == nil {
		r.busWeights = map[string]float32{}
	}
	if prev != "" && prev != bus {
		if _, ok := r.busWeights[prev]; !ok {
			r.busWeights[prev] = 0
		}
	}
	if bus != "" {
		if _, ok := r.busWeights[bus]; !ok {
			if r.activeIdx < 0 {
				r.busWeights[bus] = 1
			} else {
				r.busWeights[bus] = 0
			}
		}
	}
}

// Zones returns a copy of the router's configured zones.
func (r *ZoneRouter) Zones() []Zone {
	if r == nil || len(r.zones) == 0 {
		return nil
	}
	return slices.Clone(r.zones)
}

// SetZones replaces all configured zones and initializes bus/send maps while preserving current weights for matching buses.
func (r *ZoneRouter) SetZones(zones ...Zone) {
	if r == nil {
		return
	}
	if r.busWeights == nil {
		r.busWeights = map[string]float32{}
	}
	if r.sendLevels == nil {
		r.sendLevels = map[string]float32{}
	}
	// Track the default bus before the zone buses: the listener starts outside every zone, so a default bus that a zone also uses must start at 1, not at a zone bus's 0.
	if r.defaultBus != "" {
		if _, ok := r.busWeights[r.defaultBus]; !ok {
			r.busWeights[r.defaultBus] = 1
		}
	}
	r.zones = r.zones[:0]
	for _, z := range zones {
		sz := sanitizeZone(z)
		r.zones = append(r.zones, sz)
		if sz.Bus != "" {
			if _, ok := r.busWeights[sz.Bus]; !ok {
				r.busWeights[sz.Bus] = 0
			}
		}
		if sz.ReverbSend > 0 {
			sb := sz.effectiveSendBus()
			if _, ok := r.sendLevels[sb]; !ok {
				r.sendLevels[sb] = 0
			}
		}
	}
	r.activeIdx = -1
	r.transitionFade = 0
	clear(r.sendDeltas)
}

// AddZone appends z to the router.
func (r *ZoneRouter) AddZone(z Zone) {
	if r == nil {
		return
	}
	sz := sanitizeZone(z)
	r.zones = append(r.zones, sz)
	if r.busWeights == nil {
		r.busWeights = map[string]float32{}
	}
	if r.sendLevels == nil {
		r.sendLevels = map[string]float32{}
	}
	if sz.Bus != "" {
		if _, ok := r.busWeights[sz.Bus]; !ok {
			r.busWeights[sz.Bus] = 0
		}
	}
	if sz.ReverbSend > 0 {
		sb := sz.effectiveSendBus()
		if _, ok := r.sendLevels[sb]; !ok {
			r.sendLevels[sb] = 0
		}
	}
}

// ActiveBus returns the target bus for the listener's current zone, or DefaultBus when outside all zones.
func (r *ZoneRouter) ActiveBus() string {
	if r == nil {
		return ""
	}
	if r.activeIdx >= 0 && r.activeIdx < len(r.zones) && r.zones[r.activeIdx].Bus != "" {
		return r.zones[r.activeIdx].Bus
	}
	return r.defaultBus
}

// ActiveZone returns the highest-priority zone currently containing the listener, if any.
func (r *ZoneRouter) ActiveZone() (Zone, bool) {
	if r == nil || r.activeIdx < 0 || r.activeIdx >= len(r.zones) {
		return Zone{}, false
	}
	return r.zones[r.activeIdx], true
}

// ZoneAt3D returns the highest-priority zone containing the 3D position pos without mutating router state.
func (r *ZoneRouter) ZoneAt3D(pos Vec3) (Zone, bool) {
	if r == nil || !finiteVec3(pos) {
		return Zone{}, false
	}
	best := -1
	for i, z := range r.zones {
		if z.Shape == nil || !z.Shape.Contains3D(pos) {
			continue
		}
		if best < 0 || z.Priority > r.zones[best].Priority {
			best = i
		}
	}
	if best < 0 {
		return Zone{}, false
	}
	return r.zones[best], true
}

// BusWeight returns the current smoothed crossfade weight in [0, 1] for bus.
func (r *ZoneRouter) BusWeight(bus string) float32 {
	if r == nil || bus == "" {
		return 0
	}
	if w, ok := r.busWeights[bus]; ok {
		return w
	}
	if bus == r.defaultBus && r.activeIdx < 0 {
		return 1
	}
	return 0
}

// SendAmount returns the current smoothed auxiliary send amount in [0, 1] for sendBus
// (empty string queries DefaultReverbSendBus, "reverb").
func (r *ZoneRouter) SendAmount(sendBus string) float32 {
	if r == nil {
		return 0
	}
	if sendBus == "" {
		sendBus = DefaultReverbSendBus
	}
	return r.sendLevels[sendBus]
}

// Step2D checks all zones against the 2D listener position pos and advances bus and reverb-send
// crossfades by dt.
func (r *ZoneRouter) Step2D(pos math2d.Vec2, dt time.Duration) {
	if r == nil {
		return
	}
	best := -1
	for i, z := range r.zones {
		if z.Shape == nil || !z.Shape.Contains2D(pos) {
			continue
		}
		if best < 0 || z.Priority > r.zones[best].Priority {
			best = i
		}
	}
	r.stepTo(best, dt)
}

// Step3D checks all zones against the 3D listener position pos and advances bus and reverb-send
// crossfades by dt.
func (r *ZoneRouter) Step3D(pos Vec3, dt time.Duration) {
	if r == nil {
		return
	}
	best := -1
	for i, z := range r.zones {
		if z.Shape == nil || !z.Shape.Contains3D(pos) {
			continue
		}
		if best < 0 || z.Priority > r.zones[best].Priority {
			best = i
		}
	}
	r.stepTo(best, dt)
}

func (r *ZoneRouter) stepTo(nextIdx int, dt time.Duration) {
	if r.busWeights == nil {
		r.busWeights = map[string]float32{}
	}
	if r.sendLevels == nil {
		r.sendLevels = map[string]float32{}
	}
	if r.sendDeltas == nil {
		r.sendDeltas = map[string]float32{}
	}
	transitioned := nextIdx != r.activeIdx
	if transitioned {
		var fade time.Duration
		if nextIdx >= 0 {
			fade = r.zones[nextIdx].Fade
		} else if r.activeIdx >= 0 && r.activeIdx < len(r.zones) {
			fade = r.zones[r.activeIdx].Fade
		}
		r.activeIdx = nextIdx
		r.transitionFade = fade
	}

	targetBus := r.ActiveBus()
	if targetBus != "" {
		if _, ok := r.busWeights[targetBus]; !ok {
			r.busWeights[targetBus] = 0
		}
	}
	var targetSendBus string
	var targetSendAmt float32
	if r.activeIdx >= 0 && r.activeIdx < len(r.zones) {
		z := r.zones[r.activeIdx]
		if z.ReverbSend > 0 {
			targetSendBus = z.effectiveSendBus()
			targetSendAmt = z.ReverbSend
			if _, ok := r.sendLevels[targetSendBus]; !ok {
				r.sendLevels[targetSendBus] = 0
			}
		}
	}
	if transitioned {
		clear(r.sendDeltas)
		for sb, cur := range r.sendLevels {
			var target float32
			if sb == targetSendBus {
				target = targetSendAmt
			}
			delta := target - cur
			if delta < 0 {
				delta = -delta
			}
			r.sendDeltas[sb] = delta
		}
	}

	var step float32
	immediate := r.transitionFade <= 0
	if !immediate && dt > 0 {
		step = float32(float64(dt) / float64(r.transitionFade))
		if step >= 1 || math.IsNaN(float64(step)) || math.IsInf(float64(step), 0) {
			immediate = true
		}
	}

	for bus, cur := range r.busWeights {
		var target float32
		if bus == targetBus {
			target = 1
		}
		r.busWeights[bus] = moveToward(cur, target, step, immediate)
	}
	for sb, cur := range r.sendLevels {
		var target float32
		if sb == targetSendBus {
			target = targetSendAmt
		}
		sendStep := step
		if !immediate && dt > 0 {
			if delta := r.sendDeltas[sb]; delta > 0 {
				sendStep = step * delta
			} else if target > 0 && sb == targetSendBus {
				sendStep = step * target
			} else if cur > 0 {
				sendStep = step * cur
			}
		}
		r.sendLevels[sb] = moveToward(cur, target, sendStep, immediate)
	}
}

func moveToward(cur, target, step float32, immediate bool) float32 {
	if immediate {
		return target
	}
	if step <= 0 {
		return cur
	}
	if cur < target {
		v := cur + step
		if v >= target {
			return target
		}
		return v
	}
	if cur > target {
		v := cur - step
		if v <= target {
			return target
		}
		return v
	}
	return cur
}

// ApplyMixer writes every tracked zone bus's current crossfade weight to m as a transient zone gain
// multiplier (without modifying persisted core.Storage volumes) and updates m's auxiliary reverb
// sends for tracked zone buses (or mixer-wide fallback reverb sends when zones configure no bus names).
func (r *ZoneRouter) ApplyMixer(m *Mixer) {
	if r == nil || m == nil {
		return
	}
	changed := false
	for bus, w := range r.busWeights {
		if m.setBusZoneGainQuiet(bus, w) {
			changed = true
		}
	}
	if changed {
		m.apply()
	}
	r.ApplyMixerSends(m)
}

// ApplyMixerSends writes every tracked zone's current auxiliary reverb send levels onto m for each
// bus in sourceBuses. When sourceBuses is empty, applies sends to DefaultBus and every zone's Bus
// (or as fallback zone reverb sends on m when no zone names a bus).
func (r *ZoneRouter) ApplyMixerSends(m *Mixer, sourceBuses ...string) {
	if r == nil || m == nil {
		return
	}
	if len(sourceBuses) == 0 && len(r.busWeights) == 0 {
		m.setZoneDefaultSends(r.sendLevels)
		return
	}
	buses := sourceBuses
	if len(buses) == 0 {
		seen := make(map[string]struct{}, len(r.busWeights))
		for bus := range r.busWeights {
			if bus == "" {
				continue
			}
			if _, ok := seen[bus]; !ok {
				seen[bus] = struct{}{}
				buses = append(buses, bus)
			}
		}
		slices.Sort(buses)
	}
	for _, srcBus := range buses {
		if srcBus == "" {
			continue
		}
		for sendBus, amt := range r.sendLevels {
			if sendBus == srcBus {
				continue
			}
			m.SetBusSend(srcBus, sendBus, amt)
		}
	}
}

// ApplySoftware writes every tracked zone's current auxiliary reverb send levels onto sw for each
// bus in sourceBuses. When sourceBuses is empty, applies sends to DefaultBus and every zone's Bus.
func (r *ZoneRouter) ApplySoftware(sw *SoftwareMixer, sourceBuses ...string) {
	if r == nil || sw == nil {
		return
	}
	buses := sourceBuses
	if len(buses) == 0 {
		seen := make(map[string]struct{}, len(r.busWeights))
		for bus := range r.busWeights {
			if bus == "" {
				continue
			}
			if _, ok := seen[bus]; !ok {
				seen[bus] = struct{}{}
				buses = append(buses, bus)
			}
		}
		slices.Sort(buses)
	}
	for _, srcBus := range buses {
		for sendBus, amt := range r.sendLevels {
			if sendBus == srcBus {
				continue
			}
			sw.SetBusSend(srcBus, sendBus, amt)
		}
	}
}

// SetBusZoneGain sets a transient gain multiplier in [0, 1] for group (used by sound zones)
// without writing to core.Storage. NaN resets to 1.
func (m *Mixer) SetBusZoneGain(group string, gain float32) {
	if m == nil || group == "" {
		return
	}
	if m.setBusZoneGainQuiet(group, gain) {
		m.apply()
	}
}

func (m *Mixer) setBusZoneGainQuiet(group string, gain float32) bool {
	if group == "" {
		return false
	}
	if gain != gain {
		gain = 1
	}
	gain = min(max(gain, 0), 1)
	if m.zoneGains == nil {
		m.zoneGains = map[string]float32{}
	}
	if cur, ok := m.zoneGains[group]; ok && cur == gain {
		return false
	}
	m.zoneGains[group] = gain
	return true
}

// ClearBusZoneGains removes all transient sound-zone bus gain multipliers on m.
func (m *Mixer) ClearBusZoneGains() {
	if m == nil || len(m.zoneGains) == 0 {
		return
	}
	clear(m.zoneGains)
	m.apply()
}

func (m *Mixer) busZoneGain(group string) float32 {
	if m == nil || len(m.zoneGains) == 0 {
		return 1
	}
	if g, ok := m.zoneGains[group]; ok {
		return g
	}
	return 1
}

// SetZones installs a ZoneRouter on m with defaultBus and zones, applies its initial bus weights,
// and returns the router.
func (m *Mixer) SetZones(defaultBus string, zones ...Zone) *ZoneRouter {
	if m == nil {
		return nil
	}
	prev := m.zoneRouter
	r := NewZoneRouter(defaultBus, zones...)
	m.zoneRouter = r
	if m.acoustics != nil && (m.acoustics.zoneRouter == nil || m.acoustics.zoneRouter == prev) && len(m.acoustics.zones) == 0 {
		m.acoustics.SetZoneRouter(r)
	}
	m.ClearBusZoneGains()
	r.ApplyMixer(m)
	return r
}

// Zones returns the ZoneRouter installed on m by SetZones, or nil if none is installed.
func (m *Mixer) Zones() *ZoneRouter {
	if m == nil {
		return nil
	}
	return m.zoneRouter
}

// StepZones2D updates m's ZoneRouter against the 2D listener position pos over dt, applies the
// resulting bus crossfade weights to m, and returns the active bus name.
func (m *Mixer) StepZones2D(pos math2d.Vec2, dt time.Duration) string {
	if m == nil || m.zoneRouter == nil {
		return ""
	}
	m.zoneRouter.Step2D(pos, dt)
	m.zoneRouter.ApplyMixer(m)
	return m.zoneRouter.ActiveBus()
}

// StepZones3D updates m's ZoneRouter against the 3D listener position pos over dt, applies the
// resulting bus crossfade weights to m, and returns the active bus name.
func (m *Mixer) StepZones3D(pos Vec3, dt time.Duration) string {
	if m == nil || m.zoneRouter == nil {
		return ""
	}
	m.zoneRouter.Step3D(pos, dt)
	m.zoneRouter.ApplyMixer(m)
	return m.zoneRouter.ActiveBus()
}
