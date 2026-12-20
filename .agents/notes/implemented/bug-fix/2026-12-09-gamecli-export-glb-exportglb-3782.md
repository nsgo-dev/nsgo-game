# Agent Note: route game export glb through ExportGLB

Status: implemented

## Problem

`runExportGLB` in `internal/gamecli/export.go` encoded the built scene with `scenemodel.EncodeGLB`, which writes no textures, skins or morph targets and leaves `weights` channels out. Since #3762 `cutscene.SampleGLTFAnimation` samples morph weights and `ExportGLB` writes them, but the command dropped them, and it discarded the export report, so a cutscene track the asset could not carry, such as `material.*` (#3765), vanished without a word (nsgo-dev/nsgo-game#3782).

## Decision

- `runExportGLB` calls `scenemodel.ExportGLB` with `Cameras: true`, the sampled cutscene clip in `Animations` and a `Report`, so the asset carries what `ExportGLB` writes and the cameras the command documented before.
- Each `ExportReport.Skipped` entry is printed to stderr as `export glb: skipped <kind> <target>: <detail>`, after the file is written. The command has no `-json` output, so stderr is the only channel.
- The command still exits 0 on skipped items: the partial asset is valid, and the skipped list is informational. No strict flag was added; nobody asked for one yet.
- The weights-channel filtering lived in `EncodeGLB`, which the command no longer calls; since nsgo-dev/nsgo-game#4179 `EncodeGLB` wraps `ExportGLB` and writes weights channels too ([EncodeGLB as an ExportGLB wrapper](../simplification/2026-12-20-encodeglb-exportglb-wrapper-4179.md)).

## Alternatives considered

- **Keep `EncodeGLB` and add the missing features to it**: it would duplicate `ExportGLB`, which already writes textures, skins and morph targets.
- **Exit non-zero when anything is skipped**: a scene with a light would then always fail, although the asset is fine.

## Consequences

- **Benefits**: the CLI output matches `ExportGLB` byte for byte, morph animation survives export, and dropped tracks are visible.
- **Costs and known limits**: `ExportGLB` exports only visible, enabled nodes with geometry or cameras (and their ancestors), so empty grouping nodes that `EncodeGLB` kept are no longer written, and every light in the scene now adds a `light` line to stderr.

## Verification

`internal/gamecli/export_test.go`: `TestExportGLBMorphWeightsAndSkippedTracks` exports Khronos AnimatedMorphCube with a `morph.thin` track and a box with a `material.opacity` track, reloads the GLB with `gltf.Load`, checks the `weights` channel on the two-target mesh and its first and last samples, and checks that stderr lists the opacity track and not the morph track. `TestExportGLBMatchesExportGLB` compares the command's output for a transform-only cutscene with `ExportGLB` called directly. Both fail with the previous `EncodeGLB` call. The morph fixture's output passed Khronos gltf-validator 2.0.0-dev.3.10 with no errors or warnings.
