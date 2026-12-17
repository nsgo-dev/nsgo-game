# Agent Note: Write meshopt-compressed GLBs with pure-Go encoders

Status: implemented

## Problem

`pkg/gltf` decoded `EXT_meshopt_compression` and `KHR_meshopt_compression` buffer views, but nothing in NSGo Game could write them, so asset tools built on it shipped uncompressed buffers or needed meshoptimizer through cgo, which breaks Windows and cross-compiled builds (#4049).

## Decision

- **Encoders beside the decoders** in `pkg/gltf/internal/meshopt` (`encode.go`, `filter_encode.go`), ported from meshoptimizer's scalar code: the attribute codec in versions 0 and 1, the triangle codec and the index sequence codec, and the octahedral, quaternion, exponential and color filter encoders. Every stream is written for the decoders in the same package, and its layout follows meshoptimizer's so other readers decode it too.
- **Modes chosen by measured size**: each byte group takes the narrowest width that encodes it smallest, and version 1 picks each 4-byte column's delta transform (byte, 16-bit or rotated xor) by encoding all three. Output can differ in size from meshoptimizer's own encoder, never in decoded content, and depends only on the input.
- **Float filters stay architecture-independent**: every intermediate product is converted with `float32(...)` so arm64 cannot fuse it into a multiply-add, and a hash of every encoder's output for fixed inputs is pinned in a test that CI runs on amd64 and arm64.
- **`gltf.CompressGLB`** rewrites a GLB the way gltfpack does: it assigns each accessor a role from the meshes and animations that read it, then compresses each bufferView that only accessors read. POSITION uses the exponential filter with one exponent per component of the accessor, so its values keep float32 and its min and max are recomputed from the decoded values; NORMAL and TANGENT become octahedral normalized bytes or shorts and add `KHR_mesh_quantization`; LINEAR and STEP rotation keyframes use the quaternion filter; triangle lists use the triangle codec, other index lists the sequence codec; any other view whose elements are a multiple of 4 bytes uses the lossless attribute codec. The decoded data moves to a fallback buffer without bytes.
- **`scenemodel.ExportOptions.Meshopt` and `GLBExportOptions.Meshopt`** run the finished GLB through `CompressGLB`, so the exporters stay unaware of meshopt.

## Alternatives considered

- **Encoding inside the scenemodel exporter**: it knows each accessor's role directly, but other producers such as `assetbuild` or external tools could not reuse it. A post-pass over any GLB serves them all at the cost of re-deriving roles from the JSON.
- **Quantizing positions to integers as `gltfpack` does by default**: smaller, but it changes the node transforms and every consumer that reads positions as floats. The exponential filter keeps float32 accessors with a bounded error.
- **Wrapping meshoptimizer with cgo**: exact output parity, but it breaks Windows and cross-compiled builds, which is the reason for the issue.

## Consequences

- **Benefits**: tools on NSGo Game ship meshopt GLBs that three.js, Babylon.js, glTFast and the Khronos viewer read, with deterministic bytes across platforms.
- **Costs and known limits**: views that images, sparse accessors or extensions reference, views holding non-finite floats for a lossy filter, and interleaved views with mismatched strides stay uncompressed. `CompressGLB` does not use the color filter, does not quantize texture coordinates, and refuses GLBs with external buffers or existing meshopt data. The Khronos validator does not decode meshopt streams, so it checks only the JSON around them.
- **Verification**: `pkg/gltf/internal/meshopt/encode_test.go` round-trips every encoder through the decoders (byte-identical attributes, triangles up to rotation), checks each filter's error bound, matches meshoptimizer's reference v0 stream byte for byte, pins `TestEncodeGolden`, and adds `FuzzEncodeIndexBuffer` and `FuzzEncodeVertexBuffer`. `pkg/gltf/meshopt_encode_test.go` loads compressed GLBs back through `gltf.Load` and pins `TestCompressGLBGolden`; `pkg/scenemodel/export_glb_meshopt_test.go` compares a compressed export with the uncompressed one, and `testdata/export/meshopt.glb` joins the export goldens. Khronos `gltf-validator` 2.0.0-dev.3.10 reports no errors or warnings on the EXT and KHR outputs, and meshoptimizer 1.3.0's JavaScript decoder decodes every compressed view to the source data within each filter's error.
