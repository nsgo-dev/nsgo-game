---
title: 3D Scenes from nsgo-cycles
description: Convert nsgo-cycles scenes into models and scene files, and bake their lightmaps with its path tracer.
group: 3D & Real-Time
order: 94
---

[nsgo-cycles](https://github.com/oneo-dev/nsgo-cycles) is a pure-Go 3D modeler and Cycles-style path tracer that AI agents drive over MCP. Its scenes are YAML files, Z up, with Principled BSDF materials. `github.com/nsgo-dev/game/pkg/tooling/cycles3d` converts one at build time into files NSGo Game already loads, and can bake lightmaps for it with the nsgo-cycles path tracer, so a game ships no nsgo-cycles code.

The converter is a module of its own, kept out of the root module and `go.work`: nsgo-cycles is not published yet, so only projects that import the converter fetch it. Until it is, set `GOPRIVATE=github.com/oneo-dev/*` on a machine with access to its repository.

## Convert a scene

Run the command from the project root:

```sh
go run github.com/nsgo-dev/game/pkg/tooling/cycles3d/cmd/cyclesimport -dir assets/room -bake -size 1024 -samples 256 -denoise art/room.yaml
```

| File | Holds |
| --- | --- |
| `assets/room/room.glb` | Every visible mesh and curve object as a root node named after it, with its modifiers evaluated at render settings, converted to Y up, with materials and embedded textures |
| `assets/room/room.scene.yaml` | A version 4 [scene file](3d-scenes.md): one object per mesh object (`model` and `modelNode`), light and camera, and the world as sky and ambient light |
| `assets/room/room.lightmaps.yaml`, `room.<object>.lightmap.png` | With `-bake`: one lightmap per mesh object and the [sidecar](formats.md#baked-lightmap-sidecars) that binds it |
| `assets/room/room.uv2.bin` | With `-bake`: the lightmap UVs of objects whose only UV map is the one textures read |

From Go, `cycles3d.ReadFile` and `cycles3d.Convert` return the same files in `Result.Files`, and `Result.WriteDir` writes them. The scene file then loads like any other:

```go
doc, err := sceneformat.Parse(data)
built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(".")))
```

Run the converter again whenever the source scene changes; it writes the same bytes for the same scene and options.

## What carries over

| nsgo-cycles | NSGo Game |
| --- | --- |
| Mesh and curve objects | GLB meshes drawn by scene objects placed at their world transform |
| Principled BSDF materials | glTF metallic-roughness materials, as nsgo-cycles' glTF export maps them |
| Point and spot lights, power `P` in watts | `point` and `spot` lights of intensity `P / 4π`, cones from spot size and blend |
| Sun, strength in W/m² | A `directional` light of that intensity |
| Area lights, power `P` | `area` lights of intensity `P / π`; a disk becomes a square of its area |
| Cameras | Focal length, sensor width fitted horizontally and clip range; the render camera is current |
| World color and strength | A color sky and ambient light of the same radiance |
| AgX or Standard view, exposure in stops | `agx` or `none` tone mapping, exposure `2^stops` |

These units give the rasterizer the radiance the path tracer computes for the same surface. The converter warns about what it leaves out: animation (it converts one frame, `-frame`), hierarchy (objects are placed at their world transforms, shear dropped), HDRI worlds, depth of field and hidden objects.

## Lightmaps

`-bake` traces, for each mesh object, diffuse light divided by its diffuse color, the factor a lightmap multiplies base color by. It needs a UV map without overlaps; the converter warns about texels that overlap and skips objects without one.

- **UV map**: an object's second UV map, which glTF stores as `TEXCOORD_1`, or its only one. `-uv` names the map instead; it must be the object's active map or the first other one.
- **Static lighting**: baked objects get `lightmap: {static: true}` and every light `bake: static`, so `scenemodel.Renderer` skips those lights on baked surfaces while still lighting dynamic objects with them.
- **Format**: RGBM PNG (`-format rgbm`, values up to `-rgbm-range`, 8 by default; brighter texels clip with a warning) or Radiance HDR (`-format hdr`).
- **Drawing**: render baked scenes through an HDR target and tone map pass (`RenderImageOptions.HDR`); the default path does not tone-map lightmapped parts yet ([#4014](https://github.com/nsgo-dev/nsgo-game/issues/4014)).

Each object gets its own lightmap file; `game bake lightmaps` can rebake the same scene with NSGo Game's own baker, which packs atlases instead.
