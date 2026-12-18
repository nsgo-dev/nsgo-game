package scenemodel

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const defaultGLBGenerator = "nsgo-dev/game scenemodel"

// GLBPath identifies which node property a GLBChannel animates: a local transform property or the morph target weights of the node's mesh.
type GLBPath string

const (
	// GLBPathTranslation targets a glTF node's local translation (VEC3).
	GLBPathTranslation GLBPath = "translation"
	// GLBPathRotation targets a glTF node's local rotation quaternion (VEC4, XYZW).
	GLBPathRotation GLBPath = "rotation"
	// GLBPathScale targets a glTF node's local scale (VEC3).
	GLBPathScale GLBPath = "scale"
	// GLBPathWeights targets the morph target weights of the mesh on a glTF node (SCALAR, one per target per key). ExportGLB writes it; EncodeGLB, which writes no morph targets, leaves it out.
	GLBPathWeights GLBPath = "weights"
)

// GLBChannel is one sampled LINEAR glTF 2.0 animation track targeting a single node property.
// Node identifies a scene3d.Node inside the exported Built scene; when Node is nil, NodeName
// selects a synthetic node (such as "cutscene_camera") or a built node by its exported name.
// Exactly one of Translations, Rotations, Scales, or Weights must match Path and have length
// equal to len(GLBAnimation.Times).
type GLBChannel struct {
	Node         *scene3d.Node
	NodeName     string
	Path         GLBPath
	Translations []math3d.Vec3
	Rotations    []math3d.Quat
	Scales       []math3d.Vec3
	// Weights holds, for a GLBPathWeights channel, one slice of morph target weights per key, each as long as the node's mesh has targets.
	Weights [][]float32
}

// GLBPointerChannel is one sampled LINEAR KHR_animation_pointer track. Pointer is the JSON pointer of the animated property in the exported GLB, such as "/materials/0/emissiveFactor", so its index counts the materials, cameras or nodes ExportGLB writes. Values holds the property's components for each of GLBAnimation.Times, key after key: one to four per key, or any number for a morph weights array such as "/nodes/0/weights", which is written as a SCALAR output.
type GLBPointerChannel struct {
	Pointer string
	Values  []float32
}

// GLBCameraNode describes an extra root camera node emitted alongside the scene's own nodes,
// such as the "cutscene_camera" node produced by cutscene.SampleGLTFAnimation.
type GLBCameraNode struct {
	Name        string
	Translation math3d.Vec3
	Rotation    math3d.Quat
	Projection  scene3d.Projection
}

// GLBAnimation is one sampled LINEAR glTF 2.0 animation clip embedded by EncodeGLB.
type GLBAnimation struct {
	// Name is written to the glTF animation's name field.
	Name string
	// Times holds strictly increasing, finite, non-negative keyframe timestamps in seconds
	// shared by every channel in the animation.
	Times []float32
	// Channels lists the animated node TRS tracks in deterministic order.
	Channels []GLBChannel
	// Pointers lists KHR_animation_pointer tracks, such as material factors and camera properties, in deterministic order. ExportGLB writes them; EncodeGLB leaves them out.
	Pointers []GLBPointerChannel
	// CameraNode optionally adds a root camera node to the exported glTF scene so camera
	// animation channels can target it by name.
	CameraNode *GLBCameraNode
	// Events holds the clip's timed events, such as footsteps or hit frames, in seconds from the clip's start. ExportGLB and EncodeGLB write them, sorted by time, to the glTF animation's extras.nsgo_events in the form anim3d.ClipFromGLTF and anim3d.LoadEventsFromGLTFExtras read, and leave extras out when Events is empty. A time must be finite and non-negative and a name non-empty. glTF has no animation without channels, so the events of a clip that writes none are recorded in ExportOptions.Report.Skipped as "animation_events".
	Events []anim3d.ClipEvent
	// Skipped lists the source animation's tracks that the channels do not carry, such as
	// those cutscene.SampleGLTFAnimation cannot represent, in deterministic order. ExportGLB
	// appends them to ExportOptions.Report.Skipped; they do not change the exported bytes.
	Skipped []ExportSkipped
}

// GLBExportOptions configures EncodeGLB.
type GLBExportOptions struct {
	// Generator overrides asset.generator when non-empty (defaults to "nsgo-dev/game scenemodel").
	Generator string
	// Animations holds optional sampled animations (for example from cutscene.SampleGLTFAnimation)
	// to embed in the exported GLB.
	Animations []GLBAnimation
	// Meshopt, when non-nil, compresses the GLB with gltf.CompressGLB and these options, so viewers need EXT_meshopt_compression (or KHR_meshopt_compression) support to read it.
	Meshopt *gltf.MeshoptOptions
}

