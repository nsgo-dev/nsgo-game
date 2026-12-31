package mesh3d

// FacesValid reports whether m.Faces describes the triangles of m: every face has at least three corners, and the faces together take exactly the mesh's triangles. It is false for a mesh without Faces.
func (m Mesh) FacesValid() bool {
	return len(m.Faces) > 0 && facesCover(m.Faces, m.triangleCount())
}

func (m Mesh) triangleCount() int {
	if m.Indexed() {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

// facesCover reports whether faces of these corner counts take exactly tris triangles.
func facesCover(faces []uint32, tris int) bool {
	left := uint64(tris)
	for _, n := range faces {
		if n < 3 || uint64(n-2) > left {
			return false
		}
		left -= uint64(n - 2)
	}
	return left == 0
}

// mergedFaces returns the faces of meshes joined in order, with a triangle for each triangle of a mesh that has no valid Faces, or nil when none has any.
func mergedFaces(meshes []Mesh) []uint32 {
	n := 0
	valid := make([]bool, len(meshes))
	anyValid := false
	for i, m := range meshes {
		if valid[i] = m.FacesValid(); valid[i] {
			anyValid = true
			n += len(m.Faces)
		} else {
			n += m.triangleCount()
		}
	}
	if !anyValid {
		return nil
	}
	out := make([]uint32, 0, n)
	for i, m := range meshes {
		if valid[i] {
			out = append(out, m.Faces...)
			continue
		}
		for range m.triangleCount() {
			out = append(out, 3)
		}
	}
	return out
}
