### Added

- `pkg/online/netplay/lagcomp` and `pkg/online/netplay`: bounded server-side 2D and 3D lag-compensated hit queries (`Rewind`, `Raycast*`, `ShapeCast*`, `SphereCast3D`, `Overlap*`, and zero-allocation `*Into` / debug volume inspection methods) backed by a wraparound-safe fixed-size tick ring, wall-clock `MaxWindow` and per-peer `SetPeerRewindFromLink` RTT+interpolation bounds, plus `ClientWorld.RenderView`, `ClientWorld.InterpolationDelay`, `ServerWorld.PeerAckedTick`, and `ServerWorld.PeerLinkStats` (#3122).
