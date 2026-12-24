package gltf_test

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// floats packs little-endian float32 values as a glTF buffer stores them.
func floats(vs ...float32) []byte {
	b := make([]byte, 0, 4*len(vs))
	for _, v := range vs {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// sceneJSON is a small glTF document: a triangle mesh on a child node, and an animation that slides the parent node along +X over one second.
func sceneJSON() []byte {
	var bin []byte
	bin = append(bin, floats(0, 0, 0, 1, 0, 0, 0, 1, 0)...) // 3 positions, offset 0
	bin = append(bin, floats(0, 1)...)                      // 2 key times, offset 36
	bin = append(bin, floats(0, 0, 0, 4, 0, 0)...)          // 2 translations, offset 44
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)
	return fmt.Appendf(nil, `{
	"asset": {"version": "2.0"},
	"scene": 0,
	"scenes": [{"nodes": [0]}],
	"nodes": [
		{"name": "cart", "translation": [10, 0, 0], "children": [1]},
		{"name": "sail", "translation": [0, 2, 0], "mesh": 0}
	],
	"meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
	"buffers": [{"byteLength": %d, "uri": %q}],
	"bufferViews": [
		{"buffer": 0, "byteOffset": 0, "byteLength": 36},
		{"buffer": 0, "byteOffset": 36, "byteLength": 8},
		{"buffer": 0, "byteOffset": 44, "byteLength": 24}
	],
	"accessors": [
		{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]},
		{"bufferView": 1, "componentType": 5126, "count": 2, "type": "SCALAR", "min": [0], "max": [1]},
		{"bufferView": 2, "componentType": 5126, "count": 2, "type": "VEC3"}
	],
	"animations": [{
		"name": "roll",
		"samplers": [{"input": 1, "output": 2}],
		"channels": [{"sampler": 0, "target": {"node": 0, "path": "translation"}}]
	}]
}`, len(bin), uri)
}

// Load parses a .gltf or .glb document and decodes its meshes' vertex data.
func ExampleLoad() {
	doc, err := gltf.Load(sceneJSON(), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	prim := doc.Meshes[0].Primitives[0]
	fmt.Println(doc.Nodes[1].Name, len(prim.Positions), prim.Positions[1])
	fmt.Println(prim.Bounds.Min, prim.Bounds.Max)
	// Output:
	// sail 3 {1 0 0}
	// {0 0 0} {1 1 0}
}

// ComputeWorldMatrices composes each node's transform with its parents', so a child placed relative to its parent gets its place in the scene.
func ExampleDocument_ComputeWorldMatrices() {
	doc, err := gltf.Load(sceneJSON(), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		fmt.Println(err)
		return
	}
	m := doc.Nodes[1].WorldMatrix
	fmt.Println(m[12], m[13], m[14])
	// Output:
	// 10 2 0
}

// An Animation samples its channels at a time, and Apply writes the sampled values into the document's nodes.
func ExampleAnimation() {
	doc, err := gltf.Load(sceneJSON(), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	anim := &doc.Animations[0]
	for _, s := range anim.Sample(0.25) {
		fmt.Println(s.Node, s.Path, s.Translation)
	}
	anim.Apply(doc, 0.5)
	fmt.Println(doc.Nodes[0].Translation)
	// Output:
	// 0 translation {1 0 0}
	// {2 0 0}
}

// A KHR_animation_pointer channel animates a property other than a node's transform, here a material's emissive color; SamplePointers evaluates it and Apply writes it into the material.
func ExampleAnimation_SamplePointers() {
	var bin []byte
	bin = append(bin, floats(0, 1)...)               // 2 key times, offset 0
	bin = append(bin, floats(0, 0, 0, 1, 0.5, 0)...) // 2 emissive colors, offset 8
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin)
	doc, err := gltf.Load(fmt.Appendf(nil, `{
	"asset": {"version": "2.0"},
	"extensionsUsed": ["KHR_animation_pointer"],
	"materials": [{"name": "lamp"}],
	"buffers": [{"byteLength": %d, "uri": %q}],
	"bufferViews": [
		{"buffer": 0, "byteOffset": 0, "byteLength": 8},
		{"buffer": 0, "byteOffset": 8, "byteLength": 24}
	],
	"accessors": [
		{"bufferView": 0, "componentType": 5126, "count": 2, "type": "SCALAR", "min": [0], "max": [1]},
		{"bufferView": 1, "componentType": 5126, "count": 2, "type": "VEC3"}
	],
	"animations": [{
		"name": "glow",
		"samplers": [{"input": 0, "output": 1}],
		"channels": [{"sampler": 0, "target": {"path": "pointer", "extensions": {"KHR_animation_pointer": {"pointer": "/materials/0/emissiveFactor"}}}}]
	}]
}`, len(bin), uri), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	anim := &doc.Animations[0]
	for _, s := range anim.SamplePointers(0.5) {
		fmt.Println(s.Pointer, s.Values)
	}
	anim.Apply(doc, 1)
	fmt.Println(doc.Materials[0].EmissiveFactor)
	// Output:
	// /materials/0/emissiveFactor [0.5 0.25 0]
	// {1 0.5 0}
}

// TextureTransform evaluates KHR_texture_transform in exact T * R * S order.
func ExampleTextureTransform() {
	tr := gltf.DefaultTextureTransform()
	tr.Offset = [2]float32{0.5, 0.25}
	tr.Scale = [2]float32{2, 2}
	fmt.Println(tr.Apply(math3d.Vec2{X: 0.25, Y: 0.5}))
	// Output:
	// {1 1.25}
}

// KHR_materials_variants maps named variants to per-primitive materials and falls back to Primitive.Material when a variant is unmapped.
func ExampleDocument_MaterialForVariant() {
	posURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(floats(0, 0, 0, 1, 0, 0, 0, 1, 0))
	raw := fmt.Sprintf(`{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_variants"],
		"extensions": {"KHR_materials_variants": {"variants": [{"name": "Day"}, {"name": "Night"}]}},
		"buffers": [{"byteLength": 36, "uri": %q}],
		"bufferViews": [{"buffer": 0, "byteLength": 36}],
		"accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3"}],
		"materials": [{"name": "Default"}, {"name": "NightMat"}],
		"meshes": [{"primitives": [{
			"attributes": {"POSITION": 0},
			"material": 0,
			"extensions": {"KHR_materials_variants": {"mappings": [{"material": 1, "variants": [1]}]}}
		}]}]
	}`, posURI)
	doc, err := gltf.Load([]byte(raw), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	prim := doc.Meshes[0].Primitives[0]
	fmt.Println(doc.Materials[doc.MaterialForVariant(prim, "Day")].Name)
	fmt.Println(doc.Materials[doc.MaterialForVariant(prim, "Night")].Name)
	// Output:
	// Default
	// NightMat
}

// KHR_xmp_json_ld declares JSON-LD metadata packets at the document root and attaches them by index to assets, scenes, nodes, meshes, materials, images, and animations.
func ExampleDocument_AssetXMP() {
	raw := `{
		"asset": {
			"version": "2.0",
			"extensions": {"KHR_xmp_json_ld": {"packet": 0}}
		},
		"extensionsUsed": ["KHR_xmp_json_ld"],
		"extensions": {
			"KHR_xmp_json_ld": {
				"packets": [{
					"@context": {"dc": "http://purl.org/dc/elements/1.1/"},
					"dc:title": {"@value": "Lantern"}
				}]
			}
		}
	}`
	doc, err := gltf.Load([]byte(raw), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	pkt, err := doc.AssetXMP()
	if err != nil {
		fmt.Println(err)
		return
	}
	title, _ := pkt.String("dc:title")
	ns, _ := pkt.NamespaceURI("dc")
	fmt.Println(title)
	fmt.Println(ns)
	// Output:
	// Lantern
	// http://purl.org/dc/elements/1.1/
}

// ImageIndex selects KHR_texture_basisu ahead of EXT_texture_webp ahead of the core PNG/JPEG source.
func ExampleTexture_ImageIndex() {
	tex := gltf.Texture{Source: 0, WebPSource: 1, BasisSource: -1}
	fmt.Println(tex.ImageIndex())
	tex.BasisSource = 2
	fmt.Println(tex.ImageIndex())
	// Output:
	// 1
	// 2
}

// PhysicsRigidBodies reads the draft KHR_physics_rigid_bodies extension: which nodes move as rigid bodies, their colliders and the joints between them.
func ExampleDocument_PhysicsRigidBodies() {
	doc, err := gltf.Load([]byte(`{
		"asset": {"version": "2.0"},
		"extensions": {
			"KHR_implicit_shapes": {"shapes": [{"type": "box", "box": {"size": [1, 2, 0.05]}}]},
			"KHR_physics_rigid_bodies": {"physicsJoints": [{"limits": [{"angularAxes": [1], "min": 0, "max": 1.92}]}]}
		},
		"nodes": [
			{"name": "Frame", "extensions": {"KHR_physics_rigid_bodies": {"joint": {"connectedNode": 1, "joint": 0}}}},
			{"name": "Door", "extensions": {"KHR_physics_rigid_bodies": {
				"motion": {"mass": 20}, "collider": {"geometry": {"shape": 0}}}}}
		]
	}`), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	p, err := doc.PhysicsRigidBodies()
	if err != nil {
		fmt.Println(err)
		return
	}
	door := p.Node(1)
	fmt.Printf("%s: mass=%.0f shape=%s\n", doc.Nodes[1].Name, door.Motion.Mass, p.Shapes[door.Collider.Geometry.Shape].Type)
	limit := p.Joints[p.Node(0).Joint.Joint].Limits[0]
	fmt.Printf("hinge about axis %d from %.2f to %.2f rad\n", limit.AngularAxes[0], limit.Min, limit.Max)
	// Output:
	// Door: mass=20 shape=box
	// hinge about axis 1 from 0.00 to 1.92 rad
}

// glbFile frames glTF JSON as a binary glTF (.glb) file without a BIN chunk.
func glbFile(jsonText string) []byte {
	for len(jsonText)%4 != 0 {
		jsonText += " "
	}
	b := binary.LittleEndian.AppendUint32(nil, 0x46546C67) // "glTF"
	b = binary.LittleEndian.AppendUint32(b, 2)
	b = binary.LittleEndian.AppendUint32(b, uint32(12+8+len(jsonText)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(jsonText)))
	b = binary.LittleEndian.AppendUint32(b, 0x4E4F534A) // "JSON"
	return append(b, jsonText...)
}

// SetPhysicsRigidBodies writes physics into a GLB and leaves the rest of the file as it was: here a dynamic 20 kg box collider on node 0.
func ExampleSetPhysicsRigidBodies() {
	in := glbFile(`{"asset": {"version": "2.0"}, "nodes": [{"name": "Crate"}]}`)
	out, err := gltf.SetPhysicsRigidBodies(in, &gltf.PhysicsRigidBodies{
		Shapes: []gltf.ImplicitShape{{Type: gltf.ImplicitBox, Size: math3d.Vec3One()}},
		Nodes: []gltf.NodePhysics{{
			Node:     0,
			Motion:   &gltf.PhysicsMotion{Mass: 20, HasMass: true, GravityFactor: 1},
			Collider: &gltf.PhysicsCollider{Geometry: gltf.PhysicsGeometry{Shape: 0, Mesh: -1, Node: -1}, PhysicsMaterial: -1, CollisionFilter: -1},
		}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	doc, err := gltf.Load(out, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.ExtensionsUsed)
	fmt.Println(string(doc.Nodes[0].Extensions[gltf.ExtPhysicsRigidBodies]))
	// Output:
	// [KHR_physics_rigid_bodies KHR_implicit_shapes]
	// {"motion":{"mass":20},"collider":{"geometry":{"shape":0}}}
}
