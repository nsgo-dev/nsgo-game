# Deterministic glTF animation export validation

Status: implemented

## Decision

Expose `gltf.Animation.ValidateForExport` as a small, encoder-independent contract. Exporters must provide named animations with supported target paths, strictly increasing finite times, and value arrays whose shape matches interpolation and stride.

## Why

The scene export issue is larger than the reader package and will land in follow-up work. Establishing validation now lets future encoders reject malformed sampled timelines consistently without coupling the reader to scenemodel.

## Rejected

A full GLB writer was deferred because it requires a stable scene-to-node and mesh ownership contract in scenemodel; implementing it here would create an incomplete parallel encoder.
