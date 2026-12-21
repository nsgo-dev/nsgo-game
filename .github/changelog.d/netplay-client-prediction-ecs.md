### Changed

- `pkg/online/netplay`: bump `ReplicationVersion` to 4 so full, delta, and split-full snapshots atomically echo per-peer `LastProcessedInputSeq` alongside entity state (#4409).
- `pkg/online/netplay/wire`: update `ReplicationMessage` to version 4 with `last_input_seq` on `SnapshotFull`, `SnapshotDelta`, and `SnapshotFullPart` and regenerate Go and TypeScript codecs (#4409).

### Added

- `pkg/online/netplay`: add `ServerWorld.SetPeerInputSeq`/`PeerInputSeq`, `ClientWorld.PredictInput`/`LastProcessedInputSeq`/`ClearPrediction`/`TickRate`, visual reconciliation smoothing (`ReconciliationConfig`, `PredictedRenderState`, `PredictionErrorOffset`, `StepPredictionSmoothing`), `InterpolateHermite`, and bounded extrapolation with smooth convergence (`InterpolationConfig`) (#4409).
- `pkg/online/netplay/worldsync`: add 2D/3D server-authoritative ECS prediction (`PredictInput`, `SmoothPredicted`, `WithSmoothOps`, `PredictedRenderState`, `StepPredictionSmoothing`, `WorldReplicator.SetPeerInputSeq`), `InterpolateHermite`/`WithHermite`/`WithExtrapolate`, and bounded extrapolation with smooth convergence on `WorldMirror` (#4409).
