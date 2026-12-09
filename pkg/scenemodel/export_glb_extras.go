package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
)

// This file holds the parts of ExportGLB that #3693 added: cameras (ExportOptions.Cameras), sampled animation clips (ExportOptions.Animations), KHR_materials_unlit, KHR_materials_transmission, and the metallic-roughness image composed from a standalone RoughnessTexture.

type exportGLTFAnimTarget struct {
	Node int    `json:"node"`
	Path string `json:"path"`
}

type exportGLTFAnimChannel struct {
	Sampler int                  `json:"sampler"`
	Target  exportGLTFAnimTarget `json:"target"`
}

type exportGLTFAnimSampler struct {
	Input         int    `json:"input"`
	Interpolation string `json:"interpolation"`
	Output        int    `json:"output"`
}

type exportGLTFAnimation struct {
	Name     string                  `json:"name,omitempty"`
	Channels []exportGLTFAnimChannel `json:"channels"`
	Samplers []exportGLTFAnimSampler `json:"samplers"`
}

type exportGLTFTransmission struct {
	TransmissionFactor  float32                `json:"transmissionFactor,omitempty"`
	TransmissionTexture *exportGLTFTextureInfo `json:"transmissionTexture,omitempty"`
}

// prepareExtras checks the options and marks the camera and animated nodes, with their ancestors, as nodes to export.
func (e *glbExporter) prepareExtras() error {
	if len(e.opts.Animations) > 0 && e.opts.Flatten {
		return errors.New("scenemodel: ExportOptions.Animations cannot be combined with Flatten, which bakes the node hierarchy the channels animate")
	}
	if e.opts.Cameras {
		for _, c := range e.built.Cameras {
			if c == nil || c.Node == nil || !e.nodeIncluded(c.Node) {
				continue
			}
			if _, dup := e.cameraByNode[c.Node]; !dup {
				e.cameraByNode[c.Node] = c
			}
			e.requireWithAncestors(c.Node)
		}
	}
	for ai, anim := range e.opts.Animations {
		for ci, ch := range anim.Channels {
			n := ch.Node
			if n == nil && ch.NodeName != "" && (anim.CameraNode == nil || ch.NodeName != glbCameraNodeName(anim.CameraNode)) {
				n = e.built.Objects[ch.NodeName]
			}
			if n == nil {
				continue
			}
			if !e.nodeIncluded(n) {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d targets node %q, which is hidden or disabled; set IncludeHidden to export it", ai, anim.Name, ci, n.Name)
			}
			e.requireWithAncestors(n)
		}
	}
	return nil
}

func (e *glbExporter) requireWithAncestors(n *scene3d.Node) {
	for ; n != nil; n = n.Parent() {
		e.requiredExtra[n] = true
	}
}

// attachCamera puts n's scene camera on gn when ExportOptions.Cameras is set.
func (e *glbExporter) attachCamera(n *scene3d.Node, gn *exportGLTFNode) error {
	cam := e.cameraByNode[n]
	if cam == nil {
		return nil
	}
	gc, err := sceneGLBCamera(cam, n.Name)
	if err != nil {
		return fmt.Errorf("scenemodel: node %q: %w", n.Name, err)
	}
	idx := len(e.cameras)
	e.cameras = append(e.cameras, gc)
	gn.Camera = &idx
	return nil
}

func glbCameraNodeName(cn *GLBCameraNode) string {
	if cn.Name == "" {
		return "cutscene_camera"
	}
	return cn.Name
}