// EncodeGLB encodes b into a deterministic binary glTF 2.0 (.glb) document containing one
// glTF node per scene3d.Node reached from b.Layers (layers, objects, and model sub-nodes),
// one geometry accessor set per distinct Part.MeshID, one PBR metallic-roughness material
// per distinct Part.MaterialID, one glTF camera per b.Cameras entry on its node, and any
// sampled animations supplied in opts.Animations.
//
// Textures, skins and morph targets are not embedded by EncodeGLB, so it leaves out GLBPathWeights
// channels and an animation that has only those; materials carry their base color, metallic,
// roughness, emissive (with KHR_materials_emissive_strength when above 1), alpha mode,
// alpha cutoff, and double-sidedness.
func EncodeGLB(b *Built, opts GLBExportOptions) ([]byte, error) {
	if b == nil {
		return nil, errors.New("scenemodel: EncodeGLB requires a non-nil Built scene")
	}

	type gltfAsset struct {
		Version   string `json:"version"`
		Generator string `json:"generator"`
	}
	type gltfPBR struct {
		BaseColorFactor [4]float32 `json:"baseColorFactor"`
		MetallicFactor  float32    `json:"metallicFactor"`
		RoughnessFactor float32    `json:"roughnessFactor"`
	}
	type gltfEmissiveStrength struct {
		EmissiveStrength float32 `json:"emissiveStrength"`
	}
	type gltfMaterialExtensions struct {
		EmissiveStrength *gltfEmissiveStrength `json:"KHR_materials_emissive_strength,omitempty"`
	}
	type gltfMaterial struct {
		Name                 string                  `json:"name,omitempty"`
		PBRMetallicRoughness gltfPBR                 `json:"pbrMetallicRoughness"`
		EmissiveFactor       *[3]float32             `json:"emissiveFactor,omitempty"`
		AlphaMode            string                  `json:"alphaMode,omitempty"`
		AlphaCutoff          *float32                `json:"alphaCutoff,omitempty"`
		DoubleSided          bool                    `json:"doubleSided,omitempty"`
		Extensions           *gltfMaterialExtensions `json:"extensions,omitempty"`
	}
	type gltfPrimitive struct {
		Attributes map[string]int `json:"attributes"`
		Indices    int            `json:"indices"`
		Material   int            `json:"material"`
		Mode       int            `json:"mode"`
	}
	type gltfMesh struct {
		Name       string          `json:"name,omitempty"`
		Primitives []gltfPrimitive `json:"primitives"`
	}
	type gltfNode struct {
		Name        string      `json:"name,omitempty"`
		Children    []int       `json:"children,omitempty"`
		Translation *[3]float32 `json:"translation,omitempty"`
		Rotation    *[4]float32 `json:"rotation,omitempty"`
		Scale       *[3]float32 `json:"scale,omitempty"`
		Mesh        *int        `json:"mesh,omitempty"`
		Camera      *int        `json:"camera,omitempty"`
	}
	type gltfScene struct {
		Nodes []int `json:"nodes,omitempty"`
	}
	type gltfAnimTarget struct {
		Node int    `json:"node"`
		Path string `json:"path"`
	}
	type gltfAnimChannel struct {
		Sampler int            `json:"sampler"`
		Target  gltfAnimTarget `json:"target"`
	}
	type gltfAnimSampler struct {
		Input         int    `json:"input"`
		Interpolation string `json:"interpolation"`
		Output        int    `json:"output"`
	}
	type gltfAnimation struct {
		Name     string            `json:"name,omitempty"`
		Channels []gltfAnimChannel `json:"channels"`
		Samplers []gltfAnimSampler `json:"samplers"`
		Extras   json.RawMessage   `json:"extras,omitempty"`
	}
	type gltfRoot struct {
		Asset          gltfAsset          `json:"asset"`
		ExtensionsUsed []string           `json:"extensionsUsed,omitempty"`
		Scene          int                `json:"scene"`
		Scenes         []gltfScene        `json:"scenes"`
		Nodes          []gltfNode         `json:"nodes,omitempty"`
		Cameras        []exportGLTFCamera `json:"cameras,omitempty"`
		Meshes         []gltfMesh         `json:"meshes,omitempty"`
		Materials      []gltfMaterial     `json:"materials,omitempty"`
		Animations     []gltfAnimation    `json:"animations,omitempty"`
		Accessors      []glb.Accessor     `json:"accessors,omitempty"`
		BufferViews    []glb.BufferView   `json:"bufferViews,omitempty"`
		Buffers        []glb.Buffer       `json:"buffers,omitempty"`
	}

	type cachedGeom struct {
		attrs   map[string]int
		indices int
	}

	var bb glb.BufferBuilder
	var nodes []gltfNode
	var cameras []exportGLTFCamera
	var meshes []gltfMesh
	var materials []gltfMaterial
	var animations []gltfAnimation
	var sceneRoots []int

	extensionsUsed := make(map[string]bool)
	geomCache := make(map[uint32]cachedGeom)
	matCache := make(map[uint32]int)
	meshCache := make(map[string]int)

	// Build deterministic reverse indices from Built.
	nodeToObjectID := make(map[*scene3d.Node]string, len(b.Objects))
	objIDs := make([]string, 0, len(b.Objects))
	for id := range b.Objects {
		objIDs = append(objIDs, id)
	}
	slices.Sort(objIDs)
	for _, id := range objIDs {
		if n := b.Objects[id]; n != nil {
			if _, exists := nodeToObjectID[n]; !exists {
				nodeToObjectID[n] = id
			}
		}
	}

	nodeToDrawable := make(map[*scene3d.Node]*Drawable, len(b.Drawables))
	for _, d := range b.Drawables {
		if d != nil && d.Node != nil {
			if _, exists := nodeToDrawable[d.Node]; !exists {
				nodeToDrawable[d.Node] = d
			}
		}
	}

	nodeToCamera := make(map[*scene3d.Node]*Camera, len(b.Cameras))
	for _, cam := range b.Cameras {
		if cam != nil && cam.Node != nil {
			if _, exists := nodeToCamera[cam.Node]; !exists {
				nodeToCamera[cam.Node] = cam
			}
		}
	}

	getMaterial := func(part Part) (int, error) {
		if idx, ok := matCache[part.MaterialID]; ok {
			return idx, nil
		}
		m := part.Material
		if err := encodeFiniteVec4("baseColor", m.BaseColor); err != nil {
			return 0, err
		}
		if err := encodeFiniteFloat32("metallic", m.Metallic); err != nil {
			return 0, err
		}
		if err := encodeFiniteFloat32("roughness", m.Roughness); err != nil {
			return 0, err
		}
		if err := encodeFiniteVec3("emissive", m.Emissive); err != nil {
			return 0, err
		}
		if err := encodeFiniteFloat32("alphaCutoff", m.AlphaCutoff); err != nil {
			return 0, err
		}

		gm := gltfMaterial{
			Name: fmt.Sprintf("mat_%d", part.MaterialID),
			PBRMetallicRoughness: gltfPBR{
				BaseColorFactor: [4]float32{
					clamp01(m.BaseColor.X),
					clamp01(m.BaseColor.Y),
					clamp01(m.BaseColor.Z),
					clamp01(m.BaseColor.W),
				},
				MetallicFactor:  clamp01(m.Metallic),
				RoughnessFactor: clamp01(m.Roughness),
			},
			DoubleSided: m.DoubleSided,
		}

		emR := max(canonFloat32(m.Emissive.X), 0)
		emG := max(canonFloat32(m.Emissive.Y), 0)
		emB := max(canonFloat32(m.Emissive.Z), 0)
		if emR > 0 || emG > 0 || emB > 0 {
			peak := max(emR, max(emG, emB))
			if peak > 1 {
				gm.EmissiveFactor = &[3]float32{
					canonFloat32(emR / peak),
					canonFloat32(emG / peak),
					canonFloat32(emB / peak),
				}
				gm.Extensions = &gltfMaterialExtensions{
					EmissiveStrength: &gltfEmissiveStrength{
						EmissiveStrength: canonFloat32(peak),
					},
				}
				extensionsUsed["KHR_materials_emissive_strength"] = true
			} else {
				gm.EmissiveFactor = &[3]float32{emR, emG, emB}
			}
		}

		switch m.AlphaMode {
		case render3d.AlphaMask:
			gm.AlphaMode = "MASK"
			cutoff := m.AlphaCutoff
			if cutoff <= 0 {
				cutoff = 0.5
			}
			cutoff = clamp01(cutoff)
			gm.AlphaCutoff = &cutoff
		case render3d.AlphaBlend:
			gm.AlphaMode = "BLEND"
		}

		idx := len(materials)
		materials = append(materials, gm)
		matCache[part.MaterialID] = idx
		return idx, nil
	}

	getGeometry := func(part Part) (cachedGeom, error) {
		if cg, ok := geomCache[part.MeshID]; ok {
			return cg, nil
		}
		mesh := part.Mesh
		if len(mesh.Positions) == 0 {
			return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d has no positions", part.MeshID)
		}
		if len(mesh.Indices) == 0 || len(mesh.Indices)%3 != 0 {
			return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d has invalid triangle index count %d", part.MeshID, len(mesh.Indices))
		}
		for i, p := range mesh.Positions {
			if err := encodeFiniteVec3("position", p); err != nil {
				return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d vertex %d: %w", part.MeshID, i, err)
			}
		}
		for i, idx := range mesh.Indices {
			if int(idx) >= len(mesh.Positions) {
				return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d index %d (%d) out of bounds (%d vertices)", part.MeshID, i, idx, len(mesh.Positions))
			}
		}

		posAcc := bb.AddVec3(mesh.Positions, glb.TargetArrayBuffer, true)
		attrs := map[string]int{"POSITION": posAcc}

		if len(mesh.Normals) == len(mesh.Positions) {
			normals := make([]math3d.Vec3, len(mesh.Normals))
			for i, n := range mesh.Normals {
				if err := encodeFiniteVec3("normal", n); err != nil {
					return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d normal %d: %w", part.MeshID, i, err)
				}
				normals[i] = normalizeExportVec3(n, math3d.Vec3{Y: 1})
			}
			attrs["NORMAL"] = bb.AddVec3(normals, glb.TargetArrayBuffer, false)
		}
		if len(mesh.UVs) == len(mesh.Positions) {
			for i, uv := range mesh.UVs {
				if err := encodeFiniteVec2("uv", uv); err != nil {
					return cachedGeom{}, fmt.Errorf("scenemodel: mesh %d uv %d: %w", part.MeshID, i, err)
				}
			}
			attrs["TEXCOORD_0"] = bb.AddVec2(mesh.UVs, glb.TargetArrayBuffer)
		}
		idxAcc := bb.AddIndicesUint32(mesh.Indices)

		cg := cachedGeom{attrs: attrs, indices: idxAcc}
		geomCache[part.MeshID] = cg
		return cg, nil
	}

	getMesh := func(name string, parts []Part) (int, error) {
		var sig strings.Builder
		prims := make([]gltfPrimitive, 0, len(parts))
		for _, part := range parts {
			if len(part.Mesh.Positions) == 0 && len(part.Mesh.Indices) == 0 {
				continue
			}
			cg, err := getGeometry(part)
			if err != nil {
				return -1, err
			}
			matIdx, err := getMaterial(part)
			if err != nil {
				return -1, err
			}
			if sig.Len() > 0 {
				sig.WriteByte(';')
			}
			sig.WriteString(strconv.FormatUint(uint64(part.MeshID), 10))
			sig.WriteByte(':')
			sig.WriteString(strconv.Itoa(matIdx))
			prims = append(prims, gltfPrimitive{
				Attributes: cg.attrs,
				Indices:    cg.indices,
				Material:   matIdx,
				Mode:       glb.ModeTriangles,
			})
		}
		if len(prims) == 0 {
			return -1, nil
		}
		key := sig.String()
		if idx, ok := meshCache[key]; ok {
			return idx, nil
		}
		idx := len(meshes)
		meshes = append(meshes, gltfMesh{
			Name:       name,
			Primitives: prims,
		})
		meshCache[key] = idx
		return idx, nil
	}

	addSceneCamera := func(cam *Camera, fallbackName string) (int, error) {
		gc, err := sceneCameraToGLTF(cam, fallbackName)
		if err != nil {
			return 0, err
		}
		idx := len(cameras)
		cameras = append(cameras, gc)
		return idx, nil
	}

	addProjectionCamera := func(name string, proj scene3d.Projection) (int, error) {
		gc, err := projectionCameraToGLTF(name, proj)
		if err != nil {
			return 0, err
		}
		idx := len(cameras)
		cameras = append(cameras, gc)
		return idx, nil
	}

	nodeIndex := make(map[*scene3d.Node]int)
	nameToNodeIdx := make(map[string]int)
	visited := make(map[*scene3d.Node]bool)

	var visitNode func(n *scene3d.Node, isLayer bool, layerName, enclosingObjID string) (int, error)
	visitNode = func(n *scene3d.Node, isLayer bool, layerName, enclosingObjID string) (int, error) {
		if n == nil {
			return -1, nil
		}
		if visited[n] {
			return -1, fmt.Errorf("scenemodel: cycle detected in scene3d node tree at %q", n.Name)
		}
		visited[n] = true

		idx := len(nodes)
		var gltfName string
		childObjID := enclosingObjID
		if objID, ok := nodeToObjectID[n]; ok {
			gltfName = objID
			childObjID = objID
		} else if isLayer {
			gltfName = layerName
			childObjID = ""
		} else {
			ownerID := enclosingObjID
			if ownerID == "" {
				if d := nodeToDrawable[n]; d != nil {
					ownerID = d.Object
				}
			}
			if ownerID != "" {
				if n.Name != "" {
					gltfName = ownerID + "/" + n.Name
				} else {
					gltfName = fmt.Sprintf("%s/node_%d", ownerID, idx)
				}
			} else {
				gltfName = n.Name
			}
			childObjID = ownerID
		}

		tr := n.Local
		if err := encodeFiniteTransform(gltfName, tr); err != nil {
			return -1, err
		}
		tArr, rArr, sArr := encodeNodeTRS(tr)

		gn := gltfNode{
			Name:        gltfName,
			Translation: tArr,
			Rotation:    rArr,
			Scale:       sArr,
		}

		if cam := nodeToCamera[n]; cam != nil {
			camIdx, err := addSceneCamera(cam, gltfName)
			if err != nil {
				return -1, fmt.Errorf("scenemodel: node %q: %w", gltfName, err)
			}
			gn.Camera = &camIdx
		}

		if d := nodeToDrawable[n]; d != nil && len(d.Parts) > 0 {
			meshIdx, err := getMesh(gltfName, d.Parts)
			if err != nil {
				return -1, fmt.Errorf("scenemodel: node %q: %w", gltfName, err)
			}
			if meshIdx >= 0 {
				gn.Mesh = &meshIdx
			}
		}

		nodes = append(nodes, gn)
		nodeIndex[n] = idx
		if gltfName != "" {
			if _, exists := nameToNodeIdx[gltfName]; !exists {
				nameToNodeIdx[gltfName] = idx
			}
		}

		children := n.Children()
		if len(children) > 0 {
			childIndices := make([]int, 0, len(children))
			for _, ch := range children {
				if ch == nil {
					continue
				}
				ci, err := visitNode(ch, false, "", childObjID)
				if err != nil {
					return -1, err
				}
				if ci >= 0 {
					childIndices = append(childIndices, ci)
				}
			}
			if len(childIndices) > 0 {
				nodes[idx].Children = childIndices
			}
		}
		return idx, nil
	}

	// Traverse layers in deterministic document order.
	orderedLayers := orderedBuiltLayers(b)
	for _, lr := range orderedLayers {
		rootIdx, err := visitNode(lr.node, true, lr.name, "")
		if err != nil {
			return nil, err
		}
		if rootIdx >= 0 {
			sceneRoots = append(sceneRoots, rootIdx)
		}
	}

	// Embed optional sampled animations (and any synthetic camera nodes they carry).
	extraNodeIndex := make(map[string]int)
	for ai, anim := range opts.Animations {
		if anim.CameraNode != nil {
			cn := anim.CameraNode
			camName := cn.Name
			if camName == "" {
				camName = "cutscene_camera"
			}
			if err := encodeFiniteVec3("cutscene camera translation", cn.Translation); err != nil {
				return nil, fmt.Errorf("scenemodel: animation %d: %w", ai, err)
			}
			if err := encodeFiniteQuat("cutscene camera rotation", cn.Rotation); err != nil {
				return nil, fmt.Errorf("scenemodel: animation %d: %w", ai, err)
			}
			if _, exists := extraNodeIndex[camName]; !exists {
				camIdx, err := addProjectionCamera(camName, cn.Projection)
				if err != nil {
					return nil, fmt.Errorf("scenemodel: animation %d camera %q: %w", ai, camName, err)
				}
				tArr, rArr, _ := encodeNodeTRS(math3d.Transform{
					Pos:   cn.Translation,
					Rot:   cn.Rotation,
					Scale: math3d.Vec3One(),
				})
				idx := len(nodes)
				nodes = append(nodes, gltfNode{
					Name:        camName,
					Translation: tArr,
					Rotation:    rArr,
					Camera:      &camIdx,
				})
				sceneRoots = append(sceneRoots, idx)
				extraNodeIndex[camName] = idx
			}
		}

		extras, err := glbAnimationExtras(ai, &anim)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(anim.Channels, func(ch GLBChannel) bool { return ch.Path != GLBPathWeights }) {
			continue
		}
		if err := validateGLBAnimationTimes(ai, &anim); err != nil {
			return nil, err
		}

		inAcc := bb.AddScalars(anim.Times, 0, true)
		var gChannels []gltfAnimChannel
		var gSamplers []gltfAnimSampler

		type chanKey struct {
			node int
			path GLBPath
		}
		seenTargets := make(map[chanKey]bool, len(anim.Channels))

		for ci, ch := range anim.Channels {
			if ch.Path == GLBPathWeights {
				// EncodeGLB writes no morph targets, so a weights channel has nothing to animate.
				continue
			}
			targetIdx := -1
			if ch.Node != nil {
				idx, ok := nodeIndex[ch.Node]
				if !ok {
					return nil, fmt.Errorf("scenemodel: animation %d (%q) channel %d targets a node not in Built", ai, anim.Name, ci)
				}
				targetIdx = idx
			} else if ch.NodeName != "" {
				if idx, ok := extraNodeIndex[ch.NodeName]; ok {
					targetIdx = idx
				} else if idx, ok := nameToNodeIdx[ch.NodeName]; ok {
					targetIdx = idx
				} else {
					return nil, fmt.Errorf("scenemodel: animation %d (%q) channel %d targets unknown node %q", ai, anim.Name, ci, ch.NodeName)
				}
			} else {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) channel %d has no target node", ai, anim.Name, ci)
			}

			ck := chanKey{node: targetIdx, path: ch.Path}
			if seenTargets[ck] {
				return nil, fmt.Errorf("scenemodel: animation %d (%q) has duplicate channel for node %d path %q", ai, anim.Name, targetIdx, ch.Path)
			}
			seenTargets[ck] = true

			if err := validateGLBChannel(ai, &anim, ci, &ch); err != nil {
				return nil, err
			}
			var outAcc int
			switch ch.Path {
			case GLBPathTranslation:
				outAcc = bb.AddVec3(ch.Translations, 0, false)
			case GLBPathRotation:
				normed := make([]math3d.Quat, len(ch.Rotations))
				for k, q := range ch.Rotations {
					normed[k] = unitQuatPreserveSign(q)
				}
				outAcc = bb.AddQuats(normed, 0)
			case GLBPathScale:
				outAcc = bb.AddVec3(ch.Scales, 0, false)
			}

			samplerIdx := len(gSamplers)
			gSamplers = append(gSamplers, gltfAnimSampler{
				Input:         inAcc,
				Interpolation: "LINEAR",
				Output:        outAcc,
			})
			gChannels = append(gChannels, gltfAnimChannel{
				Sampler: samplerIdx,
				Target: gltfAnimTarget{
					Node: targetIdx,
					Path: string(ch.Path),
				},
			})
		}

		animations = append(animations, gltfAnimation{
			Name:     anim.Name,
			Channels: gChannels,
			Samplers: gSamplers,
			Extras:   extras,
		})
	}

	generator := opts.Generator
	if generator == "" {
		generator = defaultGLBGenerator
	}

	var extList []string
	if len(extensionsUsed) > 0 {
		extList = make([]string, 0, len(extensionsUsed))
		for ext := range extensionsUsed {
			extList = append(extList, ext)
		}
		slices.Sort(extList)
	}

	binBytes := bb.Bytes()
	root := gltfRoot{
		Asset: gltfAsset{
			Version:   "2.0",
			Generator: generator,
		},
		ExtensionsUsed: extList,
		Scene:          0,
		Scenes:         []gltfScene{{Nodes: sceneRoots}},
		Nodes:          nodes,
		Cameras:        cameras,
		Meshes:         meshes,
		Materials:      materials,
		Animations:     animations,
		Accessors:      bb.Accessors(),
		BufferViews:    bb.BufferViews(),
		Buffers:        bb.Buffers(),
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: encode GLB JSON: %w", err)
	}
	out, err := glb.Encode(jsonBytes, binBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: %w", err)
	}
	if opts.Meshopt != nil {
		if out, err = gltf.CompressGLB(out, *opts.Meshopt); err != nil {
			return nil, fmt.Errorf("scenemodel: %w", err)
		}
	}
	return out, nil
}

