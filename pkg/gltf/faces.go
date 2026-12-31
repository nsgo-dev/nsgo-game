package gltf

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
)

const (
	// ExtrasFaces is the key of the primitive extras that keep [Primitive.Faces]: an array of pairs, a corner count and the number of consecutive faces with it, so that six quads are [4,6]. Readers that do not know it draw the same triangles.
	ExtrasFaces = "nsgo_faces"

	// extNgonEncoding is Facebook's draft extension that marks a primitive whose polygons are fans of consecutive triangles around one first vertex, each different from the one before (https://github.com/KhronosGroup/glTF/pull/1620).
	extNgonEncoding = "FB_ngon_encoding"
)

// EncodeFaces returns faces, the corner counts of consecutive polygons as [Primitive.Faces] holds them, as the array the primitive extras [ExtrasFaces] hold, or nil when every face is a triangle.
func EncodeFaces(faces []uint32) []uint32 {
	var out []uint32
	polygon := false
	for _, n := range faces {
		polygon = polygon || n != 3
		if k := len(out); k > 0 && out[k-2] == n && out[k-1] < math.MaxUint32 {
			out[k-1]++
			continue
		}
		out = append(out, n, 1)
	}
	if !polygon {
		return nil
	}
	return out
}

// decodeFaces returns the faces the [ExtrasFaces] of extras give a primitive of tris triangles, or nil when it has none or they do not take exactly those triangles, as when a tool that does not know them edited the mesh.
func decodeFaces(extras json.RawMessage, tris int) []uint32 {
	if len(extras) == 0 || tris == 0 {
		return nil
	}
	// Extras are free-form application data, so a value of another shape names no faces.
	var fields map[string]json.RawMessage
	if json.Unmarshal(extras, &fields) != nil || fields[ExtrasFaces] == nil {
		return nil
	}
	var runs []uint32
	if json.Unmarshal(fields[ExtrasFaces], &runs) != nil || len(runs) == 0 || len(runs)%2 != 0 {
		return nil
	}
	left, total := uint64(tris), 0
	for i := 0; i < len(runs); i += 2 {
		n, count := uint64(runs[i]), uint64(runs[i+1])
		if n < 3 || count == 0 || n-2 > left || count > left/(n-2) {
			return nil
		}
		left -= (n - 2) * count
		total += int(count)
	}
	if left != 0 {
		return nil
	}
	out := make([]uint32, 0, total)
	for i := 0; i < len(runs); i += 2 {
		for range runs[i+1] {
			out = append(out, runs[i])
		}
	}
	return out
}

// ngonFaces returns the faces of a triangle list in the order of FB_ngon_encoding: consecutive triangles that start with the same vertex and share the edge between them are one polygon. It returns nil when every face is a triangle.
func ngonFaces(indices []uint32) []uint32 {
	var out []uint32
	polygon := false
	for t := 0; t+2 < len(indices); t += 3 {
		if t > 0 && indices[t] == indices[t-3] && indices[t+1] == indices[t-1] {
			out[len(out)-1]++
			polygon = true
			continue
		}
		out = append(out, 3)
	}
	if !polygon {
		return nil
	}
	return out
}

// primitiveFaces returns the faces of a decoded primitive, or nil when it has none. Draco reorders the triangles it compresses, so faces written for the uncompressed list do not describe a primitive it decoded.
func primitiveFaces(p *Primitive, extensions map[string]json.RawMessage) []uint32 {
	if p.Mode != ModeTriangles || extensions[extDraco] != nil {
		return nil
	}
	tris := len(p.Positions) / 3
	if len(p.Indices) > 0 {
		tris = len(p.Indices) / 3
	}
	if faces := decodeFaces(p.Extras, tris); faces != nil {
		return faces
	}
	if extensions[extNgonEncoding] != nil {
		return ngonFaces(p.Indices)
	}
	return nil
}

// facesExtras returns the primitive extras that keep faces, or nil when they need none.
func facesExtras(faces []uint32) map[string]any {
	runs := EncodeFaces(faces)
	if runs == nil {
		return nil
	}
	return map[string]any{ExtrasFaces: runs}
}

// faceCorners appends the corner count of each face in indices[from:to] to dst, where polygons, in the order of the list, are the faces of more than three corners.
func faceCorners(dst []uint32, polygons []fanFace, from, to int) []uint32 {
	next, _ := slices.BinarySearchFunc(polygons, from, func(f fanFace, at int) int { return cmp.Compare(f.first, at) })
	for from < to {
		n := 3
		if next < len(polygons) && polygons[next].first == from {
			n = polygons[next].corners
			next++
		}
		dst = append(dst, uint32(n))
		from += 3 * (n - 2)
	}
	return dst
}