// exportAnimations writes ExportOptions.Animations after every node is exported: each clip's synthetic camera node as an extra scene root, then one LINEAR sampler per channel sharing the clip's time accessor.
func (e *glbExporter) exportAnimations() error {
	extraNode := make(map[string]int)
	nameIndex := make(map[string]int, len(e.nodes))
	for i, n := range e.nodes {
		if _, dup := nameIndex[n.Name]; n.Name != "" && !dup {
			nameIndex[n.Name] = i
		}
	}
	for ai, anim := range e.opts.Animations {
		if cn := anim.CameraNode; cn != nil {
			name := glbCameraNodeName(cn)
			if _, done := extraNode[name]; !done {
				if err := encodeFiniteVec3("cutscene camera translation", cn.Translation); err != nil {
					return fmt.Errorf("scenemodel: animation %d: %w", ai, err)
				}
				if err := encodeFiniteQuat("cutscene camera rotation", cn.Rotation); err != nil {
					return fmt.Errorf("scenemodel: animation %d: %w", ai, err)
				}
				gc, err := projectionGLBCamera(name, cn.Projection)
				if err != nil {
					return fmt.Errorf("scenemodel: animation %d camera %q: %w", ai, name, err)
				}
				gn, err := makeGLTFNode(name, math3d.Transform{Pos: cn.Translation, Rot: cn.Rotation, Scale: math3d.Vec3One()})
				if err != nil {
					return err
				}
				camIdx := len(e.cameras)
				e.cameras = append(e.cameras, gc)
				gn.Camera = &camIdx
				idx := len(e.nodes)
				e.nodes = append(e.nodes, gn)
				e.rootNodes = append(e.rootNodes, idx)
				extraNode[name] = idx
			}
		}
		if len(anim.Channels) == 0 {
			continue
		}
		if len(anim.Times) == 0 {
			return fmt.Errorf("scenemodel: animation %d (%q) has channels but no sample times", ai, anim.Name)
		}
		if err := validateGLBAnimationTimes(ai, anim); err != nil {
			return err
		}
		input := e.addFloatAccessor(anim.Times, 1, "SCALAR", true)
		ga := exportGLTFAnimation{Name: anim.Name}
		type target struct {
			node int
			path GLBPath
		}
		seen := make(map[target]bool, len(anim.Channels))
		for ci, ch := range anim.Channels {
			idx, err := e.animationTarget(ai, anim, ci, ch, extraNode, nameIndex)
			if err != nil {
				return err
			}
			if seen[target{idx, ch.Path}] {
				return fmt.Errorf("scenemodel: animation %d (%q) has duplicate channel for node %d path %q", ai, anim.Name, idx, ch.Path)
			}
			seen[target{idx, ch.Path}] = true
			vec3s, quats, err := glbChannelSamples(ai, anim, ci, ch)
			if err != nil {
				return err
			}
			var output int
			if ch.Path == GLBPathRotation {
				flat := make([]float32, 0, 4*len(quats))
				for _, q := range quats {
					flat = append(flat, q.X, q.Y, q.Z, q.W)
				}
				output = e.addFloatAccessor(flat, 4, "VEC4", false)
			} else {
				flat := make([]float32, 0, 3*len(vec3s))
				for _, v := range vec3s {
					flat = append(flat, v.X, v.Y, v.Z)
				}
				output = e.addFloatAccessor(flat, 3, "VEC3", false)
			}
			ga.Channels = append(ga.Channels, exportGLTFAnimChannel{
				Sampler: len(ga.Samplers),
				Target:  exportGLTFAnimTarget{Node: idx, Path: string(ch.Path)},
			})
			ga.Samplers = append(ga.Samplers, exportGLTFAnimSampler{Input: input, Interpolation: "LINEAR", Output: output})
		}
		e.animations = append(e.animations, ga)
	}
	return nil
}

