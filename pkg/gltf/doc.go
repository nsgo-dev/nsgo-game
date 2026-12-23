// Package gltf is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gltf implements a pure-Go glTF 2.0 (.gltf) and binary GLB (.glb) asset loader, plus OBJ/MTL, STL, PLY, FBX, 3MF, Collada (.dae), and PCD importers and OBJ/STL/PLY exporters, using pure Go and pkg/math3d.
//
// Supported features:
//   - Auto-detection of JSON .gltf and binary .glb containers via Load and LoadFS, unified glTF/OBJ/STL/PLY/FBX/3MF/Collada/PCD loading via LoadModelFS, source OBJ polygon topology via LoadOBJTopology/LoadOBJTopologyFS, and LoadPLY/LoadPLYBytes/LoadPLYFS, LoadFBX/LoadFBXBytes/LoadFBXFS, Load3MF/Load3MFBytes/Load3MFFS, LoadCollada/LoadColladaBytes/LoadColladaFS, and LoadPCD/LoadPCDBytes/LoadPCDFS
//   - Pure-Go exporters for Wavefront OBJ+MTL (ExportOBJ), binary/ASCII STL (ExportSTL), and binary/ASCII PLY meshes and point clouds (ExportPLY) with baked node world transforms
//   - Embedded base64 data URIs, GLB BIN chunks, and external fs.FS buffers/images
//   - Full typed accessor decoding (SCALAR, VEC2, VEC3, VEC4, MAT4, indices, joints, weights) with all component types, normalized integer unpacking, interleaved byteStride buffers, zero-initialized accessors, and sparse accessors
//   - Scene graph and node hierarchy with matrix/TRS transforms, cycle detection, world matrix computation, and MSFT_lod node LOD chains (with extras.MSFT_screencoverage thresholds), and EXT_mesh_gpu_instancing node instances (TRANSLATION, ROTATION, SCALE and underscore-prefixed per-instance attributes in Node.Instances)
//   - PBR metallic-roughness materials, textures, samplers, PNG/JPEG/WebP image decoding, KHR_materials_unlit, VRMC_materials_mtoon, KHR_texture_transform, and KHR_materials_variants
//   - Mesh primitives with bounds, morph targets with CPU position/normal blending, skins with inverse bind matrices, and STEP/LINEAR/CUBICSPLINE keyframe animations, including KHR_animation_pointer channels for material, light and camera properties
//   - Compressed geometry: KHR_draco_mesh_compression primitives (Draco bitstream 2.2, sequential and edgebreaker connectivity), EXT_meshopt_compression and KHR_meshopt_compression buffer views (attribute, triangle and index codecs with the octahedral, quaternion, exponential and color filters, never fetching fallback buffers), and KHR_mesh_quantization; every reader returns the decoded data
//   - Physics: collider node name suffixes and extras.collider (ParseNodeCollider), and the draft KHR_physics_rigid_bodies extension with KHR_implicit_shapes (Document.PhysicsRigidBodies), which physics3dgltf.BuildPhysics turns into bodies, colliders and joints
package gltf
