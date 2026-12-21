package render3d

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrInvalidPCD is wrapped by errors returned by [LoadPCD], [LoadPCDBytes],
// [LoadPCDFS], and [PCDCloudFromGLTF] when a point cloud is malformed or empty.
var ErrInvalidPCD = errors.New("render3d: invalid PCD")

// PCDCloud holds a decoded 3D point cloud in CPU arrays ready for rendering,
// spatial indexing, or inspection. Positions always holds one entry per point;
// Normals, Colors (RGBA in [0, 1]), and Intensities are nil when absent or have
// the same length as Positions when present.
type PCDCloud struct {
	Positions   []math3d.Vec3
	Normals     []math3d.Vec3
	Colors      []math3d.Vec4
	Intensities []float32
	// Viewpoint stores the PCD sensor acquisition viewpoint [tx, ty, tz, qw, qx, qy, qz],
	// defaulting to [0, 0, 0, 1, 0, 0, 0].
	Viewpoint [7]float32
	Bounds    math3d.AABB
}

// Validate checks that c has at least one finite point and that all present
// attribute slices match len(Positions).
func (c *PCDCloud) Validate() error {
	if c == nil || len(c.Positions) == 0 {
		return fmt.Errorf("%w: empty point cloud", ErrInvalidPCD)
	}
	n := len(c.Positions)
	if len(c.Normals) != 0 && len(c.Normals) != n {
		return fmt.Errorf("%w: normal count %d does not match position count %d", ErrInvalidPCD, len(c.Normals), n)
	}
	if len(c.Colors) != 0 && len(c.Colors) != n {
		return fmt.Errorf("%w: color count %d does not match position count %d", ErrInvalidPCD, len(c.Colors), n)
	}
	if len(c.Intensities) != 0 && len(c.Intensities) != n {
		return fmt.Errorf("%w: intensity count %d does not match position count %d", ErrInvalidPCD, len(c.Intensities), n)
	}
	return nil
}

// LoadPCD decodes a Point Cloud Library (.pcd) stream (ASCII, binary, or
// binary_compressed LZF) into a [PCDCloud].
func LoadPCD(r io.Reader) (*PCDCloud, error) {
	doc, err := gltf.LoadPCD(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPCD, err)
	}
	return PCDCloudFromGLTF(doc)
}

// LoadPCDBytes decodes a Point Cloud Library (.pcd) byte slice into a [PCDCloud].
func LoadPCDBytes(data []byte) (*PCDCloud, error) {
	doc, err := gltf.LoadPCDBytes(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPCD, err)
	}
	return PCDCloudFromGLTF(doc)
}

// LoadPCDFS reads and decodes a Point Cloud Library (.pcd) file at path from
// fsys into a [PCDCloud].
func LoadPCDFS(fsys fs.FS, path string) (*PCDCloud, error) {
	doc, err := gltf.LoadPCDFS(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPCD, err)
	}
	return PCDCloudFromGLTF(doc)
}

// PCDCloudFromGLTF extracts all [gltf.ModePoints] primitives from doc (baking
// node world transforms when nodes are present) into a [PCDCloud].
func PCDCloudFromGLTF(doc *gltf.Document) (*PCDCloud, error) {
	if doc == nil {
		return nil, fmt.Errorf("%w: nil glTF document", ErrInvalidPCD)
	}
	if len(doc.Nodes) > 0 {
		if err := doc.ComputeWorldMatrices(); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPCD, err)
		}
	}

	type primEntry struct {
		prim  gltf.Primitive
		world math3d.Mat4
	}
	var entries []primEntry
	if len(doc.Nodes) > 0 {
		for i := range doc.Nodes {
			n := doc.Nodes[i]
			if n.Mesh < 0 || n.Mesh >= len(doc.Meshes) {
				continue
			}
			for _, prim := range doc.Meshes[n.Mesh].Primitives {
				if prim.Mode == gltf.ModePoints && len(prim.Positions) > 0 {
					entries = append(entries, primEntry{prim: prim, world: n.WorldMatrix})
				}
			}
		}
	} else {
		id := math3d.Mat4Identity()
		for i := range doc.Meshes {
			for _, prim := range doc.Meshes[i].Primitives {
				if prim.Mode == gltf.ModePoints && len(prim.Positions) > 0 {
					entries = append(entries, primEntry{prim: prim, world: id})
				}
			}
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: glTF document contains no ModePoints primitives", ErrInvalidPCD)
	}

	total := 0
	hasNormals := false
	hasColors := false
	hasIntensity := false
	for _, e := range entries {
		total += len(e.prim.Positions)
		if len(e.prim.Normals) == len(e.prim.Positions) {
			hasNormals = true
		}
		if len(e.prim.Colors0) == len(e.prim.Positions) {
			hasColors = true
		}
		if attr, ok := e.prim.Custom["_intensity"]; ok && attr.Components == 1 && len(attr.Data) == len(e.prim.Positions) {
			hasIntensity = true
		}
	}

	cloud := &PCDCloud{
		Positions: make([]math3d.Vec3, 0, total),
		Viewpoint: [7]float32{0, 0, 0, 1, 0, 0, 0},
		Bounds:    math3d.AABBEmpty(),
	}
	if hasNormals {
		cloud.Normals = make([]math3d.Vec3, 0, total)
	}
	if hasColors {
		cloud.Colors = make([]math3d.Vec4, 0, total)
	}
	if hasIntensity {
		cloud.Intensities = make([]float32, 0, total)
	}

	// Recover optional PCD viewpoint metadata from document extras.
	if len(doc.Extras) > 0 {
		var extras struct {
			PCD *struct {
				Viewpoint []float32 `json:"viewpoint"`
			} `json:"pcd"`
		}
		if json.Unmarshal(doc.Extras, &extras) == nil && extras.PCD != nil && len(extras.PCD.Viewpoint) == 7 {
			copy(cloud.Viewpoint[:], extras.PCD.Viewpoint)
		}
	}

	idMat := math3d.Mat4Identity()
	for _, e := range entries {
		prim := e.prim
		isIdentity := e.world == idMat
		normMat := e.world
		if !isIdentity {
			if inv, ok := e.world.Inverse(); ok {
				normMat = inv.Transpose()
			}
		}
		n := len(prim.Positions)
		for i := range n {
			p := prim.Positions[i]
			if !isIdentity {
				p = e.world.TransformPoint(p)
			}
			cloud.Positions = append(cloud.Positions, p)
			cloud.Bounds = cloud.Bounds.ExpandPoint(p)
		}
		if hasNormals {
			if len(prim.Normals) == n {
				for i := range n {
					nm := prim.Normals[i]
					if !isIdentity {
						nm = normMat.TransformDir(nm)
						if l := nm.Len(); l > 1e-8 {
							nm = nm.Scale(1 / l)
						}
					}
					cloud.Normals = append(cloud.Normals, nm)
				}
			} else {
				for range n {
					cloud.Normals = append(cloud.Normals, math3d.Vec3{})
				}
			}
		}
		if hasColors {
			if len(prim.Colors0) == n {
				cloud.Colors = append(cloud.Colors, prim.Colors0...)
			} else {
				for range n {
					cloud.Colors = append(cloud.Colors, math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1})
				}
			}
		}
		if hasIntensity {
			if attr, ok := prim.Custom["_intensity"]; ok && attr.Components == 1 && len(attr.Data) == n {
				cloud.Intensities = append(cloud.Intensities, attr.Data...)
			} else {
				for range n {
					cloud.Intensities = append(cloud.Intensities, 0)
				}
			}
		}
	}
	return cloud, nil
}
