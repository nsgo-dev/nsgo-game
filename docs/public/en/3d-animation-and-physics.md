---
title: 3D Animation & Physics
description: Animate characters, simulate bodies and vehicles, and direct cutscenes.
group: 3D & Real-Time
order: 101
---

Play a clip from a glTF model and step it with the game:

```go
player, err := anim3d.NewPlayer(doc)
if err != nil {
	return err
}
if err := player.PlayByName("Walk"); err != nil {
	return err
}

// In Update:
player.Step(dt)
```

## Choose what to add

| You want | Use |
| --- | --- |
| Blend walking into running, or aim a limb | [anim3d](anim3d.md) |
| A character that climbs steps and slides off slopes | The character controller in [physics3d](physics3d.md) |
| Objects that fall, roll and stack | Rigid bodies in [physics3d](physics3d.md) |
| Cars | [vehicle3d](vehicle3d.md) |
| Agents that find their way over ramps and floors | [navbake3d](navbake3d.md), then [pathfind3d](pathfind3d.md) |
| A scripted sequence of cameras, actors and sound | [cutscene](cutscene.md) |

## Read next

| Guide | What it covers |
| --- | --- |
| [anim3d](anim3d.md) | Play, blend and retarget skeletal clips, with IK, root motion and state graphs. |
| [physics3d](physics3d.md) | Shapes, raycasts, rigid bodies, joints, ragdolls and a character controller in 3D. |
| [vehicle3d](vehicle3d.md) | Cars with suspension and tires, checkpoints, lap times and ghosts. |
| [pathfind3d](pathfind3d.md) | Move agents over 3D navigation meshes, around each other. |
| [navbake3d](navbake3d.md) | Bake a 3D navigation mesh from a level's triangles. |
| [cutscene](cutscene.md) | Play videos, or direct cameras, actors and sound on a timeline you can seek. |
