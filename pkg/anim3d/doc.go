// Package anim3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package anim3d provides 3D skeletal animation playback for glTF 2.0 models, BVH motion-capture loading and humanoid/profile retargeting, state machines, 1D/2D blend spaces with foot-phase synchronization, layered bone-masked and additive blending, timed and ranged animation events, paired two-character animations, inverse kinematics solvers, and root motion extraction and warping for NSGo 3D games.
//
// All transforms, vectors, and quaternions follow package math3d's right-handed
// Y-up conventions (+X right, +Y up, -Z forward). Time advances in fixed
// time.Duration steps matching gameloop.Loop.Update.
package anim3d