type builtLayerEntry struct {
	name string
	node *scene3d.Node
}

// orderedBuiltLayers returns b.Layers in document order (recovered from the shared parent's
// Children slice) with lexicographic fallback for detached layers.
func orderedBuiltLayers(b *Built) []builtLayerEntry {
	if len(b.Layers) == 0 {
		return nil
	}
	nodeToName := make(map[*scene3d.Node]string, len(b.Layers))
	names := make([]string, 0, len(b.Layers))
	for name := range b.Layers {
		names = append(names, name)
	}
	slices.Sort(names)

	var parent *scene3d.Node
	for _, name := range names {
		n := b.Layers[name]
		if n == nil {
			continue
		}
		if _, exists := nodeToName[n]; !exists {
			nodeToName[n] = name
		}
		if parent == nil && n.Parent() != nil {
			parent = n.Parent()
		}
	}

	added := make(map[*scene3d.Node]bool, len(b.Layers))
	out := make([]builtLayerEntry, 0, len(b.Layers))
	if parent != nil {
		for _, ch := range parent.Children() {
			if name, ok := nodeToName[ch]; ok && !added[ch] {
				out = append(out, builtLayerEntry{name: name, node: ch})
				added[ch] = true
			}
		}
	}
	for _, name := range names {
		n := b.Layers[name]
		if n != nil && !added[n] {
			out = append(out, builtLayerEntry{name: name, node: n})
			added[n] = true
		}
	}
	return out
}

