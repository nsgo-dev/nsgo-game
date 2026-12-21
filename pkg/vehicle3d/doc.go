// Package vehicle3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package vehicle3d simulates raycast and swept-shape (sphere or cylinder) vehicles on a physics3d.World: wheel colliders cast from the chassis, spring-damper suspension with optional anti-roll bars, per-surface friction and SurfaceResolver overrides, longitudinal and lateral tire friction (friction circle or slip-curve ellipse) with slip and skid telemetry, Ackermann and speed-sensitive steering, aerodynamic drag and downforce, optional axle/center differentials (open, limited-slip, locked), multi-gear transmissions with torque curves, ABS/TCS/ESC driver assists, and tracked (tank) or lean-stabilized two-wheel motorcycle controllers. It also tracks race checkpoints and laps on trigger bodies and records ghost replays of a lap as YAML.
//
// # Model
//
// A Vehicle is one dynamic physics3d.Body (the chassis, whose Pos is the center of mass) plus a list of wheels. Every fixed step, Vehicle.Step casts one ray, sphere, or steered cylinder per wheel from its anchor along the chassis' down axis, turns the compression (plus any paired anti-roll bar load transfer) into a suspension force, and applies tire impulses at the contact point before World.Step integrates the chassis. Wheels have no bodies of their own, so they cost one query each and expose ground collider pointers and slip/skid telemetry.
//
// Vehicles face -Z in local space, with +X to the right and +Y up, matching the conventions in the 3D models guide.
//
// # Files
//
// A car's tuning is a Config, written by people as versioned YAML (ParseConfig and EncodeConfig). A circuit's checkpoint gates and optional AI racing line are a Track, written as versioned YAML (ParseTrack and EncodeTrack / (*Track).Encode) and instantiated into a physics3d.World with (*Track).AddToWorld or NewRaceFromTrack. A lap's ghost is a Ghost, written by the game as versioned YAML (ParseGhost and EncodeGhost). All three refuse unknown fields, encode deterministically and round-trip without change.
//
// # Determinism
//
// Vehicle.Step uses no maps, wall clock or randomness and visits wheels in Config order, so the same Config, start pose and per-step Input on the same World produce bit-identical poses, lap times and ghosts across runs. Feeding Input from a replay.Player (through Controls.Read) reproduces a recorded drive.
package vehicle3d
