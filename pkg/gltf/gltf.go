package gltf

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"net/url"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// BufferResolver resolves relative external URIs (for .bin buffers and images)
// to their raw bytes.
type BufferResolver func(uri string) ([]byte, error)

// ComponentType identifies the binary storage type of an accessor component.
type ComponentType int

const (
	ComponentByte          ComponentType = 5120 // int8
	ComponentUnsignedByte  ComponentType = 5121 // uint8
	ComponentShort         ComponentType = 5122 // int16
	ComponentUnsignedShort ComponentType = 5123 // uint16
	ComponentUnsignedInt   ComponentType = 5125 // uint32
	ComponentFloat         ComponentType = 5126 // float32
)

// ByteSize returns the size in bytes of a single component, or 0 if unknown.
func (c ComponentType) ByteSize() int {
	switch c {
	case ComponentByte, ComponentUnsignedByte:
		return 1
	case ComponentShort, ComponentUnsignedShort:
		return 2
	case ComponentUnsignedInt, ComponentFloat:
		return 4
	default:
		return 0
	}
}

// AccessorType identifies the element structure of an accessor.
type AccessorType string

const (
	AccessorScalar AccessorType = "SCALAR"
	AccessorVec2   AccessorType = "VEC2"
	AccessorVec3   AccessorType = "VEC3"
	AccessorVec4   AccessorType = "VEC4"
	AccessorMat2   AccessorType = "MAT2"
	AccessorMat3   AccessorType = "MAT3"
	AccessorMat4   AccessorType = "MAT4"
)

// Components returns the number of scalar components in an element of type t,
// or 0 if t is unknown.
func (t AccessorType) Components() int {
	switch t {
	case AccessorScalar:
		return 1
	case AccessorVec2:
		return 2
	case AccessorVec3:
		return 3
	case AccessorVec4, AccessorMat2:
		return 4
	case AccessorMat3:
		return 9
	case AccessorMat4:
		return 16
	default:
		return 0
	}
}

// Asset holds metadata about the glTF asset.
type Asset struct {
	Version    string
	MinVersion string
	Generator  string
	Copyright  string
	Extras     json.RawMessage
	Extensions map[string]json.RawMessage
}

// Buffer holds resolved binary buffer bytes. For a buffer that meshopt-compressed bufferViews decode into (an EXT_meshopt_compression or KHR_meshopt_compression fallback or placeholder buffer), Data holds the decompressed views and the buffer's own URI is never fetched.
type Buffer struct {
	Name       string
	URI        string
	ByteLength int
	Data       []byte
	Extras     json.RawMessage
}

// BufferView defines a slice of a Buffer with an optional interleaved ByteStride.
type BufferView struct {
	Name       string
	Buffer     int
	ByteOffset int
	ByteLength int
	ByteStride int
	Target     int
	Extras     json.RawMessage
	// Extensions keeps unsupported optional extension payloads by name.
	Extensions map[string]json.RawMessage
}

// AccessorSparseIndices describes the index buffer of a sparse accessor.
type AccessorSparseIndices struct {
	BufferView    int
	ByteOffset    int
	ComponentType ComponentType
}

// AccessorSparseValues describes the replacement values buffer of a sparse accessor.
type AccessorSparseValues struct {
	BufferView int
	ByteOffset int
}

// AccessorSparse describes sparse overrides applied on top of a base accessor.
type AccessorSparse struct {
	Count   int
	Indices AccessorSparseIndices
	Values  AccessorSparseValues
}

// Accessor defines typed view metadata over a BufferView (or zero-initialized storage).
// BufferView is -1 when omitted (zero-initialized per glTF 2.0 spec).
type Accessor struct {
	Name          string
	BufferView    int
	ByteOffset    int
	ComponentType ComponentType
	Normalized    bool
	Count         int
	Type          AccessorType
	Min           []float32
	Max           []float32
	Sparse        *AccessorSparse
	Extras        json.RawMessage

	// decoded holds tightly packed element data that replaces the bufferView, filled from a KHR_draco_mesh_compression primitive.
	decoded []byte
}

// Document is a parsed glTF 2.0 / GLB asset with resolved buffers, decoded
// meshes, materials, scene hierarchy, skins, and animations.
type Document struct {
	Asset              Asset
	ExtensionsUsed     []string
	ExtensionsRequired []string
	Scene              int // default scene index, or -1 if unspecified
	Scenes             []Scene
	Nodes              []Node
	Cameras            []Camera
	Buffers            []Buffer
	BufferViews        []BufferView
	Accessors          []Accessor
	Samplers           []Sampler
	Images             []Image
	Textures           []Texture
	Materials          []Material
	Lights             []Light
	Variants           []MaterialVariant
	Meshes             []Mesh
	Skins              []Skin
	Animations         []Animation
	// XMPPackets holds the JSON-LD metadata packets declared in root extensions.KHR_xmp_json_ld.packets.
	XMPPackets []XMPPacket
	// VRM holds the parsed root VRMC_vrm (specVersion "1.0") extension when present.
	VRM    *VRM1
	Extras json.RawMessage
	// Extensions keeps root-level glTF extension payloads by name.
	Extensions map[string]json.RawMessage

	resolver        BufferResolver
	maxDecodedBytes uint64
}

const (
	// ExtTextureWebP is the Khronos EXT_texture_webp glTF 2.0 extension name for WebP texture images.
	ExtTextureWebP = "EXT_texture_webp"

	extTextureBasisU     = "KHR_texture_basisu"
	extTextureTransform  = "KHR_texture_transform"
	extMaterialsVariants = "KHR_materials_variants"
	extLightsPunctual    = "KHR_lights_punctual"

	// Safety cap for zero-initialized (bufferView-less) accessors to prevent
	// adversarial inputs from triggering huge allocations.
	maxZeroInitAccessorBytes uint64 = 16 << 20 // 16 MiB
	// DefaultMaxDecodedBytes is the default safety cap for cumulative decoded
	// element bytes during a single Load (128 MiB). Callers loading larger
	// trusted scenes may override it via [LoadOptions.MaxDecodedBytes].
	DefaultMaxDecodedBytes uint64 = 128 << 20 // 128 MiB
)

// LoadOptions configures optional resource limits for [LoadWithOptions] and
// [LoadFSWithOptions]. A zero value uses the package defaults.
type LoadOptions struct {
	// MaxDecodedBytes overrides [DefaultMaxDecodedBytes] for cumulative decoded
	// geometry, buffer, and data-URI bytes during a single load. Zero uses
	// [DefaultMaxDecodedBytes] (128 MiB).
	MaxDecodedBytes uint64

	// CompactBuffers compacts Document.Buffers after decoding meshes, skins,
	// animations, and node instancing so raw decoded geometry/animation bytes
	// are not retained alongside the decoded Go slices. Embedded image buffer
	// views (and any buffer views referenced by undecoded accessors or
	// extensions) remain intact and accessible through ImageBytes, DecodeImage,
	// ImageKTX2, and BufferViews. When loading a GLB from fs.FS, the full BIN
	// chunk is read into a bounded pooled scratch buffer and released before
	// LoadFSWithOptions returns.
	CompactBuffers bool
}

func (o LoadOptions) decodedLimit() uint64 {
	if o.MaxDecodedBytes > 0 {
		return o.MaxDecodedBytes
	}
	return DefaultMaxDecodedBytes
}

// Load parses a glTF 2.0 JSON (.gltf) or binary GLB (.glb) document from data.
// External buffer/image URIs are resolved via resolver (which may be nil when
// all resources are embedded via GLB BIN chunks or base64 data URIs).
//
// Its errors are *loaderr.Error values that give the field of the problem, the line in the JSON (in a GLB, the line in its JSON chunk) and how to fix it; a caller that read data from a file names it with loaderr.WithFile, as LoadFS does.
func Load(data []byte, resolver BufferResolver) (*Document, error) {
	return LoadWithOptions(data, resolver, LoadOptions{})
}

// LoadWithOptions parses a glTF 2.0 JSON (.gltf) or binary GLB (.glb) document
// from data using opts to configure safety limits such as [LoadOptions.MaxDecodedBytes].
func LoadWithOptions(data []byte, resolver BufferResolver, opts LoadOptions) (*Document, error) {
	doc, jsonData, err := load(data, resolver, opts)
	return doc, loaderr.Locate(err, "", jsonData, fixGLTF)
}