func encodeNodeTRS(tr math3d.Transform) (tArr *[3]float32, rArr *[4]float32, sArr *[3]float32) {
	pos := [3]float32{canonFloat32(tr.Pos.X), canonFloat32(tr.Pos.Y), canonFloat32(tr.Pos.Z)}
	if pos != ([3]float32{0, 0, 0}) {
		tArr = &pos
	}
	q := unitQuatPreserveSign(tr.Rot)
	rot := [4]float32{canonFloat32(q.X), canonFloat32(q.Y), canonFloat32(q.Z), canonFloat32(q.W)}
	if rot != ([4]float32{0, 0, 0, 1}) {
		rArr = &rot
	}
	scale := [3]float32{canonFloat32(tr.Scale.X), canonFloat32(tr.Scale.Y), canonFloat32(tr.Scale.Z)}
	if scale != ([3]float32{1, 1, 1}) {
		sArr = &scale
	}
	return tArr, rArr, sArr
}

func unitQuatPreserveSign(q math3d.Quat) math3d.Quat {
	lenSq := q.LenSq()
	if lenSq < 1e-12 {
		return math3d.QuatIdentity()
	}
	inv := float32(1.0 / math.Sqrt(float64(lenSq)))
	return math3d.Quat{
		X: canonFloat32(q.X * inv),
		Y: canonFloat32(q.Y * inv),
		Z: canonFloat32(q.Z * inv),
		W: canonFloat32(q.W * inv),
	}
}

