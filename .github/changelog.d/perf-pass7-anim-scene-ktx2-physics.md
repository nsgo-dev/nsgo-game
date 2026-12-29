### Changed

- `pkg/anim3d`: accelerate steady-state `Player` animation sampling via shared-timeline keyframe caching, steady-state rest-copy elision, near-coincident Newton-step `fastSlerp`, inline identity matrix checks, fast finite/unit transform sanitization, and DFS subtree-scoped FK updates in `ModifierStack` (`LookAt`, `TwoBoneIK`, `ChainIK`, `FootPlacement`).
- `pkg/scene3d`: accelerate `BVH.QueryFrustum` with bit-scanned active-plane classification and a tight inside-subtree drain loop.
- `pkg/sceneformat`: precompute camera view bounds once per `BuiltScene.Update`, reuse scratch camera/view buffers for zero-allocation `on_screen` updates, and add an axis-aligned transform fast path to `ScreenNotifier.worldRect`.
- `pkg/ktx2`: speed up ETC1S-to-BC7 transcoding with exact endpoint-selector pruning and unrolled 4-weight distance evaluation in `writeETC1SBlockToBC7`.
- `pkg/particles`: accelerate 3D particle simulation via inline multi-stop `fastFloatCurve` evaluation, scalar-register AABB accumulation, and fast finiteness checks in `stepFastRange`.
- `pkg/world3d`: accelerate `FoliageField` culling with compact 16-byte position/radius records and active-plane frustum masks, speed up `TerrainLOD.Update` with squared distance thresholds, cached local bounds, and branchless frustum culling, and parallelize and tighten `GenerateAutoSplatMap`.
- `pkg/physics3d`: speed up broadphase proxy syncing and pair queries via pointer-based `shapesEqual`, cached tight AABBs, redundant shape-clone avoidance, and scalar-register fixed-stack traversal, and accelerate XPBD cloth self-contact hashing with precomputed axis hash terms, Fibonacci indexing, and inline distance rejection.