// animationTarget resolves channel ci's target node index: its Node, or its NodeName as the clip's synthetic camera node, an object ID, or an exported node's name.
func (e *glbExporter) animationTarget(ai int, anim GLBAnimation, ci int, ch GLBChannel, extraNode, nameIndex map[string]int) (int, error) {
	if ch.Node != nil {
		if idx, ok := e.nodeIndex[ch.Node]; ok {
			return idx, nil
		}
		return -1, fmt.Errorf("scenemodel: animation %d (%q) channel %d targets node %q, which is not in the exported scene", ai, anim.Name, ci, ch.Node.Name)
	}
	if ch.NodeName == "" {
		return -1, fmt.Errorf("scenemodel: animation %d (%q) channel %d has no target node", ai, anim.Name, ci)
	}
	if idx, ok := extraNode[ch.NodeName]; ok {
		return idx, nil
	}
	if n := e.built.Objects[ch.NodeName]; n != nil {
		if idx, ok := e.nodeIndex[n]; ok {
			return idx, nil
		}
	}
	if idx, ok := nameIndex[ch.NodeName]; ok {
		return idx, nil
	}
	return -1, fmt.Errorf("scenemodel: animation %d (%q) channel %d targets unknown node %q", ai, anim.Name, ci, ch.NodeName)
}

// addFloatAccessor writes vals as a float accessor of count len(vals)/comps elements of type typ; minMax adds per-component bounds, which glTF requires on animation inputs.
func (e *glbExporter) addFloatAccessor(vals []float32, comps int, typ string, minMax bool) int {
	buf := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(cleanFloat32(v)))
	}
	acc := exportGLTFAccessor{
		BufferView:    e.addBufferView(buf, 0),
		ComponentType: 5126, // FLOAT
		Count:         len(vals) / comps,
		Type:          typ,
	}
	if minMax && len(vals) > 0 {
		acc.Min = make([]float32, comps)
		acc.Max = make([]float32, comps)
		for c := range comps {
			acc.Min[c], acc.Max[c] = float32(math.Inf(1)), float32(math.Inf(-1))
		}
		for i, v := range vals {
			v = cleanFloat32(v)
			acc.Min[i%comps] = min(acc.Min[i%comps], v)
			acc.Max[i%comps] = max(acc.Max[i%comps], v)
		}
	}
	return e.addAccessor(acc)
}

// exportMaterialExtensions adds KHR_materials_unlit for an Unlit material and KHR_materials_transmission (factor and texture) for a transmissive one.
func (e *glbExporter) exportMaterialExtensions(gm *exportGLTFMaterial, m Material, name string, exportSlot func(*Texture, string, string) (int, bool, error), uvExt func() map[string]any) error {
	add := func(ext string, v any) {
		if gm.Extensions == nil {
			gm.Extensions = map[string]any{}
		}
		gm.Extensions[ext] = v
		e.extUsed[ext] = true
	}
	if m.Unlit {
		add("KHR_materials_unlit", struct{}{})
	}
	if !isFinite(m.Transmission) || m.Transmission < 0 || m.Transmission > 1 {
		return fmt.Errorf("material %q transmission = %v must be finite in [0, 1]", name, m.Transmission)
	}
	if m.Transmission > 0 || m.TransmissionTexture != nil {
		tr := exportGLTFTransmission{TransmissionFactor: cleanFloat32(m.Transmission)}
		texIdx, ok, err := exportSlot(m.TransmissionTexture, "transmission texture", "transmissionTexture")
		if err != nil {
			return err
		}
		if ok {
			tr.TransmissionTexture = &exportGLTFTextureInfo{Index: texIdx, Extensions: uvExt()}
		}
		if tr.TransmissionFactor > 0 || tr.TransmissionTexture != nil {
			add("KHR_materials_transmission", tr)
		}
	}
	return nil
}

// composeRoughness returns the glTF metallic-roughness texture of a standalone roughness map: its red channel in green, as Build composes a material file's roughnessMap, and 1 in blue, so metalness is the material's Metallic factor.
func (e *glbExporter) composeRoughness(src *Texture) *Texture {
	if t, ok := e.composedMR[src]; ok {
		return t
	}
	b := src.Image.Bounds()
	img := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, _, _, _ := src.Image.At(x, y).RGBA()
			img.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{R: 255, G: uint8(r >> 8), B: 255, A: 255})
		}
	}
	t := &Texture{Name: textureDetail(src, "roughnessTexture") + " metallic-roughness", Image: img, Sampler: src.Sampler, Mipmaps: src.Mipmaps}
	e.composedMR[src] = t
	return t
}
