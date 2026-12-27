# Agent Note: pictures of glTF models can stay packed until their upload

Status: implemented

## Problem

`scenemodel.Assets` decoded every picture of a glTF model during `Build` and kept it, and so did the `Built` scene. The pixels are needed once, for the upload to the GPU. In an app with 93 pictures they took about 350 MB for the life of the scene and added to the peak of the loading.

## Decision

`render3d.EncodedImage` is an `image.Image` that holds the encoded file. The conversions to a `PixelBuffer`, which every upload and export goes through, decode it and keep nothing. `At` decodes once and keeps the pixels, so code that reads single pixels, such as the light baker, works unchanged at the memory it needs today.

`Assets.KeepImagesPacked` puts this type into `Texture.Image`. It is a choice of the caller: existing code may assert the type of `Texture.Image`, and a damaged picture is then reported by `NewRenderer` instead of `Build`.

`NewRenderer` starts `unpackAhead`, which decodes the pictures in the order of their upload and holds at most three. A picture that no worker has started when the renderer asks for it is decoded by the renderer itself. Waiting for it could last forever, because all three slots may hold pictures that are uploaded later.

## Alternatives considered

### Set `Texture.Image` to nil after the upload

A second renderer of the same scene, an export and a restored device would find no picture.

### Load through `render3d.Uploader`

It streams objects added to a running scene over several frames. The first load of a scene would show objects without textures for a while, or every caller would have to wait for the queue.

## Consequences

- A scene that is built again decodes its pictures again.
- Decoding moves from `Build` to `NewRenderer`, which usually runs on the goroutine of the view. The look-ahead makes up for it with three workers.
- Textures of material files are still decoded by `Assets`.
