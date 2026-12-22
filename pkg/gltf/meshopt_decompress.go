package gltf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
)

// DecompressGLB returns a binary glTF 2.0 (.glb) document data with every EXT_meshopt_compression and KHR_meshopt_compression bufferView decoded into plain bytes, the inverse of [CompressGLB] for any meshopt file whose compressed streams live in the BIN chunk or in data: URI buffers.
//
// A decoded bufferView that names the BIN chunk is written in place; one that names another buffer, such as gltfpack's fallback buffer, moves to the end of the BIN chunk, and a placeholder buffer 0 such as a fallback buffer with a uri becomes the BIN chunk's buffer. The runs of the BIN chunk that held only compressed streams and their padding are cut, a multiple of 4 bytes at a time so later bufferViews keep their alignment, and buffers that no bufferView reads afterwards are removed when they are fallback buffers or held compressed streams. Both extension names are dropped from bufferViews, buffers, extensionsUsed and extensionsRequired. Every other JSON value is kept byte for byte, with only the byteOffset of shifted bufferViews and the buffer index of renumbered ones rewritten; trailing GLB chunks other than BIN are not kept. data is returned unchanged when it mentions neither extension, and malformed or truncated streams, or a BIN chunk that would be left empty, return an error.
func DecompressGLB(data []byte) ([]byte, error) {
	jsonChunk, bin, err := parseGLB(data)
	if err != nil {
		return nil, err
	}
	var doc struct {
		ExtensionsUsed     []string        `json:"extensionsUsed"`
		ExtensionsRequired []string        `json:"extensionsRequired"`
		Buffers            []rawBuffer     `json:"buffers"`
		BufferViews        []rawBufferView `json:"bufferViews"`
	}
	if err := json.Unmarshal(jsonChunk, &doc); err != nil {
		return nil, fmt.Errorf("gltf: DecompressGLB: parse JSON: %w", err)
	}
	isMeshopt := func(name string) bool { return name == extMeshoptEXT || name == extMeshoptKHR }
	mentioned := slices.ContainsFunc(doc.ExtensionsUsed, isMeshopt) || slices.ContainsFunc(doc.ExtensionsRequired, isMeshopt)
	for _, rv := range doc.BufferViews {
		_, _, ok := meshoptExtension(rv.Extensions)
		mentioned = mentioned || ok
	}
	for _, rb := range doc.Buffers {
		_, _, ok := meshoptExtension(rb.Extensions)
		mentioned = mentioned || ok
	}
	if !mentioned {
		return data, nil
	}

	nBuf := len(doc.Buffers)
	compressed := make([]bool, len(doc.BufferViews))
	targeted := make(map[int]bool)
	sources := make(map[int]bool)
	for i, rv := range doc.BufferViews {
		if _, payload, ok := meshoptExtension(rv.Extensions); ok {
			compressed[i] = true
			targeted[rv.Buffer] = true
			// A malformed payload is reported by parseMeshoptView below.
			var ext rawMeshoptBufferView
			if json.Unmarshal(payload, &ext) == nil && ext.Buffer != nil {
				sources[*ext.Buffer] = true
			}
		}
	}

	// Resolve buffers as loadBuffers does: fallback buffers and URI-less buffers that compressed bufferViews decode into, other than the BIN chunk, are placeholders without bytes.
	placeholders := make(map[int]bool)
	fallbacks := make(map[int]bool)
	d := &Document{Buffers: make([]Buffer, nBuf)}
	for i, rb := range doc.Buffers {
		if rb.ByteLength < 0 {
			return nil, fmt.Errorf("gltf: buffer %d has negative byteLength %d", i, rb.ByteLength)
		}
		fallback, err := isMeshoptFallback(rb)
		if err != nil {
			return nil, fmt.Errorf("gltf: buffer %d: %w", i, err)
		}
		fallbacks[i] = fallback
		glbChunk := rb.URI == "" && i == 0 && bin != nil
		switch {
		case fallback || (rb.URI == "" && !glbChunk && targeted[i]):
			placeholders[i] = true
		case glbChunk:
			if len(bin) < rb.ByteLength {
				return nil, fmt.Errorf("gltf: buffer 0 data length %d < declared byteLength %d", len(bin), rb.ByteLength)
			}
			d.Buffers[i].Data = bin[:rb.ByteLength]
		case sources[i] && strings.HasPrefix(rb.URI, "data:"):
			raw, err := decodeDataURI(rb.URI, DefaultMaxDecodedBytes)
			if err != nil {
				return nil, fmt.Errorf("gltf: buffer %d: %w", i, err)
			}
			if len(raw) < rb.ByteLength {
				return nil, fmt.Errorf("gltf: buffer %d data length %d < declared byteLength %d", i, len(raw), rb.ByteLength)
			}
			d.Buffers[i].Data = raw[:rb.ByteLength]
		case sources[i]:
			return nil, fmt.Errorf("gltf: DecompressGLB: buffer %d holds compressed streams but is neither the BIN chunk nor a data: URI", i)
		}
	}
	binIsBuffer0 := nBuf > 0 && doc.Buffers[0].URI == "" && bin != nil && !placeholders[0]
	for i, rv := range doc.BufferViews {
		if rv.Buffer < 0 || rv.Buffer >= nBuf {
			return nil, fmt.Errorf("gltf: bufferView %d references invalid buffer %d", i, rv.Buffer)
		}
		if rv.ByteOffset < 0 || rv.ByteLength < 0 || rv.ByteStride < 0 {
			return nil, fmt.Errorf("gltf: bufferView %d has negative byteOffset/byteLength/byteStride", i)
		}
		if bufLen := uint64(doc.Buffers[rv.Buffer].ByteLength); uint64(rv.ByteOffset) > bufLen || uint64(rv.ByteLength) > bufLen-uint64(rv.ByteOffset) {
			return nil, fmt.Errorf("gltf: bufferView %d exceeds buffer %d bounds", i, rv.Buffer)
		}
		if !compressed[i] && placeholders[rv.Buffer] {
			return nil, fmt.Errorf("gltf: bufferView %d reads meshopt fallback buffer %d without decompressing it", i, rv.Buffer)
		}
	}

	// Decode every compressed bufferView. Those naming the BIN chunk are written into a copy of it; the rest are kept to append.
	srcBin := []byte(nil)
	if binIsBuffer0 {
		srcBin = d.Buffers[0].Data
	}
	edited := srcBin
	binChanged := false
	decoded := make([][]byte, len(doc.BufferViews))
	var cutFrom [][2]int // compressed stream ranges in the BIN chunk
	var decodedBytes uint64
	for i, rv := range doc.BufferViews {
		if !compressed[i] {
			continue
		}
		view, err := d.parseMeshoptView(i, rv, placeholders)
		if err != nil {
			return nil, err
		}
		if err := d.chargeDecodedBytes(&decodedBytes, uint64(rv.ByteLength)); err != nil {
			return nil, err
		}
		dst := make([]byte, rv.ByteLength)
		if err := view.decode(dst); err != nil {
			return nil, fmt.Errorf("gltf: bufferView %d %s: %w", i, view.ext, err)
		}
		_, payload, _ := meshoptExtension(rv.Extensions)
		var ext rawMeshoptBufferView
		if err := json.Unmarshal(payload, &ext); err != nil {
			return nil, err
		}
		if binIsBuffer0 && *ext.Buffer == 0 {
			cutFrom = append(cutFrom, [2]int{ext.ByteOffset, ext.ByteOffset + *ext.ByteLength})
		}
		if binIsBuffer0 && rv.Buffer == 0 {
			if !binChanged {
				edited = slices.Clone(srcBin)
				binChanged = true
			}
			copy(edited[rv.ByteOffset:], dst)
			continue
		}
		if !binIsBuffer0 && !placeholders[0] {
			return nil, fmt.Errorf("gltf: DecompressGLB: bufferView %d decodes into buffer %d, and buffer 0 is not the BIN chunk that would hold it", i, rv.Buffer)
		}
		decoded[i] = dst
	}

	// Cut each run of the BIN chunk between bufferViews that holds a compressed stream, keeping later bufferViews 4-byte aligned.
	var live [][2]int
	for i, rv := range doc.BufferViews {
		if binIsBuffer0 && rv.Buffer == 0 && decoded[i] == nil && rv.ByteLength > 0 {
			live = append(live, [2]int{rv.ByteOffset, rv.ByteOffset + rv.ByteLength})
		}
	}
	cuts := binCuts(len(srcBin), live, cutFrom)
	shift := func(off int) int {
		n := off
		for _, c := range cuts {
			n -= max(0, min(off, c[1])-c[0])
		}
		return n
	}
	// Clip so appending never writes into data past the BIN chunk's buffer.
	newBin := slices.Clip(edited)
	if len(cuts) > 0 {
		newBin = make([]byte, 0, len(edited))
		prev := 0
		for _, c := range cuts {
			newBin = append(newBin, edited[prev:c[0]]...)
			prev = c[1]
		}
		newBin = append(newBin, edited[prev:]...)
		binChanged = true
	}
	newOffset := make([]int, len(doc.BufferViews))
	for i, rv := range doc.BufferViews {
		switch {
		case decoded[i] != nil:
			newBin = append(newBin, make([]byte, (4-len(newBin)%4)%4)...)
			newOffset[i] = len(newBin)
			newBin = append(newBin, decoded[i]...)
			binChanged = true
		case binIsBuffer0 && rv.Buffer == 0:
			newOffset[i] = shift(rv.ByteOffset)
		default:
			newOffset[i] = rv.ByteOffset
		}
	}
	// A placeholder buffer 0 becomes the BIN chunk's buffer, which needs at least one byte to be written out as a BIN chunk.
	if placeholders[0] && len(newBin) == 0 {
		return nil, errors.New("gltf: DecompressGLB: buffer 0 is a meshopt placeholder buffer that no bufferView decodes bytes into")
	}

	// Remove the fallback and stream buffers that nothing reads any more, renumbering the rest.
	referenced := make(map[int]bool)
	for i, rv := range doc.BufferViews {
		if decoded[i] == nil {
			referenced[rv.Buffer] = true
		}
	}
	newIndex := make([]int, nBuf)
	kept := 0
	for i := range doc.Buffers {
		if i != 0 && !referenced[i] && (fallbacks[i] || targeted[i] || sources[i]) {
			newIndex[i] = -1
			continue
		}
		newIndex[i] = kept
		kept++
	}

	root, err := parseJSONObject(jsonChunk)
	if err != nil {
		return nil, fmt.Errorf("gltf: DecompressGLB: parse JSON: %w", err)
	}
	for _, key := range []string{"extensionsUsed", "extensionsRequired"} {
		var names []string
		if raw, ok := root.get(key); ok {
			if err := json.Unmarshal(raw, &names); err != nil {
				return nil, fmt.Errorf("gltf: DecompressGLB: parse %s: %w", key, err)
			}
		}
		if !slices.ContainsFunc(names, isMeshopt) {
			continue
		}
		if names = slices.DeleteFunc(names, isMeshopt); len(names) == 0 {
			root.del(key)
		} else if err := root.set(key, names); err != nil {
			return nil, err
		}
	}

	if raw, ok := root.get("bufferViews"); ok {
		var views []json.RawMessage
		if err := json.Unmarshal(raw, &views); err != nil {
			return nil, fmt.Errorf("gltf: DecompressGLB: parse bufferViews: %w", err)
		}
		for i, rv := range doc.BufferViews {
			buffer, offset := rv.Buffer, newOffset[i]
			if decoded[i] != nil {
				buffer = 0
			}
			buffer = newIndex[buffer]
			if !compressed[i] && buffer == rv.Buffer && offset == rv.ByteOffset {
				continue
			}
			obj, err := parseJSONObject(views[i])
			if err != nil {
				return nil, fmt.Errorf("gltf: DecompressGLB: parse bufferView %d: %w", i, err)
			}
			if compressed[i] {
				if err := obj.dropMeshopt(); err != nil {
					return nil, fmt.Errorf("gltf: DecompressGLB: bufferView %d extensions: %w", i, err)
				}
			}
			if buffer != rv.Buffer {
				if err := obj.set("buffer", buffer); err != nil {
					return nil, err
				}
			}
			if offset != rv.ByteOffset {
				if err := obj.set("byteOffset", offset); err != nil {
					return nil, err
				}
			}
			views[i] = obj.bytes()
		}
		root.setRaw("bufferViews", jsonArray(views))
	}

	if raw, ok := root.get("buffers"); ok {
		var buffers []json.RawMessage
		if err := json.Unmarshal(raw, &buffers); err != nil {
			return nil, fmt.Errorf("gltf: DecompressGLB: parse buffers: %w", err)
		}
		var out []json.RawMessage
		for i, rb := range doc.Buffers {
			if newIndex[i] < 0 {
				continue
			}
			_, _, hasExt := meshoptExtension(rb.Extensions)
			resize := i == 0 && binChanged
			// A placeholder buffer 0, such as a fallback buffer with a uri, now holds the decoded bytes in the BIN chunk.
			toBIN := i == 0 && placeholders[0]
			if !hasExt && !resize && !toBIN {
				out = append(out, buffers[i])
				continue
			}
			obj, err := parseJSONObject(buffers[i])
			if err != nil {
				return nil, fmt.Errorf("gltf: DecompressGLB: parse buffer %d: %w", i, err)
			}
			if hasExt {
				if err := obj.dropMeshopt(); err != nil {
					return nil, fmt.Errorf("gltf: DecompressGLB: buffer %d extensions: %w", i, err)
				}
			}
			if toBIN {
				obj.del("uri")
			}
			if resize {
				if err := obj.set("byteLength", len(newBin)); err != nil {
					return nil, err
				}
			}
			out = append(out, obj.bytes())
		}
		root.setRaw("buffers", jsonArray(out))
	}

	outBin := bin
	if binChanged {
		outBin = newBin
	}
	// A GLB omits an empty BIN chunk, which would leave the URI-less buffer 0 without bytes.
	if binIsBuffer0 && len(outBin) == 0 {
		return nil, errors.New("gltf: DecompressGLB: buffer 0 would be left as an empty BIN chunk, which a GLB cannot hold")
	}
	return glb.Encode(root.bytes(), outBin)
}

