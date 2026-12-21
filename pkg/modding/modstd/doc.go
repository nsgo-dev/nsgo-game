// Package modstd is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package modstd provides opt-in standard [modding.ModModule] binders and matching
// [modding.HostCapability] definitions for 3D scenes, 3D physics, 3D animation graphs,
// custom materials, AI blackboards, and dynamic codec-registered ECS queries:
//
//   - "game/ecs" (ecs.read, ecs.write): query, alive, has, get, set, patch, remove, destroy, codecs
//   - "game/scene3d" (scene3d.read, scene3d.write, camera3d.control): spawn3d, node lookup, local/world TRS, visibility/layer toggles, BVH raycast/querySphere/queryAABB, camera lookAt/screenRay/worldToScreen
//   - "game/physics3d" (physics3d.query, physics3d.force): raycasts, body lookup, and impulse/force application
//   - "game/anim3d" (anim3d.write): animation graph float/bool parameters, triggers, and state travel
//   - "game/material" (material.write): typed parameter updates on render3d.CustomMaterial
//   - "game/ai" (ai.blackboard): typed reads and writes on ai.Blackboard (has, kind, keys, get, remove, set*)
//
// All standard module signatures are pre-registered with [modding.RegisterModule] during
// package initialization so hosts can attach any subset to [modding.ManagerOptions] or
// [modding.Surface] via [AttachOptions], [AttachSurface], or the per-module builders, and
// emit complete TypeScript declarations through [modding.WriteModAPIDTS] or [modding.WriteSDK]
// while keeping the built-in 2D "game" module unchanged.
package modstd