func canonFloat32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func clamp01(v float32) float32 {
	v = canonFloat32(v)
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func encodeFiniteFloat32(label string, v float32) error {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return fmt.Errorf("%s is not finite (%v)", label, v)
	}
	return nil
}

func encodeFiniteVec2(label string, v math3d.Vec2) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", v.X),
		encodeFiniteFloat32(label+".y", v.Y),
	)
}

func encodeFiniteVec3(label string, v math3d.Vec3) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", v.X),
		encodeFiniteFloat32(label+".y", v.Y),
		encodeFiniteFloat32(label+".z", v.Z),
	)
}

func encodeFiniteVec4(label string, v math3d.Vec4) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", v.X),
		encodeFiniteFloat32(label+".y", v.Y),
		encodeFiniteFloat32(label+".z", v.Z),
		encodeFiniteFloat32(label+".w", v.W),
	)
}

func encodeFiniteQuat(label string, q math3d.Quat) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", q.X),
		encodeFiniteFloat32(label+".y", q.Y),
		encodeFiniteFloat32(label+".z", q.Z),
		encodeFiniteFloat32(label+".w", q.W),
	)
}

func encodeFiniteTransform(name string, tr math3d.Transform) error {
	if err := cmp.Or(
		encodeFiniteVec3("translation", tr.Pos),
		encodeFiniteQuat("rotation", tr.Rot),
		encodeFiniteVec3("scale", tr.Scale),
	); err != nil {
		return fmt.Errorf("scenemodel: node %q: %w", name, err)
	}
	return nil
}

