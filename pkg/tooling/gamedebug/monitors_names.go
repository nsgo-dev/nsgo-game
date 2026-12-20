package gamedebug

// MonitorSeries is the sampled history of one named runtime monitor.
type MonitorSeries struct {
	Name    string
	Unit    string
	Latest  float64
	Samples []float64
}

// Stable monitor names registered by the built-in Monitor* helpers.
// Playtests, benchmarks, and MCP agents can rely on these names across builds.
const (
	// MonitorNameEntitiesAlive counts live entities in an entities.World.
	MonitorNameEntitiesAlive = "entities/alive"

	// MonitorNameParticlesActive counts live particles across monitored particles.Emitter values.
	MonitorNameParticlesActive = "particles/active"
	// MonitorNameParticlesEmitters counts non-nil particles.Emitter values returned by the emitter callback.
	MonitorNameParticlesEmitters = "particles/emitters"

	// MonitorNamePhysicsBodies counts bodies in a 2D physics.World.
	MonitorNamePhysicsBodies = "physics/bodies"
	// MonitorNamePhysicsTriggers counts triggers in a 2D physics.World.
	MonitorNamePhysicsTriggers = "physics/triggers"

	// MonitorNamePhysicsRigidBodies counts bodies in a 2D physics.RigidWorld.
	MonitorNamePhysicsRigidBodies = "physics/rigid_bodies"
	// MonitorNamePhysicsRigidAwake counts awake bodies in a 2D physics.RigidWorld.
	MonitorNamePhysicsRigidAwake = "physics/rigid_awake"
	// MonitorNamePhysicsJoints counts joints in a 2D physics.RigidWorld.
	MonitorNamePhysicsJoints = "physics/joints"

	// MonitorNamePhysics3DBodies counts bodies in a 3D physics3d.World.
	MonitorNamePhysics3DBodies = "physics3d/bodies"
	// MonitorNamePhysics3DAwake counts awake dynamic bodies in a 3D physics3d.World.
	MonitorNamePhysics3DAwake = "physics3d/awake"

	// MonitorNameNetBytesSent counts cumulative replicated snapshot bytes sent by netplay.ServerWorld.
	MonitorNameNetBytesSent = "net/bytes_sent"
	// MonitorNameNetBytesPerTick measures average replicated bytes per tick from netplay.ServerWorld.
	MonitorNameNetBytesPerTick = "net/bytes_per_tick"
	// MonitorNameNetPacketsSent counts cumulative replicated packets sent by netplay.ServerWorld.
	MonitorNameNetPacketsSent = "net/packets_sent"
	// MonitorNameNetSnapshotsSent counts cumulative snapshots sent by netplay.ServerWorld.
	MonitorNameNetSnapshotsSent = "net/snapshots_sent"
	// MonitorNameNetSnapshotsDeferred counts snapshots deferred due to peer bandwidth budgets.
	MonitorNameNetSnapshotsDeferred = "net/snapshots_deferred"

	// MonitorNameNetBytesOut measures aggregate outbound transport throughput in bytes/s from netdebug.NetMonitor.
	MonitorNameNetBytesOut = "net/bytes_out"
	// MonitorNameNetBytesIn measures aggregate inbound transport throughput in bytes/s from netdebug.NetMonitor.
	MonitorNameNetBytesIn = "net/bytes_in"
	// MonitorNameNetPacketsOut measures aggregate outbound transport throughput in packets/s from netdebug.NetMonitor.
	MonitorNameNetPacketsOut = "net/packets_out"
	// MonitorNameNetPacketsIn measures aggregate inbound transport throughput in packets/s from netdebug.NetMonitor.
	MonitorNameNetPacketsIn = "net/packets_in"

	// MonitorNameNetRollbacks counts cumulative rollbacks from netplay.RollbackSession.
	MonitorNameNetRollbacks = "net/rollbacks"
	// MonitorNameNetRollbackDepth tracks the maximum rollback depth in frames from netplay.RollbackSession.
	MonitorNameNetRollbackDepth = "net/rollback_depth"
	// MonitorNameNetMispredictions counts cumulative input mispredictions from netplay.RollbackSession.
	MonitorNameNetMispredictions = "net/mispredictions"
	// MonitorNameNetDesyncs counts cumulative checksum desyncs from netplay.RollbackSession.
	MonitorNameNetDesyncs = "net/desyncs"
)