// binCuts returns the byte ranges of a BIN chunk of length n to remove: each run between the live bufferView ranges that overlaps a compressed stream range, shortened at its end to a multiple of 4 bytes unless nothing follows it. The result is sorted and disjoint.
func binCuts(n int, live, streams [][2]int) [][2]int {
	if len(streams) == 0 {
		return nil
	}
	slices.SortFunc(live, func(a, b [2]int) int { return a[0] - b[0] })
	var gaps [][2]int
	pos := 0
	for _, r := range live {
		if r[0] > pos {
			gaps = append(gaps, [2]int{pos, r[0]})
		}
		pos = max(pos, r[1])
	}
	if pos < n {
		gaps = append(gaps, [2]int{pos, n})
	}
	var cuts [][2]int
	for _, g := range gaps {
		if !slices.ContainsFunc(streams, func(s [2]int) bool { return s[0] < g[1] && s[1] > g[0] }) {
			continue
		}
		end := g[1]
		if end < n {
			end = g[0] + (g[1]-g[0])&^3
		}
		if end > g[0] {
			cuts = append(cuts, [2]int{g[0], end})
		}
	}
	return cuts
}

// jsonMember is one name and raw value of a JSON object, kept in document order.
type jsonMember struct {
	key   string
	value json.RawMessage
}

