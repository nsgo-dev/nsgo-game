# Agent Note: glTF textures decoded ahead of the build

Status: implemented

## Problem

A build decoded the image of each glTF texture when the first object needed it, one after the other. In a scene of six textured models that was two thirds of the processor time from opening the scene to the first ray, on one core.

## Decision

`BuildWith` and `BuildObject` collect the base color, metallic-roughness, normal, occlusion and emissive maps of the models they are about to build, as they already do with the models themselves, and decode the images with up to eight goroutines. Only pixels are made ahead. The textures are still created, named and shared when the objects are built, in the same order as before, so which of two models gives a shared image its name does not depend on timing, and an image that fails is decoded again where the error gets its object.

The pixels are keyed by the digest that lets models share a texture, so an image several models embed is decoded once. They belong to the builder and go with it.

Models that a material file covers, or whose import settings replace materials, are left out, since most of their images are not needed. So are assets with `KeepImagesPacked`, which decode nothing, and with `MaxTextureDimensionFor`, whose function belongs to the caller and may not be safe to call from several goroutines.

## Alternatives considered

### Filling the texture cache of `Assets` from the goroutines

It needs no second structure, but the first goroutine to finish would name the shared texture, and exports would differ from run to run.

### Decoding an image when its pixels are first read

It would also save the images nobody looks at, but `Texture.Image` is a public field that callers read and replace.

## Consequences

- Maps of glTF material extensions and of MToon are decoded during the build as before, unless one of the five maps uses the same image.
- With `MaxTextureDimension` up to eight images exist at full size at once, where there was one.