type exportGLTFPerspective struct {
	AspectRatio float32 `json:"aspectRatio,omitempty"`
	YFOV        float32 `json:"yfov"`
	ZFar        float32 `json:"zfar,omitempty"`
	ZNear       float32 `json:"znear"`
}

type exportGLTFOrthographic struct {
	XMag  float32 `json:"xmag"`
	YMag  float32 `json:"ymag"`
	ZFar  float32 `json:"zfar"`
	ZNear float32 `json:"znear"`
}

type exportGLTFCamera struct {
	Name         string                  `json:"name,omitempty"`
	Type         string                  `json:"type"`
	Perspective  *exportGLTFPerspective  `json:"perspective,omitempty"`
	Orthographic *exportGLTFOrthographic `json:"orthographic,omitempty"`
}

// sceneCameraToGLTF converts a scene camera object into a glTF camera named after its object, or fallbackName when it has none: an orthographic camera with half its orthoHeight as xmag and ymag, or a perspective camera with its field of view, defaulting a non-positive size or field of view and a far plane not past the near plane.
func sceneCameraToGLTF(cam *Camera, fallbackName string) (exportGLTFCamera, error) {
	name := cam.Object
	if name == "" {
		name = fallbackName
	}
	near := cam.Doc.EffectiveNear()
	far := cam.Doc.EffectiveFar()
	if err := encodeFiniteFloat32("camera near", near); err != nil {
		return exportGLTFCamera{}, err
	}
	if err := encodeFiniteFloat32("camera far", far); err != nil {
		return exportGLTFCamera{}, err
	}
	gc := exportGLTFCamera{Name: name}
	if cam.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
		orthoH := cam.Doc.EffectiveOrthoHeight()
		if err := encodeFiniteFloat32("camera orthoHeight", orthoH); err != nil {
			return exportGLTFCamera{}, err
		}
		halfH := orthoH * 0.5
		if halfH <= 0 {
			halfH = 1
		}
		if near < 0 {
			near = 0
		}
		if far <= near {
			far = near + 1000
		}
		gc.Type = "orthographic"
		gc.Orthographic = &exportGLTFOrthographic{
			XMag:  canonFloat32(halfH),
			YMag:  canonFloat32(halfH),
			ZNear: canonFloat32(near),
			ZFar:  canonFloat32(far),
		}
		return gc, nil
	}
	fov := math3d.DegToRad(cam.Doc.EffectiveFOV())
	if err := encodeFiniteFloat32("camera fov", fov); err != nil {
		return exportGLTFCamera{}, err
	}
	if fov <= 0 {
		fov = math3d.DegToRad(60)
	}
	if near <= 0 {
		near = 0.1
	}
	if far <= near {
		far = near + 1000
	}
	gc.Type = "perspective"
	gc.Perspective = &exportGLTFPerspective{
		YFOV:  canonFloat32(fov),
		ZNear: canonFloat32(near),
		ZFar:  canonFloat32(far),
	}
	return gc, nil
}

