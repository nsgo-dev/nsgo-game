### Added

- `game/cutscene`: animation tracks key a 3D camera's `camera.fov`, `camera.orthoHeight`, `camera.near` and `camera.far`, written to both the scene's `ObjectDoc.Camera` and the built `scenemodel.Camera.Doc` so the scene's current camera, `useCamera` and `SceneCamera` show the keyed lens; values blend with clip weights (as offsets on `blend: add` clips), restore on `Seek` and after `hold: false` clips, clamp bezier overshoot, and `NewTimelinePlayer` refuses a property the camera's projection lacks or a key out of range (#3245).
