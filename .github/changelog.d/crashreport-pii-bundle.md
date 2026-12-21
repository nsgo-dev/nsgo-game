### Added

- `online/liveops`, `online/liveops/crashreport`, `replay`: add built-in PII scrubbing (`crashreport.ScrubPII`, enabled by default on `CrashUploader`), release-safe log/environment/GPU collectors (`LogRing`, `CollectEnvironment`, `GPUAdapter`), rolling replay input tails (`ReplayTailRecorder`, `Recording.Tail`, `Recorder.Tail`), and scrubbed deterministic `.zip` bundle export (`liveops.ExportCrashBundle`, `crashreport.ExportBundle`) (#4421).
