---
title: 3D Scenes
description: Import a model, light it and draw it, from Go or from a YAML scene.
group: 3D & Real-Time
order: 93
---

Describe a 3D scene in YAML, with built-in shapes and models exported as glTF:

```yaml
version: 2
name: Courtyard
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: crate
        x: -1
        "y": 0.5
        rotY: 0.4
        model: models/crate.glb
```

Then build it into a tree of nodes:

```go
assets := scenemodel.NewAssets(os.DirFS(projectRoot))
doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
if err != nil {
	return err
}
world := scene3d.NewScene()
built, err := scenemodel.Build(doc, world.Root(), assets)
```

Axes follow glTF: +Y is up, and one unit is one meter.

## Choose where to start

| You want | Start with |
| --- | --- |
| A level people and agents can edit as text | [scenemodel](scenemodel.md), opened in the [editor](editor.md) |
| Models made in Blender | [3D Models from Blender](3d-models-blender.md) |
| Full control of what is drawn, from Go | [scene3d](scene3d.md) and [render3d](render3d.md) |
| Pictures or videos with no window | Headless rendering in [scenemodel](scenemodel.md) |

The loop, input, sound and menus are the same as in a 2D game. The [Lantern 3D](../../../examples/lantern3d/) example switches between a 2D and a 3D scene.

## Read next

| Guide | What it covers |
| --- | --- |
| [3D Models from Blender](3d-models-blender.md) | Export static, skinned and animated models from Blender as glTF. |
| [3D Math Conventions](math3d.md) | Coordinate conventions, vectors, rotations, matrices and rays. |
| [scene3d](scene3d.md) | Nodes, cameras, orbit and first-person controls, culling and picking. |
| [render3d](render3d.md) | Draw PBR meshes with lights, shadows, sky, fog, particles and post-processing. |
| [scenemodel](scenemodel.md) | Load a whole 3D scene from YAML and draw it on the GPU, headless or to glTF. |
| [world3d](world3d.md) | Terrain, grid maps, foliage and CSG solids. |
| [voxel](voxel.md) | Chunked voxel worlds with meshing, light and collision. |