// load parses data and also returns its JSON, which the errors' lines are in.
func load(data []byte, resolver BufferResolver, opts LoadOptions) (*Document, []byte, error) {
	if len(data) == 0 {
		return nil, nil, loaderr.Errorf("", "pass the contents of a .gltf or .glb file", "empty input")
	}

	var jsonData []byte
	var binChunk []byte
	if isGLB(data) {
		var err error
		jsonData, binChunk, err = parseGLB(data)
		if err != nil {
			return nil, nil, err
		}
	} else if isTruncatedMagic(data) {
		return nil, nil, truncatedGLBError(data)
	} else {
		jsonData = data
		// Strip UTF-8 BOM if present.
		if len(jsonData) >= 3 && jsonData[0] == 0xEF && jsonData[1] == 0xBB && jsonData[2] == 0xBF {
			jsonData = jsonData[3:]
		}
		// glTF JSON is an object, so data that does not open one is some other file, not JSON with a syntax error to correct.
		if trimmed := bytes.TrimLeft(jsonData, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '{' {
			if err := lfs.ContentError(data); err != nil {
				return nil, nil, err
			}
			return nil, nil, loaderr.Errorf("", "pass the contents of a .gltf file (a JSON object) or a .glb file (starting with the bytes \"glTF\")", "gltf: neither a GLB container nor glTF JSON")
		}
	}

	return loadParsed(jsonData, binChunk, nil, resolver, opts)
}

const maxPooledRawSliceCap = 4096

var rawGLTFScratchPool = sync.Pool{
	New: func() any {
		return new(rawGLTF)
	},
}

func acquireRawGLTF() *rawGLTF {
	return rawGLTFScratchPool.Get().(*rawGLTF)
}

func resetRawSlice[T any](s []T) []T {
	if cap(s) == 0 || cap(s) > maxPooledRawSliceCap {
		return nil
	}
	clear(s)
	return s[:0]
}

func releaseRawGLTF(r *rawGLTF) {
	if r == nil {
		return
	}
	r.Asset = rawAsset{}
	r.ExtensionsUsed = nil
	r.ExtensionsRequired = nil
	r.Scene = nil
	r.Scenes = resetRawSlice(r.Scenes)
	r.Nodes = resetRawSlice(r.Nodes)
	r.Cameras = resetRawSlice(r.Cameras)
	r.Buffers = resetRawSlice(r.Buffers)
	r.BufferViews = resetRawSlice(r.BufferViews)
	r.Accessors = resetRawSlice(r.Accessors)
	r.Samplers = resetRawSlice(r.Samplers)
	r.Images = resetRawSlice(r.Images)
	r.Textures = resetRawSlice(r.Textures)
	r.Materials = resetRawSlice(r.Materials)
	r.Meshes = resetRawSlice(r.Meshes)
	r.Skins = resetRawSlice(r.Skins)
	r.Animations = resetRawSlice(r.Animations)
	r.Extensions = nil
	r.Extras = nil
	rawGLTFScratchPool.Put(r)
}

func loadParsed(jsonData, binChunk []byte, binBuf *[]byte, resolver BufferResolver, opts LoadOptions) (*Document, []byte, error) {
	raw := acquireRawGLTF()
	defer releaseRawGLTF(raw)
	if err := json.Unmarshal(jsonData, raw); err != nil {
		return nil, jsonData, err
	}
	if err := validateVersion(raw.Asset.Version); err != nil {
		return nil, jsonData, loaderr.Errorf("asset.version", `set asset.version to "2.0"`, "%w", err)
	}
	if err := validateMinVersion(raw.Asset.MinVersion, raw.Asset.Version); err != nil {
		return nil, jsonData, loaderr.Errorf("asset.minVersion", "remove asset.minVersion, or set it to a 2.x version no newer than asset.version and this loader supports", "%w", err)
	}

	doc := &Document{
		Asset: Asset{
			Version:    raw.Asset.Version,
			MinVersion: raw.Asset.MinVersion,
			Generator:  raw.Asset.Generator,
			Copyright:  raw.Asset.Copyright,
			Extras:     adoptRawMessage(raw.Asset.Extras),
			Extensions: adoptExtensions(raw.Asset.Extensions),
		},
		ExtensionsUsed:     raw.ExtensionsUsed,
		ExtensionsRequired: raw.ExtensionsRequired,
		Scene:              -1,
		Extras:             adoptRawMessage(raw.Extras),
		Extensions:         adoptExtensions(raw.Extensions),
		resolver:           resolver,
		maxDecodedBytes:    opts.decodedLimit(),
	}

	var decodedBytes uint64
	placeholders, err := doc.loadBuffers(raw.Buffers, binChunk, resolver, meshoptTargets(raw.BufferViews), &decodedBytes)
	if err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadBufferViews(raw.BufferViews); err != nil {
		return nil, jsonData, err
	}
	if err := doc.decodeMeshoptViews(raw.BufferViews, placeholders, &decodedBytes); err != nil {
		return nil, jsonData, itemError(err, "bufferViews", -1)
	}
	if err := doc.loadAccessors(raw.Accessors); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadSamplers(raw.Samplers); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadImages(raw.Images); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadTextures(raw.Textures); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadMaterials(raw.Materials); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadVariants(raw.Extensions); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadCameras(raw.Cameras); err != nil {
		return nil, jsonData, err
	}
	meshMaxJoints, err := doc.loadMeshes(raw.Meshes, &decodedBytes)
	if err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadNodes(raw.Nodes); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadNodeInstancing(&decodedBytes); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadLights(raw.Extensions); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadLODs(); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadNodeVisibility(); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadScenes(raw.Scene, raw.Scenes); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadSkins(raw.Skins, &decodedBytes); err != nil {
		return nil, jsonData, err
	}
	if err := doc.validateSkinnedJoints(meshMaxJoints); err != nil {
		return nil, jsonData, itemError(err, "nodes", -1)
	}
	if err := doc.loadAnimations(raw.Animations, &decodedBytes); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadXMP(); err != nil {
		return nil, jsonData, err
	}
	if err := doc.loadVRM(); err != nil {
		return nil, jsonData, err
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		return nil, jsonData, loaderr.Errorf("nodes", fixGLTF, "%w", err)
	}
	validatedSpringBone, validatedPhysics := false, false
	for i, ext := range doc.ExtensionsRequired {
		switch ext {
		case "KHR_materials_unlit", "KHR_materials_emissive_strength", "KHR_materials_ior", extMaterialsClearcoat, extMaterialsTransmission, extMaterialsSheen, extMaterialsDiffuseTransmission, extMaterialsVolume, extMaterialsSpecular, extMaterialsAnisotropy, extMaterialsIridescence, extMaterialsDispersion, extMaterialsDisplacement, ExtVRMCMaterialsMToon, extTextureBasisU, ExtTextureWebP,
			extTextureTransform, extMaterialsVariants, "KHR_mesh_quantization",
			extDraco, extMeshoptEXT, extMeshoptKHR, ExtMOZLightmap, ExtLightmap, extLightsPunctual, ExtMSFTLOD, ExtNodeVisibility,
			ExtVRMCSpringBone, ExtVRMCSpringBoneExtendedCollider, ExtVRMCVRM, ExtMaterialsPBRSpecularGlossiness, ExtAnimationPointer, ExtXMPJSONLD,
			ExtPhysicsRigidBodies, ExtImplicitShapes, ExtMeshGPUInstancing:
			if (ext == ExtVRMCSpringBone || ext == ExtVRMCSpringBoneExtendedCollider) && !validatedSpringBone {
				validatedSpringBone = true
				if _, err := doc.SpringBone(); err != nil {
					return nil, jsonData, err
				}
			}
			if ext == ExtVRMCVRM && doc.VRM == nil {
				return nil, jsonData, loaderr.Errorf(loaderr.Path("extensionsRequired", i), fixVRMCVRM, "gltf: %s is listed in extensionsRequired but missing from root extensions", ExtVRMCVRM)
			}
			if (ext == ExtPhysicsRigidBodies || ext == ExtImplicitShapes) && !validatedPhysics {
				validatedPhysics = true
				if _, err := doc.PhysicsRigidBodies(); err != nil {
					return nil, jsonData, err
				}
			}
		default:
			// Loading without it would silently substitute zeros or defaults for the data the extension supplies (other texture or mesh compression…).
			return nil, jsonData, loaderr.Errorf(loaderr.Path("extensionsRequired", i), "export the model without this required extension", "required extension %q is not supported", ext)
		}
	}

	if opts.CompactBuffers {
		doc.compactBuffers(raw, binBuf)
	}
	return doc, jsonData, nil
}

// compactBuffers drops raw binary ranges from d.Buffers that were already
// decoded into Go slices (meshes, skins, animations, and node instancing),
// keeping embedded image buffer views and any buffer views still needed by
// undecoded accessors or extensions intact. When binBuf is non-nil (pooled GLB
// BIN chunk), it is returned to glbBinBufPools whenever buffer 0 is compacted
// or emptied.
func (d *Document) compactBuffers(raw *rawGLTF, binBuf *[]byte) {
	if len(d.Buffers) == 0 {
		releaseGLBBinBuf(binBuf)
		return
	}
	decodedAcc := make([]bool, len(d.Accessors))
	markAcc := func(idx int) {
		if idx >= 0 && idx < len(decodedAcc) {
			decodedAcc[idx] = true
		}
	}
	for mi := range raw.Meshes {
		rm := &raw.Meshes[mi]
		for pi := range rm.Primitives {
			rp := &rm.Primitives[pi]
			var prim *Primitive
			if mi < len(d.Meshes) && pi < len(d.Meshes[mi].Primitives) {
				prim = &d.Meshes[mi].Primitives[pi]
			}
			for _, name := range [...]string{"POSITION", "NORMAL", "TANGENT", "TEXCOORD_0", "TEXCOORD_1"} {
				if accIdx, ok := rp.Attributes[name]; ok {
					markAcc(accIdx)
				}
			}
			if prim != nil {
				for set := 2; set < len(prim.TexCoords); set++ {
					if accIdx, ok := rp.Attributes[indexedAttrName("TEXCOORD_", set)]; ok {
						markAcc(accIdx)
					}
				}
				for set := 0; set < len(prim.Colors); set++ {
					if accIdx, ok := rp.Attributes[indexedAttrName("COLOR_", set)]; ok {
						markAcc(accIdx)
					}
				}
				for set := 0; set < len(prim.Joints); set++ {
					if accIdx, ok := rp.Attributes[indexedAttrName("JOINTS_", set)]; ok {
						markAcc(accIdx)
					}
				}
				for set := 0; set < len(prim.Weights); set++ {
					if accIdx, ok := rp.Attributes[indexedAttrName("WEIGHTS_", set)]; ok {
						markAcc(accIdx)
					}
				}
				for name := range prim.Custom {
					if accIdx, ok := rp.Attributes[name]; ok {
						markAcc(accIdx)
					}
				}
			}
			if rp.Indices != nil {
				markAcc(*rp.Indices)
			}
			for _, rt := range rp.Targets {
				for _, name := range [...]string{"POSITION", "NORMAL", "TANGENT"} {
					if accIdx, ok := rt[name]; ok {
						markAcc(accIdx)
					}
				}
				for name, accIdx := range rt {
					if strings.HasPrefix(name, "TEXCOORD_") || strings.HasPrefix(name, "COLOR_") {
						if _, inBase := rp.Attributes[name]; inBase {
							markAcc(accIdx)
						}
					}
				}
			}
		}
	}
	for i := range raw.Skins {
		if raw.Skins[i].InverseBindMatrices != nil {
			markAcc(*raw.Skins[i].InverseBindMatrices)
		}
	}
	for i := range raw.Animations {
		for j := range raw.Animations[i].Samplers {
			if p := raw.Animations[i].Samplers[j].Input; p != nil {
				markAcc(*p)
			}
			if p := raw.Animations[i].Samplers[j].Output; p != nil {
				markAcc(*p)
			}
		}
	}
	for i := range d.Nodes {
		if in := d.Nodes[i].Instances; in != nil {
			for _, name := range [...]string{"TRANSLATION", "ROTATION", "SCALE"} {
				if accIdx, ok := in.Attributes[name]; ok {
					markAcc(accIdx)
				}
			}
			for name := range in.Custom {
				if accIdx, ok := in.Attributes[name]; ok {
					markAcc(accIdx)
				}
			}
		}
	}

	keepBV := make([]bool, len(d.BufferViews))
	markBV := func(idx int) {
		if idx >= 0 && idx < len(keepBV) {
			keepBV[idx] = true
		}
	}
	for i := range d.Images {
		markBV(d.Images[i].BufferView)
	}
	for ai := range d.Accessors {
		if decodedAcc[ai] {
			continue
		}
		acc := &d.Accessors[ai]
		markBV(acc.BufferView)
		if acc.Sparse != nil {
			markBV(acc.Sparse.Indices.BufferView)
			markBV(acc.Sparse.Values.BufferView)
		}
	}
	for bi := range d.BufferViews {
		bv := &d.BufferViews[bi]
		if len(bv.Extras) > 0 {
			keepBV[bi] = true
			continue
		}
		for extName := range bv.Extensions {
			if extName != extMeshoptEXT && extName != extMeshoptKHR {
				keepBV[bi] = true
				break
			}
		}
	}

	type bvInterval struct {
		start, end int
		dstOff     int
	}
	binReleased := false
	for bi := range d.Buffers {
		buf := &d.Buffers[bi]
		isPooled := bi == 0 && binBuf != nil
		if len(buf.Data) == 0 {
			if isPooled {
				releaseGLBBinBuf(binBuf)
				binReleased = true
			}
			continue
		}
		var kept []int
		for bvi := range d.BufferViews {
			if keepBV[bvi] && d.BufferViews[bvi].Buffer == bi && d.BufferViews[bvi].ByteLength > 0 {
				kept = append(kept, bvi)
			}
		}
		if len(kept) == 0 {
			buf.Data = nil
			buf.ByteLength = 0
			if isPooled {
				releaseGLBBinBuf(binBuf)
				binReleased = true
			}
			continue
		}
		slices.SortFunc(kept, func(a, b int) int {
			return cmp.Compare(d.BufferViews[a].ByteOffset, d.BufferViews[b].ByteOffset)
		})
		intervals := make([]bvInterval, 0, len(kept))
		totalKeep := 0
		for _, bvi := range kept {
			bv := &d.BufferViews[bvi]
			s := bv.ByteOffset
			e := s + bv.ByteLength
			if n := len(intervals); n > 0 && s <= intervals[n-1].end {
				if e > intervals[n-1].end {
					totalKeep += e - intervals[n-1].end
					intervals[n-1].end = e
				}
			} else {
				intervals = append(intervals, bvInterval{start: s, end: e, dstOff: totalKeep})
				totalKeep += e - s
			}
		}
		// Copy kept slices into a tight buffer when pooling (to release the pooled BIN
		// scratch) or when compaction reclaims at least 25% of the buffer.
		shouldCopy := (isPooled && (totalKeep < len(buf.Data) || cap(buf.Data) > totalKeep+4096)) ||
			(!isPooled && totalKeep*4 < len(buf.Data)*3)
		if !shouldCopy {
			// Retain buf.Data directly; do not return binBuf to the pool if it backs buf.Data.
			if isPooled {
				binReleased = true
			}
			continue
		}
		compact := make([]byte, totalKeep)
		for _, iv := range intervals {
			copy(compact[iv.dstOff:], buf.Data[iv.start:iv.end])
		}
		ivIdx := 0
		for _, bvi := range kept {
			bv := &d.BufferViews[bvi]
			for ivIdx+1 < len(intervals) && bv.ByteOffset >= intervals[ivIdx].end {
				ivIdx++
			}
			iv := intervals[ivIdx]
			bv.ByteOffset = iv.dstOff + (bv.ByteOffset - iv.start)
		}
		buf.Data = compact
		buf.ByteLength = totalKeep
		if isPooled {
			releaseGLBBinBuf(binBuf)
			binReleased = true
		}
	}
	if binBuf != nil && !binReleased {
		releaseGLBBinBuf(binBuf)
	}
}

// readBoundedFS reads path from fsys, refusing files larger than limit bytes so untrusted external URIs cannot trigger unbounded allocations.
func readBoundedFS(fsys fs.FS, path string, limit uint64) ([]byte, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxReadLimit uint64 = math.MaxInt64 - 1
	readLimit := maxReadLimit
	if limit < maxReadLimit {
		readLimit = limit
	}
	initCap := 512
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		sz := uint64(info.Size())
		if sz > readLimit {
			sz = readLimit
		}
		if sz+1 <= 64<<20 && int(sz+1) > initCap {
			initCap = int(sz + 1)
		}
	}
	buf := make([]byte, 0, initCap)
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if uint64(nextCap) > readLimit+1 || nextCap <= cap(buf) {
				nextCap = int(readLimit + 1)
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		rem := readLimit + 1 - uint64(len(buf))
		end := cap(buf)
		if uint64(end-len(buf)) > rem {
			end = len(buf) + int(rem)
		}
		n, err := f.Read(buf[len(buf):end])
		buf = buf[:len(buf)+n]
		if uint64(len(buf)) > limit {
			return nil, fmt.Errorf("gltf: external file %q exceeds %d byte limit", path, limit)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// LoadFS loads a .gltf or .glb file at path from fsys, automatically resolving
// relative external .bin buffers and image URIs against path's directory in fsys.
// Its errors are *loaderr.Error values that name path.
func LoadFS(fsys fs.FS, path string) (*Document, error) {
	return LoadFSWithOptions(fsys, path, LoadOptions{})
}

// LoadFSWithOptions loads a .gltf or .glb file at path from fsys using opts.
func LoadFSWithOptions(fsys fs.FS, path string, opts LoadOptions) (*Document, error) {
	if fsys == nil {
		return nil, errors.New("gltf: nil fs.FS")
	}
	cleanPath := pathpkg.Clean(path)
	limit := opts.decodedLimit()
	baseDir := pathpkg.Dir(cleanPath)
	resolver := func(uri string) ([]byte, error) {
		unescaped, err := url.PathUnescape(uri)
		if err != nil {
			return nil, fmt.Errorf("gltf: invalid URI %q: %w", uri, err)
		}
		if strings.HasPrefix(unescaped, "/") || strings.Contains(unescaped, ":") || strings.Contains(unescaped, `\`) {
			return nil, fmt.Errorf("gltf: external URI %q is not a relative path", uri)
		}
		joined := pathpkg.Clean(pathpkg.Join(baseDir, unescaped))
		if joined == ".." || strings.HasPrefix(joined, "../") || joined == "." || !fs.ValidPath(joined) {
			return nil, fmt.Errorf("gltf: URI %q escapes filesystem root", uri)
		}
		return readBoundedFS(fsys, joined, limit)
	}
	if ext := pathpkg.Ext(cleanPath); strings.EqualFold(ext, ".glb") || strings.EqualFold(ext, ".vrm") {
		jsonChunk, jsonBuf, binChunk, binBuf, handled, errFix, err := readGLBFromFS(fsys, cleanPath, opts.CompactBuffers)
		if handled {
			if err != nil {
				return nil, loaderr.Locate(err, path, nil, errFix)
			}
			doc, jsonData, err := loadParsed(jsonChunk, binChunk, binBuf, resolver, opts)
			if err != nil {
				releaseGLBBinBuf(binBuf)
			}
			locErr := loaderr.Locate(err, path, jsonData, fixGLTF)
			releaseGLBJSONBuf(jsonBuf)
			return doc, locErr
		}
	}
	data, err := fs.ReadFile(fsys, cleanPath)
	if err != nil {
		return nil, loaderr.Locate(err, path, nil, "check that the model exists at this path and can be read")
	}
	if ext := pathpkg.Ext(cleanPath); strings.EqualFold(ext, ".glb") || strings.EqualFold(ext, ".vrm") {
		if err := glbFileError(data); err != nil {
			return nil, loaderr.Locate(err, path, nil, fixNotGLB)
		}
	}
	doc, err := LoadWithOptions(data, resolver, opts)
	return doc, loaderr.WithFile(err, path)
}

// pointerError returns the error for data that is an unfetched Git LFS pointer, naming the glTF field that resolved the URI and the URI itself, and nil when data is not a pointer. A buffer or image file replaced by a pointer is missing content, not a broken external file, so the load reports the fetch the model needs instead of a length or decode error.
func pointerError(data []byte, field, uri string) error {
	lfsErr := lfs.ContentError(data)
	if lfsErr == nil {
		return nil
	}
	e, ok := loaderr.As(lfsErr)
	if !ok {
		return fmt.Errorf("%s: %w", uri, lfsErr)
	}
	c := *e
	c.Field = field
	c.Problem = uri + ": " + c.Problem
	return &c
}

// itemError reports err, from loading the item at index of a document's top-level array section, as a *loaderr.Error about that item, so Load can give its line. index is -1 when the error is about the section rather than one item.
func itemError(err error, section string, index int) error {
	if err == nil {
		return nil
	}
	if _, ok := loaderr.As(err); ok {
		return err
	}
	field := section
	if index >= 0 {
		field = loaderr.Path(section, index)
	}
	return loaderr.Errorf(field, fixGLTF, "%w", err)
}

// fixGLTF is the fix for a glTF error that has no more specific one.
const fixGLTF = "export the model again as glTF 2.0 from Blender or another exporter, or correct the item the error names; see the glTF 2.0 specification"

func validateVersion(v string) error {
	if v == "" {
		return errors.New("gltf: missing asset.version")
	}
	major, _, _ := strings.Cut(v, ".")
	if major != "2" {
		return fmt.Errorf("gltf: unsupported glTF version %q (expected 2.x)", v)
	}
	return nil
}

// supportedMinor is the newest glTF 2.x minor version this loader implements.
const supportedMinor = 0

// validateMinVersion refuses an asset whose asset.minVersion needs a newer glTF than this loader implements, or that exceeds its own asset.version, as the spec requires (#546).
func validateMinVersion(minVersion, version string) error {
	if minVersion == "" {
		return nil
	}
	minMajor, minMinor, ok := parseGLTFVersion(minVersion)
	if !ok {
		return fmt.Errorf("gltf: invalid asset.minVersion %q (want major.minor)", minVersion)
	}
	if major, minor, ok := parseGLTFVersion(version); ok && (minMajor > major || (minMajor == major && minMinor > minor)) {
		return fmt.Errorf("gltf: asset.minVersion %q is newer than asset.version %q", minVersion, version)
	}
	if minMajor != 2 || minMinor > supportedMinor {
		return fmt.Errorf("gltf: asset requires glTF %s, this loader supports 2.%d", minVersion, supportedMinor)
	}
	return nil
}

// parseGLTFVersion parses "major.minor" with non-negative decimal parts.
func parseGLTFVersion(v string) (major, minor int, ok bool) {
	a, b, found := strings.Cut(v, ".")
	if !found {
		return 0, 0, false
	}
	ma, err1 := strconv.Atoi(a)
	mi, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || ma < 0 || mi < 0 {
		return 0, 0, false
	}
	return ma, mi, true
}

func decodeDataURI(uri string, maxBytes uint64) ([]byte, error) {
	if maxBytes == 0 {
		maxBytes = DefaultMaxDecodedBytes
	}
	if !strings.HasPrefix(uri, "data:") {
		return nil, errors.New("gltf: not a data URI")
	}
	rest := uri[len("data:"):]
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return nil, errors.New("gltf: malformed data URI (missing comma)")
	}
	isBase64 := (len(meta) >= 7 && strings.EqualFold(meta[len(meta)-7:], ";base64")) || strings.EqualFold(meta, "base64")
	if isBase64 {
		if uint64(base64.StdEncoding.DecodedLen(len(payload))) > maxBytes {
			return nil, fmt.Errorf("gltf: data URI exceeds %d byte limit", maxBytes)
		}
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			// Fallback for unpadded base64 payloads.
			decoded, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
			if err != nil {
				return nil, fmt.Errorf("gltf: decode base64 data URI: %w", err)
			}
		}
		if uint64(len(decoded)) > maxBytes {
			return nil, fmt.Errorf("gltf: data URI exceeds %d byte limit", maxBytes)
		}
		return decoded, nil
	}
	if uint64(len(payload)) > maxBytes {
		return nil, fmt.Errorf("gltf: data URI exceeds %d byte limit", maxBytes)
	}
	unescaped, err := url.PathUnescape(payload)
	if err != nil {
		return nil, fmt.Errorf("gltf: decode data URI: %w", err)
	}
	return []byte(unescaped), nil
}

// --- Loaders for each glTF section ---

// loadBuffers resolves every buffer's bytes and returns the set of meshopt placeholder buffers: those tagged as fallback, and URI-less ones that compressed bufferViews decode into. A placeholder gets zeroed storage of its byteLength, charged to decodedBytes, instead of being fetched.
func (d *Document) loadBuffers(raws []rawBuffer, binChunk []byte, resolver BufferResolver, meshoptTargets map[int]bool, decodedBytes *uint64) (_ map[int]bool, err error) {
	at := -1
	defer func() { err = itemError(err, "buffers", at) }()
	d.Buffers = make([]Buffer, len(raws))
	var placeholders map[int]bool
	for i, rb := range raws {
		at = i
		if rb.ByteLength < 0 {
			return nil, fmt.Errorf("gltf: buffer %d has negative byteLength %d", i, rb.ByteLength)
		}
		fallback, err := isMeshoptFallback(rb)
		if err != nil {
			return nil, fmt.Errorf("gltf: buffer %d: %w", i, err)
		}
		glbChunk := rb.URI == "" && i == 0 && binChunk != nil
		var data []byte
		switch {
		case fallback || (rb.URI == "" && !glbChunk && meshoptTargets[i]):
			if err := d.chargeDecodedBytes(decodedBytes, uint64(rb.ByteLength)); err != nil {
				return nil, err
			}
			data = make([]byte, rb.ByteLength)
			if placeholders == nil {
				placeholders = make(map[int]bool)
			}
			placeholders[i] = true
		case rb.URI == "":
			if i != 0 || binChunk == nil {
				return nil, fmt.Errorf("gltf: buffer %d has empty URI without GLB BIN chunk", i)
			}
			data = binChunk
		case strings.HasPrefix(rb.URI, "data:"):
			data, err = decodeDataURI(rb.URI, d.decodedLimit())
			if err != nil {
				return nil, fmt.Errorf("gltf: buffer %d: %w", i, err)
			}
		default:
			if resolver == nil {
				return nil, fmt.Errorf("gltf: buffer %d external URI %q requires a BufferResolver", i, rb.URI)
			}
			data, err = resolver(rb.URI)
			if err != nil {
				return nil, fmt.Errorf("gltf: resolve buffer %d (%q): %w", i, rb.URI, err)
			}
			if lfsErr := pointerError(data, loaderr.Path("buffers", i), rb.URI); lfsErr != nil {
				return nil, lfsErr
			}
		}
		if len(data) < rb.ByteLength {
			return nil, fmt.Errorf("gltf: buffer %d data length %d < declared byteLength %d", i, len(data), rb.ByteLength)
		}
		// Trim any GLB 4-byte alignment padding to exact declared byteLength.
		data = data[:rb.ByteLength]
		d.Buffers[i] = Buffer{
			Name:       rb.Name,
			URI:        rb.URI,
			ByteLength: rb.ByteLength,
			Data:       data,
			Extras:     adoptRawMessage(rb.Extras),
		}
	}
	return placeholders, nil
}

func (d *Document) loadBufferViews(raws []rawBufferView) (err error) {
	at := -1
	defer func() { err = itemError(err, "bufferViews", at) }()
	d.BufferViews = make([]BufferView, len(raws))
	for i, rv := range raws {
		at = i
		if rv.Buffer < 0 || rv.Buffer >= len(d.Buffers) {
			return fmt.Errorf("gltf: bufferView %d references invalid buffer %d", i, rv.Buffer)
		}
		if rv.ByteOffset < 0 || rv.ByteLength < 0 || rv.ByteStride < 0 {
			return fmt.Errorf("gltf: bufferView %d has negative byteOffset/byteLength/byteStride", i)
		}
		bufLen := uint64(len(d.Buffers[rv.Buffer].Data))
		if uint64(rv.ByteOffset) > bufLen || uint64(rv.ByteLength) > bufLen-uint64(rv.ByteOffset) {
			return fmt.Errorf("gltf: bufferView %d exceeds buffer %d bounds", i, rv.Buffer)
		}
		d.BufferViews[i] = BufferView{
			Name:       rv.Name,
			Buffer:     rv.Buffer,
			ByteOffset: rv.ByteOffset,
			ByteLength: rv.ByteLength,
			ByteStride: rv.ByteStride,
			Target:     rv.Target,
			Extras:     adoptRawMessage(rv.Extras),
			Extensions: adoptExtensions(rv.Extensions),
		}
	}
	return nil
}

func (d *Document) loadAccessors(raws []rawAccessor) (err error) {
	at := -1
	defer func() { err = itemError(err, "accessors", at) }()
	d.Accessors = make([]Accessor, len(raws))
	for i, ra := range raws {
		at = i
		bvIdx := -1
		if ra.BufferView != nil {
			bvIdx = *ra.BufferView
			if bvIdx < 0 || bvIdx >= len(d.BufferViews) {
				return fmt.Errorf("gltf: accessor %d references invalid bufferView %d", i, bvIdx)
			}
		}
		if ra.ByteOffset < 0 {
			return fmt.Errorf("gltf: accessor %d has negative byteOffset %d", i, ra.ByteOffset)
		}
		if ra.Count < 0 {
			return fmt.Errorf("gltf: accessor %d has negative count %d", i, ra.Count)
		}
		ct := ComponentType(ra.ComponentType)
		if ct.ByteSize() == 0 {
			return fmt.Errorf("gltf: accessor %d has unsupported componentType %d", i, ra.ComponentType)
		}
		at := AccessorType(ra.Type)
		if at.Components() == 0 {
			return fmt.Errorf("gltf: accessor %d has unsupported type %q", i, ra.Type)
		}

		var sparse *AccessorSparse
		if ra.Sparse != nil {
			rs := ra.Sparse
			if rs.Count < 0 || rs.Count > ra.Count {
				return fmt.Errorf("gltf: accessor %d sparse count %d out of range [0, %d]", i, rs.Count, ra.Count)
			}
			if rs.Indices.BufferView < 0 || rs.Indices.BufferView >= len(d.BufferViews) {
				return fmt.Errorf("gltf: accessor %d sparse indices bufferView %d out of range", i, rs.Indices.BufferView)
			}
			if rs.Values.BufferView < 0 || rs.Values.BufferView >= len(d.BufferViews) {
				return fmt.Errorf("gltf: accessor %d sparse values bufferView %d out of range", i, rs.Values.BufferView)
			}
			if rs.Indices.ByteOffset < 0 || rs.Values.ByteOffset < 0 {
				return fmt.Errorf("gltf: accessor %d sparse has negative byteOffset", i)
			}
			ict := ComponentType(rs.Indices.ComponentType)
			if ict != ComponentUnsignedByte && ict != ComponentUnsignedShort && ict != ComponentUnsignedInt {
				return fmt.Errorf("gltf: accessor %d sparse indices has invalid componentType %d", i, rs.Indices.ComponentType)
			}
			sparse = &AccessorSparse{
				Count: rs.Count,
				Indices: AccessorSparseIndices{
					BufferView:    rs.Indices.BufferView,
					ByteOffset:    rs.Indices.ByteOffset,
					ComponentType: ict,
				},
				Values: AccessorSparseValues{
					BufferView: rs.Values.BufferView,
					ByteOffset: rs.Values.ByteOffset,
				},
			}
		}

		d.Accessors[i] = Accessor{
			Name:          ra.Name,
			BufferView:    bvIdx,
			ByteOffset:    ra.ByteOffset,
			ComponentType: ct,
			Normalized:    ra.Normalized,
			Count:         ra.Count,
			Type:          at,
			Min:           ra.Min,
			Max:           ra.Max,
			Sparse:        sparse,
			Extras:        adoptRawMessage(ra.Extras),
		}
	}
	return nil
}

func (d *Document) loadSamplers(raws []rawSampler) (err error) {
	at := -1
	defer func() { err = itemError(err, "samplers", at) }()
	d.Samplers = make([]Sampler, len(raws))
	for i, rs := range raws {
		at = i
		wrapS := WrapRepeat
		if rs.WrapS != nil {
			wrapS = WrapMode(*rs.WrapS)
		}
		wrapT := WrapRepeat
		if rs.WrapT != nil {
			wrapT = WrapMode(*rs.WrapT)
		}
		d.Samplers[i] = Sampler{
			Name:      rs.Name,
			MagFilter: FilterMode(rs.MagFilter),
			MinFilter: FilterMode(rs.MinFilter),
			WrapS:     wrapS,
			WrapT:     wrapT,
			Extras:    adoptRawMessage(rs.Extras),
		}
	}
	return nil
}

func (d *Document) loadImages(raws []rawImage) (err error) {
	at := -1
	defer func() { err = itemError(err, "images", at) }()
	d.Images = make([]Image, len(raws))
	for i, ri := range raws {
		at = i
		bvIdx := -1
		if ri.BufferView != nil {
			bvIdx = *ri.BufferView
			if bvIdx < 0 || bvIdx >= len(d.BufferViews) {
				return fmt.Errorf("gltf: image %d references invalid bufferView %d", i, bvIdx)
			}
		}
		d.Images[i] = Image{
			Name:       ri.Name,
			URI:        ri.URI,
			MimeType:   ri.MimeType,
			BufferView: bvIdx,
			Extras:     adoptRawMessage(ri.Extras),
			Extensions: adoptExtensions(ri.Extensions),
		}
	}
	return nil
}

func (d *Document) loadTextures(raws []rawTexture) (err error) {
	at := -1
	defer func() { err = itemError(err, "textures", at) }()
	d.Textures = make([]Texture, len(raws))
	for i, rt := range raws {
		at = i
		samplerIdx := -1
		if rt.Sampler != nil {
			samplerIdx = *rt.Sampler
			if samplerIdx < 0 || samplerIdx >= len(d.Samplers) {
				return fmt.Errorf("gltf: texture %d references invalid sampler %d", i, samplerIdx)
			}
		}
		sourceIdx := -1
		if rt.Source != nil {
			sourceIdx = *rt.Source
			if sourceIdx < 0 || sourceIdx >= len(d.Images) {
				return fmt.Errorf("gltf: texture %d references invalid image %d", i, sourceIdx)
			}
		}
		basisIdx, basisErr := textureExtensionSource(rt.Extensions, extTextureBasisU)
		if basisErr != nil {
			return fmt.Errorf("gltf: texture %d: %w", i, basisErr)
		}
		if basisIdx >= len(d.Images) {
			return fmt.Errorf("gltf: texture %d references invalid Basis Universal image %d", i, basisIdx)
		}
		webpIdx, webpErr := textureExtensionSource(rt.Extensions, ExtTextureWebP)
		if webpErr != nil {
			return fmt.Errorf("gltf: texture %d: %w", i, webpErr)
		}
		if webpIdx >= len(d.Images) {
			return fmt.Errorf("gltf: texture %d references invalid WebP image %d", i, webpIdx)
		}
		d.Textures[i] = Texture{
			Name:        rt.Name,
			Sampler:     samplerIdx,
			Source:      sourceIdx,
			BasisSource: basisIdx,
			WebPSource:  webpIdx,
			Extras:      adoptRawMessage(rt.Extras),
			Extensions:  adoptExtensions(rt.Extensions),
		}
	}
	return nil
}

// textureExtensionSource returns the image index selected by a texture source
// extension (KHR_texture_basisu or EXT_texture_webp), or -1 when the texture
// has no such extension. Both extensions require a non-negative integer source,
// so a missing, null, or non-integer source is an error.
func textureExtensionSource(exts map[string]json.RawMessage, extName string) (int, error) {
	raw, ok := exts[extName]
	if !ok {
		return -1, nil
	}
	if !isJSONObject(raw) {
		return -1, fmt.Errorf("gltf: %s must be a JSON object with an integer source", extName)
	}
	var ext struct {
		Source *int `json:"source"`
	}
	if err := json.Unmarshal(raw, &ext); err != nil {
		return -1, fmt.Errorf("gltf: %s must be an object with an integer source: %w", extName, err)
	}
	if ext.Source == nil {
		return -1, fmt.Errorf("gltf: %s has no source image", extName)
	}
	if *ext.Source < 0 {
		return -1, fmt.Errorf("gltf: %s references invalid image %d", extName, *ext.Source)
	}
	return *ext.Source, nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func parseTextureTransformVec2(field string, raw json.RawMessage) ([2]float32, error) {
	if isJSONNull(raw) {
		return [2]float32{}, fmt.Errorf("gltf: %s %s must be a 2-element number array", extTextureTransform, field)
	}
	var elems []*float32
	if err := json.Unmarshal(raw, &elems); err != nil {
		return [2]float32{}, fmt.Errorf("gltf: parse %s %s: %w", extTextureTransform, field, err)
	}
	if len(elems) != 2 {
		return [2]float32{}, fmt.Errorf("gltf: %s %s must have 2 elements, got %d", extTextureTransform, field, len(elems))
	}
	if elems[0] == nil || elems[1] == nil {
		return [2]float32{}, fmt.Errorf("gltf: %s %s elements must be finite numbers", extTextureTransform, field)
	}
	v0, v1 := *elems[0], *elems[1]
	if !finite32(v0) || !finite32(v1) {
		return [2]float32{}, fmt.Errorf("gltf: %s %s elements must be finite numbers", extTextureTransform, field)
	}
	return [2]float32{v0, v1}, nil
}

func parseTextureTransform(extData json.RawMessage) (*TextureTransform, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("gltf: %s must be a JSON object", extTextureTransform)
	}
	var rawTT rawTextureTransform
	if err := json.Unmarshal(extData, &rawTT); err != nil {
		return nil, fmt.Errorf("gltf: parse %s: %w", extTextureTransform, err)
	}
	tt := DefaultTextureTransform()
	if len(rawTT.Offset) > 0 {
		off, err := parseTextureTransformVec2("offset", rawTT.Offset)
		if err != nil {
			return nil, err
		}
		tt.Offset = off
	}
	if len(rawTT.Rotation) > 0 {
		if isJSONNull(rawTT.Rotation) {
			return nil, fmt.Errorf("gltf: %s rotation must be a finite number", extTextureTransform)
		}
		var rot float32
		if err := json.Unmarshal(rawTT.Rotation, &rot); err != nil {
			return nil, fmt.Errorf("gltf: parse %s rotation: %w", extTextureTransform, err)
		}
		if !finite32(rot) {
			return nil, fmt.Errorf("gltf: %s rotation must be finite", extTextureTransform)
		}
		tt.Rotation = rot
	}
	if len(rawTT.Scale) > 0 {
		sc, err := parseTextureTransformVec2("scale", rawTT.Scale)
		if err != nil {
			return nil, err
		}
		tt.Scale = sc
	}
	if len(rawTT.TexCoord) > 0 {
		if isJSONNull(rawTT.TexCoord) {
			return nil, fmt.Errorf("gltf: %s texCoord must be a non-negative integer", extTextureTransform)
		}
		var tc int
		if err := json.Unmarshal(rawTT.TexCoord, &tc); err != nil {
			return nil, fmt.Errorf("gltf: parse %s texCoord: %w", extTextureTransform, err)
		}
		if tc < 0 {
			return nil, fmt.Errorf("gltf: %s has negative texCoord %d", extTextureTransform, tc)
		}
		tt.TexCoord = &tc
	}
	return &tt, nil
}

func (d *Document) parseTextureRef(info *rawTextureInfo, defaultScale, defaultStrength float32) (*TextureRef, error) {
	if info == nil {
		return nil, nil
	}
	if info.Index == nil || *info.Index < 0 || *info.Index >= len(d.Textures) {
		return nil, errors.New("gltf: texture reference has invalid texture index")
	}
	if info.TexCoord < 0 {
		return nil, fmt.Errorf("gltf: texture reference has negative texCoord %d", info.TexCoord)
	}
	ref := &TextureRef{
		TextureIndex: *info.Index,
		TexCoord:     info.TexCoord,
		Scale:        defaultScale,
		Strength:     defaultStrength,
	}
	if info.Scale != nil {
		ref.Scale = *info.Scale
	}
	if info.Strength != nil {
		ref.Strength = *info.Strength
	}
	if extData, ok := info.Extensions[extTextureTransform]; ok {
		tt, err := parseTextureTransform(extData)
		if err != nil {
			return nil, err
		}
		ref.Transform = tt
	}
	return ref, nil
}

func (d *Document) loadMaterials(raws []rawMaterial) (err error) {
	at := -1
	defer func() { err = itemError(err, "materials", at) }()
	d.Materials = make([]Material, len(raws))
	for i, rm := range raws {
		at = i
		mat := Material{
			Name:            rm.Name,
			BaseColorFactor: math3d.Vec4One(),
			MetallicFactor:  1,
			RoughnessFactor: 1,
			EmissiveFactor:  math3d.Vec3Zero(),
			AlphaMode:       AlphaOpaque,
			AlphaCutoff:     0.5,
			DoubleSided:     rm.DoubleSided,
			Extras:          adoptRawMessage(rm.Extras),
			Extensions:      adoptExtensions(rm.Extensions),
		}
		if rm.AlphaMode != "" {
			switch AlphaMode(rm.AlphaMode) {
			case AlphaOpaque, AlphaMask, AlphaBlend:
				mat.AlphaMode = AlphaMode(rm.AlphaMode)
			default:
				return fmt.Errorf("gltf: material %d has unknown alphaMode %q", i, rm.AlphaMode)
			}
		}
		if rm.AlphaCutoff != nil {
			mat.AlphaCutoff = *rm.AlphaCutoff
		}
		if rm.EmissiveFactor != nil {
			e := *rm.EmissiveFactor
			mat.EmissiveFactor = math3d.Vec3{X: e[0], Y: e[1], Z: e[2]}
		}
		if rm.PBRMetallicRoughness != nil {
			pbr := rm.PBRMetallicRoughness
			if pbr.BaseColorFactor != nil {
				c := *pbr.BaseColorFactor
				mat.BaseColorFactor = math3d.Vec4{X: c[0], Y: c[1], Z: c[2], W: c[3]}
			}
			if pbr.MetallicFactor != nil {
				mat.MetallicFactor = *pbr.MetallicFactor
			}
			if pbr.RoughnessFactor != nil {
				mat.RoughnessFactor = *pbr.RoughnessFactor
			}
			var err error
			if mat.BaseColorTexture, err = d.parseTextureRef(pbr.BaseColorTexture, 1, 1); err != nil {
				return fmt.Errorf("gltf: material %d baseColorTexture: %w", i, err)
			}
			if mat.MetallicRoughnessTexture, err = d.parseTextureRef(pbr.MetallicRoughnessTexture, 1, 1); err != nil {
				return fmt.Errorf("gltf: material %d metallicRoughnessTexture: %w", i, err)
			}
		}
		var err error
		if mat.NormalTexture, err = d.parseTextureRef(rm.NormalTexture, 1, 1); err != nil {
			return fmt.Errorf("gltf: material %d normalTexture: %w", i, err)
		}
		if mat.OcclusionTexture, err = d.parseTextureRef(rm.OcclusionTexture, 1, 1); err != nil {
			return fmt.Errorf("gltf: material %d occlusionTexture: %w", i, err)
		}
		if mat.EmissiveTexture, err = d.parseTextureRef(rm.EmissiveTexture, 1, 1); err != nil {
			return fmt.Errorf("gltf: material %d emissiveTexture: %w", i, err)
		}
		if _, ok := rm.Extensions["KHR_materials_unlit"]; ok {
			mat.Unlit = true
		}
		if err := d.parseMaterialExtensions(&mat, i, rm.Extensions); err != nil {
			return err
		}
		if raw, ok := rm.Extensions[ExtMaterialsPBRSpecularGlossiness]; ok && rm.PBRMetallicRoughness == nil {
			if err := d.convertSpecularGlossiness(&mat, raw); err != nil {
				return fmt.Errorf("gltf: material %d %w", i, err)
			}
		}
		d.Materials[i] = mat
	}
	return nil
}

func (d *Document) loadVariants(exts map[string]json.RawMessage) error {
	rawExt, ok := exts[extMaterialsVariants]
	if !ok {
		return nil
	}
	field := loaderr.Path("extensions", extMaterialsVariants)
	if !isJSONObject(rawExt) {
		return loaderr.Errorf(field, fixGLTF, "gltf: %s must be a JSON object", extMaterialsVariants)
	}
	var parsed rawVariantsExt
	if err := json.Unmarshal(rawExt, &parsed); err != nil {
		return loaderr.Errorf(field, fixGLTF, "gltf: parse %s: %w", extMaterialsVariants, err)
	}
	if len(parsed.Variants) == 0 {
		return loaderr.Errorf(field, fixGLTF, "gltf: %s requires a non-empty variants array", extMaterialsVariants)
	}
	d.Variants = make([]MaterialVariant, len(parsed.Variants))
	for i, rawItem := range parsed.Variants {
		if !isJSONObject(rawItem) {
			return loaderr.Errorf(field, fixGLTF, "gltf: %s variant %d must be a JSON object", extMaterialsVariants, i)
		}
		var rv rawVariant
		if err := json.Unmarshal(rawItem, &rv); err != nil {
			return loaderr.Errorf(field, fixGLTF, "gltf: parse %s variant %d: %w", extMaterialsVariants, i, err)
		}
		if rv.Name == nil {
			return loaderr.Errorf(field, fixGLTF, "gltf: %s variant %d is missing required name", extMaterialsVariants, i)
		}
		d.Variants[i] = MaterialVariant{
			Name:   *rv.Name,
			Extras: adoptRawMessage(rv.Extras),
		}
	}
	return nil
}

func (d *Document) parsePrimitiveVariants(mi, pi int, extData json.RawMessage) (map[int]int, error) {
	if !isJSONObject(extData) {
		return nil, fmt.Errorf("gltf: mesh %d primitive %d %s must be a JSON object", mi, pi, extMaterialsVariants)
	}
	var parsed rawPrimitiveVariantsExt
	if err := json.Unmarshal(extData, &parsed); err != nil {
		return nil, fmt.Errorf("gltf: mesh %d primitive %d parse %s: %w", mi, pi, extMaterialsVariants, err)
	}
	if len(parsed.Mappings) == 0 {
		return nil, fmt.Errorf("gltf: mesh %d primitive %d %s requires a non-empty mappings array", mi, pi, extMaterialsVariants)
	}
	mappings := make(map[int]int)
	for ki, rawMap := range parsed.Mappings {
		if !isJSONObject(rawMap) {
			return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d must be a JSON object", mi, pi, extMaterialsVariants, ki)
		}
		var m rawVariantMapping
		if err := json.Unmarshal(rawMap, &m); err != nil {
			return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d: %w", mi, pi, extMaterialsVariants, ki, err)
		}
		if m.Material == nil || *m.Material < 0 || *m.Material >= len(d.Materials) {
			return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d invalid material", mi, pi, extMaterialsVariants, ki)
		}
		if len(m.Variants) == 0 {
			return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d requires a non-empty variants array", mi, pi, extMaterialsVariants, ki)
		}
		for _, vPtr := range m.Variants {
			if vPtr == nil {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d contains null variant index", mi, pi, extMaterialsVariants, ki)
			}
			vIdx := *vPtr
			if vIdx < 0 || vIdx >= len(d.Variants) {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d %s mapping %d invalid variant %d", mi, pi, extMaterialsVariants, ki, vIdx)
			}
			if _, exists := mappings[vIdx]; exists {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d %s variant %d is mapped more than once", mi, pi, extMaterialsVariants, vIdx)
			}
			mappings[vIdx] = *m.Material
		}
	}
	return mappings, nil
}

func (d *Document) loadCameras(raws []rawCamera) (err error) {
	at := -1
	defer func() { err = itemError(err, "cameras", at) }()
	d.Cameras = make([]Camera, len(raws))
	for i, rc := range raws {
		at = i
		cam := Camera{
			Name:   rc.Name,
			Type:   CameraType(rc.Type),
			Extras: adoptRawMessage(rc.Extras),
		}
		switch cam.Type {
		case CameraPerspective:
			if rc.Perspective == nil {
				return fmt.Errorf("gltf: camera %d missing perspective parameters", i)
			}
			cam.AspectRatio = rc.Perspective.AspectRatio
			cam.YFOV = rc.Perspective.YFOV
			cam.ZNear = rc.Perspective.ZNear
			cam.ZFar = rc.Perspective.ZFar
		case CameraOrthographic:
			if rc.Orthographic == nil {
				return fmt.Errorf("gltf: camera %d missing orthographic parameters", i)
			}
			cam.XMag = rc.Orthographic.XMag
			cam.YMag = rc.Orthographic.YMag
			cam.ZNear = rc.Orthographic.ZNear
			cam.ZFar = rc.Orthographic.ZFar
		default:
			return fmt.Errorf("gltf: camera %d has unsupported type %q", i, rc.Type)
		}
		d.Cameras[i] = cam
	}
	return nil
}

func (d *Document) decodedLimit() uint64 {
	if d != nil && d.maxDecodedBytes > 0 {
		return d.maxDecodedBytes
	}
	return DefaultMaxDecodedBytes
}

func (d *Document) chargeDecodedBytes(acc *uint64, n uint64) error {
	limit := d.decodedLimit()
	if n > limit || *acc > limit-n {
		return errors.New("gltf: decoded geometry exceeds safety limit")
	}
	*acc += n
	return nil
}

type meshAttrSlabCounts struct {
	pos, norm, uv, vec4, joints, idx int
	uvSets, vec4Sets, jointsSets     int
	targets                          int
}

type meshAttrSlabs struct {
	pos        []math3d.Vec3
	norm       []math3d.Vec3
	uv         []math3d.Vec2
	vec4       []math3d.Vec4
	joints     [][4]uint16
	idx        []uint32
	uvSets     [][]math3d.Vec2
	vec4Sets   [][]math3d.Vec4
	jointsSets [][][4]uint16
	targets    []MorphTarget

	posOff, normOff, uvOff, vec4Off, jointsOff, idxOff int
	uvSetsOff, vec4SetsOff, jointsSetsOff, targetsOff  int
}

func (s *meshAttrSlabs) init(c meshAttrSlabCounts) {
	if c.pos > 0 {
		s.pos = make([]math3d.Vec3, c.pos)
	}
	if c.norm > 0 {
		s.norm = make([]math3d.Vec3, c.norm)
	}
	if c.uv > 0 {
		s.uv = make([]math3d.Vec2, c.uv)
	}
	if c.vec4 > 0 {
		s.vec4 = make([]math3d.Vec4, c.vec4)
	}
	if c.joints > 0 {
		s.joints = make([][4]uint16, c.joints)
	}
	if c.idx > 0 {
		s.idx = make([]uint32, c.idx)
	}
	if c.uvSets > 0 {
		s.uvSets = make([][]math3d.Vec2, c.uvSets)
	}
	if c.vec4Sets > 0 {
		s.vec4Sets = make([][]math3d.Vec4, c.vec4Sets)
	}
	if c.jointsSets > 0 {
		s.jointsSets = make([][][4]uint16, c.jointsSets)
	}
	if c.targets > 0 {
		s.targets = make([]MorphTarget, c.targets)
	}
}

func (s *meshAttrSlabs) allocPos(n int) []math3d.Vec3 {
	if n > 0 && s.posOff+n <= len(s.pos) {
		out := s.pos[s.posOff : s.posOff+n : s.posOff+n]
		s.posOff += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocNorm(n int) []math3d.Vec3 {
	if n > 0 && s.normOff+n <= len(s.norm) {
		out := s.norm[s.normOff : s.normOff+n : s.normOff+n]
		s.normOff += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocUV(n int) []math3d.Vec2 {
	if n > 0 && s.uvOff+n <= len(s.uv) {
		out := s.uv[s.uvOff : s.uvOff+n : s.uvOff+n]
		s.uvOff += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocVec4(n int) []math3d.Vec4 {
	if n > 0 && s.vec4Off+n <= len(s.vec4) {
		out := s.vec4[s.vec4Off : s.vec4Off+n : s.vec4Off+n]
		s.vec4Off += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocJoints(n int) [][4]uint16 {
	if n > 0 && s.jointsOff+n <= len(s.joints) {
		out := s.joints[s.jointsOff : s.jointsOff+n : s.jointsOff+n]
		s.jointsOff += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocIdx(n int) []uint32 {
	if n > 0 && s.idxOff+n <= len(s.idx) {
		out := s.idx[s.idxOff : s.idxOff+n : s.idxOff+n]
		s.idxOff += n
		return out
	}
	return nil
}

func (s *meshAttrSlabs) allocUVSets(n int) [][]math3d.Vec2 {
	if n > 0 && s.uvSetsOff+n <= len(s.uvSets) {
		out := s.uvSets[s.uvSetsOff : s.uvSetsOff+n : s.uvSetsOff+n]
		s.uvSetsOff += n
		return out
	}
	return make([][]math3d.Vec2, n)
}

func (s *meshAttrSlabs) allocVec4Sets(n int) [][]math3d.Vec4 {
	if n > 0 && s.vec4SetsOff+n <= len(s.vec4Sets) {
		out := s.vec4Sets[s.vec4SetsOff : s.vec4SetsOff+n : s.vec4SetsOff+n]
		s.vec4SetsOff += n
		return out
	}
	return make([][]math3d.Vec4, n)
}

func (s *meshAttrSlabs) allocJointsSets(n int) [][][4]uint16 {
	if n > 0 && s.jointsSetsOff+n <= len(s.jointsSets) {
		out := s.jointsSets[s.jointsSetsOff : s.jointsSetsOff+n : s.jointsSetsOff+n]
		s.jointsSetsOff += n
		return out
	}
	return make([][][4]uint16, n)
}

func (s *meshAttrSlabs) allocTargets(n int) []MorphTarget {
	if n > 0 && s.targetsOff+n <= len(s.targets) {
		out := s.targets[s.targetsOff : s.targetsOff+n : s.targetsOff+n]
		s.targetsOff += n
		return out
	}
	return make([]MorphTarget, n)
}

type primCheckFlags struct {
	posFinite    bool
	nrmFinite    bool
	tanFinite    bool
	uvFinite     bool
	colFinite    bool
	wgtFinite    bool
	targetFinite bool
	idxChecked   bool
	maxIdx       uint32
}

// readTargetSets decodes the TEXCOORD_n and COLOR_n deltas of morph target attributes rt into t.TexCoords and t.Colors, at index n. A set is read only when the primitive, whose attributes are base, has it too, as glTF 2.0 §3.7.2.2 requires, so a stray set number cannot make the slices long. Names that are not exactly TEXCOORD_ or COLOR_ followed by a decimal set number are left to other readers.
func (d *Document) readTargetSets(rt, base map[string]int, t *MorphTarget, decodedBytes *uint64) (bool, error) {
	allFinite := true
	for _, name := range slices.Sorted(maps.Keys(rt)) {
		accIdx := rt[name]
		isUV := strings.HasPrefix(name, "TEXCOORD_")
		if !isUV && !strings.HasPrefix(name, "COLOR_") {
			continue
		}
		digits := name[strings.IndexByte(name, '_')+1:]
		set, err := strconv.Atoi(digits)
		if _, inBase := base[name]; err != nil || set < 0 || set >= len(base) || strconv.Itoa(set) != digits || !inBase {
			continue
		}
		if accIdx < 0 || accIdx >= len(d.Accessors) {
			return false, fmt.Errorf("invalid %s accessor %d", name, accIdx)
		}
		acc := d.Accessors[accIdx]
		if isUV {
			if err := d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*8); err != nil {
				return false, err
			}
			uv, fin, err := d.readVec2Into(accIdx, nil)
			if err != nil {
				return false, fmt.Errorf("%s: %w", name, err)
			}
			allFinite = allFinite && fin
			for len(t.TexCoords) <= set {
				t.TexCoords = append(t.TexCoords, nil)
			}
			t.TexCoords[set] = uv
			continue
		}
		if err := d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*16); err != nil {
			return false, err
		}
		var colors []math3d.Vec4
		var fin bool
		switch acc.Type {
		case AccessorVec4:
			if colors, fin, err = d.readVec4Into(accIdx, nil); err != nil {
				return false, fmt.Errorf("%s: %w", name, err)
			}
		case AccessorVec3:
			if colors, fin, err = d.readVec3AsVec4Into(accIdx, 0, nil); err != nil {
				return false, fmt.Errorf("%s: %w", name, err)
			}
		default:
			return false, fmt.Errorf("%s must be VEC3 or VEC4, got %s", name, acc.Type)
		}
		allFinite = allFinite && fin
		for len(t.Colors) <= set {
			t.Colors = append(t.Colors, nil)
		}
		t.Colors[set] = colors
	}
	return allFinite, nil
}

// bytesAllZero reports whether every byte in b is 0 using 8-byte little-endian loads.
func bytesAllZero(b []byte) bool {
	i := 0
	for ; i+8 <= len(b); i += 8 {
		if binary.LittleEndian.Uint64(b[i:i+8]) != 0 {
			return false
		}
	}
	for ; i < len(b); i++ {
		if b[i] != 0 {
			return false
		}
	}
	return true
}

// isZeroVec3Accessor reports whether accessorIndex is a valid VEC3 accessor
// whose decoded values are guaranteed to be all zero (either a zero-initialized
// bufferView-less accessor without active sparse overrides, or a tightly packed
// float32 bufferView slice of all-zero bytes).
func (d *Document) isZeroVec3Accessor(accessorIndex int) bool {
	if accessorIndex < 0 || accessorIndex >= len(d.Accessors) {
		return false
	}
	acc := &d.Accessors[accessorIndex]
	if acc.Type != AccessorVec3 || acc.Count <= 0 {
		return false
	}
	if acc.BufferView < 0 {
		return acc.Sparse == nil || acc.Sparse.Count == 0
	}
	if acc.Sparse != nil || acc.ComponentType != ComponentFloat {
		return false
	}
	if acc.BufferView >= len(d.BufferViews) {
		return false
	}
	bv := &d.BufferViews[acc.BufferView]
	if bv.ByteStride != 0 && bv.ByteStride != 12 {
		return false
	}
	if bv.Buffer < 0 || bv.Buffer >= len(d.Buffers) {
		return false
	}
	buf := d.Buffers[bv.Buffer].Data
	need := uint64(acc.Count) * 12
	off := uint64(bv.ByteOffset) + uint64(acc.ByteOffset)
	if off > uint64(len(buf)) || need > uint64(len(buf))-off || uint64(acc.ByteOffset)+need > uint64(bv.ByteLength) {
		return false
	}
	return bytesAllZero(buf[off : off+need])
}

func (d *Document) loadMeshes(raws []rawMesh, decodedBytes *uint64) (meshMaxJoints [][]int32, err error) {
	at := -1
	defer func() { err = itemError(err, "meshes", at) }()
	d.Meshes = make([]Mesh, len(raws))
	if len(raws) == 0 {
		return nil, nil
	}

	// Pre-scan primitive attribute counts across all meshes so attributes can be
	// carved from contiguous slabs partitioned by GC retention class (positions and
	// indices stay live after scenemodel.DropUploadedData; normals, UVs, tangents,
	// colors, weights, and joints are dropped; morph primitives use separate slabs
	// so they never pin rigid/GPU-skinned droppable slabs).
	// Deduplicate repeated accessor references within the same slab class and fold
	// all-zero morph target VEC3 accessors into one shared read-only zero slice.
	const (
		accZeroTarget uint8 = 1 << 0
		accRigidSeen  uint8 = 1 << 1
		accRigidMulti uint8 = 1 << 2
		accMorphSeen  uint8 = 1 << 3
		accMorphMulti uint8 = 1 << 4
	)
	var accFlagsStack [256]uint8
	var accFlags []uint8
	if len(d.Accessors) <= len(accFlagsStack) {
		accFlags = accFlagsStack[:len(d.Accessors)]
	} else {
		accFlags = make([]uint8, len(d.Accessors))
	}
	markSlabAcc := func(accIdx int, isMorph bool) (first bool) {
		if isMorph {
			if accFlags[accIdx]&accMorphSeen != 0 {
				accFlags[accIdx] |= accMorphMulti
				return false
			}
			accFlags[accIdx] |= accMorphSeen
			return true
		}
		if accFlags[accIdx]&accRigidSeen != 0 {
			accFlags[accIdx] |= accRigidMulti
			return false
		}
		accFlags[accIdx] |= accRigidSeen
		return true
	}

	var (
		rigidCounts       meshAttrSlabCounts
		morphCounts       meshAttrSlabCounts
		maxZeroTargetVec3 int
		totalPrims        int
		estBytes          uint64
		canSlab           = true
	)
	limit := d.decodedLimit()
	remBytes := uint64(0)
	if *decodedBytes < limit {
		remBytes = limit - *decodedBytes
	}
	addBytes := func(n uint64) bool {
		if n > remBytes || estBytes > remBytes-n {
			return false
		}
		estBytes += n
		return true
	}
	accCount := func(idx int) (int, bool) {
		if idx < 0 || idx >= len(d.Accessors) || d.Accessors[idx].Count < 0 {
			return 0, false
		}
		return d.Accessors[idx].Count, true
	}

	for mi := range raws {
		rm := &raws[mi]
		totalPrims += len(rm.Primitives)
		if !canSlab {
			continue
		}
		for pi := range rm.Primitives {
			rp := &rm.Primitives[pi]
			isMorph := len(rp.Targets) > 0
			c := &rigidCounts
			if isMorph {
				c = &morphCounts
			}
			if accIdx, ok := rp.Attributes["POSITION"]; ok {
				n, ok := accCount(accIdx)
				if !ok || !addBytes(uint64(n)*12) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx, isMorph) {
					c.pos += n
				}
			}
			if accIdx, ok := rp.Attributes["NORMAL"]; ok {
				n, ok := accCount(accIdx)
				if !ok || !addBytes(uint64(n)*12) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx, isMorph) {
					c.norm += n
				}
			}
			if accIdx, ok := rp.Attributes["TANGENT"]; ok {
				n, ok := accCount(accIdx)
				if !ok || !addBytes(uint64(n)*16) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx, isMorph) {
					c.vec4 += n
				}
			}
			if accIdx, ok := rp.Attributes["TEXCOORD_0"]; ok {
				n, ok := accCount(accIdx)
				if !ok || !addBytes(uint64(n)*8) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx, isMorph) {
					c.uv += n
				}
				uvSetCount := 1
				if accIdx1, ok1 := rp.Attributes["TEXCOORD_1"]; ok1 {
					n1, ok := accCount(accIdx1)
					if !ok || !addBytes(uint64(n1)*8) {
						canSlab = false
						break
					}
					if markSlabAcc(accIdx1, isMorph) {
						c.uv += n1
					}
					uvSetCount = 2
					for set := 2; ; set++ {
						accIdxN, okN := rp.Attributes[indexedAttrName("TEXCOORD_", set)]
						if !okN {
							break
						}
						nn, ok := accCount(accIdxN)
						if !ok || !addBytes(uint64(nn)*8) {
							canSlab = false
							break
						}
						if markSlabAcc(accIdxN, isMorph) {
							c.uv += nn
						}
						uvSetCount++
					}
					if !canSlab {
						break
					}
				}
				c.uvSets += uvSetCount
			} else if accIdx1, ok1 := rp.Attributes["TEXCOORD_1"]; ok1 {
				n1, ok := accCount(accIdx1)
				if !ok || !addBytes(uint64(n1)*8) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx1, isMorph) {
					c.uv += n1
				}
			}
			colSets := 0
			for set := 0; ; set++ {
				accIdx, ok := rp.Attributes[indexedAttrName("COLOR_", set)]
				if !ok {
					break
				}
				n, ok := accCount(accIdx)
				if !ok || !addBytes(uint64(n)*16) {
					canSlab = false
					break
				}
				if markSlabAcc(accIdx, isMorph) {
					c.vec4 += n
				}
				colSets++
			}
			if !canSlab {
				break
			}
			c.vec4Sets += colSets
			skinSets := 0
			for set := 0; ; set++ {
				jAcc, hasJ := rp.Attributes[indexedAttrName("JOINTS_", set)]
				wAcc, hasW := rp.Attributes[indexedAttrName("WEIGHTS_", set)]
				if !hasJ && !hasW {
					break
				}
				if hasJ {
					n, ok := accCount(jAcc)
					if !ok || !addBytes(uint64(n)*8) {
						canSlab = false
						break
					}
					if markSlabAcc(jAcc, isMorph) {
						c.joints += n
					}
				}
				if hasW {
					n, ok := accCount(wAcc)
					if !ok || !addBytes(uint64(n)*16) {
						canSlab = false
						break
					}
					if markSlabAcc(wAcc, isMorph) {
						c.vec4 += n
					}
				}
				skinSets++
			}
			if !canSlab {
				break
			}
			if skinSets > 0 {
				c.jointsSets += skinSets
				c.vec4Sets += skinSets
			}
			if rp.Indices != nil {
				n, ok := accCount(*rp.Indices)
				if !ok || !addBytes(uint64(n)*4) {
					canSlab = false
					break
				}
				if markSlabAcc(*rp.Indices, isMorph) {
					c.idx += n
				}
			}
			if isMorph {
				c.targets += len(rp.Targets)
				for _, rt := range rp.Targets {
					if accIdx, ok := rt["POSITION"]; ok {
						n, ok := accCount(accIdx)
						if !ok || !addBytes(uint64(n)*12) {
							canSlab = false
							break
						}
						if accFlags[accIdx]&accZeroTarget != 0 || (accFlags[accIdx]&accMorphSeen == 0 && d.isZeroVec3Accessor(accIdx)) {
							accFlags[accIdx] |= accZeroTarget
							if n > maxZeroTargetVec3 {
								maxZeroTargetVec3 = n
							}
						} else if markSlabAcc(accIdx, true) {
							c.pos += n
						}
					}
					if accIdx, ok := rt["NORMAL"]; ok {
						n, ok := accCount(accIdx)
						if !ok || !addBytes(uint64(n)*12) {
							canSlab = false
							break
						}
						if accFlags[accIdx]&accZeroTarget != 0 || (accFlags[accIdx]&accMorphSeen == 0 && d.isZeroVec3Accessor(accIdx)) {
							accFlags[accIdx] |= accZeroTarget
							if n > maxZeroTargetVec3 {
								maxZeroTargetVec3 = n
							}
						} else if markSlabAcc(accIdx, true) {
							c.norm += n
						}
					}
					if accIdx, ok := rt["TANGENT"]; ok {
						n, ok := accCount(accIdx)
						if !ok || !addBytes(uint64(n)*12) {
							canSlab = false
							break
						}
						if accFlags[accIdx]&accZeroTarget != 0 || (accFlags[accIdx]&accMorphSeen == 0 && d.isZeroVec3Accessor(accIdx)) {
							accFlags[accIdx] |= accZeroTarget
							if n > maxZeroTargetVec3 {
								maxZeroTargetVec3 = n
							}
						} else if markSlabAcc(accIdx, true) {
							c.norm += n
						}
					}
				}
				if !canSlab {
					break
				}
			}
		}
	}

	var (
		rigidSlabs     meshAttrSlabs
		morphSlabs     meshAttrSlabs
		zeroTargetVec3 []math3d.Vec3
		primSlab       []Primitive
		primOff        int
	)
	if totalPrims > 0 {
		primSlab = make([]Primitive, totalPrims)
	}
	if canSlab {
		rigidSlabs.init(rigidCounts)
		morphSlabs.init(morphCounts)
		if maxZeroTargetVec3 > 0 {
			zeroTargetVec3 = make([]math3d.Vec3, maxZeroTargetVec3)
		}
	}

	type cachedPosEntry struct {
		pos    []math3d.Vec3
		bounds math3d.AABB
		fin    bool
	}
	type cachedVec3Entry struct {
		vals []math3d.Vec3
		fin  bool
	}
	type cachedVec2Entry struct {
		vals []math3d.Vec2
		fin  bool
	}
	type cachedVec4Entry struct {
		vals []math3d.Vec4
		fin  bool
	}
	type cachedJointsEntry struct {
		vals [][4]uint16
		maxJ uint16
	}
	type cachedIdxEntry struct {
		vals   []uint32
		maxIdx uint32
	}
	type attrCacheKey struct {
		accIdx  int
		isMorph bool
	}
	var (
		posCache    map[attrCacheKey]cachedPosEntry
		vec3Cache   map[attrCacheKey]cachedVec3Entry
		vec2Cache   map[attrCacheKey]cachedVec2Entry
		vec4Cache   map[attrCacheKey]cachedVec4Entry
		colorCache  map[attrCacheKey]cachedVec4Entry
		jointsCache map[attrCacheKey]cachedJointsEntry
		idxCache    map[attrCacheKey]cachedIdxEntry
	)
	isMultiAcc := func(accIdx int, isMorph bool) bool {
		if !canSlab {
			return false
		}
		if isMorph {
			return accFlags[accIdx]&accMorphMulti != 0
		}
		return accFlags[accIdx]&accRigidMulti != 0
	}

	for mi, rm := range raws {
		at = mi
		var prims []Primitive
		if len(rm.Primitives) > 0 {
			prims = primSlab[primOff : primOff+len(rm.Primitives) : primOff+len(rm.Primitives)]
			primOff += len(rm.Primitives)
		} else {
			prims = make([]Primitive, 0)
		}
		mesh := Mesh{
			Name:       rm.Name,
			Primitives: prims,
			Weights:    rm.Weights,
			Extras:     adoptRawMessage(rm.Extras),
			Extensions: adoptExtensions(rm.Extensions),
		}
		for pi, rp := range rm.Primitives {
			mode := ModeTriangles
			if rp.Mode != nil {
				mode = PrimitiveMode(*rp.Mode)
				if mode < ModePoints || mode > ModeTriangleFan {
					return nil, fmt.Errorf("gltf: mesh %d primitive %d invalid mode %d", mi, pi, mode)
				}
			}
			matIdx := -1
			if rp.Material != nil {
				matIdx = *rp.Material
				if matIdx < 0 || matIdx >= len(d.Materials) {
					return nil, fmt.Errorf("gltf: mesh %d primitive %d invalid material %d", mi, pi, matIdx)
				}
			}

			if _, ok := rp.Extensions[extDraco]; ok {
				var err error
				if mode, err = d.decodeDracoPrimitive(mi, pi, rp, mode, decodedBytes); err != nil {
					return nil, err
				}
			}

			isMorph := len(rp.Targets) > 0
			slabs := &rigidSlabs
			if isMorph {
				slabs = &morphSlabs
			}

			prim := Primitive{
				Mode:       mode,
				Material:   matIdx,
				Bounds:     math3d.AABBEmpty(),
				Attributes: rp.Attributes,
				Extras:     adoptRawMessage(rp.Extras),
			}
			chk := primCheckFlags{
				posFinite:    true,
				nrmFinite:    true,
				tanFinite:    true,
				uvFinite:     true,
				colFinite:    true,
				wgtFinite:    true,
				targetFinite: true,
			}

			// Validate all attribute accessor indices exist.
			for attrName, accIdx := range rp.Attributes {
				if accIdx < 0 || accIdx >= len(d.Accessors) {
					return nil, fmt.Errorf("gltf: mesh %d primitive %d attribute %q invalid accessor %d", mi, pi, attrName, accIdx)
				}
			}

			if accIdx, ok := rp.Attributes["POSITION"]; ok {
				cnt := d.Accessors[accIdx].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*12); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
				if e, hit := posCache[key]; hit {
					prim.Positions = e.pos
					prim.Bounds = e.bounds
					chk.posFinite = e.fin
				} else {
					pos, bounds, fin, err := d.readVec3Into(accIdx, slabs.allocPos(cnt), true)
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d POSITION: %w", mi, pi, err)
					}
					prim.Positions = pos
					prim.Bounds = bounds
					chk.posFinite = fin
					if isMultiAcc(accIdx, isMorph) {
						if posCache == nil {
							posCache = make(map[attrCacheKey]cachedPosEntry)
						}
						posCache[key] = cachedPosEntry{pos: pos, bounds: bounds, fin: fin}
					}
				}
			}
			if accIdx, ok := rp.Attributes["NORMAL"]; ok {
				cnt := d.Accessors[accIdx].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*12); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
				if e, hit := vec3Cache[key]; hit {
					prim.Normals = e.vals
					chk.nrmFinite = e.fin
				} else {
					norms, _, fin, err := d.readVec3Into(accIdx, slabs.allocNorm(cnt), false)
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d NORMAL: %w", mi, pi, err)
					}
					prim.Normals = norms
					chk.nrmFinite = fin
					if isMultiAcc(accIdx, isMorph) {
						if vec3Cache == nil {
							vec3Cache = make(map[attrCacheKey]cachedVec3Entry)
						}
						vec3Cache[key] = cachedVec3Entry{vals: norms, fin: fin}
					}
				}
			}
			if accIdx, ok := rp.Attributes["TANGENT"]; ok {
				cnt := d.Accessors[accIdx].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*16); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
				if e, hit := vec4Cache[key]; hit {
					prim.Tangents = e.vals
					chk.tanFinite = e.fin
				} else {
					tans, fin, err := d.readVec4Into(accIdx, slabs.allocVec4(cnt))
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d TANGENT: %w", mi, pi, err)
					}
					prim.Tangents = tans
					chk.tanFinite = fin
					if isMultiAcc(accIdx, isMorph) {
						if vec4Cache == nil {
							vec4Cache = make(map[attrCacheKey]cachedVec4Entry)
						}
						vec4Cache[key] = cachedVec4Entry{vals: tans, fin: fin}
					}
				}
			}
			if accIdx, ok := rp.Attributes["TEXCOORD_0"]; ok {
				cnt := d.Accessors[accIdx].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*8); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
				if e, hit := vec2Cache[key]; hit {
					prim.TexCoords0 = e.vals
					chk.uvFinite = chk.uvFinite && e.fin
				} else {
					uv, fin, err := d.readVec2Into(accIdx, slabs.allocUV(cnt))
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d TEXCOORD_0: %w", mi, pi, err)
					}
					prim.TexCoords0 = uv
					chk.uvFinite = chk.uvFinite && fin
					if isMultiAcc(accIdx, isMorph) {
						if vec2Cache == nil {
							vec2Cache = make(map[attrCacheKey]cachedVec2Entry)
						}
						vec2Cache[key] = cachedVec2Entry{vals: uv, fin: fin}
					}
				}
			}
			if accIdx, ok := rp.Attributes["TEXCOORD_1"]; ok {
				cnt := d.Accessors[accIdx].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*8); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
				if e, hit := vec2Cache[key]; hit {
					prim.TexCoords1 = e.vals
					chk.uvFinite = chk.uvFinite && e.fin
				} else {
					uv, fin, err := d.readVec2Into(accIdx, slabs.allocUV(cnt))
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d TEXCOORD_1: %w", mi, pi, err)
					}
					prim.TexCoords1 = uv
					chk.uvFinite = chk.uvFinite && fin
					if isMultiAcc(accIdx, isMorph) {
						if vec2Cache == nil {
							vec2Cache = make(map[attrCacheKey]cachedVec2Entry)
						}
						vec2Cache[key] = cachedVec2Entry{vals: uv, fin: fin}
					}
				}
			}
			// UV sets are numbered from 0 without gaps (glTF 2.0 §3.7.2.1), so TexCoords stops at the first missing TEXCOORD_n; a later set stays reachable through PrimitiveTexCoords.
			if prim.TexCoords0 != nil {
				uvSetCount := 1
				if prim.TexCoords1 != nil {
					uvSetCount = 2
					for set := 2; ; set++ {
						if _, ok := rp.Attributes[indexedAttrName("TEXCOORD_", set)]; !ok {
							break
						}
						uvSetCount++
					}
				}
				tcSets := slabs.allocUVSets(uvSetCount)
				tcSets[0] = prim.TexCoords0
				if uvSetCount >= 2 {
					tcSets[1] = prim.TexCoords1
					for set := 2; set < uvSetCount; set++ {
						name := indexedAttrName("TEXCOORD_", set)
						accIdx := rp.Attributes[name]
						cnt := d.Accessors[accIdx].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*8); err != nil {
							return nil, err
						}
						key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
						if e, hit := vec2Cache[key]; hit {
							tcSets[set] = e.vals
							chk.uvFinite = chk.uvFinite && e.fin
						} else {
							uv, fin, err := d.readVec2Into(accIdx, slabs.allocUV(cnt))
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, name, err)
							}
							tcSets[set] = uv
							chk.uvFinite = chk.uvFinite && fin
							if isMultiAcc(accIdx, isMorph) {
								if vec2Cache == nil {
									vec2Cache = make(map[attrCacheKey]cachedVec2Entry)
								}
								vec2Cache[key] = cachedVec2Entry{vals: uv, fin: fin}
							}
						}
					}
				}
				prim.TexCoords = tcSets
			}
			// Color sets are numbered from 0 without gaps (glTF 2.0 §3.7.2.1), so Colors stops at the first missing COLOR_n.
			colSetCount := 0
			for set := 0; ; set++ {
				if _, ok := rp.Attributes[indexedAttrName("COLOR_", set)]; !ok {
					break
				}
				colSetCount++
			}
			if colSetCount > 0 {
				colSets := slabs.allocVec4Sets(colSetCount)
				for set := 0; set < colSetCount; set++ {
					name := indexedAttrName("COLOR_", set)
					accIdx := rp.Attributes[name]
					acc := d.Accessors[accIdx]
					if err := d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*16); err != nil {
						return nil, err
					}
					key := attrCacheKey{accIdx: accIdx, isMorph: isMorph}
					if e, hit := colorCache[key]; hit {
						colSets[set] = e.vals
						chk.colFinite = chk.colFinite && e.fin
						continue
					}
					var colors []math3d.Vec4
					var fin bool
					switch acc.Type {
					case AccessorVec4:
						var err error
						colors, fin, err = d.readVec4Into(accIdx, slabs.allocVec4(acc.Count))
						if err != nil {
							return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, name, err)
						}
					case AccessorVec3:
						var err error
						colors, fin, err = d.readVec3AsVec4Into(accIdx, 1, slabs.allocVec4(acc.Count))
						if err != nil {
							return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, name, err)
						}
					default:
						return nil, fmt.Errorf("gltf: mesh %d primitive %d %s must be VEC3 or VEC4, got %s", mi, pi, name, acc.Type)
					}
					colSets[set] = colors
					chk.colFinite = chk.colFinite && fin
					if isMultiAcc(accIdx, isMorph) {
						if colorCache == nil {
							colorCache = make(map[attrCacheKey]cachedVec4Entry)
						}
						colorCache[key] = cachedVec4Entry{vals: colors, fin: fin}
					}
				}
				prim.Colors = colSets
				prim.Colors0 = colSets[0]
			}
			hasCustomAttr := false
			for name := range rp.Attributes {
				if len(name) > 0 && name[0] == '_' {
					hasCustomAttr = true
					break
				}
			}
			if hasCustomAttr {
				for _, name := range slices.Sorted(maps.Keys(rp.Attributes)) {
					if !strings.HasPrefix(name, "_") {
						continue
					}
					accIdx := rp.Attributes[name]
					acc := d.Accessors[accIdx]
					comps := acc.Type.Components()
					if acc.Type != AccessorScalar && acc.Type != AccessorVec2 && acc.Type != AccessorVec3 && acc.Type != AccessorVec4 && acc.Type != AccessorMat4 {
						continue
					}
					if err := d.chargeDecodedBytes(decodedBytes, uint64(acc.Count)*uint64(comps)*4); err != nil {
						return nil, err
					}
					data, err := d.readFloats(accIdx)
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, name, err)
					}
					if prim.Custom == nil {
						prim.Custom = make(map[string]CustomAttribute)
					}
					prim.Custom[name] = CustomAttribute{ComponentType: acc.ComponentType, Normalized: acc.Normalized, Components: comps, Data: data}
				}
			}
			// Skinning sets are numbered from 0 without gaps (glTF 2.0 §3.7.2.1), so decoding stops at the first n with neither JOINTS_n nor WEIGHTS_n.
			skinSetCount := 0
			for set := 0; ; set++ {
				_, hasJoints := rp.Attributes[indexedAttrName("JOINTS_", set)]
				_, hasWeights := rp.Attributes[indexedAttrName("WEIGHTS_", set)]
				if !hasJoints && !hasWeights {
					break
				}
				skinSetCount++
			}
			if skinSetCount > 0 {
				jSets := slabs.allocJointsSets(skinSetCount)
				wSets := slabs.allocVec4Sets(skinSetCount)
				primMaxJoint := int32(-1)
				for set := 0; set < skinSetCount; set++ {
					jointsName, weightsName := indexedAttrName("JOINTS_", set), indexedAttrName("WEIGHTS_", set)
					jointsAcc, hasJoints := rp.Attributes[jointsName]
					weightsAcc, hasWeights := rp.Attributes[weightsName]
					if hasJoints {
						cnt := d.Accessors[jointsAcc].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*8); err != nil {
							return nil, err
						}
						key := attrCacheKey{accIdx: jointsAcc, isMorph: isMorph}
						if e, hit := jointsCache[key]; hit {
							jSets[set] = e.vals
							if len(e.vals) > 0 && int32(e.maxJ) > primMaxJoint {
								primMaxJoint = int32(e.maxJ)
							}
						} else {
							joints, maxJ, err := d.readJointsInto(jointsAcc, slabs.allocJoints(cnt))
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, jointsName, err)
							}
							jSets[set] = joints
							if len(joints) > 0 && int32(maxJ) > primMaxJoint {
								primMaxJoint = int32(maxJ)
							}
							if isMultiAcc(jointsAcc, isMorph) {
								if jointsCache == nil {
									jointsCache = make(map[attrCacheKey]cachedJointsEntry)
								}
								jointsCache[key] = cachedJointsEntry{vals: joints, maxJ: maxJ}
							}
						}
					}
					if hasWeights {
						cnt := d.Accessors[weightsAcc].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*16); err != nil {
							return nil, err
						}
						key := attrCacheKey{accIdx: weightsAcc, isMorph: isMorph}
						if e, hit := vec4Cache[key]; hit {
							wSets[set] = e.vals
							chk.wgtFinite = chk.wgtFinite && e.fin
						} else {
							weights, fin, err := d.readWeightsInto(weightsAcc, slabs.allocVec4(cnt))
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d %s: %w", mi, pi, weightsName, err)
							}
							wSets[set] = weights
							chk.wgtFinite = chk.wgtFinite && fin
							if isMultiAcc(weightsAcc, isMorph) {
								if vec4Cache == nil {
									vec4Cache = make(map[attrCacheKey]cachedVec4Entry)
								}
								vec4Cache[key] = cachedVec4Entry{vals: weights, fin: fin}
							}
						}
					}
				}
				prim.Joints = jSets
				prim.Weights = wSets
				prim.Joints0, prim.Weights0 = jSets[0], wSets[0]
				if primMaxJoint >= 0 {
					if meshMaxJoints == nil {
						meshMaxJoints = make([][]int32, len(raws))
					}
					if meshMaxJoints[mi] == nil {
						row := make([]int32, len(rm.Primitives))
						for k := range row {
							row[k] = -1
						}
						meshMaxJoints[mi] = row
					}
					meshMaxJoints[mi][pi] = primMaxJoint
				}
			}

			if rp.Indices != nil {
				idxAcc := *rp.Indices
				if idxAcc < 0 || idxAcc >= len(d.Accessors) {
					return nil, fmt.Errorf("gltf: mesh %d primitive %d invalid indices accessor %d", mi, pi, idxAcc)
				}
				cnt := d.Accessors[idxAcc].Count
				if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*4); err != nil {
					return nil, err
				}
				key := attrCacheKey{accIdx: idxAcc, isMorph: isMorph}
				if e, hit := idxCache[key]; hit {
					prim.Indices = e.vals
					chk.idxChecked = true
					chk.maxIdx = e.maxIdx
				} else {
					indices, maxIdx, err := d.readIndicesInto(idxAcc, slabs.allocIdx(cnt))
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d indices: %w", mi, pi, err)
					}
					prim.Indices = indices
					chk.idxChecked = true
					chk.maxIdx = maxIdx
					if isMultiAcc(idxAcc, isMorph) {
						if idxCache == nil {
							idxCache = make(map[attrCacheKey]cachedIdxEntry)
						}
						idxCache[key] = cachedIdxEntry{vals: indices, maxIdx: maxIdx}
					}
				}
			}

			if isMorph {
				prim.Targets = slabs.allocTargets(len(rp.Targets))
				for ti, rt := range rp.Targets {
					var target MorphTarget
					if accIdx, ok := rt["POSITION"]; ok {
						if accIdx < 0 || accIdx >= len(d.Accessors) {
							return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d invalid POSITION accessor %d", mi, pi, ti, accIdx)
						}
						cnt := d.Accessors[accIdx].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*12); err != nil {
							return nil, err
						}
						if canSlab && accFlags[accIdx]&accZeroTarget != 0 {
							target.Positions = zeroTargetVec3[:cnt:cnt]
						} else if e, hit := vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}]; hit {
							target.Positions = e.vals
							chk.targetFinite = chk.targetFinite && e.fin
						} else {
							pos, _, fin, err := d.readVec3Into(accIdx, slabs.allocPos(cnt), false)
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d POSITION: %w", mi, pi, ti, err)
							}
							target.Positions = pos
							chk.targetFinite = chk.targetFinite && fin
							if isMultiAcc(accIdx, true) {
								if vec3Cache == nil {
									vec3Cache = make(map[attrCacheKey]cachedVec3Entry)
								}
								vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}] = cachedVec3Entry{vals: pos, fin: fin}
							}
						}
					}
					if accIdx, ok := rt["NORMAL"]; ok {
						if accIdx < 0 || accIdx >= len(d.Accessors) {
							return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d invalid NORMAL accessor %d", mi, pi, ti, accIdx)
						}
						cnt := d.Accessors[accIdx].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*12); err != nil {
							return nil, err
						}
						if canSlab && accFlags[accIdx]&accZeroTarget != 0 {
							target.Normals = zeroTargetVec3[:cnt:cnt]
						} else if e, hit := vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}]; hit {
							target.Normals = e.vals
							chk.targetFinite = chk.targetFinite && e.fin
						} else {
							norms, _, fin, err := d.readVec3Into(accIdx, slabs.allocNorm(cnt), false)
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d NORMAL: %w", mi, pi, ti, err)
							}
							target.Normals = norms
							chk.targetFinite = chk.targetFinite && fin
							if isMultiAcc(accIdx, true) {
								if vec3Cache == nil {
									vec3Cache = make(map[attrCacheKey]cachedVec3Entry)
								}
								vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}] = cachedVec3Entry{vals: norms, fin: fin}
							}
						}
					}
					if accIdx, ok := rt["TANGENT"]; ok {
						if accIdx < 0 || accIdx >= len(d.Accessors) {
							return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d invalid TANGENT accessor %d", mi, pi, ti, accIdx)
						}
						cnt := d.Accessors[accIdx].Count
						if err := d.chargeDecodedBytes(decodedBytes, uint64(cnt)*12); err != nil {
							return nil, err
						}
						if canSlab && accFlags[accIdx]&accZeroTarget != 0 {
							target.Tangents = zeroTargetVec3[:cnt:cnt]
						} else if e, hit := vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}]; hit {
							target.Tangents = e.vals
							chk.targetFinite = chk.targetFinite && e.fin
						} else {
							tans, _, fin, err := d.readVec3Into(accIdx, slabs.allocNorm(cnt), false)
							if err != nil {
								return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d TANGENT: %w", mi, pi, ti, err)
							}
							target.Tangents = tans
							chk.targetFinite = chk.targetFinite && fin
							if isMultiAcc(accIdx, true) {
								if vec3Cache == nil {
									vec3Cache = make(map[attrCacheKey]cachedVec3Entry)
								}
								vec3Cache[attrCacheKey{accIdx: accIdx, isMorph: true}] = cachedVec3Entry{vals: tans, fin: fin}
							}
						}
					}
					fin, err := d.readTargetSets(rt, rp.Attributes, &target, decodedBytes)
					if err != nil {
						return nil, fmt.Errorf("gltf: mesh %d primitive %d target %d %w", mi, pi, ti, err)
					}
					chk.targetFinite = chk.targetFinite && fin
					prim.Targets[ti] = target
				}
			}

			if err := d.validatePrimitive(rp, &prim, chk); err != nil {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d: %w", mi, pi, err)
			}

			if extData, ok := rp.Extensions[extMaterialsVariants]; ok {
				mappings, err := d.parsePrimitiveVariants(mi, pi, extData)
				if err != nil {
					return nil, err
				}
				prim.VariantMappings = mappings
			}

			prim.Faces = primitiveFaces(&prim, rp.Extensions)
			mesh.Primitives[pi] = prim
		}
		// Every primitive of a mesh carries the same morph targets, and mesh.weights (when present) has one weight per target.
		for pi := 1; pi < len(mesh.Primitives); pi++ {
			if len(mesh.Primitives[pi].Targets) != len(mesh.Primitives[0].Targets) {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d has %d morph targets, primitive 0 has %d", mi, pi, len(mesh.Primitives[pi].Targets), len(mesh.Primitives[0].Targets))
			}
		}
		if len(mesh.Weights) > 0 && len(mesh.Primitives) > 0 && len(mesh.Weights) != len(mesh.Primitives[0].Targets) {
			return nil, fmt.Errorf("gltf: mesh %d has %d weights for %d morph targets", mi, len(mesh.Weights), len(mesh.Primitives[0].Targets))
		}
		if len(mesh.Primitives) > 0 && len(mesh.Primitives[0].Targets) > 0 && len(rm.Primitives) > 0 && len(rm.Primitives[0].Targets) == len(mesh.Primitives[0].Targets) {
			n := len(mesh.Primitives[0].Targets)
			names := make([]string, n)
			anyNamed := false
			for ti, rt := range rm.Primitives[0].Targets {
				for _, attr := range []string{"POSITION", "NORMAL", "TANGENT"} {
					if accIdx, ok := rt[attr]; ok && accIdx >= 0 && accIdx < len(d.Accessors) && d.Accessors[accIdx].Name != "" {
						names[ti] = d.Accessors[accIdx].Name
						anyNamed = true
						break
					}
				}
			}
			if anyNamed {
				mesh.accessorTargetNames = names
			}
		}
		d.Meshes[mi] = mesh
	}
	return meshMaxJoints, nil
}

// validatePrimitive checks what the spec requires of a primitive's data and what the decoders rely on: every attribute and morph-target accessor has the vertex count, indices stay below it, and decoded float data is finite so it cannot poison bounds or skinning (#546).
func (d *Document) validatePrimitive(rp rawPrimitive, prim *Primitive, chk primCheckFlags) error {
	vertexCount := -1
	if posAcc, ok := rp.Attributes["POSITION"]; ok {
		vertexCount = d.Accessors[posAcc].Count
	}
	attrMismatch := false
	for _, accIdx := range rp.Attributes {
		c := d.Accessors[accIdx].Count
		if vertexCount < 0 {
			vertexCount = c
		} else if c != vertexCount {
			attrMismatch = true
			break
		}
	}
	if attrMismatch {
		names := make([]string, 0, len(rp.Attributes))
		for name := range rp.Attributes {
			names = append(names, name)
		}
		slices.Sort(names)
		vc := -1
		if posAcc, ok := rp.Attributes["POSITION"]; ok {
			vc = d.Accessors[posAcc].Count
		}
		for _, name := range names {
			c := d.Accessors[rp.Attributes[name]].Count
			if vc < 0 {
				vc = c
			} else if c != vc {
				return fmt.Errorf("attribute %s has %d elements, want %d", name, c, vc)
			}
		}
	}
	for ti, rt := range rp.Targets {
		targetMismatch := false
		for _, accIdx := range rt {
			if accIdx < 0 || accIdx >= len(d.Accessors) || (vertexCount >= 0 && d.Accessors[accIdx].Count != vertexCount) {
				targetMismatch = true
				break
			}
		}
		if targetMismatch {
			targetNames := make([]string, 0, len(rt))
			for name := range rt {
				targetNames = append(targetNames, name)
			}
			slices.Sort(targetNames)
			for _, name := range targetNames {
				accIdx := rt[name]
				if accIdx < 0 || accIdx >= len(d.Accessors) {
					return fmt.Errorf("target %d invalid %s accessor %d", ti, name, accIdx)
				}
				if vertexCount >= 0 && d.Accessors[accIdx].Count != vertexCount {
					return fmt.Errorf("target %d %s has %d elements, want %d", ti, name, d.Accessors[accIdx].Count, vertexCount)
				}
			}
		}
	}
	if vertexCount >= 0 && len(prim.Indices) > 0 {
		if !chk.idxChecked || uint64(chk.maxIdx) >= uint64(vertexCount) {
			if vertexCount <= math.MaxUint32 {
				vc := uint32(vertexCount)
				for i, idx := range prim.Indices {
					if idx >= vc {
						return fmt.Errorf("index %d at %d is past the %d vertices", idx, i, vertexCount)
					}
				}
			} else {
				vc := uint64(vertexCount)
				for i, idx := range prim.Indices {
					if uint64(idx) >= vc {
						return fmt.Errorf("index %d at %d is past the %d vertices", idx, i, vertexCount)
					}
				}
			}
		}
	}
	if !chk.posFinite {
		for i, v := range prim.Positions {
			if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
				return fmt.Errorf("POSITION element %d is not finite", i)
			}
		}
	}
	if !chk.nrmFinite {
		for i, v := range prim.Normals {
			if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
				return fmt.Errorf("NORMAL element %d is not finite", i)
			}
		}
	}
	if !chk.tanFinite {
		for i, v := range prim.Tangents {
			if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) || !finite32(v.W) {
				return fmt.Errorf("TANGENT element %d is not finite", i)
			}
		}
	}
	if !chk.wgtFinite {
		for set, weights := range prim.Weights {
			for i, v := range weights {
				if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) || !finite32(v.W) {
					return fmt.Errorf("WEIGHTS_%d element %d is not finite", set, i)
				}
			}
		}
	}
	if !chk.colFinite {
		for set, colors := range prim.Colors {
			for i, v := range colors {
				if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) || !finite32(v.W) {
					return fmt.Errorf("COLOR_%d element %d is not finite", set, i)
				}
			}
		}
	}
	if !chk.uvFinite {
		for i, v := range prim.TexCoords0 {
			if !finite32(v.X) || !finite32(v.Y) {
				return fmt.Errorf("TEXCOORD element %d is not finite", i)
			}
		}
		for i, v := range prim.TexCoords1 {
			if !finite32(v.X) || !finite32(v.Y) {
				return fmt.Errorf("TEXCOORD element %d is not finite", i)
			}
		}
		for set := 2; set < len(prim.TexCoords); set++ {
			for i, v := range prim.TexCoords[set] {
				if !finite32(v.X) || !finite32(v.Y) {
					return fmt.Errorf("TEXCOORD element %d is not finite", i)
				}
			}
		}
	}
	if !chk.targetFinite {
		for ti, t := range prim.Targets {
			for i, v := range t.Positions {
				if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
					return fmt.Errorf("target %d element %d is not finite", ti, i)
				}
			}
			for i, v := range t.Normals {
				if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
					return fmt.Errorf("target %d element %d is not finite", ti, i)
				}
			}
			for i, v := range t.Tangents {
				if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) {
					return fmt.Errorf("target %d element %d is not finite", ti, i)
				}
			}
			for set, uv := range t.TexCoords {
				for i, v := range uv {
					if !finite32(v.X) || !finite32(v.Y) {
						return fmt.Errorf("target %d TEXCOORD_%d element %d is not finite", ti, set, i)
					}
				}
			}
			for set, colors := range t.Colors {
				for i, v := range colors {
					if !finite32(v.X) || !finite32(v.Y) || !finite32(v.Z) || !finite32(v.W) {
						return fmt.Errorf("target %d COLOR_%d element %d is not finite", ti, set, i)
					}
				}
			}
		}
	}
	return nil
}

func indexedAttrName(prefix string, set int) string {
	switch prefix {
	case "TEXCOORD_":
		switch set {
		case 0:
			return "TEXCOORD_0"
		case 1:
			return "TEXCOORD_1"
		case 2:
			return "TEXCOORD_2"
		case 3:
			return "TEXCOORD_3"
		}
	case "COLOR_":
		switch set {
		case 0:
			return "COLOR_0"
		case 1:
			return "COLOR_1"
		}
	case "JOINTS_":
		switch set {
		case 0:
			return "JOINTS_0"
		case 1:
			return "JOINTS_1"
		}
	case "WEIGHTS_":
		switch set {
		case 0:
			return "WEIGHTS_0"
		case 1:
			return "WEIGHTS_1"
		}
	}
	return prefix + strconv.Itoa(set)
}

func finite32(f float32) bool {
	return math.Float32bits(f)&0x7f800000 != 0x7f800000
}

// validateSkinnedJoints checks that every JOINTS_n value of a mesh drawn with a skin indexes that skin's joint list, so skinning never reads past it (#546).
func (d *Document) validateSkinnedJoints(meshMaxJoints [][]int32) error {
	if len(meshMaxJoints) == 0 {
		return nil
	}
	for ni, n := range d.Nodes {
		if n.Mesh < 0 || n.Skin < 0 || n.Mesh >= len(d.Meshes) || n.Skin >= len(d.Skins) {
			continue
		}
		var maxRow []int32
		if n.Mesh < len(meshMaxJoints) {
			maxRow = meshMaxJoints[n.Mesh]
		}
		if len(maxRow) == 0 {
			continue
		}
		joints := len(d.Skins[n.Skin].Joints)
		for pi, prim := range d.Meshes[n.Mesh].Primitives {
			if pi < len(maxRow) && int(maxRow[pi]) < joints {
				continue
			}
			for set, setJoints := range prim.Joints {
				for vi, j := range setJoints {
					for _, idx := range j {
						if int(idx) >= joints {
							return fmt.Errorf("gltf: node %d mesh %d primitive %d JOINTS_%d vertex %d joint %d is past skin %d's %d joints", ni, n.Mesh, pi, set, vi, idx, n.Skin, joints)
						}
					}
				}
			}
		}
	}
	return nil
}

func (d *Document) loadNodes(raws []rawNode) (err error) {
	at := -1
	defer func() { err = itemError(err, "nodes", at) }()
	d.Nodes = make([]Node, len(raws))
	for i, rn := range raws {
		at = i
		node := Node{
			Name:        rn.Name,
			Parent:      -1,
			Children:    rn.Children,
			Translation: math3d.Vec3Zero(),
			Rotation:    math3d.QuatIdentity(),
			Scale:       math3d.Vec3One(),
			LocalMatrix: math3d.Mat4Identity(),
			WorldMatrix: math3d.Mat4Identity(),
			Mesh:        -1,
			Skin:        -1,
			Camera:      -1,
			Light:       -1,
			Weights:     rn.Weights,
			Extras:      adoptRawMessage(rn.Extras),
			Extensions:  adoptExtensions(rn.Extensions),
		}

		if rn.Mesh != nil {
			if *rn.Mesh < 0 || *rn.Mesh >= len(d.Meshes) {
				return fmt.Errorf("gltf: node %d references invalid mesh %d", i, *rn.Mesh)
			}
			node.Mesh = *rn.Mesh
		}
		if rn.Camera != nil {
			if *rn.Camera < 0 || *rn.Camera >= len(d.Cameras) {
				return fmt.Errorf("gltf: node %d references invalid camera %d", i, *rn.Camera)
			}
			node.Camera = *rn.Camera
		}
		// Skin index is validated once Skins are loaded (since skins reference nodes and nodes reference skins).
		if rn.Skin != nil {
			node.Skin = *rn.Skin
		}

		if len(rn.Matrix) > 0 {
			if len(rn.Matrix) != 16 {
				return fmt.Errorf("gltf: node %d matrix must have 16 elements, got %d", i, len(rn.Matrix))
			}
			var m math3d.Mat4
			copy(m[:], rn.Matrix)
			node.LocalMatrix = m
			node.HasMatrix = true
			if pos, rot, scale, ok := m.Decompose(); ok {
				node.Translation = pos
				node.Rotation = rot
				node.Scale = scale
			} else {
				node.Translation = math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
				node.MatrixNotTRS = true
			}
		} else {
			if len(rn.Translation) > 0 {
				if len(rn.Translation) != 3 {
					return fmt.Errorf("gltf: node %d translation must have 3 elements, got %d", i, len(rn.Translation))
				}
				node.Translation = math3d.Vec3{X: rn.Translation[0], Y: rn.Translation[1], Z: rn.Translation[2]}
			}
			if len(rn.Rotation) > 0 {
				if len(rn.Rotation) != 4 {
					return fmt.Errorf("gltf: node %d rotation must have 4 elements, got %d", i, len(rn.Rotation))
				}
				node.Rotation = math3d.Quat{X: rn.Rotation[0], Y: rn.Rotation[1], Z: rn.Rotation[2], W: rn.Rotation[3]}
			}
			if len(rn.Scale) > 0 {
				if len(rn.Scale) != 3 {
					return fmt.Errorf("gltf: node %d scale must have 3 elements, got %d", i, len(rn.Scale))
				}
				node.Scale = math3d.Vec3{X: rn.Scale[0], Y: rn.Scale[1], Z: rn.Scale[2]}
			}
			// LocalMatrix for TRS nodes is computed once by ComputeWorldMatrices() during load.
		}

		d.Nodes[i] = node
	}
	return nil
}

// loadLights parses KHR_lights_punctual and resolves each node's light index.
func (d *Document) loadLights(root map[string]json.RawMessage) error {
	rawExt, ok := root[extLightsPunctual]
	if !ok {
		return nil
	}
	var ext rawLightsExtension
	if err := json.Unmarshal(rawExt, &ext); err != nil {
		return loaderr.Errorf(loaderr.Path("extensions", extLightsPunctual), fixGLTF, "gltf: parse %s: %w", extLightsPunctual, err)
	}
	if ext.Lights == nil {
		return loaderr.Errorf(loaderr.Path("extensions", extLightsPunctual, "lights"), fixGLTF, "gltf: %s lights must be an array", extLightsPunctual)
	}
	d.Lights = make([]Light, len(ext.Lights))
	for i, rl := range ext.Lights {
		// p is the JSON path of a field of light i; loaderr.Path quotes a part that already holds a path, so the parts are joined here.
		p := func(field ...any) string {
			return loaderr.Path(append([]any{"extensions", extLightsPunctual, "lights", i}, field...)...)
		}
		if rl.Type != string(LightDirectional) && rl.Type != string(LightPoint) && rl.Type != string(LightSpot) {
			return loaderr.Errorf(p("type"), fixGLTF, "gltf: light type %q must be directional, point, or spot", rl.Type)
		}
		intensity := float32(1)
		if rl.Intensity != nil {
			intensity = *rl.Intensity
		}
		if !finite32(intensity) || intensity < 0 {
			return loaderr.Errorf(p("intensity"), fixGLTF, "gltf: light intensity must be finite and non-negative")
		}
		if rl.Range != nil && (!finite32(*rl.Range) || *rl.Range <= 0) {
			return loaderr.Errorf(p("range"), fixGLTF, "gltf: light range must be finite and positive")
		}
		color := [3]float32{1, 1, 1}
		if len(rl.Color) > 0 {
			if len(rl.Color) != 3 {
				return loaderr.Errorf(p("color"), fixGLTF, "gltf: light color must have 3 elements")
			}
			for j, c := range rl.Color {
				if !finite32(c) || c < 0 {
					return loaderr.Errorf(p("color", j), fixGLTF, "gltf: light color must be finite and non-negative")
				}
				color[j] = c
			}
		}
		light := Light{Name: rl.Name, Type: LightType(rl.Type), Color: color, Intensity: intensity, Extras: adoptRawMessage(rl.Extras)}
		if rl.Range != nil {
			light.Range = *rl.Range
		}
		if rl.Type == string(LightSpot) {
			if rl.Spot == nil {
				return loaderr.Errorf(p("spot"), fixGLTF, "gltf: spot light requires spot settings")
			}
			inner, outer := float32(0), float32(math.Pi/4)
			if rl.Spot.InnerConeAngle != nil {
				inner = *rl.Spot.InnerConeAngle
			}
			if rl.Spot.OuterConeAngle != nil {
				outer = *rl.Spot.OuterConeAngle
			}
			if !finite32(inner) || !finite32(outer) || inner < 0 || inner >= outer || outer > float32(math.Pi/2) {
				return loaderr.Errorf(p("spot"), fixGLTF, "gltf: spot cone angles must satisfy 0 <= inner < outer <= pi/2")
			}
			light.InnerCone, light.OuterCone = inner, outer
		} else if rl.Spot != nil {
			return loaderr.Errorf(p("spot"), fixGLTF, "gltf: spot settings are only valid for spot lights")
		}
		d.Lights[i] = light
	}
	for i := range d.Nodes {
		raw, ok := d.Nodes[i].Extensions[extLightsPunctual]
		if !ok {
			continue
		}
		var ref struct {
			Light *int `json:"light"`
		}
		p := loaderr.Path("nodes", i, "extensions", extLightsPunctual, "light")
		if err := json.Unmarshal(raw, &ref); err != nil || ref.Light == nil {
			return loaderr.Errorf(p, fixGLTF, "gltf: %s node extension must contain a light index", extLightsPunctual)
		}
		if *ref.Light < 0 || *ref.Light >= len(d.Lights) {
			return loaderr.Errorf(p, fixGLTF, "gltf: light index %d out of range [0, %d)", *ref.Light, len(d.Lights))
		}
		d.Nodes[i].Light = *ref.Light
	}
	return nil
}

func (d *Document) loadScenes(defaultScene *int, raws []rawScene) (err error) {
	at := -1
	defer func() { err = itemError(err, "scenes", at) }()
	d.Scenes = make([]Scene, len(raws))
	for i, rs := range raws {
		at = i
		for _, rootIdx := range rs.Nodes {
			if rootIdx < 0 || rootIdx >= len(d.Nodes) {
				return fmt.Errorf("gltf: scene %d references invalid root node %d", i, rootIdx)
			}
			if d.Nodes[rootIdx].Parent >= 0 {
				return fmt.Errorf("gltf: scene %d root node %d is a child of node %d", i, rootIdx, d.Nodes[rootIdx].Parent)
			}
		}
		d.Scenes[i] = Scene{
			Name:       rs.Name,
			Roots:      rs.Nodes,
			Extras:     adoptRawMessage(rs.Extras),
			Extensions: adoptExtensions(rs.Extensions),
		}
	}
	if defaultScene != nil {
		if *defaultScene < 0 || *defaultScene >= len(d.Scenes) {
			return fmt.Errorf("gltf: default scene index %d out of range [0, %d)", *defaultScene, len(d.Scenes))
		}
		d.Scene = *defaultScene
	}
	return nil
}

func (d *Document) loadSkins(raws []rawSkin, decodedBytes *uint64) (err error) {
	at := -1
	defer func() { err = itemError(err, "skins", at) }()
	d.Skins = make([]Skin, len(raws))
	for i, rs := range raws {
		at = i
		for _, j := range rs.Joints {
			if j < 0 || j >= len(d.Nodes) {
				return fmt.Errorf("gltf: skin %d references invalid joint node %d", i, j)
			}
		}
		skeleton := -1
		if rs.Skeleton != nil {
			skeleton = *rs.Skeleton
			if skeleton < 0 || skeleton >= len(d.Nodes) {
				return fmt.Errorf("gltf: skin %d references invalid skeleton node %d", i, skeleton)
			}
		}
		var ibms []math3d.Mat4
		if rs.InverseBindMatrices != nil {
			accIdx := *rs.InverseBindMatrices
			if accIdx < 0 || accIdx >= len(d.Accessors) {
				return fmt.Errorf("gltf: skin %d references invalid inverseBindMatrices accessor %d", i, accIdx)
			}
			if err := d.chargeDecodedBytes(decodedBytes, uint64(d.Accessors[accIdx].Count)*64); err != nil {
				return err
			}
			var err error
			ibms, err = d.ReadMat4(accIdx)
			if err != nil {
				return fmt.Errorf("gltf: skin %d inverseBindMatrices: %w", i, err)
			}
			if len(ibms) < len(rs.Joints) {
				return fmt.Errorf("gltf: skin %d inverseBindMatrices count %d < joints count %d", i, len(ibms), len(rs.Joints))
			}
			// The spec allows extra matrices; only the joints' rows are used.
			ibms = ibms[:len(rs.Joints)]
		} else {
			ibms = make([]math3d.Mat4, len(rs.Joints))
			for j := range ibms {
				ibms[j] = math3d.Mat4Identity()
			}
		}
		d.Skins[i] = Skin{
			Name:                rs.Name,
			Joints:              rs.Joints,
			Skeleton:            skeleton,
			InverseBindMatrices: ibms,
			Extras:              adoptRawMessage(rs.Extras),
		}
	}
	// Validate node.Skin indices now that Skins are loaded.
	for i := range d.Nodes {
		if d.Nodes[i].Skin != -1 && (d.Nodes[i].Skin < 0 || d.Nodes[i].Skin >= len(d.Skins)) {
			return fmt.Errorf("gltf: node %d references invalid skin %d", i, d.Nodes[i].Skin)
		}
	}
	return nil
}

type animFloatSlab struct {
	data []float32
	off  int
}

func (s *animFloatSlab) alloc(n int) []float32 {
	if n > 0 && s != nil && s.off+n <= len(s.data) {
		out := s.data[s.off : s.off+n : s.off+n]
		s.off += n
		return out
	}
	return nil
}

func (d *Document) loadAnimations(raws []rawAnimation, decodedBytes *uint64) (err error) {
	at := -1
	defer func() { err = itemError(err, "animations", at) }()
	d.Animations = make([]Animation, len(raws))
	if len(raws) == 0 {
		return nil
	}

	// Pre-scan total float32 elements for Times and Values across all animation
	// channels so each channel gets its own non-aliasing slice carved from one
	// contiguous slab instead of per-channel slices.Clone heap allocations.
	var totalFloats int
	var estBytes uint64
	limit := d.decodedLimit()
	remBytes := uint64(0)
	if *decodedBytes < limit {
		remBytes = limit - *decodedBytes
	}
	canSlab := true
	for ai := range raws {
		ra := &raws[ai]
		for ci := range ra.Channels {
			rc := &ra.Channels[ci]
			switch TargetPath(rc.Target.Path) {
			case PathTranslation, PathRotation, PathScale, PathWeights, PathPointer:
			default:
				continue
			}
			if rc.Sampler == nil || *rc.Sampler < 0 || *rc.Sampler >= len(ra.Samplers) {
				canSlab = false
				break
			}
			rs := &ra.Samplers[*rc.Sampler]
			if rs.Input == nil || *rs.Input < 0 || *rs.Input >= len(d.Accessors) ||
				rs.Output == nil || *rs.Output < 0 || *rs.Output >= len(d.Accessors) {
				canSlab = false
				break
			}
			inAcc := d.Accessors[*rs.Input]
			outAcc := d.Accessors[*rs.Output]
			inN := inAcc.Count
			outN := outAcc.Count * outAcc.Type.Components()
			if inN < 0 || outN < 0 {
				canSlab = false
				break
			}
			need := (uint64(inN) + uint64(outN)) * 4
			if need > remBytes || estBytes > remBytes-need {
				canSlab = false
				break
			}
			estBytes += need
			totalFloats += inN + outN
		}
		if !canSlab {
			break
		}
	}
	var slab animFloatSlab
	if canSlab && totalFloats > 0 {
		slab.data = make([]float32, totalFloats)
	}

	var timesCache map[int][]float32
	var valuesCache map[int][]float32
	for ai, ra := range raws {
		at = ai
		anim := Animation{
			Name:       ra.Name,
			Channels:   make([]AnimationChannel, 0, len(ra.Channels)),
			Extras:     adoptRawMessage(ra.Extras),
			Extensions: adoptExtensions(ra.Extensions),
		}
		for ci, rc := range ra.Channels {
			if rc.Sampler == nil || *rc.Sampler < 0 || *rc.Sampler >= len(ra.Samplers) {
				return fmt.Errorf("gltf: animation %d channel %d invalid sampler", ai, ci)
			}
			targetNode := -1
			if rc.Target.Node != nil {
				targetNode = *rc.Target.Node
				if targetNode < 0 || targetNode >= len(d.Nodes) {
					return fmt.Errorf("gltf: animation %d channel %d invalid target node %d", ai, ci, targetNode)
				}
			}

			path := TargetPath(rc.Target.Path)
			pointer := ""
			switch path {
			case PathTranslation, PathRotation, PathScale, PathWeights:
			case PathPointer:
				if pointer, err = animationPointer(rc.Target); err != nil {
					return fmt.Errorf("gltf: animation %d channel %d: %w", ai, ci, err)
				}
			default:
				// A path from an extension Load does not read animates nothing it knows, so the channel is left out rather than failing the file.
				anim.Skipped = append(anim.Skipped, SkippedChannel{Channel: ci, Path: rc.Target.Path})
				continue
			}

			if timesCache == nil && len(ra.Channels) > 1 {
				timesCache = make(map[int][]float32, min(len(ra.Samplers), 16))
				valuesCache = make(map[int][]float32, min(len(ra.Samplers), 16))
			}
			interp, times, values, outAcc, err := d.loadAnimationSampler(ai, ci, *rc.Sampler, ra.Samplers[*rc.Sampler], &slab, decodedBytes, timesCache, valuesCache)
			if err != nil {
				return err
			}

			keyMult := 1
			if interp == InterpolationCubicSpline {
				keyMult = 3
			}

			var stride int
			switch path {
			case PathTranslation, PathScale:
				if outAcc.Type != AccessorVec3 {
					return fmt.Errorf("gltf: animation %d channel %d %s output must be VEC3, got %s", ai, ci, path, outAcc.Type)
				}
				stride = 3
			case PathRotation:
				if outAcc.Type != AccessorVec4 {
					return fmt.Errorf("gltf: animation %d channel %d rotation output must be VEC4, got %s", ai, ci, outAcc.Type)
				}
				stride = 4
			case PathPointer:
				switch outAcc.Type {
				case AccessorScalar, AccessorVec2, AccessorVec3, AccessorVec4:
				default:
					return fmt.Errorf("gltf: animation %d channel %d pointer output must be SCALAR, VEC2, VEC3 or VEC4, got %s", ai, ci, outAcc.Type)
				}
				stride = outAcc.Type.Components()
				if outAcc.Type == AccessorScalar {
					// An array property such as a node's or mesh's weights is a SCALAR output holding the whole array per key.
					denom := len(times) * keyMult
					if len(values) == 0 || len(values)%denom != 0 {
						return fmt.Errorf("gltf: animation %d channel %d output length mismatch (%d is not a whole array for each of %d keys)", ai, ci, len(values), denom)
					}
					stride = len(values) / denom
				}
			case PathWeights:
				if outAcc.Type != AccessorScalar {
					return fmt.Errorf("gltf: animation %d channel %d weights output must be SCALAR, got %s", ai, ci, outAcc.Type)
				}
				denom := len(times) * keyMult
				if len(values) == 0 || len(values)%denom != 0 {
					return fmt.Errorf("gltf: animation %d channel %d weights output length %d not divisible by %d", ai, ci, len(values), denom)
				}
				stride = len(values) / denom
			}
			if len(values) != len(times)*keyMult*stride {
				return fmt.Errorf("gltf: animation %d channel %d output length mismatch (%d vs %d)", ai, ci, len(values), len(times)*keyMult*stride)
			}

			anim.Duration = max(anim.Duration, times[len(times)-1])

			if path == PathPointer {
				anim.Pointers = append(anim.Pointers, PointerChannel{
					Pointer:       pointer,
					Interpolation: interp,
					Times:         times,
					Values:        values,
					Stride:        stride,
				})
				continue
			}
			anim.Channels = append(anim.Channels, AnimationChannel{
				TargetNode:    targetNode,
				Path:          path,
				Interpolation: interp,
				Times:         times,
				Values:        values,
				Stride:        stride,
			})
		}
		d.Animations[ai] = anim
	}
	return nil
}

// animationPointer returns the KHR_animation_pointer JSON pointer of a target whose path is "pointer".
func animationPointer(t rawAnimTarget) (string, error) {
	if t.Node != nil {
		return "", errors.New("a pointer target must not name a node")
	}
	raw, ok := t.Extensions[ExtAnimationPointer]
	if !ok {
		return "", fmt.Errorf("pointer target has no %s extension", ExtAnimationPointer)
	}
	var ext struct {
		Pointer *string `json:"pointer"`
	}
	if err := json.Unmarshal(raw, &ext); err != nil {
		return "", fmt.Errorf("%s: %w", ExtAnimationPointer, err)
	}
	if ext.Pointer == nil {
		return "", fmt.Errorf("%s has no pointer", ExtAnimationPointer)
	}
	if _, err := splitPointer(*ext.Pointer); err != nil {
		return "", fmt.Errorf("%s: %w", ExtAnimationPointer, err)
	}
	return *ext.Pointer, nil
}

// loadAnimationSampler decodes the key times and output values of sampler si, which channel ci of animation ai uses.
func (d *Document) loadAnimationSampler(ai, ci, si int, rs rawAnimSampler, slab *animFloatSlab, decodedBytes *uint64, timesCache, valuesCache map[int][]float32) (Interpolation, []float32, []float32, Accessor, error) {
	if rs.Input == nil || *rs.Input < 0 || *rs.Input >= len(d.Accessors) {
		return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d sampler %d invalid input accessor", ai, si)
	}
	if rs.Output == nil || *rs.Output < 0 || *rs.Output >= len(d.Accessors) {
		return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d sampler %d invalid output accessor", ai, si)
	}

	interp := InterpolationLinear
	if rs.Interpolation != "" {
		switch Interpolation(rs.Interpolation) {
		case InterpolationLinear, InterpolationStep, InterpolationCubicSpline:
			interp = Interpolation(rs.Interpolation)
		default:
			return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d sampler %d unsupported interpolation %q", ai, si, rs.Interpolation)
		}
	}

	inAccIdx := *rs.Input
	inAcc := d.Accessors[inAccIdx]
	if err := d.chargeDecodedBytes(decodedBytes, uint64(inAcc.Count)*4); err != nil {
		return "", nil, nil, Accessor{}, err
	}
	var times []float32
	if cached, ok := timesCache[inAccIdx]; ok {
		if dst := slab.alloc(len(cached)); dst != nil {
			copy(dst, cached)
			times = dst
		} else {
			times = slices.Clone(cached)
		}
	} else {
		var err error
		times, err = d.readScalarInto(inAccIdx, slab.alloc(inAcc.Count))
		if err != nil {
			return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d channel %d input: %w", ai, ci, err)
		}
		if len(times) == 0 {
			return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d channel %d has no key times", ai, ci)
		}
		for k, t := range times {
			if !finite32(t) || t < 0 {
				return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d channel %d key time %d is not a finite non-negative number", ai, ci, k)
			}
			if k > 0 && t <= times[k-1] {
				return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d channel %d key times are not strictly increasing", ai, ci)
			}
		}
		if timesCache != nil {
			timesCache[inAccIdx] = times
		}
	}

	outAccIdx := *rs.Output
	outAcc := d.Accessors[outAccIdx]
	outCount := outAcc.Count * outAcc.Type.Components()
	if err := d.chargeDecodedBytes(decodedBytes, uint64(outCount)*4); err != nil {
		return "", nil, nil, Accessor{}, err
	}
	var values []float32
	if cached, ok := valuesCache[outAccIdx]; ok {
		if dst := slab.alloc(len(cached)); dst != nil {
			copy(dst, cached)
			values = dst
		} else {
			values = slices.Clone(cached)
		}
	} else {
		var err error
		values, err = d.readFloatsInto(outAccIdx, slab.alloc(outCount))
		if err != nil {
			return "", nil, nil, Accessor{}, fmt.Errorf("gltf: animation %d channel %d output: %w", ai, ci, err)
		}
		if valuesCache != nil {
			valuesCache[outAccIdx] = values
		}
	}
	return interp, times, values, outAcc, nil
}

// --- Typed Accessor Decoding ---

func align4(n int) int {
	return (n + 3) &^ 3
}

func elementByteSize(accType AccessorType, compSize int) int {
	switch accType {
	case AccessorMat2:
		return 2 * align4(2*compSize)
	case AccessorMat3:
		return 3 * align4(3*compSize)
	default:
		return accType.Components() * compSize
	}
}

func componentByteOffset(accType AccessorType, compSize, compIdx int) int {
	switch accType {
	case AccessorMat2:
		col := compIdx / 2
		row := compIdx % 2
		return col*align4(2*compSize) + row*compSize
	case AccessorMat3:
		col := compIdx / 3
		row := compIdx % 3
		return col*align4(3*compSize) + row*compSize
	default:
		return compIdx * compSize
	}
}

func (d *Document) resolveAccessor(accessorIndex int) (*Accessor, []byte, int, int, error) {
	if accessorIndex < 0 || accessorIndex >= len(d.Accessors) {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor index %d out of range [0, %d)", accessorIndex, len(d.Accessors))
	}
	acc := &d.Accessors[accessorIndex]
	compSize := acc.ComponentType.ByteSize()
	if compSize == 0 {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d invalid componentType %d", accessorIndex, acc.ComponentType)
	}
	elemSize := elementByteSize(acc.Type, compSize)
	if elemSize == 0 {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d invalid type %q", accessorIndex, acc.Type)
	}
	if acc.Count < 0 {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d negative count %d", accessorIndex, acc.Count)
	}

	if acc.decoded != nil {
		if uint64(len(acc.decoded)) != uint64(acc.Count)*uint64(elemSize) {
			return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d decoded data does not match count %d", accessorIndex, acc.Count)
		}
		return acc, acc.decoded, elemSize, elemSize, nil
	}

	if acc.BufferView < 0 {
		if uint64(acc.Count) > maxZeroInitAccessorBytes/uint64(elemSize) {
			return nil, nil, 0, 0, fmt.Errorf("gltf: zero-initialized accessor %d count %d exceeds safety limit", accessorIndex, acc.Count)
		}
		return acc, nil, 0, elemSize, nil
	}

	if acc.BufferView >= len(d.BufferViews) {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d bufferView %d out of range", accessorIndex, acc.BufferView)
	}
	bv := d.BufferViews[acc.BufferView]
	if bv.Buffer < 0 || bv.Buffer >= len(d.Buffers) {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d buffer %d out of range", accessorIndex, bv.Buffer)
	}
	stride := elemSize
	if bv.ByteStride > 0 {
		if bv.ByteStride < elemSize {
			return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d byteStride %d < element size %d", accessorIndex, bv.ByteStride, elemSize)
		}
		stride = bv.ByteStride
	}

	if acc.ByteOffset < 0 || acc.ByteOffset > bv.ByteLength {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d byteOffset %d out of bufferView bounds %d", accessorIndex, acc.ByteOffset, bv.ByteLength)
	}
	avail := uint64(bv.ByteLength - acc.ByteOffset)
	if acc.Count > 0 {
		if uint64(elemSize) > avail {
			return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d exceeds bufferView bounds", accessorIndex)
		}
		maxAdditional := (avail - uint64(elemSize)) / uint64(stride)
		if uint64(acc.Count-1) > maxAdditional {
			return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d count %d exceeds bufferView bounds", accessorIndex, acc.Count)
		}
	}

	buf := d.Buffers[bv.Buffer].Data
	start := bv.ByteOffset + acc.ByteOffset
	end := bv.ByteOffset + bv.ByteLength
	if start < 0 || end > len(buf) || start > end {
		return nil, nil, 0, 0, fmt.Errorf("gltf: accessor %d exceeds buffer bounds", accessorIndex)
	}
	return acc, buf[start:end], stride, elemSize, nil
}

func (d *Document) applySparse(acc *Accessor, elemSize int, fn func(dstIdx int, elem []byte) error) error {
	if acc.Sparse == nil || acc.Sparse.Count == 0 {
		return nil
	}
	sp := acc.Sparse
	if sp.Count < 0 || sp.Count > acc.Count {
		return fmt.Errorf("gltf: sparse count %d out of range [0, %d]", sp.Count, acc.Count)
	}

	// Resolve sparse indices buffer.
	if sp.Indices.BufferView < 0 || sp.Indices.BufferView >= len(d.BufferViews) {
		return fmt.Errorf("gltf: sparse indices bufferView %d out of range", sp.Indices.BufferView)
	}
	idxBV := d.BufferViews[sp.Indices.BufferView]
	idxBuf := d.Buffers[idxBV.Buffer].Data
	idxCompSize := sp.Indices.ComponentType.ByteSize()
	if idxCompSize == 0 {
		return fmt.Errorf("gltf: invalid sparse index componentType %d", sp.Indices.ComponentType)
	}
	if sp.Indices.ByteOffset < 0 || sp.Indices.ByteOffset > idxBV.ByteLength {
		return errors.New("gltf: sparse indices byteOffset out of bounds")
	}
	idxAvail := uint64(idxBV.ByteLength - sp.Indices.ByteOffset)
	if uint64(sp.Count) > idxAvail/uint64(idxCompSize) {
		return errors.New("gltf: sparse indices exceed bufferView bounds")
	}
	idxSlice := idxBuf[idxBV.ByteOffset+sp.Indices.ByteOffset : idxBV.ByteOffset+idxBV.ByteLength]

	// Resolve sparse values buffer.
	if sp.Values.BufferView < 0 || sp.Values.BufferView >= len(d.BufferViews) {
		return fmt.Errorf("gltf: sparse values bufferView %d out of range", sp.Values.BufferView)
	}
	valBV := d.BufferViews[sp.Values.BufferView]
	valBuf := d.Buffers[valBV.Buffer].Data
	if sp.Values.ByteOffset < 0 || sp.Values.ByteOffset > valBV.ByteLength {
		return errors.New("gltf: sparse values byteOffset out of bounds")
	}
	valAvail := uint64(valBV.ByteLength - sp.Values.ByteOffset)
	if uint64(sp.Count) > valAvail/uint64(elemSize) {
		return errors.New("gltf: sparse values exceed bufferView bounds")
	}
	valSlice := valBuf[valBV.ByteOffset+sp.Values.ByteOffset : valBV.ByteOffset+valBV.ByteLength]

	var prevIdx uint32
	for k := range sp.Count {
		var idx uint32
		off := k * idxCompSize
		switch sp.Indices.ComponentType {
		case ComponentUnsignedByte:
			idx = uint32(idxSlice[off])
		case ComponentUnsignedShort:
			idx = uint32(binary.LittleEndian.Uint16(idxSlice[off : off+2]))
		case ComponentUnsignedInt:
			idx = binary.LittleEndian.Uint32(idxSlice[off : off+4])
		default:
			return fmt.Errorf("gltf: unsupported sparse index componentType %d", sp.Indices.ComponentType)
		}
		if uint64(idx) >= uint64(acc.Count) {
			return fmt.Errorf("gltf: sparse index %d out of range [0, %d)", idx, acc.Count)
		}
		// The spec requires strictly increasing sparse indices; duplicates or reordering would make the substituted values depend on application order (#546).
		if k > 0 && idx <= prevIdx {
			return fmt.Errorf("gltf: sparse indices must strictly increase (index %d after %d)", idx, prevIdx)
		}
		prevIdx = idx
		elem := valSlice[k*elemSize : (k+1)*elemSize]
		if err := fn(int(idx), elem); err != nil {
			return err
		}
	}
	return nil
}

var (
	u8NormLUT [256]float32
	i8NormLUT [256]float32
)

func init() {
	for i := range 256 {
		u8NormLUT[i] = float32(i) / 255.0
		v := int8(i)
		if v == -128 {
			i8NormLUT[i] = -1.0
		} else {
			i8NormLUT[i] = float32(v) / 127.0
		}
	}
}

func readFloatComponent(b []byte, ct ComponentType, normalized bool) float32 {
	switch ct {
	case ComponentFloat:
		return math.Float32frombits(binary.LittleEndian.Uint32(b[:4]))
	case ComponentByte:
		if normalized {
			return i8NormLUT[b[0]]
		}
		return float32(int8(b[0]))
	case ComponentUnsignedByte:
		if normalized {
			return u8NormLUT[b[0]]
		}
		return float32(b[0])
	case ComponentShort:
		v := int16(binary.LittleEndian.Uint16(b[:2]))
		if normalized {
			return max(float32(v)/32767.0, -1.0)
		}
		return float32(v)
	case ComponentUnsignedShort:
		v := binary.LittleEndian.Uint16(b[:2])
		if normalized {
			return float32(v) / 65535.0
		}
		return float32(v)
	case ComponentUnsignedInt:
		v := binary.LittleEndian.Uint32(b[:4])
		if normalized {
			return float32(float64(v) / 4294967295.0)
		}
		return float32(v)
	default:
		return 0
	}
}

// readFloats decodes any accessor into a flat slice of float32 components,
// applying normalized integer unpacking and sparse overrides.
func (d *Document) readFloats(accessorIndex int) ([]float32, error) {
	return d.readFloatsInto(accessorIndex, nil)
}

func (d *Document) readFloatsInto(accessorIndex int, dst []float32) ([]float32, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, err
	}
	nComp := acc.Type.Components()
	compSize := acc.ComponentType.ByteSize()
	n := acc.Count
	total := n * nComp
	var out []float32
	if dst != nil && len(dst) == total {
		out = dst
	} else {
		out = make([]float32, total)
	}

	if data != nil && n > 0 {
		if acc.ComponentType == ComponentFloat && acc.Type != AccessorMat2 && acc.Type != AccessorMat3 {
			if stride == elemSize {
				s := data[:total*4]
				_ = s[total*4-1]
				_ = out[total-1]
				i := 0
				for ; i+4 <= total; i += 4 {
					b := s[:16]
					_ = b[15]
					out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					out[i+1] = math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					out[i+2] = math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					out[i+3] = math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					s = s[16:]
				}
				for ; i < total; i++ {
					out[i] = math.Float32frombits(binary.LittleEndian.Uint32(s[:4]))
					s = s[4:]
				}
			} else {
				off := 0
				for i := range n {
					b := data[off : off+elemSize : off+elemSize]
					base := i * nComp
					row := out[base : base+nComp]
					for c := range nComp {
						row[c] = math.Float32frombits(binary.LittleEndian.Uint32(b[c*4 : c*4+4]))
					}
					off += stride
				}
			}
		} else if acc.Type != AccessorMat2 && acc.Type != AccessorMat3 {
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range n {
				elem := data[off : off+elemSize : off+elemSize]
				base := i * nComp
				row := out[base : base+nComp]
				for c := range nComp {
					row[c] = readFloatComponent(elem[c*compSize:], ct, norm)
				}
				off += stride
			}
		} else {
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range n {
				elem := data[off : off+elemSize : off+elemSize]
				base := i * nComp
				for c := range nComp {
					co := componentByteOffset(acc.Type, compSize, c)
					out[base+c] = readFloatComponent(elem[co:], ct, norm)
				}
				off += stride
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			base := dstIdx * nComp
			for c := range nComp {
				co := componentByteOffset(acc.Type, compSize, c)
				out[base+c] = readFloatComponent(elem[co:], ct, norm)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadScalar decodes a SCALAR accessor as []float32, supporting all glTF
// component types, normalized unpacking, byteStride, and sparse accessors.
func (d *Document) ReadScalar(accessorIndex int) ([]float32, error) {
	return d.readScalarInto(accessorIndex, nil)
}

func (d *Document) readScalarInto(accessorIndex int, dst []float32) ([]float32, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, err
	}
	if acc.Type != AccessorScalar {
		return nil, fmt.Errorf("gltf: accessor %d expected SCALAR, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	var out []float32
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]float32, n)
	}
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			if stride == 4 {
				s := data[:n*4]
				_ = s[n*4-1]
				_ = out[n-1]
				i := 0
				for ; i+4 <= n; i += 4 {
					b := s[:16]
					_ = b[15]
					out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					out[i+1] = math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					out[i+2] = math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					out[i+3] = math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					s = s[16:]
				}
				for ; i < n; i++ {
					out[i] = math.Float32frombits(binary.LittleEndian.Uint32(s[:4]))
					s = s[4:]
				}
			} else {
				off := 0
				for i := range out {
					out[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[off : off+4]))
					off += stride
				}
			}
		case ComponentUnsignedByte:
			if acc.Normalized {
				if stride == 1 {
					s := data[:n]
					for i, b := range s {
						out[i] = u8NormLUT[b]
					}
				} else {
					off := 0
					for i := range out {
						out[i] = u8NormLUT[data[off]]
						off += stride
					}
				}
			} else if stride == 1 {
				s := data[:n]
				for i, b := range s {
					out[i] = float32(b)
				}
			} else {
				off := 0
				for i := range out {
					out[i] = float32(data[off])
					off += stride
				}
			}
		default:
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				out[i] = readFloatComponent(data[off:], ct, norm)
				off += stride
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = readFloatComponent(elem, ct, norm)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadVec2 decodes a VEC2 accessor as []math3d.Vec2.
func (d *Document) ReadVec2(accessorIndex int) ([]math3d.Vec2, error) {
	out, _, err := d.readVec2Into(accessorIndex, nil)
	return out, err
}

func (d *Document) readVec2Into(accessorIndex int, dst []math3d.Vec2) ([]math3d.Vec2, bool, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, false, err
	}
	if acc.Type != AccessorVec2 {
		return nil, false, fmt.Errorf("gltf: accessor %d expected VEC2, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	var out []math3d.Vec2
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]math3d.Vec2, n)
	}
	allFinite := true
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			var finiteSum float32
			if stride == 8 {
				s := data[:n*8]
				_ = s[n*8-1]
				_ = out[n-1]
				i := 0
				for ; i+2 <= n; i += 2 {
					b := s[:16]
					_ = b[15]
					x0 := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y0 := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					x1 := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					y1 := math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					out[i] = math3d.Vec2{X: x0, Y: y0}
					out[i+1] = math3d.Vec2{X: x1, Y: y1}
					finiteSum += (x0 + y0) + (x1 + y1)
					s = s[16:]
				}
				for ; i < n; i++ {
					_ = s[7]
					x := math.Float32frombits(binary.LittleEndian.Uint32(s[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(s[4:8]))
					out[i] = math3d.Vec2{X: x, Y: y}
					finiteSum += x + y
					s = s[8:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+8 : off+8]
					_ = b[7]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					out[i] = math3d.Vec2{X: x, Y: y}
					finiteSum += x + y
					off += stride
				}
			}
			allFinite = finiteSum-finiteSum == 0
		case ComponentUnsignedShort:
			if acc.Normalized {
				off := 0
				for i := range out {
					b := data[off : off+4 : off+4]
					_ = b[3]
					out[i] = math3d.Vec2{
						X: float32(binary.LittleEndian.Uint16(b[0:2])) / 65535.0,
						Y: float32(binary.LittleEndian.Uint16(b[2:4])) / 65535.0,
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+4 : off+4]
					_ = b[3]
					out[i] = math3d.Vec2{
						X: float32(binary.LittleEndian.Uint16(b[0:2])),
						Y: float32(binary.LittleEndian.Uint16(b[2:4])),
					}
					off += stride
				}
			}
		case ComponentUnsignedByte:
			if acc.Normalized {
				off := 0
				for i := range out {
					out[i] = math3d.Vec2{
						X: u8NormLUT[data[off]],
						Y: u8NormLUT[data[off+1]],
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					out[i] = math3d.Vec2{
						X: float32(data[off]),
						Y: float32(data[off+1]),
					}
					off += stride
				}
			}
		default:
			cs := acc.ComponentType.ByteSize()
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				elem := data[off : off+elemSize : off+elemSize]
				out[i] = math3d.Vec2{
					X: readFloatComponent(elem[0:], ct, norm),
					Y: readFloatComponent(elem[cs:], ct, norm),
				}
				off += stride
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		cs := acc.ComponentType.ByteSize()
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = math3d.Vec2{
				X: readFloatComponent(elem[0:], ct, norm),
				Y: readFloatComponent(elem[cs:], ct, norm),
			}
			return nil
		}); err != nil {
			return nil, false, err
		}
		if ct == ComponentFloat {
			allFinite = false
		}
	}
	return out, allFinite, nil
}

// ReadVec3 decodes a VEC3 accessor as []math3d.Vec3.
func (d *Document) ReadVec3(accessorIndex int) ([]math3d.Vec3, error) {
	out, _, _, err := d.readVec3Into(accessorIndex, nil, false)
	return out, err
}

func (d *Document) readVec3Into(accessorIndex int, dst []math3d.Vec3, wantBounds bool) ([]math3d.Vec3, math3d.AABB, bool, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, math3d.AABBEmpty(), false, err
	}
	if acc.Type != AccessorVec3 {
		return nil, math3d.AABBEmpty(), false, fmt.Errorf("gltf: accessor %d expected VEC3, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	var out []math3d.Vec3
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]math3d.Vec3, n)
	}
	bounds := math3d.AABBEmpty()
	allFinite := true
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			var finiteSum float32
			if stride == 12 {
				s := data[:n*12]
				_ = s[n*12-1]
				_ = out[n-1]
				if wantBounds {
					b0 := s[:12]
					_ = b0[11]
					x0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[0:4]))
					y0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[4:8]))
					z0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[8:12]))
					v0 := math3d.Vec3{X: x0, Y: y0, Z: z0}
					out[0] = v0
					minV, maxV := v0, v0
					finiteSum = x0 + y0 + z0
					s = s[12:]
					for i := 1; i < n; i++ {
						b := s[:12]
						_ = b[11]
						x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
						y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
						z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
						out[i] = math3d.Vec3{X: x, Y: y, Z: z}
						finiteSum += x + y + z
						if x < minV.X {
							minV.X = x
						}
						if y < minV.Y {
							minV.Y = y
						}
						if z < minV.Z {
							minV.Z = z
						}
						if x > maxV.X {
							maxV.X = x
						}
						if y > maxV.Y {
							maxV.Y = y
						}
						if z > maxV.Z {
							maxV.Z = z
						}
						s = s[12:]
					}
					bounds = math3d.AABB{Min: minV, Max: maxV}
				} else {
					for i := range out {
						b := s[:12]
						_ = b[11]
						x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
						y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
						z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
						out[i] = math3d.Vec3{X: x, Y: y, Z: z}
						finiteSum += x + y + z
						s = s[12:]
					}
				}
			} else {
				off := 0
				if wantBounds {
					b0 := data[:12:12]
					_ = b0[11]
					x0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[0:4]))
					y0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[4:8]))
					z0 := math.Float32frombits(binary.LittleEndian.Uint32(b0[8:12]))
					v0 := math3d.Vec3{X: x0, Y: y0, Z: z0}
					out[0] = v0
					minV, maxV := v0, v0
					finiteSum = x0 + y0 + z0
					off = stride
					for i := 1; i < n; i++ {
						b := data[off : off+12 : off+12]
						_ = b[11]
						x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
						y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
						z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
						out[i] = math3d.Vec3{X: x, Y: y, Z: z}
						finiteSum += x + y + z
						if x < minV.X {
							minV.X = x
						}
						if y < minV.Y {
							minV.Y = y
						}
						if z < minV.Z {
							minV.Z = z
						}
						if x > maxV.X {
							maxV.X = x
						}
						if y > maxV.Y {
							maxV.Y = y
						}
						if z > maxV.Z {
							maxV.Z = z
						}
						off += stride
					}
					bounds = math3d.AABB{Min: minV, Max: maxV}
				} else {
					for i := range out {
						b := data[off : off+12 : off+12]
						_ = b[11]
						x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
						y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
						z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
						out[i] = math3d.Vec3{X: x, Y: y, Z: z}
						finiteSum += x + y + z
						off += stride
					}
				}
			}
			allFinite = finiteSum-finiteSum == 0
		case ComponentShort:
			if acc.Normalized {
				off := 0
				for i := range out {
					b := data[off : off+6 : off+6]
					_ = b[5]
					out[i] = math3d.Vec3{
						X: max(float32(int16(binary.LittleEndian.Uint16(b[0:2])))/32767.0, -1.0),
						Y: max(float32(int16(binary.LittleEndian.Uint16(b[2:4])))/32767.0, -1.0),
						Z: max(float32(int16(binary.LittleEndian.Uint16(b[4:6])))/32767.0, -1.0),
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+6 : off+6]
					_ = b[5]
					out[i] = math3d.Vec3{
						X: float32(int16(binary.LittleEndian.Uint16(b[0:2]))),
						Y: float32(int16(binary.LittleEndian.Uint16(b[2:4]))),
						Z: float32(int16(binary.LittleEndian.Uint16(b[4:6]))),
					}
					off += stride
				}
			}
			if wantBounds {
				bounds = computeAABB(out)
			}
		case ComponentUnsignedByte:
			if acc.Normalized {
				off := 0
				for i := range out {
					out[i] = math3d.Vec3{
						X: u8NormLUT[data[off]],
						Y: u8NormLUT[data[off+1]],
						Z: u8NormLUT[data[off+2]],
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					out[i] = math3d.Vec3{
						X: float32(data[off]),
						Y: float32(data[off+1]),
						Z: float32(data[off+2]),
					}
					off += stride
				}
			}
			if wantBounds {
				bounds = computeAABB(out)
			}
		default:
			cs := acc.ComponentType.ByteSize()
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				elem := data[off : off+elemSize : off+elemSize]
				out[i] = math3d.Vec3{
					X: readFloatComponent(elem[0:], ct, norm),
					Y: readFloatComponent(elem[cs:], ct, norm),
					Z: readFloatComponent(elem[2*cs:], ct, norm),
				}
				off += stride
			}
			if wantBounds {
				bounds = computeAABB(out)
			}
		}
	} else if wantBounds && n > 0 {
		bounds = math3d.AABB{}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		cs := acc.ComponentType.ByteSize()
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = math3d.Vec3{
				X: readFloatComponent(elem[0:], ct, norm),
				Y: readFloatComponent(elem[cs:], ct, norm),
				Z: readFloatComponent(elem[2*cs:], ct, norm),
			}
			return nil
		}); err != nil {
			return nil, math3d.AABBEmpty(), false, err
		}
		if wantBounds {
			bounds = computeAABB(out)
		}
		if ct == ComponentFloat {
			allFinite = false
		}
	}
	return out, bounds, allFinite, nil
}

// readVec3AsVec4 decodes a VEC3 accessor directly into []math3d.Vec4 with W = wVal,
// avoiding an intermediate []math3d.Vec3 allocation for RGB vertex colors.
func (d *Document) readVec3AsVec4(accessorIndex int, wVal float32) ([]math3d.Vec4, error) {
	out, _, err := d.readVec3AsVec4Into(accessorIndex, wVal, nil)
	return out, err
}

func (d *Document) readVec3AsVec4Into(accessorIndex int, wVal float32, dst []math3d.Vec4) ([]math3d.Vec4, bool, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, false, err
	}
	if acc.Type != AccessorVec3 {
		return nil, false, fmt.Errorf("gltf: accessor %d expected VEC3, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	var out []math3d.Vec4
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]math3d.Vec4, n)
	}
	allFinite := true
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			var finiteSum float32
			if stride == 12 {
				s := data[:n*12]
				_ = s[n*12-1]
				_ = out[n-1]
				for i := range out {
					b := s[:12]
					_ = b[11]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: wVal}
					finiteSum += x + y + z
					s = s[12:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+12 : off+12]
					_ = b[11]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: wVal}
					finiteSum += x + y + z
					off += stride
				}
			}
			allFinite = finiteSum-finiteSum == 0
		case ComponentUnsignedByte:
			if acc.Normalized {
				off := 0
				for i := range out {
					out[i] = math3d.Vec4{
						X: u8NormLUT[data[off]],
						Y: u8NormLUT[data[off+1]],
						Z: u8NormLUT[data[off+2]],
						W: wVal,
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					out[i] = math3d.Vec4{
						X: float32(data[off]),
						Y: float32(data[off+1]),
						Z: float32(data[off+2]),
						W: wVal,
					}
					off += stride
				}
			}
		case ComponentUnsignedShort:
			if acc.Normalized {
				off := 0
				for i := range out {
					b := data[off : off+6 : off+6]
					_ = b[5]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(b[0:2])) / 65535.0,
						Y: float32(binary.LittleEndian.Uint16(b[2:4])) / 65535.0,
						Z: float32(binary.LittleEndian.Uint16(b[4:6])) / 65535.0,
						W: wVal,
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+6 : off+6]
					_ = b[5]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(b[0:2])),
						Y: float32(binary.LittleEndian.Uint16(b[2:4])),
						Z: float32(binary.LittleEndian.Uint16(b[4:6])),
						W: wVal,
					}
					off += stride
				}
			}
		default:
			cs := acc.ComponentType.ByteSize()
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				elem := data[off : off+elemSize : off+elemSize]
				out[i] = math3d.Vec4{
					X: readFloatComponent(elem[0:], ct, norm),
					Y: readFloatComponent(elem[cs:], ct, norm),
					Z: readFloatComponent(elem[2*cs:], ct, norm),
					W: wVal,
				}
				off += stride
			}
		}
	} else {
		for i := range out {
			out[i].W = wVal
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		cs := acc.ComponentType.ByteSize()
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = math3d.Vec4{
				X: readFloatComponent(elem[0:], ct, norm),
				Y: readFloatComponent(elem[cs:], ct, norm),
				Z: readFloatComponent(elem[2*cs:], ct, norm),
				W: wVal,
			}
			return nil
		}); err != nil {
			return nil, false, err
		}
		if ct == ComponentFloat {
			allFinite = false
		}
	}
	return out, allFinite, nil
}

// ReadVec4 decodes a VEC4 accessor as []math3d.Vec4.
func (d *Document) ReadVec4(accessorIndex int) ([]math3d.Vec4, error) {
	out, _, err := d.readVec4Into(accessorIndex, nil)
	return out, err
}

func (d *Document) readVec4Into(accessorIndex int, dst []math3d.Vec4) ([]math3d.Vec4, bool, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, false, err
	}
	if acc.Type != AccessorVec4 {
		return nil, false, fmt.Errorf("gltf: accessor %d expected VEC4, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	var out []math3d.Vec4
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]math3d.Vec4, n)
	}
	allFinite := true
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			var finiteSum float32
			if stride == 16 {
				s := data[:n*16]
				_ = s[n*16-1]
				_ = out[n-1]
				for i := range out {
					b := s[:16]
					_ = b[15]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					w := math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: w}
					finiteSum += (x + y) + (z + w)
					s = s[16:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+16 : off+16]
					_ = b[15]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					w := math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: w}
					finiteSum += (x + y) + (z + w)
					off += stride
				}
			}
			allFinite = finiteSum-finiteSum == 0
		case ComponentUnsignedByte:
			if acc.Normalized {
				if stride == 4 {
					s := data[:n*4]
					_ = s[n*4-1]
					for i := range out {
						_ = s[3]
						out[i] = math3d.Vec4{
							X: u8NormLUT[s[0]],
							Y: u8NormLUT[s[1]],
							Z: u8NormLUT[s[2]],
							W: u8NormLUT[s[3]],
						}
						s = s[4:]
					}
				} else {
					off := 0
					for i := range out {
						b := data[off : off+4 : off+4]
						_ = b[3]
						out[i] = math3d.Vec4{
							X: u8NormLUT[b[0]],
							Y: u8NormLUT[b[1]],
							Z: u8NormLUT[b[2]],
							W: u8NormLUT[b[3]],
						}
						off += stride
					}
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+4 : off+4]
					_ = b[3]
					out[i] = math3d.Vec4{
						X: float32(b[0]),
						Y: float32(b[1]),
						Z: float32(b[2]),
						W: float32(b[3]),
					}
					off += stride
				}
			}
		case ComponentUnsignedShort:
			if acc.Normalized {
				off := 0
				for i := range out {
					b := data[off : off+8 : off+8]
					_ = b[7]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(b[0:2])) / 65535.0,
						Y: float32(binary.LittleEndian.Uint16(b[2:4])) / 65535.0,
						Z: float32(binary.LittleEndian.Uint16(b[4:6])) / 65535.0,
						W: float32(binary.LittleEndian.Uint16(b[6:8])) / 65535.0,
					}
					off += stride
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+8 : off+8]
					_ = b[7]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(b[0:2])),
						Y: float32(binary.LittleEndian.Uint16(b[2:4])),
						Z: float32(binary.LittleEndian.Uint16(b[4:6])),
						W: float32(binary.LittleEndian.Uint16(b[6:8])),
					}
					off += stride
				}
			}
		default:
			cs := acc.ComponentType.ByteSize()
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				elem := data[off : off+elemSize : off+elemSize]
				out[i] = math3d.Vec4{
					X: readFloatComponent(elem[0:], ct, norm),
					Y: readFloatComponent(elem[cs:], ct, norm),
					Z: readFloatComponent(elem[2*cs:], ct, norm),
					W: readFloatComponent(elem[3*cs:], ct, norm),
				}
				off += stride
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		cs := acc.ComponentType.ByteSize()
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = math3d.Vec4{
				X: readFloatComponent(elem[0:], ct, norm),
				Y: readFloatComponent(elem[cs:], ct, norm),
				Z: readFloatComponent(elem[2*cs:], ct, norm),
				W: readFloatComponent(elem[3*cs:], ct, norm),
			}
			return nil
		}); err != nil {
			return nil, false, err
		}
		if ct == ComponentFloat {
			allFinite = false
		}
	}
	return out, allFinite, nil
}

// ReadMat4 decodes a MAT4 accessor as column-major []math3d.Mat4.
func (d *Document) ReadMat4(accessorIndex int) ([]math3d.Mat4, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, err
	}
	if acc.Type != AccessorMat4 {
		return nil, fmt.Errorf("gltf: accessor %d expected MAT4, got %s", accessorIndex, acc.Type)
	}
	n := acc.Count
	out := make([]math3d.Mat4, n)
	if data != nil && n > 0 {
		if acc.ComponentType == ComponentFloat {
			if stride == 64 {
				s := data[:n*64]
				_ = s[n*64-1]
				_ = out[n-1]
				for i := range out {
					b := s[:64]
					_ = b[63]
					out[i] = math3d.Mat4{
						math.Float32frombits(binary.LittleEndian.Uint32(b[0:4])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[4:8])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[24:28])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[28:32])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[32:36])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[36:40])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[40:44])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[44:48])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[48:52])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[52:56])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[56:60])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[60:64])),
					}
					s = s[64:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+64 : off+64]
					_ = b[63]
					out[i] = math3d.Mat4{
						math.Float32frombits(binary.LittleEndian.Uint32(b[0:4])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[4:8])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[8:12])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[12:16])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[24:28])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[28:32])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[32:36])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[36:40])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[40:44])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[44:48])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[48:52])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[52:56])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[56:60])),
						math.Float32frombits(binary.LittleEndian.Uint32(b[60:64])),
					}
					off += stride
				}
			}
		} else {
			cs := acc.ComponentType.ByteSize()
			ct, norm := acc.ComponentType, acc.Normalized
			off := 0
			for i := range out {
				elem := data[off : off+elemSize : off+elemSize]
				var m math3d.Mat4
				for k := range 16 {
					m[k] = readFloatComponent(elem[k*cs:], ct, norm)
				}
				out[i] = m
				off += stride
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		cs := acc.ComponentType.ByteSize()
		ct, norm := acc.ComponentType, acc.Normalized
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			var m math3d.Mat4
			for k := range 16 {
				m[k] = readFloatComponent(elem[k*cs:], ct, norm)
			}
			out[dstIdx] = m
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReadIndices decodes a SCALAR index accessor (UNSIGNED_BYTE, UNSIGNED_SHORT,
// or UNSIGNED_INT) as []uint32.
func (d *Document) ReadIndices(accessorIndex int) ([]uint32, error) {
	out, _, err := d.readIndicesInto(accessorIndex, nil)
	return out, err
}

func (d *Document) readIndicesInto(accessorIndex int, dst []uint32) ([]uint32, uint32, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, 0, err
	}
	if acc.Type != AccessorScalar {
		return nil, 0, fmt.Errorf("gltf: index accessor %d expected SCALAR, got %s", accessorIndex, acc.Type)
	}
	switch acc.ComponentType {
	case ComponentUnsignedByte, ComponentUnsignedShort, ComponentUnsignedInt:
	default:
		return nil, 0, fmt.Errorf("gltf: index accessor %d unsupported componentType %d", accessorIndex, acc.ComponentType)
	}

	n := acc.Count
	var out []uint32
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]uint32, n)
	}
	var maxIdx uint32
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentUnsignedShort:
			if stride == 2 {
				s := data[:n*2]
				_ = s[n*2-1]
				_ = out[n-1]
				i := 0
				for ; i+4 <= n; i += 4 {
					b := s[:8]
					_ = b[7]
					v0 := uint32(binary.LittleEndian.Uint16(b[0:2]))
					v1 := uint32(binary.LittleEndian.Uint16(b[2:4]))
					v2 := uint32(binary.LittleEndian.Uint16(b[4:6]))
					v3 := uint32(binary.LittleEndian.Uint16(b[6:8]))
					out[i], out[i+1], out[i+2], out[i+3] = v0, v1, v2, v3
					m := max(max(v0, v1), max(v2, v3))
					if m > maxIdx {
						maxIdx = m
					}
					s = s[8:]
				}
				for ; i < n; i++ {
					v := uint32(binary.LittleEndian.Uint16(s[:2]))
					out[i] = v
					if v > maxIdx {
						maxIdx = v
					}
					s = s[2:]
				}
			} else {
				off := 0
				for i := range out {
					v := uint32(binary.LittleEndian.Uint16(data[off : off+2]))
					out[i] = v
					if v > maxIdx {
						maxIdx = v
					}
					off += stride
				}
			}
		case ComponentUnsignedInt:
			if stride == 4 {
				s := data[:n*4]
				_ = s[n*4-1]
				_ = out[n-1]
				i := 0
				for ; i+4 <= n; i += 4 {
					b := s[:16]
					_ = b[15]
					v0 := binary.LittleEndian.Uint32(b[0:4])
					v1 := binary.LittleEndian.Uint32(b[4:8])
					v2 := binary.LittleEndian.Uint32(b[8:12])
					v3 := binary.LittleEndian.Uint32(b[12:16])
					out[i], out[i+1], out[i+2], out[i+3] = v0, v1, v2, v3
					m := max(max(v0, v1), max(v2, v3))
					if m > maxIdx {
						maxIdx = m
					}
					s = s[16:]
				}
				for ; i < n; i++ {
					v := binary.LittleEndian.Uint32(s[:4])
					out[i] = v
					if v > maxIdx {
						maxIdx = v
					}
					s = s[4:]
				}
			} else {
				off := 0
				for i := range out {
					v := binary.LittleEndian.Uint32(data[off : off+4])
					out[i] = v
					if v > maxIdx {
						maxIdx = v
					}
					off += stride
				}
			}
		case ComponentUnsignedByte:
			if stride == 1 {
				s := data[:n]
				var maxB byte
				for i, b := range s {
					out[i] = uint32(b)
					if b > maxB {
						maxB = b
					}
				}
				maxIdx = uint32(maxB)
			} else {
				off := 0
				var maxB byte
				for i := range out {
					b := data[off]
					out[i] = uint32(b)
					if b > maxB {
						maxB = b
					}
					off += stride
				}
				maxIdx = uint32(maxB)
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		ct := acc.ComponentType
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			var v uint32
			switch ct {
			case ComponentUnsignedByte:
				v = uint32(elem[0])
			case ComponentUnsignedShort:
				v = uint32(binary.LittleEndian.Uint16(elem[:2]))
			default:
				v = binary.LittleEndian.Uint32(elem[:4])
			}
			out[dstIdx] = v
			if v > maxIdx {
				maxIdx = v
			}
			return nil
		}); err != nil {
			return nil, 0, err
		}
	}
	return out, maxIdx, nil
}

// ReadJoints decodes a VEC4 JOINTS_n accessor (UNSIGNED_BYTE or UNSIGNED_SHORT)
// as [][4]uint16.
func (d *Document) ReadJoints(accessorIndex int) ([][4]uint16, error) {
	out, _, err := d.readJointsInto(accessorIndex, nil)
	return out, err
}

func (d *Document) readJointsInto(accessorIndex int, dst [][4]uint16) ([][4]uint16, uint16, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, 0, err
	}
	if acc.Type != AccessorVec4 {
		return nil, 0, fmt.Errorf("gltf: joints accessor %d expected VEC4, got %s", accessorIndex, acc.Type)
	}
	switch acc.ComponentType {
	case ComponentUnsignedByte, ComponentUnsignedShort:
	default:
		return nil, 0, fmt.Errorf("gltf: joints accessor %d unsupported componentType %d", accessorIndex, acc.ComponentType)
	}

	n := acc.Count
	var out [][4]uint16
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([][4]uint16, n)
	}
	var maxJoint uint16
	if data != nil && n > 0 {
		if acc.ComponentType == ComponentUnsignedByte {
			var maxB byte
			if stride == 4 {
				s := data[:n*4]
				_ = s[n*4-1]
				for i := range out {
					_ = s[3]
					j0, j1, j2, j3 := s[0], s[1], s[2], s[3]
					out[i] = [4]uint16{uint16(j0), uint16(j1), uint16(j2), uint16(j3)}
					m := max(max(j0, j1), max(j2, j3))
					if m > maxB {
						maxB = m
					}
					s = s[4:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+4 : off+4]
					_ = b[3]
					j0, j1, j2, j3 := b[0], b[1], b[2], b[3]
					out[i] = [4]uint16{uint16(j0), uint16(j1), uint16(j2), uint16(j3)}
					m := max(max(j0, j1), max(j2, j3))
					if m > maxB {
						maxB = m
					}
					off += stride
				}
			}
			maxJoint = uint16(maxB)
		} else {
			if stride == 8 {
				s := data[:n*8]
				_ = s[n*8-1]
				_ = out[n-1]
				i := 0
				for ; i+2 <= n; i += 2 {
					b := s[:16]
					_ = b[15]
					a0, a1, a2, a3 := binary.LittleEndian.Uint16(b[0:2]), binary.LittleEndian.Uint16(b[2:4]), binary.LittleEndian.Uint16(b[4:6]), binary.LittleEndian.Uint16(b[6:8])
					c0, c1, c2, c3 := binary.LittleEndian.Uint16(b[8:10]), binary.LittleEndian.Uint16(b[10:12]), binary.LittleEndian.Uint16(b[12:14]), binary.LittleEndian.Uint16(b[14:16])
					out[i] = [4]uint16{a0, a1, a2, a3}
					out[i+1] = [4]uint16{c0, c1, c2, c3}
					m := max(max(max(a0, a1), max(a2, a3)), max(max(c0, c1), max(c2, c3)))
					if m > maxJoint {
						maxJoint = m
					}
					s = s[16:]
				}
				for ; i < n; i++ {
					_ = s[7]
					a0, a1, a2, a3 := binary.LittleEndian.Uint16(s[0:2]), binary.LittleEndian.Uint16(s[2:4]), binary.LittleEndian.Uint16(s[4:6]), binary.LittleEndian.Uint16(s[6:8])
					out[i] = [4]uint16{a0, a1, a2, a3}
					m := max(max(a0, a1), max(a2, a3))
					if m > maxJoint {
						maxJoint = m
					}
					s = s[8:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+8 : off+8]
					_ = b[7]
					a0, a1, a2, a3 := binary.LittleEndian.Uint16(b[0:2]), binary.LittleEndian.Uint16(b[2:4]), binary.LittleEndian.Uint16(b[4:6]), binary.LittleEndian.Uint16(b[6:8])
					out[i] = [4]uint16{a0, a1, a2, a3}
					m := max(max(a0, a1), max(a2, a3))
					if m > maxJoint {
						maxJoint = m
					}
					off += stride
				}
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		isU8 := acc.ComponentType == ComponentUnsignedByte
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			var j [4]uint16
			if isU8 {
				j = [4]uint16{uint16(elem[0]), uint16(elem[1]), uint16(elem[2]), uint16(elem[3])}
			} else {
				j = [4]uint16{
					binary.LittleEndian.Uint16(elem[0:2]),
					binary.LittleEndian.Uint16(elem[2:4]),
					binary.LittleEndian.Uint16(elem[4:6]),
					binary.LittleEndian.Uint16(elem[6:8]),
				}
			}
			out[dstIdx] = j
			m := max(max(j[0], j[1]), max(j[2], j[3]))
			if m > maxJoint {
				maxJoint = m
			}
			return nil
		}); err != nil {
			return nil, 0, err
		}
	}
	return out, maxJoint, nil
}

// ReadWeights decodes a VEC4 WEIGHTS_n accessor (FLOAT, normalized
// UNSIGNED_BYTE, or normalized UNSIGNED_SHORT) as []math3d.Vec4.
func (d *Document) ReadWeights(accessorIndex int) ([]math3d.Vec4, error) {
	out, _, err := d.readWeightsInto(accessorIndex, nil)
	return out, err
}

func (d *Document) readWeightsInto(accessorIndex int, dst []math3d.Vec4) ([]math3d.Vec4, bool, error) {
	acc, data, stride, elemSize, err := d.resolveAccessor(accessorIndex)
	if err != nil {
		return nil, false, err
	}
	if acc.Type != AccessorVec4 {
		return nil, false, fmt.Errorf("gltf: weights accessor %d expected VEC4, got %s", accessorIndex, acc.Type)
	}
	switch acc.ComponentType {
	case ComponentFloat, ComponentUnsignedByte, ComponentUnsignedShort:
	default:
		return nil, false, fmt.Errorf("gltf: weights accessor %d unsupported componentType %d", accessorIndex, acc.ComponentType)
	}
	// Per glTF 2.0 spec, integer WEIGHTS_n accessors are normalized to [0, 1].
	n := acc.Count
	var out []math3d.Vec4
	if dst != nil && len(dst) == n {
		out = dst
	} else {
		out = make([]math3d.Vec4, n)
	}
	allFinite := true
	if data != nil && n > 0 {
		switch acc.ComponentType {
		case ComponentFloat:
			var finiteSum float32
			if stride == 16 {
				s := data[:n*16]
				_ = s[n*16-1]
				_ = out[n-1]
				for i := range out {
					b := s[:16]
					_ = b[15]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					w := math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: w}
					finiteSum += (x + y) + (z + w)
					s = s[16:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+16 : off+16]
					_ = b[15]
					x := math.Float32frombits(binary.LittleEndian.Uint32(b[0:4]))
					y := math.Float32frombits(binary.LittleEndian.Uint32(b[4:8]))
					z := math.Float32frombits(binary.LittleEndian.Uint32(b[8:12]))
					w := math.Float32frombits(binary.LittleEndian.Uint32(b[12:16]))
					out[i] = math3d.Vec4{X: x, Y: y, Z: z, W: w}
					finiteSum += (x + y) + (z + w)
					off += stride
				}
			}
			allFinite = finiteSum-finiteSum == 0
		case ComponentUnsignedByte:
			if stride == 4 {
				s := data[:n*4]
				_ = s[n*4-1]
				for i := range out {
					_ = s[3]
					out[i] = math3d.Vec4{
						X: u8NormLUT[s[0]],
						Y: u8NormLUT[s[1]],
						Z: u8NormLUT[s[2]],
						W: u8NormLUT[s[3]],
					}
					s = s[4:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+4 : off+4]
					_ = b[3]
					out[i] = math3d.Vec4{
						X: u8NormLUT[b[0]],
						Y: u8NormLUT[b[1]],
						Z: u8NormLUT[b[2]],
						W: u8NormLUT[b[3]],
					}
					off += stride
				}
			}
		case ComponentUnsignedShort:
			if stride == 8 {
				s := data[:n*8]
				_ = s[n*8-1]
				for i := range out {
					_ = s[7]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(s[0:2])) / 65535.0,
						Y: float32(binary.LittleEndian.Uint16(s[2:4])) / 65535.0,
						Z: float32(binary.LittleEndian.Uint16(s[4:6])) / 65535.0,
						W: float32(binary.LittleEndian.Uint16(s[6:8])) / 65535.0,
					}
					s = s[8:]
				}
			} else {
				off := 0
				for i := range out {
					b := data[off : off+8 : off+8]
					_ = b[7]
					out[i] = math3d.Vec4{
						X: float32(binary.LittleEndian.Uint16(b[0:2])) / 65535.0,
						Y: float32(binary.LittleEndian.Uint16(b[2:4])) / 65535.0,
						Z: float32(binary.LittleEndian.Uint16(b[4:6])) / 65535.0,
						W: float32(binary.LittleEndian.Uint16(b[6:8])) / 65535.0,
					}
					off += stride
				}
			}
		}
	}
	if acc.Sparse != nil && acc.Sparse.Count != 0 {
		normalized := acc.Normalized || acc.ComponentType != ComponentFloat
		cs := acc.ComponentType.ByteSize()
		ct := acc.ComponentType
		if err := d.applySparse(acc, elemSize, func(dstIdx int, elem []byte) error {
			out[dstIdx] = math3d.Vec4{
				X: readFloatComponent(elem[0:], ct, normalized),
				Y: readFloatComponent(elem[cs:], ct, normalized),
				Z: readFloatComponent(elem[2*cs:], ct, normalized),
				W: readFloatComponent(elem[3*cs:], ct, normalized),
			}
			return nil
		}); err != nil {
			return nil, false, err
		}
		if ct == ComponentFloat {
			allFinite = false
		}
	}
	return out, allFinite, nil
}

// adoptRawMessage takes ownership of a json.RawMessage freshly allocated by
// json.Unmarshal inside load(), capping its capacity to prevent append aliasing.
func adoptRawMessage(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return raw[:len(raw):len(raw)]
}

// adoptExtensions takes ownership of an extensions map freshly allocated by
// json.Unmarshal inside load(), normalizing empty payloads and capping capacities.
func adoptExtensions(in map[string]json.RawMessage) map[string]json.RawMessage {
	if len(in) == 0 {
		return nil
	}
	for name, payload := range in {
		in[name] = adoptRawMessage(payload)
	}
	return in
}

// cloneExtensions deep-copies each extension payload so a Document never
// aliases the decoder's memory.
func cloneExtensions(in map[string]json.RawMessage) map[string]json.RawMessage {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(in))
	for name, payload := range in {
		out[name] = cloneRawMessage(payload)
	}
	return out
}

func cloneRawMessage(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	return cp
}

// --- Raw JSON schema types ---

type rawGLTF struct {
	Asset              rawAsset                   `json:"asset"`
	ExtensionsUsed     []string                   `json:"extensionsUsed"`
	ExtensionsRequired []string                   `json:"extensionsRequired"`
	Scene              *int                       `json:"scene"`
	Scenes             []rawScene                 `json:"scenes"`
	Nodes              []rawNode                  `json:"nodes"`
	Cameras            []rawCamera                `json:"cameras"`
	Buffers            []rawBuffer                `json:"buffers"`
	BufferViews        []rawBufferView            `json:"bufferViews"`
	Accessors          []rawAccessor              `json:"accessors"`
	Samplers           []rawSampler               `json:"samplers"`
	Images             []rawImage                 `json:"images"`
	Textures           []rawTexture               `json:"textures"`
	Materials          []rawMaterial              `json:"materials"`
	Meshes             []rawMesh                  `json:"meshes"`
	Skins              []rawSkin                  `json:"skins"`
	Animations         []rawAnimation             `json:"animations"`
	Extensions         map[string]json.RawMessage `json:"extensions"`
	Extras             json.RawMessage            `json:"extras"`
}

type rawAsset struct {
	Version    string                     `json:"version"`
	MinVersion string                     `json:"minVersion"`
	Generator  string                     `json:"generator"`
	Copyright  string                     `json:"copyright"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawScene struct {
	Name       string                     `json:"name"`
	Nodes      []int                      `json:"nodes"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawNode struct {
	Name        string                     `json:"name"`
	Children    []int                      `json:"children"`
	Matrix      []float32                  `json:"matrix"`
	Translation []float32                  `json:"translation"`
	Rotation    []float32                  `json:"rotation"`
	Scale       []float32                  `json:"scale"`
	Mesh        *int                       `json:"mesh"`
	Skin        *int                       `json:"skin"`
	Camera      *int                       `json:"camera"`
	Weights     []float32                  `json:"weights"`
	Extras      json.RawMessage            `json:"extras"`
	Extensions  map[string]json.RawMessage `json:"extensions"`
}

type rawLightsExtension struct {
	Lights []rawLight `json:"lights"`
}

type rawLight struct {
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Color     []float32       `json:"color"`
	Intensity *float32        `json:"intensity"`
	Range     *float32        `json:"range"`
	Spot      *rawLightSpot   `json:"spot"`
	Extras    json.RawMessage `json:"extras"`
}

type rawLightSpot struct {
	InnerConeAngle *float32 `json:"innerConeAngle"`
	OuterConeAngle *float32 `json:"outerConeAngle"`
}

type rawCamera struct {
	Name         string                 `json:"name"`
	Type         string                 `json:"type"`
	Perspective  *rawCameraPerspective  `json:"perspective"`
	Orthographic *rawCameraOrthographic `json:"orthographic"`
	Extras       json.RawMessage        `json:"extras"`
}

type rawCameraPerspective struct {
	AspectRatio float32 `json:"aspectRatio"`
	YFOV        float32 `json:"yfov"`
	ZNear       float32 `json:"znear"`
	ZFar        float32 `json:"zfar"`
}

type rawCameraOrthographic struct {
	XMag  float32 `json:"xmag"`
	YMag  float32 `json:"ymag"`
	ZNear float32 `json:"znear"`
	ZFar  float32 `json:"zfar"`
}

type rawBuffer struct {
	Name       string                     `json:"name"`
	URI        string                     `json:"uri"`
	ByteLength int                        `json:"byteLength"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawBufferView struct {
	Name       string                     `json:"name"`
	Buffer     int                        `json:"buffer"`
	ByteOffset int                        `json:"byteOffset"`
	ByteLength int                        `json:"byteLength"`
	ByteStride int                        `json:"byteStride"`
	Target     int                        `json:"target"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawAccessor struct {
	Name          string             `json:"name"`
	BufferView    *int               `json:"bufferView"`
	ByteOffset    int                `json:"byteOffset"`
	ComponentType int                `json:"componentType"`
	Normalized    bool               `json:"normalized"`
	Count         int                `json:"count"`
	Type          string             `json:"type"`
	Min           []float32          `json:"min"`
	Max           []float32          `json:"max"`
	Sparse        *rawAccessorSparse `json:"sparse"`
	Extras        json.RawMessage    `json:"extras"`
}

type rawAccessorSparse struct {
	Count   int                      `json:"count"`
	Indices rawAccessorSparseIndices `json:"indices"`
	Values  rawAccessorSparseValues  `json:"values"`
}

type rawAccessorSparseIndices struct {
	BufferView    int `json:"bufferView"`
	ByteOffset    int `json:"byteOffset"`
	ComponentType int `json:"componentType"`
}

type rawAccessorSparseValues struct {
	BufferView int `json:"bufferView"`
	ByteOffset int `json:"byteOffset"`
}

type rawSampler struct {
	Name      string          `json:"name"`
	MagFilter int             `json:"magFilter"`
	MinFilter int             `json:"minFilter"`
	WrapS     *int            `json:"wrapS"`
	WrapT     *int            `json:"wrapT"`
	Extras    json.RawMessage `json:"extras"`
}

type rawImage struct {
	Name       string                     `json:"name"`
	URI        string                     `json:"uri"`
	MimeType   string                     `json:"mimeType"`
	BufferView *int                       `json:"bufferView"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawTexture struct {
	Name       string                     `json:"name"`
	Sampler    *int                       `json:"sampler"`
	Source     *int                       `json:"source"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawTextureInfo struct {
	Index      *int                       `json:"index"`
	TexCoord   int                        `json:"texCoord"`
	Scale      *float32                   `json:"scale"`
	Strength   *float32                   `json:"strength"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawTextureTransform struct {
	Offset   json.RawMessage `json:"offset"`
	Rotation json.RawMessage `json:"rotation"`
	Scale    json.RawMessage `json:"scale"`
	TexCoord json.RawMessage `json:"texCoord"`
}

type rawPBR struct {
	BaseColorFactor          *[4]float32     `json:"baseColorFactor"`
	BaseColorTexture         *rawTextureInfo `json:"baseColorTexture"`
	MetallicFactor           *float32        `json:"metallicFactor"`
	RoughnessFactor          *float32        `json:"roughnessFactor"`
	MetallicRoughnessTexture *rawTextureInfo `json:"metallicRoughnessTexture"`
}

type rawMaterial struct {
	Name                 string                     `json:"name"`
	PBRMetallicRoughness *rawPBR                    `json:"pbrMetallicRoughness"`
	NormalTexture        *rawTextureInfo            `json:"normalTexture"`
	OcclusionTexture     *rawTextureInfo            `json:"occlusionTexture"`
	EmissiveTexture      *rawTextureInfo            `json:"emissiveTexture"`
	EmissiveFactor       *[3]float32                `json:"emissiveFactor"`
	AlphaMode            string                     `json:"alphaMode"`
	AlphaCutoff          *float32                   `json:"alphaCutoff"`
	DoubleSided          bool                       `json:"doubleSided"`
	Extensions           map[string]json.RawMessage `json:"extensions"`
	Extras               json.RawMessage            `json:"extras"`
}

type rawVariantsExt struct {
	Variants []json.RawMessage `json:"variants"`
}

type rawVariant struct {
	Name   *string         `json:"name"`
	Extras json.RawMessage `json:"extras"`
}

type rawPrimitiveVariantsExt struct {
	Mappings []json.RawMessage `json:"mappings"`
}

type rawVariantMapping struct {
	Material *int   `json:"material"`
	Variants []*int `json:"variants"`
}

type rawMesh struct {
	Name       string                     `json:"name"`
	Primitives []rawPrimitive             `json:"primitives"`
	Weights    []float32                  `json:"weights"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawPrimitive struct {
	Mode       *int                       `json:"mode"`
	Indices    *int                       `json:"indices"`
	Material   *int                       `json:"material"`
	Attributes map[string]int             `json:"attributes"`
	Targets    []map[string]int           `json:"targets"`
	Extensions map[string]json.RawMessage `json:"extensions"`
	Extras     json.RawMessage            `json:"extras"`
}

type rawSkin struct {
	Name                string          `json:"name"`
	Joints              []int           `json:"joints"`
	Skeleton            *int            `json:"skeleton"`
	InverseBindMatrices *int            `json:"inverseBindMatrices"`
	Extras              json.RawMessage `json:"extras"`
}

type rawAnimation struct {
	Name       string                     `json:"name"`
	Channels   []rawAnimChannel           `json:"channels"`
	Samplers   []rawAnimSampler           `json:"samplers"`
	Extras     json.RawMessage            `json:"extras"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawAnimChannel struct {
	Sampler *int          `json:"sampler"`
	Target  rawAnimTarget `json:"target"`
}

type rawAnimTarget struct {
	Node       *int                       `json:"node"`
	Path       string                     `json:"path"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawAnimSampler struct {
	Input         *int   `json:"input"`
	Output        *int   `json:"output"`
	Interpolation string `json:"interpolation"`
}