// projectionCameraToGLTF converts proj, such as a GLBCameraNode's projection, into a glTF camera named name, defaulting unset sizes, aspect, field of view and clip planes.
func projectionCameraToGLTF(name string, proj scene3d.Projection) (exportGLTFCamera, error) {
	gc := exportGLTFCamera{Name: name}
	aspect := proj.Aspect
	if err := encodeFiniteFloat32("camera aspect", aspect); err != nil {
		return exportGLTFCamera{}, err
	}
	near := proj.Near
	far := proj.Far
	if err := encodeFiniteFloat32("camera near", near); err != nil {
		return exportGLTFCamera{}, err
	}
	if err := encodeFiniteFloat32("camera far", far); err != nil {
		return exportGLTFCamera{}, err
	}
	if proj.Kind == scene3d.ProjectionOrthographic {
		orthoH := proj.OrthoHeight
		if err := encodeFiniteFloat32("camera orthoHeight", orthoH); err != nil {
			return exportGLTFCamera{}, err
		}
		if orthoH <= 0 {
			orthoH = 2
		}
		if aspect <= 0 {
			aspect = 1
		}
		if near == 0 && far == 0 {
			near, far = 0.1, 1000
		} else {
			if near < 0 {
				near = 0
			}
			if far <= near {
				far = near + 1000
			}
		}
		halfH := orthoH * 0.5
		gc.Type = "orthographic"
		gc.Orthographic = &exportGLTFOrthographic{
			XMag:  canonFloat32(halfH * aspect),
			YMag:  canonFloat32(halfH),
			ZNear: canonFloat32(near),
			ZFar:  canonFloat32(far),
		}
		return gc, nil
	}
	fovY := proj.FOVY
	if err := encodeFiniteFloat32("camera fovY", fovY); err != nil {
		return exportGLTFCamera{}, err
	}
	if fovY <= 0 {
		fovY = math3d.DegToRad(60)
	}
	if near <= 0 {
		near = 0.1
	}
	if far <= near {
		far = near + 1000
	}
	gc.Type = "perspective"
	p := &exportGLTFPerspective{
		YFOV:  canonFloat32(fovY),
		ZNear: canonFloat32(near),
		ZFar:  canonFloat32(far),
	}
	if aspect > 0 {
		p.AspectRatio = canonFloat32(aspect)
	}
	gc.Perspective = p
	return gc, nil
}

