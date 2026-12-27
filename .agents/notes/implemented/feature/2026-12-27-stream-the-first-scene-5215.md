# Agent Note: the scene a renderer starts with can be uploaded over several frames

Status: implemented

## Problem

`NewRenderer` uploads its scene before it returns, and it runs on the engine goroutine, because the device can only be used there. For a scene of 130 to 190 textures that took 0.5 seconds of CPU time and up to 2 seconds in all, in which the interface stood still. `RendererOptions.Uploader` streams only what `Renderer.Add` brings later.

## Decision

`RendererOptions.SceneUploader` queues the initial scene on an uploader through the same path that `Add` uses. Decoding, the smaller copies of textures, packing and smoothing of meshes happen on its workers, and `Uploader.Step` writes a bounded part each frame.

- The initial scene is one handle, so its objects appear together. `Renderer.SceneReady` reports that, or the error of an upload that failed.
- `UploaderOptions.MaxDecodedBytes` pauses the workers while enough decoded data waits. A whole scene is queued at once, and without a limit it would be decoded far ahead of the uploads.
- Drawables with `Instances` now wait for their meshes and textures like all others. Before, one that shared a texture that was still being streamed got none.
- A texture that a caller binds at once, such as the picture of a point cloud, is uploaded right away also when it is being streamed. The stream then finds it done.

## Alternatives considered

### Use `RendererOptions.Uploader` for the initial scene too

A game that streams what it adds expects its first scene to be complete when `NewRenderer` returns. And a program that wants the first scene streamed may still want what it adds later, such as a changed screen, at once: with one uploader the old screen would be gone for some frames before the new one is there.

### Start with an empty scene and `Add` the real one

It works today, but the program has to take the `Built` apart, because its sky, lights and fog belong to the renderer and everything else must not be registered twice.

### Build the smaller textures on the workers and keep the rest

That removes 70 percent of the CPU time, but the renderer still waits for the decoded pictures.

## Consequences

- The caller has to keep a loading picture until `SceneReady` and to call `Step` every frame.
- A scene with terrain is uploaded at once as before, because the foliage of a terrain binds its meshes and materials immediately.
- `Built.DropUploadedData` must wait for `SceneReady`.
