package particles

// ParticleEventKind identifies what happened to a particle.
type ParticleEventKind uint8

const (
	// ParticleEventDeath fires when a particle's lifetime ends or a CollideKill impact removes it.
	ParticleEventDeath ParticleEventKind = iota
	// ParticleEventCollision fires when a particle enters contact with a Collider.
	ParticleEventCollision
)

// String returns the kind's name: "death" or "collision".
func (k ParticleEventKind) String() string {
	switch k {
	case ParticleEventCollision:
		return "collision"
	default:
		return "death"
	}
}

// ParticleEvent describes one death or collision reported by an Emitter.
type ParticleEvent struct {
	// Kind is what happened to the particle.
	Kind ParticleEventKind
	// X and Y are the event position in world coordinates.
	X, Y float32
	// VX and VY are the particle's world velocity at the event, in points per second.
	VX, VY float32
}

// EffectEventKind identifies the particle event an Effect reports.
type EffectEventKind = ParticleEventKind

// The particle event kinds an Effect reports.
const (
	// EventDeath reports a particle whose lifetime ended or that a CollideKill impact removed.
	EventDeath = ParticleEventDeath
	// EventCollision reports a particle that entered contact with a collider.
	EventCollision = ParticleEventCollision
)

// Event is one particle event an effect's 2D emitters report through [EffectPlayer.OnEvent]; 3D emitters report none.
type Event struct {
	// Kind is what happened to the particle.
	Kind EffectEventKind
	// Emitter is the index of the 2D effect emitter that reported it, in Emitters order.
	Emitter int
	// X and Y are the event position in world coordinates.
	X, Y float32
	// VX and VY are the particle's world velocity at the event, in points per second.
	VX, VY float32
}

// EffectEvents configures which particle events an effect emitter reports and how many per second.
type EffectEvents struct {
	// Death reports particle deaths.
	Death bool
	// Collision reports particles entering contact with a collider.
	Collision bool
	// MaxPerSecond caps the events this emitter reports per second; zero reports every event.
	MaxPerSecond int
}

// reports reports whether the options opt in to kind.
func (o EffectEvents) reports(kind EffectEventKind) bool {
	switch kind {
	case EventDeath:
		return o.Death
	case EventCollision:
		return o.Collision
	}
	return false
}
