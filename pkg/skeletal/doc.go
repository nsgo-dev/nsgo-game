// Package skeletal is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package skeletal loads, saves and animates 2D skeletal rigs drawn through sprite.Batch.
//
// # Format decision
//
// Rigs use an open, versioned YAML format (.skel.yaml, version 1) that Load reads and Encode writes. Choosing an open schema over Spine's export avoids Spine's proprietary runtime license, matches NSGo's screen coordinates directly, and is simple to export from DragonBones, Blender or custom scripts. Like every file a game's author edits, a rig is plain text: one bone, slot, attachment or keyframe per line, so it can be edited by hand and reviewed as a diff. A version-1 rig written as JSON loads too when the JSON is also valid YAML: keys spelled exactly as the schema spells them (matching is case-sensitive) and no `\/` escape, which YAML does not have.
//
// Load is strict: it rejects unknown fields, duplicate keys, trailing documents, unsupported versions and non-finite numbers, as well as every structural error listed on Load.
//
// # Coordinates and units
//
// Coordinates match package sprite and core.Drawing: +X points right, +Y points down, and rotations are in radians, clockwise on the screen. Keyframe times and animation durations are written in seconds, at most MaxSeconds, and stored as time.Duration in Go.
//
// # Schema (version 1)
//
// A rig file is a YAML mapping with:
//
//   - version (int, required): must be 1.
//   - name (string, optional): rig name.
//   - bones (sequence): bone hierarchy in bind pose. Each bone has name (required, unique), optional parent (another bone's name), local offset x and y, local rotation in radians, local scaleX and scaleY (default 1), and optional length for tooling. Cycles and missing parents are rejected.
//   - slots (sequence): draw-ordered list, back to front. Each slot has name (required, unique), bone (required, an existing bone's name), optional attachment (default atlas frame name), alpha in [0, 1] (default 1), optional color ("#rrggbb" or "#rrggbbaa", default opaque white), and optional blend ("normal", "additive", "multiply", or "screen", default "normal").
//   - skins (mapping): maps skin name (default "default") to a mapping of slot name to an attachment {frame, x, y, rotation, scaleX, scaleY, originX, originY, mesh, clipping}. scaleX and scaleY default to 1. Slots missing from the active skin fall back to "default". An empty frame hides a rigid slot. mesh and clipping are mutually exclusive; clipping holds {endSlot, vertices, weights} defining a rigid or bone-weighted polygon mask that clips subsequent slots through endSlot.
//   - animations (mapping): maps animation name to {duration, loop, bones, slots, drawOrder, events}. duration is in seconds (derived from the last keyframe when omitted). Each bone timeline has optional translate [{time, x, y, curve, bezier}], rotate [{time, angle, curve, bezier}] and scale [{time, x, y, curve, bezier}], applied relative to bind pose (translate and rotate add; scale multiplies). Each slot timeline has optional attachment [{time, frame}], alpha [{time, value, curve, bezier}], color [{time, color, curve, bezier}], and deform [{time, offsets, curve, bezier}]. drawOrder holds step-interpolated [{time, offsets: [{slot, offset}]}] slot reorderings. curve is "linear" (default), "stepped", or "bezier" with bezier: [cx1, cy1, cx2, cy2] where cx1, cx2 lie in [0, 1]; bezier is rejected on other curves.
//   - constraints (sequence, optional): post-animation bone modifiers evaluated in declaration order after animation sampling and before skin matrix computation. Each entry has name (required, unique), kind ("two_bone_ik", "chain_ik", "aim", "transform", "path", or "spring"), optional mix in [0, 1] (default 1), and the matching configuration block (twoBoneIK, chainIK, aim, transform, path, or spring).
//
// # Canonical form
//
// Encode writes one canonical form: keys in schema order, skins, attachments, animations and timelines sorted by name in plain byte order (as sort.Strings sorts them), each bone, slot, attachment and keyframe as a one-line flow mapping, fields equal to their defaults left out, except that keyframes always write their time and values and animations their duration, and numbers in plain decimal notation, never with an exponent. Loading a canonical file and encoding it gives the same bytes back, and loading what Encode wrote gives the same rig. Comments and anchors are not kept.
//
// # Sample
//
//	version: 1
//	name: runner
//	bones:
//	  - {name: root}
//	  - {name: torso, parent: root, y: -18, length: 16}
//	  - {name: head, parent: torso, y: -16, length: 12}
//	slots:
//	  - {name: torso, bone: torso}
//	  - {name: head, bone: head}
//	skins:
//	  default:
//	    head: {frame: head, originX: 6, originY: 12}
//	    torso: {frame: torso, originX: 6, originY: 16}
//	animations:
//	  idle:
//	    duration: 1
//	    loop: true
//	    bones:
//	      torso:
//	        translate:
//	          - {time: 0, x: 0, y: 0, curve: bezier, bezier: [0.25, 0.1, 0.25, 1]}
//	          - {time: 0.5, x: 0, y: -2}
//	          - {time: 1, x: 0, y: 0}
package skeletal
