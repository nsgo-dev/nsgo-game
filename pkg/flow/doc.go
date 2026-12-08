// Package flow holds gameplay flow primitives driven by a gameloop.Loop's fixed steps: game-clock timers, finite and hierarchical state machines, step sequences, strict YAML map events and a typed event bus. Branching dialogue lives in the dialogue package, which publishes its commands on a Bus.
//
// Nothing in flow reads the wall clock, spawns goroutines or keeps package-level state, so every piece pauses with the loop, stays deterministic under nsgotest and isolates cleanly per scene or world.
package flow
