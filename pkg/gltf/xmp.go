package gltf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ExtXMPJSONLD is the Khronos KHR_xmp_json_ld glTF 2.0 extension name for embedded XMP JSON-LD metadata packets.
const ExtXMPJSONLD = "KHR_xmp_json_ld"

// XMPPacket represents one JSON-LD metadata packet declared under root extensions.KHR_xmp_json_ld.packets.
type XMPPacket struct {
	// Context maps XML/XMP namespace prefixes (such as "dc" or "xmp") to their namespace URIs from "@context".
	Context map[string]string
	// Properties holds every property in the packet other than "@context" as raw JSON keyed by its compact IRI or JSON-LD keyword.
	Properties map[string]json.RawMessage
	// Raw holds the full cloned JSON object of the packet.
	Raw json.RawMessage
}

// NamespaceURI returns the namespace URI bound to prefix in p.Context.
func (p *XMPPacket) NamespaceURI(prefix string) (string, bool) {
	if p == nil || p.Context == nil {
		return "", false
	}
	uri, ok := p.Context[prefix]
	return uri, ok
}

// Property returns the raw JSON value of key in p.Properties.
func (p *XMPPacket) Property(key string) (json.RawMessage, bool) {
	if p == nil || p.Properties == nil {
		return nil, false
	}
	raw, ok := p.Properties[key]
	if !ok {
		return nil, false
	}
	return cloneRawMessage(raw), true
}

// String decodes a string property from p.Properties[key]. It accepts either a plain JSON string or a JSON-LD value object carrying a string "@value" field.
func (p *XMPPacket) String(key string) (string, bool) {
	if p == nil || p.Properties == nil {
		return "", false
	}
	raw, ok := p.Properties[key]
	if !ok {
		return "", false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", false
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s, true
		}
		return "", false
	}
	if trimmed[0] == '{' {
		var obj struct {
			Value *string `json:"@value"`
		}
		if err := json.Unmarshal(trimmed, &obj); err == nil && obj.Value != nil {
			return *obj.Value, true
		}
	}
	return "", false
}

