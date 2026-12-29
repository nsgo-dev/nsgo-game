### Changed

- `pkg/save`: replace the hand-rolled top-level JSON envelope scanner in `parseEnvelopeFast` with stdlib `encoding/json/v2` and `encoding/json/jsontext` single-pass zero-copy parsing, and stream `Store.encodePayload` directly into one buffer with `json.NewEncoder` to eliminate duplicate multi-megabyte payload copies.
- `pkg/physics3d`: reuse per-step scratch buffers and a zero-allocation `workpool.Runner` on `SoftWorld` (`Step` and `ComputeVertexNormals`), replace per-step `softContacts` maps with a reusable epoch-stamped flat spatial hash table and cached bilateral neighbor CSR, reuse query scratch slices on `CharacterController`, and replace `unsafe.Sizeof` in `static_contact_events_internal_test.go` with `reflect.TypeFor`.
- `pkg/pathfind3d`: pool reusable `TiledNavMeshQuery` scratch instances inside `TiledNavMesh.FindPathWithFilter`, `FindPathWithFilterAndOptions`, and `FindCorridorWithFilter` to eliminate intermediate pathfinding allocations.
- `pkg/sound`: register-cache stereo SVF low-pass filter state in `SoftwareVoice.process`, eliminate the redundant scratch copy in `SoftwareMixer.MixVoice`, and unroll the complex multiply-accumulate bin loop in `convolutionInstance.convolve` with bounds-check elimination.
- `pkg/tween`: reuse re-entrancy-safe batch scratch slices with mutation generation tracking in `Group.Update`, cache sorted track indices in `Timeline.applyAt`, and stack-buffer event collection in `Timeline.fireForwardEvents` / `fireCuesReverse`.
- `pkg/camera`: skip `noise1D` evaluations for zero-amplitude axes in `SampleImpulse`.
