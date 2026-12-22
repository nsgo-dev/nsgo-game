# Agent Note: Decompress meshopt GLBs in place with gltf.DecompressGLB

Status: implemented

## Problem

`pkg/gltf` decoded `EXT_meshopt_compression` and `KHR_meshopt_compression` only inside `gltf.Load`, which yields a `Document`, and `CompressGLB` had no public inverse. Tools that read or patch GLB JSON and bufferViews directly (asset budgets, audits, validators, post-passes) saw only compressed bytes, and re-exporting a loaded `Document` loses extras, unknown extensions and ordering, so downstream projects copied the internal decoder or skipped meshopt files (#4133).

## Decision

- **`gltf.DecompressGLB(data []byte) ([]byte, error)`** beside `CompressGLB`, reusing the loader's `parseMeshoptView` and `meshoptView.decode`, so it accepts and rejects exactly the streams `Load` does and charges decoded bytes to `DefaultMaxDecodedBytes`.
- **Where decoded bytes go**: a bufferView whose own buffer is the BIN chunk is decoded in place, as `Load` does; any other target, such as gltfpack's fallback buffer, is appended to the BIN chunk 4-byte aligned in bufferView order. Buffer 0 must be the BIN chunk or a meshopt placeholder to receive them; a placeholder buffer 0 loses its `uri` and becomes the BIN chunk's buffer. A buffer 0 BIN chunk left with no bytes, a placeholder that receives none or a chunk emptied by the cuts, is refused because an empty BIN chunk is not written.
- **Compaction**: each run of the BIN chunk between live bufferViews that overlaps a compressed stream is cut, shortened to a multiple of 4 bytes unless it ends the chunk, so the output carries no dead stream bytes and later bufferViews keep their alignment. Buffers that no bufferView reads afterwards are removed when they are fallback buffers, decode targets or stream holders, and the rest are renumbered.
- **JSON fidelity**: an order-preserving `jsonObject` keeps every member's raw bytes and rewrites only `extensionsUsed`, `extensionsRequired`, the touched `bufferViews` (`buffer`, `byteOffset`, `extensions`) and `buffers` (`byteLength`, `extensions`, a placeholder buffer 0's `uri`, removed entries). Member lookup folds case as `encoding/json` does, so the edited member is the one `Load` reads.
- **No-op**: a GLB whose views, buffers and extension lists never name either extension is returned unchanged, the same slice.

## Alternatives considered

- **Re-exporting from `gltf.Load`**: already possible, but it rewrites the whole file and drops what `Document` does not model, which is the reason for the issue.
- **Appending decoded data and leaving the compressed streams**: no offset changes at all, but the file keeps both copies, which defeats size audits.
- **Writing decoded data into the fallback buffer**: in a GLB only buffer 0 can be the BIN chunk, so a URI-less fallback buffer cannot carry bytes.

## Consequences

- **Benefits**: tools see plain bufferViews and the same `Load` result as the compressed file, with extras, unknown extensions and key order intact.
- **Costs and known limits**: streams in external URI buffers, and decoded views when buffer 0 is an external buffer, are refused because the function takes no resolver. Unknown GLB chunks after BIN are not kept. Bytes referenced only by an unknown extension's own buffer offsets inside a cut run would move; no ratified extension does this. Top-level JSON whitespace is not kept, though member values are.
- **Verification**: `pkg/gltf/meshopt_decompress_test.go` decompresses `CompressGLB` output in EXT and KHR form (every filter `CompressGLB` writes, TRIANGLES and INDICES) and requires the same loaded scenes, accessors, meshes and animations as the compressed file, exact lossless data, one buffer, a fully packed BIN chunk and byte-identical untouched members; decompresses the Khronos MeshoptCubeTest packed as a GLB (adding the COLOR filter and version 1 streams) and matches its uncompressed fallback; covers in-place targets, data: URI sources, an input whose BIN chunk has spare capacity, and a fallback buffer 0 with a uri and no BIN chunk; requires non-meshopt GLBs back byte for byte; rejects truncated, corrupt and inconsistent payloads per compressed view; and rejects inputs whose BIN chunk would end up empty. `FuzzDecompressGLB` joins the nightly fuzz legs and requires that a loadable input decompresses to a loadable output.