// loadXMP parses root KHR_xmp_json_ld packets into d.XMPPackets and validates
// every entity-level KHR_xmp_json_ld packet reference against packet bounds.
func (d *Document) loadXMP() error {
	if raw, ok := d.Extensions[ExtXMPJSONLD]; ok {
		packets, err := parseRootXMP(raw)
		if err != nil {
			return err
		}
		d.XMPPackets = packets
	}
	if _, err := d.resolveEntityXMP(d.Asset.Extensions, "asset", "extensions", ExtXMPJSONLD); err != nil {
		return err
	}
	for i := range d.Scenes {
		if _, err := d.resolveEntityXMP(d.Scenes[i].Extensions, "scenes", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	for i := range d.Nodes {
		if _, err := d.resolveEntityXMP(d.Nodes[i].Extensions, "nodes", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	for i := range d.Meshes {
		if _, err := d.resolveEntityXMP(d.Meshes[i].Extensions, "meshes", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	for i := range d.Materials {
		if _, err := d.resolveEntityXMP(d.Materials[i].Extensions, "materials", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	for i := range d.Images {
		if _, err := d.resolveEntityXMP(d.Images[i].Extensions, "images", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	for i := range d.Animations {
		if _, err := d.resolveEntityXMP(d.Animations[i].Extensions, "animations", i, "extensions", ExtXMPJSONLD); err != nil {
			return err
		}
	}
	return nil
}

func parseRootXMP(raw json.RawMessage) ([]XMPPacket, error) {
	extPath := loaderr.Path("extensions", ExtXMPJSONLD)
	if !isJSONObject(raw) {
		return nil, loaderr.Errorf(extPath, fixGLTF, "gltf: %s must be a JSON object", ExtXMPJSONLD)
	}
	var root struct {
		Packets json.RawMessage `json:"packets"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, loaderr.Errorf(extPath, fixGLTF, "gltf: parse %s: %w", ExtXMPJSONLD, err)
	}
	packetsPath := loaderr.Path("extensions", ExtXMPJSONLD, "packets")
	trimmedPackets := bytes.TrimSpace(root.Packets)
	if len(trimmedPackets) == 0 || trimmedPackets[0] != '[' {
		return nil, loaderr.Errorf(packetsPath, fixGLTF, "gltf: %s packets must be a non-empty JSON array", ExtXMPJSONLD)
	}
	var rawPackets []json.RawMessage
	if err := json.Unmarshal(trimmedPackets, &rawPackets); err != nil {
		return nil, loaderr.Errorf(packetsPath, fixGLTF, "gltf: parse %s packets: %w", ExtXMPJSONLD, err)
	}
	if len(rawPackets) == 0 {
		return nil, loaderr.Errorf(packetsPath, fixGLTF, "gltf: %s packets must contain at least one packet", ExtXMPJSONLD)
	}
	packets := make([]XMPPacket, len(rawPackets))
	for i, rp := range rawPackets {
		pkt, err := parseXMPPacket(rp, i)
		if err != nil {
			return nil, err
		}
		packets[i] = pkt
	}
	return packets, nil
}

func parseXMPPacket(raw json.RawMessage, index int) (XMPPacket, error) {
	pktPath := loaderr.Path("extensions", ExtXMPJSONLD, "packets", index)
	if !isJSONObject(raw) {
		return XMPPacket{}, loaderr.Errorf(pktPath, fixGLTF, "gltf: %s packet must be a JSON object", ExtXMPJSONLD)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return XMPPacket{}, loaderr.Errorf(pktPath, fixGLTF, "gltf: parse %s packet: %w", ExtXMPJSONLD, err)
	}
	rawCtx, ok := fields["@context"]
	ctxPath := loaderr.Path("extensions", ExtXMPJSONLD, "packets", index, "@context")
	if !ok || !isJSONObject(rawCtx) {
		return XMPPacket{}, loaderr.Errorf(ctxPath, fixGLTF, "gltf: %s packet must include a @context JSON object", ExtXMPJSONLD)
	}
	var rawCtxMap map[string]json.RawMessage
	if err := json.Unmarshal(rawCtx, &rawCtxMap); err != nil {
		return XMPPacket{}, loaderr.Errorf(ctxPath, fixGLTF, "gltf: parse %s @context: %w", ExtXMPJSONLD, err)
	}
	ctx := make(map[string]string, len(rawCtxMap))
	for prefix, rawURI := range rawCtxMap {
		trimmed := bytes.TrimSpace(rawURI)
		if len(trimmed) == 0 || trimmed[0] != '"' {
			return XMPPacket{}, loaderr.Errorf(loaderr.Path("extensions", ExtXMPJSONLD, "packets", index, "@context", prefix), fixGLTF, "gltf: %s @context[%q] must be a namespace URI string", ExtXMPJSONLD, prefix)
		}
		var uri string
		if err := json.Unmarshal(trimmed, &uri); err != nil {
			return XMPPacket{}, loaderr.Errorf(loaderr.Path("extensions", ExtXMPJSONLD, "packets", index, "@context", prefix), fixGLTF, "gltf: %s @context[%q]: %w", ExtXMPJSONLD, prefix, err)
		}
		ctx[prefix] = uri
	}
	var props map[string]json.RawMessage
	if len(fields) > 1 {
		props = make(map[string]json.RawMessage, len(fields)-1)
		for k, v := range fields {
			if k == "@context" {
				continue
			}
			props[k] = cloneRawMessage(v)
		}
	}
	return XMPPacket{
		Context:    ctx,
		Properties: props,
		Raw:        cloneRawMessage(raw),
	}, nil
}

func (d *Document) resolveEntityXMP(exts map[string]json.RawMessage, pathSegments ...any) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	raw, ok := exts[ExtXMPJSONLD]
	if !ok {
		return nil, nil
	}
	extPath := loaderr.Path(pathSegments...)
	if !isJSONObject(raw) {
		return nil, loaderr.Errorf(extPath, fixGLTF, "gltf: %s entity extension must be a JSON object", ExtXMPJSONLD)
	}
	var ref struct {
		Packet *int `json:"packet"`
	}
	pktSegments := append(append([]any(nil), pathSegments...), "packet")
	pktFieldPath := loaderr.Path(pktSegments...)
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, loaderr.Errorf(pktFieldPath, fixGLTF, "gltf: %s packet must be an integer index: %w", ExtXMPJSONLD, err)
	}
	if ref.Packet == nil {
		return nil, loaderr.Errorf(pktFieldPath, fixGLTF, "gltf: %s entity extension must specify an integer packet index", ExtXMPJSONLD)
	}
	idx := *ref.Packet
	if idx < 0 || idx >= len(d.XMPPackets) {
		return nil, loaderr.Errorf(pktFieldPath, fixGLTF, "gltf: %s packet index %d out of range [0, %d)", ExtXMPJSONLD, idx, len(d.XMPPackets))
	}
	return &d.XMPPackets[idx], nil
}

// AssetXMP resolves the KHR_xmp_json_ld packet attached to d.Asset, or returns (nil, nil) when none is attached.
func (d *Document) AssetXMP() (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	return d.resolveEntityXMP(d.Asset.Extensions, "asset", "extensions", ExtXMPJSONLD)
}

// SceneXMP resolves the KHR_xmp_json_ld packet attached to d.Scenes[index], or returns (nil, nil) when none is attached.
func (d *Document) SceneXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Scenes) {
		return nil, fmt.Errorf("gltf: scene index %d out of range [0, %d)", index, len(d.Scenes))
	}
	return d.resolveEntityXMP(d.Scenes[index].Extensions, "scenes", index, "extensions", ExtXMPJSONLD)
}

// NodeXMP resolves the KHR_xmp_json_ld packet attached to d.Nodes[index], or returns (nil, nil) when none is attached.
func (d *Document) NodeXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Nodes) {
		return nil, fmt.Errorf("gltf: node index %d out of range [0, %d)", index, len(d.Nodes))
	}
	return d.resolveEntityXMP(d.Nodes[index].Extensions, "nodes", index, "extensions", ExtXMPJSONLD)
}

// MeshXMP resolves the KHR_xmp_json_ld packet attached to d.Meshes[index], or returns (nil, nil) when none is attached.
func (d *Document) MeshXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Meshes) {
		return nil, fmt.Errorf("gltf: mesh index %d out of range [0, %d)", index, len(d.Meshes))
	}
	return d.resolveEntityXMP(d.Meshes[index].Extensions, "meshes", index, "extensions", ExtXMPJSONLD)
}

// MaterialXMP resolves the KHR_xmp_json_ld packet attached to d.Materials[index], or returns (nil, nil) when none is attached.
func (d *Document) MaterialXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Materials) {
		return nil, fmt.Errorf("gltf: material index %d out of range [0, %d)", index, len(d.Materials))
	}
	return d.resolveEntityXMP(d.Materials[index].Extensions, "materials", index, "extensions", ExtXMPJSONLD)
}

// ImageXMP resolves the KHR_xmp_json_ld packet attached to d.Images[index], or returns (nil, nil) when none is attached.
func (d *Document) ImageXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Images) {
		return nil, fmt.Errorf("gltf: image index %d out of range [0, %d)", index, len(d.Images))
	}
	return d.resolveEntityXMP(d.Images[index].Extensions, "images", index, "extensions", ExtXMPJSONLD)
}

// AnimationXMP resolves the KHR_xmp_json_ld packet attached to d.Animations[index], or returns (nil, nil) when none is attached.
func (d *Document) AnimationXMP(index int) (*XMPPacket, error) {
	if d == nil {
		return nil, errors.New("gltf: nil document")
	}
	if index < 0 || index >= len(d.Animations) {
		return nil, fmt.Errorf("gltf: animation index %d out of range [0, %d)", index, len(d.Animations))
	}
	return d.resolveEntityXMP(d.Animations[index].Extensions, "animations", index, "extensions", ExtXMPJSONLD)
}
