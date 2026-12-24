# Agent Note: public meshopt encoders and a lossless CompressGLB

Status: implemented

## Problem

The meshopt encoders from #4049 lived in `pkg/gltf/internal/meshopt`, so a tool could compress only through `gltf.CompressGLB`, which always quantizes: POSITION through the exponential filter, NORMAL and TANGENT re-encoded as octahedral integers with `KHR_mesh_quantization`. Collision meshes, morph bases and CAD parts need bit-exact floats, which the attribute codec alone gives (gltfpack's `-noq`), and the color filter was never used (#5067).

## Decision

- **`pkg/gltf/meshopt`** re-exports the encoders with their signatures: `EncodeVertexBuffer`, `EncodeIndexBuffer`, `EncodeIndexSequence`, the four `EncodeFilter*` functions, `ExpMode` as a type alias and `ErrLayout` as the same error value. The internal package stays the only implementation, so `CompressGLB` and the public functions cannot drift apart. A separate package reads better than `gltf.EncodeMeshopt*` names and keeps the large `gltf` API from growing.
- **`MeshoptOptions.Lossless`** skips the float filters and never sets `KHR_mesh_quantization`. It still tries OCTAHEDRAL on normalized-integer NORMAL and TANGENT, QUATERNION on normalized-short rotation keyframes, COLOR on normalized-integer `COLOR_n` under KHR, and the TRIANGLES codec on triangle lists. After encoding, `CompressGLB` decodes the stream with the same code `Load` uses and keeps it only if it gives back the view's bytes; otherwise the view gets the plain attribute codec or INDICES. Filters run at the full precision of the component, the integers going in as values over the component's maximum.
- **COLOR in the default mode**: under KHR, a normalized-integer VEC4, or a VEC3 padded to 4 components by its byteStride, uses the COLOR filter at the component's full bit count and loses its `min` and `max`, as re-encoded normals do. Float colors and EXT output are unchanged.

## Alternatives considered

- **Apply the filters in lossless mode without checking**: what the issue's wording suggests, but octahedral and quaternion decoding renormalize, the color filter halves chroma and keeps one bit less of alpha, and the triangle codec may rotate triangles, so most real data would not come back byte for byte and the mode would break its own promise.
- **Always use INDICES and no filters in lossless mode**: simpler, but loses the smaller triangle streams for meshes that the codec does not rotate, such as those already ordered by meshoptimizer.

## Consequences

- **Benefits**: tools get the encoders directly, and `CompressGLB` can shrink assets that must stay exact; `DecompressGLB` then returns every accessor and its JSON unchanged.
- **Costs and known limits**: lossless mode decodes each filtered or triangle stream once more to check it. Normalized integers rarely survive OCTAHEDRAL, QUATERNION or COLOR exactly (axis-aligned normals, identity rotations and grays do), so in practice most of them use the attribute codec. The color filter has no bit-count option.
- **Verification**: `pkg/gltf/meshopt/meshopt_test.go` round-trips `EncodeVertexBuffer` through the decoder for strides 4 to 64 in both codec versions, checks the index codecs, and compares each public filter with the internal one. `pkg/gltf/meshopt_lossless_test.go` compresses a fixture with every attribute kind losslessly under EXT and KHR and checks through `DecompressGLB` that each accessor's bytes and JSON are unchanged, that no `KHR_mesh_quantization` appears, and which views keep a filter or the triangle codec; `TestCompressGLBColorFilter` checks the COLOR filter's use and error, and `TestCompressGLBDefaultOutputUnchanged` pins default output hashes that match `main` for EXT and for documents without normalized-integer colors under KHR.