// glbAnimationExtras returns the extras of animation ai, its Events sorted by time as "nsgo_events", or nil when it has no events; an event with a non-finite or negative time or an empty name is an error.
func glbAnimationExtras(ai int, anim *GLBAnimation) (json.RawMessage, error) {
	if len(anim.Events) == 0 {
		return nil, nil
	}
	events := slices.Clone(anim.Events)
	for i, ev := range events {
		if err := encodeFiniteFloat32("event time", ev.Time); err != nil {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q): %w", ai, anim.Name, i, ev.Name, err)
		}
		if ev.Time < 0 {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q) time %g must be non-negative", ai, anim.Name, i, ev.Name, ev.Time)
		}
		if ev.Name == "" {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d has no name", ai, anim.Name, i)
		}
	}
	anim3d.SortClipEvents(events)
	data, err := json.Marshal(struct {
		Events []anim3d.ClipEvent `json:"nsgo_events"`
	}{events})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: animation %d (%q) events: %w", ai, anim.Name, err)
	}
	return data, nil
}

// validateGLBAnimationTimes checks that animation ai has sample times and that they are finite, non-negative and strictly increasing.
func validateGLBAnimationTimes(ai int, anim *GLBAnimation) error {
	if len(anim.Times) == 0 {
		return fmt.Errorf("scenemodel: animation %d (%q) has channels but no sample times", ai, anim.Name)
	}
	for k, ts := range anim.Times {
		if err := encodeFiniteFloat32("animation time", ts); err != nil {
			return fmt.Errorf("scenemodel: animation %d (%q) time %d: %w", ai, anim.Name, k, err)
		}
		if ts < 0 {
			return fmt.Errorf("scenemodel: animation %d (%q) time %d (%g) must be non-negative", ai, anim.Name, k, ts)
		}
		if k > 0 && ts <= anim.Times[k-1] {
			return fmt.Errorf("scenemodel: animation %d (%q) times must be strictly increasing at index %d (%g <= %g)", ai, anim.Name, k, ts, anim.Times[k-1])
		}
	}
	return nil
}

// validateGLBChannel checks that channel ci of animation ai has a supported path and one finite sample per time on that path, and no zero-length rotation.
func validateGLBChannel(ai int, anim *GLBAnimation, ci int, ch *GLBChannel) error {
	switch ch.Path {
	case GLBPathTranslation:
		if len(ch.Translations) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d translation count %d != %d times", ai, anim.Name, ci, len(ch.Translations), len(anim.Times))
		}
		for k, v := range ch.Translations {
			if err := encodeFiniteVec3("translation", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathRotation:
		if len(ch.Rotations) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d rotation count %d != %d times", ai, anim.Name, ci, len(ch.Rotations), len(anim.Times))
		}
		for k, q := range ch.Rotations {
			if err := encodeFiniteQuat("rotation", q); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
			if q.LenSq() < 1e-12 {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: zero-length rotation quaternion", ai, anim.Name, ci, k)
			}
		}
	case GLBPathScale:
		if len(ch.Scales) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d scale count %d != %d times", ai, anim.Name, ci, len(ch.Scales), len(anim.Times))
		}
		for k, v := range ch.Scales {
			if err := encodeFiniteVec3("scale", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathWeights:
		if len(ch.Weights) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d weights count %d != %d times", ai, anim.Name, ci, len(ch.Weights), len(anim.Times))
		}
		for k, ws := range ch.Weights {
			if len(ws) == 0 || len(ws) != len(ch.Weights[0]) {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d has %d weights, want the same non-zero count at every key", ai, anim.Name, ci, k, len(ws))
			}
			for wi, w := range ws {
				if err := encodeFiniteFloat32("weight", w); err != nil {
					return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d weight %d: %w", ai, anim.Name, ci, k, wi, err)
				}
			}
		}
	default:
		return fmt.Errorf("scenemodel: animation %d (%q) channel %d has unsupported path %q", ai, anim.Name, ci, ch.Path)
	}
	return nil
}