// jsonObject is a JSON object whose members keep their order and their raw value bytes, so editing one member leaves the others byte for byte.
type jsonObject []jsonMember

func parseJSONObject(data []byte) (jsonObject, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var obj jsonObject
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("object key is not a string")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		obj = append(obj, jsonMember{key, value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return obj, nil
}

// get returns the value of the last member whose name matches key as encoding/json matches struct fields, case-insensitively, which is the value it reads.
func (o jsonObject) get(key string) (json.RawMessage, bool) {
	for i := len(o) - 1; i >= 0; i-- {
		if strings.EqualFold(o[i].key, key) {
			return o[i].value, true
		}
	}
	return nil, false
}

func (o *jsonObject) setRaw(key string, value json.RawMessage) {
	for i := len(*o) - 1; i >= 0; i-- {
		if strings.EqualFold((*o)[i].key, key) {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, jsonMember{key, value})
}

func (o *jsonObject) set(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	o.setRaw(key, raw)
	return nil
}

func (o *jsonObject) del(key string) {
	*o = slices.DeleteFunc(*o, func(m jsonMember) bool { return strings.EqualFold(m.key, key) })
}

// dropMeshopt removes both meshopt extension names from the object's extensions, and the extensions member itself when nothing else is left in it.
func (o *jsonObject) dropMeshopt() error {
	raw, ok := o.get("extensions")
	if !ok {
		return nil
	}
	exts, err := parseJSONObject(raw)
	if err != nil {
		return err
	}
	exts.del(extMeshoptEXT)
	exts.del(extMeshoptKHR)
	if len(exts) == 0 {
		o.del("extensions")
	} else {
		o.setRaw("extensions", exts.bytes())
	}
	return nil
}

func (o jsonObject) bytes() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func jsonArray(items []json.RawMessage) []byte {
	out := []byte{'['}
	for i, item := range items {
		if i > 0 {
			out = append(out, ',')
		}
		out = append(out, item...)
	}
	return append(out, ']')
}
