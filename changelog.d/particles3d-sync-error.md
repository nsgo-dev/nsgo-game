### Fixed

- `game/scenemodel`: a failed upload of the emitters `Renderer.SetParticles3D` sets between `Prepare` and a draw call is no longer dropped: `CaptureFrame` returns it, otherwise the next `Prepare` or `PrepareScene` does, and the frame's other draw calls stop retrying it (#3563).
